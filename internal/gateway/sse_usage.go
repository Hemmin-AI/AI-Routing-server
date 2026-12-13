package gateway

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

type UsageResult struct {
	Tokens domain.UsageTokens
	Known  bool
}

// ParseNonStreamingUsage extracts token counts from a complete non-streaming provider response.
func ParseNonStreamingUsage(protocol string, body []byte) UsageResult {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return UsageResult{}
	}
	return parseUsageFromObject(protocol, "", raw)
}

// SSEUsageAccumulator extracts token usage incrementally from SSE or NDJSON/JSON-array streams.
type SSEUsageAccumulator struct {
	protocol     string
	currentEvent string
	lineBuf      bytes.Buffer
	result       UsageResult
}

func NewSSEUsageAccumulator(protocol string) *SSEUsageAccumulator {
	return &SSEUsageAccumulator{protocol: protocol}
}

func (a *SSEUsageAccumulator) Write(chunk []byte) {
	a.lineBuf.Write(chunk)
	for {
		b := a.lineBuf.Bytes()
		idx := bytes.IndexByte(b, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimRight(string(b[:idx]), "\r")
		a.lineBuf.Next(idx + 1)
		a.processLine(line)
	}
}

func (a *SSEUsageAccumulator) Finish() UsageResult {
	if a.lineBuf.Len() > 0 {
		a.processLine(strings.TrimRight(a.lineBuf.String(), "\r"))
		a.lineBuf.Reset()
	}
	return a.result
}

func (a *SSEUsageAccumulator) processLine(line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		a.currentEvent = ""
		return
	}
	if strings.HasPrefix(trimmed, "event:") {
		a.currentEvent = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
		return
	}

	var jsonStr string
	if strings.HasPrefix(trimmed, "data:") {
		jsonStr = strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
		if jsonStr == "" || jsonStr == "[DONE]" {
			return
		}
	} else if a.protocol == domain.ProtocolGeminiNative {
		// Gemini non-SSE streaming may emit raw JSON objects inside an array or NDJSON lines.
		clean := strings.Trim(trimmed, "[],")
		clean = strings.TrimSpace(clean)
		if !strings.HasPrefix(clean, "{") {
			return
		}
		jsonStr = clean
	} else {
		return
	}

	var obj map[string]any
	if err := json.Unmarshal([]byte(jsonStr), &obj); err != nil {
		return
	}
	parsed := parseUsageFromObject(a.protocol, a.currentEvent, obj)
	if !parsed.Known {
		return
	}

	if a.protocol == domain.ProtocolAnthropicMessages {
		a.result.Known = true
		if parsed.Tokens.InputTokens > 0 {
			a.result.Tokens.InputTokens = parsed.Tokens.InputTokens
		}
		if parsed.Tokens.CacheReadTokens > 0 {
			a.result.Tokens.CacheReadTokens = parsed.Tokens.CacheReadTokens
		}
		if parsed.Tokens.CacheWriteTokens > 0 {
			a.result.Tokens.CacheWriteTokens = parsed.Tokens.CacheWriteTokens
		}
		if parsed.Tokens.OutputTokens > 0 {
			a.result.Tokens.OutputTokens = parsed.Tokens.OutputTokens
		}
		return
	}

	a.result = parsed
}

func parseUsageFromObject(protocol, eventName string, obj map[string]any) UsageResult {
	switch protocol {
	case domain.ProtocolOpenAIChat:
		u, ok := obj["usage"].(map[string]any)
		if !ok || len(u) == 0 {
			return UsageResult{}
		}
		inTok := int64Field(u, "prompt_tokens")
		outTok := int64Field(u, "completion_tokens")
		totTok := int64Field(u, "total_tokens")
		var cached, reasoning int64
		if det, ok := u["prompt_tokens_details"].(map[string]any); ok {
			cached = int64Field(det, "cached_tokens")
		}
		if det, ok := u["completion_tokens_details"].(map[string]any); ok {
			reasoning = int64Field(det, "reasoning_tokens")
		}
		return UsageResult{
			Known: true,
			Tokens: domain.UsageTokens{
				InputTokens:     inTok,
				OutputTokens:    outTok,
				CacheReadTokens: cached,
				ReasoningTokens: reasoning,
				TotalTokens:     totTok,
			},
		}

	case domain.ProtocolOpenAIResponses:
		u, ok := obj["usage"].(map[string]any)
		if !ok {
			if respObj, okResp := obj["response"].(map[string]any); okResp {
				u, ok = respObj["usage"].(map[string]any)
			}
		}
		if !ok || len(u) == 0 {
			return UsageResult{}
		}
		inTok := int64Field(u, "input_tokens")
		outTok := int64Field(u, "output_tokens")
		totTok := int64Field(u, "total_tokens")
		var cached, reasoning int64
		if det, ok := u["input_tokens_details"].(map[string]any); ok {
			cached = int64Field(det, "cached_tokens")
		}
		if det, ok := u["output_tokens_details"].(map[string]any); ok {
			reasoning = int64Field(det, "reasoning_tokens")
		}
		return UsageResult{
			Known: true,
			Tokens: domain.UsageTokens{
				InputTokens:     inTok,
				OutputTokens:    outTok,
				CacheReadTokens: cached,
				ReasoningTokens: reasoning,
				TotalTokens:     totTok,
			},
		}

	case domain.ProtocolAnthropicMessages:
		u, hasDirect := obj["usage"].(map[string]any)
		if !hasDirect {
			if msgObj, okMsg := obj["message"].(map[string]any); okMsg {
				u, hasDirect = msgObj["usage"].(map[string]any)
			}
		}
		if !hasDirect || len(u) == 0 {
			return UsageResult{}
		}
		_ = eventName
		return UsageResult{
			Known: true,
			Tokens: domain.UsageTokens{
				InputTokens:      int64Field(u, "input_tokens"),
				OutputTokens:     int64Field(u, "output_tokens"),
				CacheReadTokens:  int64Field(u, "cache_read_input_tokens"),
				CacheWriteTokens: int64Field(u, "cache_creation_input_tokens"),
			},
		}

	case domain.ProtocolGeminiNative:
		um, ok := obj["usageMetadata"].(map[string]any)
		if !ok || len(um) == 0 {
			return UsageResult{}
		}
		return UsageResult{
			Known: true,
			Tokens: domain.UsageTokens{
				InputTokens:     int64Field(um, "promptTokenCount"),
				OutputTokens:    int64Field(um, "candidatesTokenCount"),
				ReasoningTokens: int64Field(um, "thoughtsTokenCount"),
				CacheReadTokens: int64Field(um, "cachedContentTokenCount"),
				TotalTokens:     int64Field(um, "totalTokenCount"),
			},
		}

	case domain.ProtocolOpenAIEmbeddings:
		u, ok := obj["usage"].(map[string]any)
		if !ok || len(u) == 0 {
			return UsageResult{}
		}
		tok := int64Field(u, "prompt_tokens")
		if tok == 0 {
			tok = int64Field(u, "total_tokens")
		}
		return UsageResult{
			Known: true,
			Tokens: domain.UsageTokens{
				EmbeddingTokens: tok,
				TotalTokens:     tok,
			},
		}

	case domain.ProtocolGeminiEmbeddings:
		if um, ok := obj["usageMetadata"].(map[string]any); ok && len(um) > 0 {
			tok := int64Field(um, "promptTokenCount")
			if tok == 0 {
				tok = int64Field(um, "totalTokenCount")
			}
			return UsageResult{
				Known: true,
				Tokens: domain.UsageTokens{
					EmbeddingTokens: tok,
					TotalTokens:     tok,
				},
			}
		}
		return UsageResult{Known: false}

	default:
		return UsageResult{}
	}
}

func int64Field(m map[string]any, key string) int64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case json.Number:
		n, _ := x.Int64()
		return n
	default:
		return 0
	}
}
