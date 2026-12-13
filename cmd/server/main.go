package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/Hemmin-AI/AI-Routing-server/internal/api"
	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/config"
	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/db"
	"github.com/Hemmin-AI/AI-Routing-server/internal/gateway"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/Hemmin-AI/AI-Routing-server/internal/webui"
)

func main() {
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

	cipher, err := crypto.NewCipher(cfg.MasterKeyBytes)
	if err != nil {
		log.Fatalf("cipher initialization failed: %v", err)
	}

	settingsRepo := repository.NewSettingsRepo(pool)
	groupRepo := repository.NewPolicyGroupRepo(pool)
	userRepo := repository.NewUserRepo(pool)
	sessionRepo := repository.NewSessionRepo(pool)
	keyRepo := repository.NewAPIKeyRepo(pool)
	providerRepo := repository.NewProviderRepo(pool)
	billingRepo := repository.NewBillingRepo(pool)
	logRepo := repository.NewLogRepo(pool)

	authSvc := auth.NewService(userRepo, sessionRepo, keyRepo, settingsRepo, logRepo)
	billingSvc := billing.NewService(billingRepo, settingsRepo, logRepo)
	refresher := billing.NewExchangeRateRefresher(settingsRepo, "")
	refresher.Start(ctx)

	resolver := routing.NewResolver(providerRepo, cipher)
	rateLimiter := storage.NewMemoryRateLimiter()

	gwHandler := gateway.NewHandler(authSvc, billingSvc, resolver, settingsRepo, logRepo, rateLimiter, cfg.UpstreamTimeout)

	uiHandler, err := webui.Handler()
	if err != nil {
		log.Fatalf("embedded UI error: %v", err)
	}

	deps := api.RouterDeps{
		MW:      api.NewMiddleware(authSvc, cfg.SecureCookies),
		Auth:    api.NewAuthHandlers(authSvc, cfg.SecureCookies),
		Me:      api.NewMeHandlers(authSvc, keyRepo, billingRepo, settingsRepo, logRepo, providerRepo),
		Admin:   api.NewAdminHandlers(settingsRepo, providerRepo, groupRepo, userRepo, keyRepo, billingSvc, billingRepo, logRepo, refresher, cipher),
		Gateway: gwHandler,
		WebUI:   uiHandler,
	}

	separateAdmin := cfg.AdminListenAddr != ""
	mainSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           api.BuildMainRouter(deps, !separateAdmin),
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
	}

	errCh := make(chan error, 2)
	go func() {
		log.Printf("AI-Routing-server listening on %s (admin mounted=%v)", cfg.ListenAddr, !separateAdmin)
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
		log.Println("Shutting down servers...")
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
}
