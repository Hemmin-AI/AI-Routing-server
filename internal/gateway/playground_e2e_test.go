package gateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
)

func TestPlaygroundChatBillsAndLogsWithoutAPIKey(t *testing.T) {
	env := setupGatewayEnv(t)
	ctx := context.Background()

	adminBundle, err := env.authSvc.Signup(ctx, "admin-pg@test.local", "Admin PG", "password123")
	if err != nil {
		t.Fatalf("admin signup: %v", err)
	}
	userRepo := repository.NewUserRepo(env.pool)
	adminUser, err := userRepo.GetWithGroupByID(ctx, adminBundle.User.ID)
	if err != nil {
		t.Fatalf("GetWithGroupByID: %v", err)
	}

	var receivedModel string
	var receivedStream bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		receivedModel, _ = body["model"].(string)
		receivedStream, _ = body["stream"].(bool)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-pg",
			"choices":[{"index":0,"message":{"role":"assistant","content":"playground ok"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}
		}`))
	}))
	defer upstream.Close()

	_, _, _ = env.createProviderAndModel(t, "PG OpenAI", domain.ProtocolOpenAIChat, upstream.URL, "sk-pg", "pg-upstream", "pg-model", 1_000_000_000, 2_000_000_000, 0)

	body := []byte(`{"model":"pg-model","messages":[{"role":"user","content":"hello"}],"stream":false}`)
	req := httptest.NewRequest(http.MethodPost, "/admin/playground/chat", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	env.gateway.PlaygroundChat(rec, req, adminUser, body)

	if rec.Code != http.StatusOK {
		t.Fatalf("playground status = %d body=%s", rec.Code, rec.Body.String())
	}
	if receivedModel != "pg-upstream" {
		t.Fatalf("upstream model = %q, want pg-upstream", receivedModel)
	}
	if receivedStream {
		t.Fatal("stream should be false")
	}
	if !strings.Contains(rec.Body.String(), "playground ok") {
		t.Fatalf("unexpected response body: %s", rec.Body.String())
	}

	// Playground runs without an API key but still records request logs and
	// settles quota usage like a normal gateway call.
	count := func(query string) int {
		t.Helper()
		var n int
		if err := env.pool.QueryRow(ctx, query).Scan(&n); err != nil {
			t.Fatalf("count query %q: %v", query, err)
		}
		return n
	}
	if n := count("SELECT count(*) FROM request_logs"); n != 1 {
		t.Fatalf("request_logs = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM request_logs WHERE api_key_id IS NULL"); n != 1 {
		t.Fatalf("request_logs with NULL api_key_id = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM api_keys"); n != 0 {
		t.Fatalf("api_keys = %d, want 0", n)
	}
	if n := count("SELECT count(*) FROM conversation_bodies"); n != 0 {
		t.Fatalf("conversation_bodies = %d, want 0 (logging disabled)", n)
	}
	if n := count("SELECT COALESCE(SUM(used_tokens), 0)::int FROM quota_usage_periods"); n != 7 {
		t.Fatalf("quota used_tokens = %d, want 7", n)
	}

	// Streaming path also succeeds without recording logs.
	streamUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var decoded map[string]any
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&decoded)
		if stream, _ := decoded["stream"].(bool); !stream {
			http.Error(w, "expected stream", http.StatusBadRequest)
			return
		}
		opts, _ := decoded["stream_options"].(map[string]any)
		if include, _ := opts["include_usage"].(bool); !include {
			http.Error(w, "missing stream_options.include_usage", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"stream ok\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"c1\",\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":2,\"total_tokens\":7}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer streamUpstream.Close()
	_, _, _ = env.createProviderAndModel(t, "PG Stream", domain.ProtocolOpenAIChat, streamUpstream.URL, "sk-pg2", "pg-stream-up", "pg-stream-model", 1_000_000_000, 2_000_000_000, 0)

	streamBody := []byte(`{"model":"pg-stream-model","messages":[{"role":"user","content":"hello stream"}],"stream":true}`)
	streamReq := httptest.NewRequest(http.MethodPost, "/admin/playground/chat", bytes.NewReader(streamBody))
	streamRec := httptest.NewRecorder()
	env.gateway.PlaygroundChat(streamRec, streamReq, adminUser, streamBody)
	if streamRec.Code != http.StatusOK || !strings.Contains(streamRec.Body.String(), "stream ok") {
		t.Fatalf("streaming playground status=%d body=%s", streamRec.Code, streamRec.Body.String())
	}
	if !strings.Contains(streamRec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected content-type: %s", streamRec.Header().Get("Content-Type"))
	}
	if n := count("SELECT count(*) FROM request_logs"); n != 2 {
		t.Fatalf("request_logs after stream = %d, want 2", n)
	}
	if n := count("SELECT COALESCE(SUM(used_tokens), 0)::int FROM quota_usage_periods"); n != 14 {
		t.Fatalf("quota used_tokens after stream = %d, want 14", n)
	}

	stats, err := env.logs.GetUserUsageStats(ctx, adminUser.ID, nil, nil)
	if err != nil {
		t.Fatalf("GetUserUsageStats: %v", err)
	}
	if stats.Totals.Requests != 2 || stats.Totals.Success != 2 || stats.Totals.TotalTokens != 14 {
		t.Fatalf("unexpected usage totals: %+v", stats.Totals)
	}
	if len(stats.ByModel) != 2 || len(stats.ByOrigin) != 1 || stats.ByOrigin[0].Origin != "playground" || stats.ByOrigin[0].Requests != 2 {
		t.Fatalf("unexpected usage breakdown: models=%+v origins=%+v", stats.ByModel, stats.ByOrigin)
	}
	playgroundOnly := true
	playgroundLogs, total, err := env.logs.ListUserLogs(ctx, adminUser.ID, repository.LogFilter{NoAPIKey: &playgroundOnly})
	if err != nil || total != 2 || len(playgroundLogs) != 2 {
		t.Fatalf("NoAPIKey filter = (%d logs, total %d, err %v), want 2", len(playgroundLogs), total, err)
	}
	apiKeyOnly := false
	_, total, err = env.logs.ListUserLogs(ctx, adminUser.ID, repository.LogFilter{NoAPIKey: &apiKeyOnly})
	if err != nil || total != 0 {
		t.Fatalf("API-key-only filter total = %d, err=%v, want 0", total, err)
	}
}

func TestPlaygroundChatDeductsUserTopupBalance(t *testing.T) {
	env := setupGatewayEnv(t)
	ctx := context.Background()

	if _, err := env.authSvc.Signup(ctx, "admin-topup@test.local", "Admin", "password123"); err != nil {
		t.Fatalf("admin signup: %v", err)
	}
	userBundle, err := env.authSvc.Signup(ctx, "user-topup@test.local", "User", "password123")
	if err != nil {
		t.Fatalf("user signup: %v", err)
	}
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO user_balances (user_id, topup_tokens, topup_nano_usd)
		VALUES ($1, 0, 10000000000)
		ON CONFLICT (user_id) DO UPDATE SET topup_tokens = 0, topup_nano_usd = 10000000000
	`, userBundle.User.ID); err != nil {
		t.Fatalf("seed topup balance: %v", err)
	}
	userRepo := repository.NewUserRepo(env.pool)
	user, err := userRepo.GetWithGroupByID(ctx, userBundle.User.ID)
	if err != nil {
		t.Fatalf("GetWithGroupByID: %v", err)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-topup",
			"choices":[{"index":0,"message":{"role":"assistant","content":"deducted"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":9,"completion_tokens":4,"total_tokens":13}
		}`))
	}))
	defer upstream.Close()
	_, _, _ = env.createProviderAndModel(t, "Topup OpenAI", domain.ProtocolOpenAIChat, upstream.URL, "sk-topup", "topup-up", "topup-model", 1_000_000_000, 2_000_000_000, 0)

	body := []byte(`{"model":"topup-model","messages":[{"role":"user","content":"charge me"}],"stream":false}`)
	req := httptest.NewRequest(http.MethodPost, "/me/playground/chat", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	env.gateway.PlaygroundChat(rec, req, user, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("playground status = %d body=%s", rec.Code, rec.Body.String())
	}

	var topupUSD, reservedUSD int64
	if err := env.pool.QueryRow(ctx, `SELECT topup_nano_usd, reserved_topup_nano_usd FROM user_balances WHERE user_id = $1`, user.ID).Scan(&topupUSD, &reservedUSD); err != nil {
		t.Fatalf("query balance: %v", err)
	}
	// 9 * $1/1M + 4 * $2/1M = 17,000 nano-USD deducted from the personal top-up balance.
	if topupUSD != 10_000_000_000-17_000 {
		t.Fatalf("topup_nano_usd = %d, want %d", topupUSD, 10_000_000_000-17_000)
	}
	if reservedUSD != 0 {
		t.Fatalf("reserved_topup_nano_usd = %d, want 0", reservedUSD)
	}
	var usedGroupUSD, usedGroupTokens int64
	if err := env.pool.QueryRow(ctx, `
		SELECT used_nano_usd, used_tokens FROM quota_usage_periods WHERE user_id = $1
	`, user.ID).Scan(&usedGroupUSD, &usedGroupTokens); err != nil {
		t.Fatalf("query quota period: %v", err)
	}
	if usedGroupUSD != 17_000 || usedGroupTokens != 0 {
		t.Fatalf("quota period = (%d USD, %d tokens), want (17000, 0)", usedGroupUSD, usedGroupTokens)
	}
	var cost int64
	if err := env.pool.QueryRow(ctx, `SELECT cost_nano_usd FROM request_logs WHERE user_id = $1`, user.ID).Scan(&cost); err != nil {
		t.Fatalf("query request log: %v", err)
	}
	if cost != 17_000 {
		t.Fatalf("request log cost_nano_usd = %d, want 17000", cost)
	}
}
