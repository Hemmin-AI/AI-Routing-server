package logging

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

type ExportOptions struct {
	Format         string // "messages_jsonl" | "raw_trace_jsonl"
	ReapplyMasking bool
}

type exportedMessage struct {
	Role       string `json:"role"`
	Content    any    `json:"content,omitempty"`
	ToolCalls  any    `json:"tool_calls,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	Name       string `json:"name,omitempty"`
}

// ExportJSONL writes matching recorded conversations as JSONL (standard SFT messages or full raw trace),
// optionally re-applying the current masking ruleset before output.
func ExportJSONL(
	ctx context.Context,
	w io.Writer,
	cfg domain.SystemSettings,
	logs []domain.RequestLog,
	recorder *Recorder,
	opts ExportOptions,
) (int, error) {
	if recorder == nil {
		return 0, fmt.Errorf("%w: conversation recorder not configured", domain.ErrValidation)
	}
	format := strings.TrimSpace(opts.Format)
	if format == "" {
		format = "messages_jsonl"
	}
	if format != "messages_jsonl" && format != "raw_trace_jsonl" {
		return 0, fmt.Errorf("%w: unsupported export format %q", domain.ErrValidation, format)
	}

	var masker *Masker
	if opts.ReapplyMasking {
		m, err := NewMasker(cfg.MaskingPresets, cfg.MaskingCustomRules)
		if err == nil {
			masker = m
		}
	}

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	exported := 0

	for _, l := range logs {
		if ctx.Err() != nil {
			return exported, ctx.Err()
		}
		if !l.BodyLogged || l.BodyObjectKey == "" {
			continue
		}
		payload, err := recorder.Load(ctx, l.BodyObjectKey)
		if err != nil {
			continue
		}

		reqBody := payload.RequestBody
		respBody := payload.ResponseBody
		canonJSON := payload.CanonicalJSON
		if masker != nil {
			reqBody, _ = masker.MaskJSONString(reqBody)
			respBody, _ = masker.MaskJSONString(respBody)
			if canonJSON != "" {
				canonJSON, _ = masker.MaskJSONString(canonJSON)
			}
		}

		if format == "raw_trace_jsonl" {
			row := map[string]any{
				"id":                l.ID.String(),
				"request_id":        l.RequestID,
				"created_at":        l.CreatedAt.UTC().Format(time.RFC3339),
				"user_email":        l.UserEmail,
				"api_key_name":      l.APIKeyName,
				"ingress_protocol":  l.IngressProtocol,
				"egress_protocol":   l.EgressProtocol,
				"requested_model":   l.RequestedModel,
				"virtual_model":     l.VirtualModelName,
				"provider_name":     l.ProviderName,
				"upstream_model_id": l.UpstreamModelID,
				"is_byok":           l.IsBYOK,
				"is_streaming":      l.IsStreaming,
				"status":            l.Status,
				"http_status":       l.HTTPStatus,
				"latency_ms":        l.LatencyMS,
				"tokens": map[string]int64{
					"input":       l.InputTokens,
					"output":      l.OutputTokens,
					"cache_read":  l.CacheReadTokens,
					"cache_write": l.CacheWriteTokens,
					"reasoning":   l.ReasoningTokens,
					"total":       l.TotalTokens,
				},
				"cost_nano_usd":  l.CostNanoUSD,
				"masked":         payload.Masked || masker != nil,
				"user_deleted":   l.UserDeletedAt != nil,
				"request_body":   parseRawOrString(reqBody),
				"response_body":  parseRawOrString(respBody),
				"canonical_json": parseRawOrString(canonJSON),
			}
			if err := enc.Encode(row); err != nil {
				return exported, err
			}
			exported++
			continue
		}

		// Standard messages_jsonl format for SFT / evaluation pipelines
		msgs := extractNormalizedMessages(l.IngressProtocol, reqBody, respBody, canonJSON)
		if len(msgs) == 0 {
			continue
		}
		row := map[string]any{
			"request_id":       l.RequestID,
			"model":            l.RequestedModel,
			"ingress_protocol": l.IngressProtocol,
			"status":           l.Status,
			"created_at":       l.CreatedAt.UTC().Format(time.RFC3339),
			"messages":         msgs,
		}
		if err := enc.Encode(row); err != nil {
			return exported, err
		}
		exported++
	}

	return exported, nil
}

func parseRawOrString(s string) any {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil
	}
	var v any
	if err := json.Unmarshal([]byte(trimmed), &v); err == nil {
		return v
	}
	return s
}

func extractNormalizedMessages(protocol, reqBody, respBody, canonJSON string) []exportedMessage {
	// 1. Prefer CanonicalJSON trace if present (cross-protocol requests)
	if strings.TrimSpace(canonJSON) != "" {
		var trace struct {
			Request struct {
				SystemPrompts []string `json:"SystemPrompts"`
				Messages      []struct {
					Role  string `json:"Role"`
					Parts []struct {
						Type      string `json:"Type"`
						Text      string `json:"Text"`
						ToolID    string `json:"ToolID"`
						ToolName  string `json:"ToolName"`
						ToolInput string `json:"ToolInput"`
						ToolOut   string `json:"ToolOut"`
					} `json:"Parts"`
				} `json:"Messages"`
			} `json:"request"`
			Response struct {
				Parts []struct {
					Type      string `json:"Type"`
					Text      string `json:"Text"`
					ToolID    string `json:"ToolID"`
					ToolName  string `json:"ToolName"`
					ToolInput string `json:"ToolInput"`
				} `json:"Parts"`
			} `json:"response"`
		}
		if err := json.Unmarshal([]byte(canonJSON), &trace); err == nil && (len(trace.Request.Messages) > 0 || len(trace.Response.Parts) > 0) {
			var out []exportedMessage
			for _, sp := range trace.Request.SystemPrompts {
				if strings.TrimSpace(sp) != "" {
					out = append(out, exportedMessage{Role: "system", Content: sp})
				}
			}
			for _, m := range trace.Request.Messages {
				var texts []string
				var toolCalls []map[string]any
				for _, p := range m.Parts {
					switch p.Type {
					case "text":
						texts = append(texts, p.Text)
					case "tool_call":
						toolCalls = append(toolCalls, map[string]any{
							"id":   p.ToolID,
							"type": "function",
							"function": map[string]any{
								"name":      p.ToolName,
								"arguments": p.ToolInput,
							},
						})
					case "tool_result":
						out = append(out, exportedMessage{
							Role:       "tool",
							ToolCallID: p.ToolID,
							Name:       p.ToolName,
							Content:    p.ToolOut,
						})
					}
				}
				if len(texts) > 0 || len(toolCalls) > 0 {
					msg := exportedMessage{Role: m.Role}
					if len(texts) > 0 {
						msg.Content = strings.Join(texts, "\n")
					}
					if len(toolCalls) > 0 {
						msg.ToolCalls = toolCalls
					}
					out = append(out, msg)
				}
			}
			var rTexts []string
			var rTools []map[string]any
			for _, p := range trace.Response.Parts {
				switch p.Type {
				case "text":
					rTexts = append(rTexts, p.Text)
				case "tool_call":
					rTools = append(rTools, map[string]any{
						"id":   p.ToolID,
						"type": "function",
						"function": map[string]any{
							"name":      p.ToolName,
							"arguments": p.ToolInput,
						},
					})
				}
			}
			if len(rTexts) > 0 || len(rTools) > 0 {
				msg := exportedMessage{Role: "assistant"}
				if len(rTexts) > 0 {
					msg.Content = strings.Join(rTexts, "\n")
				}
				if len(rTools) > 0 {
					msg.ToolCalls = rTools
				}
				out = append(out, msg)
			}
			if len(out) > 0 {
				return out
			}
		}
	}

	// 2. Fallback: extract from protocol-native RequestBody + ResponseBody
	var reqMap map[string]any
	_ = json.Unmarshal([]byte(reqBody), &reqMap)
	var respMap map[string]any
	_ = json.Unmarshal([]byte(respBody), &respMap)

	var out []exportedMessage
	switch protocol {
	case domain.ProtocolOpenAIChat:
		if rawMsgs, ok := reqMap["messages"].([]any); ok {
			for _, item := range rawMsgs {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				role, _ := m["role"].(string)
				tcid, _ := m["tool_call_id"].(string)
				name, _ := m["name"].(string)
				out = append(out, exportedMessage{
					Role:       role,
					Content:    m["content"],
					ToolCalls:  m["tool_calls"],
					ToolCallID: tcid,
					Name:       name,
				})
			}
		}
		if choices, ok := respMap["choices"].([]any); ok && len(choices) > 0 {
			if c0, ok := choices[0].(map[string]any); ok {
				if msg, ok := c0["message"].(map[string]any); ok {
					out = append(out, exportedMessage{
						Role:      "assistant",
						Content:   msg["content"],
						ToolCalls: msg["tool_calls"],
					})
				}
			}
		}

	case domain.ProtocolAnthropicMessages:
		if sys, ok := reqMap["system"].(string); ok && sys != "" {
			out = append(out, exportedMessage{Role: "system", Content: sys})
		}
		if rawMsgs, ok := reqMap["messages"].([]any); ok {
			for _, item := range rawMsgs {
				if m, ok := item.(map[string]any); ok {
					role, _ := m["role"].(string)
					out = append(out, exportedMessage{Role: role, Content: m["content"]})
				}
			}
		}
		if content, ok := respMap["content"]; ok {
			out = append(out, exportedMessage{Role: "assistant", Content: content})
		}

	case domain.ProtocolOpenAIResponses:
		if instr, ok := reqMap["instructions"].(string); ok && instr != "" {
			out = append(out, exportedMessage{Role: "system", Content: instr})
		}
		if inp, ok := reqMap["input"].(string); ok && inp != "" {
			out = append(out, exportedMessage{Role: "user", Content: inp})
		} else if inpArr, ok := reqMap["input"].([]any); ok {
			for _, item := range inpArr {
				if m, ok := item.(map[string]any); ok {
					role, _ := m["role"].(string)
					if role == "" {
						role = "user"
					}
					out = append(out, exportedMessage{Role: role, Content: m["content"]})
				}
			}
		}
		if outText, ok := respMap["output_text"].(string); ok && outText != "" {
			out = append(out, exportedMessage{Role: "assistant", Content: outText})
		} else if output, ok := respMap["output"]; ok {
			out = append(out, exportedMessage{Role: "assistant", Content: output})
		}

	case domain.ProtocolGeminiNative:
		if contents, ok := reqMap["contents"].([]any); ok {
			for _, item := range contents {
				if m, ok := item.(map[string]any); ok {
					role, _ := m["role"].(string)
					if role == "model" {
						role = "assistant"
					}
					if role == "" {
						role = "user"
					}
					out = append(out, exportedMessage{Role: role, Content: m["parts"]})
				}
			}
		}
		if cands, ok := respMap["candidates"].([]any); ok && len(cands) > 0 {
			if c0, ok := cands[0].(map[string]any); ok {
				if content, ok := c0["content"].(map[string]any); ok {
					out = append(out, exportedMessage{Role: "assistant", Content: content["parts"]})
				}
			}
		}
	}

	if len(out) == 0 && (strings.TrimSpace(reqBody) != "" || strings.TrimSpace(respBody) != "") {
		if strings.TrimSpace(reqBody) != "" {
			out = append(out, exportedMessage{Role: "user", Content: reqBody})
		}
		if strings.TrimSpace(respBody) != "" {
			out = append(out, exportedMessage{Role: "assistant", Content: respBody})
		}
	}
	return out
}
