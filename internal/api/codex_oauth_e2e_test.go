package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/api"
	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/codex"
	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/db"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/gateway"
	"github.com/Hemmin-AI/AI-Routing-server/internal/legal"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
)

const manualCodexRedirectURI = "http://127.0.0.1:1455/auth/callback"

func sha256RawURL(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func codexTestJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal jwt claims: %v", err)
	}
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
}

func TestCodexOAuthLoginDiscoveryRelayRefreshAndLogout(t *testing.T) {
	t.Setenv("PROVIDER_ALLOWED_PRIVATE_CIDRS", "127.0.0.1/32,::1/128")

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
		key[i] = byte(i + 111)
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
	retWorker := logging.NewRetentionWorker(settingsRepo, logRepo, stateRepo, bodyStore).WithChallenges(phase3AuthRepo)

	exp := time.Now().UTC().Add(time.Hour)
	loginAccess := codexTestJWT(t, map[string]any{
		"exp":   exp.Unix(),
		"email": "codex@example.com",
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-e2e",
			"chatgpt_plan_type":  "plus",
		},
	})
	refreshedExp := time.Now().UTC().Add(2 * time.Hour)
	refreshedAccess := codexTestJWT(t, map[string]any{
		"exp":   refreshedExp.Unix(),
		"email": "codex@example.com",
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-e2e",
			"chatgpt_plan_type":  "plus",
		},
	})
	loginIDToken := codexTestJWT(t, map[string]any{
		"email": "codex@example.com",
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-e2e",
			"chatgpt_plan_type":  "plus",
		},
	})

	var (
		tokenMu       sync.Mutex
		tokenGrants   []map[string]any
		refreshCount  atomic.Int32
		callbackState string
	)
	var tokenSrv *httptest.Server
	tokenSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/accounts/deviceauth/usercode" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"device_auth_id":"dev-e2e","user_code":"E2E-DEVCODE","interval":"0"}`))
			return
		}
		if r.URL.Path == "/api/accounts/deviceauth/token" {
			w.Header().Set("Content-Type", "application/json")
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["device_auth_id"] != "dev-e2e" || body["user_code"] != "E2E-DEVCODE" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_request"}`))
				return
			}
			_, _ = w.Write([]byte(`{"authorization_code":"device-code-e2e","code_challenge":"device-challenge-e2e","code_verifier":"device-verifier-e2e"}`))
			return
		}
		if r.URL.Path != "/oauth/token" || r.Method != http.MethodPost {
			http.Error(w, "unexpected endpoint", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			tokenMu.Lock()
			tokenGrants = append(tokenGrants, body)
			tokenMu.Unlock()
			if body["grant_type"] != "refresh_token" || body["refresh_token"] != "rt-1" || body["client_id"] != "test-client" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			refreshCount.Add(1)
			_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"rt-2","token_type":"Bearer","expires_in":7200}`, refreshedAccess)
			return
		}
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		form := map[string]any{
			"grant_type":    r.Form.Get("grant_type"),
			"client_id":     r.Form.Get("client_id"),
			"code":          r.Form.Get("code"),
			"redirect_uri":  r.Form.Get("redirect_uri"),
			"code_verifier": r.Form.Get("code_verifier"),
		}
		tokenMu.Lock()
		tokenGrants = append(tokenGrants, form)
		tokenMu.Unlock()
		// Verify PKCE: S256(code_verifier) must equal the challenge from the authorize URL.
		sum := sha256RawURL(r.Form.Get("code_verifier"))
		redirectOK := strings.HasSuffix(r.Form.Get("redirect_uri"), "/api/codex/oauth/callback") ||
			r.Form.Get("redirect_uri") == manualCodexRedirectURI ||
			r.Form.Get("redirect_uri") == tokenSrv.URL+"/deviceauth/callback"
		deviceCodeOK := r.Form.Get("code") == "device-code-e2e" &&
			r.Form.Get("code_verifier") == "device-verifier-e2e" &&
			r.Form.Get("redirect_uri") == tokenSrv.URL+"/deviceauth/callback"
		authCodeOK := r.Form.Get("code") == "auth-code-e2e" && sum == callbackState
		if r.Form.Get("grant_type") != "authorization_code" ||
			r.Form.Get("client_id") != "test-client" ||
			!(deviceCodeOK || authCodeOK) ||
			!redirectOK {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_request"}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"rt-1","id_token":%q,"token_type":"Bearer","expires_in":3600}`,
			loginAccess, loginIDToken)
	}))
	defer tokenSrv.Close()

	var (
		backendMu      sync.Mutex
		backendCalls   int
		backendAuth    []string
		backendHeaders []http.Header
		backendBodies  []map[string]any
	)
	codexSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/backend-api/codex/models":
			if r.Header.Get("Authorization") != "Bearer "+loginAccess {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.URL.Query().Get("client_version") != codex.ClientVersion {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"missing client_version"}}`))
				return
			}
			if r.Header.Get("chatgpt-account-id") != "acct-e2e" || r.Header.Get("originator") != codex.Originator {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[
				{"slug":"gpt-5-codex","display_name":"GPT-5 Codex","visibility":"list","supported_in_api":true,
				 "default_reasoning_level":"medium",
				 "supported_reasoning_levels":[{"effort":"low","description":"low"},{"effort":"medium","description":"medium"},{"effort":"high","description":"high"}]},
				{"slug":"hidden-codex","display_name":"Hidden","visibility":"hide","supported_in_api":true}
			]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/backend-api/codex/responses":
			body, _ := io.ReadAll(r.Body)
			var parsed map[string]any
			_ = json.Unmarshal(body, &parsed)
			backendMu.Lock()
			backendCalls++
			callNo := backendCalls
			backendAuth = append(backendAuth, r.Header.Get("Authorization"))
			backendHeaders = append(backendHeaders, r.Header.Clone())
			backendBodies = append(backendBodies, parsed)
			backendMu.Unlock()
			if callNo == 1 && r.Header.Get("Authorization") != "Bearer "+refreshedAccess {
				// Simulate the backend invalidating the access token issued at login.
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"token expired"}}`))
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+refreshedAccess ||
				r.Header.Get("chatgpt-account-id") != "acct-e2e" ||
				r.Header.Get("originator") != codex.Originator ||
				r.Header.Get("version") != codex.ClientVersion {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if parsed["model"] != "gpt-5-codex" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"unexpected model"}}`))
				return
			}
			if _, isList := parsed["input"].([]any); !isList {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"detail":"Input must be a list"}`))
				return
			}
			// The real Codex backend requires store:false, stream:true and rejects
			// unsupported sampling parameters such as temperature/top_p.
			if store, ok := parsed["store"].(bool); !ok || store {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"detail":"Store must be set to false"}`))
				return
			}
			if stream, ok := parsed["stream"].(bool); !ok || !stream {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"detail":"Stream must be set to true"}`))
				return
			}
			for _, unsupported := range []string{"temperature", "top_p", "logprobs", "metadata"} {
				if _, exists := parsed[unsupported]; exists {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"detail":"Unsupported parameter: ` + unsupported + `"}`))
					return
				}
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_codex_e2e\",\"model\":\"gpt-5-codex\"}}\n\n"))
			_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hello from codex\"}\n\n"))
			_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_codex_e2e\",\"usage\":{\"input_tokens\":12,\"output_tokens\":8,\"total_tokens\":20}}}\n\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"unknown path: ` + r.URL.Path + `"}}`))
		}
	}))
	defer codexSrv.Close()

	codexMgr := codex.NewManager(codex.Options{
		Issuer:     tokenSrv.URL,
		ClientID:   "test-client",
		HTTPClient: tokenSrv.Client(),
	}, providerRepo, cipher)

	authSvc := auth.NewService(userRepo, sessionRepo, keyRepo, settingsRepo, logRepo).WithLegal(legalRepo).WithPhase3(phase3AuthRepo, cipher)
	billingSvc := billing.NewService(billingRepo, settingsRepo, logRepo)
	resolver := routing.NewResolver(providerRepo, cipher).WithBYOK(byokRepo, settingsRepo)
	rateLimiter := storage.NewMemoryRateLimiter()
	gw := gateway.NewHandler(authSvc, billingSvc, resolver, settingsRepo, logRepo, rateLimiter, 15*time.Second).
		WithPhase2(recorder, stateRepo, cipher).
		WithPhase3(byokRepo, keyRepo).
		WithCodexOAuth(codexMgr).
		WithProviderAllowedPrivateCIDRs([]string{"127.0.0.1/32", "::1/128"})
	mw := api.NewMiddleware(authSvc, false)
	adminHandlers := api.NewAdminHandlers(
		settingsRepo, providerRepo, groupRepo, userRepo, keyRepo,
		billingSvc, billingRepo, logRepo, billing.NewExchangeRateRefresher(settingsRepo, ""), cipher,
	).WithPhase2(legalRepo, recorder, retWorker).WithCodexOAuth(codexMgr)
	deps := api.RouterDeps{
		MW:      mw,
		Auth:    api.NewAuthHandlers(authSvc, false).WithPhase2(legalRepo, settingsRepo).WithPhase3(phase3AuthRepo),
		Me:      api.NewMeHandlers(authSvc, keyRepo, billingRepo, settingsRepo, logRepo, providerRepo).WithPhase2(userRepo, legalRepo, recorder).WithPhase3(byokRepo, cipher, resolver).WithGateway(gw),
		Admin:   adminHandlers,
		Gateway: gw,
	}
	adminNetMgr := api.NewAdminNetworkManager(deps, 10*time.Second, false)
	mw.WithPhase3(settingsRepo, rateLimiter, adminNetMgr)
	adminHandlers.WithPhase3(phase3AuthRepo, authSvc, bodyStore, adminNetMgr)
	srv := httptest.NewServer(api.BuildMainRouter(deps, true))
	defer srv.Close()

	// Bootstrap admin and give the default user group quota so billing settles.
	adminCli := newSessionClient(srv.URL)
	code, body := adminCli.do(t, "POST", "/api/auth/signup", map[string]any{
		"email": "admin-codex@test.local", "display_name": "Admin", "password": "password123",
	}, false)
	if code != http.StatusCreated {
		t.Fatalf("admin signup failed: %d %s", code, body)
	}
	var adminResp struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.Unmarshal(body, &adminResp)
	adminCli.csrfToken = adminResp.CSRFToken
	if _, err := pool.Exec(ctx, `UPDATE policy_groups SET quota_mode='tokens', quota_limit=1000000 WHERE slug='user'`); err != nil {
		t.Fatalf("grant user quota: %v", err)
	}

	// Create Codex provider.
	code, body = adminCli.do(t, "POST", "/admin/providers", map[string]any{
		"name":         "codex-subscription",
		"adapter_type": domain.ProtocolOpenAIResponses,
		"base_url":     codexSrv.URL + "/backend-api/codex",
		"auth_type":    domain.AuthTypeCodexOAuth,
		"enabled":      true,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create codex provider failed: %d %s", code, body)
	}
	var provider domain.ProviderInstance
	_ = json.Unmarshal(body, &provider)
	if provider.AuthType != domain.AuthTypeCodexOAuth || provider.HasCredentials {
		t.Fatalf("unexpected created provider: %+v", provider)
	}

	// Invalid non-responses adapter for codex_oauth is rejected.
	code, body = adminCli.do(t, "POST", "/admin/providers", map[string]any{
		"name":         "bad-codex-adapter",
		"adapter_type": domain.ProtocolOpenAIChat,
		"base_url":     codexSrv.URL,
		"auth_type":    domain.AuthTypeCodexOAuth,
		"enabled":      true,
	}, true)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for codex_oauth with non-responses adapter, got %d %s", code, body)
	}

	// 1. Login start
	code, body = adminCli.do(t, "POST", "/admin/providers/"+provider.ID.String()+"/codex/login/start", nil, true)
	if code != http.StatusOK {
		t.Fatalf("codex login start failed: %d %s", code, body)
	}
	var start codex.LoginStart
	if err := json.Unmarshal(body, &start); err != nil {
		t.Fatalf("decode login start: %v (%s)", err, body)
	}
	if strings.Contains(string(body), "code_verifier") {
		t.Fatalf("login start response leaked PKCE verifier: %s", body)
	}
	authURL, err := url.Parse(start.AuthorizationURL)
	if err != nil {
		t.Fatalf("parse authorization_url: %v", err)
	}
	if authURL.Path != "/oauth/authorize" || authURL.Query().Get("client_id") != "test-client" ||
		authURL.Query().Get("code_challenge_method") != "S256" ||
		authURL.Query().Get("state") != start.State ||
		authURL.Query().Get("codex_cli_simplified_flow") != "true" ||
		!strings.HasSuffix(authURL.Query().Get("redirect_uri"), codex.CallbackPath) {
		t.Fatalf("unexpected authorization URL: %s", start.AuthorizationURL)
	}
	callbackState = authURL.Query().Get("code_challenge")
	if callbackState == "" {
		t.Fatal("missing code_challenge in authorization URL")
	}

	// 2. Login status while pending
	code, body = adminCli.do(t, "GET", "/admin/providers/"+provider.ID.String()+"/codex/login/status", nil, false)
	if code != http.StatusOK {
		t.Fatalf("login status failed: %d %s", code, body)
	}
	var pending codex.Status
	_ = json.Unmarshal(body, &pending)
	if pending.Connected || pending.LoginStatus != "pending" {
		t.Fatalf("unexpected pending status: %+v", pending)
	}

	// 3. Callback rejects unknown state and provider errors.
	cbReq, _ := http.NewRequest(http.MethodGet, srv.URL+codex.CallbackPath+"?state=unknown&code=x", nil)
	cbReq.Header.Set("Accept", "application/json")
	cbResp, err := http.DefaultClient.Do(cbReq)
	if err != nil {
		t.Fatalf("callback unknown state request: %v", err)
	}
	cbBody, _ := io.ReadAll(cbResp.Body)
	_ = cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown state, got %d %s", cbResp.StatusCode, cbBody)
	}

	// 4. Complete callback with valid state/code
	cbReq, _ = http.NewRequest(http.MethodGet, srv.URL+codex.CallbackPath+"?state="+url.QueryEscape(start.State)+"&code=auth-code-e2e", nil)
	cbReq.Header.Set("Accept", "application/json")
	cbResp, err = http.DefaultClient.Do(cbReq)
	if err != nil {
		t.Fatalf("callback valid request: %v", err)
	}
	cbBody, _ = io.ReadAll(cbResp.Body)
	_ = cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusOK || !strings.Contains(string(cbBody), `"ok":true`) {
		t.Fatalf("callback failed: %d %s", cbResp.StatusCode, cbBody)
	}
	if strings.Contains(string(cbBody), loginAccess) || strings.Contains(string(cbBody), "rt-1") {
		t.Fatalf("callback response leaked token material: %s", cbBody)
	}

	// 5. Status is connected and token material is absent.
	code, body = adminCli.do(t, "GET", "/admin/providers/"+provider.ID.String()+"/codex/login/status", nil, false)
	if code != http.StatusOK {
		t.Fatalf("connected status failed: %d %s", code, body)
	}
	var connected codex.Status
	_ = json.Unmarshal(body, &connected)
	if !connected.Connected || connected.Status != "connected" || connected.AccountID != "acct-e2e" ||
		connected.Email != "codex@example.com" || connected.PlanType != "plus" || !connected.HasRefreshToken || connected.TokenExpired {
		t.Fatalf("unexpected connected status: %+v", connected)
	}
	if strings.Contains(string(body), loginAccess) || strings.Contains(string(body), "rt-1") {
		t.Fatalf("status response leaked token material: %s", body)
	}

	// 6. Model discovery through stored Codex credentials
	code, body = adminCli.do(t, "POST", "/admin/providers/"+provider.ID.String()+"/discover-models", nil, true)
	if code != http.StatusOK {
		t.Fatalf("discover models failed: %d %s", code, body)
	}
	var discovered struct {
		Models []struct {
			ID                        string   `json:"id"`
			DisplayName               string   `json:"display_name"`
			SupportedReasoningEfforts []string `json:"supported_reasoning_efforts"`
			DefaultReasoningEffort    string   `json:"default_reasoning_effort"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &discovered); err != nil {
		t.Fatalf("decode discovery: %v (%s)", err, body)
	}
	if len(discovered.Models) != 1 || discovered.Models[0].ID != "gpt-5-codex" ||
		discovered.Models[0].DisplayName != "GPT-5 Codex" ||
		discovered.Models[0].DefaultReasoningEffort != "medium" ||
		len(discovered.Models[0].SupportedReasoningEfforts) != 3 {
		t.Fatalf("unexpected discovered models: %s", body)
	}
	if strings.Contains(string(body), "hidden-codex") {
		t.Fatalf("hidden model must be filtered: %s", body)
	}

	// 7. Import discovered models as upstream + virtual models, priced for billing.
	code, body = adminCli.do(t, "POST", "/admin/providers/"+provider.ID.String()+"/models/import", map[string]any{
		"create_virtual_models": true,
		"models": []map[string]any{{
			"upstream_model_id":           "gpt-5-codex",
			"display_name":                "GPT-5 Codex",
			"supported_reasoning_efforts": discovered.Models[0].SupportedReasoningEfforts,
			"default_reasoning_effort":    discovered.Models[0].DefaultReasoningEffort,
		}},
	}, true)
	if code != http.StatusOK {
		t.Fatalf("import models failed: %d %s", code, body)
	}
	// Set pricing on the imported upstream model so the gateway bills it.
	if _, err := pool.Exec(ctx, `
		UPDATE upstream_models
		SET input_nano_usd_per_mtok = 1000000000, output_nano_usd_per_mtok = 2000000000
		WHERE provider_instance_id = $1 AND upstream_model_id = 'gpt-5-codex'
	`, provider.ID); err != nil {
		t.Fatalf("set upstream pricing: %v", err)
	}

	// 8. End-user account, API key, and /v1/models exposure.
	userCli := newSessionClient(srv.URL)
	code, body = userCli.do(t, "POST", "/api/auth/signup", map[string]any{
		"email": "user-codex@test.local", "display_name": "Codex User", "password": "password123",
	}, false)
	if code != http.StatusCreated {
		t.Fatalf("user signup failed: %d %s", code, body)
	}
	var userResp struct {
		User      domain.User `json:"user"`
		CSRFToken string      `json:"csrf_token"`
	}
	_ = json.Unmarshal(body, &userResp)
	userCli.csrfToken = userResp.CSRFToken
	code, body = userCli.do(t, "POST", "/me/keys", map[string]any{
		"name": "codex-key", "sub_limit_mode": "none", "sub_limit_value": 0,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("issue API key failed: %d %s", code, body)
	}
	var keyResp struct {
		RawKey string `json:"raw_key"`
	}
	_ = json.Unmarshal(body, &keyResp)
	if keyResp.RawKey == "" {
		t.Fatalf("missing raw API key: %s", body)
	}

	modelsReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/models", nil)
	modelsReq.Header.Set("Authorization", "Bearer "+keyResp.RawKey)
	modelsResp, err := http.DefaultClient.Do(modelsReq)
	if err != nil {
		t.Fatalf("GET /v1/models: %v", err)
	}
	modelsBody, _ := io.ReadAll(modelsResp.Body)
	_ = modelsResp.Body.Close()
	if modelsResp.StatusCode != http.StatusOK || !strings.Contains(string(modelsBody), `"gpt-5-codex"`) {
		t.Fatalf("/v1/models did not expose gpt-5-codex: %d %s", modelsResp.StatusCode, modelsBody)
	}

	// 9. Relay a /v1/responses request through the Codex backend with router API key.
	// The backend rejects the login access token once (401), triggering ForceRefresh.
	relayReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/responses", bytes.NewReader([]byte(`{"model":"gpt-5-codex","input":"hello codex","stream":true,"reasoning":{"effort":"high","summary":"auto"},"temperature":0.7,"top_p":0.9,"metadata":{"client":"test"}}`)))
	relayReq.Header.Set("Authorization", "Bearer "+keyResp.RawKey)
	relayReq.Header.Set("Content-Type", "application/json")
	relayResp, err := http.DefaultClient.Do(relayReq)
	if err != nil {
		t.Fatalf("POST /v1/responses: %v", err)
	}
	relayBody, _ := io.ReadAll(relayResp.Body)
	_ = relayResp.Body.Close()
	if relayResp.StatusCode != http.StatusOK || !strings.Contains(string(relayBody), "hello from codex") || !strings.Contains(string(relayBody), "response.completed") {
		t.Fatalf("codex relay failed: %d %s", relayResp.StatusCode, relayBody)
	}

	backendMu.Lock()
	if backendCalls != 2 {
		t.Fatalf("expected backend to see initial 401 then refreshed retry, calls=%d auth=%v", backendCalls, backendAuth)
	}
	if backendAuth[0] != "Bearer "+loginAccess || backendAuth[1] != "Bearer "+refreshedAccess {
		t.Fatalf("unexpected backend Authorization sequence: %v", backendAuth)
	}
	lastHeaders := backendHeaders[1]
	lastPayload := backendBodies[1]
	backendMu.Unlock()
	if lastHeaders.Get("chatgpt-account-id") != "acct-e2e" ||
		lastHeaders.Get("originator") != codex.Originator ||
		lastHeaders.Get("version") != codex.ClientVersion {
		t.Fatalf("codex backend headers missing: %+v", lastHeaders)
	}
	if lastHeaders.Get("Authorization") == "Bearer "+keyResp.RawKey {
		t.Fatal("router API key must never be forwarded to the Codex backend")
	}
	if lastPayload["model"] != "gpt-5-codex" ||
		lastPayload["store"] != false || lastPayload["stream"] != true {
		t.Fatalf("codex backend payload not sanitized/passed through: %+v", lastPayload)
	}
	relayInput, _ := lastPayload["input"].([]any)
	if len(relayInput) != 1 {
		t.Fatalf("codex backend input was not normalized to a list: %+v", lastPayload)
	}
	relayItem, _ := relayInput[0].(map[string]any)
	relayContent, _ := relayItem["content"].([]any)
	if len(relayContent) != 1 {
		t.Fatalf("codex backend input content unexpected: %+v", lastPayload)
	}
	relayText, _ := relayContent[0].(map[string]any)
	if relayText["text"] != "hello codex" {
		t.Fatalf("codex backend input text mismatch: %+v", lastPayload)
	}
	for _, unsupported := range []string{"temperature", "top_p", "metadata"} {
		if _, exists := lastPayload[unsupported]; exists {
			t.Fatalf("unsupported parameter %q was forwarded to codex backend: %+v", unsupported, lastPayload)
		}
	}
	if reasoning, ok := lastPayload["reasoning"].(map[string]any); !ok || reasoning["effort"] != "high" || reasoning["summary"] != "auto" {
		t.Fatalf("reasoning effort/summary not forwarded to codex backend: %+v", lastPayload)
	}

	if refreshCount.Load() != 1 {
		t.Fatalf("expected exactly one token refresh, got %d", refreshCount.Load())
	}
	tokenMu.Lock()
	if len(tokenGrants) != 2 {
		t.Fatalf("expected authorization_code + refresh_token grants, got %+v", tokenGrants)
	}
	refreshGrant := tokenGrants[1]
	tokenMu.Unlock()
	if refreshGrant["grant_type"] != "refresh_token" || refreshGrant["refresh_reason"] != "unauthorized_recovery" || refreshGrant["refresh_token"] != "rt-1" {
		t.Fatalf("unexpected refresh grant: %+v", refreshGrant)
	}

	// 10. Billing, usage, metadata log path.
	var logCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM request_logs
		WHERE user_id = $1 AND provider_instance_id = $2 AND upstream_model_id = 'gpt-5-codex'
		  AND ingress_protocol = 'openai_responses' AND egress_protocol = 'openai_responses'
		  AND status = 'success' AND input_tokens = 12 AND output_tokens = 8
		  AND total_tokens = 20 AND cost_nano_usd = 28000
	`, userResp.User.ID, provider.ID).Scan(&logCount); err != nil {
		t.Fatalf("query request_logs: %v", err)
	}
	if logCount != 1 {
		t.Fatalf("expected 1 settled request log row for codex relay, got %d", logCount)
	}
	var usedTokens, usedNanoUSD int64
	if err := pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(used_tokens),0), COALESCE(SUM(used_nano_usd),0)
		FROM quota_usage_periods WHERE user_id = $1
	`, userResp.User.ID).Scan(&usedTokens, &usedNanoUSD); err != nil {
		t.Fatalf("query quota_usage_periods: %v", err)
	}
	if usedTokens != 20 || usedNanoUSD != 28000 {
		t.Fatalf("expected quota usage 20 tokens / 28000 nano-usd, got %d / %d", usedTokens, usedNanoUSD)
	}
	var keyUsedTokens int64
	if err := pool.QueryRow(ctx, `SELECT used_tokens FROM api_keys WHERE user_id = $1`, userResp.User.ID).Scan(&keyUsedTokens); err != nil {
		t.Fatalf("query api_keys usage: %v", err)
	}
	if keyUsedTokens != 20 {
		t.Fatalf("expected API key used_tokens=20, got %d", keyUsedTokens)
	}

	// 10b. Non-streaming client request (and cross-protocol chat completions with
	// temperature) must succeed: gateway forces stream:true upstream and collects JSON.
	nonStreamReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/responses", bytes.NewReader([]byte(`{"model":"gpt-5-codex","input":"hello non-stream","reasoning":{"effort":"medium"},"temperature":0.7}`)))
	nonStreamReq.Header.Set("Authorization", "Bearer "+keyResp.RawKey)
	nonStreamReq.Header.Set("Content-Type", "application/json")
	nonStreamResp, err := http.DefaultClient.Do(nonStreamReq)
	if err != nil {
		t.Fatalf("POST /v1/responses (non-stream): %v", err)
	}
	nonStreamBody, _ := io.ReadAll(nonStreamResp.Body)
	_ = nonStreamResp.Body.Close()
	if nonStreamResp.StatusCode != http.StatusOK || !strings.Contains(nonStreamResp.Header.Get("Content-Type"), "application/json") ||
		!strings.Contains(string(nonStreamBody), "hello from codex") || !strings.Contains(string(nonStreamBody), `"status":"completed"`) {
		t.Fatalf("non-stream codex relay failed: %d %s %s", nonStreamResp.StatusCode, nonStreamResp.Header.Get("Content-Type"), nonStreamBody)
	}
	chatReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions", bytes.NewReader([]byte(`{"model":"gpt-5-codex","messages":[{"role":"user","content":"hello chat"}],"reasoning_effort":"low","temperature":0.4,"stream":false}`)))
	chatReq.Header.Set("Authorization", "Bearer "+keyResp.RawKey)
	chatReq.Header.Set("Content-Type", "application/json")
	chatResp, err := http.DefaultClient.Do(chatReq)
	if err != nil {
		t.Fatalf("POST /v1/chat/completions (cross-protocol): %v", err)
	}
	chatBody, _ := io.ReadAll(chatResp.Body)
	_ = chatResp.Body.Close()
	if chatResp.StatusCode != http.StatusOK || !strings.Contains(string(chatBody), "hello from codex") {
		t.Fatalf("cross-protocol codex relay failed: %d %s", chatResp.StatusCode, chatBody)
	}
	backendMu.Lock()
	lastNonStream := backendBodies[len(backendBodies)-2]
	lastChat := backendBodies[len(backendBodies)-1]
	if backendCalls != 4 {
		t.Fatalf("expected 4 backend calls total (401 + retry + non-stream + chat), got %d", backendCalls)
	}
	backendMu.Unlock()
	if lastNonStream["stream"] != true || lastNonStream["store"] != false {
		t.Fatalf("non-stream request was not forced stream/store upstream: %+v", lastNonStream)
	}
	if _, exists := lastNonStream["temperature"]; exists {
		t.Fatalf("non-stream temperature leaked upstream: %+v", lastNonStream)
	}
	if lastChat["stream"] != true || lastChat["store"] != false {
		t.Fatalf("cross-protocol request was not forced stream/store upstream: %+v", lastChat)
	}
	if _, exists := lastChat["temperature"]; exists {
		t.Fatalf("cross-protocol temperature leaked upstream: %+v", lastChat)
	}
	if r, ok := lastNonStream["reasoning"].(map[string]any); !ok || r["effort"] != "medium" {
		t.Fatalf("non-stream reasoning effort not forwarded: %+v", lastNonStream)
	}
	if r, ok := lastChat["reasoning"].(map[string]any); !ok || r["effort"] != "low" {
		t.Fatalf("cross-protocol reasoning_effort not forwarded as reasoning.effort: %+v", lastChat)
	}
	// Billing and logging apply equally to non-streaming and cross-protocol Codex calls.
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM request_logs
		WHERE user_id = $1 AND provider_instance_id = $2
		  AND upstream_model_id = 'gpt-5-codex' AND status = 'success'
		  AND input_tokens = 12 AND output_tokens = 8 AND total_tokens = 20
	`, userResp.User.ID, provider.ID).Scan(&logCount); err != nil {
		t.Fatalf("query request_logs after extra codex calls: %v", err)
	}
	if logCount != 3 {
		t.Fatalf("expected 3 settled codex request log rows, got %d", logCount)
	}

	// Stored credentials were rotated and encrypted; plaintext tokens are not stored.
	var storedEnc string
	if err := pool.QueryRow(ctx, `SELECT encrypted_credentials FROM provider_instances WHERE id = $1`, provider.ID).Scan(&storedEnc); err != nil {
		t.Fatalf("read encrypted credentials: %v", err)
	}
	if storedEnc == "" || strings.Contains(storedEnc, refreshedAccess) || strings.Contains(storedEnc, "rt-2") {
		t.Fatalf("refreshed credentials were not encrypted at rest")
	}
	rawCreds, err := cipher.Decrypt(storedEnc)
	if err != nil {
		t.Fatalf("decrypt stored credentials: %v", err)
	}
	var storedCreds routing.DecryptedCredentials
	_ = json.Unmarshal(rawCreds, &storedCreds)
	if storedCreds.AccessToken != refreshedAccess || storedCreds.RefreshToken != "rt-2" {
		t.Fatalf("rotated credentials not persisted: access=%q refresh=%q", storedCreds.AccessToken, storedCreds.RefreshToken)
	}

	// 11. Logout deletes stored credentials.
	code, body = adminCli.do(t, "POST", "/admin/providers/"+provider.ID.String()+"/codex/logout", nil, true)
	if code != http.StatusOK {
		t.Fatalf("codex logout failed: %d %s", code, body)
	}
	if err := pool.QueryRow(ctx, `SELECT encrypted_credentials FROM provider_instances WHERE id = $1`, provider.ID).Scan(&storedEnc); err != nil {
		t.Fatalf("read encrypted credentials after logout: %v", err)
	}
	if storedEnc != "" {
		t.Fatalf("logout did not clear encrypted credentials")
	}
	code, body = adminCli.do(t, "GET", "/admin/providers/"+provider.ID.String()+"/codex/login/status", nil, false)
	if code != http.StatusOK {
		t.Fatalf("status after logout failed: %d %s", code, body)
	}
	var afterLogout codex.Status
	_ = json.Unmarshal(body, &afterLogout)
	if afterLogout.Connected || afterLogout.Status != "not_connected" {
		t.Fatalf("unexpected status after logout: %+v", afterLogout)
	}

	// 12. Manual callback flow: redirect_uri override (e.g. Codex CLI local
	// callback behind a reverse proxy) + pasted callback URL completion.
	code, body = adminCli.do(t, "POST", "/admin/providers", map[string]any{
		"name":         "codex-second",
		"adapter_type": domain.ProtocolOpenAIResponses,
		"base_url":     codexSrv.URL + "/backend-api/codex",
		"auth_type":    domain.AuthTypeCodexOAuth,
		"enabled":      true,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create second codex provider failed: %d %s", code, body)
	}
	var secondProvider domain.ProviderInstance
	_ = json.Unmarshal(body, &secondProvider)

	code, body = adminCli.do(t, "POST", "/admin/providers/"+provider.ID.String()+"/codex/login/start", map[string]any{
		"redirect_uri": manualCodexRedirectURI,
	}, true)
	if code != http.StatusOK {
		t.Fatalf("manual login start failed: %d %s", code, body)
	}
	var manualStart codex.LoginStart
	if err := json.Unmarshal(body, &manualStart); err != nil {
		t.Fatalf("decode manual login start: %v (%s)", err, body)
	}
	if manualStart.RedirectURI != manualCodexRedirectURI {
		t.Fatalf("manual start redirect_uri = %q, want %q", manualStart.RedirectURI, manualCodexRedirectURI)
	}
	manualAuthURL, err := url.Parse(manualStart.AuthorizationURL)
	if err != nil {
		t.Fatalf("parse manual authorization_url: %v", err)
	}
	if manualAuthURL.Query().Get("redirect_uri") != manualCodexRedirectURI {
		t.Fatalf("authorize URL redirect_uri = %q, want %q", manualAuthURL.Query().Get("redirect_uri"), manualCodexRedirectURI)
	}
	callbackState = manualAuthURL.Query().Get("code_challenge")
	manualCallbackURL := manualCodexRedirectURI + "?code=auth-code-e2e&state=" + url.QueryEscape(manualStart.State)

	// Completing through a different provider is rejected without consuming the state.
	code, body = adminCli.do(t, "POST", "/admin/providers/"+secondProvider.ID.String()+"/codex/login/complete", map[string]any{
		"callback_url": manualCallbackURL,
	}, true)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 when completing via wrong provider, got %d %s", code, body)
	}

	// Completing through the owning provider with a pasted callback URL succeeds.
	code, body = adminCli.do(t, "POST", "/admin/providers/"+provider.ID.String()+"/codex/login/complete", map[string]any{
		"callback_url": manualCallbackURL,
	}, true)
	if code != http.StatusOK {
		t.Fatalf("manual login complete failed: %d %s", code, body)
	}
	var manualResult codex.LoginResult
	if err := json.Unmarshal(body, &manualResult); err != nil {
		t.Fatalf("decode manual login result: %v (%s)", err, body)
	}
	if manualResult.Status != "completed" || manualResult.AccountID != "acct-e2e" || manualResult.Email != "codex@example.com" {
		t.Fatalf("unexpected manual login result: %+v", manualResult)
	}
	if strings.Contains(string(body), loginAccess) || strings.Contains(string(body), "rt-1") {
		t.Fatalf("manual completion response leaked token material: %s", body)
	}
	tokenMu.Lock()
	if len(tokenGrants) != 3 || tokenGrants[2]["redirect_uri"] != manualCodexRedirectURI {
		t.Fatalf("expected token exchange with overridden redirect_uri, got grants=%+v", tokenGrants)
	}
	tokenMu.Unlock()
	code, body = adminCli.do(t, "GET", "/admin/providers/"+provider.ID.String()+"/codex/login/status", nil, false)
	if code != http.StatusOK {
		t.Fatalf("status after manual login failed: %d %s", code, body)
	}
	var manualStatus codex.Status
	_ = json.Unmarshal(body, &manualStatus)
	if !manualStatus.Connected || manualStatus.AccountID != "acct-e2e" {
		t.Fatalf("unexpected status after manual login: %+v", manualStatus)
	}
	if err := pool.QueryRow(ctx, `SELECT encrypted_credentials FROM provider_instances WHERE id = $1`, provider.ID).Scan(&storedEnc); err != nil {
		t.Fatalf("read encrypted credentials after manual login: %v", err)
	}
	if storedEnc == "" {
		t.Fatal("manual login did not persist encrypted credentials")
	}
	// The second provider must remain untouched.
	if err := pool.QueryRow(ctx, `SELECT encrypted_credentials FROM provider_instances WHERE id = $1`, secondProvider.ID).Scan(&storedEnc); err != nil {
		t.Fatalf("read second provider credentials: %v", err)
	}
	if storedEnc != "" {
		t.Fatal("second provider must not receive credentials from another provider's login state")
	}

	// 13. Device-code login (Codex CLI --device-auth equivalent) works without a
	// public callback URL, which is the supported path for server/proxy setups.
	code, body = adminCli.do(t, "POST", "/admin/providers/"+provider.ID.String()+"/codex/logout", nil, true)
	if code != http.StatusOK {
		t.Fatalf("logout before device login failed: %d %s", code, body)
	}
	code, body = adminCli.do(t, "POST", "/admin/providers/"+provider.ID.String()+"/codex/device/start", nil, true)
	if code != http.StatusOK {
		t.Fatalf("codex device start failed: %d %s", code, body)
	}
	var deviceStart codex.DeviceLoginStart
	if err := json.Unmarshal(body, &deviceStart); err != nil {
		t.Fatalf("decode device start: %v (%s)", err, body)
	}
	if deviceStart.VerificationURL != tokenSrv.URL+"/codex/device" || deviceStart.UserCode != "E2E-DEVCODE" {
		t.Fatalf("unexpected device start: %+v", deviceStart)
	}
	if strings.Contains(string(body), loginAccess) || strings.Contains(string(body), "rt-1") {
		t.Fatalf("device start response leaked token material: %s", body)
	}
	deviceDeadline := time.Now().Add(5 * time.Second)
	var deviceStatus codex.Status
	for time.Now().Before(deviceDeadline) {
		code, body = adminCli.do(t, "GET", "/admin/providers/"+provider.ID.String()+"/codex/login/status", nil, false)
		if code != http.StatusOK {
			t.Fatalf("device status failed: %d %s", code, body)
		}
		_ = json.Unmarshal(body, &deviceStatus)
		if deviceStatus.Connected {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !deviceStatus.Connected || deviceStatus.AccountID != "acct-e2e" || deviceStatus.PlanType != "plus" {
		t.Fatalf("device login did not complete: %+v", deviceStatus)
	}
	if err := pool.QueryRow(ctx, `SELECT encrypted_credentials FROM provider_instances WHERE id = $1`, provider.ID).Scan(&storedEnc); err != nil {
		t.Fatalf("read encrypted credentials after device login: %v", err)
	}
	if storedEnc == "" || strings.Contains(storedEnc, loginAccess) {
		t.Fatal("device login did not persist encrypted credentials")
	}
	rawCreds, err = cipher.Decrypt(storedEnc)
	if err != nil {
		t.Fatalf("decrypt device credentials: %v", err)
	}
	var deviceCreds routing.DecryptedCredentials
	_ = json.Unmarshal(rawCreds, &deviceCreds)
	if deviceCreds.AccessToken != loginAccess || deviceCreds.RefreshToken != "rt-1" || deviceCreds.AccountID != "acct-e2e" {
		t.Fatalf("unexpected device login credentials: %+v", deviceCreds)
	}
}
