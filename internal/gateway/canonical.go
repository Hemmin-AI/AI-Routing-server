package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

const (
	// maxStreamAccumulatedBytes bounds the total text/thinking/tool-argument
	// payload buffered for a single cross-protocol stream.
	maxStreamAccumulatedBytes = maxCapturedBodyBytes
	// maxStreamEvents bounds the number of SSE events processed per stream.
	maxStreamEvents = 1_000_000
)

// ErrStreamLimitExceeded is returned when an upstream stream exceeds the
// configured buffering limits.
var ErrStreamLimitExceeded = errors.New("upstream stream exceeded maximum buffered size")

func writeLimitedString(b *strings.Builder, s string) error {
	if b.Len()+len(s) > maxStreamAccumulatedBytes {
		return ErrStreamLimitExceeded
	}
	b.WriteString(s)
	return nil
}

func IsGenerationProtocol(p string) bool {
	switch p {
	case domain.ProtocolOpenAIChat,
		domain.ProtocolOpenAIResponses,
		domain.ProtocolAnthropicMessages,
		domain.ProtocolGeminiNative:
		return true
	default:
		return false
	}
}

func IsEmbeddingProtocol(p string) bool {
	switch p {
	case domain.ProtocolOpenAIEmbeddings, domain.ProtocolGeminiEmbeddings:
		return true
	default:
		return false
	}
}

type UnsupportedFeature struct {
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

type UnsupportedFeatureError struct {
	Features []UnsupportedFeature
}

func (e *UnsupportedFeatureError) Error() string {
	names := make([]string, 0, len(e.Features))
	for _, f := range e.Features {
		if f.Detail != "" {
			names = append(names, fmt.Sprintf("%s (%s)", f.Name, f.Detail))
		} else {
			names = append(names, f.Name)
		}
	}
	return "unsupported feature(s) for target model: " + strings.Join(names, ", ")
}

type CanonicalPart struct {
	Type          string `json:"type"` // text | thinking | image | document | tool_call | tool_result
	Text          string `json:"text,omitempty"`
	Thinking      string `json:"thinking,omitempty"`
	Signature     string `json:"signature,omitempty"`
	MediaType     string `json:"media_type,omitempty"`
	DataBase64    string `json:"data_base64,omitempty"`
	URL           string `json:"url,omitempty"`
	Filename      string `json:"filename,omitempty"`
	ToolCallID    string `json:"tool_call_id,omitempty"`
	ToolName      string `json:"tool_name,omitempty"`
	ArgumentsJSON string `json:"arguments_json,omitempty"`
	IsError       bool   `json:"is_error,omitempty"`
}

type CanonicalMessage struct {
	Role  string          `json:"role"` // user | assistant | tool
	Parts []CanonicalPart `json:"parts"`
}

type CanonicalTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type CanonicalToolChoice struct {
	Mode     string `json:"mode"` // auto | none | required | specific
	ToolName string `json:"tool_name,omitempty"`
}

type CanonicalReasoning struct {
	Effort       string `json:"effort,omitempty"` // low | medium | high
	BudgetTokens int64  `json:"budget_tokens,omitempty"`
}

type CanonicalRespFormat struct {
	Type       string         `json:"type"` // text | json_object | json_schema
	SchemaName string         `json:"schema_name,omitempty"`
	Schema     map[string]any `json:"schema,omitempty"`
}

type CanonicalRequest struct {
	RequestedModel      string               `json:"requested_model"`
	UpstreamModel       string               `json:"upstream_model"`
	Stream              bool                 `json:"stream"`
	SystemPrompts       []string             `json:"system_prompts,omitempty"`
	Messages            []CanonicalMessage   `json:"messages"`
	Tools               []CanonicalTool      `json:"tools,omitempty"`
	ToolChoice          *CanonicalToolChoice `json:"tool_choice,omitempty"`
	ParallelToolCalls   *bool                `json:"parallel_tool_calls,omitempty"`
	MaxTokens           *int64               `json:"max_tokens,omitempty"`
	Temperature         *float64             `json:"temperature,omitempty"`
	TopP                *float64             `json:"top_p,omitempty"`
	StopSequences       []string             `json:"stop_sequences,omitempty"`
	CandidateCount      int                  `json:"candidate_count,omitempty"`
	Reasoning           *CanonicalReasoning  `json:"reasoning,omitempty"`
	ResponseFormat      *CanonicalRespFormat `json:"response_format,omitempty"`
	PreviousResponseID  string               `json:"previous_response_id,omitempty"`
	StoreState          bool                 `json:"store_state,omitempty"`
	UnsupportedFeatures []UnsupportedFeature `json:"unsupported_features,omitempty"`
}

type CanonicalResponse struct {
	ID         string             `json:"id"`
	Model      string             `json:"model"`
	Parts      []CanonicalPart    `json:"parts"`
	StopReason string             `json:"stop_reason"` // end_turn | tool_calls | max_tokens | content_filter
	Usage      domain.UsageTokens `json:"usage"`
	UsageKnown bool               `json:"usage_known"`
}

type CanonicalStreamEventType string

const (
	StreamEventMessageStart      CanonicalStreamEventType = "message_start"
	StreamEventThinkingDelta     CanonicalStreamEventType = "thinking_delta"
	StreamEventTextDelta         CanonicalStreamEventType = "text_delta"
	StreamEventToolCallStart     CanonicalStreamEventType = "tool_call_start"
	StreamEventToolCallArgsDelta CanonicalStreamEventType = "tool_call_args_delta"
	StreamEventToolCallEnd       CanonicalStreamEventType = "tool_call_end"
	StreamEventUsage             CanonicalStreamEventType = "usage"
	StreamEventMessageStop       CanonicalStreamEventType = "message_stop"
)

type CanonicalStreamEvent struct {
	Type       CanonicalStreamEventType
	ResponseID string
	Model      string
	Text       string
	ToolIndex  int
	ToolCallID string
	ToolName   string
	ArgsDelta  string
	StopReason string
	Usage      domain.UsageTokens
	UsageKnown bool
}

type CanonicalEmbeddingRequest struct {
	RequestedModel      string
	UpstreamModel       string
	Inputs              []string
	Dimensions          *int
	IsBatch             bool
	UnsupportedFeatures []UnsupportedFeature
}

type CanonicalEmbeddingResponse struct {
	Model      string
	Vectors    [][]float64
	Usage      domain.UsageTokens
	UsageKnown bool
}

type StreamEmitter interface {
	Emit(ev CanonicalStreamEvent) error
	Finish() (CanonicalResponse, error)
}

// StreamErrorEmitter is implemented by protocol stream emitters that can
// report an upstream/parsing failure to the client instead of a normal
// completion event.
type StreamErrorEmitter interface {
	EmitStreamError(message string) error
}

// UpstreamStreamError reports a structured upstream stream failure event
// (for example OpenAI Responses response.failed or error events).
type UpstreamStreamError struct {
	Protocol string
	Event    string
	Message  string
}

func (e *UpstreamStreamError) Error() string {
	msg := strings.TrimSpace(e.Message)
	if msg == "" {
		msg = "upstream stream failed"
	}
	if e.Event != "" {
		return fmt.Sprintf("%s stream error (%s): %s", e.Protocol, e.Event, msg)
	}
	return fmt.Sprintf("%s stream error: %s", e.Protocol, msg)
}

// StreamDecodeError reports malformed stream data while parsing an upstream stream.
type StreamDecodeError struct {
	Protocol string
	Err      error
}

func (e *StreamDecodeError) Error() string {
	return fmt.Sprintf("%s stream parse error: %v", e.Protocol, e.Err)
}

func (e *StreamDecodeError) Unwrap() error { return e.Err }

// ApplyUnsupportedFeaturePolicy checks collected and egress-specific unsupported features
// and either rejects with UnsupportedFeatureError ("error") or strips them ("strip").
func ApplyUnsupportedFeaturePolicy(req *CanonicalRequest, egressProtocol, policy string) error {
	extra := make([]UnsupportedFeature, 0, len(req.UnsupportedFeatures))
	extra = append(extra, req.UnsupportedFeatures...)

	if req.CandidateCount > 1 && (egressProtocol == domain.ProtocolAnthropicMessages || egressProtocol == domain.ProtocolGeminiNative) {
		detail := "n > 1 not supported by Anthropic Messages"
		if egressProtocol == domain.ProtocolGeminiNative {
			detail = "n > 1 cannot be preserved across Gemini streaming/non-streaming responses"
		}
		extra = append(extra, UnsupportedFeature{Name: "multiple_candidates", Detail: detail})
	}

	if egressProtocol == domain.ProtocolGeminiNative {
		for _, m := range req.Messages {
			for _, p := range m.Parts {
				if p.Type == "image" && p.DataBase64 == "" && p.URL != "" &&
					!strings.HasPrefix(p.URL, "gs://") &&
					!strings.HasPrefix(p.URL, "https://generativelanguage.googleapis.com") {
					extra = append(extra, UnsupportedFeature{Name: "external_image_url", Detail: "Gemini requires inline base64 or Gemini File URI"})
				}
			}
		}
	}

	if len(extra) == 0 {
		return nil
	}
	if policy != domain.UnsupportedPolicyStrip {
		return &UnsupportedFeatureError{Features: extra}
	}

	// Strip mode: clear non-portable options/parts cleanly.
	req.UnsupportedFeatures = nil
	if req.CandidateCount > 1 && (egressProtocol == domain.ProtocolAnthropicMessages || egressProtocol == domain.ProtocolGeminiNative) {
		req.CandidateCount = 1
	}
	if egressProtocol == domain.ProtocolGeminiNative {
		for i := range req.Messages {
			kept := req.Messages[i].Parts[:0]
			for _, p := range req.Messages[i].Parts {
				if p.Type == "image" && p.DataBase64 == "" && p.URL != "" &&
					!strings.HasPrefix(p.URL, "gs://") &&
					!strings.HasPrefix(p.URL, "https://generativelanguage.googleapis.com") {
					continue
				}
				kept = append(kept, p)
			}
			req.Messages[i].Parts = kept
		}
	}
	return nil
}

// EstimateTokens computes a deterministic token estimate for cross-protocol count_tokens / :countTokens endpoints.
func EstimateTokens(req *CanonicalRequest) int64 {
	var total int64
	countText := func(s string) int64 {
		if s == "" {
			return 0
		}
		var asciiCount, nonASCIICount int64
		for _, r := range s {
			if r < utf8.RuneSelf {
				asciiCount++
			} else {
				nonASCIICount++
			}
		}
		tok := (asciiCount+3)/4 + (nonASCIICount*2+2)/3
		if tok == 0 {
			tok = 1
		}
		return tok
	}

	for _, sys := range req.SystemPrompts {
		total += countText(sys) + 4
	}
	for _, m := range req.Messages {
		total += 4
		for _, p := range m.Parts {
			switch p.Type {
			case "text":
				total += countText(p.Text)
			case "thinking":
				total += countText(p.Thinking)
			case "image":
				total += 256
			case "document":
				if p.Text != "" {
					total += countText(p.Text)
				} else {
					total += max(int64(256), int64(len(p.DataBase64)/6))
				}
			case "tool_call":
				total += countText(p.ToolName) + countText(p.ArgumentsJSON) + 8
			case "tool_result":
				total += countText(p.Text) + 6
			}
		}
	}
	for _, tool := range req.Tools {
		raw, _ := json.Marshal(tool)
		total += countText(string(raw)) + 8
	}
	if total <= 0 {
		return 1
	}
	return total
}

func sanitizeToolCallID(id string, idx int) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Sprintf("call_%d_%s", idx, uuid.NewString()[:8])
	}
	var b strings.Builder
	b.Grow(len(id))
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return fmt.Sprintf("call_%d", idx)
	}
	return out
}

func parseDataURI(uri string) (mediaType, base64Data string, ok bool) {
	if !strings.HasPrefix(uri, "data:") {
		return "", "", false
	}
	rest := strings.TrimPrefix(uri, "data:")
	commaIdx := strings.IndexByte(rest, ',')
	if commaIdx <= 0 {
		return "", "", false
	}
	meta := rest[:commaIdx]
	data := rest[commaIdx+1:]
	if !strings.Contains(strings.ToLower(meta), ";base64") {
		return "", "", false
	}
	mt := strings.Split(meta, ";")[0]
	if mt == "" {
		mt = "application/octet-stream"
	}
	return mt, data, true
}

func stripUnsupportedGeminiSchemaKeys(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if k == "$schema" || k == "additionalProperties" {
				continue
			}
			out[k] = stripUnsupportedGeminiSchemaKeys(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = stripUnsupportedGeminiSchemaKeys(x[i])
		}
		return out
	default:
		return v
	}
}

func resolveToolNameMap(messages []CanonicalMessage) map[string]string {
	m := map[string]string{}
	for _, msg := range messages {
		for _, p := range msg.Parts {
			if p.Type == "tool_call" && p.ToolCallID != "" && p.ToolName != "" {
				m[p.ToolCallID] = p.ToolName
			}
		}
	}
	return m
}

// validateReasoningEffortForTarget normalizes a requested reasoning effort and
// checks it against the upstream model's recorded supported levels. When the
// model has no recorded capability list the request is passed through as-is
// (lowercased for protocol consistency).
func validateReasoningEffortForTarget(requested string, upstream domain.UpstreamModel) (string, error) {
	eff := strings.ToLower(strings.TrimSpace(requested))
	if eff == "" {
		return "", nil
	}
	if len(upstream.SupportedReasoningEfforts) == 0 {
		return eff, nil
	}
	allowed := make([]string, 0, len(upstream.SupportedReasoningEfforts))
	for _, raw := range upstream.SupportedReasoningEfforts {
		val := strings.ToLower(strings.TrimSpace(raw))
		if val == "" {
			continue
		}
		if val == eff {
			return eff, nil
		}
		allowed = append(allowed, val)
	}
	if len(allowed) == 0 {
		return eff, nil
	}
	allowed = domain.SortReasoningEfforts(allowed)
	return "", fmt.Errorf("reasoning_effort %q is not supported by model %q (supported: %s)", eff, upstream.UpstreamModelID, strings.Join(allowed, ", "))
}

// normalizePassthroughReasoningEffort validates and normalizes reasoning effort
// fields in same-protocol passthrough bodies.
func normalizePassthroughReasoningEffort(protocol string, raw map[string]any, upstream domain.UpstreamModel) error {
	switch protocol {
	case domain.ProtocolOpenAIChat:
		requested, ok := raw["reasoning_effort"].(string)
		if !ok || strings.TrimSpace(requested) == "" {
			return nil
		}
		eff, err := validateReasoningEffortForTarget(requested, upstream)
		if err != nil {
			return err
		}
		raw["reasoning_effort"] = eff
	case domain.ProtocolOpenAIResponses:
		reasoning, ok := raw["reasoning"].(map[string]any)
		if !ok {
			return nil
		}
		requested, ok := reasoning["effort"].(string)
		if !ok || strings.TrimSpace(requested) == "" {
			return nil
		}
		eff, err := validateReasoningEffortForTarget(requested, upstream)
		if err != nil {
			return err
		}
		reasoning["effort"] = eff
	}
	return nil
}

func reasoningEffortToBudget(r *CanonicalReasoning) int64 {
	if r == nil {
		return 0
	}
	if r.BudgetTokens > 0 {
		return r.BudgetTokens
	}
	switch strings.ToLower(strings.TrimSpace(r.Effort)) {
	case "none":
		return 0
	case "minimal":
		return 1024
	case "low":
		return 2048
	case "medium":
		return 8192
	case "high":
		return 16384
	case "xhigh":
		return 24576
	case "max":
		return 32768
	default:
		return 0
	}
}

func reasoningBudgetToEffort(r *CanonicalReasoning) string {
	if r == nil {
		return ""
	}
	if r.Effort != "" {
		return strings.ToLower(strings.TrimSpace(r.Effort))
	}
	switch {
	case r.BudgetTokens <= 0:
		return ""
	case r.BudgetTokens <= 4096:
		return "low"
	case r.BudgetTokens <= 12288:
		return "medium"
	default:
		return "high"
	}
}

func ensureJSONObjectString(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "{}"
	}
	var tmp any
	if err := json.Unmarshal([]byte(trimmed), &tmp); err == nil {
		return trimmed
	}
	b, _ := json.Marshal(map[string]any{"raw": trimmed})
	return string(b)
}

func jsonStringToMap(raw string) map[string]any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(trimmed), &m); err == nil && m != nil {
		return m
	}
	return map[string]any{"input": trimmed}
}

func float64Field(m map[string]any, key string) (float64, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func int64PtrField(m map[string]any, key string) *int64 {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	n := int64Field(m, key)
	return &n
}

func strField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func boolValField(m map[string]any, key string) (bool, bool) {
	v, ok := m[key].(bool)
	return v, ok
}

// StreamCollector accumulates canonical stream events into a complete CanonicalResponse
// for response_states storage and conversation body logging.
type StreamCollector struct {
	respID     string
	model      string
	thinking   strings.Builder
	text       strings.Builder
	toolOrder  []int
	tools      map[int]*CanonicalPart
	toolArgs   map[int]*strings.Builder
	stopReason string
	usage      domain.UsageTokens
	usageKnown bool
	eventCount int
	totalBytes int
	limitErr   error
}

func NewStreamCollector(respID, model string) *StreamCollector {
	return &StreamCollector{
		respID:   respID,
		model:    model,
		tools:    map[int]*CanonicalPart{},
		toolArgs: map[int]*strings.Builder{},
	}
}

func (c *StreamCollector) observeLimit(n int) error {
	if c.limitErr != nil {
		return c.limitErr
	}
	if c.totalBytes+n > maxStreamAccumulatedBytes {
		c.limitErr = ErrStreamLimitExceeded
		return c.limitErr
	}
	c.totalBytes += n
	return nil
}

func (c *StreamCollector) toolArgBuilder(idx int) *strings.Builder {
	b, ok := c.toolArgs[idx]
	if !ok {
		b = &strings.Builder{}
		c.toolArgs[idx] = b
	}
	return b
}

func (c *StreamCollector) Observe(ev CanonicalStreamEvent) error {
	if c.limitErr != nil {
		return c.limitErr
	}
	c.eventCount++
	if c.eventCount > maxStreamEvents {
		c.limitErr = ErrStreamLimitExceeded
		return c.limitErr
	}
	switch ev.Type {
	case StreamEventMessageStart:
		if ev.ResponseID != "" && c.respID == "" {
			c.respID = ev.ResponseID
		}
		if ev.Model != "" && c.model == "" {
			c.model = ev.Model
		}
		if ev.UsageKnown {
			c.mergeUsage(ev.Usage)
		} else if ev.Usage != (domain.UsageTokens{}) {
			// Partial usage (e.g. Anthropic message_start input counts) is kept
			// without marking usage as final/known.
			c.mergeUsageCounts(ev.Usage)
		}
	case StreamEventThinkingDelta:
		if err := c.observeLimit(len(ev.Text)); err != nil {
			return err
		}
		c.thinking.WriteString(ev.Text)
	case StreamEventTextDelta:
		if err := c.observeLimit(len(ev.Text)); err != nil {
			return err
		}
		c.text.WriteString(ev.Text)
	case StreamEventToolCallStart:
		tc, ok := c.tools[ev.ToolIndex]
		if !ok {
			tc = &CanonicalPart{Type: "tool_call"}
			c.tools[ev.ToolIndex] = tc
			c.toolOrder = append(c.toolOrder, ev.ToolIndex)
		}
		if ev.ToolCallID != "" {
			tc.ToolCallID = ev.ToolCallID
		}
		if ev.ToolName != "" {
			tc.ToolName = ev.ToolName
		}
		if ev.ArgsDelta != "" {
			if err := c.observeLimit(len(ev.ArgsDelta)); err != nil {
				return err
			}
			c.toolArgBuilder(ev.ToolIndex).WriteString(ev.ArgsDelta)
		}
	case StreamEventToolCallArgsDelta:
		if _, ok := c.tools[ev.ToolIndex]; !ok {
			tc := &CanonicalPart{Type: "tool_call", ToolCallID: ev.ToolCallID, ToolName: ev.ToolName}
			c.tools[ev.ToolIndex] = tc
			c.toolOrder = append(c.toolOrder, ev.ToolIndex)
		}
		if ev.ArgsDelta != "" {
			if err := c.observeLimit(len(ev.ArgsDelta)); err != nil {
				return err
			}
			c.toolArgBuilder(ev.ToolIndex).WriteString(ev.ArgsDelta)
		}
	case StreamEventUsage:
		if ev.UsageKnown {
			c.mergeUsage(ev.Usage)
		}
	case StreamEventMessageStop:
		if ev.StopReason != "" {
			c.stopReason = ev.StopReason
		}
		if ev.UsageKnown {
			c.mergeUsage(ev.Usage)
		}
	}
	return nil
}

func (c *StreamCollector) mergeUsage(u domain.UsageTokens) {
	c.usageKnown = true
	c.mergeUsageCounts(u)
}

func (c *StreamCollector) mergeUsageCounts(u domain.UsageTokens) {
	if u.InputTokens > 0 {
		c.usage.InputTokens = u.InputTokens
	}
	if u.OutputTokens > 0 {
		c.usage.OutputTokens = u.OutputTokens
	}
	if u.CacheReadTokens > 0 {
		c.usage.CacheReadTokens = u.CacheReadTokens
	}
	if u.CacheWriteTokens > 0 {
		c.usage.CacheWriteTokens = u.CacheWriteTokens
	}
	if u.ReasoningTokens > 0 {
		c.usage.ReasoningTokens = u.ReasoningTokens
	}
	if u.TotalTokens > 0 {
		c.usage.TotalTokens = u.TotalTokens
	}
}

func (c *StreamCollector) Result() CanonicalResponse {
	var parts []CanonicalPart
	if c.thinking.Len() > 0 {
		parts = append(parts, CanonicalPart{Type: "thinking", Thinking: c.thinking.String()})
	}
	if c.text.Len() > 0 {
		parts = append(parts, CanonicalPart{Type: "text", Text: c.text.String()})
	}
	for _, idx := range c.toolOrder {
		tc := *c.tools[idx]
		if b := c.toolArgs[idx]; b != nil {
			tc.ArgumentsJSON = b.String()
		}
		tc.ArgumentsJSON = ensureJSONObjectString(tc.ArgumentsJSON)
		if tc.ToolCallID == "" {
			tc.ToolCallID = sanitizeToolCallID("", idx)
		}
		parts = append(parts, tc)
	}
	stop := c.stopReason
	if stop == "" {
		if len(c.toolOrder) > 0 {
			stop = "tool_calls"
		} else {
			stop = "end_turn"
		}
	}
	return CanonicalResponse{
		ID:         c.respID,
		Model:      c.model,
		Parts:      parts,
		StopReason: stop,
		Usage:      c.usage,
		UsageKnown: c.usageKnown,
	}
}
