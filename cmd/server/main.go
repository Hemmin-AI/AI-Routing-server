package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/Hemmin-AI/AI-Routing-server/internal/api"
	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/codex"
	"github.com/Hemmin-AI/AI-Routing-server/internal/config"
	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/db"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/gateway"
	"github.com/Hemmin-AI/AI-Routing-server/internal/legal"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updatecheck"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updater"
	"github.com/Hemmin-AI/AI-Routing-server/internal/version"
	"github.com/Hemmin-AI/AI-Routing-server/internal/webui"
)

func main() {
	if handled, err := runEarlyCommand(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("configuration error: %v", err)
	}
	if cfg.MasterKeyWarning != "" {
		log.Printf("WARNING: %s", cfg.MasterKeyWarning)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database connection failed: %v", err)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		log.Fatalf("database migration failed: %v", err)
	}

	userRepo := repository.NewUserRepo(pool)
	logRepo := repository.NewLogRepo(pool)

	// CLI operator recovery subcommands (docs/policy-groups.md & docs/log-access.md)
	if len(os.Args) > 1 {
		switch strings.TrimSpace(os.Args[1]) {
		case "recover-admin":
			if len(os.Args) < 3 || strings.TrimSpace(os.Args[2]) == "" {
				log.Fatalf("usage: ai-routing-server recover-admin <email>")
			}
			email := strings.TrimSpace(os.Args[2])
			u, err := userRepo.PromoteToSystemAdminByEmail(ctx, email)
			if err != nil {
				log.Fatalf("recover-admin failed for %s: %v", email, err)
			}
			_ = logRepo.InsertAuditLog(ctx, nil, "cli.recover_admin", "user", u.ID.String(), map[string]any{"email": u.Email})
			fmt.Printf("Recovered system admin privileges for %s (id=%s)\n", u.Email, u.ID)
			return

		case "reset-2fa":
			if len(os.Args) < 3 || strings.TrimSpace(os.Args[2]) == "" {
				log.Fatalf("usage: ai-routing-server reset-2fa <email>")
			}
			email := strings.TrimSpace(os.Args[2])
			u, err := userRepo.ResetTOTPByEmail(ctx, email)
			if err != nil {
				log.Fatalf("reset-2fa failed for %s: %v", email, err)
			}
			_ = logRepo.InsertAuditLog(ctx, nil, "cli.reset_2fa", "user", u.ID.String(), map[string]any{"email": u.Email})
			fmt.Printf("Reset 2FA (TOTP) for %s (id=%s)\n", u.Email, u.ID)
			return
		}
	}

	cipher, err := crypto.NewCipher(cfg.MasterKeyBytes)
	if err != nil {
		log.Fatalf("cipher initialization failed: %v", err)
	}

	settingsRepo := repository.NewSettingsRepo(pool)
	groupRepo := repository.NewPolicyGroupRepo(pool)
	sessionRepo := repository.NewSessionRepo(pool)
	keyRepo := repository.NewAPIKeyRepo(pool)
	providerRepo := repository.NewProviderRepo(pool)
	billingRepo := repository.NewBillingRepo(pool)
	stateRepo := repository.NewResponseStateRepo(pool)
	legalRepo := repository.NewLegalRepo(pool)
	byokRepo := repository.NewBYOKRepo(pool)
	phase3AuthRepo := repository.NewPhase3AuthRepo(pool)

	if err := legal.EnsureDefaultLegalDocuments(ctx, legalRepo); err != nil {
		log.Fatalf("seed legal templates failed: %v", err)
	}

	bodyStore := storage.NewPostgresBodyStore(pool)
	bodyRecorder := logging.NewRecorder(bodyStore, cipher)
	retentionWorker := logging.NewRetentionWorker(settingsRepo, logRepo, stateRepo, bodyStore).
		WithChallenges(phase3AuthRepo)
	retentionWorker.Start(ctx, 15*time.Minute)

	authSvc := auth.NewService(userRepo, sessionRepo, keyRepo, settingsRepo, logRepo).
		WithLegal(legalRepo).
		WithPhase3(phase3AuthRepo, cipher)
	billingSvc := billing.NewService(billingRepo, settingsRepo, logRepo)
	// Only recover reservations older than the maximum upstream request timeout,
	// so a new process cannot release reservations still active on an overlapping instance.
	const reservationRecoveryGrace = 15 * time.Minute
	if err := billingSvc.RecoverReservations(ctx, reservationRecoveryGrace); err != nil {
		log.Printf("WARNING: billing reservation recovery failed: %v", err)
	}
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := billingSvc.RecoverReservations(ctx, reservationRecoveryGrace); err != nil {
					log.Printf("WARNING: billing reservation recovery failed: %v", err)
				}
			}
		}
	}()
	refresher := billing.NewExchangeRateRefresher(settingsRepo, "")
	refresher.Start(ctx)

	resolver := routing.NewResolver(providerRepo, cipher).WithBYOK(byokRepo, settingsRepo)
	rateLimiter := storage.NewMemoryRateLimiter()
	codexMgr := codex.NewManager(codex.OptionsFromConfig(cfg.CodexOAuth), providerRepo, cipher)

	gwHandler := gateway.NewHandler(authSvc, billingSvc, resolver, settingsRepo, logRepo, rateLimiter, cfg.UpstreamTimeout).
		WithPhase2(bodyRecorder, stateRepo, cipher).
		WithPhase3(byokRepo, keyRepo).
		WithCodexOAuth(codexMgr)
	if rawCIDRs := strings.TrimSpace(os.Getenv("PROVIDER_ALLOWED_PRIVATE_CIDRS")); rawCIDRs != "" {
		gwHandler.WithProviderAllowedPrivateCIDRs(strings.Split(rawCIDRs, ","))
	}
	if rawCIDRs := strings.TrimSpace(os.Getenv("BYOK_ALLOWED_PRIVATE_CIDRS")); rawCIDRs != "" {
		gwHandler.WithBYOKAllowedPrivateCIDRs(strings.Split(rawCIDRs, ","))
	}

	uiHandler, err := webui.Handler()
	if err != nil {
		log.Fatalf("embedded UI error: %v", err)
	}

	mw := api.NewMiddleware(authSvc, cfg.SecureCookies)
	if cfg.SecureCookies && strings.TrimSpace(os.Getenv("TRUSTED_PROXY_CIDRS")) == "" {
		log.Printf("WARNING: SECURE_COOKIES=true but TRUSTED_PROXY_CIDRS is not set; behind a reverse proxy every client shares one auth rate-limit bucket unless TRUSTED_PROXY_CIDRS is configured")
	}
	updateChecker := updatecheck.New(updatecheck.ConfigFromEnv())
	if sysSettings, err := settingsRepo.GetTyped(ctx); err == nil {
		status := updateChecker.Status()
		enabled := sysSettings.UpdateCheckEnabled
		interval := time.Duration(sysSettings.UpdateCheckIntervalHours) * time.Hour
		channel := sysSettings.UpdateChannel
		if strings.TrimSpace(os.Getenv("UPDATE_CHECK_ENABLED")) != "" {
			enabled = status.Enabled
		}
		if strings.TrimSpace(os.Getenv("UPDATE_CHECK_INTERVAL")) != "" {
			interval = time.Duration(status.IntervalSeconds) * time.Second
		}
		if strings.TrimSpace(os.Getenv("UPDATE_CHANNEL")) != "" {
			channel = status.Channel
		}
		updateChecker.Configure(enabled, interval, channel)
	} else {
		log.Printf("WARNING: load update settings: %v", err)
	}
	updaterSocket := strings.TrimSpace(os.Getenv("UPDATER_SOCKET"))
	if updaterSocket == "" {
		updaterSocket = updater.DefaultSocketPath
	}
	updaterClient := updater.NewClient(updaterSocket)
	updateChecker.SetNotifier(func(st updatecheck.Status) {
		notifyCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		notifyUpdateAvailable(notifyCtx, settingsRepo, authSvc, userRepo, st)
	})
	updateChecker.Start(ctx)
	go runScheduledUpdateLoop(ctx, settingsRepo, updateChecker, updaterClient)
	adminHandlers := api.NewAdminHandlers(settingsRepo, providerRepo, groupRepo, userRepo, keyRepo, billingSvc, billingRepo, logRepo, refresher, cipher).
		WithPhase2(legalRepo, bodyRecorder, retentionWorker).
		WithUpdate(updateChecker, updaterClient).
		WithCodexOAuth(codexMgr)

	lifecycle := api.NewLifecycle()
	readyCheck := func(ctx context.Context) error {
		if err := pool.Ping(ctx); err != nil {
			return fmt.Errorf("database ping failed: %w", err)
		}
		status, err := db.SchemaStatus(ctx, pool)
		if err != nil {
			return err
		}
		if !status.UpToDate {
			return fmt.Errorf("database schema is at %s, expected %s", status.Latest, status.Expected)
		}
		if _, err := settingsRepo.GetTyped(ctx); err != nil {
			return fmt.Errorf("load system settings: %w", err)
		}
		probe := "readyz-cipher-probe"
		enc, err := cipher.Encrypt([]byte(probe))
		if err != nil {
			return fmt.Errorf("cipher encrypt probe: %w", err)
		}
		dec, err := cipher.Decrypt(enc)
		if err != nil {
			return fmt.Errorf("cipher decrypt probe: %w", err)
		}
		if string(dec) != probe {
			return fmt.Errorf("cipher round-trip probe mismatch")
		}
		return nil
	}

	deps := api.RouterDeps{
		MW:        mw,
		Auth:      api.NewAuthHandlers(authSvc, cfg.SecureCookies).WithPhase2(legalRepo, settingsRepo).WithPhase3(phase3AuthRepo),
		Me:        api.NewMeHandlers(authSvc, keyRepo, billingRepo, settingsRepo, logRepo, providerRepo).WithPhase2(userRepo, legalRepo, bodyRecorder).WithPhase3(byokRepo, cipher, resolver).WithGateway(gwHandler),
		Admin:     adminHandlers,
		Gateway:   gwHandler,
		WebUI:     uiHandler,
		Ready:     readyCheck,
		Lifecycle: lifecycle,
	}

	separateAdmin := cfg.AdminListenAddr != ""
	adminNetMgr := api.NewAdminNetworkManager(deps, cfg.ReadHeaderTimeout, separateAdmin)
	mw.WithPhase3(settingsRepo, rateLimiter, adminNetMgr)
	adminHandlers.WithPhase3(phase3AuthRepo, authSvc, bodyStore, adminNetMgr)

	// Boot web-configured separate admin port if previously saved in system_settings
	if !separateAdmin {
		if sysCfg, serr := settingsRepo.GetTyped(ctx); serr == nil && sysCfg.AdminNetworkMode == domain.AdminNetworkSeparatePort && sysCfg.AdminSeparateAddr != "" {
			if aerr := adminNetMgr.Apply(ctx, sysCfg.AdminNetworkMode, sysCfg.AdminSeparateAddr); aerr != nil {
				log.Printf("ERROR: failed to bind saved admin_separate_addr %q: %v (admin endpoint fails closed until the dedicated listener is available)", sysCfg.AdminSeparateAddr, aerr)
			}
		}
	}

	mainSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           api.BuildMainRouter(deps, !separateAdmin),
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 2)
	go func() {
		log.Printf("AI-Routing-server %s listening on %s (admin mounted=%v)", version.Version, cfg.ListenAddr, !separateAdmin)
		if err := mainSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	var adminSrv *http.Server
	if separateAdmin {
		adminSrv = &http.Server{
			Addr:              cfg.AdminListenAddr,
			Handler:           api.BuildAdminRouter(deps),
			ReadHeaderTimeout: cfg.ReadHeaderTimeout,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
		go func() {
			log.Printf("AI-Routing-server Admin API listening separately on %s", cfg.AdminListenAddr)
			if err := adminSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	}

	select {
	case <-ctx.Done():
		log.Println("Shutdown signal received; entering draining mode...")
		lifecycle.EnterDrain()
		drainCtx, drainCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		if err := lifecycle.Wait(drainCtx); err != nil {
			log.Printf("WARNING: in-flight requests did not drain within %s; continuing shutdown", cfg.ShutdownTimeout)
		} else {
			log.Println("In-flight gateway requests drained")
		}
		drainCancel()
	case srvErr := <-errCh:
		log.Printf("Server error: %v", srvErr)
		os.Exit(1)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = mainSrv.Shutdown(shutdownCtx)
	if adminSrv != nil {
		_ = adminSrv.Shutdown(shutdownCtx)
	}
	adminNetMgr.Shutdown(shutdownCtx)
}
