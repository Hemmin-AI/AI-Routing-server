package gateway

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

func decodeOpenAIChatRequest(raw map[string]any, requestedModel string) (*CanonicalRequest, error) {
	req := &CanonicalRequest{
		RequestedModel: requestedModel,
		StoreState:     true,
	}
	if s, ok := boolValField(raw, "stream"); ok {
		req.Stream = s
	}
	if st, ok := boolValField(raw, "store"); ok {
		req.StoreState = st
	}
	if mt := int64PtrField(raw, "max_completion_tokens"); mt != nil {
		req.MaxTokens = mt
	} else if mt := int64PtrField(raw, "max_tokens"); mt != nil {
		req.MaxTokens = mt
	}
	if t, ok := float64Field(raw, "temperature"); ok {
		req.Temperature = &t
	}
	if tp, ok := float64Field(raw, "top_p"); ok {
		req.TopP = &tp
	}
	if n := int(int64Field(raw, "n")); n > 1 {
		req.CandidateCount = n
	}
	if ptc, ok := boolValField(raw, "parallel_tool_calls"); ok {
		req.ParallelToolCalls = &ptc
	}
	if effort := strField(raw, "reasoning_effort"); effort != "" {
		req.Reasoning = &CanonicalReasoning{Effort: effort}
	}
	if _, hasAudio := raw["audio"]; hasAudio {
		req.UnsupportedFeatures = append(req.UnsupportedFeatures, UnsupportedFeature{Name: "audio", Detail: "OpenAI audio output is not portable"})
	}
	if lp, ok := boolValField(raw, "logprobs"); ok && lp {
		req.UnsupportedFeatures = append(req.UnsupportedFeatures, UnsupportedFeature{Name: "logprobs", Detail: "logprobs is not supported across protocols"})
	}

	switch stop := raw["stop"].(type) {
	case string:
		if stop != "" {
			req.StopSequences = []string{stop}
		}
	case []any:
		for _, s := range stop {
			if ss, ok := s.(string); ok && ss != "" {
				req.StopSequences = append(req.StopSequences, ss)
			}
		}
	}

	if rf, ok := raw["response_format"].(map[string]any); ok {
		rft := strField(rf, "type")
		if rft == "json_object" {
			req.ResponseFormat = &CanonicalRespFormat{Type: "json_object"}
		} else if rft == "json_schema" {
			js, _ := rf["json_schema"].(map[string]any)
			schema, _ := js["schema"].(map[string]any)
			req.ResponseFormat = &CanonicalRespFormat{
				Type:       "json_schema",
				SchemaName: strField(js, "name"),
				Schema:     schema,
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
				req.UnsupportedFeatures = append(req.UnsupportedFeatures, UnsupportedFeature{Name: "tool:" + ttype, Detail: "non-function built-in tool"})
				continue
			}
			fn, _ := tm["function"].(map[string]any)
			if fn == nil {
				fn = tm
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
		if fn, ok := tc["function"].(map[string]any); ok && strField(fn, "name") != "" {
			req.ToolChoice = &CanonicalToolChoice{Mode: "specific", ToolName: strField(fn, "name")}
		}
	}

	// Messages
	if msgs, ok := raw["messages"].([]any); ok {
		for idx, item := range msgs {
			mm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			role := strField(mm, "role")
			switch role {
			case "system", "developer":
				if txt := extractOpenAIText(mm["content"]); txt != "" {
					req.SystemPrompts = append(req.SystemPrompts, txt)
				}
			case "tool":
				req.Messages = append(req.Messages, CanonicalMessage{
					Role: "tool",
					Parts: []CanonicalPart{{
						Type:       "tool_result",
						ToolCallID: strField(mm, "tool_call_id"),
						ToolName:   strField(mm, "name"),
						Text:       extractOpenAIText(mm["content"]),
					}},
				})
			case "user", "assistant":
				cm := CanonicalMessage{Role: role}
				cm.Parts = append(cm.Parts, decodeOpenAIContentParts(mm["content"], req)...)
				if tcs, ok := mm["tool_calls"].([]any); ok {
					for tcIdx, tcRaw := range tcs {
						tcm, ok := tcRaw.(map[string]any)
						if !ok {
							continue
						}
						fn, _ := tcm["function"].(map[string]any)
						cm.Parts = append(cm.Parts, CanonicalPart{
							Type:          "tool_call",
							ToolCallID:    sanitizeToolCallID(strField(tcm, "id"), idx*10+tcIdx),
							ToolName:      strField(fn, "name"),
							ArgumentsJSON: ensureJSONObjectString(strField(fn, "arguments")),
						})
					}
				}
				if len(cm.Parts) > 0 {
					req.Messages = append(req.Messages, cm)
				}
			}
		}
	}

	return req, nil
}

func extractOpenAIText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var sb strings.Builder
		for _, item := range c {
			if m, ok := item.(map[string]any); ok {
				if txt := strField(m, "text"); txt != "" {
					if sb.Len() > 0 {
						sb.WriteString("\n")
					}
					sb.WriteString(txt)
				}
			}
		}
		return sb.String()
	default:
		return ""
	}
}

func decodeOpenAIContentParts(content any, req *CanonicalRequest) []CanonicalPart {
	switch c := content.(type) {
	case string:
		if c == "" {
			return nil
		}
		return []CanonicalPart{{Type: "text", Text: c}}
	case []any:
		var parts []CanonicalPart
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			pt := strField(m, "type")
			switch pt {
			case "text", "input_text", "output_text":
				if txt := strField(m, "text"); txt != "" {
					parts = append(parts, CanonicalPart{Type: "text", Text: txt})
				}
			case "image_url", "input_image":
				imgURL := strField(m, "image_url")
				if imgObj, ok := m["image_url"].(map[string]any); ok {
					imgURL = strField(imgObj, "url")
				}
				if imgURL != "" {
					if mt, b64, isData := parseDataURI(imgURL); isData {
						parts = append(parts, CanonicalPart{Type: "image", MediaType: mt, DataBase64: b64})
					} else {
						parts = append(parts, CanonicalPart{Type: "image", URL: imgURL})
					}
				}
			case "file", "input_file":
				fileObj, _ := m["file"].(map[string]any)
				if fileObj == nil {
					fileObj = m
				}
				fd := strField(fileObj, "file_data")
				fn := strField(fileObj, "filename")
				if mt, b64, isData := parseDataURI(fd); isData {
					parts = append(parts, CanonicalPart{Type: "document", MediaType: mt, DataBase64: b64, Filename: fn})
				} else if fd != "" {
					parts = append(parts, CanonicalPart{Type: "document", MediaType: "application/pdf", DataBase64: fd, Filename: fn})
				}
			case "input_audio":
				req.UnsupportedFeatures = append(req.UnsupportedFeatures, UnsupportedFeature{Name: "input_audio", Detail: "audio input not supported across protocols"})
			}
		}
		return parts
	default:
		return nil
	}
}

func encodeOpenAIChatRequest(req *CanonicalRequest) ([]byte, error) {
	out := map[string]any{
		"model":  req.UpstreamModel,
		"stream": req.Stream,
	}
	if req.Stream {
		out["stream_options"] = map[string]any{"include_usage": true}
	}
	if req.MaxTokens != nil && *req.MaxTokens > 0 {
		out["max_tokens"] = *req.MaxTokens
	}
	if req.Temperature != nil {
		out["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		out["top_p"] = *req.TopP
	}
	if len(req.StopSequences) > 0 {
		out["stop"] = req.StopSequences
	}
	if req.ParallelToolCalls != nil {
		out["parallel_tool_calls"] = *req.ParallelToolCalls
	}
	if eff := reasoningBudgetToEffort(req.Reasoning); eff != "" {
		out["reasoning_effort"] = eff
	}
	if req.ResponseFormat != nil {
		switch req.ResponseFormat.Type {
		case "json_object":
			out["response_format"] = map[string]any{"type": "json_object"}
		case "json_schema":
			name := req.ResponseFormat.SchemaName
			if name == "" {
				name = "response"
			}
			out["response_format"] = map[string]any{
				"type": "json_schema",
				"json_schema": map[string]any{
					"name":   name,
					"schema": req.ResponseFormat.Schema,
				},
			}
		}
	}

	var msgs []map[string]any
	if len(req.SystemPrompts) > 0 {
		msgs = append(msgs, map[string]any{
			"role":    "system",
			"content": strings.Join(req.SystemPrompts, "\n\n"),
		})
	}
	for _, m := range req.Messages {
		// Split tool results into individual role=tool messages as required by OpenAI Chat Completions.
		var nonToolParts []CanonicalPart
		var toolResults []CanonicalPart
		for _, p := range m.Parts {
			if p.Type == "tool_result" {
				toolResults = append(toolResults, p)
			} else {
				nonToolParts = append(nonToolParts, p)
			}
		}
		for _, tr := range toolResults {
			msgs = append(msgs, map[string]any{
				"role":         "tool",
				"tool_call_id": tr.ToolCallID,
				"content":      tr.Text,
			})
		}
		if len(nonToolParts) == 0 {
			continue
		}

		if m.Role == "assistant" {
			var textParts []string
			var toolCalls []map[string]any
			for i, p := range nonToolParts {
				switch p.Type {
				case "text":
					textParts = append(textParts, p.Text)
				case "tool_call":
					toolCalls = append(toolCalls, map[string]any{
						"id":   sanitizeToolCallID(p.ToolCallID, i),
						"type": "function",
						"function": map[string]any{
							"name":      p.ToolName,
							"arguments": ensureJSONObjectString(p.ArgumentsJSON),
						},
					})
				}
			}
			entry := map[string]any{"role": "assistant"}
			if len(textParts) > 0 {
				entry["content"] = strings.Join(textParts, "\n")
			} else if len(toolCalls) > 0 {
				entry["content"] = nil
			} else {
				entry["content"] = ""
			}
			if len(toolCalls) > 0 {
				entry["tool_calls"] = toolCalls
			}
			msgs = append(msgs, entry)
			continue
		}

		// User message
		hasRich := false
		for _, p := range nonToolParts {
			if p.Type == "image" || p.Type == "document" {
				hasRich = true
				break
			}
		}
		if !hasRich {
			var sb strings.Builder
			for _, p := range nonToolParts {
				if p.Type == "text" {
					if sb.Len() > 0 {
						sb.WriteString("\n")
					}
					sb.WriteString(p.Text)
				}
			}
			msgs = append(msgs, map[string]any{
				"role":    "user",
				"content": sb.String(),
			})
		} else {
			contentArr := make([]map[string]any, 0, len(nonToolParts))
			for _, p := range nonToolParts {
				switch p.Type {
				case "text":
					contentArr = append(contentArr, map[string]any{"type": "text", "text": p.Text})
				case "image":
					u := p.URL
					if p.DataBase64 != "" {
						mt := p.MediaType
						if mt == "" {
							mt = "image/png"
						}
						u = "data:" + mt + ";base64," + p.DataBase64
					}
					contentArr = append(contentArr, map[string]any{
						"type":      "image_url",
						"image_url": map[string]any{"url": u},
					})
				case "document":
					if p.Text != "" {
						contentArr = append(contentArr, map[string]any{"type": "text", "text": p.Text})
					} else if p.DataBase64 != "" {
						mt := p.MediaType
						if mt == "" {
							mt = "application/pdf"
						}
						contentArr = append(contentArr, map[string]any{
							"type": "file",
							"file": map[string]any{
								"filename":  p.Filename,
								"file_data": "data:" + mt + ";base64," + p.DataBase64,
							},
						})
					}
				}
			}
			msgs = append(msgs, map[string]any{"role": "user", "content": contentArr})
		}
	}
	out["messages"] = msgs

	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  params,
				},
			})
		}
		out["tools"] = tools
	}
	if req.ToolChoice != nil {
		switch req.ToolChoice.Mode {
		case "auto", "none", "required":
			out["tool_choice"] = req.ToolChoice.Mode
		case "specific":
			out["tool_choice"] = map[string]any{
				"type":     "function",
				"function": map[string]any{"name": req.ToolChoice.ToolName},
			}
		}
	}

	return json.Marshal(out)
}

func extractReasoningTextValue(v any, depth int) string {
	if depth > 4 || v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		return val
	case []any:
		var b strings.Builder
		for _, item := range val {
			b.WriteString(extractReasoningTextValue(item, depth+1))
		}
		return b.String()
	case map[string]any:
		if typ := strings.ToLower(strField(val, "type")); strings.Contains(typ, "encrypted") {
			return ""
		}
		for _, key := range []string{"text", "reasoning", "summary", "content", "delta"} {
			if s, ok := val[key].(string); ok {
				if s != "" {
					return s
				}
				continue
			}
			if nested := extractReasoningTextValue(val[key], depth+1); nested != "" {
				return nested
			}
		}
	}
	return ""
}

func extractOpenAIReasoning(msg map[string]any) string {
	if r := strField(msg, "reasoning_content"); r != "" {
		return r
	}
	if r := extractReasoningTextValue(msg["reasoning"], 0); r != "" {
		return r
	}
	return extractReasoningTextValue(msg["reasoning_details"], 0)
}

func decodeOpenAIChatResponse(body []byte, requestedModel string) (CanonicalResponse, error) {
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
		res.ID = "chatcmpl_" + uuid.NewString()[:12]
	}

	if choices, ok := raw["choices"].([]any); ok && len(choices) > 0 {
		if ch, ok := choices[0].(map[string]any); ok {
			res.StopReason = mapOpenAIFinishReason(strField(ch, "finish_reason"))
			if msg, ok := ch["message"].(map[string]any); ok {
				if rtxt := extractOpenAIReasoning(msg); rtxt != "" {
					res.Parts = append(res.Parts, CanonicalPart{Type: "thinking", Thinking: rtxt})
				}
				if txt := extractOpenAIText(msg["content"]); txt != "" {
					res.Parts = append(res.Parts, CanonicalPart{Type: "text", Text: txt})
				}
				if tcs, ok := msg["tool_calls"].([]any); ok {
					for i, item := range tcs {
						tcm, ok := item.(map[string]any)
						if !ok {
							continue
						}
						fn, _ := tcm["function"].(map[string]any)
						res.Parts = append(res.Parts, CanonicalPart{
							Type:          "tool_call",
							ToolCallID:    sanitizeToolCallID(strField(tcm, "id"), i),
							ToolName:      strField(fn, "name"),
							ArgumentsJSON: ensureJSONObjectString(strField(fn, "arguments")),
						})
					}
					if len(tcs) > 0 {
						res.StopReason = "tool_calls"
					}
				}
			}
		}
	}

	u := ParseNonStreamingUsage(domain.ProtocolOpenAIChat, body)
	res.Usage = u.Tokens
	res.UsageKnown = u.Known
	return res, nil
}

func encodeOpenAIChatResponse(res CanonicalResponse, requestedModel string) ([]byte, error) {
	id := res.ID
	if id == "" {
		id = "chatcmpl_" + uuid.NewString()[:12]
	}
	var textParts []string
	var thinkingParts []string
	var toolCalls []map[string]any
	for i, p := range res.Parts {
		switch p.Type {
		case "text":
			textParts = append(textParts, p.Text)
		case "thinking":
			thinkingParts = append(thinkingParts, p.Thinking)
		case "tool_call":
			toolCalls = append(toolCalls, map[string]any{
				"id":   sanitizeToolCallID(p.ToolCallID, i),
				"type": "function",
				"function": map[string]any{
					"name":      p.ToolName,
					"arguments": ensureJSONObjectString(p.ArgumentsJSON),
				},
			})
		}
	}

	msg := map[string]any{
		"role": "assistant",
	}
	if len(textParts) > 0 {
		msg["content"] = strings.Join(textParts, "")
	} else if len(toolCalls) > 0 {
		msg["content"] = nil
	} else {
		msg["content"] = ""
	}
	if len(thinkingParts) > 0 {
		msg["reasoning_content"] = strings.Join(thinkingParts, "")
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
	}

	finishReason := toOpenAIFinishReason(res.StopReason)
	if len(toolCalls) > 0 && finishReason == "stop" {
		finishReason = "tool_calls"
	}

	payload := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   requestedModel,
		"choices": []map[string]any{{
			"index":         0,
			"message":       msg,
			"finish_reason": finishReason,
		}},
		"usage": buildOpenAIChatUsage(res.Usage),
	}
	return json.Marshal(payload)
}

// buildOpenAIChatUsage encodes canonical disjoint usage buckets using OpenAI's
// inclusive convention: prompt_tokens includes cached input tokens and
// completion_tokens includes reasoning tokens. Each bucket is still counted
// exactly once in total_tokens.
func buildOpenAIChatUsage(u domain.UsageTokens) map[string]any {
	prompt := max(int64(0), u.InputTokens) + max(int64(0), u.CacheReadTokens) + max(int64(0), u.CacheWriteTokens)
	completion := max(int64(0), u.OutputTokens) + max(int64(0), u.ReasoningTokens)
	usage := map[string]any{
		"prompt_tokens":     prompt,
		"completion_tokens": completion,
		"total_tokens":      prompt + completion + max(int64(0), u.EmbeddingTokens),
	}
	if u.CacheReadTokens > 0 {
		usage["prompt_tokens_details"] = map[string]any{"cached_tokens": u.CacheReadTokens}
	}
	if u.ReasoningTokens > 0 {
		usage["completion_tokens_details"] = map[string]any{"reasoning_tokens": u.ReasoningTokens}
	}
	return usage
}

func mapOpenAIFinishReason(r string) string {
	switch r {
	case "tool_calls", "function_call":
		return "tool_calls"
	case "length":
		return "max_tokens"
	case "content_filter":
		return "content_filter"
	default:
		return "end_turn"
	}
}

func toOpenAIFinishReason(stop string) string {
	switch stop {
	case "tool_calls":
		return "tool_calls"
	case "max_tokens":
		return "length"
	case "content_filter":
		return "content_filter"
	default:
		return "stop"
	}
}

// streamParseOpenAIChat reads an upstream OpenAI Chat SSE body and invokes onEvent incrementally.
func streamParseOpenAIChat(body io.Reader, onEvent func(CanonicalStreamEvent) error) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	started := false
	seenTools := map[int]bool{}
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
		var chunk map[string]any
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if !started {
			started = true
			if err := onEvent(CanonicalStreamEvent{
				Type:       StreamEventMessageStart,
				ResponseID: strField(chunk, "id"),
				Model:      strField(chunk, "model"),
			}); err != nil {
				return err
			}
		}

		if u := parseUsageFromObject(domain.ProtocolOpenAIChat, "", chunk); u.Known {
			if err := onEvent(CanonicalStreamEvent{
				Type:       StreamEventUsage,
				Usage:      u.Tokens,
				UsageKnown: true,
			}); err != nil {
				return err
			}
		}

		choices, _ := chunk["choices"].([]any)
		if len(choices) == 0 {
			continue
		}
		ch, _ := choices[0].(map[string]any)
		if delta, ok := ch["delta"].(map[string]any); ok {
			if r := extractOpenAIReasoning(delta); r != "" {
				if err := onEvent(CanonicalStreamEvent{Type: StreamEventThinkingDelta, Text: r}); err != nil {
					return err
				}
			}
			if txt := strField(delta, "content"); txt != "" {
				if err := onEvent(CanonicalStreamEvent{Type: StreamEventTextDelta, Text: txt}); err != nil {
					return err
				}
			}
			if tcs, ok := delta["tool_calls"].([]any); ok {
				for _, item := range tcs {
					tcm, ok := item.(map[string]any)
					if !ok {
						continue
					}
					idx := int(int64Field(tcm, "index"))
					fn, _ := tcm["function"].(map[string]any)
					callID := strField(tcm, "id")
					name := strField(fn, "name")
					argsDelta := strField(fn, "arguments")
					if !seenTools[idx] {
						seenTools[idx] = true
						if err := onEvent(CanonicalStreamEvent{
							Type:       StreamEventToolCallStart,
							ToolIndex:  idx,
							ToolCallID: sanitizeToolCallID(callID, idx),
							ToolName:   name,
						}); err != nil {
							return err
						}
					}
					if argsDelta != "" {
						if err := onEvent(CanonicalStreamEvent{
							Type:      StreamEventToolCallArgsDelta,
							ToolIndex: idx,
							ArgsDelta: argsDelta,
						}); err != nil {
							return err
						}
					}
				}
			}
		}
		if fr := strField(ch, "finish_reason"); fr != "" {
			finalStop = mapOpenAIFinishReason(fr)
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	for idx := range seenTools {
		_ = onEvent(CanonicalStreamEvent{Type: StreamEventToolCallEnd, ToolIndex: idx})
	}
	if finalStop == "" {
		if len(seenTools) > 0 {
			finalStop = "tool_calls"
		} else {
			finalStop = "end_turn"
		}
	}
	return onEvent(CanonicalStreamEvent{Type: StreamEventMessageStop, StopReason: finalStop})
}

type openAIChatSSEEmitter struct {
	w            http.ResponseWriter
	flusher      http.Flusher
	id           string
	model        string
	created      int64
	sentHeader   bool
	sentRole     bool
	collector    *StreamCollector
	toolIndexMap map[int]int
	nextToolSlot int
	finished     bool
}

func newOpenAIChatSSEEmitter(w http.ResponseWriter, requestedModel string) *openAIChatSSEEmitter {
	f, _ := w.(http.Flusher)
	id := "chatcmpl_" + uuid.NewString()[:12]
	return &openAIChatSSEEmitter{
		w:            w,
		flusher:      f,
		id:           id,
		model:        requestedModel,
		created:      time.Now().Unix(),
		collector:    NewStreamCollector(id, requestedModel),
		toolIndexMap: map[int]int{},
	}
}

func (e *openAIChatSSEEmitter) ensureStarted() error {
	if !e.sentHeader {
		e.w.Header().Set("Content-Type", "text/event-stream")
		e.w.Header().Set("Cache-Control", "no-cache")
		e.w.WriteHeader(http.StatusOK)
		e.sentHeader = true
	}
	if !e.sentRole {
		e.sentRole = true
		return e.writeChunk(map[string]any{
			"id":      e.id,
			"object":  "chat.completion.chunk",
			"created": e.created,
			"model":   e.model,
			"choices": []map[string]any{{
				"index":         0,
				"delta":         map[string]any{"role": "assistant", "content": ""},
				"finish_reason": nil,
			}},
		})
	}
	return nil
}

func (e *openAIChatSSEEmitter) writeChunk(obj map[string]any) error {
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(e.w, "data: %s\n\n", b); err != nil {
		return err
	}
	if e.flusher != nil {
		e.flusher.Flush()
	}
	return nil
}

func (e *openAIChatSSEEmitter) Emit(ev CanonicalStreamEvent) error {
	if err := e.collector.Observe(ev); err != nil {
		return err
	}
	switch ev.Type {
	case StreamEventMessageStart:
		return e.ensureStarted()
	case StreamEventThinkingDelta:
		if err := e.ensureStarted(); err != nil {
			return err
		}
		return e.writeChunk(map[string]any{
			"id":      e.id,
			"object":  "chat.completion.chunk",
			"created": e.created,
			"model":   e.model,
			"choices": []map[string]any{{
				"index":         0,
				"delta":         map[string]any{"reasoning_content": ev.Text},
				"finish_reason": nil,
			}},
		})
	case StreamEventTextDelta:
		if err := e.ensureStarted(); err != nil {
			return err
		}
		return e.writeChunk(map[string]any{
			"id":      e.id,
			"object":  "chat.completion.chunk",
			"created": e.created,
			"model":   e.model,
			"choices": []map[string]any{{
				"index":         0,
				"delta":         map[string]any{"content": ev.Text},
				"finish_reason": nil,
			}},
		})
	case StreamEventToolCallStart:
		if err := e.ensureStarted(); err != nil {
			return err
		}
		slot, ok := e.toolIndexMap[ev.ToolIndex]
		if !ok {
			slot = e.nextToolSlot
			e.nextToolSlot++
			e.toolIndexMap[ev.ToolIndex] = slot
		}
		return e.writeChunk(map[string]any{
			"id":      e.id,
			"object":  "chat.completion.chunk",
			"created": e.created,
			"model":   e.model,
			"choices": []map[string]any{{
				"index": 0,
				"delta": map[string]any{
					"tool_calls": []map[string]any{{
						"index": slot,
						"id":    ev.ToolCallID,
						"type":  "function",
						"function": map[string]any{
							"name":      ev.ToolName,
							"arguments": ev.ArgsDelta,
						},
					}},
				},
				"finish_reason": nil,
			}},
		})
	case StreamEventToolCallArgsDelta:
		if err := e.ensureStarted(); err != nil {
			return err
		}
		slot := e.toolIndexMap[ev.ToolIndex]
		return e.writeChunk(map[string]any{
			"id":      e.id,
			"object":  "chat.completion.chunk",
			"created": e.created,
			"model":   e.model,
			"choices": []map[string]any{{
				"index": 0,
				"delta": map[string]any{
					"tool_calls": []map[string]any{{
						"index":    slot,
						"function": map[string]any{"arguments": ev.ArgsDelta},
					}},
				},
				"finish_reason": nil,
			}},
		})
	case StreamEventMessageStop:
		if e.finished {
			return nil
		}
		e.finished = true
		if err := e.ensureStarted(); err != nil {
			return err
		}
		res := e.collector.Result()
		fr := toOpenAIFinishReason(res.StopReason)
		if err := e.writeChunk(map[string]any{
			"id":      e.id,
			"object":  "chat.completion.chunk",
			"created": e.created,
			"model":   e.model,
			"choices": []map[string]any{{
				"index":         0,
				"delta":         map[string]any{},
				"finish_reason": fr,
			}},
		}); err != nil {
			return err
		}
		if res.UsageKnown {
			_ = e.writeChunk(map[string]any{
				"id":      e.id,
				"object":  "chat.completion.chunk",
				"created": e.created,
				"model":   e.model,
				"choices": []any{},
				"usage":   buildOpenAIChatUsage(res.Usage),
			})
		}
		if _, err := fmt.Fprint(e.w, "data: [DONE]\n\n"); err != nil {
			return err
		}
		if e.flusher != nil {
			e.flusher.Flush()
		}
	}
	return nil
}

func (e *openAIChatSSEEmitter) EmitStreamError(message string) error {
	if e.finished {
		return nil
	}
	e.finished = true
	if !e.sentHeader {
		e.w.Header().Set("Content-Type", "text/event-stream")
		e.w.Header().Set("Cache-Control", "no-cache")
		e.w.WriteHeader(http.StatusOK)
		e.sentHeader = true
	}
	return e.writeChunk(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    "upstream_error",
		},
	})
}

func (e *openAIChatSSEEmitter) Finish() (CanonicalResponse, error) {
	if !e.finished {
		_ = e.Emit(CanonicalStreamEvent{Type: StreamEventMessageStop})
	}
	return e.collector.Result(), nil
}
