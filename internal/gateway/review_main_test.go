package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

func TestReviewOpenAIUsageNoDoubleCount(t *testing.T) {
	chat := map[string]any{
		"usage": map[string]any{
			"prompt_tokens":     float64(100),
			"completion_tokens": float64(50),
			"total_tokens":      float64(150),
			"prompt_tokens_details": map[string]any{
				"cached_tokens": float64(30),
			},
			"completion_tokens_details": map[string]any{
				"reasoning_tokens": float64(20),
			},
		},
	}
	chatRes := parseUsageFromObject(domain.ProtocolOpenAIChat, "", chat)
	if !chatRes.Known {
		t.Fatal("expected known chat usage")
	}
	if billing.SimpleSumTokens(chatRes.Tokens) != 150 {
		t.Fatalf("chat total = %d, want 150 (%+v)", billing.SimpleSumTokens(chatRes.Tokens), chatRes.Tokens)
	}
	responses := map[string]any{
		"usage": map[string]any{
			"input_tokens":  float64(100),
			"output_tokens": float64(50),
			"total_tokens":  float64(150),
			"input_tokens_details": map[string]any{
				"cached_tokens": float64(30),
			},
			"output_tokens_details": map[string]any{
				"reasoning_tokens": float64(20),
			},
		},
	}
	resResponses := parseUsageFromObject(domain.ProtocolOpenAIResponses, "", responses)
	if billing.SimpleSumTokens(resResponses.Tokens) != 150 {
		t.Fatalf("responses total = %d, want 150 (%+v)", billing.SimpleSumTokens(resResponses.Tokens), resResponses.Tokens)
	}
	model := domain.UpstreamModel{
		InputNanoUSDPerMTok:     1_000_000_000,
		OutputNanoUSDPerMTok:    2_000_000_000,
		CacheReadNanoUSDPerMTok: 100_000_000,
		ReasoningNanoUSDPerMTok: 3_000_000_000,
	}
	// 70*1 + 30*0.1 + 30*2 + 20*3 = 193 thousand nano-USD (tokens/1e6 * rate).
	wantCost := int64(70*1_000 + 30*100 + 30*2_000 + 20*3_000)
	for name, u := range map[string]domain.UsageTokens{"chat": chatRes.Tokens, "responses": resResponses.Tokens} {
		if got := billing.CalculateCostNanoUSD(u, model); got != wantCost {
			t.Fatalf("%s cost = %d, want %d (%+v)", name, got, wantCost, u)
		}
	}
}

func TestReviewEmbeddingTierPricing(t *testing.T) {
	model := domain.UpstreamModel{
		InputNanoUSDPerMTok:     1_000_000_000,
		EmbeddingNanoUSDPerMTok: 100_000_000,
		PricingTiers: []domain.PricingTier{
			{MinPromptTokens: 1000, EmbeddingNanoUSDPerMTok: 2_000_000_000},
		},
	}
	// Embedding tiers use embedding tokens as the tier basis.
	cost := billing.CalculateCostNanoUSD(domain.UsageTokens{EmbeddingTokens: 1000}, model)
	if cost != 2_000_000 {
		t.Fatalf("embedding tier cost = %d, want 2000000", cost)
	}
	// Generation tiers still use input tokens as basis.
	genCost := billing.CalculateCostNanoUSD(domain.UsageTokens{InputTokens: 100, OutputTokens: 0}, model)
	if genCost != 100_000 {
		t.Fatalf("generation tier cost = %d, want 100000", genCost)
	}
}

func TestReviewGeminiUsageJSONArrayChunking(t *testing.T) {
	payload := `[{"candidates":[{"content":{"parts":[{"text":"hi"}]}}]},{"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":5,"totalTokenCount":17}},{"usageMetadata":{"promptTokenCount":20,"candidatesTokenCount":7,"thoughtsTokenCount":3,"totalTokenCount":30}}]`
	for _, split := range []int{1, 3, 7, len(payload)} {
		acc := NewSSEUsageAccumulator(domain.ProtocolGeminiNative)
		for i := 0; i < len(payload); i += split {
			end := i + split
			if end > len(payload) {
				end = len(payload)
			}
			acc.Write([]byte(payload[i:end]))
		}
		got := acc.Finish()
		if !got.Known || got.Tokens.InputTokens != 20 || got.Tokens.OutputTokens != 7 || got.Tokens.ReasoningTokens != 3 || got.Tokens.TotalTokens != 30 {
			t.Fatalf("split %d usage = %+v, want 20/7/3/30", split, got)
		}
	}
	// SSE path remains functional.
	acc := NewSSEUsageAccumulator(domain.ProtocolGeminiNative)
	acc.Write([]byte("data: {\"usageMetadata\":{\"promptTokenCount\":4,\"candidatesTokenCount\":2}}\n\n"))
	if got := acc.Finish(); !got.Known || got.Tokens.InputTokens != 4 || got.Tokens.OutputTokens != 2 {
		t.Fatalf("sse gemini usage = %+v", got)
	}
}

func TestReviewResponsesStreamFailuresAndIncomplete(t *testing.T) {
	for _, event := range []string{
		`{"type":"response.failed","response":{"error":{"message":"boom-failed"}}}`,
		`{"type":"error","error":{"message":"boom-error"}}`,
	} {
		stream := "data: " + event + "\n\n"
		var stopSeen bool
		err := streamParseOpenAIResponses(strings.NewReader(stream), func(ev CanonicalStreamEvent) error {
			if ev.Type == StreamEventMessageStop {
				stopSeen = true
			}
			return nil
		})
		var upstreamErr *UpstreamStreamError
		if !errors.As(err, &upstreamErr) {
			t.Fatalf("expected UpstreamStreamError for %s, got %v", event, err)
		}
		if stopSeen {
			t.Fatalf("stop event must not be emitted for %s", event)
		}
	}
	// Output then malformed JSON must return a decode error without normal completion.
	bad := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n" +
		"data: {not-json}\n\n"
	var stopSeen bool
	err := streamParseOpenAIResponses(strings.NewReader(bad), func(ev CanonicalStreamEvent) error {
		if ev.Type == StreamEventMessageStop {
			stopSeen = true
		}
		return nil
	})
	var decodeErr *StreamDecodeError
	if !errors.As(err, &decodeErr) || stopSeen {
		t.Fatalf("expected StreamDecodeError without stop, err=%v stop=%v", err, stopSeen)
	}

	// response.incomplete -> emitter emits response.incomplete/status=incomplete and no completed.
	rec := httptest.NewRecorder()
	em := newOpenAIResponsesSSEEmitter(rec, "m", "resp_test")
	stream := "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_test\",\"model\":\"m\"}}\n\n" +
		"data: {\"type\":\"response.output_text.delta\",\"delta\":\"cut\"}\n\n" +
		"data: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\"}}\n\n"
	if err := streamParseOpenAIResponses(strings.NewReader(stream), em.Emit); err != nil {
		t.Fatal(err)
	}
	if _, err := em.Finish(); err != nil {
		t.Fatal(err)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "event: response.incomplete") || strings.Contains(body, "event: response.completed") {
		t.Fatalf("unexpected incomplete stream: %s", body)
	}
	if !strings.Contains(body, `"status":"incomplete"`) || !strings.Contains(body, `"reason":"max_tokens"`) {
		t.Fatalf("missing incomplete details: %s", body)
	}
}

func TestReviewResponsesEmitterReusesItemIDsAndOrder(t *testing.T) {
	rec := httptest.NewRecorder()
	em := newOpenAIResponsesSSEEmitter(rec, "m", "resp_ids")
	events := []CanonicalStreamEvent{
		{Type: StreamEventMessageStart, ResponseID: "resp_ids", Model: "m"},
		{Type: StreamEventTextDelta, Text: "hello"},
		{Type: StreamEventToolCallStart, ToolIndex: 0, ToolCallID: "call_a", ToolName: "alpha"},
		{Type: StreamEventToolCallArgsDelta, ToolIndex: 0, ArgsDelta: `{"a":1}`},
		{Type: StreamEventToolCallStart, ToolIndex: 1, ToolCallID: "call_b", ToolName: "beta"},
		{Type: StreamEventToolCallArgsDelta, ToolIndex: 1, ArgsDelta: `{"b":2}`},
		{Type: StreamEventMessageStop, StopReason: "tool_calls"},
	}
	for _, ev := range events {
		if err := em.Emit(ev); err != nil {
			t.Fatal(err)
		}
	}
	var completedOutput []map[string]any
	doneByIndex := map[int]string{}
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &obj); err != nil {
			continue
		}
		typ, _ := obj["type"].(string)
		switch typ {
		case "response.output_item.done":
			idx := int(obj["output_index"].(float64))
			item, _ := obj["item"].(map[string]any)
			doneByIndex[idx], _ = item["id"].(string)
		case "response.completed":
			respObj, _ := obj["response"].(map[string]any)
			out, _ := respObj["output"].([]any)
			for _, it := range out {
				m, _ := it.(map[string]any)
				completedOutput = append(completedOutput, m)
			}
		}
	}
	if len(completedOutput) != 3 || len(doneByIndex) != 3 {
		t.Fatalf("completed output=%d done=%d, want 3/3\n%s", len(completedOutput), len(doneByIndex), rec.Body.String())
	}
	seen := map[string]bool{}
	for idx, item := range completedOutput {
		id, _ := item["id"].(string)
		if id == "" || seen[id] {
			t.Fatalf("completed item id missing or duplicate at %d: %+v", idx, completedOutput)
		}
		seen[id] = true
		if doneByIndex[idx] != id {
			t.Fatalf("index %d completed id %q != done id %q", idx, id, doneByIndex[idx])
		}
	}
}

func TestReviewAnthropicParallelToolCallsPreserved(t *testing.T) {
	rec := httptest.NewRecorder()
	em := newAnthropicSSEEmitter(rec, "m")
	events := []CanonicalStreamEvent{
		{Type: StreamEventMessageStart, ResponseID: "msg1", Model: "m"},
		{Type: StreamEventToolCallStart, ToolIndex: 0, ToolCallID: "call_a", ToolName: "alpha"},
		{Type: StreamEventToolCallStart, ToolIndex: 1, ToolCallID: "call_b", ToolName: "beta"},
		{Type: StreamEventToolCallArgsDelta, ToolIndex: 0, ArgsDelta: `{"a":`},
		{Type: StreamEventToolCallArgsDelta, ToolIndex: 1, ArgsDelta: `{"b":`},
		{Type: StreamEventToolCallArgsDelta, ToolIndex: 0, ArgsDelta: `1}`},
		{Type: StreamEventToolCallArgsDelta, ToolIndex: 1, ArgsDelta: `2}`},
		{Type: StreamEventToolCallEnd, ToolIndex: 0},
		{Type: StreamEventToolCallEnd, ToolIndex: 1},
		{Type: StreamEventMessageStop, StopReason: "tool_calls"},
	}
	for _, ev := range events {
		if err := em.Emit(ev); err != nil {
			t.Fatal(err)
		}
	}
	type block struct {
		id, name, args string
		kind           string
	}
	blocks := map[int]*block{}
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &obj); err != nil {
			continue
		}
		typ, _ := obj["type"].(string)
		switch typ {
		case "content_block_start":
			idx := int(obj["index"].(float64))
			cb, _ := obj["content_block"].(map[string]any)
			b := &block{}
			b.kind, _ = cb["type"].(string)
			b.id, _ = cb["id"].(string)
			b.name, _ = cb["name"].(string)
			blocks[idx] = b
		case "content_block_delta":
			idx := int(obj["index"].(float64))
			delta, _ := obj["delta"].(map[string]any)
			if delta["type"] == "input_json_delta" {
				blocks[idx].args += delta["partial_json"].(string)
			}
		}
	}
	toolBlocks := []*block{}
	for _, b := range blocks {
		if b.kind == "tool_use" {
			toolBlocks = append(toolBlocks, b)
		}
	}
	if len(toolBlocks) != 2 {
		t.Fatalf("tool_use blocks = %d, want 2\n%s", len(toolBlocks), rec.Body.String())
	}
	got := map[string]string{}
	for _, b := range toolBlocks {
		got[b.id] = b.name + "|" + b.args
	}
	if got["call_a"] != "alpha|{\"a\":1}" || got["call_b"] != "beta|{\"b\":2}" {
		t.Fatalf("unexpected tool blocks: %+v\n%s", got, rec.Body.String())
	}
}

func TestReviewGeminiParallelToolResultMatching(t *testing.T) {
	req := &CanonicalRequest{RequestedModel: "m"}
	raw := map[string]any{
		"contents": []any{
			map[string]any{
				"role": "model",
				"parts": []any{
					map[string]any{"functionCall": map[string]any{"id": "call_1", "name": "lookup", "args": map[string]any{"x": 1}}},
					map[string]any{"functionCall": map[string]any{"id": "call_2", "name": "lookup", "args": map[string]any{"x": 2}}},
				},
			},
			map[string]any{
				"role": "user",
				"parts": []any{
					map[string]any{"functionResponse": map[string]any{"name": "lookup", "response": map[string]any{"v": 1}}},
					map[string]any{"functionResponse": map[string]any{"name": "lookup", "response": map[string]any{"v": 2}}},
				},
			},
		},
	}
	canon, err := decodeGeminiRequest(raw, "m", false)
	if err != nil {
		t.Fatal(err)
	}
	var results []CanonicalPart
	for _, m := range canon.Messages {
		for _, p := range m.Parts {
			if p.Type == "tool_result" {
				results = append(results, p)
			}
		}
	}
	if len(results) != 2 || results[0].ToolCallID != "call_1" || results[1].ToolCallID != "call_2" {
		t.Fatalf("ordered tool results matched incorrectly: %+v", results)
	}

	// Explicit IDs win even when responses arrive out of order.
	raw["contents"].([]any)[1] = map[string]any{
		"role": "user",
		"parts": []any{
			map[string]any{"functionResponse": map[string]any{"id": "call_2", "name": "lookup", "response": map[string]any{"v": 2}}},
			map[string]any{"functionResponse": map[string]any{"name": "lookup", "response": map[string]any{"v": 1}}},
		},
	}
	canon, err = decodeGeminiRequest(raw, "m", false)
	if err != nil {
		t.Fatal(err)
	}
	results = results[:0]
	for _, m := range canon.Messages {
		for _, p := range m.Parts {
			if p.Type == "tool_result" {
				results = append(results, p)
			}
		}
	}
	if len(results) != 2 || results[0].ToolCallID != "call_2" || results[1].ToolCallID != "call_1" {
		t.Fatalf("explicit-ID tool results matched incorrectly: %+v", results)
	}
	_ = req
}

func TestReviewGeminiCandidatePolicy(t *testing.T) {
	req := &CanonicalRequest{RequestedModel: "m", CandidateCount: 2}
	err := ApplyUnsupportedFeaturePolicy(req, domain.ProtocolGeminiNative, domain.UnsupportedPolicyError)
	if err == nil {
		t.Fatal("expected error policy to reject Gemini n>1")
	}
	req = &CanonicalRequest{RequestedModel: "m", CandidateCount: 2}
	if err := ApplyUnsupportedFeaturePolicy(req, domain.ProtocolGeminiNative, domain.UnsupportedPolicyStrip); err != nil {
		t.Fatal(err)
	}
	if req.CandidateCount != 1 {
		t.Fatalf("strip policy candidate count = %d, want 1", req.CandidateCount)
	}
}

func TestReviewResponsesParseInvalidDoesNotEmitStop(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"message\":\"nope\"}}}\n\n")
	var events []CanonicalStreamEvent
	err := streamParseOpenAIResponses(&buf, func(ev CanonicalStreamEvent) error {
		events = append(events, ev)
		return nil
	})
	if err == nil || len(events) != 0 {
		t.Fatalf("expected error and no events, err=%v events=%+v", err, events)
	}
}
