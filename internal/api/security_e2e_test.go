package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/api"
	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/db"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/gateway"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
)

type apiSessionClient struct {
	client    *http.Client
	baseURL   string
	csrfToken string
}

func newSessionClient(baseURL string) *apiSessionClient {
	jar, _ := cookiejar.New(nil)
	return &apiSessionClient{
		client:  &http.Client{Jar: jar, Timeout: 10 * time.Second},
		baseURL: baseURL,
	}
}

func (c *apiSessionClient) do(t *testing.T, method, path string, body any, sendCSRF bool) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.baseURL+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if sendCSRF && c.csrfToken != "" {
		req.Header.Set(api.CSRFHeaderName, c.csrfToken)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s error: %v", method, path, err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, b
}

func TestSecurityIDORCSRFCrossZoneAndAdminSeparation(t *testing.T) {
	t.Setenv("PROVIDER_ALLOWED_PRIVATE_CIDRS", "127.0.0.1/32,::1/128")

	ctx := context.Background()
	pool, err := db.OpenIsolatedTestDB(ctx)
	if errors.Is(err, db.ErrTestDatabaseNotConfigured) {
		t.Skip("TEST_DATABASE_URL is not set; skipping isolated database test")
	}
	if err != nil {
		t.Fatalf("OpenIsolatedTestDB error: %v", err)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate error: %v", err)
	}
	err = db.ResetTestDatabase(ctx, pool, `
		TRUNCATE users, sessions, api_keys, user_balances, quota_usage_periods,
		         balance_ledger, request_logs, audit_logs, virtual_models,
		         upstream_models, provider_instances, policy_group_models,
		         conversation_bodies, response_states, user_legal_consents,
		         billing_reservations
		RESTART IDENTITY CASCADE;
		DELETE FROM policy_groups WHERE is_system = false;
		UPDATE policy_groups
		SET quota_mode='tokens', quota_limit=0, reset_cycle='monthly_day', reset_day=1, allow_all_models=true,
		    log_force_override=NULL, log_user_choice_override=NULL, log_self_view_override=NULL, log_self_delete_override=NULL, log_self_usage_override=NULL
		WHERE slug='user';
		UPDATE system_settings SET value_json='true'::jsonb WHERE key IN ('self_signup_enabled','log_user_opt_in_allowed','log_self_view_allowed','log_self_delete_allowed','log_self_usage_allowed');
		UPDATE system_settings SET value_json='false'::jsonb WHERE key IN ('log_force_enabled','masking_enabled','legal_enabled');
		UPDATE system_settings SET value_json='0'::jsonb WHERE key='log_retention_days';
	`)
	if err != nil {
		t.Fatalf("reset db: %v", err)
	}

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 21)
	}
	cipher, _ := crypto.NewCipher(key)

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
	resolver := routing.NewResolver(providerRepo, cipher)
	gw := gateway.NewHandler(authSvc, billingSvc, resolver, settingsRepo, logRepo, storage.NewMemoryRateLimiter(), 30*time.Second).WithProviderAllowedPrivateCIDRs([]string{"127.0.0.1/32", "::1/128"})

	deps := api.RouterDeps{
		MW:      api.NewMiddleware(authSvc, false),
		Auth:    api.NewAuthHandlers(authSvc, false),
		Me:      api.NewMeHandlers(authSvc, keyRepo, billingRepo, settingsRepo, logRepo, providerRepo),
		Admin:   api.NewAdminHandlers(settingsRepo, providerRepo, groupRepo, userRepo, keyRepo, billingSvc, billingRepo, logRepo, billing.NewExchangeRateRefresher(settingsRepo, ""), cipher),
		Gateway: gw,
	}

	// Mock upstream
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","usage":{"prompt_tokens":5,"completion_tokens":5}}`))
	}))
	defer upSrv.Close()

	mainSrv := httptest.NewServer(api.BuildMainRouter(deps, true))
	defer mainSrv.Close()

	// Admin signs up first
	adminCli := newSessionClient(mainSrv.URL)
	code, body := adminCli.do(t, "POST", "/api/auth/signup", map[string]string{
		"email": "admin@sec.local", "display_name": "Admin", "password": "password123",
	}, false)
	if code != http.StatusCreated {
		t.Fatalf("admin signup failed: %d %s", code, body)
	}
	var authResp struct {
		User      domain.User `json:"user"`
		CSRFToken string      `json:"csrf_token"`
	}
	_ = json.Unmarshal(body, &authResp)
	adminCli.csrfToken = authResp.CSRFToken

	// User B and User C sign up
	userB := newSessionClient(mainSrv.URL)
	code, body = userB.do(t, "POST", "/api/auth/signup", map[string]string{
		"email": "b@sec.local", "display_name": "B", "password": "password123",
	}, false)
	if code != http.StatusCreated {
		t.Fatalf("user B signup failed: %d %s", code, body)
	}
	_ = json.Unmarshal(body, &authResp)
	userB.csrfToken = authResp.CSRFToken
	userBID := authResp.User.ID

	userC := newSessionClient(mainSrv.URL)
	code, body = userC.do(t, "POST", "/api/auth/signup", map[string]string{
		"email": "c@sec.local", "display_name": "C", "password": "password123",
	}, false)
	if code != http.StatusCreated {
		t.Fatalf("user C signup failed: %d %s", code, body)
	}
	_ = json.Unmarshal(body, &authResp)
	userC.csrfToken = authResp.CSRFToken

	// Admin configures provider, upstream model, virtual model, and tops up User B
	code, body = adminCli.do(t, "POST", "/admin/providers", map[string]any{
		"name":         "secret-provider-name",
		"adapter_type": domain.ProtocolOpenAIChat,
		"base_url":     upSrv.URL,
		"auth_type":    domain.AuthTypeAPIKey,
		"credentials":  map[string]string{"api_key": "sk-secret-provider"},
		"enabled":      true,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create provider failed: %d %s", code, body)
	}
	var pi domain.ProviderInstance
	_ = json.Unmarshal(body, &pi)
	if strings.Contains(string(body), "sk-secret-provider") {
		t.Fatal("provider secret leaked in API response!")
	}

	code, body = adminCli.do(t, "POST", "/admin/upstream-models", map[string]any{
		"provider_instance_id": pi.ID,
		"upstream_model_id":    "secret-upstream-model-v9",
		"display_name":         "Secret Upstream",
		"enabled":              true,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create upstream model failed: %d %s", code, body)
	}
	var um domain.UpstreamModel
	_ = json.Unmarshal(body, &um)

	code, body = adminCli.do(t, "POST", "/admin/virtual-models", map[string]any{
		"name":    "public-model",
		"enabled": true,
		"targets": []map[string]any{{"upstream_model_id": um.ID, "priority": 1, "weight": 100, "enabled": true}},
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create virtual model failed: %d %s", code, body)
	}

	code, _ = adminCli.do(t, "POST", "/admin/users/"+userBID.String()+"/topup", map[string]any{
		"delta_tokens": 50000, "memo": "grant",
	}, true)
	if code != http.StatusOK {
		t.Fatalf("topup user B failed: %d", code)
	}

	// User B creates API key B1 (missing CSRF should be rejected with 403!)
	code, _ = userB.do(t, "POST", "/me/keys", map[string]any{"name": "b1"}, false)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF token, got %d", code)
	}
	code, body = userB.do(t, "POST", "/me/keys", map[string]any{"name": "b1"}, true)
	if code != http.StatusCreated {
		t.Fatalf("create key B1 failed: %d %s", code, body)
	}
	var keyResp struct {
		Key    domain.APIKey `json:"key"`
		RawKey string        `json:"raw_key"`
	}
	_ = json.Unmarshal(body, &keyResp)

	// User B calls gateway with B1
	gwReq, _ := http.NewRequest("POST", mainSrv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"public-model","messages":[]}`))
	gwReq.Header.Set("Authorization", "Bearer "+keyResp.RawKey)
	gwResp, err := http.DefaultClient.Do(gwReq)
	if err != nil || gwResp.StatusCode != 200 {
		t.Fatalf("gateway call failed: err=%v resp=%v", err, gwResp)
	}
	_ = gwResp.Body.Close()

	// Security Check 1: User B views /me/logs -> MUST NOT contain secret-provider-name or secret-upstream-model-v9!
	code, body = userB.do(t, "GET", "/me/logs", nil, false)
	if code != 200 {
		t.Fatalf("User B /me/logs failed: %d %s", code, body)
	}
	logStr := string(body)
	if !strings.Contains(logStr, "public-model") ||
		strings.Contains(logStr, "secret-provider-name") ||
		strings.Contains(logStr, "secret-upstream-model-v9") ||
		strings.Contains(logStr, "provider_instance_id") ||
		strings.Contains(logStr, "provider_name") ||
		strings.Contains(logStr, "upstream_model_id") {
		t.Fatalf("User /me/logs leaked internal routing info: %s", logStr)
	}

	// Security Check 2 (IDOR): User C tries to revoke B1 and filter logs by B1 -> both 404!
	code, _ = userC.do(t, "DELETE", "/me/keys/"+keyResp.Key.ID.String(), nil, true)
	if code != http.StatusNotFound {
		t.Fatalf("IDOR DELETE /me/keys/{B1} expected 404, got %d", code)
	}
	code, _ = userC.do(t, "GET", "/me/logs?api_key_id="+keyResp.Key.ID.String(), nil, false)
	if code != http.StatusNotFound {
		t.Fatalf("IDOR GET /me/logs?api_key_id={B1} expected 404, got %d", code)
	}

	// Security Check 3: User B cannot call /admin/* endpoints -> 403
	for _, path := range []string{"/admin/users", "/admin/logs", "/admin/providers", "/admin/settings"} {
		code, _ = userB.do(t, "GET", path, nil, false)
		if code != http.StatusForbidden {
			t.Fatalf("expected 403 for user B on %s, got %d", path, code)
		}
	}

	// Security Check 4: API Key cannot access /me/* or /admin/* -> 401
	for _, path := range []string{"/me/profile", "/me/keys", "/me/logs", "/admin/users"} {
		req, _ := http.NewRequest("GET", mainSrv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+keyResp.RawKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("api key check %s error: %v", path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("API key on %s expected 401, got %d", path, resp.StatusCode)
		}
	}

	// Security Check 5: Web session cookie cannot access /v1/models -> 401
	code, _ = userB.do(t, "GET", "/v1/models", nil, false)
	if code != http.StatusUnauthorized {
		t.Fatalf("session cookie on /v1/models expected 401, got %d", code)
	}

	// Security Check 6: Privilege escalation prevention on /admin/policy-groups
	code, body = adminCli.do(t, "POST", "/admin/policy-groups", map[string]any{
		"slug":                "group-editor",
		"name":                "Group Editor",
		"quota_mode":          "unlimited",
		"reset_cycle":         "never",
		"reset_day":           1,
		"reset_interval_days": 30,
		"permissions":         []string{domain.PermAdminGroups},
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create group-editor failed: %d %s", code, body)
	}
	var geGroup domain.PolicyGroup
	_ = json.Unmarshal(body, &geGroup)
	code, _ = adminCli.do(t, "PATCH", "/admin/users/"+userBID.String(), map[string]any{
		"policy_group_id": geGroup.ID,
		"is_active":       true,
	}, true)
	if code != http.StatusOK {
		t.Fatalf("assign group-editor failed: %d", code)
	}
	code, _ = userB.do(t, "POST", "/admin/policy-groups", map[string]any{
		"slug":                "escalated",
		"name":                "Escalated",
		"quota_mode":          "unlimited",
		"reset_cycle":         "never",
		"reset_day":           1,
		"reset_interval_days": 30,
		"permissions":         []string{domain.PermAdminGroups, domain.PermAdminBilling},
	}, true)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 privilege escalation block, got %d", code)
	}

	// Security Check 7: Separate admin port routing (mountAdmin=false hides /admin/* on main router)
	splitMain := httptest.NewServer(api.BuildMainRouter(deps, false))
	defer splitMain.Close()
	splitAdmin := httptest.NewServer(api.BuildAdminRouter(deps))
	defer splitAdmin.Close()

	splitMainCli := newSessionClient(splitMain.URL)
	splitMainCli.do(t, "POST", "/api/auth/login", map[string]string{"email": "admin@sec.local", "password": "password123"}, false)
	code, _ = splitMainCli.do(t, "GET", "/admin/users", nil, false)
	if code != http.StatusNotFound {
		t.Fatalf("expected 404 for /admin/users on split main router, got %d", code)
	}

	splitAdminCli := newSessionClient(splitAdmin.URL)
	_, bLogin := splitAdminCli.do(t, "POST", "/api/auth/login", map[string]string{"email": "admin@sec.local", "password": "password123"}, false)
	_ = json.Unmarshal(bLogin, &authResp)
	code, _ = splitAdminCli.do(t, "GET", "/admin/users", nil, false)
	if code != http.StatusOK {
		t.Fatalf("expected 200 on split admin router, got %d", code)
	}
}
