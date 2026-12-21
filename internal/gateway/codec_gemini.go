package gateway

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

func decodeGeminiRequest(raw map[string]any, requestedModel string, isStreaming bool) (*CanonicalRequest, error) {
	req := &CanonicalRequest{
		RequestedModel: requestedModel,
		Stream:         isStreaming,
		StoreState:     true,
	}

	// System instruction
	for _, sysKey := range []string{"systemInstruction", "system_instruction"} {
		if si, ok := raw[sysKey].(map[string]any); ok {
			if parts, ok := si["parts"].([]any); ok {
				for _, p := range parts {
					if pm, ok := p.(map[string]any); ok {
						if txt := strField(pm, "text"); txt != "" {
							req.SystemPrompts = append(req.SystemPrompts, txt)
						}
					}
				}
			}
		}
	}

	// Generation config
	if gc, ok := raw["generationConfig"].(map[string]any); ok {
		if mt := int64PtrField(gc, "maxOutputTokens"); mt != nil {
			req.MaxTokens = mt
		}
		if t, ok := float64Field(gc, "temperature"); ok {
			req.Temperature = &t
		}
		if tp, ok := float64Field(gc, "topP"); ok {
			req.TopP = &tp
		}
		if cc := int(int64Field(gc, "candidateCount")); cc > 1 {
			req.CandidateCount = cc
		}
		if stops, ok := gc["stopSequences"].([]any); ok {
			for _, s := range stops {
				if ss, ok := s.(string); ok && ss != "" {
					req.StopSequences = append(req.StopSequences, ss)
				}
			}
		}
		if tc, ok := gc["thinkingConfig"].(map[string]any); ok {
			if rawTB, hasTB := tc["thinkingBudget"]; hasTB && rawTB != nil {
				tb := int64Field(tc, "thinkingBudget")
				if tb < 0 {
					tb = 0
				}
				req.Reasoning = &CanonicalReasoning{BudgetTokens: tb}
			}
		}
		if mime := strField(gc, "responseMimeType"); mime == "application/json" {
			if schema, ok := gc["responseSchema"].(map[string]any); ok {
				req.ResponseFormat = &CanonicalRespFormat{Type: "json_schema", SchemaName: "response", Schema: schema}
			} else {
				req.ResponseFormat = &CanonicalRespFormat{Type: "json_object"}
			}
		}
	}

	// Tools
	if tools, ok := raw["tools"].([]any); ok {
		for _, tItem := range tools {
			tm, ok := tItem.(map[string]any)
			if !ok {
				continue
			}
			for _, builtIn := range []string{"googleSearch", "google_search", "codeExecution", "code_execution", "urlContext", "url_context"} {
				if _, exists := tm[builtIn]; exists {
					req.UnsupportedFeatures = append(req.UnsupportedFeatures, UnsupportedFeature{Name: "tool:" + builtIn, Detail: "Gemini built-in server tool not portable"})
				}
			}
			if decls, ok := tm["functionDeclarations"].([]any); ok {
				for _, d := range decls {
					dm, ok := d.(map[string]any)
					if !ok {
						continue
					}
					params, _ := dm["parameters"].(map[string]any)
					req.Tools = append(req.Tools, CanonicalTool{
						Name:        strField(dm, "name"),
						Description: strField(dm, "description"),
						Parameters:  params,
					})
				}
			}
		}
	}

	// Tool config
	if tc, ok := raw["toolConfig"].(map[string]any); ok {
		if fcc, ok := tc["functionCallingConfig"].(map[string]any); ok {
			switch strings.ToUpper(strField(fcc, "mode")) {
			case "AUTO":
				req.ToolChoice = &CanonicalToolChoice{Mode: "auto"}
			case "NONE":
				req.ToolChoice = &CanonicalToolChoice{Mode: "none"}
			case "ANY":
				if allowed, ok := fcc["allowedFunctionNames"].([]any); ok && len(allowed) == 1 {
					if name, ok := allowed[0].(string); ok {
						req.ToolChoice = &CanonicalToolChoice{Mode: "specific", ToolName: name}
					}
				} else {
					req.ToolChoice = &CanonicalToolChoice{Mode: "required"}
				}
			}
		}
	}

	// Contents -> Messages
	pendingCallIDsByName := map[string][]string{}
	removePendingCallID := func(name, cid string) {
		queue := pendingCallIDsByName[name]
		for i, existing := range queue {
			if existing == cid {
				pendingCallIDsByName[name] = append(queue[:i], queue[i+1:]...)
				return
			}
		}
	}
	if contents, ok := raw["contents"].([]any); ok {
		for cIdx, cItem := range contents {
			cm, ok := cItem.(map[string]any)
			if !ok {
				continue
			}
			role := strField(cm, "role")
			if role == "model" {
				role = "assistant"
			} else if role == "" {
				role = "user"
			}

			msg := CanonicalMessage{Role: role}
			if parts, ok := cm["parts"].([]any); ok {
				for pIdx, pItem := range parts {
					pm, ok := pItem.(map[string]any)
					if !ok {
						continue
					}
					if txt := strField(pm, "text"); txt != "" {
						if isThought, _ := boolValField(pm, "thought"); isThought {
							msg.Parts = append(msg.Parts, CanonicalPart{Type: "thinking", Thinking: txt})
						} else {
							msg.Parts = append(msg.Parts, CanonicalPart{Type: "text", Text: txt})
						}
					}
					if inl, ok := pm["inlineData"].(map[string]any); ok {
						mt := strField(inl, "mimeType")
						b64 := strField(inl, "data")
						if strings.HasPrefix(mt, "image/") {
							msg.Parts = append(msg.Parts, CanonicalPart{Type: "image", MediaType: mt, DataBase64: b64})
						} else {
							msg.Parts = append(msg.Parts, CanonicalPart{Type: "document", MediaType: mt, DataBase64: b64})
						}
					}
					if fd, ok := pm["fileData"].(map[string]any); ok {
						mt := strField(fd, "mimeType")
						uri := strField(fd, "fileUri")
						if strings.HasPrefix(mt, "image/") {
							msg.Parts = append(msg.Parts, CanonicalPart{Type: "image", MediaType: mt, URL: uri})
						} else {
							msg.Parts = append(msg.Parts, CanonicalPart{Type: "document", MediaType: mt, URL: uri})
						}
					}
					if fc, ok := pm["functionCall"].(map[string]any); ok {
						name := strField(fc, "name")
						cid := sanitizeToolCallID(strField(fc, "id"), cIdx*10+pIdx)
						pendingCallIDsByName[name] = append(pendingCallIDsByName[name], cid)
						argsBytes, _ := json.Marshal(fc["args"])
						msg.Parts = append(msg.Parts, CanonicalPart{
							Type:          "tool_call",
							ToolCallID:    cid,
							ToolName:      name,
							ArgumentsJSON: ensureJSONObjectString(string(argsBytes)),
						})
					}
					if fr, ok := pm["functionResponse"].(map[string]any); ok {
						name := strField(fr, "name")
						cid := strField(fr, "id")
						if cid != "" {
							// Explicit IDs always win and consume the matching pending call.
							removePendingCallID(name, cid)
						} else if queue := pendingCallIDsByName[name]; len(queue) > 0 {
							cid = queue[0]
							pendingCallIDsByName[name] = queue[1:]
						}
						if cid == "" {
							cid = sanitizeToolCallID(name, cIdx*10+pIdx)
						}
						respBytes, _ := json.Marshal(fr["response"])
						msg.Parts = append(msg.Parts, CanonicalPart{
							Type:       "tool_result",
							ToolCallID: cid,
							ToolName:   name,
							Text:       string(respBytes),
						})
					}
				}
			}
			if len(msg.Parts) > 0 {
				req.Messages = append(req.Messages, msg)
			}
		}
	}

	return req, nil
}

func encodeGeminiRequest(req *CanonicalRequest) ([]byte, error) {
	out := map[string]any{}
	if len(req.SystemPrompts) > 0 {
		out["systemInstruction"] = map[string]any{
			"parts": []map[string]any{{"text": strings.Join(req.SystemPrompts, "\n\n")}},
		}
	}

	genCfg := map[string]any{}
	if req.MaxTokens != nil && *req.MaxTokens > 0 {
		genCfg["maxOutputTokens"] = *req.MaxTokens
	}
	if req.Temperature != nil {
		genCfg["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		genCfg["topP"] = *req.TopP
	}
	if req.CandidateCount > 1 {
		genCfg["candidateCount"] = req.CandidateCount
	}
	if len(req.StopSequences) > 0 {
		genCfg["stopSequences"] = req.StopSequences
	}
	if req.Reasoning != nil {
		budget := reasoningEffortToBudget(req.Reasoning)
		if budget > 0 {
			genCfg["thinkingConfig"] = map[string]any{"thinkingBudget": budget}
		} else if strings.EqualFold(strings.TrimSpace(req.Reasoning.Effort), "none") ||
			(strings.TrimSpace(req.Reasoning.Effort) == "" && req.Reasoning.BudgetTokens == 0) {
			genCfg["thinkingConfig"] = map[string]any{"thinkingBudget": 0}
		}
	}
	if req.ResponseFormat != nil {
		switch req.ResponseFormat.Type {
		case "json_object":
			genCfg["responseMimeType"] = "application/json"
		case "json_schema":
			genCfg["responseMimeType"] = "application/json"
			if req.ResponseFormat.Schema != nil {
				genCfg["responseSchema"] = stripUnsupportedGeminiSchemaKeys(req.ResponseFormat.Schema)
			}
		}
	}
	if len(genCfg) > 0 {
		out["generationConfig"] = genCfg
	}

	toolNameByID := resolveToolNameMap(req.Messages)
	var contents []map[string]any
	appendTurn := func(role string, parts []map[string]any) {
		if len(parts) == 0 {
			return
		}
		if len(contents) > 0 && contents[len(contents)-1]["role"] == role {
			existing := contents[len(contents)-1]["parts"].([]map[string]any)
			contents[len(contents)-1]["parts"] = append(existing, parts...)
			return
		}
		contents = append(contents, map[string]any{"role": role, "parts": parts})
	}

	for _, m := range req.Messages {
		gRole := "user"
		if m.Role == "assistant" {
			gRole = "model"
		}
		var parts []map[string]any
		for _, p := range m.Parts {
			switch p.Type {
			case "text":
				if p.Text != "" {
					parts = append(parts, map[string]any{"text": p.Text})
				}
			case "image":
				if p.DataBase64 != "" {
					mt := p.MediaType
					if mt == "" {
						mt = "image/png"
					}
					parts = append(parts, map[string]any{
						"inlineData": map[string]any{"mimeType": mt, "data": p.DataBase64},
					})
				} else if p.URL != "" {
					mt := p.MediaType
					if mt == "" {
						mt = "image/png"
					}
					parts = append(parts, map[string]any{
						"fileData": map[string]any{"mimeType": mt, "fileUri": p.URL},
					})
				}
			case "document":
				if p.DataBase64 != "" {
					mt := p.MediaType
					if mt == "" {
						mt = "application/pdf"
					}
					parts = append(parts, map[string]any{
						"inlineData": map[string]any{"mimeType": mt, "data": p.DataBase64},
					})
				} else if p.Text != "" {
					parts = append(parts, map[string]any{"text": p.Text})
				}
			case "tool_call":
				parts = append(parts, map[string]any{
					"functionCall": map[string]any{
						"id":   p.ToolCallID,
						"name": p.ToolName,
						"args": jsonStringToMap(p.ArgumentsJSON),
					},
				})
			case "tool_result":
				name := p.ToolName
				if name == "" {
					name = toolNameByID[p.ToolCallID]
				}
				if name == "" {
					name = "tool"
				}
				var respObj map[string]any
				if err := json.Unmarshal([]byte(p.Text), &respObj); err != nil || respObj == nil {
					respObj = map[string]any{"output": p.Text}
				}
				fr := map[string]any{
					"name":     name,
					"response": respObj,
				}
				if p.ToolCallID != "" {
					fr["id"] = p.ToolCallID
				}
				parts = append(parts, map[string]any{"functionResponse": fr})
			}
		}
		appendTurn(gRole, parts)
	}
	out["contents"] = contents

	if len(req.Tools) > 0 {
		decls := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			d := map[string]any{
				"name":        t.Name,
				"description": t.Description,
			}
			if t.Parameters != nil {
				d["parameters"] = stripUnsupportedGeminiSchemaKeys(t.Parameters)
			}
			decls = append(decls, d)
		}
		out["tools"] = []map[string]any{{"functionDeclarations": decls}}
	}
	if req.ToolChoice != nil {
		fcc := map[string]any{}
		switch req.ToolChoice.Mode {
		case "auto":
			fcc["mode"] = "AUTO"
		case "none":
			fcc["mode"] = "NONE"
		case "required":
			fcc["mode"] = "ANY"
		case "specific":
			fcc["mode"] = "ANY"
			fcc["allowedFunctionNames"] = []string{req.ToolChoice.ToolName}
		}
		if len(fcc) > 0 {
			out["toolConfig"] = map[string]any{"functionCallingConfig": fcc}
		}
	}

	return json.Marshal(out)
}

func decodeGeminiResponse(body []byte, requestedModel string) (CanonicalResponse, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return CanonicalResponse{}, err
	}
	res := CanonicalResponse{
		ID:         "gem_" + uuid.NewString()[:12],
		Model:      requestedModel,
		StopReason: "end_turn",
	}
	hasTool := false
	if cands, ok := raw["candidates"].([]any); ok && len(cands) > 0 {
		if cand, ok := cands[0].(map[string]any); ok {
			res.StopReason = mapGeminiFinishReason(strField(cand, "finishReason"))
			if content, ok := cand["content"].(map[string]any); ok {
				if parts, ok := content["parts"].([]any); ok {
					for i, item := range parts {
						pm, ok := item.(map[string]any)
						if !ok {
							continue
						}
						if txt := strField(pm, "text"); txt != "" {
							if isThought, _ := boolValField(pm, "thought"); isThought {
								res.Parts = append(res.Parts, CanonicalPart{Type: "thinking", Thinking: txt})
							} else {
								res.Parts = append(res.Parts, CanonicalPart{Type: "text", Text: txt})
							}
						}
						if fc, ok := pm["functionCall"].(map[string]any); ok {
							hasTool = true
							argsBytes, _ := json.Marshal(fc["args"])
							res.Parts = append(res.Parts, CanonicalPart{
								Type:          "tool_call",
								ToolCallID:    sanitizeToolCallID(strField(fc, "id"), i),
								ToolName:      strField(fc, "name"),
								ArgumentsJSON: ensureJSONObjectString(string(argsBytes)),
							})
						}
					}
				}
			}
		}
	}
	if hasTool {
		res.StopReason = "tool_calls"
	}
	u := ParseNonStreamingUsage(domain.ProtocolGeminiNative, body)
	res.Usage = u.Tokens
	res.UsageKnown = u.Known
	return res, nil
}

func encodeGeminiResponse(res CanonicalResponse) ([]byte, error) {
	parts := make([]map[string]any, 0, len(res.Parts))
	for _, p := range res.Parts {
		switch p.Type {
		case "thinking":
			parts = append(parts, map[string]any{"text": p.Thinking, "thought": true})
		case "text":
			parts = append(parts, map[string]any{"text": p.Text})
		case "tool_call":
			fc := map[string]any{
				"name": p.ToolName,
				"args": jsonStringToMap(p.ArgumentsJSON),
			}
			if p.ToolCallID != "" {
				fc["id"] = p.ToolCallID
			}
			parts = append(parts, map[string]any{"functionCall": fc})
		}
	}
	payload := map[string]any{
		"candidates": []map[string]any{{
			"index":        0,
			"finishReason": toGeminiFinishReason(res.StopReason),
			"content": map[string]any{
				"role":  "model",
				"parts": parts,
			},
		}},
		"usageMetadata": map[string]any{
			"promptTokenCount":        res.Usage.InputTokens,
			"candidatesTokenCount":    res.Usage.OutputTokens,
			"thoughtsTokenCount":      res.Usage.ReasoningTokens,
			"cachedContentTokenCount": res.Usage.CacheReadTokens,
			"totalTokenCount":         res.Usage.InputTokens + res.Usage.OutputTokens + res.Usage.ReasoningTokens,
		},
	}
	return json.Marshal(payload)
}

func mapGeminiFinishReason(r string) string {
	switch strings.ToUpper(r) {
	case "MAX_TOKENS":
		return "max_tokens"
	case "SAFETY", "RECITATION", "BLOCKLIST":
		return "content_filter"
	default:
		return "end_turn"
	}
}

func toGeminiFinishReason(stop string) string {
	switch stop {
	case "max_tokens":
		return "MAX_TOKENS"
	case "content_filter":
		return "SAFETY"
	default:
		return "STOP"
	}
}

func streamParseGemini(body io.Reader, onEvent func(CanonicalStreamEvent) error) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	started := false
	toolIdx := 0
	var finalStop string

	processChunk := func(rawJSON string) error {
		var chunk map[string]any
		if err := json.Unmarshal([]byte(rawJSON), &chunk); err != nil {
			return nil
		}
		if !started {
			started = true
			if err := onEvent(CanonicalStreamEvent{Type: StreamEventMessageStart}); err != nil {
				return err
			}
		}
		if u := parseUsageFromObject(domain.ProtocolGeminiNative, "", chunk); u.Known {
			if err := onEvent(CanonicalStreamEvent{Type: StreamEventUsage, Usage: u.Tokens, UsageKnown: true}); err != nil {
				return err
			}
		}
		cands, _ := chunk["candidates"].([]any)
		if len(cands) == 0 {
			return nil
		}
		cand, _ := cands[0].(map[string]any)
		if content, ok := cand["content"].(map[string]any); ok {
			if parts, ok := content["parts"].([]any); ok {
				for _, item := range parts {
					pm, ok := item.(map[string]any)
					if !ok {
						continue
					}
					if txt := strField(pm, "text"); txt != "" {
						if isThought, _ := boolValField(pm, "thought"); isThought {
							if err := onEvent(CanonicalStreamEvent{Type: StreamEventThinkingDelta, Text: txt}); err != nil {
								return err
							}
						} else {
							if err := onEvent(CanonicalStreamEvent{Type: StreamEventTextDelta, Text: txt}); err != nil {
								return err
							}
						}
					}
					if fc, ok := pm["functionCall"].(map[string]any); ok {
						idx := toolIdx
						toolIdx++
						argsBytes, _ := json.Marshal(fc["args"])
						argsStr := ensureJSONObjectString(string(argsBytes))
						cid := sanitizeToolCallID(strField(fc, "id"), idx)
						if err := onEvent(CanonicalStreamEvent{
							Type:       StreamEventToolCallStart,
							ToolIndex:  idx,
							ToolCallID: cid,
							ToolName:   strField(fc, "name"),
							ArgsDelta:  argsStr,
						}); err != nil {
							return err
						}
						if err := onEvent(CanonicalStreamEvent{Type: StreamEventToolCallEnd, ToolIndex: idx}); err != nil {
							return err
						}
					}
				}
			}
		}
		if fr := strField(cand, "finishReason"); fr != "" {
			finalStop = mapGeminiFinishReason(fr)
		}
		return nil
	}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" || data == "[DONE]" {
				continue
			}
			if err := processChunk(data); err != nil {
				return err
			}
			continue
		}
		clean := strings.TrimSpace(strings.Trim(line, "[],"))
		if strings.HasPrefix(clean, "{") {
			if err := processChunk(clean); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if finalStop == "" {
		if toolIdx > 0 {
			finalStop = "tool_calls"
		} else {
			finalStop = "end_turn"
		}
	} else if toolIdx > 0 {
		finalStop = "tool_calls"
	}
	return onEvent(CanonicalStreamEvent{Type: StreamEventMessageStop, StopReason: finalStop})
}

type geminiStreamEmitter struct {
	w           http.ResponseWriter
	flusher     http.Flusher
	sseMode     bool
	sentHeader  bool
	chunkCount  int
	collector   *StreamCollector
	pendingTC   map[int]*CanonicalPart
	pendingArgs map[int]*strings.Builder
	finished    bool
}

func newGeminiStreamEmitter(w http.ResponseWriter, requestedModel string, sseMode bool) *geminiStreamEmitter {
	f, _ := w.(http.Flusher)
	return &geminiStreamEmitter{
		w:           w,
		flusher:     f,
		sseMode:     sseMode,
		collector:   NewStreamCollector("gem_"+uuid.NewString()[:12], requestedModel),
		pendingTC:   map[int]*CanonicalPart{},
		pendingArgs: map[int]*strings.Builder{},
	}
}

func (e *geminiStreamEmitter) writeChunk(obj map[string]any) error {
	if !e.sentHeader {
		if e.sseMode {
			e.w.Header().Set("Content-Type", "text/event-stream")
			e.w.Header().Set("Cache-Control", "no-cache")
		} else {
			e.w.Header().Set("Content-Type", "application/json")
		}
		e.w.WriteHeader(http.StatusOK)
		e.sentHeader = true
		if !e.sseMode {
			if _, err := fmt.Fprint(e.w, "["); err != nil {
				return err
			}
		}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	if e.sseMode {
		if _, err := fmt.Fprintf(e.w, "data: %s\n\n", b); err != nil {
			return err
		}
	} else {
		if e.chunkCount > 0 {
			if _, err := fmt.Fprint(e.w, ",\n"); err != nil {
				return err
			}
		}
		if _, err := e.w.Write(b); err != nil {
			return err
		}
	}
	e.chunkCount++
	if e.flusher != nil {
		e.flusher.Flush()
	}
	return nil
}

func (e *geminiStreamEmitter) flushToolCall(idx int) error {
	tc, ok := e.pendingTC[idx]
	if !ok {
		return nil
	}
	delete(e.pendingTC, idx)
	argsJSON := tc.ArgumentsJSON
	if b := e.pendingArgs[idx]; b != nil {
		argsJSON = b.String()
	}
	delete(e.pendingArgs, idx)
	return e.writeChunk(map[string]any{
		"candidates": []map[string]any{{
			"index": 0,
			"content": map[string]any{
				"role": "model",
				"parts": []map[string]any{{
					"functionCall": map[string]any{
						"id":   tc.ToolCallID,
						"name": tc.ToolName,
						"args": jsonStringToMap(argsJSON),
					},
				}},
			},
		}},
	})
}

func (e *geminiStreamEmitter) Emit(ev CanonicalStreamEvent) error {
	if err := e.collector.Observe(ev); err != nil {
		return err
	}
	switch ev.Type {
	case StreamEventThinkingDelta:
		return e.writeChunk(map[string]any{
			"candidates": []map[string]any{{
				"index": 0,
				"content": map[string]any{
					"role":  "model",
					"parts": []map[string]any{{"text": ev.Text, "thought": true}},
				},
			}},
		})
	case StreamEventTextDelta:
		return e.writeChunk(map[string]any{
			"candidates": []map[string]any{{
				"index": 0,
				"content": map[string]any{
					"role":  "model",
					"parts": []map[string]any{{"text": ev.Text}},
				},
			}},
		})
	case StreamEventToolCallStart:
		e.pendingTC[ev.ToolIndex] = &CanonicalPart{
			Type:       "tool_call",
			ToolCallID: sanitizeToolCallID(ev.ToolCallID, ev.ToolIndex),
			ToolName:   ev.ToolName,
		}
		b := &strings.Builder{}
		if ev.ArgsDelta != "" {
			if err := writeLimitedString(b, ev.ArgsDelta); err != nil {
				return err
			}
		}
		e.pendingArgs[ev.ToolIndex] = b
	case StreamEventToolCallArgsDelta:
		if _, ok := e.pendingTC[ev.ToolIndex]; ok {
			b := e.pendingArgs[ev.ToolIndex]
			if b == nil {
				b = &strings.Builder{}
				e.pendingArgs[ev.ToolIndex] = b
			}
			if err := writeLimitedString(b, ev.ArgsDelta); err != nil {
				return err
			}
		}
	case StreamEventToolCallEnd:
		return e.flushToolCall(ev.ToolIndex)
	case StreamEventMessageStop:
		if e.finished {
			return nil
		}
		e.finished = true
		for idx := range e.pendingTC {
			if err := e.flushToolCall(idx); err != nil {
				return err
			}
		}
		res := e.collector.Result()
		if err := e.writeChunk(map[string]any{
			"candidates": []map[string]any{{
				"index":        0,
				"finishReason": toGeminiFinishReason(res.StopReason),
				"content":      map[string]any{"role": "model", "parts": []any{}},
			}},
			"usageMetadata": map[string]any{
				"promptTokenCount":        res.Usage.InputTokens,
				"candidatesTokenCount":    res.Usage.OutputTokens,
				"thoughtsTokenCount":      res.Usage.ReasoningTokens,
				"cachedContentTokenCount": res.Usage.CacheReadTokens,
				"totalTokenCount":         res.Usage.InputTokens + res.Usage.OutputTokens + res.Usage.ReasoningTokens,
			},
		}); err != nil {
			return err
		}
		if !e.sseMode && e.sentHeader {
			_, _ = fmt.Fprint(e.w, "]")
			if e.flusher != nil {
				e.flusher.Flush()
			}
		}
	}
	return nil
}

func (e *geminiStreamEmitter) EmitStreamError(message string) error {
	if e.finished {
		return nil
	}
	e.finished = true
	errObj := map[string]any{
		"error": map[string]any{
			"code":    http.StatusBadGateway,
			"message": message,
			"status":  "UNAVAILABLE",
		},
	}
	if !e.sentHeader && !e.sseMode {
		e.w.Header().Set("Content-Type", "application/json")
		e.w.WriteHeader(http.StatusOK)
		e.sentHeader = true
		b, err := json.Marshal(errObj)
		if err != nil {
			return err
		}
		_, err = e.w.Write(b)
		return err
	}
	if err := e.writeChunk(errObj); err != nil {
		return err
	}
	if !e.sseMode && e.sentHeader {
		_, _ = fmt.Fprint(e.w, "]")
		if e.flusher != nil {
			e.flusher.Flush()
		}
	}
	return nil
}

func (e *geminiStreamEmitter) Finish() (CanonicalResponse, error) {
	if !e.finished {
		_ = e.Emit(CanonicalStreamEvent{Type: StreamEventMessageStop})
	}
	return e.collector.Result(), nil
}
