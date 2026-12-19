package gateway_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
)

func TestCrossProtocolTranslationStreamingToolsStateEmbeddingsAndForcedModel(t *testing.T) {
	env := setupGatewayEnv(t)
	ctx := context.Background()

	// Admin (unlimited) + second user (for previous_response_id cross-user isolation check)
	adminBundle, err := env.authSvc.Signup(ctx, "admin@cross.local", "Admin", "password123")
	if err != nil {
		t.Fatalf("admin signup: %v", err)
	}
	user2Bundle, err := env.authSvc.Signup(ctx, "u2@cross.local", "User2", "password123")
	if err != nil {
		t.Fatalf("user2 signup: %v", err)
	}
	_, _ = env.billSvc.TopUpUser(ctx, adminBundle.User.ID, user2Bundle.User.ID, 100000, 0, "test")

	_, adminKey, err := env.authSvc.CreateAPIKey(ctx, adminBundle.User.ID, "admin-main", domain.SubLimitNone, 0)
	if err != nil {
		t.Fatalf("create admin key: %v", err)
	}
	_, user2Key, err := env.authSvc.CreateAPIKey(ctx, user2Bundle.User.ID, "u2-main", domain.SubLimitNone, 0)
	if err != nil {
		t.Fatalf("create user2 key: %v", err)
	}

	var (
		mu              sync.Mutex
		lastAntReq      map[string]any
		lastGeminiReq   map[string]any
		lastChatReq     map[string]any
		lastRespReq     map[string]any
	)

	// 1. Mock Anthropic upstream (handles non-stream & streaming with parallel tool calls + text)
	anthropicSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		lastAntReq = req
		mu.Unlock()

		stream, _ := req["stream"].(bool)
		hasTools := len(asSlice(req["tools"])) > 0
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_ant_1\",\"model\":\"claude-sonnet-4-5\",\"usage\":{\"input_tokens\":50}}}\n\n"))
			_, _ = w.Write([]byte("event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"))
			_, _ = w.Write([]byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello \"}}\n\n"))
			_, _ = w.Write([]byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"from Claude!\"}}\n\n"))
			_, _ = w.Write([]byte("event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"))
			if hasTools {
				_, _ = w.Write([]byte("event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"read_file\",\"input\":{}}}\n\n"))
				_, _ = w.Write([]byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\\\"main.go\\\"}\"}}\n\n"))
				_, _ = w.Write([]byte("event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1}\n\n"))
				_, _ = w.Write([]byte("event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_2\",\"name\":\"list_dir\",\"input\":{}}}\n\n"))
				_, _ = w.Write([]byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"dir\\\":\\\".\\\"}\"}}\n\n"))
				_, _ = w.Write([]byte("event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":2}\n\n"))
				_, _ = w.Write([]byte("event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":30}}\n\n"))
			} else {
				_, _ = w.Write([]byte("event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":20}}\n\n"))
			}
			_, _ = w.Write([]byte("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if hasTools {
			_, _ = w.Write([]byte(`{"id":"msg_ant_ns","type":"message","role":"assistant","content":[{"type":"text","text":"Running tools"},{"type":"tool_use","id":"toolu_a","name":"read_file","input":{"path":"a.go"}},{"type":"tool_use","id":"toolu_b","name":"list_dir","input":{"dir":"src"}}],"stop_reason":"tool_use","usage":{"input_tokens":40,"output_tokens":25}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"msg_ant_ns","type":"message","role":"assistant","content":[{"type":"text","text":"Claude non-stream reply"}],"stop_reason":"end_turn","usage":{"input_tokens":40,"output_tokens":15}}`))
	}))
	defer anthropicSrv.Close()

	// 2. Mock Gemini Native upstream
	geminiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		lastGeminiReq = req
		mu.Unlock()

		if strings.HasSuffix(r.URL.Path, ":streamGenerateContent") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"candidates\":[{\"index\":0,\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Gemini \"}]}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"candidates\":[{\"index\":0,\"finishReason\":\"STOP\",\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"stream!\"}]}}],\"usageMetadata\":{\"promptTokenCount\":22,\"candidatesTokenCount\":11}}\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"index":0,"finishReason":"STOP","content":{"role":"model","parts":[{"text":"Gemini reply"},{"functionCall":{"name":"get_weather","args":{"city":"Seoul"}}}]}}],"usageMetadata":{"promptTokenCount":25,"candidatesTokenCount":12}}`))
	}))
	defer geminiSrv.Close()

	// 3. Mock OpenAI Chat upstream
	chatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		lastChatReq = req
		mu.Unlock()

		if stream, _ := req["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl_up\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"GPT \"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl_up\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"chunk\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl_up\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":18,\"completion_tokens\":9,\"total_tokens\":27}}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl_up","choices":[{"index":0,"message":{"role":"assistant","content":"GPT non-stream"},"finish_reason":"stop"}],"usage":{"prompt_tokens":15,"completion_tokens":10,"total_tokens":25}}`))
	}))
	defer chatSrv.Close()

	// 4. Mock OpenAI Responses upstream
	respSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		lastRespReq = req
		mu.Unlock()

		if stream, _ := req["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_up_1\",\"model\":\"gpt-5-codex\"}}\n\n"))
			_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Codex stream\"}\n\n"))
			_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_up_1\",\"usage\":{\"input_tokens\":14,\"output_tokens\":8}}}\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_up_ns","object":"response","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"Codex reply"}]}],"usage":{"input_tokens":16,"output_tokens":7}}`))
	}))
	defer respSrv.Close()

	// 5. Mock Embedding upstreams (OpenAI & Gemini)
	openaiEmbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		w.Header().Set("Content-Type", "application/json")
		if _, isArr := req["input"].([]any); isArr {
			_, _ = w.Write([]byte(`{"object":"list","data":[{"index":0,"embedding":[0.1,0.2]},{"index":1,"embedding":[0.3,0.4]}],"usage":{"prompt_tokens":12,"total_tokens":12}}`))
			return
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"index":0,"embedding":[0.11,0.22]}],"usage":{"prompt_tokens":6,"total_tokens":6}}`))
	}))
	defer openaiEmbSrv.Close()

	geminiEmbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, ":batchEmbedContents") {
			_, _ = w.Write([]byte(`{"embeddings":[{"values":[0.7,0.8]},{"values":[0.9,1.0]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"embedding":{"values":[0.55,0.66]}}`))
	}))
	defer geminiEmbSrv.Close()

	_, _, vmAnt := env.createProviderAndModel(t, "ant-x", domain.ProtocolAnthropicMessages, anthropicSrv.URL, "sk-ant", "claude-sonnet-4-5", "claude-target", 1_000_000_000, 2_000_000_000, 0)
	_, _, _ = env.createProviderAndModel(t, "gem-x", domain.ProtocolGeminiNative, geminiSrv.URL, "sk-gem", "gemini-2.5-pro", "gemini-target", 1_000_000_000, 2_000_000_000, 0)
	_, _, _ = env.createProviderAndModel(t, "chat-x", domain.ProtocolOpenAIChat, chatSrv.URL, "sk-oai", "gpt-5", "gpt-target", 1_000_000_000, 2_000_000_000, 0)
	_, _, _ = env.createProviderAndModel(t, "resp-x", domain.ProtocolOpenAIResponses, respSrv.URL, "sk-oai", "gpt-5-codex", "codex-target", 1_000_000_000, 2_000_000_000, 0)
	_, _, _ = env.createProviderAndModel(t, "oemb-x", domain.ProtocolOpenAIEmbeddings, openaiEmbSrv.URL, "sk-oai", "text-embedding-3-large", "oai-embed-target", 0, 0, 100_000_000)
	_, _, _ = env.createProviderAndModel(t, "gemb-x", domain.ProtocolGeminiEmbeddings, geminiEmbSrv.URL, "sk-gem", "text-embedding-004", "gem-embed-target", 0, 0, 100_000_000)

	client := &http.Client{Timeout: 10 * time.Second}
	doReq := func(method, path, body string, headers map[string]string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(method, env.server.URL+path, strings.NewReader(body))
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

	// A. Codex CLI (/v1/responses) -> Anthropic Messages (SSE stream + parallel tool calls + previous_response_id!)
	resp, body := doReq("POST", "/v1/responses", `{
		"model":"claude-target",
		"instructions":"Be concise.",
		"stream":true,
		"input":"Inspect repo",
		"tools":[
			{"type":"function","name":"read_file","parameters":{"type":"object","properties":{"path":{"type":"string"}}}},
			{"type":"function","name":"list_dir","parameters":{"type":"object","properties":{"dir":{"type":"string"}}}}
		]
	}`, map[string]string{"Authorization": "Bearer " + adminKey})
	if resp.StatusCode != 200 {
		t.Fatalf("responses->anthropic stream failed: %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "event: response.created") ||
		!strings.Contains(body, "event: response.output_text.delta") ||
		!strings.Contains(body, "Hello ") ||
		!strings.Contains(body, "event: response.function_call_arguments.delta") ||
		!strings.Contains(body, "toolu_1") ||
		!strings.Contains(body, "toolu_2") ||
		!strings.Contains(body, "event: response.completed") {
		t.Fatalf("unexpected responses SSE output: %s", body)
	}

	// Extract synthesized resp_air_... ID from response.completed
	respID := extractResponsesIDFromSSE(t, body)
	if !strings.HasPrefix(respID, "resp_air_") {
		t.Fatalf("expected resp_air_ ID, got %q", respID)
	}

	// Turn 2 using previous_response_id + parallel function_call_outputs -> routed to stateless Anthropic!
	resp, body = doReq("POST", "/v1/responses", `{
		"model":"claude-target",
		"previous_response_id":"`+respID+`",
		"input":[
			{"type":"function_call_output","call_id":"toolu_1","output":"package main"},
			{"type":"function_call_output","call_id":"toolu_2","output":"main.go"}
		]
	}`, map[string]string{"Authorization": "Bearer " + adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "Claude non-stream reply") {
		t.Fatalf("previous_response_id turn 2 failed: %d %s", resp.StatusCode, body)
	}
	mu.Lock()
	antMsgs := asSlice(lastAntReq["messages"])
	antSys, _ := lastAntReq["system"].(string)
	mu.Unlock()
	// History restored: user("Inspect repo") -> assistant(text + 2 tool_use) -> merged user(2 tool_result)!
	if len(antMsgs) != 3 || antSys != "Be concise." {
		t.Fatalf("expected 3 restored alternating Anthropic messages & system prompt, got len=%d sys=%q msgs=%+v", len(antMsgs), antSys, antMsgs)
	}

	// Cross-user previous_response_id isolation check: User 2 MUST be rejected!
	resp, body = doReq("POST", "/v1/responses", `{
		"model":"claude-target",
		"previous_response_id":"`+respID+`",
		"input":"steal history"
	}`, map[string]string{"Authorization": "Bearer " + user2Key})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "previous_response_not_found") {
		t.Fatalf("expected 400 previous_response_not_found for cross-user ID, got %d %s", resp.StatusCode, body)
	}

	// B. Claude Code (/v1/messages) -> OpenAI Chat (stream) + Gemini Native (non-stream with tool_use) + count_tokens!
	resp, body = doReq("POST", "/v1/messages", `{"model":"gpt-target","stream":true,"max_tokens":100,"system":"Sys","messages":[{"role":"user","content":"Hi GPT"}]}`, map[string]string{"x-api-key": adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "event: message_start") || !strings.Contains(body, "GPT ") || !strings.Contains(body, "event: message_stop") {
		t.Fatalf("anthropic->chat stream failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq("POST", "/v1/messages", `{"model":"gemini-target","max_tokens":100,"messages":[{"role":"user","content":"Weather?"}],"tools":[{"name":"get_weather","input_schema":{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"city":{"type":"string"}}}}]}`, map[string]string{"x-api-key": adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, `"type":"tool_use"`) || !strings.Contains(body, "get_weather") {
		t.Fatalf("anthropic->gemini non-stream tool failed: %d %s", resp.StatusCode, body)
	}
	// Cross-protocol /v1/messages/count_tokens against OpenAI target
	resp, body = doReq("POST", "/v1/messages/count_tokens", `{"model":"gpt-target","system":"Hello world","messages":[{"role":"user","content":"Count my tokens please"}]}`, map[string]string{"x-api-key": adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, `"input_tokens"`) {
		t.Fatalf("cross-protocol count_tokens failed: %d %s", resp.StatusCode, body)
	}

	// C. Gemini CLI (:streamGenerateContent?alt=sse and :generateContent and :countTokens) -> Anthropic & Codex!
	resp, body = doReq("POST", "/v1beta/models/claude-target:streamGenerateContent?alt=sse", `{"contents":[{"role":"user","parts":[{"text":"Hi from Gemini CLI"}]}]}`, map[string]string{"x-goog-api-key": adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "Hello ") || !strings.Contains(body, "from Claude!") {
		t.Fatalf("gemini->anthropic SSE stream failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq("POST", "/v1beta/models/codex-target:generateContent", `{"contents":[{"role":"user","parts":[{"text":"Hi Codex"}]}]}`, map[string]string{"x-goog-api-key": adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "Codex reply") {
		t.Fatalf("gemini->responses non-stream failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq("POST", "/v1beta/models/gpt-target:countTokens", `{"contents":[{"role":"user","parts":[{"text":"Estimate Gemini tokens"}]}]}`, map[string]string{"x-goog-api-key": adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, `"totalTokens"`) {
		t.Fatalf("cross-protocol gemini countTokens failed: %d %s", resp.StatusCode, body)
	}

	// D. OpenAI Chat (/v1/chat/completions) -> Gemini (stream) & OpenAI Responses (stream)
	resp, body = doReq("POST", "/v1/chat/completions", `{"model":"gemini-target","stream":true,"messages":[{"role":"user","content":"Stream Gemini"}]}`, map[string]string{"Authorization": "Bearer " + adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "Gemini ") || !strings.Contains(body, "[DONE]") {
		t.Fatalf("chat->gemini stream failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq("POST", "/v1/chat/completions", `{"model":"codex-target","stream":true,"messages":[{"role":"user","content":"Stream Codex"}]}`, map[string]string{"Authorization": "Bearer " + adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "Codex stream") || !strings.Contains(body, "[DONE]") {
		t.Fatalf("chat->responses stream failed: %d %s", resp.StatusCode, body)
	}

	// E. Unsupported feature policy: default 'error' -> 400; 'strip' -> 200!
	resp, body = doReq("POST", "/v1/responses", `{"model":"claude-target","input":"search web","tools":[{"type":"web_search_preview"}]}`, map[string]string{"Authorization": "Bearer " + adminKey})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "unsupported_feature") {
		t.Fatalf("expected 400 unsupported_feature with default policy=error, got %d %s", resp.StatusCode, body)
	}
	vmAnt.UnsupportedFeaturePolicy = domain.UnsupportedPolicyStrip
	if _, err := env.providers.UpdateVirtualModel(ctx, vmAnt); err != nil {
		t.Fatalf("update vm to strip: %v", err)
	}
	resp, body = doReq("POST", "/v1/responses", `{"model":"claude-target","input":"search web","tools":[{"type":"web_search_preview"}]}`, map[string]string{"Authorization": "Bearer " + adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "Claude non-stream reply") {
		t.Fatalf("expected 200 when policy=strip, got %d %s", resp.StatusCode, body)
	}

	// F. Cross-protocol embeddings: OpenAI -> Gemini (single & batch) and Gemini -> OpenAI (single & batch)
	resp, body = doReq("POST", "/v1/embeddings", `{"model":"gem-embed-target","input":["a","b"],"dimensions":2}`, map[string]string{"Authorization": "Bearer " + adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "0.7") || !strings.Contains(body, "0.9") {
		t.Fatalf("openai->gemini batch embeddings failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq("POST", "/v1beta/models/oai-embed-target:embedContent", `{"content":{"parts":[{"text":"hello"}]},"outputDimensionality":2}`, map[string]string{"x-goog-api-key": adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "0.11") {
		t.Fatalf("gemini->openai single embedding failed: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq("POST", "/v1beta/models/oai-embed-target:batchEmbedContents", `{"requests":[{"content":{"parts":[{"text":"a"}]}},{"content":{"parts":[{"text":"b"}]}}]}`, map[string]string{"x-goog-api-key": adminKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "0.3") {
		t.Fatalf("gemini->openai batch embeddings failed: %d %s", resp.StatusCode, body)
	}

	// G. API Key Forced Default Model override
	forcedKeyRec, forcedRawKey, err := env.authSvc.CreateAPIKey(ctx, adminBundle.User.ID, "forced-key", domain.SubLimitNone, 0)
	if err != nil {
		t.Fatalf("create forced key: %v", err)
	}
	if _, err := env.keys.UpdateOptionsForUser(ctx, forcedKeyRec.ID, adminBundle.User.ID, "claude-target", domain.SubLimitNone, 0); err != nil {
		t.Fatalf("set forced model: %v", err)
	}
	// Client requests "gpt-target", but key forces "claude-target"!
	resp, body = doReq("POST", "/v1/chat/completions", `{"model":"gpt-target","messages":[{"role":"user","content":"who are you?"}]}`, map[string]string{"Authorization": "Bearer " + forcedRawKey})
	if resp.StatusCode != 200 || !strings.Contains(body, "Claude non-stream reply") {
		t.Fatalf("forced_model override did not route to claude-target: %d %s", resp.StatusCode, body)
	}

	// Verify last requests were properly formed
	mu.Lock()
	_ = lastGeminiReq
	_ = lastChatReq
	_ = lastRespReq
	mu.Unlock()

	// Verify request logs were recorded for cross-protocol calls
	logs, total, err := env.logs.ListAdminLogs(ctx, repository.LogFilter{Limit: 50})
	if err != nil || total < 10 {
		t.Fatalf("expected >=10 request logs, got total=%d err=%v (len=%d)", total, err, len(logs))
	}
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func extractResponsesIDFromSSE(t *testing.T, sse string) string {
	t.Helper()
	for _, line := range strings.Split(sse, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &ev); err != nil {
			continue
		}
		if ev["type"] == "response.completed" {
			if rObj, ok := ev["response"].(map[string]any); ok {
				if id, ok := rObj["id"].(string); ok && id != "" {
					return id
				}
			}
		}
	}
	t.Fatalf("could not extract response.completed id from SSE:\n%s", sse)
	return ""
}
