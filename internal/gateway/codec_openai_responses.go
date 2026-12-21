package gateway

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

func decodeOpenAIResponsesRequest(raw map[string]any, requestedModel string) (*CanonicalRequest, error) {
	req := &CanonicalRequest{
		RequestedModel:     requestedModel,
		PreviousResponseID: strings.TrimSpace(strField(raw, "previous_response_id")),
		StoreState:         true,
	}
	if st, ok := boolValField(raw, "store"); ok {
		req.StoreState = st
	}
	if s, ok := boolValField(raw, "stream"); ok {
		req.Stream = s
	}
	if inst := strField(raw, "instructions"); inst != "" {
		req.SystemPrompts = append(req.SystemPrompts, inst)
	}
	if mt := int64PtrField(raw, "max_output_tokens"); mt != nil {
		req.MaxTokens = mt
	}
	if t, ok := float64Field(raw, "temperature"); ok {
		req.Temperature = &t
	}
	if tp, ok := float64Field(raw, "top_p"); ok {
		req.TopP = &tp
	}
	if ptc, ok := boolValField(raw, "parallel_tool_calls"); ok {
		req.ParallelToolCalls = &ptc
	}
	if rObj, ok := raw["reasoning"].(map[string]any); ok {
		if eff := strField(rObj, "effort"); eff != "" {
			req.Reasoning = &CanonicalReasoning{Effort: eff}
		}
	}

	// Text format
	if textObj, ok := raw["text"].(map[string]any); ok {
		if fmtObj, ok := textObj["format"].(map[string]any); ok {
			ft := strField(fmtObj, "type")
			if ft == "json_object" {
				req.ResponseFormat = &CanonicalRespFormat{Type: "json_object"}
			} else if ft == "json_schema" {
				schema, _ := fmtObj["schema"].(map[string]any)
				req.ResponseFormat = &CanonicalRespFormat{
					Type:       "json_schema",
					SchemaName: strField(fmtObj, "name"),
					Schema:     schema,
				}
			}
		}
	}

	// Tools
	if tools, ok := raw["tools"].([]any); ok {
		for _, item := range tools {
			tm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			ttype := strField(tm, "type")
			if ttype != "" && ttype != "function" {
				req.UnsupportedFeatures = append(req.UnsupportedFeatures, UnsupportedFeature{Name: "tool:" + ttype, Detail: "OpenAI built-in tool not portable"})
				continue
			}
			fn := tm
			if nested, ok := tm["function"].(map[string]any); ok {
				fn = nested
			}
			params, _ := fn["parameters"].(map[string]any)
			req.Tools = append(req.Tools, CanonicalTool{
				Name:        strField(fn, "name"),
				Description: strField(fn, "description"),
				Parameters:  params,
			})
		}
	}

	// Tool choice
	switch tc := raw["tool_choice"].(type) {
	case string:
		if tc == "auto" || tc == "none" || tc == "required" {
			req.ToolChoice = &CanonicalToolChoice{Mode: tc}
		}
	case map[string]any:
		if name := strField(tc, "name"); name != "" {
			req.ToolChoice = &CanonicalToolChoice{Mode: "specific", ToolName: name}
		} else if fn, ok := tc["function"].(map[string]any); ok && strField(fn, "name") != "" {
			req.ToolChoice = &CanonicalToolChoice{Mode: "specific", ToolName: strField(fn, "name")}
		}
	}

	// Input (string or item array)
	switch inp := raw["input"].(type) {
	case string:
		if inp != "" {
			req.Messages = append(req.Messages, CanonicalMessage{
				Role:  "user",
				Parts: []CanonicalPart{{Type: "text", Text: inp}},
			})
		}
	case []any:
		for idx, item := range inp {
			im, ok := item.(map[string]any)
			if !ok {
				continue
			}
			itype := strField(im, "type")
			switch itype {
			case "function_call":
				part := CanonicalPart{
					Type:          "tool_call",
					ToolCallID:    sanitizeToolCallID(strField(im, "call_id"), idx),
					ToolName:      strField(im, "name"),
					ArgumentsJSON: ensureJSONObjectString(strField(im, "arguments")),
				}
				if len(req.Messages) > 0 && req.Messages[len(req.Messages)-1].Role == "assistant" {
					req.Messages[len(req.Messages)-1].Parts = append(req.Messages[len(req.Messages)-1].Parts, part)
				} else {
					req.Messages = append(req.Messages, CanonicalMessage{Role: "assistant", Parts: []CanonicalPart{part}})
				}
			case "function_call_output":
				outStr := strField(im, "output")
				if outStr == "" && im["output"] != nil {
					b, _ := json.Marshal(im["output"])
					outStr = string(b)
				}
				req.Messages = append(req.Messages, CanonicalMessage{
					Role: "tool",
					Parts: []CanonicalPart{{
						Type:       "tool_result",
						ToolCallID: strField(im, "call_id"),
						Text:       outStr,
					}},
				})
			case "reasoning":
				// Unverified cross-vendor encrypted reasoning items are safely omitted on translation.
				continue
			default:
				role := strField(im, "role")
				if role == "" {
					role = "user"
				}
				if role == "system" || role == "developer" {
					if txt := extractOpenAIText(im["content"]); txt != "" {
						req.SystemPrompts = append(req.SystemPrompts, txt)
					}
					continue
				}
				parts := decodeOpenAIContentParts(im["content"], req)
				if len(parts) > 0 {
					req.Messages = append(req.Messages, CanonicalMessage{Role: role, Parts: parts})
				}
			}
		}
	}

	return req, nil
}

func encodeOpenAIResponsesRequest(req *CanonicalRequest) ([]byte, error) {
	out := map[string]any{
		"model":  req.UpstreamModel,
		"stream": req.Stream,
		"store":  req.StoreState,
	}
	if len(req.SystemPrompts) > 0 {
		out["instructions"] = strings.Join(req.SystemPrompts, "\n\n")
	}
	if req.MaxTokens != nil && *req.MaxTokens > 0 {
		out["max_output_tokens"] = *req.MaxTokens
	}
	if req.Temperature != nil {
		out["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		out["top_p"] = *req.TopP
	}
	if req.ParallelToolCalls != nil {
		out["parallel_tool_calls"] = *req.ParallelToolCalls
	}
	if eff := reasoningBudgetToEffort(req.Reasoning); eff != "" {
		out["reasoning"] = map[string]any{"effort": eff}
	}

	items := encodeCanonicalMessagesToResponsesInput(req.Messages)
	out["input"] = items

	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"type":        "function",
				"name":        t.Name,
				"description": t.Description,
				"parameters":  params,
			})
		}
		out["tools"] = tools
	}
	if req.ToolChoice != nil {
		switch req.ToolChoice.Mode {
		case "auto", "none", "required":
			out["tool_choice"] = req.ToolChoice.Mode
		case "specific":
			out["tool_choice"] = map[string]any{"type": "function", "name": req.ToolChoice.ToolName}
		}
	}

	return json.Marshal(out)
}

func encodeCanonicalMessagesToResponsesInput(messages []CanonicalMessage) []map[string]any {
	items := make([]map[string]any, 0, len(messages))
	for _, m := range messages {
		var contentItems []map[string]any
		for i, p := range m.Parts {
			switch p.Type {
			case "text":
				ct := "input_text"
				if m.Role == "assistant" {
					ct = "output_text"
				}
				contentItems = append(contentItems, map[string]any{"type": ct, "text": p.Text})
			case "image":
				u := p.URL
				if p.DataBase64 != "" {
					mt := p.MediaType
					if mt == "" {
						mt = "image/png"
					}
					u = "data:" + mt + ";base64," + p.DataBase64
				}
				contentItems = append(contentItems, map[string]any{"type": "input_image", "image_url": u})
			case "document":
				if p.Text != "" {
					contentItems = append(contentItems, map[string]any{"type": "input_text", "text": p.Text})
				} else if p.DataBase64 != "" {
					mt := p.MediaType
					if mt == "" {
						mt = "application/pdf"
					}
					contentItems = append(contentItems, map[string]any{
						"type":      "input_file",
						"filename":  p.Filename,
						"file_data": "data:" + mt + ";base64," + p.DataBase64,
					})
				}
			case "tool_call":
				if len(contentItems) > 0 {
					items = append(items, map[string]any{"type": "message", "role": m.Role, "content": contentItems})
					contentItems = nil
				}
				items = append(items, map[string]any{
					"type":      "function_call",
					"call_id":   sanitizeToolCallID(p.ToolCallID, i),
					"name":      p.ToolName,
					"arguments": ensureJSONObjectString(p.ArgumentsJSON),
				})
			case "tool_result":
				if len(contentItems) > 0 {
					items = append(items, map[string]any{"type": "message", "role": m.Role, "content": contentItems})
					contentItems = nil
				}
				items = append(items, map[string]any{
					"type":    "function_call_output",
					"call_id": p.ToolCallID,
					"output":  p.Text,
				})
			}
		}
		if len(contentItems) > 0 {
			role := m.Role
			if role == "tool" {
				role = "user"
			}
			items = append(items, map[string]any{
				"type":    "message",
				"role":    role,
				"content": contentItems,
			})
		}
	}
	return items
}

func decodeOpenAIResponsesResponse(body []byte, requestedModel string) (CanonicalResponse, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return CanonicalResponse{}, err
	}
	res := CanonicalResponse{
		ID:         strField(raw, "id"),
		Model:      requestedModel,
		StopReason: "end_turn",
	}
	if res.ID == "" {
		res.ID = "resp_air_" + uuid.NewString()[:12]
	}

	hasTools := false
	if output, ok := raw["output"].([]any); ok {
		for idx, item := range output {
			im, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch strField(im, "type") {
			case "message":
				if content, ok := im["content"].([]any); ok {
					for _, c := range content {
						cm, ok := c.(map[string]any)
						if !ok {
							continue
						}
						if txt := strField(cm, "text"); txt != "" {
							res.Parts = append(res.Parts, CanonicalPart{Type: "text", Text: txt})
						}
					}
				}
			case "function_call":
				hasTools = true
				res.Parts = append(res.Parts, CanonicalPart{
					Type:          "tool_call",
					ToolCallID:    sanitizeToolCallID(strField(im, "call_id"), idx),
					ToolName:      strField(im, "name"),
					ArgumentsJSON: ensureJSONObjectString(strField(im, "arguments")),
				})
			case "reasoning":
				if summaries, ok := im["summary"].([]any); ok {
					for _, s := range summaries {
						if sm, ok := s.(map[string]any); ok {
							if txt := strField(sm, "text"); txt != "" {
								res.Parts = append(res.Parts, CanonicalPart{Type: "thinking", Thinking: txt})
							}
						}
					}
				}
			}
		}
	}
	if hasTools {
		res.StopReason = "tool_calls"
	} else if strField(raw, "status") == "incomplete" {
		res.StopReason = "max_tokens"
	}

	u := ParseNonStreamingUsage(domain.ProtocolOpenAIResponses, body)
	res.Usage = u.Tokens
	res.UsageKnown = u.Known
	return res, nil
}

func buildOpenAIResponsesOutputItems(res CanonicalResponse) []map[string]any {
	var items []map[string]any
	var textBuf strings.Builder
	for _, p := range res.Parts {
		if p.Type == "text" {
			textBuf.WriteString(p.Text)
		}
	}
	if textBuf.Len() > 0 {
		items = append(items, map[string]any{
			"id":     "msg_" + uuid.NewString()[:12],
			"type":   "message",
			"status": "completed",
			"role":   "assistant",
			"content": []map[string]any{{
				"type":        "output_text",
				"text":        textBuf.String(),
				"annotations": []any{},
			}},
		})
	}
	for i, p := range res.Parts {
		if p.Type == "tool_call" {
			items = append(items, map[string]any{
				"id":        "fc_" + uuid.NewString()[:12],
				"type":      "function_call",
				"status":    "completed",
				"call_id":   sanitizeToolCallID(p.ToolCallID, i),
				"name":      p.ToolName,
				"arguments": ensureJSONObjectString(p.ArgumentsJSON),
			})
		}
	}
	return items
}

func encodeOpenAIResponsesResponse(res CanonicalResponse, requestedModel string) ([]byte, error) {
	id := res.ID
	if id == "" || !strings.HasPrefix(id, "resp_") {
		id = "resp_air_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	output := buildOpenAIResponsesOutputItems(res)
	status := "completed"
	if res.StopReason == "max_tokens" {
		status = "incomplete"
	}
	payload := map[string]any{
		"id":         id,
		"object":     "response",
		"created_at": time.Now().Unix(),
		"status":     status,
		"model":      requestedModel,
		"output":     output,
		"usage":      buildOpenAIResponsesUsage(res.Usage),
	}
	if status == "incomplete" {
		payload["incomplete_details"] = map[string]any{"reason": "max_tokens"}
	}
	return json.Marshal(payload)
}

// buildOpenAIResponsesUsage mirrors OpenAI's inclusive input/output token
// totals while keeping cached and reasoning details as subsets.
func buildOpenAIResponsesUsage(u domain.UsageTokens) map[string]any {
	input := max(int64(0), u.InputTokens) + max(int64(0), u.CacheReadTokens) + max(int64(0), u.CacheWriteTokens)
	output := max(int64(0), u.OutputTokens) + max(int64(0), u.ReasoningTokens)
	usage := map[string]any{
		"input_tokens":  input,
		"output_tokens": output,
		"total_tokens":  input + output + max(int64(0), u.EmbeddingTokens),
		"output_tokens_details": map[string]any{
			"reasoning_tokens": max(int64(0), u.ReasoningTokens),
		},
	}
	if u.CacheReadTokens > 0 {
		usage["input_tokens_details"] = map[string]any{"cached_tokens": u.CacheReadTokens}
	}
	return usage
}

func extractResponsesStreamErrorMessage(ev map[string]any) string {
	if respObj, ok := ev["response"].(map[string]any); ok {
		if errObj, ok := respObj["error"].(map[string]any); ok {
			if msg := strField(errObj, "message"); msg != "" {
				return msg
			}
		}
		if msg := strField(respObj, "error"); msg != "" {
			return msg
		}
		if msg := strField(respObj, "message"); msg != "" {
			return msg
		}
	}
	if errObj, ok := ev["error"].(map[string]any); ok {
		if msg := strField(errObj, "message"); msg != "" {
			return msg
		}
	}
	if msg := strField(ev, "error"); msg != "" {
		return msg
	}
	if msg := strField(ev, "message"); msg != "" {
		return msg
	}
	return ""
}

func streamParseOpenAIResponses(body io.Reader, onEvent func(CanonicalStreamEvent) error) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	started := false
	itemToToolIdx := map[string]int{}
	nextToolIdx := 0
	var finalStop string

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return &StreamDecodeError{Protocol: domain.ProtocolOpenAIResponses, Err: fmt.Errorf("invalid event JSON: %w", err)}
		}
		evType := strField(ev, "type")
		switch evType {
		case "response.failed", "error":
			return &UpstreamStreamError{
				Protocol: domain.ProtocolOpenAIResponses,
				Event:    evType,
				Message:  extractResponsesStreamErrorMessage(ev),
			}
		case "response.created":
			if !started {
				started = true
				respObj, _ := ev["response"].(map[string]any)
				if err := onEvent(CanonicalStreamEvent{
					Type:       StreamEventMessageStart,
					ResponseID: strField(respObj, "id"),
					Model:      strField(respObj, "model"),
				}); err != nil {
					return err
				}
			}
		case "response.output_item.added":
			if !started {
				started = true
				_ = onEvent(CanonicalStreamEvent{Type: StreamEventMessageStart})
			}
			item, _ := ev["item"].(map[string]any)
			if strField(item, "type") == "function_call" {
				itemID := strField(item, "id")
				idx := nextToolIdx
				nextToolIdx++
				if itemID != "" {
					itemToToolIdx[itemID] = idx
				}
				if err := onEvent(CanonicalStreamEvent{
					Type:       StreamEventToolCallStart,
					ToolIndex:  idx,
					ToolCallID: sanitizeToolCallID(strField(item, "call_id"), idx),
					ToolName:   strField(item, "name"),
				}); err != nil {
					return err
				}
			}
		case "response.output_text.delta":
			if !started {
				started = true
				_ = onEvent(CanonicalStreamEvent{Type: StreamEventMessageStart})
			}
			if d := strField(ev, "delta"); d != "" {
				if err := onEvent(CanonicalStreamEvent{Type: StreamEventTextDelta, Text: d}); err != nil {
					return err
				}
			}
		case "response.reasoning_summary_text.delta":
			if d := strField(ev, "delta"); d != "" {
				if err := onEvent(CanonicalStreamEvent{Type: StreamEventThinkingDelta, Text: d}); err != nil {
					return err
				}
			}
		case "response.function_call_arguments.delta":
			itemID := strField(ev, "item_id")
			idx, ok := itemToToolIdx[itemID]
			if !ok {
				idx = int(int64Field(ev, "output_index"))
			}
			if d := strField(ev, "delta"); d != "" {
				if err := onEvent(CanonicalStreamEvent{
					Type:      StreamEventToolCallArgsDelta,
					ToolIndex: idx,
					ArgsDelta: d,
				}); err != nil {
					return err
				}
			}
		case "response.function_call_arguments.done":
			itemID := strField(ev, "item_id")
			idx, ok := itemToToolIdx[itemID]
			if !ok {
				idx = int(int64Field(ev, "output_index"))
			}
			_ = onEvent(CanonicalStreamEvent{Type: StreamEventToolCallEnd, ToolIndex: idx})
		case "response.completed", "response.incomplete":
			if respObj, ok := ev["response"].(map[string]any); ok {
				if strField(respObj, "status") == "failed" {
					return &UpstreamStreamError{
						Protocol: domain.ProtocolOpenAIResponses,
						Event:    evType,
						Message:  extractResponsesStreamErrorMessage(ev),
					}
				}
			}
			if u := parseUsageFromObject(domain.ProtocolOpenAIResponses, evType, ev); u.Known {
				_ = onEvent(CanonicalStreamEvent{Type: StreamEventUsage, Usage: u.Tokens, UsageKnown: true})
			}
			if evType == "response.incomplete" {
				finalStop = "max_tokens"
			} else if nextToolIdx > 0 {
				finalStop = "tool_calls"
			} else {
				finalStop = "end_turn"
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return &StreamDecodeError{Protocol: domain.ProtocolOpenAIResponses, Err: err}
	}
	if finalStop == "" {
		if nextToolIdx > 0 {
			finalStop = "tool_calls"
		} else {
			finalStop = "end_turn"
		}
	}
	return onEvent(CanonicalStreamEvent{Type: StreamEventMessageStop, StopReason: finalStop})
}

type openAIResponsesSSEEmitter struct {
	w           http.ResponseWriter
	flusher     http.Flusher
	respID      string
	model       string
	createdAt   int64
	seq         int
	sentHeader  bool
	sentCreated bool
	textOpen    bool
	textItemID  string
	textOutIdx  int
	textBuf     strings.Builder
	nextOutIdx  int
	toolItems   map[int]*respToolState
	collector   *StreamCollector
	finished    bool
}

type respToolState struct {
	itemID  string
	outIdx  int
	callID  string
	name    string
	argsBuf strings.Builder
	closed  bool
}

func newOpenAIResponsesSSEEmitter(w http.ResponseWriter, requestedModel, respID string) *openAIResponsesSSEEmitter {
	f, _ := w.(http.Flusher)
	if respID == "" {
		respID = "resp_air_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	return &openAIResponsesSSEEmitter{
		w:         w,
		flusher:   f,
		respID:    respID,
		model:     requestedModel,
		createdAt: time.Now().Unix(),
		toolItems: map[int]*respToolState{},
		collector: NewStreamCollector(respID, requestedModel),
	}
}

func (e *openAIResponsesSSEEmitter) writeEvent(eventType string, payload map[string]any) error {
	if !e.sentHeader {
		e.w.Header().Set("Content-Type", "text/event-stream")
		e.w.Header().Set("Cache-Control", "no-cache")
		e.w.WriteHeader(http.StatusOK)
		e.sentHeader = true
	}
	payload["type"] = eventType
	payload["sequence_number"] = e.seq
	e.seq++
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(e.w, "event: %s\ndata: %s\n\n", eventType, b); err != nil {
		return err
	}
	if e.flusher != nil {
		e.flusher.Flush()
	}
	return nil
}

func (e *openAIResponsesSSEEmitter) ensureCreated() error {
	if e.sentCreated {
		return nil
	}
	e.sentCreated = true
	baseResp := map[string]any{
		"id":         e.respID,
		"object":     "response",
		"created_at": e.createdAt,
		"status":     "in_progress",
		"model":      e.model,
		"output":     []any{},
	}
	if err := e.writeEvent("response.created", map[string]any{"response": baseResp}); err != nil {
		return err
	}
	return e.writeEvent("response.in_progress", map[string]any{"response": baseResp})
}

func (e *openAIResponsesSSEEmitter) closeTextIfOpen() error {
	if !e.textOpen {
		return nil
	}
	e.textOpen = false
	full := e.textBuf.String()
	_ = e.writeEvent("response.output_text.done", map[string]any{
		"item_id":       e.textItemID,
		"output_index":  e.textOutIdx,
		"content_index": 0,
		"text":          full,
	})
	part := map[string]any{"type": "output_text", "text": full, "annotations": []any{}}
	_ = e.writeEvent("response.content_part.done", map[string]any{
		"item_id":       e.textItemID,
		"output_index":  e.textOutIdx,
		"content_index": 0,
		"part":          part,
	})
	return e.writeEvent("response.output_item.done", map[string]any{
		"output_index": e.textOutIdx,
		"item": map[string]any{
			"id":      e.textItemID,
			"type":    "message",
			"status":  "completed",
			"role":    "assistant",
			"content": []any{part},
		},
	})
}

func (e *openAIResponsesSSEEmitter) closeTool(ts *respToolState) error {
	if ts == nil || ts.closed {
		return nil
	}
	ts.closed = true
	args := ensureJSONObjectString(ts.argsBuf.String())
	_ = e.writeEvent("response.function_call_arguments.done", map[string]any{
		"item_id":      ts.itemID,
		"output_index": ts.outIdx,
		"arguments":    args,
	})
	return e.writeEvent("response.output_item.done", map[string]any{
		"output_index": ts.outIdx,
		"item": map[string]any{
			"id":        ts.itemID,
			"type":      "function_call",
			"status":    "completed",
			"call_id":   ts.callID,
			"name":      ts.name,
			"arguments": args,
		},
	})
}

func (e *openAIResponsesSSEEmitter) EmitStreamError(message string) error {
	if e.finished {
		return nil
	}
	e.finished = true
	return e.writeEvent("response.failed", map[string]any{
		"response": map[string]any{
			"id":         e.respID,
			"object":     "response",
			"created_at": e.createdAt,
			"status":     "failed",
			"model":      e.model,
			"output":     []any{},
			"error": map[string]any{
				"code":    "upstream_stream_error",
				"message": message,
			},
		},
	})
}

func (e *openAIResponsesSSEEmitter) buildCompletedOutput() []map[string]any {
	type indexedItem struct {
		idx  int
		item map[string]any
	}
	items := make([]indexedItem, 0, len(e.toolItems)+1)
	if e.textItemID != "" {
		part := map[string]any{"type": "output_text", "text": e.textBuf.String(), "annotations": []any{}}
		items = append(items, indexedItem{
			idx: e.textOutIdx,
			item: map[string]any{
				"id":      e.textItemID,
				"type":    "message",
				"status":  "completed",
				"role":    "assistant",
				"content": []any{part},
			},
		})
	}
	for _, ts := range e.toolItems {
		args := ensureJSONObjectString(ts.argsBuf.String())
		items = append(items, indexedItem{
			idx: ts.outIdx,
			item: map[string]any{
				"id":        ts.itemID,
				"type":      "function_call",
				"status":    "completed",
				"call_id":   ts.callID,
				"name":      ts.name,
				"arguments": args,
			},
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].idx < items[j].idx })
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, it.item)
	}
	return out
}

func (e *openAIResponsesSSEEmitter) Emit(ev CanonicalStreamEvent) error {
	if err := e.collector.Observe(ev); err != nil {
		return err
	}
	switch ev.Type {
	case StreamEventMessageStart:
		return e.ensureCreated()
	case StreamEventTextDelta:
		if err := e.ensureCreated(); err != nil {
			return err
		}
		if !e.textOpen {
			e.textOpen = true
			e.textItemID = "msg_" + uuid.NewString()[:12]
			e.textOutIdx = e.nextOutIdx
			e.nextOutIdx++
			if err := e.writeEvent("response.output_item.added", map[string]any{
				"output_index": e.textOutIdx,
				"item": map[string]any{
					"id":      e.textItemID,
					"type":    "message",
					"status":  "in_progress",
					"role":    "assistant",
					"content": []any{},
				},
			}); err != nil {
				return err
			}
			if err := e.writeEvent("response.content_part.added", map[string]any{
				"item_id":       e.textItemID,
				"output_index":  e.textOutIdx,
				"content_index": 0,
				"part":          map[string]any{"type": "output_text", "text": "", "annotations": []any{}},
			}); err != nil {
				return err
			}
		}
		if err := writeLimitedString(&e.textBuf, ev.Text); err != nil {
			return err
		}
		return e.writeEvent("response.output_text.delta", map[string]any{
			"item_id":       e.textItemID,
			"output_index":  e.textOutIdx,
			"content_index": 0,
			"delta":         ev.Text,
		})
	case StreamEventToolCallStart:
		if err := e.ensureCreated(); err != nil {
			return err
		}
		if err := e.closeTextIfOpen(); err != nil {
			return err
		}
		ts := &respToolState{
			itemID: "fc_" + uuid.NewString()[:12],
			outIdx: e.nextOutIdx,
			callID: sanitizeToolCallID(ev.ToolCallID, ev.ToolIndex),
			name:   ev.ToolName,
		}
		e.nextOutIdx++
		e.toolItems[ev.ToolIndex] = ts
		if err := e.writeEvent("response.output_item.added", map[string]any{
			"output_index": ts.outIdx,
			"item": map[string]any{
				"id":        ts.itemID,
				"type":      "function_call",
				"status":    "in_progress",
				"call_id":   ts.callID,
				"name":      ts.name,
				"arguments": "",
			},
		}); err != nil {
			return err
		}
		if ev.ArgsDelta != "" {
			if err := writeLimitedString(&ts.argsBuf, ev.ArgsDelta); err != nil {
				return err
			}
			return e.writeEvent("response.function_call_arguments.delta", map[string]any{
				"item_id":      ts.itemID,
				"output_index": ts.outIdx,
				"delta":        ev.ArgsDelta,
			})
		}
	case StreamEventToolCallArgsDelta:
		ts, ok := e.toolItems[ev.ToolIndex]
		if !ok {
			if err := e.Emit(CanonicalStreamEvent{
				Type:       StreamEventToolCallStart,
				ToolIndex:  ev.ToolIndex,
				ToolCallID: ev.ToolCallID,
				ToolName:   ev.ToolName,
			}); err != nil {
				return err
			}
			ts = e.toolItems[ev.ToolIndex]
		}
		if err := writeLimitedString(&ts.argsBuf, ev.ArgsDelta); err != nil {
			return err
		}
		return e.writeEvent("response.function_call_arguments.delta", map[string]any{
			"item_id":      ts.itemID,
			"output_index": ts.outIdx,
			"delta":        ev.ArgsDelta,
		})
	case StreamEventToolCallEnd:
		if ts, ok := e.toolItems[ev.ToolIndex]; ok {
			return e.closeTool(ts)
		}
	case StreamEventMessageStop:
		if e.finished {
			return nil
		}
		e.finished = true
		if err := e.ensureCreated(); err != nil {
			return err
		}
		if err := e.closeTextIfOpen(); err != nil {
			return err
		}
		for _, ts := range e.toolItems {
			if err := e.closeTool(ts); err != nil {
				return err
			}
		}
		res := e.collector.Result()
		res.ID = e.respID
		output := e.buildCompletedOutput()
		eventType := "response.completed"
		status := "completed"
		respPayload := map[string]any{
			"id":         e.respID,
			"object":     "response",
			"created_at": e.createdAt,
			"status":     status,
			"model":      e.model,
			"output":     output,
			"usage":      buildOpenAIResponsesUsage(res.Usage),
		}
		if res.StopReason == "max_tokens" {
			eventType = "response.incomplete"
			respPayload["status"] = "incomplete"
			respPayload["incomplete_details"] = map[string]any{"reason": "max_tokens"}
		}
		return e.writeEvent(eventType, map[string]any{"response": respPayload})
	}
	return nil
}

func (e *openAIResponsesSSEEmitter) Finish() (CanonicalResponse, error) {
	if !e.finished {
		_ = e.Emit(CanonicalStreamEvent{Type: StreamEventMessageStop})
	}
	res := e.collector.Result()
	res.ID = e.respID
	return res, nil
}
