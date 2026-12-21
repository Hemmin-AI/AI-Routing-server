package gateway

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

func decodeAnthropicRequest(raw map[string]any, requestedModel string) (*CanonicalRequest, error) {
	req := &CanonicalRequest{
		RequestedModel: requestedModel,
		StoreState:     true,
	}
	if s, ok := boolValField(raw, "stream"); ok {
		req.Stream = s
	}
	if mt := int64PtrField(raw, "max_tokens"); mt != nil {
		req.MaxTokens = mt
	}
	if t, ok := float64Field(raw, "temperature"); ok {
		req.Temperature = &t
	}
	if tp, ok := float64Field(raw, "top_p"); ok {
		req.TopP = &tp
	}
	if stops, ok := raw["stop_sequences"].([]any); ok {
		for _, s := range stops {
			if ss, ok := s.(string); ok && ss != "" {
				req.StopSequences = append(req.StopSequences, ss)
			}
		}
	}
	if th, ok := raw["thinking"].(map[string]any); ok {
		if strField(th, "type") == "enabled" {
			req.Reasoning = &CanonicalReasoning{BudgetTokens: int64Field(th, "budget_tokens")}
		}
	}

	// System prompt (string or block array)
	switch sys := raw["system"].(type) {
	case string:
		if sys != "" {
			req.SystemPrompts = append(req.SystemPrompts, sys)
		}
	case []any:
		for _, blk := range sys {
			if bm, ok := blk.(map[string]any); ok {
				if txt := strField(bm, "text"); txt != "" {
					req.SystemPrompts = append(req.SystemPrompts, txt)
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
			if ttype != "" && ttype != "custom" {
				req.UnsupportedFeatures = append(req.UnsupportedFeatures, UnsupportedFeature{Name: "tool:" + ttype, Detail: "Anthropic built-in tool not portable"})
				continue
			}
			schema, _ := tm["input_schema"].(map[string]any)
			req.Tools = append(req.Tools, CanonicalTool{
				Name:        strField(tm, "name"),
				Description: strField(tm, "description"),
				Parameters:  schema,
			})
		}
	}

	// Tool choice
	if tc, ok := raw["tool_choice"].(map[string]any); ok {
		switch strField(tc, "type") {
		case "auto":
			req.ToolChoice = &CanonicalToolChoice{Mode: "auto"}
		case "none":
			req.ToolChoice = &CanonicalToolChoice{Mode: "none"}
		case "any":
			req.ToolChoice = &CanonicalToolChoice{Mode: "required"}
		case "tool":
			req.ToolChoice = &CanonicalToolChoice{Mode: "specific", ToolName: strField(tc, "name")}
		}
		if dpt, ok := boolValField(tc, "disable_parallel_tool_use"); ok {
			allowParallel := !dpt
			req.ParallelToolCalls = &allowParallel
		}
	}

	// Messages
	if msgs, ok := raw["messages"].([]any); ok {
		for msgIdx, item := range msgs {
			mm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			role := strField(mm, "role")
			if role != "user" && role != "assistant" {
				role = "user"
			}
			cm := CanonicalMessage{Role: role}
			switch c := mm["content"].(type) {
			case string:
				if c != "" {
					cm.Parts = append(cm.Parts, CanonicalPart{Type: "text", Text: c})
				}
			case []any:
				for blkIdx, blk := range c {
					bm, ok := blk.(map[string]any)
					if !ok {
						continue
					}
					switch strField(bm, "type") {
					case "text":
						if txt := strField(bm, "text"); txt != "" {
							cm.Parts = append(cm.Parts, CanonicalPart{Type: "text", Text: txt})
						}
					case "thinking":
						if txt := strField(bm, "thinking"); txt != "" {
							cm.Parts = append(cm.Parts, CanonicalPart{
								Type:      "thinking",
								Thinking:  txt,
								Signature: strField(bm, "signature"),
							})
						}
					case "redacted_thinking":
						// Drop vendor-signed opaque thinking blobs cleanly on cross-vendor translation.
					case "image":
						if src, ok := bm["source"].(map[string]any); ok {
							if strField(src, "type") == "base64" {
								cm.Parts = append(cm.Parts, CanonicalPart{
									Type:       "image",
									MediaType:  strField(src, "media_type"),
									DataBase64: strField(src, "data"),
								})
							} else if strField(src, "type") == "url" {
								cm.Parts = append(cm.Parts, CanonicalPart{
									Type: "image",
									URL:  strField(src, "url"),
								})
							}
						}
					case "document":
						if src, ok := bm["source"].(map[string]any); ok {
							switch strField(src, "type") {
							case "base64":
								cm.Parts = append(cm.Parts, CanonicalPart{
									Type:       "document",
									MediaType:  strField(src, "media_type"),
									DataBase64: strField(src, "data"),
								})
							case "text":
								cm.Parts = append(cm.Parts, CanonicalPart{
									Type:      "document",
									MediaType: strField(src, "media_type"),
									Text:      strField(src, "data"),
								})
							}
						}
					case "tool_use":
						argsBytes, _ := json.Marshal(bm["input"])
						cm.Parts = append(cm.Parts, CanonicalPart{
							Type:          "tool_call",
							ToolCallID:    sanitizeToolCallID(strField(bm, "id"), msgIdx*10+blkIdx),
							ToolName:      strField(bm, "name"),
							ArgumentsJSON: ensureJSONObjectString(string(argsBytes)),
						})
					case "tool_result":
						isErr, _ := boolValField(bm, "is_error")
						cm.Parts = append(cm.Parts, CanonicalPart{
							Type:       "tool_result",
							ToolCallID: strField(bm, "tool_use_id"),
							Text:       extractOpenAIText(bm["content"]),
							IsError:    isErr,
						})
					}
				}
			}
			if len(cm.Parts) > 0 {
				req.Messages = append(req.Messages, cm)
			}
		}
	}

	return req, nil
}

func encodeAnthropicRequest(req *CanonicalRequest) ([]byte, error) {
	maxTok := int64(8192)
	limitProvided := req.MaxTokens != nil && *req.MaxTokens > 0
	if limitProvided {
		maxTok = *req.MaxTokens
	}
	budget := reasoningEffortToBudget(req.Reasoning)
	if budget > 0 {
		if !limitProvided {
			// No client cap: choose a default large enough to hold the budget.
			if maxTok <= budget {
				maxTok = budget + 1024
			}
		} else {
			// Never emit max_tokens above the client-requested cap. Anthropic
			// requires max_tokens > budget_tokens (and budget >= 1024).
			if maxTok <= 1024 {
				return nil, fmt.Errorf("max_tokens must be greater than 1024 when thinking is enabled")
			}
			if budget >= maxTok {
				budget = maxTok - 1
			}
		}
	}
	if !limitProvided {
		// Persist the effective cap on the canonical request so reservation and
		// sub-limit estimation see the same output budget that is sent upstream.
		mt := maxTok
		req.MaxTokens = &mt
	}

	out := map[string]any{
		"model":      req.UpstreamModel,
		"max_tokens": maxTok,
		"stream":     req.Stream,
	}
	if len(req.SystemPrompts) > 0 {
		out["system"] = strings.Join(req.SystemPrompts, "\n\n")
	}
	if budget > 0 {
		out["thinking"] = map[string]any{
			"type":          "enabled",
			"budget_tokens": budget,
		}
		// Anthropic requires temperature == 1 (or omitted) when thinking is enabled.
	} else if req.Temperature != nil {
		out["temperature"] = *req.Temperature
	}
	if req.TopP != nil && budget == 0 {
		out["top_p"] = *req.TopP
	}
	if len(req.StopSequences) > 0 {
		out["stop_sequences"] = req.StopSequences
	}

	// Build role-alternating messages; merge consecutive tool/user turns into one user message.
	var msgs []map[string]any
	appendBlocks := func(role string, blocks []map[string]any) {
		if len(blocks) == 0 {
			return
		}
		if len(msgs) > 0 && msgs[len(msgs)-1]["role"] == role {
			existing := msgs[len(msgs)-1]["content"].([]map[string]any)
			msgs[len(msgs)-1]["content"] = append(existing, blocks...)
			return
		}
		msgs = append(msgs, map[string]any{"role": role, "content": blocks})
	}

	for msgIdx, m := range req.Messages {
		targetRole := m.Role
		if targetRole == "tool" {
			targetRole = "user"
		}
		var blocks []map[string]any
		for pIdx, p := range m.Parts {
			switch p.Type {
			case "text":
				if p.Text != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": p.Text})
				}
			case "thinking":
				// Never forward unverified cross-vendor thinking signatures to Anthropic; omit or keep text safely.
			case "image":
				if p.DataBase64 != "" {
					mt := p.MediaType
					if mt == "" {
						mt = "image/png"
					}
					blocks = append(blocks, map[string]any{
						"type": "image",
						"source": map[string]any{
							"type":       "base64",
							"media_type": mt,
							"data":       p.DataBase64,
						},
					})
				} else if p.URL != "" {
					blocks = append(blocks, map[string]any{
						"type": "image",
						"source": map[string]any{
							"type": "url",
							"url":  p.URL,
						},
					})
				}
			case "document":
				if p.DataBase64 != "" {
					mt := p.MediaType
					if mt == "" {
						mt = "application/pdf"
					}
					blocks = append(blocks, map[string]any{
						"type": "document",
						"source": map[string]any{
							"type":       "base64",
							"media_type": mt,
							"data":       p.DataBase64,
						},
					})
				} else if p.Text != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": p.Text})
				}
			case "tool_call":
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    sanitizeToolCallID(p.ToolCallID, msgIdx*10+pIdx),
					"name":  p.ToolName,
					"input": jsonStringToMap(p.ArgumentsJSON),
				})
			case "tool_result":
				blk := map[string]any{
					"type":        "tool_result",
					"tool_use_id": sanitizeToolCallID(p.ToolCallID, msgIdx*10+pIdx),
					"content":     p.Text,
				}
				if p.IsError {
					blk["is_error"] = true
				}
				blocks = append(blocks, blk)
			}
		}
		appendBlocks(targetRole, blocks)
	}
	if len(msgs) == 0 {
		msgs = append(msgs, map[string]any{
			"role":    "user",
			"content": []map[string]any{{"type": "text", "text": " "}},
		})
	}
	out["messages"] = msgs

	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			schema := t.Parameters
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"name":         t.Name,
				"description":  t.Description,
				"input_schema": schema,
			})
		}
		out["tools"] = tools
	}
	if req.ToolChoice != nil {
		tc := map[string]any{}
		switch req.ToolChoice.Mode {
		case "auto":
			tc["type"] = "auto"
		case "none":
			tc["type"] = "none"
		case "required":
			tc["type"] = "any"
		case "specific":
			tc["type"] = "tool"
			tc["name"] = req.ToolChoice.ToolName
		}
		if req.ParallelToolCalls != nil && !*req.ParallelToolCalls && tc["type"] != "none" {
			tc["disable_parallel_tool_use"] = true
		}
		if len(tc) > 0 {
			out["tool_choice"] = tc
		}
	}

	return json.Marshal(out)
}

func decodeAnthropicResponse(body []byte, requestedModel string) (CanonicalResponse, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return CanonicalResponse{}, err
	}
	res := CanonicalResponse{
		ID:         strField(raw, "id"),
		Model:      requestedModel,
		StopReason: mapAnthropicStopReason(strField(raw, "stop_reason")),
	}
	if res.ID == "" {
		res.ID = "msg_" + uuid.NewString()[:12]
	}
	if content, ok := raw["content"].([]any); ok {
		for idx, item := range content {
			bm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch strField(bm, "type") {
			case "thinking":
				res.Parts = append(res.Parts, CanonicalPart{Type: "thinking", Thinking: strField(bm, "thinking")})
			case "text":
				res.Parts = append(res.Parts, CanonicalPart{Type: "text", Text: strField(bm, "text")})
			case "tool_use":
				argsBytes, _ := json.Marshal(bm["input"])
				res.Parts = append(res.Parts, CanonicalPart{
					Type:          "tool_call",
					ToolCallID:    sanitizeToolCallID(strField(bm, "id"), idx),
					ToolName:      strField(bm, "name"),
					ArgumentsJSON: ensureJSONObjectString(string(argsBytes)),
				})
			}
		}
	}
	u := ParseNonStreamingUsage(domain.ProtocolAnthropicMessages, body)
	res.Usage = u.Tokens
	res.UsageKnown = u.Known
	return res, nil
}

func encodeAnthropicResponse(res CanonicalResponse, requestedModel string) ([]byte, error) {
	id := res.ID
	if id == "" {
		id = "msg_" + uuid.NewString()[:12]
	}
	content := make([]map[string]any, 0, len(res.Parts))
	hasTool := false
	for i, p := range res.Parts {
		switch p.Type {
		case "thinking":
			content = append(content, map[string]any{"type": "thinking", "thinking": p.Thinking})
		case "text":
			content = append(content, map[string]any{"type": "text", "text": p.Text})
		case "tool_call":
			hasTool = true
			content = append(content, map[string]any{
				"type":  "tool_use",
				"id":    sanitizeToolCallID(p.ToolCallID, i),
				"name":  p.ToolName,
				"input": jsonStringToMap(p.ArgumentsJSON),
			})
		}
	}
	stopReason := toAnthropicStopReason(res.StopReason)
	if hasTool && stopReason == "end_turn" {
		stopReason = "tool_use"
	}
	payload := map[string]any{
		"id":            id,
		"type":          "message",
		"role":          "assistant",
		"model":         requestedModel,
		"content":       content,
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage": map[string]any{
			"input_tokens":                res.Usage.InputTokens,
			"output_tokens":               res.Usage.OutputTokens + res.Usage.ReasoningTokens,
			"cache_read_input_tokens":     res.Usage.CacheReadTokens,
			"cache_creation_input_tokens": res.Usage.CacheWriteTokens,
		},
	}
	return json.Marshal(payload)
}

func mapAnthropicStopReason(r string) string {
	switch r {
	case "tool_use":
		return "tool_calls"
	case "max_tokens":
		return "max_tokens"
	default:
		return "end_turn"
	}
}

func toAnthropicStopReason(stop string) string {
	switch stop {
	case "tool_calls":
		return "tool_use"
	case "max_tokens":
		return "max_tokens"
	default:
		return "end_turn"
	}
}

func streamParseAnthropic(body io.Reader, onEvent func(CanonicalStreamEvent) error) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	blockTypes := map[int]string{}
	blockToToolIdx := map[int]int{}
	nextToolIdx := 0
	var finalStop string

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		switch strField(ev, "type") {
		case "message_start":
			msgObj, _ := ev["message"].(map[string]any)
			u := parseUsageFromObject(domain.ProtocolAnthropicMessages, "message_start", ev)
			if err := onEvent(CanonicalStreamEvent{
				Type:       StreamEventMessageStart,
				ResponseID: strField(msgObj, "id"),
				Model:      strField(msgObj, "model"),
				Usage:      u.Tokens,
				// message_start usage carries input tokens and a placeholder
				// output count; it is not final until message_delta arrives.
				UsageKnown: false,
			}); err != nil {
				return err
			}
		case "content_block_start":
			idx := int(int64Field(ev, "index"))
			cb, _ := ev["content_block"].(map[string]any)
			bt := strField(cb, "type")
			blockTypes[idx] = bt
			if bt == "tool_use" {
				tIdx := nextToolIdx
				nextToolIdx++
				blockToToolIdx[idx] = tIdx
				if err := onEvent(CanonicalStreamEvent{
					Type:       StreamEventToolCallStart,
					ToolIndex:  tIdx,
					ToolCallID: sanitizeToolCallID(strField(cb, "id"), tIdx),
					ToolName:   strField(cb, "name"),
				}); err != nil {
					return err
				}
			}
		case "content_block_delta":
			idx := int(int64Field(ev, "index"))
			delta, _ := ev["delta"].(map[string]any)
			switch strField(delta, "type") {
			case "text_delta":
				if txt := strField(delta, "text"); txt != "" {
					if err := onEvent(CanonicalStreamEvent{Type: StreamEventTextDelta, Text: txt}); err != nil {
						return err
					}
				}
			case "thinking_delta":
				if txt := strField(delta, "thinking"); txt != "" {
					if err := onEvent(CanonicalStreamEvent{Type: StreamEventThinkingDelta, Text: txt}); err != nil {
						return err
					}
				}
			case "input_json_delta":
				if pj := strField(delta, "partial_json"); pj != "" {
					if err := onEvent(CanonicalStreamEvent{
						Type:      StreamEventToolCallArgsDelta,
						ToolIndex: blockToToolIdx[idx],
						ArgsDelta: pj,
					}); err != nil {
						return err
					}
				}
			}
		case "content_block_stop":
			idx := int(int64Field(ev, "index"))
			if blockTypes[idx] == "tool_use" {
				_ = onEvent(CanonicalStreamEvent{Type: StreamEventToolCallEnd, ToolIndex: blockToToolIdx[idx]})
			}
		case "message_delta":
			if delta, ok := ev["delta"].(map[string]any); ok {
				if sr := strField(delta, "stop_reason"); sr != "" {
					finalStop = mapAnthropicStopReason(sr)
				}
			}
			if u := parseUsageFromObject(domain.ProtocolAnthropicMessages, "message_delta", ev); u.Known {
				_ = onEvent(CanonicalStreamEvent{Type: StreamEventUsage, Usage: u.Tokens, UsageKnown: true})
			}
		case "message_stop":
			if finalStop == "" {
				if nextToolIdx > 0 {
					finalStop = "tool_calls"
				} else {
					finalStop = "end_turn"
				}
			}
			return onEvent(CanonicalStreamEvent{Type: StreamEventMessageStop, StopReason: finalStop})
		}
	}
	if err := scanner.Err(); err != nil {
		return err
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

type anthropicToolBuffer struct {
	id   string
	name string
	args strings.Builder
}

type anthropicSSEEmitter struct {
	w           http.ResponseWriter
	flusher     http.Flusher
	msgID       string
	model       string
	sentHeader  bool
	sentStart   bool
	activeKind  string // "" | "thinking" | "text"
	activeBlock int
	nextBlock   int
	tools       map[int]*anthropicToolBuffer
	collector   *StreamCollector
	finished    bool
}

func newAnthropicSSEEmitter(w http.ResponseWriter, requestedModel string) *anthropicSSEEmitter {
	f, _ := w.(http.Flusher)
	id := "msg_" + uuid.NewString()[:12]
	return &anthropicSSEEmitter{
		w:         w,
		flusher:   f,
		msgID:     id,
		model:     requestedModel,
		tools:     map[int]*anthropicToolBuffer{},
		collector: NewStreamCollector(id, requestedModel),
	}
}

func (e *anthropicSSEEmitter) writeSSE(eventName string, obj map[string]any) error {
	if !e.sentHeader {
		e.w.Header().Set("Content-Type", "text/event-stream")
		e.w.Header().Set("Cache-Control", "no-cache")
		e.w.WriteHeader(http.StatusOK)
		e.sentHeader = true
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(e.w, "event: %s\ndata: %s\n\n", eventName, b); err != nil {
		return err
	}
	if e.flusher != nil {
		e.flusher.Flush()
	}
	return nil
}

func (e *anthropicSSEEmitter) ensureStart(inTok int64) error {
	if e.sentStart {
		return nil
	}
	e.sentStart = true
	return e.writeSSE("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            e.msgID,
			"type":          "message",
			"role":          "assistant",
			"content":       []any{},
			"model":         e.model,
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage": map[string]any{
				"input_tokens":  inTok,
				"output_tokens": 0,
			},
		},
	})
}

func (e *anthropicSSEEmitter) closeActiveBlock() error {
	if e.activeKind == "" {
		return nil
	}
	idx := e.activeBlock
	e.activeKind = ""
	return e.writeSSE("content_block_stop", map[string]any{
		"type":  "content_block_stop",
		"index": idx,
	})
}

func (e *anthropicSSEEmitter) toolBuffer(toolIdx int, callID, name string) *anthropicToolBuffer {
	buf, ok := e.tools[toolIdx]
	if !ok {
		buf = &anthropicToolBuffer{}
		e.tools[toolIdx] = buf
	}
	if buf.id == "" {
		buf.id = sanitizeToolCallID(callID, toolIdx)
	}
	if buf.name == "" {
		buf.name = name
	}
	return buf
}

// flushTools emits one complete Anthropic tool_use content block per tool call.
// Tool arguments are buffered per call index so interleaved upstream deltas do
// not split a call into multiple blocks.
func (e *anthropicSSEEmitter) flushTools() error {
	if len(e.tools) == 0 {
		return nil
	}
	if err := e.ensureStart(0); err != nil {
		return err
	}
	indexes := make([]int, 0, len(e.tools))
	for idx := range e.tools {
		indexes = append(indexes, idx)
	}
	sort.Ints(indexes)
	for _, toolIdx := range indexes {
		buf := e.tools[toolIdx]
		if buf == nil {
			continue
		}
		blockIdx := e.nextBlock
		e.nextBlock++
		if err := e.writeSSE("content_block_start", map[string]any{
			"type":  "content_block_start",
			"index": blockIdx,
			"content_block": map[string]any{
				"type":  "tool_use",
				"id":    buf.id,
				"name":  buf.name,
				"input": map[string]any{},
			},
		}); err != nil {
			return err
		}
		args := ensureJSONObjectString(buf.args.String())
		if err := e.writeSSE("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": blockIdx,
			"delta": map[string]any{"type": "input_json_delta", "partial_json": args},
		}); err != nil {
			return err
		}
		if err := e.writeSSE("content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": blockIdx,
		}); err != nil {
			return err
		}
	}
	e.tools = map[int]*anthropicToolBuffer{}
	return nil
}

func (e *anthropicSSEEmitter) Emit(ev CanonicalStreamEvent) error {
	if err := e.collector.Observe(ev); err != nil {
		return err
	}
	switch ev.Type {
	case StreamEventMessageStart:
		return e.ensureStart(ev.Usage.InputTokens)
	case StreamEventThinkingDelta:
		if err := e.ensureStart(0); err != nil {
			return err
		}
		if e.activeKind != "thinking" {
			if err := e.closeActiveBlock(); err != nil {
				return err
			}
			e.activeBlock = e.nextBlock
			e.nextBlock++
			e.activeKind = "thinking"
			if err := e.writeSSE("content_block_start", map[string]any{
				"type":          "content_block_start",
				"index":         e.activeBlock,
				"content_block": map[string]any{"type": "thinking", "thinking": ""},
			}); err != nil {
				return err
			}
		}
		return e.writeSSE("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": e.activeBlock,
			"delta": map[string]any{"type": "thinking_delta", "thinking": ev.Text},
		})
	case StreamEventTextDelta:
		if err := e.ensureStart(0); err != nil {
			return err
		}
		if e.activeKind != "text" {
			if err := e.closeActiveBlock(); err != nil {
				return err
			}
			e.activeBlock = e.nextBlock
			e.nextBlock++
			e.activeKind = "text"
			if err := e.writeSSE("content_block_start", map[string]any{
				"type":          "content_block_start",
				"index":         e.activeBlock,
				"content_block": map[string]any{"type": "text", "text": ""},
			}); err != nil {
				return err
			}
		}
		return e.writeSSE("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": e.activeBlock,
			"delta": map[string]any{"type": "text_delta", "text": ev.Text},
		})
	case StreamEventToolCallStart:
		if err := e.ensureStart(0); err != nil {
			return err
		}
		buf := e.toolBuffer(ev.ToolIndex, ev.ToolCallID, ev.ToolName)
		if ev.ArgsDelta != "" {
			if err := writeLimitedString(&buf.args, ev.ArgsDelta); err != nil {
				return err
			}
		}
		return nil
	case StreamEventToolCallArgsDelta:
		if err := e.ensureStart(0); err != nil {
			return err
		}
		buf := e.toolBuffer(ev.ToolIndex, ev.ToolCallID, ev.ToolName)
		if err := writeLimitedString(&buf.args, ev.ArgsDelta); err != nil {
			return err
		}
		return nil
	case StreamEventToolCallEnd:
		return nil
	case StreamEventMessageStop:
		if e.finished {
			return nil
		}
		e.finished = true
		if err := e.ensureStart(0); err != nil {
			return err
		}
		if err := e.closeActiveBlock(); err != nil {
			return err
		}
		if err := e.flushTools(); err != nil {
			return err
		}
		res := e.collector.Result()
		sr := toAnthropicStopReason(res.StopReason)
		if err := e.writeSSE("message_delta", map[string]any{
			"type": "message_delta",
			"delta": map[string]any{
				"stop_reason":   sr,
				"stop_sequence": nil,
			},
			"usage": map[string]any{
				"output_tokens": res.Usage.OutputTokens + res.Usage.ReasoningTokens,
			},
		}); err != nil {
			return err
		}
		return e.writeSSE("message_stop", map[string]any{"type": "message_stop"})
	}
	return nil
}

func (e *anthropicSSEEmitter) EmitStreamError(message string) error {
	if e.finished {
		return nil
	}
	e.finished = true
	return e.writeSSE("error", map[string]any{
		"type": "error",
		"error": map[string]any{
			"type":    "api_error",
			"message": message,
		},
	})
}

func (e *anthropicSSEEmitter) Finish() (CanonicalResponse, error) {
	if !e.finished {
		_ = e.Emit(CanonicalStreamEvent{Type: StreamEventMessageStop})
	}
	return e.collector.Result(), nil
}
