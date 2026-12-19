package logging

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

func TestExtractNormalizedMessagesCanonicalKeys(t *testing.T) {
	trace := map[string]any{
		"request": map[string]any{
			"system_prompts": []string{"be helpful"},
			"messages": []map[string]any{
				{"role": "user", "parts": []map[string]any{{"type": "text", "text": "hi"}}},
				{"role": "tool", "parts": []map[string]any{{"type": "tool_result", "tool_call_id": "call_1", "tool_name": "lookup", "text": "result-data"}}},
			},
		},
		"response": map[string]any{
			"parts": []map[string]any{{"type": "tool_call", "tool_call_id": "call_2", "tool_name": "weather", "arguments_json": "{\"city\":\"Seoul\"}"}},
		},
	}
	raw, _ := json.Marshal(trace)
	msgs := extractNormalizedMessages(domain.ProtocolOpenAIResponses, `{}`, `{}`, string(raw))
	if len(msgs) != 4 {
		t.Fatalf("expected 4 messages, got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].Role != "system" || msgs[0].Content != "be helpful" {
		t.Fatalf("system prompt missing: %+v", msgs[0])
	}
	if msgs[2].Role != "tool" || msgs[2].ToolCallID != "call_1" || msgs[2].Name != "lookup" || msgs[2].Content != "result-data" {
		t.Fatalf("tool result wrong: %+v", msgs[2])
	}
	calls, _ := msgs[3].ToolCalls.([]map[string]any)
	if len(calls) != 1 {
		t.Fatalf("tool call missing: %+v", msgs[3])
	}
}

func TestExtractNormalizedMessagesStreamingSSE(t *testing.T) {
	req := `{"messages":[{"role":"user","content":"hello"}]}`
	stream := "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\ndata: [DONE]\n\n"
	msgs := extractNormalizedMessages(domain.ProtocolOpenAIChat, req, stream, "")
	if len(msgs) != 2 || msgs[1].Role != "assistant" || msgs[1].Content != "Hello" {
		t.Fatalf("streaming response not restored: %+v", msgs)
	}

	bad := "data: {not-json}\n\n"
	if msgs := extractNormalizedMessages(domain.ProtocolOpenAIChat, req, bad, ""); len(msgs) != 0 {
		t.Fatalf("unrecoverable stream should be excluded, got %+v", msgs)
	}
	if !strings.Contains(stream, "[DONE]") {
		t.Fatal("sanity")
	}
}
