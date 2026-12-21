package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

// maxSSEAccumulatorBytes bounds the incomplete line/JSON object retained while
// scanning an upstream stream for usage.
const maxSSEAccumulatorBytes = maxCapturedBodyBytes

var errSSEAccumulatorLimit = errors.New("upstream stream frame exceeded maximum size")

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
	rawBuf       bytes.Buffer
	streamMode   string // "", "sse", "raw"
	result       UsageResult
	err          error
	// Incremental Gemini raw-object scanner state.
	rawInObject bool
	rawScanPos  int
	rawDepth    int
	rawInString bool
	rawEscaped  bool
}

func NewSSEUsageAccumulator(protocol string) *SSEUsageAccumulator {
	return &SSEUsageAccumulator{protocol: protocol}
}

// Err returns the first stream-limit error observed while accumulating usage.
func (a *SSEUsageAccumulator) Err() error {
	return a.err
}

func (a *SSEUsageAccumulator) Write(chunk []byte) {
	if a.err != nil {
		return
	}
	if a.protocol == domain.ProtocolGeminiNative && a.streamMode != "sse" {
		a.writeGeminiChunk(chunk)
		return
	}
	a.writeLines(chunk)
}

func (a *SSEUsageAccumulator) writeLines(chunk []byte) {
	a.lineBuf.Write(chunk)
	if a.lineBuf.Len() > maxSSEAccumulatorBytes {
		a.err = errSSEAccumulatorLimit
		a.lineBuf.Reset()
		return
	}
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

func (a *SSEUsageAccumulator) writeGeminiChunk(chunk []byte) {
	a.rawBuf.Write(chunk)
	if a.rawBuf.Len() > maxSSEAccumulatorBytes {
		a.err = errSSEAccumulatorLimit
		a.rawBuf.Reset()
		return
	}
	trimmed := bytes.TrimSpace(a.rawBuf.Bytes())
	if len(trimmed) == 0 {
		return
	}

	if a.streamMode == "" {
		first := trimmed[0]
		if first == '{' || first == '[' {
			a.streamMode = "raw"
		} else {
			// SSE responses begin with data:/event:/comment lines. Wait for enough
			// bytes to distinguish a partial prefix from JSON data.
			prefix := string(trimmed)
			if len(prefix) < 5 && (strings.HasPrefix("data:", prefix) ||
				strings.HasPrefix("event:", prefix) || strings.HasPrefix(":", prefix)) {
				return
			}
			a.streamMode = "sse"
			pending := append([]byte(nil), a.rawBuf.Bytes()...)
			a.rawBuf.Reset()
			a.writeLines(pending)
			return
		}
	}

	if a.streamMode == "raw" {
		a.processGeminiRaw()
	}
}

// processGeminiRaw extracts complete JSON objects from a Gemini stream that is
// delivered as a JSON array or concatenated objects, independent of chunk
// boundaries, commas, brackets, or newlines.
func (a *SSEUsageAccumulator) processGeminiRaw() {
	for {
		data := a.rawBuf.Bytes()
		if !a.rawInObject {
			i := 0
			for i < len(data) {
				c := data[i]
				if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ',' || c == '[' || c == ']' {
					i++
					continue
				}
				break
			}
			if i >= len(data) {
				a.rawBuf.Reset()
				return
			}
			if data[i] != '{' {
				// Drop non-object noise until the next object starts.
				next := bytes.IndexByte(data[i:], '{')
				if next < 0 {
					a.rawBuf.Reset()
					return
				}
				i += next
			}
			if i > 0 {
				a.rawBuf.Next(i)
				data = a.rawBuf.Bytes()
			}
			// data[0] == '{'; begin incremental object scan.
			a.rawInObject = true
			a.rawScanPos = 1
			a.rawDepth = 1
			a.rawInString = false
			a.rawEscaped = false
		}
		end := -1
		for j := a.rawScanPos; j < len(data); j++ {
			c := data[j]
			if a.rawInString {
				if a.rawEscaped {
					a.rawEscaped = false
				} else if c == '\\' {
					a.rawEscaped = true
				} else if c == '"' {
					a.rawInString = false
				}
				continue
			}
			switch c {
			case '"':
				a.rawInString = true
			case '{':
				a.rawDepth++
			case '}':
				a.rawDepth--
				if a.rawDepth == 0 {
					end = j
				}
			}
			if end >= 0 {
				break
			}
		}
		if end < 0 {
			// Keep the incomplete object for the next chunk without rescanning
			// the bytes already inspected.
			a.rawScanPos = len(data)
			return
		}
		objBytes := append([]byte(nil), data[:end+1]...)
		var obj map[string]any
		if err := json.Unmarshal(objBytes, &obj); err == nil {
			if parsed := parseUsageFromObject(a.protocol, "", obj); parsed.Known {
				a.result = parsed
			}
		}
		a.rawBuf.Next(end + 1)
		a.rawInObject = false
		a.rawScanPos = 0
		a.rawDepth = 0
		a.rawInString = false
		a.rawEscaped = false
	}
}

func (a *SSEUsageAccumulator) Finish() UsageResult {
	if a.protocol == domain.ProtocolGeminiNative && a.streamMode == "raw" {
		a.processGeminiRaw()
		return a.result
	}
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
		// message_start carries input tokens but only placeholder output tokens.
		// Usage is final only once a message_delta/message_stop usage event
		// arrives (or an output token count is present).
		eventType := a.currentEvent
		if t := strField(obj, "type"); t != "" {
			eventType = t
		}
		if parsed.Tokens.OutputTokens > 0 || eventType == "message_delta" || eventType == "message_stop" {
			a.result.Known = true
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
		// OpenAI prompt_tokens includes cached input tokens and completion_tokens
		// includes reasoning tokens. Split them into disjoint fields so totals and
		// cost calculations count every token exactly once.
		cached = min(cached, inTok)
		reasoning = min(reasoning, outTok)
		return UsageResult{
			Known: true,
			Tokens: domain.UsageTokens{
				InputTokens:     max(int64(0), inTok-cached),
				OutputTokens:    max(int64(0), outTok-reasoning),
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
		cached = min(cached, inTok)
		reasoning = min(reasoning, outTok)
		return UsageResult{
			Known: true,
			Tokens: domain.UsageTokens{
				InputTokens:     max(int64(0), inTok-cached),
				OutputTokens:    max(int64(0), outTok-reasoning),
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
