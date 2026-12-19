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
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"stream ok\"}}]}\n\n"))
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
}
