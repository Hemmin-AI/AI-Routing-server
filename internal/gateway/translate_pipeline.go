package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

const (
	maxCapturedBodyBytes     = 8 << 20  // 8 MiB capture cap for stored stream bodies
	maxUpstreamResponseBytes = 64 << 20 // 64 MiB cap for non-streaming upstream response bodies
)

var errUpstreamResponseTooLarge = errors.New("upstream response body exceeds maximum size")

func readLimitedUpstreamBody(body io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(body, maxUpstreamResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxUpstreamResponseBytes {
		return nil, errUpstreamResponseTooLarge
	}
	return b, nil
}

func estimateAbortedStreamUsage(inputTokens, outputBytes int64) UsageResult {
	if inputTokens <= 0 {
		inputTokens = 1
	}
	outTok := max(int64(0), outputBytes/4)
	return UsageResult{
		Known: true,
		Tokens: domain.UsageTokens{
			InputTokens:  inputTokens,
			OutputTokens: outTok,
		},
	}
}

type storedResponseHistory struct {
	SystemPrompts         []string           `json:"system_prompts,omitempty"`
	Messages              []CanonicalMessage `json:"messages"`
	ResponsesInput        []any              `json:"responses_input,omitempty"`
	ResponsesOutput       []any              `json:"responses_output,omitempty"`
	ResponsesInstructions string             `json:"responses_instructions,omitempty"`
	SessionID             string             `json:"session_id,omitempty"`
}

func (h *storedResponseHistory) hasRawResponsesTranscript() bool {
	return len(h.ResponsesInput) > 0 || len(h.ResponsesOutput) > 0
}

// responsesTranscriptItems returns the raw Responses transcript items in order.
// Legacy states created before raw transcript storage fall back to canonical messages.
func (h *storedResponseHistory) responsesTranscriptItems() []any {
	if h.hasRawResponsesTranscript() {
		out := make([]any, 0, len(h.ResponsesInput)+len(h.ResponsesOutput))
		out = append(out, h.ResponsesInput...)
		out = append(out, h.ResponsesOutput...)
		return out
	}
	canon := encodeCanonicalMessagesToResponsesInput(h.Messages)
	out := make([]any, 0, len(canon))
	for _, item := range canon {
		out = append(out, item)
	}
	return out
}

func extractResponsesRawInputItems(raw any) []any {
	switch v := raw.(type) {
	case []any:
		out := make([]any, len(v))
		copy(out, v)
		return out
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return []any{map[string]any{"type": "message", "role": "user", "content": v}}
	default:
		return nil
	}
}

func responsesOutputItemsFromCanonical(res CanonicalResponse) []any {
	out := []any{}
	var text strings.Builder
	flushText := func() {
		if text.Len() == 0 {
			return
		}
		out = append(out, map[string]any{
			"type": "message",
			"role": "assistant",
			"content": []any{map[string]any{
				"type": "output_text",
				"text": text.String(),
			}},
		})
		text.Reset()
	}
	for idx, part := range res.Parts {
		switch part.Type {
		case "thinking":
			flushText()
			if part.Thinking != "" {
				out = append(out, map[string]any{
					"type": "reasoning",
					"summary": []any{map[string]any{
						"type": "summary_text",
						"text": part.Thinking,
					}},
				})
			}
		case "text":
			text.WriteString(part.Text)
		case "tool_call":
			flushText()
			callID := part.ToolCallID
			if callID == "" {
				callID = sanitizeToolCallID("", idx)
			}
			out = append(out, map[string]any{
				"type":      "function_call",
				"call_id":   callID,
				"name":      part.ToolName,
				"arguments": ensureJSONObjectString(part.ArgumentsJSON),
			})
		}
	}
	flushText()
	return out
}

func extractResponsesOutputItemsFromJSON(raw []byte) []any {
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	if output, ok := payload["output"].([]any); ok && len(output) > 0 {
		out := make([]any, len(output))
		copy(out, output)
		return out
	}
	return nil
}

func extractResponsesStreamOutputItems(sse []byte) []any {
	completedOutput := []any{}
	doneItems := []any{}
	scanner := bufio.NewScanner(bytes.NewReader(sse))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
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
			continue
		}
		switch strField(ev, "type") {
		case "response.output_item.done":
			if item, ok := ev["item"].(map[string]any); ok {
				doneItems = append(doneItems, item)
			}
		case "response.completed", "response.incomplete":
			if respObj, ok := ev["response"].(map[string]any); ok {
				if output, ok := respObj["output"].([]any); ok && len(output) > 0 {
					completedOutput = append([]any{}, output...)
				}
			}
		}
	}
	if len(completedOutput) > 0 {
		return completedOutput
	}
	return doneItems
}

func (h *Handler) loadResponseState(ctx context.Context, responseID string, userID uuid.UUID) (*storedResponseHistory, error) {
	if h.states == nil || h.cipher == nil {
		return nil, domain.ErrNotFound
	}
	enc, err := h.states.GetForUser(ctx, responseID, userID)
	if err != nil {
		return nil, err
	}
	plain, err := h.cipher.Decrypt(enc)
	if err != nil {
		return nil, err
	}
	var hist storedResponseHistory
	if err := json.Unmarshal(plain, &hist); err != nil {
		return nil, err
	}
	return &hist, nil
}

func (h *Handler) saveResponseState(ctx context.Context, responseID string, userID uuid.UUID, cfg domain.SystemSettings, req *CanonicalRequest, resp CanonicalResponse) {
	h.saveResponseStateRaw(ctx, responseID, userID, cfg, req, resp, nil, nil, "", "")
}

func (h *Handler) saveResponseStateRaw(
	ctx context.Context,
	responseID string,
	userID uuid.UUID,
	cfg domain.SystemSettings,
	req *CanonicalRequest,
	resp CanonicalResponse,
	responsesInput []any,
	responsesOutput []any,
	responsesInstructions string,
	sessionID string,
) {
	if h.states == nil || h.cipher == nil || responseID == "" || req == nil || !req.StoreState {
		return
	}
	msgs := make([]CanonicalMessage, 0, len(req.Messages)+1)
	msgs = append(msgs, req.Messages...)
	if len(resp.Parts) > 0 {
		msgs = append(msgs, CanonicalMessage{
			Role:  "assistant",
			Parts: resp.Parts,
		})
	}
	hist := storedResponseHistory{
		SystemPrompts:         req.SystemPrompts,
		Messages:              msgs,
		ResponsesInput:        responsesInput,
		ResponsesOutput:       responsesOutput,
		ResponsesInstructions: responsesInstructions,
		SessionID:             sessionID,
	}
	raw, err := json.Marshal(hist)
	if err != nil {
		return
	}
	enc, err := h.cipher.Encrypt(raw)
	if err != nil {
		return
	}
	ttlHours := cfg.ResponsesStateTTLHours
	if ttlHours <= 0 {
		ttlHours = 24
	}
	_ = h.states.Save(ctx, responseID, userID, enc, time.Now().UTC().Add(time.Duration(ttlHours)*time.Hour))
}

func decodeGenerationRequest(protocol string, raw map[string]any, requestedModel string, forceStream bool) (*CanonicalRequest, error) {
	switch protocol {
	case domain.ProtocolOpenAIChat:
		return decodeOpenAIChatRequest(raw, requestedModel)
	case domain.ProtocolOpenAIResponses:
		return decodeOpenAIResponsesRequest(raw, requestedModel)
	case domain.ProtocolAnthropicMessages:
		return decodeAnthropicRequest(raw, requestedModel)
	case domain.ProtocolGeminiNative:
		return decodeGeminiRequest(raw, requestedModel, forceStream)
	default:
		return nil, fmt.Errorf("unsupported generation ingress protocol: %s", protocol)
	}
}

func encodeGenerationRequest(protocol string, req *CanonicalRequest) (actionOrPath string, query string, body []byte, err error) {
	switch protocol {
	case domain.ProtocolOpenAIChat:
		b, err := encodeOpenAIChatRequest(req)
		return "/chat/completions", "", b, err
	case domain.ProtocolOpenAIResponses:
		b, err := encodeOpenAIResponsesRequest(req)
		return "/responses", "", b, err
	case domain.ProtocolAnthropicMessages:
		b, err := encodeAnthropicRequest(req)
		return "/messages", "", b, err
	case domain.ProtocolGeminiNative:
		b, err := encodeGeminiRequest(req)
		if req.Stream {
			return ":streamGenerateContent", "alt=sse", b, err
		}
		return ":generateContent", "", b, err
	default:
		return "", "", nil, fmt.Errorf("unsupported generation egress protocol: %s", protocol)
	}
}

func decodeGenerationResponse(protocol string, body []byte, requestedModel string) (CanonicalResponse, error) {
	switch protocol {
	case domain.ProtocolOpenAIChat:
		return decodeOpenAIChatResponse(body, requestedModel)
	case domain.ProtocolOpenAIResponses:
		return decodeOpenAIResponsesResponse(body, requestedModel)
	case domain.ProtocolAnthropicMessages:
		return decodeAnthropicResponse(body, requestedModel)
	case domain.ProtocolGeminiNative:
		return decodeGeminiResponse(body, requestedModel)
	default:
		return CanonicalResponse{}, fmt.Errorf("unsupported generation egress protocol: %s", protocol)
	}
}

func encodeGenerationResponse(protocol string, res CanonicalResponse, requestedModel string) ([]byte, error) {
	switch protocol {
	case domain.ProtocolOpenAIChat:
		return encodeOpenAIChatResponse(res, requestedModel)
	case domain.ProtocolOpenAIResponses:
		return encodeOpenAIResponsesResponse(res, requestedModel)
	case domain.ProtocolAnthropicMessages:
		return encodeAnthropicResponse(res, requestedModel)
	case domain.ProtocolGeminiNative:
		return encodeGeminiResponse(res)
	default:
		return nil, fmt.Errorf("unsupported generation ingress protocol: %s", protocol)
	}
}

func streamParseUpstream(egressProtocol string, body io.Reader, onEvent func(CanonicalStreamEvent) error) error {
	switch egressProtocol {
	case domain.ProtocolOpenAIChat:
		return streamParseOpenAIChat(body, onEvent)
	case domain.ProtocolOpenAIResponses:
		return streamParseOpenAIResponses(body, onEvent)
	case domain.ProtocolAnthropicMessages:
		return streamParseAnthropic(body, onEvent)
	case domain.ProtocolGeminiNative:
		return streamParseGemini(body, onEvent)
	default:
		return fmt.Errorf("unsupported stream egress protocol: %s", egressProtocol)
	}
}

func newIngressStreamEmitter(w http.ResponseWriter, r *http.Request, ingressProtocol, requestedModel, respID string) (StreamEmitter, error) {
	switch ingressProtocol {
	case domain.ProtocolOpenAIChat:
		return newOpenAIChatSSEEmitter(w, requestedModel), nil
	case domain.ProtocolOpenAIResponses:
		return newOpenAIResponsesSSEEmitter(w, requestedModel, respID), nil
	case domain.ProtocolAnthropicMessages:
		return newAnthropicSSEEmitter(w, requestedModel), nil
	case domain.ProtocolGeminiNative:
		sseMode := strings.EqualFold(r.URL.Query().Get("alt"), "sse")
		return newGeminiStreamEmitter(w, requestedModel, sseMode), nil
	default:
		return nil, fmt.Errorf("unsupported stream ingress protocol: %s", ingressProtocol)
	}
}

func extractUpstreamErrorMessage(raw []byte) string {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err == nil {
		if errObj, ok := m["error"].(map[string]any); ok {
			if msg := strField(errObj, "message"); msg != "" {
				return msg
			}
		}
		if msg := strField(m, "message"); msg != "" {
			return msg
		}
	}
	trimmed := strings.TrimSpace(string(raw))
	if len(trimmed) > 300 {
		trimmed = trimmed[:300]
	}
	if trimmed == "" {
		return "Upstream provider returned an error"
	}
	return trimmed
}

func (h *Handler) executeCrossProtocolCountTokens(
	w http.ResponseWriter,
	ingressProtocol string,
	jsonBody map[string]any,
	requestedModel string,
) {
	canonReq, err := decodeGenerationRequest(ingressProtocol, jsonBody, requestedModel, false)
	if err != nil {
		WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "invalid_request", err.Error())
		return
	}
	est := EstimateTokens(canonReq)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if ingressProtocol == domain.ProtocolGeminiNative {
		_ = json.NewEncoder(w).Encode(map[string]any{"totalTokens": est})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"input_tokens": est})
}

func (h *Handler) deliverCrossProtocolEmbeddings(
	w http.ResponseWriter,
	_ *http.Request,
	cfg domain.SystemSettings,
	effectiveLog domain.EffectiveLoggingPolicy,
	key domain.APIKey,
	user domain.User,
	reservation *billing.Reservation,
	attempt *preparedAttempt,
	resp *http.Response,
	ingressProtocol string,
	requestedModel string,
	bodyBytes []byte,
	reqID string,
	started time.Time,
	fallbackAttempts int,
	skipBilling bool,
	playground bool,
) {
	target := attempt.target
	egressProtocol := target.ProviderInstance.AdapterType
	canonReq := attempt.crossEmbedCanon

	respBytes, readErr := readLimitedUpstreamBody(resp.Body)
	if readErr != nil {
		if reservation != nil {
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
			h.releaseBYOKReservation(attempt)
		}
		errStatus := "aborted"
		errCode := "upstream_read_error"
		if errors.Is(readErr, errUpstreamResponseTooLarge) {
			errStatus = "error"
			errCode = "upstream_response_too_large"
		}
		if !skipBilling && !playground {
			h.recordRequestLog(reqID, user.ID, key.ID, target, ingressProtocol, requestedModel, false, errStatus, http.StatusBadGateway, errCode, UsageResult{}, 0, int(time.Since(started).Milliseconds()), bodyRecordMeta{Reason: effectiveLog.Reason}, fallbackAttempts, attempt.sessionID, attempt.sessionSource)
		}
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", errCode, "Failed reading upstream response")
		return
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errMsg := extractUpstreamErrorMessage(respBytes)
		WriteProtocolError(w, ingressProtocol, resp.StatusCode, "api_error", fmt.Sprintf("upstream_http_%d", resp.StatusCode), errMsg)
		h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, false, "error", resp.StatusCode, fmt.Sprintf("upstream_http_%d", resp.StatusCode), UsageResult{}, started, skipBilling || playground, cfg, effectiveLog, string(bodyBytes), string(respBytes), "", fallbackAttempts, attempt.sessionID, attempt.sessionSource, attempt.byokReservedTokens, "")
		return
	}

	var canonResp CanonicalEmbeddingResponse
	var err error
	if egressProtocol == domain.ProtocolOpenAIEmbeddings {
		canonResp, err = decodeOpenAIEmbeddingResponse(respBytes, requestedModel)
	} else {
		canonResp, err = decodeGeminiEmbeddingResponse(respBytes, requestedModel)
	}
	if err != nil {
		if reservation != nil {
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
			h.releaseBYOKReservation(attempt)
		}
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "decode_error", "Failed to decode upstream embedding response")
		return
	}

	var clientBody []byte
	if ingressProtocol == domain.ProtocolOpenAIEmbeddings {
		clientBody, err = encodeOpenAIEmbeddingResponse(canonResp, requestedModel)
	} else {
		clientBody, err = encodeGeminiEmbeddingResponse(canonResp, canonReq.IsBatch)
	}
	if err != nil {
		if reservation != nil {
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
			h.releaseBYOKReservation(attempt)
		}
		WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "encode_error", "Failed to encode embedding response")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(clientBody)

	usageRes := UsageResult{Tokens: canonResp.Usage, Known: canonResp.UsageKnown}
	h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, false, "success", http.StatusOK, "", usageRes, started, skipBilling || playground, cfg, effectiveLog, string(bodyBytes), string(clientBody), "", fallbackAttempts, attempt.sessionID, attempt.sessionSource, attempt.byokReservedTokens, "")
}

func (h *Handler) deliverCrossProtocolGeneration(
	w http.ResponseWriter,
	r *http.Request,
	cfg domain.SystemSettings,
	effectiveLog domain.EffectiveLoggingPolicy,
	key domain.APIKey,
	user domain.User,
	reservation *billing.Reservation,
	attempt *preparedAttempt,
	resp *http.Response,
	ingressProtocol string,
	requestedModel string,
	bodyBytes []byte,
	reqID string,
	started time.Time,
	fallbackAttempts int,
	skipBilling bool,
	playground bool,
) {
	target := attempt.target
	egressProtocol := target.ProviderInstance.AdapterType
	canonReq := attempt.crossCanonReq

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxCapturedBodyBytes))
		errMsg := extractUpstreamErrorMessage(respBytes)
		WriteProtocolError(w, ingressProtocol, resp.StatusCode, "api_error", fmt.Sprintf("upstream_http_%d", resp.StatusCode), errMsg)
		h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, canonReq.Stream, "error", resp.StatusCode, fmt.Sprintf("upstream_http_%d", resp.StatusCode), UsageResult{}, started, skipBilling || playground, cfg, effectiveLog, string(bodyBytes), string(respBytes), "", fallbackAttempts, attempt.sessionID, attempt.sessionSource, attempt.byokReservedTokens, "")
		return
	}

	// Real-time streaming translation path
	if canonReq.Stream {
		respID := ""
		if ingressProtocol == domain.ProtocolOpenAIResponses {
			respID = "resp_air_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		}
		emitter, err := newIngressStreamEmitter(w, r, ingressProtocol, requestedModel, respID)
		if err != nil {
			if reservation != nil {
				_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
				h.releaseBYOKReservation(attempt)
			}
			WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "stream_emitter_error", err.Error())
			return
		}

		var streamedOutputBytes int64
		var streamUsageKnown bool
		streamErr := streamParseUpstream(egressProtocol, resp.Body, func(ev CanonicalStreamEvent) error {
			streamedOutputBytes += int64(len(ev.Text) + len(ev.ArgsDelta))
			if ev.UsageKnown {
				streamUsageKnown = true
			}
			return emitter.Emit(ev)
		})
		status := "success"
		errCode := ""
		var finalCanon CanonicalResponse
		if streamErr != nil {
			if r.Context().Err() != nil {
				status = "aborted"
				errCode = "client_aborted"
			} else {
				status = "error"
				errCode = "upstream_stream_error"
				var upstreamErr *UpstreamStreamError
				var decodeErr *StreamDecodeError
				if errors.As(streamErr, &decodeErr) {
					errCode = "stream_parse_error"
				} else if errors.As(streamErr, &upstreamErr) {
					errCode = "upstream_stream_error"
				}
			}
			// Never synthesize normal completion events after a stream failure.
			if errEmitter, ok := emitter.(StreamErrorEmitter); ok {
				_ = errEmitter.EmitStreamError(streamErr.Error())
			}
			if status == "aborted" && !streamUsageKnown {
				est := estimateAbortedStreamUsage(EstimateTokens(canonReq), streamedOutputBytes)
				finalCanon.Usage = est.Tokens
				finalCanon.UsageKnown = est.Known
			}
		} else {
			var finishErr error
			finalCanon, finishErr = emitter.Finish()
			if finishErr != nil {
				status = "error"
				errCode = "stream_finish_error"
				if errEmitter, ok := emitter.(StreamErrorEmitter); ok {
					_ = errEmitter.EmitStreamError(finishErr.Error())
				}
			}
			if ingressProtocol == domain.ProtocolOpenAIResponses {
				finalCanon.ID = respID
			}
			if status == "success" && !playground && ingressProtocol == domain.ProtocolOpenAIResponses {
				outItems := responsesOutputItemsFromCanonical(finalCanon)
				h.saveResponseStateRaw(context.Background(), finalCanon.ID, user.ID, cfg, canonReq, finalCanon, attempt.responsesInputItems, outItems, attempt.responsesInstructions, attempt.sessionID)
			}
		}

		canonRespBytes, _ := encodeGenerationResponse(ingressProtocol, finalCanon, requestedModel)
		canonTraceBytes, _ := json.Marshal(map[string]any{
			"request":  canonReq,
			"response": finalCanon,
		})
		usageRes := UsageResult{Tokens: finalCanon.Usage, Known: finalCanon.UsageKnown}
		respStateID := ""
		if !playground && status == "success" && ingressProtocol == domain.ProtocolOpenAIResponses {
			respStateID = finalCanon.ID
		}
		h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, true, status, http.StatusOK, errCode, usageRes, started, skipBilling || playground, cfg, effectiveLog, string(bodyBytes), string(canonRespBytes), string(canonTraceBytes), fallbackAttempts, attempt.sessionID, attempt.sessionSource, attempt.byokReservedTokens, respStateID)
		return
	}

	// Non-streaming translation path
	var canonResp CanonicalResponse
	if attempt.codexForcedStream {
		// The Codex backend requires stream=true; collect the SSE stream into a
		// single canonical response for non-streaming client requests.
		collector := NewStreamCollector("", requestedModel)
		if streamErr := streamParseUpstream(egressProtocol, resp.Body, collector.Observe); streamErr != nil {
			if reservation != nil {
				_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
			}
			h.releaseBYOKReservation(attempt)
			WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "upstream_stream_error", "Failed to parse upstream stream")
			return
		}
		canonResp = collector.Result()
	} else {
		respBytes, readErr := readLimitedUpstreamBody(resp.Body)
		if readErr != nil {
			if reservation != nil {
				_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
				h.releaseBYOKReservation(attempt)
			}
			errStatus := "aborted"
			errCode := "upstream_read_error"
			if errors.Is(readErr, errUpstreamResponseTooLarge) {
				errStatus = "error"
				errCode = "upstream_response_too_large"
			}
			if !skipBilling && !playground {
				h.recordRequestLog(reqID, user.ID, key.ID, target, ingressProtocol, requestedModel, false, errStatus, http.StatusBadGateway, errCode, UsageResult{}, 0, int(time.Since(started).Milliseconds()), bodyRecordMeta{Reason: effectiveLog.Reason}, fallbackAttempts, attempt.sessionID, attempt.sessionSource)
			}
			WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", errCode, "Failed reading upstream response")
			return
		}

		var err error
		canonResp, err = decodeGenerationResponse(egressProtocol, respBytes, requestedModel)
		if err != nil {
			if reservation != nil {
				_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
				h.releaseBYOKReservation(attempt)
			}
			WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "decode_error", "Failed to decode upstream response")
			return
		}
	}
	if ingressProtocol == domain.ProtocolOpenAIResponses {
		canonResp.ID = "resp_air_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		if !playground {
			outItems := responsesOutputItemsFromCanonical(canonResp)
			h.saveResponseStateRaw(context.Background(), canonResp.ID, user.ID, cfg, canonReq, canonResp, attempt.responsesInputItems, outItems, attempt.responsesInstructions, attempt.sessionID)
		}
	}

	clientBody, err := encodeGenerationResponse(ingressProtocol, canonResp, requestedModel)
	if err != nil {
		if reservation != nil {
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
			h.releaseBYOKReservation(attempt)
		}
		WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "encode_error", "Failed to encode client response")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(clientBody)

	canonTraceBytes, _ := json.Marshal(map[string]any{
		"request":  canonReq,
		"response": canonResp,
	})
	usageRes := UsageResult{Tokens: canonResp.Usage, Known: canonResp.UsageKnown}
	respStateID := ""
	if !playground && ingressProtocol == domain.ProtocolOpenAIResponses {
		respStateID = canonResp.ID
	}
	h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, false, "success", http.StatusOK, "", usageRes, started, skipBilling || playground, cfg, effectiveLog, string(bodyBytes), string(clientBody), string(canonTraceBytes), fallbackAttempts, attempt.sessionID, attempt.sessionSource, attempt.byokReservedTokens, respStateID)
}
