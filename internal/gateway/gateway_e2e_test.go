package gateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type testEnv struct {
	pool      *pgxpool.Pool
	server    *httptest.Server
	authSvc   *auth.Service
	billSvc   *billing.Service
	providers *repository.ProviderRepo
	groups    *repository.PolicyGroupRepo
	logs      *repository.LogRepo
	settings  *repository.SettingsRepo
	keys      *repository.APIKeyRepo
	recorder  *logging.Recorder
	cipher    *crypto.Cipher
	gateway   *gateway.Handler
}

func setupGatewayEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	pool, err := db.OpenIsolatedTestDB(ctx)
	if errors.Is(err, db.ErrTestDatabaseNotConfigured) {
		t.Skip("TEST_DATABASE_URL is not set; skipping isolated database test")
	}
	if err != nil {
		t.Fatalf("OpenIsolatedTestDB error: %v", err)
	}
	t.Cleanup(pool.Close)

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
		UPDATE system_settings SET value_json='true'::jsonb WHERE key='self_signup_enabled';
		UPDATE system_settings SET value_json='"context-1m-2025-08-07"'::jsonb WHERE key='anthropic_1m_beta_header';
		UPDATE system_settings SET value_json='false'::jsonb WHERE key IN ('log_force_enabled','masking_enabled','legal_enabled');
		UPDATE system_settings SET value_json='true'::jsonb WHERE key IN ('log_user_opt_in_allowed','log_self_view_allowed','log_self_delete_allowed','log_self_usage_allowed');
		UPDATE system_settings SET value_json='0'::jsonb WHERE key='log_retention_days';
	`)
	if err != nil {
		t.Fatalf("reset db error: %v", err)
	}

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 11)
	}
	cipher, err := crypto.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher error: %v", err)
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
	bodyStore := storage.NewPostgresBodyStore(pool)
	recorder := logging.NewRecorder(bodyStore, cipher)

	authSvc := auth.NewService(userRepo, sessionRepo, keyRepo, settingsRepo, logRepo)
	billingSvc := billing.NewService(billingRepo, settingsRepo, logRepo)
	resolver := routing.NewResolver(providerRepo, cipher)
	rateLimiter := storage.NewMemoryRateLimiter()
	gw := gateway.NewHandler(authSvc, billingSvc, resolver, settingsRepo, logRepo, rateLimiter, 30*time.Second).WithPhase2(recorder, stateRepo, cipher).WithProviderAllowedPrivateCIDRs([]string{"127.0.0.1/32", "::1/128"})

	deps := api.RouterDeps{
		MW:      api.NewMiddleware(authSvc, false),
		Auth:    api.NewAuthHandlers(authSvc, false),
		Me:      api.NewMeHandlers(authSvc, keyRepo, billingRepo, settingsRepo, logRepo, providerRepo),
		Admin:   api.NewAdminHandlers(settingsRepo, providerRepo, groupRepo, userRepo, keyRepo, billingSvc, billingRepo, logRepo, billing.NewExchangeRateRefresher(settingsRepo, ""), cipher),
		Gateway: gw,
	}
	srv := httptest.NewServer(api.BuildMainRouter(deps, true))
	t.Cleanup(srv.Close)

	return &testEnv{
		pool:      pool,
		server:    srv,
		authSvc:   authSvc,
		billSvc:   billingSvc,
		providers: providerRepo,
		groups:    groupRepo,
		logs:      logRepo,
		settings:  settingsRepo,
		keys:      keyRepo,
		recorder:  recorder,
		cipher:    cipher,
		gateway:   gw,
	}
}

func (e *testEnv) createProviderAndModel(t *testing.T, name, adapter, baseURL, secret, upstreamCode, virtualName string, inRate, outRate, embedRate int64) (domain.ProviderInstance, domain.UpstreamModel, domain.VirtualModel) {
	t.Helper()
	ctx := context.Background()
	creds, _ := json.Marshal(routing.DecryptedCredentials{APIKey: secret})
	enc, err := e.cipher.Encrypt(creds)
	if err != nil {
		t.Fatalf("Encrypt error: %v", err)
	}
	pi, err := e.providers.CreateProvider(ctx, domain.ProviderInstance{
		Name:                 name,
		AdapterType:          adapter,
		BaseURL:              baseURL,
		AuthType:             domain.AuthTypeAPIKey,
		EncryptedCredentials: enc,
		ExtraHeaders:         map[string]string{"X-Custom-Router": "ok"},
		Enabled:              true,
	})
	if err != nil {
		t.Fatalf("CreateProvider error: %v", err)
	}
	um, err := e.providers.CreateUpstreamModel(ctx, domain.UpstreamModel{
		ProviderInstanceID:      pi.ID,
		UpstreamModelID:         upstreamCode,
		DisplayName:             upstreamCode,
		InputNanoUSDPerMTok:     inRate,
		OutputNanoUSDPerMTok:    outRate,
		EmbeddingNanoUSDPerMTok: embedRate,
		Enabled:                 true,
	})
	if err != nil {
		t.Fatalf("CreateUpstreamModel error: %v", err)
	}
	vm, err := e.providers.CreateVirtualModel(ctx, domain.VirtualModel{
		Name:    virtualName,
		Enabled: true,
		Targets: []domain.VirtualModelTarget{{UpstreamModelID: um.ID, Priority: 1, Weight: 100, Enabled: true}},
	})
	if err != nil {
		t.Fatalf("CreateVirtualModel error: %v", err)
	}
	return pi, um, vm
}

func TestGatewayPassthroughAll6AdaptersAndFilters(t *testing.T) {
	env := setupGatewayEnv(t)
	ctx := context.Background()

	// Admin + restricted user + key
	_, err := env.authSvc.Signup(ctx, "admin@test.local", "Admin", "password123")
	if err != nil {
		t.Fatalf("admin signup: %v", err)
	}
	userBundle, err := env.authSvc.Signup(ctx, "user@test.local", "User", "password123")
	if err != nil {
		t.Fatalf("user signup: %v", err)
	}
	_, rawKey, err := env.authSvc.CreateAPIKey(ctx, userBundle.User.ID, "main", domain.SubLimitNone, 0)
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	// Put user in an unlimited custom group to exercise all 6 adapters cleanly, with 1 disallowed model
	allowedGroup, err := env.groups.Create(ctx, domain.PolicyGroup{
		Slug:              "devs",
		Name:              "Developers",
		AllowAllModels:    false,
		QuotaMode:         domain.QuotaModeUnlimited,
		ResetCycle:        domain.ResetCycleNever,
		ResetDay:          1,
		ResetIntervalDays: 30,
		Permissions:       []string{domain.PermSelfKeys, domain.PermSelfUsage},
	})
	if err != nil {
		t.Fatalf("Create group: %v", err)
	}
	userRepo := repository.NewUserRepo(env.pool)
	if _, err := userRepo.UpdatePolicyGroupAndActive(ctx, userBundle.User.ID, allowedGroup.ID, true); err != nil {
		t.Fatalf("assign group: %v", err)
	}

	// Mock upstreams
	openaiChatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer sk-up-openai" {
			http.Error(w, "bad auth/path: "+r.URL.Path, http.StatusBadRequest)
			return
		}
		if strings.Contains(strings.ToLower(r.Header.Get("anthropic-beta")), "context-1m") {
			http.Error(w, "anthropic-beta leaked to openai", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		if req["model"] != "gpt-5-real" {
			http.Error(w, "model not rewritten", http.StatusBadRequest)
			return
		}
		if stream, _ := req["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"id\":\"1\",\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20}}`))
	}))
	defer openaiChatSrv.Close()

	openaiRespSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		if stream, _ := req["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":20,\"output_tokens\":10,\"output_tokens_details\":{\"reasoning_tokens\":3}}}}\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp-1","usage":{"input_tokens":15,"output_tokens":7}}`))
	}))
	defer openaiRespSrv.Close()

	anthropicSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "sk-up-ant" || r.Header.Get("Authorization") != "" {
			http.Error(w, "bad anthropic auth", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/messages/count_tokens" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"input_tokens":42}`))
			return
		}
		if r.URL.Path != "/v1/messages" {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		beta := r.Header.Get("anthropic-beta")
		if !strings.Contains(beta, "context-1m-2025-08-07") || !strings.Contains(beta, "prompt-caching-2024-07-31") {
			http.Error(w, "missing merged beta header: "+beta, http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		if req["model"] != "claude-sonnet-4-5" {
			http.Error(w, "model not rewritten", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":100,\"cache_read_input_tokens\":20}}}\n\n"))
		_, _ = w.Write([]byte("event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":25}}\n\n"))
	}))
	defer anthropicSrv.Close()

	geminiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "sk-up-gem" || r.URL.Query().Get("key") != "" {
			http.Error(w, "bad gemini auth or key leak", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1beta/models/gemini-2.5-pro:generateContent":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"candidates":[],"usageMetadata":{"promptTokenCount":30,"candidatesTokenCount":12,"thoughtsTokenCount":5}}`))
		case "/v1beta/models/gemini-2.5-pro:streamGenerateContent":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"usageMetadata\":{\"promptTokenCount\":33,\"candidatesTokenCount\":14}}\n\n"))
		case "/v1beta/models/gemini-2.5-pro:countTokens":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"totalTokens":77}`))
		default:
			http.Error(w, "bad gemini path: "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer geminiSrv.Close()

	openaiEmbedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"embedding":[0.1,0.2]}],"usage":{"prompt_tokens":9,"total_tokens":9}}`))
	}))
	defer openaiEmbedSrv.Close()

	geminiEmbedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models/text-embedding-004:embedContent" && r.URL.Path != "/v1beta/models/text-embedding-004:batchEmbedContents" {
			http.Error(w, "bad embed path: "+r.URL.Path, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// Intentionally omit usageMetadata to verify usage_status='unknown'
		_, _ = w.Write([]byte(`{"embedding":{"values":[0.5,0.6]}}`))
	}))
	defer geminiEmbedSrv.Close()

	_, _, vmChat := env.createProviderAndModel(t, "oai-chat", domain.ProtocolOpenAIChat, openaiChatSrv.URL, "sk-up-openai", "gpt-5-real", "gpt-5", 1_000_000_000, 2_000_000_000, 0)
	_, _, vmResp := env.createProviderAndModel(t, "oai-resp", domain.ProtocolOpenAIResponses, openaiRespSrv.URL, "sk-up-openai", "gpt-5-codex", "gpt-5-resp", 1_000_000_000, 2_000_000_000, 0)
	_, _, vmAnt := env.createProviderAndModel(t, "ant", domain.ProtocolAnthropicMessages, anthropicSrv.URL, "sk-up-ant", "claude-sonnet-4-5", "claude-sonnet", 3_000_000_000, 15_000_000_000, 0)
	_, _, vmGem := env.createProviderAndModel(t, "gem", domain.ProtocolGeminiNative, geminiSrv.URL, "sk-up-gem", "gemini-2.5-pro", "gemini-pro", 1_000_000_000, 2_000_000_000, 0)
	_, _, vmOEmbed := env.createProviderAndModel(t, "oai-emb", domain.ProtocolOpenAIEmbeddings, openaiEmbedSrv.URL, "sk-up-openai", "text-embedding-3-large", "embed-openai", 0, 0, 130_000_000)
	_, _, vmGEmbed := env.createProviderAndModel(t, "gem-emb", domain.ProtocolGeminiEmbeddings, geminiEmbedSrv.URL, "sk-up-gem", "text-embedding-004", "embed-gemini", 0, 0, 100_000_000)
	_, _, vmBlocked := env.createProviderAndModel(t, "oai-blocked", domain.ProtocolOpenAIChat, openaiChatSrv.URL, "sk-up-openai", "secret-model", "blocked-model", 0, 0, 0)

	allowedGroup.AllowedModelIDs = []uuid.UUID{vmChat.ID, vmResp.ID, vmAnt.ID, vmGem.ID, vmOEmbed.ID, vmGEmbed.ID}
	if _, err := env.groups.Update(ctx, allowedGroup); err != nil {
		t.Fatalf("update group allowed models: %v", err)
	}
	_ = vmBlocked

	client := &http.Client{Timeout: 10 * time.Second}
	doReq := func(method, path, body string, headers map[string]string) (*http.Response, string) {
		var rBody io.Reader
		if body != "" {
			rBody = strings.NewReader(body)
		}
		req, _ := http.NewRequest(method, env.server.URL+path, rBody)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s error: %v", method, path, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, string(b)
	}

	// 1. /v1/models and /v1beta/models exclude blocked-model
	resp, body := doReq("GET", "/v1/models", "", map[string]string{"Authorization": "Bearer " + rawKey})
	if resp.StatusCode != 200 || strings.Contains(body, "blocked-model") || !strings.Contains(body, "gpt-5") {
		t.Fatalf("/v1/models unexpected: status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = doReq("GET", "/v1beta/models?key="+rawKey, "", nil)
	if resp.StatusCode != 200 || strings.Contains(body, "blocked-model") || !strings.Contains(body, "models/gemini-pro") {
		t.Fatalf("/v1beta/models unexpected: status=%d body=%s", resp.StatusCode, body)
	}

	// 2. OpenAI Chat (non-stream + stream + [1m] strip test)
	resp, body = doReq("POST", "/v1/chat/completions", `{"model":"gpt-5[1m]","messages":[{"role":"user","content":"hi"}]}`, map[string]string{
		"Authorization":  "Bearer " + rawKey,
		"anthropic-beta": "context-1m-2025-08-07",
	})
	if resp.StatusCode != 200 || !strings.Contains(body, "chatcmpl-1") {
		t.Fatalf("openai_chat non-stream failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq("POST", "/v1/chat/completions", `{"model":"gpt-5","stream":true,"messages":[{"role":"user","content":"hi"}]}`, map[string]string{
		"Authorization": "Bearer " + rawKey,
	})
	if resp.StatusCode != 200 || !strings.Contains(body, "[DONE]") {
		t.Fatalf("openai_chat stream failed: %d %s", resp.StatusCode, body)
	}

	// 3. OpenAI Responses (stream)
	resp, body = doReq("POST", "/v1/responses", `{"model":"gpt-5-resp","stream":true,"input":"hi"}`, map[string]string{
		"Authorization": "Bearer " + rawKey,
	})
	if resp.StatusCode != 200 || !strings.Contains(body, "response.completed") {
		t.Fatalf("openai_responses stream failed: %d %s", resp.StatusCode, body)
	}

	// 4. Anthropic Messages with [1m] + beta header merge + count_tokens
	resp, body = doReq("POST", "/v1/messages", `{"model":"claude-sonnet[1m]","stream":true,"messages":[{"role":"user","content":"hi"}]}`, map[string]string{
		"x-api-key":      rawKey,
		"anthropic-beta": "prompt-caching-2024-07-31",
	})
	if resp.StatusCode != 200 || !strings.Contains(body, "message_delta") {
		t.Fatalf("anthropic stream [1m] failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq("POST", "/v1/messages/count_tokens", `{"model":"claude-sonnet","messages":[{"role":"user","content":"hi"}]}`, map[string]string{
		"x-api-key": rawKey,
	})
	if resp.StatusCode != 200 || !strings.Contains(body, "42") {
		t.Fatalf("anthropic count_tokens failed: %d %s", resp.StatusCode, body)
	}

	// 5. Gemini Native generateContent, streamGenerateContent, countTokens
	resp, body = doReq("POST", "/v1beta/models/gemini-pro:generateContent?key="+rawKey, `{"contents":[{"parts":[{"text":"hi"}]}]}`, nil)
	if resp.StatusCode != 200 || !strings.Contains(body, "promptTokenCount") {
		t.Fatalf("gemini generateContent failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq("POST", "/v1beta/models/gemini-pro:streamGenerateContent?alt=sse", `{"contents":[]}`, map[string]string{"x-goog-api-key": rawKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "33") {
		t.Fatalf("gemini stream failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq("POST", "/v1beta/models/gemini-pro:countTokens", `{"contents":[]}`, map[string]string{"x-goog-api-key": rawKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "77") {
		t.Fatalf("gemini countTokens failed: %d %s", resp.StatusCode, body)
	}

	// 6. OpenAI & Gemini Embeddings
	resp, body = doReq("POST", "/v1/embeddings", `{"model":"embed-openai","input":"hello"}`, map[string]string{"Authorization": "Bearer " + rawKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "0.1") {
		t.Fatalf("openai_embeddings failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq("POST", "/v1beta/models/embed-gemini:embedContent", `{"content":{"parts":[{"text":"hello"}]}}`, map[string]string{"x-goog-api-key": rawKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "0.5") {
		t.Fatalf("gemini_embeddings failed: %d %s", resp.StatusCode, body)
	}

	// 7. Incompatible protocol family (embedding ingress -> generation adapter) returns 400 in caller format
	resp, body = doReq("POST", "/v1/embeddings", `{"model":"claude-sonnet","input":"hi"}`, map[string]string{"Authorization": "Bearer " + rawKey})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "unsupported_protocol_family") {
		t.Fatalf("expected 400 unsupported_protocol_family error, got %d %s", resp.StatusCode, body)
	}

	// 8. Blocked model returns 403
	resp, _ = doReq("POST", "/v1/chat/completions", `{"model":"blocked-model","messages":[]}`, map[string]string{"Authorization": "Bearer " + rawKey})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed model, got %d", resp.StatusCode)
	}

	// 9. Verify request logs captured all metadata including usage_status='unknown' for gemini_embeddings and context_1m=true
	adminLogs, total, err := env.logs.ListAdminLogs(ctx, repository.LogFilter{Limit: 50})
	if err != nil {
		t.Fatalf("ListAdminLogs error: %v", err)
	}
	if total != 8 {
		t.Fatalf("expected 8 billed request logs (count_tokens excluded), got %d", total)
	}
	var saw1M, sawUnknownEmb bool
	for _, l := range adminLogs {
		if l.RequestedModel == "claude-sonnet[1m]" && l.Context1M && l.InputTokens == 100 && l.OutputTokens == 25 {
			saw1M = true
		}
		if l.IngressProtocol == domain.ProtocolGeminiEmbeddings && l.UsageStatus == "unknown" {
			sawUnknownEmb = true
		}
	}
	if !saw1M || !sawUnknownEmb {
		t.Fatalf("missing expected log records: saw1M=%v sawUnknownEmb=%v logs=%+v", saw1M, sawUnknownEmb, adminLogs)
	}

	// Suppress unused bytes import warning if needed
	_ = bytes.NewReader
}
