package api_test

import (
	"bufio"
	"bytes"
	"context"
	stdcrypto "crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/api"
	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/db"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/gateway"
	"github.com/Hemmin-AI/AI-Routing-server/internal/legal"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/google/uuid"
)

const resetPhase3SQL = `
	TRUNCATE users, sessions, api_keys, user_balances, quota_usage_periods,
	         balance_ledger, request_logs, audit_logs, virtual_models,
	         upstream_models, provider_instances, policy_group_models,
	         conversation_bodies, response_states, user_legal_consents, legal_documents,
	         invite_links, auth_challenges, user_provider_keys, policy_group_log_scopes
	RESTART IDENTITY CASCADE;
	DELETE FROM policy_groups WHERE is_system = false;
	UPDATE policy_groups
	SET quota_mode='tokens', quota_limit=0, reset_cycle='monthly_day', reset_day=1, allow_all_models=true,
	    permissions='["self.keys","self.usage","self.byok"]'::jsonb,
	    log_force_override=NULL, log_user_choice_override=NULL, log_self_view_override=NULL, log_self_delete_override=NULL, log_self_usage_override=NULL
	WHERE slug='user';
	UPDATE system_settings SET value_json='true'::jsonb WHERE key IN (
		'self_signup_enabled','log_user_opt_in_allowed','log_self_view_allowed','log_self_delete_allowed','log_self_usage_allowed'
	);
	UPDATE system_settings SET value_json='false'::jsonb WHERE key IN (
		'log_force_enabled','masking_enabled','legal_enabled',
		'byok_enabled','totp_enabled','domain_restriction_enabled','email_verification_required',
		'smtp_enabled','oidc_enabled','saml_enabled'
	);
	UPDATE system_settings SET value_json='0'::jsonb WHERE key='log_retention_days';
	UPDATE system_settings SET value_json='"optional"'::jsonb WHERE key IN ('totp_admin_policy','totp_user_policy');
	UPDATE system_settings SET value_json='[]'::jsonb WHERE key='allowed_email_domains';
	UPDATE system_settings SET value_json='""'::jsonb WHERE key IN ('smtp_password_enc','oidc_client_secret_enc','admin_separate_addr');
	UPDATE system_settings SET value_json='"same_port"'::jsonb WHERE key='admin_network_mode';
	UPDATE system_settings SET value_json='["127.0.0.1/32","::1/128","10.0.0.0/8","172.16.0.0/12","192.168.0.0/16"]'::jsonb WHERE key='admin_allowed_cidrs';
`

func startMockSMTPServer(t *testing.T) (host string, port int, messages func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock smtp: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var (
		mu   sync.Mutex
		msgs []string
	)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				rw := bufio.NewReadWriter(bufio.NewReader(c), bufio.NewWriter(c))
				writeLine := func(s string) {
					_, _ = rw.WriteString(s + "\r\n")
					_ = rw.Flush()
				}
				writeLine("220 mock-smtp.local ESMTP ready")
				var inData bool
				var dataBuf strings.Builder
				for {
					line, err := rw.ReadString('\n')
					if err != nil {
						return
					}
					trimmed := strings.TrimRight(line, "\r\n")
					if inData {
						if trimmed == "." {
							inData = false
							mu.Lock()
							msgs = append(msgs, dataBuf.String())
							mu.Unlock()
							dataBuf.Reset()
							writeLine("250 OK queued")
							continue
						}
						dataBuf.WriteString(line)
						continue
					}
					upper := strings.ToUpper(trimmed)
					switch {
					case strings.HasPrefix(upper, "EHLO") || strings.HasPrefix(upper, "HELO"):
						writeLine("250-mock-smtp.local")
						writeLine("250 OK")
					case strings.HasPrefix(upper, "MAIL FROM:") || strings.HasPrefix(upper, "RCPT TO:"):
						writeLine("250 OK")
					case upper == "DATA":
						inData = true
						writeLine("354 Start mail input; end with <CRLF>.<CRLF>")
					case upper == "QUIT":
						writeLine("221 Bye")
						return
					default:
						writeLine("250 OK")
					}
				}
			}(conn)
		}
	}()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	return tcpAddr.IP.String(), tcpAddr.Port, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), msgs...)
	}
}

func generateTestRSACert(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1001),
		Subject:      pkix.Name{CommonName: "mock-idp.corp.local"},
		NotBefore:    time.Now().UTC().Add(-time.Hour),
		NotAfter:     time.Now().UTC().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	b64DER := base64.StdEncoding.EncodeToString(der)
	return priv, pemStr, b64DER
}

func signTestRS256JWT(t *testing.T, priv *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdrBytes, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid})
	payBytes, _ := json.Marshal(claims)
	signingInput := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(payBytes)
	h := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, stdcrypto.SHA256, h[:])
	if err != nil {
		t.Fatalf("rsa.SignPKCS1v15: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestPhase3EndToEndAllPillars(t *testing.T) {
	t.Setenv("PROVIDER_ALLOWED_PRIVATE_CIDRS", "127.0.0.1/32,::1/128")
	t.Setenv("SSO_ALLOWED_PRIVATE_CIDRS", "127.0.0.1/32,::1/128")

	ctx := context.Background()
	pool, err := db.OpenIsolatedTestDB(ctx)
	if errors.Is(err, db.ErrTestDatabaseNotConfigured) {
		t.Skip("TEST_DATABASE_URL is not set; skipping isolated database test")
	}
	if err != nil {
		t.Fatalf("OpenIsolatedTestDB error: %v", err)
	}

	if err := db.Migrate(ctx, pool); err != nil {
		pool.Close()
		t.Fatalf("Migrate error: %v", err)
	}
	if err := db.ResetTestDatabase(ctx, pool, resetPhase3SQL); err != nil {
		pool.Close()
		t.Fatalf("resetPhase3SQL: %v", err)
	}
	t.Cleanup(func() {
		defer pool.Close()
		if err := db.ResetTestDatabase(context.Background(), pool, resetPhase3SQL); err != nil {
			t.Errorf("cleanup resetPhase3SQL failed: %v", err)
		}
	})

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 65)
	}
	cipher, err := crypto.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}

	settingsRepo := repository.NewSettingsRepo(pool)
	groupRepo := repository.NewPolicyGroupRepo(pool)
	userRepo := repository.NewUserRepo(pool)
	sessionRepo := repository.NewSessionRepo(pool)
	keyRepo := repository.NewAPIKeyRepo(pool)
	providerRepo := repository.NewProviderRepo(pool)
	billingRepo := repository.NewBillingRepo(pool)
	logRepo := repository.NewLogRepo(pool)
	stateRepo := repository.NewResponseStateRepo(pool)
	legalRepo := repository.NewLegalRepo(pool)
	byokRepo := repository.NewBYOKRepo(pool)
	phase3AuthRepo := repository.NewPhase3AuthRepo(pool)

	if err := legal.EnsureDefaultLegalDocuments(ctx, legalRepo); err != nil {
		t.Fatalf("EnsureDefaultLegalDocuments: %v", err)
	}

	bodyStore := storage.NewPostgresBodyStore(pool)
	recorder := logging.NewRecorder(bodyStore, cipher)
	retWorker := logging.NewRetentionWorker(settingsRepo, logRepo, stateRepo, bodyStore).
		WithChallenges(phase3AuthRepo)

	authSvc := auth.NewService(userRepo, sessionRepo, keyRepo, settingsRepo, logRepo).
		WithLegal(legalRepo).
		WithPhase3(phase3AuthRepo, cipher)
	billingSvc := billing.NewService(billingRepo, settingsRepo, logRepo)
	resolver := routing.NewResolver(providerRepo, cipher).WithBYOK(byokRepo, settingsRepo)
	rateLimiter := storage.NewMemoryRateLimiter()

	gw := gateway.NewHandler(authSvc, billingSvc, resolver, settingsRepo, logRepo, rateLimiter, 15*time.Second).
		WithPhase2(recorder, stateRepo, cipher).
		WithPhase3(byokRepo, keyRepo).
		WithBYOKAllowedPrivateCIDRs([]string{"127.0.0.1/32", "::1/128"}).
		WithProviderAllowedPrivateCIDRs([]string{"127.0.0.1/32", "::1/128"})

	mw := api.NewMiddleware(authSvc, false)
	adminHandlers := api.NewAdminHandlers(
		settingsRepo, providerRepo, groupRepo, userRepo, keyRepo,
		billingSvc, billingRepo, logRepo, billing.NewExchangeRateRefresher(settingsRepo, ""), cipher,
	).WithPhase2(legalRepo, recorder, retWorker)

	deps := api.RouterDeps{
		MW:      mw,
		Auth:    api.NewAuthHandlers(authSvc, false).WithPhase2(legalRepo, settingsRepo).WithPhase3(phase3AuthRepo),
		Me:      api.NewMeHandlers(authSvc, keyRepo, billingRepo, settingsRepo, logRepo, providerRepo).WithPhase2(userRepo, legalRepo, recorder).WithPhase3(byokRepo, cipher, resolver).WithBYOKAllowedPrivateCIDRs([]string{"127.0.0.1/32", "::1/128"}),
		Admin:   adminHandlers,
		Gateway: gw,
	}
	adminNetMgr := api.NewAdminNetworkManager(deps, 10*time.Second, false)
	mw.WithPhase3(settingsRepo, rateLimiter, adminNetMgr)
	adminHandlers.WithPhase3(phase3AuthRepo, authSvc, bodyStore, adminNetMgr)

	srv := httptest.NewServer(api.BuildMainRouter(deps, true))
	defer srv.Close()

	// Mock upstreams:
	// 1. Primary OpenAI provider: fails with 429 for key-1, succeeds for key-2; when forcePrimary503=true, returns 503 for all keys.
	var forcePrimary503 atomic.Bool
	var primarySawKey1, primarySawKey2 atomic.Int32
	primaryOAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHdr := r.Header.Get("Authorization")
		if forcePrimary503.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"message":"primary down"}}`))
			return
		}
		if strings.Contains(authHdr, "pool-key-1") {
			primarySawKey1.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"key 1 rate limited"}}`))
			return
		}
		if strings.Contains(authHdr, "pool-key-2") {
			primarySawKey2.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-primary","choices":[{"index":0,"message":{"role":"assistant","content":"primary-ok secret AKIAIOSFODNN7EXAMPLE"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30}}`))
	}))
	defer primaryOAI.Close()

	// 2. Secondary Anthropic fallback provider (cross-protocol fallback from OpenAI ingress!)
	var secondaryAnthropicHits atomic.Int32
	secondaryAnthropic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondaryAnthropicHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_fb","type":"message","role":"assistant","model":"claude-fallback","content":[{"type":"text","text":"fallback-anthropic-ok"}],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":18}}`))
	}))
	defer secondaryAnthropic.Close()

	// 3. Personal BYOK OpenAI upstream
	var byokHits atomic.Int32
	byokUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-user-personal-byok-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		byokHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-byok","choices":[{"index":0,"message":{"role":"assistant","content":"byok-ok contact alice@secret.local"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":8,"total_tokens":15}}`))
	}))
	defer byokUpstream.Close()

	// Helper for signup
	signupUser := func(email, name, password, inviteCode, verifyCode string) (*apiSessionClient, domain.User) {
		cli := newSessionClient(srv.URL)
		payload := map[string]any{"email": email, "display_name": name, "password": password}
		if inviteCode != "" {
			payload["invite_code"] = inviteCode
		}
		if verifyCode != "" {
			payload["verification_code"] = verifyCode
		}
		code, body := cli.do(t, "POST", "/api/auth/signup", payload, false)
		if code != http.StatusCreated {
			t.Fatalf("signup %s failed: %d %s", email, code, body)
		}
		var resp struct {
			User      domain.User `json:"user"`
			CSRFToken string      `json:"csrf_token"`
		}
		_ = json.Unmarshal(body, &resp)
		cli.csrfToken = resp.CSRFToken
		return cli, resp.User
	}

	callChat := func(apiKey, model, msg string) (int, []byte) {
		bodyBytes, _ := json.Marshal(map[string]any{
			"model":    model,
			"messages": []map[string]string{{"role": "user", "content": msg}},
		})
		req, _ := http.NewRequest("POST", srv.URL+"/v1/chat/completions", bytes.NewReader(bodyBytes))
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("chat call error: %v", err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, b
	}

	// =========================================================================
	// Bootstrap Admin & Shared Providers (Key Pool + Cross-Protocol Fallback)
	// =========================================================================
	adminCli, _ := signupUser("admin@p3.local", "Super Admin", "password123", "", "")

	// Enable forced logging so all shared & BYOK calls capture conversation bodies for scoped audit, export & hard delete tests
	code, body := adminCli.do(t, "PUT", "/admin/settings", map[string]any{
		"log_force_enabled": true,
		"masking_enabled":   false, // intentionally off initially so we prove reapply_masking during JSONL export!
	}, true)
	if code != http.StatusOK {
		t.Fatalf("enable forced logging: %d %s", code, body)
	}

	// Create Primary OpenAI Provider with 2-key pool
	code, body = adminCli.do(t, "POST", "/admin/providers", map[string]any{
		"name":         "primary-pool-oai",
		"adapter_type": domain.ProtocolOpenAIChat,
		"base_url":     primaryOAI.URL,
		"auth_type":    domain.AuthTypeAPIKey,
		"credentials": map[string]any{
			"api_keys": []map[string]any{
				{"label": "k1", "api_key": "pool-key-1", "enabled": true},
				{"label": "k2", "api_key": "pool-key-2", "enabled": true},
			},
		},
		"enabled": true,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create primary pool provider: %d %s", code, body)
	}
	var primaryProv domain.ProviderInstance
	_ = json.Unmarshal(body, &primaryProv)
	if primaryProv.KeyCount != 2 {
		t.Fatalf("expected key_count=2 on primary pool provider, got %d (%s)", primaryProv.KeyCount, body)
	}

	// Create Secondary Anthropic Fallback Provider
	code, body = adminCli.do(t, "POST", "/admin/providers", map[string]any{
		"name":         "secondary-anth",
		"adapter_type": domain.ProtocolAnthropicMessages,
		"base_url":     secondaryAnthropic.URL,
		"auth_type":    domain.AuthTypeAPIKey,
		"credentials":  map[string]any{"api_key": "sk-ant-fallback"},
		"enabled":      true,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create secondary provider: %d %s", code, body)
	}
	var secondaryProv domain.ProviderInstance
	_ = json.Unmarshal(body, &secondaryProv)

	// Upstream models
	code, body = adminCli.do(t, "POST", "/admin/upstream-models", map[string]any{
		"provider_instance_id": primaryProv.ID, "upstream_model_id": "gpt-primary", "display_name": "GPT Primary",
		"input_nano_usd_per_mtok": 1_000_000_000, "output_nano_usd_per_mtok": 2_000_000_000, "enabled": true,
	}, true)
	var upPrimary domain.UpstreamModel
	_ = json.Unmarshal(body, &upPrimary)

	code, body = adminCli.do(t, "POST", "/admin/upstream-models", map[string]any{
		"provider_instance_id": secondaryProv.ID, "upstream_model_id": "claude-fallback", "display_name": "Claude Fallback",
		"input_nano_usd_per_mtok": 1_000_000_000, "output_nano_usd_per_mtok": 2_000_000_000, "enabled": true,
	}, true)
	var upSecondary domain.UpstreamModel
	_ = json.Unmarshal(body, &upSecondary)

	// Virtual model "smart-auto" with Priority 100 Primary (OpenAI) -> Priority 200 Secondary (Anthropic)
	code, body = adminCli.do(t, "POST", "/admin/virtual-models", map[string]any{
		"name": "smart-auto", "description": "Primary OpenAI + Fallback Anthropic",
		"aliases": []string{"auto"}, "unsupported_feature_policy": "strip", "enabled": true,
		"targets": []map[string]any{
			{"upstream_model_id": upPrimary.ID, "priority": 100, "weight": 100, "enabled": true},
			{"upstream_model_id": upSecondary.ID, "priority": 200, "weight": 100, "enabled": true},
		},
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create virtual model: %d %s", code, body)
	}

	// =========================================================================
	// PILLAR 1 & 2: Scoped Group Auditor, Privilege Escalation, Key Pool & Fallback
	// =========================================================================
	// Create GroupA (with quota), GroupB (with quota), TeamAuditor (scoped to GroupA only), and OpsAdmin (no *)
	createGroup := func(payload map[string]any) domain.PolicyGroup {
		c, b := adminCli.do(t, "POST", "/admin/policy-groups", payload, true)
		if c != http.StatusCreated {
			t.Fatalf("create group failed: %d %s", c, b)
		}
		var g domain.PolicyGroup
		_ = json.Unmarshal(b, &g)
		return g
	}
	groupA := createGroup(map[string]any{
		"slug": "team-a", "name": "Team A", "allow_all_models": true,
		"quota_mode": "tokens", "quota_limit": 100000, "reset_cycle": "monthly_day", "reset_day": 1, "reset_interval_days": 30,
		"permissions": []string{"self.keys", "self.usage", "self.byok"},
	})
	groupB := createGroup(map[string]any{
		"slug": "team-b", "name": "Team B", "allow_all_models": true,
		"quota_mode": "tokens", "quota_limit": 100000, "reset_cycle": "monthly_day", "reset_day": 1, "reset_interval_days": 30,
		"permissions": []string{"self.keys", "self.usage", "self.byok"},
	})
	teamAuditorGroup := createGroup(map[string]any{
		"slug": "team-a-auditor", "name": "Team A Auditor", "allow_all_models": true,
		"quota_mode": "tokens", "quota_limit": 0, "reset_cycle": "never", "reset_day": 1, "reset_interval_days": 30,
		"permissions":        []string{"admin.logs.scoped.metadata", "admin.logs.scoped.body", "self.keys", "self.usage"},
		"log_view_group_ids": []uuid.UUID{groupA.ID},
	})
	opsAdminGroup := createGroup(map[string]any{
		"slug": "ops-admin", "name": "Ops Admin", "allow_all_models": true,
		"quota_mode": "unlimited", "reset_cycle": "never", "reset_day": 1, "reset_interval_days": 30,
		"permissions": []string{"admin.providers", "admin.models", "admin.groups", "self.keys", "self.usage"},
	})

	userACli, userA := signupUser("usera@p3.local", "User A", "password123", "", "")
	userBCli, userB := signupUser("userb@p3.local", "User B", "password123", "", "")
	auditorCli, auditor := signupUser("auditor@p3.local", "Auditor A", "password123", "", "")
	opsCli, opsUser := signupUser("ops@p3.local", "Ops Admin", "password123", "", "")

	assignGroup := func(uid, gid uuid.UUID) {
		c, b := adminCli.do(t, "PATCH", "/admin/users/"+uid.String(), map[string]any{"policy_group_id": gid, "is_active": true}, true)
		if c != http.StatusOK {
			t.Fatalf("assign group failed: %d %s", c, b)
		}
	}
	assignGroup(userA.ID, groupA.ID)
	assignGroup(userB.ID, groupB.ID)
	assignGroup(auditor.ID, teamAuditorGroup.ID)
	assignGroup(opsUser.ID, opsAdminGroup.ID)

	// Privilege escalation check: OpsAdmin (lacks admin.logs.body and *) cannot create a group granting admin.logs.body!
	code, body = opsCli.do(t, "POST", "/admin/policy-groups", map[string]any{
		"slug": "escalated", "name": "Escalated", "quota_mode": "unlimited", "reset_cycle": "never",
		"permissions": []string{"admin.logs.body"},
	}, true)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 privilege_escalation for opsAdmin, got %d %s", code, body)
	}

	// Issue API keys for User A and User B
	issueKey := func(cli *apiSessionClient, name string) (uuid.UUID, string) {
		c, b := cli.do(t, "POST", "/me/keys", map[string]any{"name": name, "sub_limit_mode": "none", "sub_limit_value": 0}, true)
		if c != http.StatusCreated {
			t.Fatalf("issue key failed: %d %s", c, b)
		}
		var kr struct {
			Key    domain.APIKey `json:"key"`
			RawKey string        `json:"raw_key"`
		}
		_ = json.Unmarshal(b, &kr)
		return kr.Key.ID, kr.RawKey
	}
	_, keyA := issueKey(userACli, "Key A")
	_, keyB := issueKey(userBCli, "Key B")

	// Pillar 2a: Key Pool 429 rotation — make 2 calls as User A; at least one hits pool-key-1 (429) and seamlessly rotates to pool-key-2 (200)!
	for i := 0; i < 2; i++ {
		code, body = callChat(keyA, "smart-auto", fmt.Sprintf("hello pool %d", i))
		if code != http.StatusOK || !strings.Contains(string(body), "primary-ok") {
			t.Fatalf("pool rotation call %d failed: %d %s", i, code, body)
		}
	}
	if primarySawKey1.Load() == 0 || primarySawKey2.Load() == 0 {
		t.Fatalf("expected multi-key pool to hit both key-1 (429) and key-2 (200), got k1=%d k2=%d", primarySawKey1.Load(), primarySawKey2.Load())
	}

	// Pillar 2b: Cross-protocol pre-stream provider Fallback — primary returns 503 for all keys -> falls back to Anthropic Secondary (Priority 200)!
	forcePrimary503.Store(true)
	code, body = callChat(keyB, "smart-auto", "trigger fallback from group B")
	forcePrimary503.Store(false)
	if code != http.StatusOK || !strings.Contains(string(body), "fallback-anthropic-ok") {
		t.Fatalf("cross-protocol fallback call failed: %d %s", code, body)
	}
	if secondaryAnthropicHits.Load() != 1 {
		t.Fatalf("expected secondary Anthropic fallback hits=1, got %d", secondaryAnthropicHits.Load())
	}

	// Verify fallback_attempts >= 1 recorded on User B's log
	code, body = adminCli.do(t, "GET", "/admin/logs?user_id="+userB.ID.String(), nil, false)
	var bLogsResp struct {
		Logs []domain.RequestLog `json:"logs"`
	}
	_ = json.Unmarshal(body, &bLogsResp)
	if len(bLogsResp.Logs) != 1 || bLogsResp.Logs[0].FallbackAttempts < 1 {
		t.Fatalf("expected 1 fallback log with fallback_attempts>=1 for userB, got %+v", bLogsResp.Logs)
	}
	logBID := bLogsResp.Logs[0].ID

	// Verify Scoped Group Auditor:
	// - Sees ONLY Group A in /admin/usage/summary (never org-wide totals or Group B!)
	code, body = auditorCli.do(t, "GET", "/admin/usage/summary", nil, false)
	var audSummary struct {
		Summary   repository.UsageSummary `json:"summary"`
		UserCount int                     `json:"user_count"`
	}
	_ = json.Unmarshal(body, &audSummary)
	if code != http.StatusOK || audSummary.UserCount != 1 || audSummary.Summary.TotalRequests != 2 {
		t.Fatalf("scoped auditor /admin/usage/summary must be strictly scoped to GroupA (1 user, 2 reqs), got %d %+v (%s)", code, audSummary, body)
	}
	// - OpsAdmin without admin.logs.* can still open /admin/usage/summary (200 OK, zeroed log totals)
	code, body = opsCli.do(t, "GET", "/admin/usage/summary", nil, false)
	if code != http.StatusOK || !strings.Contains(string(body), `"total_requests":0`) {
		t.Fatalf("ops-admin without admin.logs.* expected 200 OK with zeroed log summary, got %d %s", code, body)
	}
	// - Creating a never-reset group without reset_day/reset_interval_days defaults cleanly (201)
	code, body = adminCli.do(t, "POST", "/admin/policy-groups", map[string]any{
		"slug": "never-defaults", "name": "Never Defaults", "allow_all_models": true,
		"quota_mode": "unlimited", "reset_cycle": "never",
		"permissions": []string{"self.keys", "self.usage"},
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("expected 201 when omitting reset_day/reset_interval_days for reset_cycle=never, got %d %s", code, body)
	}
	// - Direct API key search without selecting user_id (docs/log-access.md)
	code, body = adminCli.do(t, "GET", "/admin/logs?key_query=Key+A", nil, false)
	var directKeyLogs struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(body, &directKeyLogs)
	if code != http.StatusOK || directKeyLogs.Total != 2 {
		t.Fatalf("direct key_query search expected total=2 for Key A, got %d %s", code, body)
	}
	// - Sees ONLY Group A in /admin/logs/accounts
	code, body = auditorCli.do(t, "GET", "/admin/logs/accounts", nil, false)
	if code != http.StatusOK || strings.Contains(string(body), "userb@p3.local") || !strings.Contains(string(body), "usera@p3.local") {
		t.Fatalf("scoped auditor /admin/logs/accounts isolation failed: %d %s", code, body)
	}
	// - Sees ONLY Group A logs in /admin/logs (2 logs from User A, 0 from User B)
	code, body = auditorCli.do(t, "GET", "/admin/logs", nil, false)
	var audLogsResp struct {
		Logs     []domain.RequestLog `json:"logs"`
		Total    int                 `json:"total"`
		ScopeAll bool                `json:"scope_all"`
	}
	_ = json.Unmarshal(body, &audLogsResp)
	if code != http.StatusOK || audLogsResp.ScopeAll || audLogsResp.Total != 2 {
		t.Fatalf("scoped auditor expected scope_all=false and total=2 (GroupA only), got %d scope_all=%v total=%d", code, audLogsResp.ScopeAll, audLogsResp.Total)
	}
	logAID := audLogsResp.Logs[0].ID
	// - Can view Group A body (200)
	code, body = auditorCli.do(t, "GET", "/admin/logs/"+logAID.String()+"/body", nil, false)
	if code != http.StatusOK || !strings.Contains(string(body), "primary-ok") {
		t.Fatalf("scoped auditor should view GroupA body: %d %s", code, body)
	}
	// - CANNOT view Group B body (404)
	code, _ = auditorCli.do(t, "GET", "/admin/logs/"+logBID.String()+"/body", nil, false)
	if code != http.StatusNotFound {
		t.Fatalf("scoped auditor MUST NOT view GroupB body (expected 404), got %d", code)
	}
	// - CANNOT hard-delete or export (403)
	code, _ = auditorCli.do(t, "POST", "/admin/logs/hard-delete", map[string]any{"log_ids": []uuid.UUID{logAID}, "reason": "nope"}, true)
	if code != http.StatusForbidden {
		t.Fatalf("scoped auditor without admin.logs.delete expected 403, got %d", code)
	}
	code, _ = auditorCli.do(t, "POST", "/admin/logs/export", map[string]any{"format": "messages_jsonl"}, true)
	if code != http.StatusForbidden {
		t.Fatalf("scoped auditor without admin.logs.export expected 403, got %d", code)
	}

	// =========================================================================
	// PILLAR 3: BYOK Lifecycle, Zero-Quota Exemption, Forced Logging & IDOR
	// =========================================================================
	zeroCli, _ := signupUser("zero@p3.local", "Zero Quota User", "password123", "", "")
	_, zeroKey := issueKey(zeroCli, "Zero Key")

	// Zero-quota default user gets 429 on shared model
	code, _ = callChat(zeroKey, "smart-auto", "blocked shared call")
	if code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 for 0-quota user on shared model, got %d", code)
	}
	// Before admin enables global BYOK, POST /me/byok fails with 403
	code, _ = zeroCli.do(t, "POST", "/me/byok", map[string]any{
		"name": "My OAI", "adapter_type": domain.ProtocolOpenAIChat, "base_url": byokUpstream.URL,
		"auth_type": domain.AuthTypeAPIKey, "api_key": "sk-user-personal-byok-key",
		"allowed_models": []string{"my-byok-gpt"}, "prefer_byok": true, "enabled": true,
	}, true)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 when byok_enabled=false, got %d", code)
	}

	// Admin enables BYOK globally
	code, _ = adminCli.do(t, "PUT", "/admin/auth/config", map[string]any{"byok_enabled": true}, true)
	if code != http.StatusOK {
		t.Fatalf("enable byok_enabled: %d", code)
	}

	// Zero-quota user registers BYOK key
	code, body = zeroCli.do(t, "POST", "/me/byok", map[string]any{
		"name": "My Personal OAI", "adapter_type": domain.ProtocolOpenAIChat, "base_url": byokUpstream.URL,
		"auth_type": domain.AuthTypeAPIKey, "api_key": "sk-user-personal-byok-key",
		"allowed_models": []string{"my-byok-gpt"}, "prefer_byok": true, "enabled": true,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create BYOK key failed: %d %s", code, body)
	}
	var createdBYOK domain.UserProviderKey
	_ = json.Unmarshal(body, &createdBYOK)

	// /v1/models lists the user's personal BYOK model!
	mreq, _ := http.NewRequest("GET", srv.URL+"/v1/models", nil)
	mreq.Header.Set("Authorization", "Bearer "+zeroKey)
	mresp, err := http.DefaultClient.Do(mreq)
	if err != nil {
		t.Fatalf("/v1/models err: %v", err)
	}
	mbody, _ := io.ReadAll(mresp.Body)
	_ = mresp.Body.Close()
	if mresp.StatusCode != 200 || !strings.Contains(string(mbody), `"my-byok-gpt"`) {
		t.Fatalf("expected my-byok-gpt in /v1/models, got %d %s", mresp.StatusCode, mbody)
	}

	// Invoke BYOK model as 0-quota user -> succeeds with 200, exempt from shared quota, records forced-logging body!
	code, body = callChat(zeroKey, "my-byok-gpt", "hello via BYOK")
	if code != http.StatusOK || !strings.Contains(string(body), "byok-ok") {
		t.Fatalf("BYOK call failed: %d %s", code, body)
	}
	if byokHits.Load() != 1 {
		t.Fatalf("expected byokHits=1, got %d", byokHits.Load())
	}

	// Check /me/usage: period_used_tokens == 0 (exempt!), byok_usage.total_requests == 1
	code, body = zeroCli.do(t, "GET", "/me/usage", nil, false)
	var usageResp struct {
		PeriodUsedTokens int64                   `json:"period_used_tokens"`
		BYOKUsage        repository.UsageSummary `json:"byok_usage"`
	}
	_ = json.Unmarshal(body, &usageResp)
	if code != 200 || usageResp.PeriodUsedTokens != 0 || usageResp.BYOKUsage.TotalRequests != 1 {
		t.Fatalf("unexpected BYOK usage split: code=%d period_used=%d byok=%+v", code, usageResp.PeriodUsedTokens, usageResp.BYOKUsage)
	}

	// Verify UserLogDTO exposes zero upstream provider info and forced logging captured BYOK body
	code, body = zeroCli.do(t, "GET", "/me/logs", nil, false)
	if strings.Contains(string(body), "provider_name") || strings.Contains(string(body), "upstream_model_id") {
		t.Fatalf("UserLogDTO leaked upstream metadata: %s", body)
	}
	var zeroLogs struct {
		Logs []domain.RequestLog `json:"logs"`
	}
	_ = json.Unmarshal(body, &zeroLogs)
	if len(zeroLogs.Logs) != 1 || !zeroLogs.Logs[0].IsBYOK || !zeroLogs.Logs[0].BodyLogged {
		t.Fatalf("expected 1 forced-logged BYOK entry, got %+v", zeroLogs.Logs)
	}
	byokLogID := zeroLogs.Logs[0].ID

	// IDOR checks: User B cannot modify/delete ZeroUser's BYOK key OR view ZeroUser's log body (404)
	code, _ = userBCli.do(t, "DELETE", "/me/byok/"+createdBYOK.ID.String(), nil, true)
	if code != http.StatusNotFound {
		t.Fatalf("IDOR delete BYOK expected 404, got %d", code)
	}
	code, _ = userBCli.do(t, "GET", "/me/logs/"+byokLogID.String()+"/body", nil, false)
	if code != http.StatusNotFound {
		t.Fatalf("IDOR view log body expected 404, got %d", code)
	}

	// =========================================================================
	// PILLAR 4: JSONL Dataset Export (with Masking Re-Application) & Admin Hard Delete
	// =========================================================================
	// Enable masking presets BEFORE export (stored payloads were previously unmasked!)
	code, _ = adminCli.do(t, "PUT", "/admin/settings", map[string]any{
		"masking_enabled": true,
		"masking_presets": map[string]bool{
			"llm_api_keys": true, "cloud_keys": true, "bearer_jwt": true,
			"password_assignment": true, "email": true, "phone": false,
		},
	}, true)
	if code != http.StatusOK {
		t.Fatalf("enable masking presets: %d", code)
	}

	// Export messages_jsonl with reapply_masking=true -> AKIAIOSFODNN7EXAMPLE and alice@secret.local MUST be masked!
	code, body = adminCli.do(t, "POST", "/admin/logs/export", map[string]any{
		"format": "messages_jsonl", "only_success": true, "exclude_soft_deleted": false, "reapply_masking": true,
	}, true)
	if code != http.StatusOK {
		t.Fatalf("export messages_jsonl failed: %d %s", code, body)
	}
	expStr := string(body)
	if strings.Contains(expStr, "AKIAIOSFODNN7EXAMPLE") || strings.Contains(expStr, "alice@secret.local") {
		t.Fatalf("expected secrets re-masked in messages_jsonl export, got: %s", expStr)
	}
	lines := strings.Split(strings.TrimSpace(expStr), "\n")
	if len(lines) < 3 {
		t.Fatalf("expected at least 3 exported JSONL records, got %d", len(lines))
	}
	for _, ln := range lines {
		var row map[string]any
		if err := json.Unmarshal([]byte(ln), &row); err != nil {
			t.Fatalf("invalid JSONL line: %v (%s)", err, ln)
		}
		if _, ok := row["messages"]; !ok {
			t.Fatalf("messages_jsonl missing messages array: %s", ln)
		}
	}

	// Export raw_trace_jsonl
	code, body = adminCli.do(t, "POST", "/admin/logs/export", map[string]any{
		"format": "raw_trace_jsonl", "only_success": true, "reapply_masking": true,
	}, true)
	if code != http.StatusOK || !strings.Contains(string(body), `"request_body"`) {
		t.Fatalf("export raw_trace_jsonl failed: %d %s", code, body)
	}

	// Hard Delete logAID & verify billing totals remain unchanged, body returns 404, audit log stores ONLY count & reason
	code, body = adminCli.do(t, "GET", "/admin/usage/summary", nil, false)
	var beforeSum struct {
		Summary repository.UsageSummary `json:"summary"`
	}
	_ = json.Unmarshal(body, &beforeSum)

	code, body = adminCli.do(t, "POST", "/admin/logs/hard-delete", map[string]any{
		"log_ids": []uuid.UUID{logAID},
		"reason":  "GDPR deletion request #42",
	}, true)
	if code != http.StatusOK || !strings.Contains(string(body), `"deleted_count":1`) {
		t.Fatalf("hard delete failed: %d %s", code, body)
	}
	code, _ = adminCli.do(t, "GET", "/admin/logs/"+logAID.String()+"/body", nil, false)
	if code != http.StatusNotFound {
		t.Fatalf("expected 404 after hard delete, got %d", code)
	}
	code, body = adminCli.do(t, "GET", "/admin/usage/summary", nil, false)
	var afterSum struct {
		Summary repository.UsageSummary `json:"summary"`
	}
	_ = json.Unmarshal(body, &afterSum)
	if afterSum.Summary.TotalTokens != beforeSum.Summary.TotalTokens || afterSum.Summary.TotalNanoUSD != beforeSum.Summary.TotalNanoUSD {
		t.Fatalf("hard delete altered billing summary: before=%+v after=%+v", beforeSum.Summary, afterSum.Summary)
	}
	code, body = adminCli.do(t, "GET", "/admin/audit-logs?limit=20", nil, false)
	if !strings.Contains(string(body), `"log.dataset_export"`) || !strings.Contains(string(body), `"log.admin_body_hard_delete"`) || !strings.Contains(string(body), "GDPR deletion request #42") {
		t.Fatalf("missing export or hard-delete audit logs: %s", body)
	}

	// =========================================================================
	// PILLAR 5: TOTP 2FA, Recovery Codes, Mandatory Enforcement & Admin Reset
	// =========================================================================
	code, _ = adminCli.do(t, "PUT", "/admin/auth/config", map[string]any{
		"totp_enabled":      true,
		"totp_admin_policy": "optional",
		"totp_user_policy":  "optional",
	}, true)
	if code != http.StatusOK {
		t.Fatalf("enable TOTP failed: %d", code)
	}

	// User A enrolls TOTP
	code, body = userACli.do(t, "POST", "/me/2fa/setup", nil, true)
	if code != http.StatusOK {
		t.Fatalf("setup TOTP failed: %d %s", code, body)
	}
	var setupResp struct {
		Secret     string `json:"secret"`
		OTPAuthURL string `json:"otpauth_url"`
	}
	_ = json.Unmarshal(body, &setupResp)
	otpNow, err := auth.GenerateTOTPCode(setupResp.Secret, time.Now().UTC())
	if err != nil {
		t.Fatalf("GenerateTOTPCode: %v", err)
	}
	code, body = userACli.do(t, "POST", "/me/2fa/verify", map[string]any{"code": otpNow}, true)
	if code != http.StatusOK {
		t.Fatalf("verify TOTP failed: %d %s", code, body)
	}
	var verifyResp struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(body, &verifyResp)
	if len(verifyResp.RecoveryCodes) != 8 {
		t.Fatalf("expected 8 recovery codes, got %d", len(verifyResp.RecoveryCodes))
	}

	// Login as User A -> gets mfa_required=true -> verify with recovery code #0 (succeeds) -> reuse #0 (fails 401!)
	loginCli := newSessionClient(srv.URL)
	code, body = loginCli.do(t, "POST", "/api/auth/login", map[string]any{"email": "usera@p3.local", "password": "password123"}, false)
	var mfaLogin struct {
		MFARequired bool   `json:"mfa_required"`
		MFAToken    string `json:"mfa_token"`
	}
	_ = json.Unmarshal(body, &mfaLogin)
	if code != 200 || !mfaLogin.MFARequired || mfaLogin.MFAToken == "" {
		t.Fatalf("expected mfa_required=true on TOTP login: %d %s", code, body)
	}
	code, body = loginCli.do(t, "POST", "/api/auth/login/2fa", map[string]any{
		"mfa_token": mfaLogin.MFAToken,
		"code":      verifyResp.RecoveryCodes[0],
	}, false)
	if code != http.StatusOK {
		t.Fatalf("login/2fa with recovery code #0 failed: %d %s", code, body)
	}
	// Second login attempting to reuse consumed recovery code #0 MUST fail (401)!
	loginCli2 := newSessionClient(srv.URL)
	_, body = loginCli2.do(t, "POST", "/api/auth/login", map[string]any{"email": "usera@p3.local", "password": "password123"}, false)
	_ = json.Unmarshal(body, &mfaLogin)
	code, _ = loginCli2.do(t, "POST", "/api/auth/login/2fa", map[string]any{
		"mfa_token": mfaLogin.MFAToken,
		"code":      verifyResp.RecoveryCodes[0],
	}, false)
	if code != http.StatusUnauthorized {
		t.Fatalf("reusing consumed recovery code expected 401, got %d", code)
	}

	// Mandatory user 2FA policy blocks unenrolled User B on /me/keys (403 totp_enrollment_required)
	// while User B's existing Router API Key STILL works on /v1/chat/completions!
	code, _ = adminCli.do(t, "PUT", "/admin/auth/config", map[string]any{"totp_user_policy": "required"}, true)
	if code != http.StatusOK {
		t.Fatalf("set totp_user_policy=required: %d", code)
	}
	code, body = userBCli.do(t, "GET", "/me/keys", nil, false)
	if code != http.StatusForbidden || !strings.Contains(string(body), "totp_enrollment_required") {
		t.Fatalf("expected 403 totp_enrollment_required for unenrolled User B, got %d %s", code, body)
	}
	code, _ = callChat(keyB, "smart-auto", "api key works during mandatory 2fa")
	if code != http.StatusOK {
		t.Fatalf("expected API key call to remain unaffected during mandatory 2FA, got %d", code)
	}

	// Admin resets User A's 2FA -> password login no longer prompts MFA!
	code, _ = adminCli.do(t, "POST", "/admin/users/"+userA.ID.String()+"/reset-2fa", nil, true)
	if code != http.StatusOK {
		t.Fatalf("admin reset-2fa failed: %d", code)
	}
	_, _ = adminCli.do(t, "PUT", "/admin/auth/config", map[string]any{"totp_user_policy": "optional"}, true)
	loginCli3 := newSessionClient(srv.URL)
	code, body = loginCli3.do(t, "POST", "/api/auth/login", map[string]any{"email": "usera@p3.local", "password": "password123"}, false)
	if code != 200 || strings.Contains(string(body), `"mfa_required":true`) {
		t.Fatalf("expected normal login after admin reset-2fa, got %d %s", code, body)
	}

	// =========================================================================
	// PILLAR 6: Invites, Domain Restriction, Mock SMTP, OIDC, SAML & Admin CIDR
	// =========================================================================
	// 6a. Invite link works even when self_signup_enabled=false & assigns group + initial topup
	code, _ = adminCli.do(t, "PUT", "/admin/auth/config", map[string]any{"self_signup_enabled": false}, true)
	if code != http.StatusOK {
		t.Fatalf("disable self signup: %d", code)
	}
	pubCli := newSessionClient(srv.URL)
	code, _ = pubCli.do(t, "POST", "/api/auth/signup", map[string]any{
		"email": "blocked@corp.local", "display_name": "Blocked", "password": "password123",
	}, false)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 signup without invite when disabled, got %d", code)
	}

	code, body = adminCli.do(t, "POST", "/admin/invites", map[string]any{
		"policy_group_id":        groupA.ID,
		"initial_topup_tokens":   5000,
		"initial_topup_nano_usd": 2_000_000_000,
		"invited_email":          "invited@corp.local",
		"max_uses":               1,
		"expires_in_hours":       24,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create invite failed: %d %s", code, body)
	}
	var invResp struct {
		Invite domain.InviteLink `json:"invite"`
	}
	_ = json.Unmarshal(body, &invResp)

	invitedCli, invitedUser := signupUser("invited@corp.local", "Invited User", "password123", invResp.Invite.Code, "")
	if invitedUser.PolicyGroupID != groupA.ID {
		t.Fatalf("expected invited user in GroupA (%s), got %s", groupA.ID, invitedUser.PolicyGroupID)
	}
	code, body = invitedCli.do(t, "GET", "/me/usage", nil, false)
	if code != 200 || !strings.Contains(string(body), `"topup_tokens":5000`) || !strings.Contains(string(body), `"topup_tokens_total":5000`) || !strings.Contains(string(body), `"topup_nano_usd":2000000000`) {
		t.Fatalf("expected initial invite topup credit on invited user: %d %s", code, body)
	}

	// 6b. Domain restriction + Mock SMTP + Email Verification Code
	smtpHost, smtpPort, getSMTPMsgs := startMockSMTPServer(t)
	code, body = adminCli.do(t, "PUT", "/admin/auth/config", map[string]any{
		"self_signup_enabled":         true,
		"domain_restriction_enabled":  true,
		"allowed_email_domains":       []string{"corp.local"},
		"smtp_enabled":                true,
		"email_verification_required": true,
		"smtp_config": map[string]any{
			"host":         smtpHost,
			"port":         smtpPort,
			"tls_mode":     "none",
			"from_address": "noreply@corp.local",
			"from_name":    "AI Router",
		},
	}, true)
	if code != http.StatusOK {
		t.Fatalf("configure SMTP + domain restriction failed: %d %s", code, body)
	}

	// Test SMTP delivery
	code, body = adminCli.do(t, "POST", "/admin/auth/smtp/test", map[string]any{"to_email": "ops@corp.local"}, true)
	if code != http.StatusOK {
		t.Fatalf("test SMTP failed: %d %s", code, body)
	}
	if len(getSMTPMsgs()) < 1 {
		t.Fatalf("expected mock SMTP server to receive test email")
	}

	// Non-allowed domain rejected on verification code & signup (403)
	code, _ = pubCli.do(t, "POST", "/api/auth/send-verification-code", map[string]any{"email": "outsider@other.com"}, false)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 domain_not_allowed for outsider@other.com, got %d", code)
	}

	// Allowed domain receives 6-digit verification code via mock SMTP and completes signup!
	code, body = pubCli.do(t, "POST", "/api/auth/send-verification-code", map[string]any{"email": "verified@corp.local"}, false)
	if code != http.StatusOK {
		t.Fatalf("send-verification-code failed: %d %s", code, body)
	}
	smtpMsgs := getSMTPMsgs()
	lastMail := smtpMsgs[len(smtpMsgs)-1]
	codeMatch := regexp.MustCompile(`\b(\d{6})\b`).FindStringSubmatch(lastMail)
	if len(codeMatch) < 2 {
		t.Fatalf("could not extract 6-digit code from SMTP body: %s", lastMail)
	}
	_, _ = signupUser("verified@corp.local", "Verified Corp User", "password123", "", codeMatch[1])

	// 6c. OIDC Discovery + PKCE + JWKS RS256 callback
	oidcPriv, _, _ := generateTestRSACert(t)
	const oidcKID = "oidc-key-1"
	var (
		oidcMu        sync.Mutex
		capturedNonce string
	)
	var oidcSrv *httptest.Server
	oidcSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 oidcSrv.URL,
				"authorization_endpoint": oidcSrv.URL + "/authorize",
				"token_endpoint":         oidcSrv.URL + "/token",
				"jwks_uri":               oidcSrv.URL + "/jwks",
			})
		case "/jwks":
			pub := &oidcPriv.PublicKey
			eBytes := big.NewInt(int64(pub.E)).Bytes()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []map[string]any{{
					"kty": "RSA",
					"kid": oidcKID,
					"alg": "RS256",
					"use": "sig",
					"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(eBytes),
				}},
			})
		case "/token":
			oidcMu.Lock()
			nonce := capturedNonce
			oidcMu.Unlock()
			idTok := signTestRS256JWT(t, oidcPriv, oidcKID, map[string]any{
				"iss":            oidcSrv.URL,
				"sub":            "oidc-sub-999",
				"aud":            "ai-router-client",
				"email":          "sso.oidc@corp.local",
				"email_verified": true,
				"name":           "OIDC Corp User",
				"nonce":          nonce,
				"exp":            time.Now().UTC().Add(10 * time.Minute).Unix(),
				"iat":            time.Now().UTC().Unix(),
			})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "mock-access",
				"id_token":     idTok,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer oidcSrv.Close()

	code, body = adminCli.do(t, "PUT", "/admin/auth/config", map[string]any{
		"oidc_enabled": true,
		"oidc_config": map[string]any{
			"provider_name":     "Corp OIDC",
			"issuer_url":        oidcSrv.URL,
			"client_id":         "ai-router-client",
			"scopes":            "openid email profile",
			"redirect_url":      srv.URL + "/api/auth/sso/oidc/callback",
			"auto_create_users": true,
		},
		"oidc_client_secret": "oidc-super-secret",
	}, true)
	if code != http.StatusOK {
		t.Fatalf("save OIDC config failed: %d %s", code, body)
	}
	code, body = adminCli.do(t, "POST", "/admin/auth/oidc/test", map[string]any{}, true)
	if code != http.StatusOK || !strings.Contains(string(body), `"jwks_count":1`) {
		t.Fatalf("test OIDC failed: %d %s", code, body)
	}

	// Start OIDC login (do not follow redirect automatically so we inspect state + nonce)
	oidcJar, _ := cookiejar.New(nil)
	noRedirCli := &http.Client{
		Jar: oidcJar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	startResp, err := noRedirCli.Get(srv.URL + "/api/auth/sso/oidc/start")
	if err != nil {
		t.Fatalf("oidc start err: %v", err)
	}
	_ = startResp.Body.Close()
	if startResp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 on OIDC start, got %d", startResp.StatusCode)
	}
	loc, _ := url.Parse(startResp.Header.Get("Location"))
	state := loc.Query().Get("state")
	oidcMu.Lock()
	capturedNonce = loc.Query().Get("nonce")
	oidcMu.Unlock()

	cbResp, err := noRedirCli.Get(srv.URL + "/api/auth/sso/oidc/callback?state=" + url.QueryEscape(state) + "&code=mock-auth-code")
	if err != nil {
		t.Fatalf("oidc callback err: %v", err)
	}
	_ = cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusFound || cbResp.Header.Get("Location") != "/" {
		t.Fatalf("expected 302 -> / on OIDC callback, got %d %s", cbResp.StatusCode, cbResp.Header.Get("Location"))
	}
	// Verify session cookie works on /me/profile & user is in default 'user' group (0 quota!)
	profResp, err := noRedirCli.Get(srv.URL + "/me/profile")
	if err != nil {
		t.Fatalf("oidc profile err: %v", err)
	}
	profBody, _ := io.ReadAll(profResp.Body)
	_ = profResp.Body.Close()
	if profResp.StatusCode != 200 || !strings.Contains(string(profBody), "sso.oidc@corp.local") || !strings.Contains(string(profBody), `"slug":"user"`) {
		t.Fatalf("expected auto-provisioned OIDC user in default user group: %d %s", profResp.StatusCode, profBody)
	}

	// 6d. SAML 2.0 Metadata + Valid Signed Assertion + Tampered Assertion Rejection
	samlPriv, samlCertPEM, samlCertB64 := generateTestRSACert(t)
	idpMetadataXML := fmt.Sprintf(`<md:EntityDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata" xmlns:ds="http://www.w3.org/2000/09/xmldsig#" entityID="https://idp.corp.local/saml">
  <md:IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">
    <md:KeyDescriptor use="signing"><ds:KeyInfo><ds:X509Data><ds:X509Certificate>%s</ds:X509Certificate></ds:X509Data></ds:KeyInfo></md:KeyDescriptor>
    <md:SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="https://idp.corp.local/sso"/>
  </md:IDPSSODescriptor>
</md:EntityDescriptor>`, samlCertB64)

	code, body = adminCli.do(t, "PUT", "/admin/auth/config", map[string]any{
		"saml_enabled": true,
		"saml_config": map[string]any{
			"provider_name":     "Corp SAML",
			"sp_entity_id":      srv.URL + "/api/auth/sso/saml/metadata",
			"acs_url":           srv.URL + "/api/auth/sso/saml/acs",
			"idp_metadata_xml":  idpMetadataXML,
			"idp_cert_pem":      samlCertPEM,
			"attr_email":        "email",
			"attr_name":         "name",
			"auto_create_users": true,
		},
	}, true)
	if code != http.StatusOK {
		t.Fatalf("save SAML config failed: %d %s", code, body)
	}
	code, body = adminCli.do(t, "POST", "/admin/auth/saml/test", map[string]any{}, true)
	if code != http.StatusOK || !strings.Contains(string(body), `"valid":true`) {
		t.Fatalf("test SAML failed: %d %s", code, body)
	}

	// SP Metadata XML endpoint
	metaResp, err := http.Get(srv.URL + "/api/auth/sso/saml/metadata")
	if err != nil {
		t.Fatalf("saml metadata err: %v", err)
	}
	metaBody, _ := io.ReadAll(metaResp.Body)
	_ = metaResp.Body.Close()
	if metaResp.StatusCode != 200 || !strings.Contains(string(metaBody), "SPSSODescriptor") {
		t.Fatalf("expected valid SP metadata XML: %d %s", metaResp.StatusCode, metaBody)
	}

	nowUTC := time.Now().UTC()
	unsignedSAML := fmt.Sprintf(`<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="_resp_1" Version="2.0" IssueInstant="%s"><samlp:Status><samlp:StatusCode Value="urn:oasis:names:tc:SAML:2.0:status:Success"/></samlp:Status><saml:Assertion ID="_assert_1" Version="2.0" IssueInstant="%s"><saml:Issuer>https://idp.corp.local/saml</saml:Issuer><saml:Subject><saml:NameID>sso.saml@corp.local</saml:NameID><saml:SubjectConfirmation Method="urn:oasis:names:tc:SAML:2.0:cm:bearer"><saml:SubjectConfirmationData Recipient="%s/api/auth/sso/saml/acs" NotOnOrAfter="%s"/></saml:SubjectConfirmation></saml:Subject><saml:Conditions NotBefore="%s" NotOnOrAfter="%s"><saml:AudienceRestriction><saml:Audience>%s/api/auth/sso/saml/metadata</saml:Audience></saml:AudienceRestriction></saml:Conditions><saml:AttributeStatement><saml:Attribute Name="email"><saml:AttributeValue>sso.saml@corp.local</saml:AttributeValue></saml:Attribute><saml:Attribute Name="name"><saml:AttributeValue>SAML Corp User</saml:AttributeValue></saml:Attribute></saml:AttributeStatement></saml:Assertion></samlp:Response>`,
		nowUTC.Format(time.RFC3339),
		nowUTC.Format(time.RFC3339),
		srv.URL,
		nowUTC.Add(5*time.Minute).Format(time.RFC3339),
		nowUTC.Add(-time.Minute).Format(time.RFC3339),
		nowUTC.Add(5*time.Minute).Format(time.RFC3339),
		srv.URL,
	)
	signedSAML, err := auth.SignSAMLElementRSA([]byte(unsignedSAML), "_resp_1", samlPriv)
	if err != nil {
		t.Fatalf("SignSAMLElementRSA: %v", err)
	}

	// Valid signed SAML POST -> 302 + valid session cookie!
	samlJar, _ := cookiejar.New(nil)
	samlCli := &http.Client{
		Jar: samlJar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	form := url.Values{"SAMLResponse": {base64.StdEncoding.EncodeToString(signedSAML)}}
	acsReq, _ := http.NewRequest("POST", srv.URL+"/api/auth/sso/saml/acs", strings.NewReader(form.Encode()))
	acsReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	acsResp, err := samlCli.Do(acsReq)
	if err != nil {
		t.Fatalf("SAML ACS valid err: %v", err)
	}
	_ = acsResp.Body.Close()
	if acsResp.StatusCode != http.StatusFound || acsResp.Header.Get("Location") != "/" {
		t.Fatalf("expected 302 -> / on valid SAML ACS, got %d %s", acsResp.StatusCode, acsResp.Header.Get("Location"))
	}
	sProfResp, _ := samlCli.Get(srv.URL + "/me/profile")
	sProfBody, _ := io.ReadAll(sProfResp.Body)
	_ = sProfResp.Body.Close()
	if sProfResp.StatusCode != 200 || !strings.Contains(string(sProfBody), "sso.saml@corp.local") {
		t.Fatalf("expected authenticated SAML profile, got %d %s", sProfResp.StatusCode, sProfBody)
	}

	// Tampered SAML assertion (modify email after signing) MUST be rejected (401)!
	tamperedSAML := strings.Replace(string(signedSAML), "sso.saml@corp.local", "admin@p3.local", 1)
	tamperedForm := url.Values{"SAMLResponse": {base64.StdEncoding.EncodeToString([]byte(tamperedSAML))}}
	tampReq, _ := http.NewRequest("POST", srv.URL+"/api/auth/sso/saml/acs", strings.NewReader(tamperedForm.Encode()))
	tampReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tampReq.Header.Set("Accept", "application/json")
	tampResp, err := http.DefaultClient.Do(tampReq)
	if err != nil {
		t.Fatalf("SAML ACS tampered err: %v", err)
	}
	tampBody, _ := io.ReadAll(tampResp.Body)
	_ = tampResp.Body.Close()
	if tampResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on tampered SAML XML signature, got %d %s", tampResp.StatusCode, tampBody)
	}

	// 6e. Admin Network Separation (internal_only CIDR filter)
	code, body = adminCli.do(t, "PUT", "/admin/settings", map[string]any{
		"admin_network_mode":  "internal_only",
		"admin_allowed_cidrs": []string{"10.255.255.1/32"}, // excludes 127.0.0.1!
	}, true)
	if code != http.StatusOK {
		t.Fatalf("set internal_only CIDR failed: %d %s", code, body)
	}
	code, body = adminCli.do(t, "GET", "/admin/settings", nil, false)
	if code != http.StatusForbidden || !strings.Contains(string(body), "admin_network_restricted") {
		t.Fatalf("expected 403 admin_network_restricted on /admin/settings from 127.0.0.1, got %d %s", code, body)
	}
	// Public gateway /v1/models remains completely unaffected!
	mreq2, _ := http.NewRequest("GET", srv.URL+"/v1/models", nil)
	mreq2.Header.Set("Authorization", "Bearer "+keyA)
	mresp2, err := http.DefaultClient.Do(mreq2)
	if err != nil {
		t.Fatalf("/v1/models after CIDR err: %v", err)
	}
	_ = mresp2.Body.Close()
	if mresp2.StatusCode != http.StatusOK {
		t.Fatalf("expected /v1/models 200 even under admin internal_only mode, got %d", mresp2.StatusCode)
	}
}
