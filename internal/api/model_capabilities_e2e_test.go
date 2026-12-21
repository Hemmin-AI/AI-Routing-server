package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
)

func TestProviderReasoningEffortDiscoveryImportRefreshAndPlayground(t *testing.T) {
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
	if _, err := pool.Exec(ctx, `UPDATE policy_groups SET quota_limit=1000000, permissions = permissions || '["self.playground"]'::jsonb WHERE slug='user'`); err != nil {
		pool.Close()
		t.Fatalf("grant playground permission: %v", err)
	}
	t.Cleanup(func() {
		defer pool.Close()
		if err := db.ResetTestDatabase(context.Background(), pool, resetPhase3SQL); err != nil {
			t.Errorf("cleanup resetPhase3SQL failed: %v", err)
		}
	})

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 91)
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
	authSvc := auth.NewService(userRepo, sessionRepo, keyRepo, settingsRepo, logRepo).WithLegal(legalRepo).WithPhase3(phase3AuthRepo, cipher)
	billingSvc := billing.NewService(billingRepo, settingsRepo, logRepo)
	resolver := routing.NewResolver(providerRepo, cipher).WithBYOK(byokRepo, settingsRepo)
	rateLimiter := storage.NewMemoryRateLimiter()
	gw := gateway.NewHandler(authSvc, billingSvc, resolver, settingsRepo, logRepo, rateLimiter, 15*time.Second).
		WithPhase2(recorder, stateRepo, cipher).
		WithPhase3(byokRepo, keyRepo).
		WithProviderAllowedPrivateCIDRs([]string{"127.0.0.1/32", "::1/128"})
	mw := api.NewMiddleware(authSvc, false)
	adminHandlers := api.NewAdminHandlers(
		settingsRepo, providerRepo, groupRepo, userRepo, keyRepo,
		billingSvc, billingRepo, logRepo, billing.NewExchangeRateRefresher(settingsRepo, ""), cipher,
	).WithPhase2(legalRepo, recorder, retWorker)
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

	var (
		mu          sync.Mutex
		lastChatReq map[string]any
		chatCount   int
	)
	providerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"meta-model","owned_by":"mock"},{"id":"detail-model","owned_by":"mock"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models/detail-model":
			_, _ = w.Write([]byte(`{"id":"detail-model","reasoning":{"supported_efforts":["medium","high"],"default_effort":"medium"}}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/models/"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"not found"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			raw, _ := io.ReadAll(r.Body)
			var parsed map[string]any
			_ = json.Unmarshal(raw, &parsed)
			mu.Lock()
			lastChatReq = parsed
			chatCount++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"id":"chatcmpl-1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"unknown path"}}`))
		}
	}))
	defer providerSrv.Close()

	srv := httptest.NewServer(api.BuildMainRouter(deps, true))
	defer srv.Close()

	signup := func(email, name string) (*apiSessionClient, domain.User) {
		cli := newSessionClient(srv.URL)
		code, body := cli.do(t, "POST", "/api/auth/signup", map[string]any{
			"email": email, "display_name": name, "password": "password123",
		}, false)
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

	adminCli, _ := signup("admin-effort@test.local", "Admin")
	userCli, _ := signup("user-effort@test.local", "User")

	code, body := adminCli.do(t, "POST", "/admin/providers", map[string]any{
		"name":         "mock-effort-provider",
		"adapter_type": domain.ProtocolOpenAIChat,
		"base_url":     providerSrv.URL,
		"auth_type":    domain.AuthTypeNone,
		"enabled":      true,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create provider: %d %s", code, body)
	}
	var provider domain.ProviderInstance
	_ = json.Unmarshal(body, &provider)

	// 1. Discovery parses reasoning metadata from provider model list.
	code, body = adminCli.do(t, "POST", "/admin/providers/"+provider.ID.String()+"/discover-models", nil, true)
	if code != http.StatusOK {
		t.Fatalf("discover models: %d %s", code, body)
	}
	var discoverResp struct {
		Models []struct {
			ID                        string   `json:"id"`
			SupportedReasoningEfforts []string `json:"supported_reasoning_efforts"`
			DefaultReasoningEffort    string   `json:"default_reasoning_effort"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &discoverResp); err != nil || len(discoverResp.Models) != 2 {
		t.Fatalf("unexpected discover response: %v %s", err, body)
	}

	// 2. Import persists metadata and creates virtual model.
	code, body = adminCli.do(t, "POST", "/admin/providers/"+provider.ID.String()+"/models/import", map[string]any{
		"create_virtual_models": true,
		"models": []map[string]any{{
			"upstream_model_id":           "meta-model",
			"display_name":                "Meta Model",
			"supported_reasoning_efforts": []string{"HIGH", "low", "high"},
			"default_reasoning_effort":    "high",
		}},
	}, true)
	if code != http.StatusOK {
		t.Fatalf("import models: %d %s", code, body)
	}

	// Locate imported upstream model.
	code, body = adminCli.do(t, "GET", "/admin/upstream-models", nil, false)
	if code != http.StatusOK {
		t.Fatalf("list upstream models: %d %s", code, body)
	}
	var upstreamResp struct {
		UpstreamModels []domain.UpstreamModel `json:"upstream_models"`
	}
	_ = json.Unmarshal(body, &upstreamResp)
	var metaModel domain.UpstreamModel
	for _, m := range upstreamResp.UpstreamModels {
		if m.UpstreamModelID == "meta-model" {
			metaModel = m
		}
	}
	if metaModel.ID.String() == "00000000-0000-0000-0000-000000000000" {
		t.Fatalf("imported upstream model missing: %s", body)
	}
	if len(metaModel.SupportedReasoningEfforts) != 2 || metaModel.SupportedReasoningEfforts[0] != "high" || metaModel.SupportedReasoningEfforts[1] != "low" || metaModel.DefaultReasoningEffort != "high" {
		t.Fatalf("imported reasoning metadata wrong: %+v", metaModel)
	}

	// 3. Create an existing model without metadata, then refresh via detail endpoint.
	code, body = adminCli.do(t, "POST", "/admin/upstream-models", map[string]any{
		"provider_instance_id": provider.ID,
		"upstream_model_id":    "detail-model",
		"display_name":         "Detail Model",
		"enabled":              true,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create detail model: %d %s", code, body)
	}
	var detailModel domain.UpstreamModel
	_ = json.Unmarshal(body, &detailModel)
	code, body = adminCli.do(t, "POST", "/admin/upstream-models/"+detailModel.ID.String()+"/refresh-capabilities", nil, true)
	if code != http.StatusOK {
		t.Fatalf("refresh capabilities: %d %s", code, body)
	}
	var refreshResp struct {
		Model         domain.UpstreamModel `json:"model"`
		MetadataFound bool                 `json:"metadata_found"`
	}
	_ = json.Unmarshal(body, &refreshResp)
	if !refreshResp.MetadataFound || len(refreshResp.Model.SupportedReasoningEfforts) != 2 || refreshResp.Model.DefaultReasoningEffort != "medium" {
		t.Fatalf("refresh response wrong: %s", body)
	}

	// Refresh for a model absent from the provider returns 404.
	code, body = adminCli.do(t, "POST", "/admin/upstream-models", map[string]any{
		"provider_instance_id": provider.ID,
		"upstream_model_id":    "missing-model",
		"display_name":         "Missing",
		"enabled":              true,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create missing model: %d %s", code, body)
	}
	var missingModel domain.UpstreamModel
	_ = json.Unmarshal(body, &missingModel)
	code, body = adminCli.do(t, "POST", "/admin/upstream-models/"+missingModel.ID.String()+"/refresh-capabilities", nil, true)
	if code != http.StatusNotFound || !strings.Contains(string(body), "model_not_found_in_provider") {
		t.Fatalf("expected 404 for missing model, got %d %s", code, body)
	}

	// Updating with a default not in supported list is rejected; valid normalized update persists.
	code, body = adminCli.do(t, "PUT", "/admin/upstream-models/"+metaModel.ID.String(), map[string]any{
		"provider_instance_id":                  provider.ID,
		"upstream_model_id":                     "meta-model",
		"display_name":                          "Meta Model",
		"supported_reasoning_efforts":           []string{"low", "high"},
		"default_reasoning_effort":              "max",
		"input_nano_usd_per_mtok":               1_000_000_000,
		"output_nano_usd_per_mtok":              2_000_000_000,
		"long_context_threshold_tokens":         0,
		"long_context_input_nano_usd_per_mtok":  0,
		"long_context_output_nano_usd_per_mtok": 0,
		"enabled":                               true,
	}, true)
	if code != http.StatusBadRequest {
		t.Fatalf("expected validation error for unsupported default, got %d %s", code, body)
	}

	// 4. Playground exposes unioned efforts and forwards reasoning_effort.
	code, body = userCli.do(t, "GET", "/me/playground/models", nil, false)
	if code != http.StatusOK {
		t.Fatalf("playground models: %d %s", code, body)
	}
	var pgResp struct {
		Models []struct {
			Name                      string   `json:"name"`
			SupportedReasoningEfforts []string `json:"supported_reasoning_efforts"`
			DefaultReasoningEffort    string   `json:"default_reasoning_effort"`
		} `json:"models"`
	}
	_ = json.Unmarshal(body, &pgResp)
	var pgMeta *struct {
		Name                      string   `json:"name"`
		SupportedReasoningEfforts []string `json:"supported_reasoning_efforts"`
		DefaultReasoningEffort    string   `json:"default_reasoning_effort"`
	}
	for i := range pgResp.Models {
		if pgResp.Models[i].Name == "meta-model" {
			pgMeta = &pgResp.Models[i]
		}
	}
	if pgMeta == nil || len(pgMeta.SupportedReasoningEfforts) != 2 || pgMeta.DefaultReasoningEffort != "high" {
		t.Fatalf("playground model reasoning metadata wrong: %s", body)
	}

	code, body = userCli.do(t, "POST", "/me/playground/chat", map[string]any{
		"model":            "meta-model",
		"messages":         []map[string]string{{"role": "user", "content": "hi"}},
		"stream":           false,
		"reasoning_effort": "low",
	}, true)
	if code != http.StatusOK {
		t.Fatalf("playground chat: %d %s", code, body)
	}
	mu.Lock()
	captured := lastChatReq
	mu.Unlock()
	if captured == nil || captured["reasoning_effort"] != "low" {
		t.Fatalf("reasoning_effort not forwarded to upstream: %+v", captured)
	}

	// 5. Gateway API: create API key, list model capabilities, accept/validate reasoning_effort.
	code, body = userCli.do(t, "POST", "/me/keys", map[string]any{"name": "effort-key", "sub_limit_mode": "none", "sub_limit_value": 0}, true)
	if code != http.StatusCreated {
		t.Fatalf("issue api key: %d %s", code, body)
	}
	var keyResp struct {
		RawKey string `json:"raw_key"`
	}
	if err := json.Unmarshal(body, &keyResp); err != nil || keyResp.RawKey == "" {
		t.Fatalf("api key response wrong: %s", body)
	}
	doGateway := func(method, path, rawBody string) (int, []byte) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(rawBody))
		req.Header.Set("Authorization", "Bearer "+keyResp.RawKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s error: %v", method, path, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, b
	}

	code, body = doGateway("GET", "/v1/models", "")
	if code != http.StatusOK {
		t.Fatalf("gateway models: %d %s", code, body)
	}
	var modelListResp struct {
		Data []struct {
			ID                        string   `json:"id"`
			SupportedReasoningEfforts []string `json:"supported_reasoning_efforts"`
			DefaultReasoningEffort    string   `json:"default_reasoning_effort"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &modelListResp)
	foundMetaList := false
	for _, m := range modelListResp.Data {
		if m.ID == "meta-model" {
			foundMetaList = true
			if strings.Join(m.SupportedReasoningEfforts, ",") != "low,high" || m.DefaultReasoningEffort != "high" {
				t.Fatalf("/v1/models meta-model capabilities wrong: %+v", m)
			}
		}
	}
	if !foundMetaList {
		t.Fatalf("/v1/models missing meta-model: %s", body)
	}

	// Valid effort is normalized case-insensitively and forwarded.
	code, body = doGateway("POST", "/v1/chat/completions", `{"model":"meta-model","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"HIGH"}`)
	if code != http.StatusOK {
		t.Fatalf("gateway chat valid effort: %d %s", code, body)
	}
	mu.Lock()
	captured = lastChatReq
	countBeforeReject := chatCount
	mu.Unlock()
	if captured["reasoning_effort"] != "high" {
		t.Fatalf("gateway did not normalize/forward reasoning_effort: %+v", captured)
	}

	// Unsupported effort is rejected with allowed values and never reaches upstream.
	code, body = doGateway("POST", "/v1/chat/completions", `{"model":"meta-model","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"medium"}`)
	if code != http.StatusBadRequest || !strings.Contains(string(body), "reasoning_effort_unsupported") || !strings.Contains(string(body), "low, high") {
		t.Fatalf("expected reasoning_effort_unsupported error, got %d %s", code, body)
	}
	mu.Lock()
	if chatCount != countBeforeReject {
		mu.Unlock()
		t.Fatalf("unsupported reasoning_effort still called upstream")
	}
	mu.Unlock()

	// Cross-protocol Responses ingress accepts reasoning.effort and maps it to OpenAI Chat upstream.
	code, body = doGateway("POST", "/v1/responses", `{"model":"meta-model","input":"hi","reasoning":{"effort":"LOW"}}`)
	if code != http.StatusOK {
		t.Fatalf("responses ingress reasoning effort: %d %s", code, body)
	}
	mu.Lock()
	captured = lastChatReq
	mu.Unlock()
	if captured["reasoning_effort"] != "low" {
		t.Fatalf("responses reasoning.effort not forwarded: %+v", captured)
	}

	// 6. Multi-target fallback selects the next target that supports the requested effort.
	code, body = adminCli.do(t, "POST", "/admin/virtual-models", map[string]any{
		"name": "effort-fallback", "description": "", "aliases": []string{}, "unsupported_feature_policy": "error", "enabled": true,
		"targets": []map[string]any{
			{"upstream_model_id": metaModel.ID, "priority": 10, "weight": 100, "enabled": true},
			{"upstream_model_id": detailModel.ID, "priority": 20, "weight": 100, "enabled": true},
		},
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create fallback virtual model: %d %s", code, body)
	}
	code, body = doGateway("POST", "/v1/chat/completions", `{"model":"effort-fallback","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"medium"}`)
	if code != http.StatusOK {
		t.Fatalf("fallback effort call failed: %d %s", code, body)
	}
	mu.Lock()
	captured = lastChatReq
	mu.Unlock()
	if captured["model"] != "detail-model" || captured["reasoning_effort"] != "medium" {
		t.Fatalf("fallback did not route to capable target: %+v", captured)
	}
}
