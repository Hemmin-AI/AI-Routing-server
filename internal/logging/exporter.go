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

// ConversationMessage is the user-facing normalized chat message exposed by
// the session transcript API.
type ConversationMessage struct {
	Role       string `json:"role"`
	Content    any    `json:"content,omitempty"`
	ToolCalls  any    `json:"tool_calls,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	Name       string `json:"name,omitempty"`
}

// ExtractConversationMessages normalizes a stored conversation payload into a
// protocol-independent role/content message list for transcript display.
func ExtractConversationMessages(protocol, reqBody, respBody, canonJSON string) []ConversationMessage {
	msgs := extractNormalizedMessages(protocol, reqBody, respBody, canonJSON)
	out := make([]ConversationMessage, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, ConversationMessage{
			Role:       m.Role,
			Content:    m.Content,
			ToolCalls:  m.ToolCalls,
			ToolCallID: m.ToolCallID,
			Name:       m.Name,
		})
	}
	return out
}

func messageFingerprint(m ConversationMessage) string {
	b, _ := json.Marshal(m)
	return string(b)
}

func fingerprintSlice(msgs []ConversationMessage) []string {
	out := make([]string, len(msgs))
	for i := range msgs {
		out[i] = messageFingerprint(msgs[i])
	}
	return out
}

// longestOverlap returns the largest k <= min(len(a), len(b)) such that the
// suffix of a of length k equals the prefix of b of length k. It runs in
// linear time using the KMP prefix function over the precomputed fingerprints.
func longestOverlap(a, b []string) int {
	n := len(b)
	if n == 0 || len(a) == 0 {
		return 0
	}
	// Build prefix function for b.
	pi := make([]int, n)
	for i := 1; i < n; i++ {
		j := pi[i-1]
		for j > 0 && b[i] != b[j] {
			j = pi[j-1]
		}
		if b[i] == b[j] {
			j++
		}
		pi[i] = j
	}
	j := 0
	for i := 0; i < len(a); i++ {
		for j > 0 && a[i] != b[j] {
			j = pi[j-1]
		}
		if a[i] == b[j] {
			j++
		}
		if j == n && i < len(a)-1 {
			j = pi[j-1]
		}
	}
	return j
}

// MergeConversationTranscript appends only the new tail of next to transcript,
// handling both stateless clients that resend full history and stateful clients
// that send only the latest turn.
func MergeConversationTranscript(transcript, next []ConversationMessage) []ConversationMessage {
	if len(next) == 0 {
		return transcript
	}
	if len(transcript) == 0 {
		return append(transcript, next...)
	}
	transcriptFP := fingerprintSlice(transcript)
	nextFP := fingerprintSlice(next)
	if k := longestOverlap(transcriptFP, nextFP); k > 0 {
		if k == len(next) {
			return transcript
		}
		return append(transcript, next[k:]...)
	}
	// No overlap: if next is a strict prefix of the already captured transcript
	// (e.g. an out-of-order/older snapshot), ignore it.
	if len(next) <= len(transcript) {
		prefix := true
		for i := range nextFP {
			if transcriptFP[i] != nextFP[i] {
				prefix = false
				break
			}
		}
		if prefix {
			return transcript
		}
	}
	return append(transcript, next...)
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
				SystemPrompts []string `json:"system_prompts"`
				Messages      []struct {
					Role  string `json:"role"`
					Parts []struct {
						Type      string `json:"type"`
						Text      string `json:"text"`
						ToolID    string `json:"tool_call_id"`
						ToolName  string `json:"tool_name"`
						ToolInput string `json:"arguments_json"`
					} `json:"parts"`
				} `json:"messages"`
			} `json:"request"`
			Response struct {
				Parts []struct {
					Type      string `json:"type"`
					Text      string `json:"text"`
					ToolID    string `json:"tool_call_id"`
					ToolName  string `json:"tool_name"`
					ToolInput string `json:"arguments_json"`
				} `json:"parts"`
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
						if p.Text != "" {
							texts = append(texts, p.Text)
						}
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
							Content:    p.Text,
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
					if p.Text != "" {
						rTexts = append(rTexts, p.Text)
					}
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
	respJSONOK := json.Unmarshal([]byte(respBody), &respMap) == nil && respMap != nil

	var out []exportedMessage
	assistantFound := false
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
		if respJSONOK {
			if choices, ok := respMap["choices"].([]any); ok && len(choices) > 0 {
				if c0, ok := choices[0].(map[string]any); ok {
					if msg, ok := c0["message"].(map[string]any); ok {
						out = append(out, exportedMessage{
							Role:      "assistant",
							Content:   msg["content"],
							ToolCalls: msg["tool_calls"],
						})
						assistantFound = true
					}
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
		if respJSONOK {
			if content, ok := respMap["content"]; ok {
				out = append(out, exportedMessage{Role: "assistant", Content: content})
				assistantFound = true
			}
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
		if respJSONOK {
			if outText, ok := respMap["output_text"].(string); ok && outText != "" {
				out = append(out, exportedMessage{Role: "assistant", Content: outText})
				assistantFound = true
			} else if output, ok := respMap["output"]; ok {
				if output != nil {
					out = append(out, exportedMessage{Role: "assistant", Content: output})
					assistantFound = true
				}
			}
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
		if respJSONOK {
			if cands, ok := respMap["candidates"].([]any); ok && len(cands) > 0 {
				if c0, ok := cands[0].(map[string]any); ok {
					if content, ok := c0["content"].(map[string]any); ok {
						out = append(out, exportedMessage{Role: "assistant", Content: content["parts"]})
						assistantFound = true
					}
				}
			}
		}
	}

	streamLike := looksLikeStream(respBody)
	if !assistantFound {
		if streamLike {
			if msg, ok := extractAssistantFromStream(protocol, respBody); ok {
				out = append(out, msg)
				assistantFound = true
			} else {
				// An unrecoverable streaming response produces no exportable row.
				return nil
			}
		} else if !respJSONOK && strings.TrimSpace(respBody) != "" && strings.Contains(respBody, "data:") {
			if msg, ok := extractAssistantFromStream(protocol, respBody); ok {
				out = append(out, msg)
				assistantFound = true
			} else {
				return nil
			}
		}
	}

	if len(out) == 0 && (strings.TrimSpace(reqBody) != "" || strings.TrimSpace(respBody) != "") {
		if strings.TrimSpace(reqBody) != "" {
			out = append(out, exportedMessage{Role: "user", Content: reqBody})
		}
		if strings.TrimSpace(respBody) != "" && !streamLike {
			out = append(out, exportedMessage{Role: "assistant", Content: respBody})
		}
	}
	return out
}

func looksLikeStream(body string) bool {
	t := strings.TrimSpace(body)
	if t == "" {
		return false
	}
	if strings.HasPrefix(t, "[") {
		return true
	}
	for _, line := range strings.Split(t, "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "data:") || strings.HasPrefix(l, "event:") {
			return true
		}
	}
	return false
}

func streamDataLines(body string) []string {
	var payloads []string
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(strings.TrimRight(line, "\r"))
		if strings.HasPrefix(trimmed, "data:") {
			p := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
			if p != "" && p != "[DONE]" {
				payloads = append(payloads, p)
			}
		}
	}
	if len(payloads) > 0 {
		return payloads
	}
	// Gemini/NDJSON fallback: non-SSE JSON objects or array chunks.
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(strings.Trim(line, " \t\r[],"))
		if strings.HasPrefix(trimmed, "{") {
			payloads = append(payloads, trimmed)
		}
	}
	return payloads
}

func extractAssistantFromStream(protocol, body string) (exportedMessage, bool) {
	payloads := streamDataLines(body)
	if len(payloads) == 0 {
		return exportedMessage{}, false
	}
	// Some providers store an array of chunk objects as one JSON body.
	if len(payloads) == 1 && strings.HasPrefix(strings.TrimSpace(payloads[0]), "[") {
		var arr []any
		if err := json.Unmarshal([]byte(payloads[0]), &arr); err == nil {
			payloads = payloads[:0]
			for _, item := range arr {
				if b, err := json.Marshal(item); err == nil {
					payloads = append(payloads, string(b))
				}
			}
		}
	}
	var content strings.Builder
	var toolCalls []map[string]any
	switch protocol {
	case domain.ProtocolAnthropicMessages:
		type toolAcc struct {
			id, name string
			args     strings.Builder
			order    int
		}
		tools := map[int]*toolAcc{}
		for _, raw := range payloads {
			var obj map[string]any
			if json.Unmarshal([]byte(raw), &obj) != nil {
				continue
			}
			switch fmt.Sprint(obj["type"]) {
			case "content_block_start":
				idx := int(numField(obj["index"]))
				cb, _ := obj["content_block"].(map[string]any)
				if fmt.Sprint(cb["type"]) == "tool_use" {
					tools[idx] = &toolAcc{id: fmt.Sprint(cb["id"]), name: fmt.Sprint(cb["name"]), order: idx}
				} else if t, ok := cb["text"].(string); ok && t != "" {
					content.WriteString(t)
				}
			case "content_block_delta":
				idx := int(numField(obj["index"]))
				delta, _ := obj["delta"].(map[string]any)
				if t, ok := delta["text"].(string); ok && t != "" {
					content.WriteString(t)
				}
				if p, ok := delta["partial_json"].(string); ok && p != "" {
					if ta, exists := tools[idx]; exists {
						ta.args.WriteString(p)
					}
				}
			}
		}
		for _, ta := range tools {
			toolCalls = append(toolCalls, map[string]any{
				"id": ta.id, "type": "function",
				"function": map[string]any{"name": ta.name, "arguments": ta.args.String()},
			})
		}
	case domain.ProtocolOpenAIResponses:
		for _, raw := range payloads {
			var obj map[string]any
			if json.Unmarshal([]byte(raw), &obj) != nil {
				continue
			}
			typ := fmt.Sprint(obj["type"])
			switch typ {
			case "response.output_text.delta":
				if d, ok := obj["delta"].(string); ok {
					content.WriteString(d)
				}
			case "response.output_text.done":
				if content.Len() == 0 {
					if t, ok := obj["text"].(string); ok {
						content.WriteString(t)
					}
				}
			case "response.completed", "response.done":
				if content.Len() == 0 {
					if resp, ok := obj["response"].(map[string]any); ok {
						collectResponsesOutput(resp["output"], &content, &toolCalls)
					}
				}
			}
		}
	case domain.ProtocolGeminiNative:
		for _, raw := range payloads {
			var obj map[string]any
			if json.Unmarshal([]byte(raw), &obj) != nil {
				continue
			}
			if cands, ok := obj["candidates"].([]any); ok && len(cands) > 0 {
				if c0, ok := cands[0].(map[string]any); ok {
					if cont, ok := c0["content"].(map[string]any); ok {
						if parts, ok := cont["parts"].([]any); ok {
							for _, pi := range parts {
								pm, _ := pi.(map[string]any)
								if isThought, _ := pm["thought"].(bool); isThought {
									continue
								}
								if t, ok := pm["text"].(string); ok {
									content.WriteString(t)
								}
								if fc, ok := pm["functionCall"].(map[string]any); ok {
									args, _ := json.Marshal(fc["args"])
									toolCalls = append(toolCalls, map[string]any{
										"id": fmt.Sprint(fc["id"]), "type": "function",
										"function": map[string]any{"name": fmt.Sprint(fc["name"]), "arguments": string(args)},
									})
								}
							}
						}
					}
				}
			}
		}
	default: // OpenAI Chat SSE
		type toolAcc struct {
			id, name string
			args     strings.Builder
			seen     bool
		}
		tools := map[int]*toolAcc{}
		var order []int
		for _, raw := range payloads {
			var obj map[string]any
			if json.Unmarshal([]byte(raw), &obj) != nil {
				continue
			}
			choices, _ := obj["choices"].([]any)
			for _, ci := range choices {
				choice, _ := ci.(map[string]any)
				if msg, ok := choice["message"].(map[string]any); ok {
					if t, ok := msg["content"].(string); ok {
						content.WriteString(t)
					}
					if tcs, ok := msg["tool_calls"].([]any); ok {
						toolCalls = append(toolCalls, parseOpenAIToolCalls(tcs)...)
					}
				}
				delta, _ := choice["delta"].(map[string]any)
				if t, ok := delta["content"].(string); ok {
					content.WriteString(t)
				}
				if tcs, ok := delta["tool_calls"].([]any); ok {
					for _, tci := range tcs {
						tcm, _ := tci.(map[string]any)
						idx := int(numField(tcm["index"]))
						ta, exists := tools[idx]
						if !exists {
							ta = &toolAcc{}
							tools[idx] = ta
							order = append(order, idx)
						}
						if id, ok := tcm["id"].(string); ok && id != "" {
							ta.id = id
						}
						if fn, ok := tcm["function"].(map[string]any); ok {
							if name, ok := fn["name"].(string); ok && name != "" {
								ta.name = name
							}
							if args, ok := fn["arguments"].(string); ok {
								ta.args.WriteString(args)
							}
						}
					}
				}
			}
		}
		for _, idx := range order {
			ta := tools[idx]
			toolCalls = append(toolCalls, map[string]any{
				"id": ta.id, "type": "function",
				"function": map[string]any{"name": ta.name, "arguments": ta.args.String()},
			})
		}
	}
	msg := exportedMessage{Role: "assistant"}
	if content.Len() > 0 {
		msg.Content = content.String()
	}
	if len(toolCalls) > 0 {
		msg.ToolCalls = toolCalls
	}
	if content.Len() == 0 && len(toolCalls) == 0 {
		return exportedMessage{}, false
	}
	return msg, true
}

func collectResponsesOutput(output any, content *strings.Builder, toolCalls *[]map[string]any) {
	items, ok := output.([]any)
	if !ok {
		return
	}
	for _, it := range items {
		item, _ := it.(map[string]any)
		switch fmt.Sprint(item["type"]) {
		case "message":
			parts, _ := item["content"].([]any)
			for _, pi := range parts {
				pm, _ := pi.(map[string]any)
				if t, ok := pm["text"].(string); ok {
					content.WriteString(t)
				}
			}
		case "function_call":
			args := ""
			if a, ok := item["arguments"].(string); ok {
				args = a
			}
			*toolCalls = append(*toolCalls, map[string]any{
				"id": fmt.Sprint(item["call_id"]), "type": "function",
				"function": map[string]any{"name": fmt.Sprint(item["name"]), "arguments": args},
			})
		}
	}
}

func parseOpenAIToolCalls(raw []any) []map[string]any {
	var out []map[string]any
	for _, item := range raw {
		m, _ := item.(map[string]any)
		fn, _ := m["function"].(map[string]any)
		out = append(out, map[string]any{
			"id": m["id"], "type": "function",
			"function": map[string]any{"name": fn["name"], "arguments": fn["arguments"]},
		})
	}
	return out
}

func numField(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}
