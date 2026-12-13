package gateway

import (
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
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/google/uuid"
)

const maxCapturedBodyBytes = 8 << 20 // 8 MiB capture cap for stored stream bodies

type storedResponseHistory struct {
	SystemPrompts []string           `json:"system_prompts,omitempty"`
	Messages      []CanonicalMessage `json:"messages"`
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
		SystemPrompts: req.SystemPrompts,
		Messages:      msgs,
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

func (h *Handler) executeCrossProtocolEmbeddings(
	w http.ResponseWriter,
	r *http.Request,
	cfg domain.SystemSettings,
	effectiveLog domain.EffectiveLoggingPolicy,
	key domain.APIKey,
	user domain.User,
	target routing.ResolvedTarget,
	ingressProtocol string,
	requestedModel string,
	actionOrPath string,
	bodyBytes []byte,
	jsonBody map[string]any,
) {
	var (
		canonReq *CanonicalEmbeddingRequest
		err      error
	)
	if ingressProtocol == domain.ProtocolOpenAIEmbeddings {
		canonReq, err = decodeOpenAIEmbeddingRequest(jsonBody, requestedModel)
	} else {
		canonReq, err = decodeGeminiEmbeddingRequest(jsonBody, requestedModel, actionOrPath)
	}
	if err != nil {
		WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "invalid_request", err.Error())
		return
	}
	if len(canonReq.UnsupportedFeatures) > 0 {
		if target.VirtualModel.UnsupportedFeaturePolicy != domain.UnsupportedPolicyStrip {
			WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "unsupported_feature", (&UnsupportedFeatureError{Features: canonReq.UnsupportedFeatures}).Error())
			return
		}
		if len(canonReq.Inputs) == 0 {
			WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "invalid_request", "No supported text inputs remain after stripping unsupported features")
			return
		}
	}
	canonReq.UpstreamModel = target.UpstreamModel.UpstreamModelID

	egressProtocol := target.ProviderInstance.AdapterType
	var (
		outAction string
		outBody   []byte
	)
	if egressProtocol == domain.ProtocolOpenAIEmbeddings {
		outAction = "/embeddings"
		outBody, err = encodeOpenAIEmbeddingRequest(canonReq)
	} else {
		outAction, outBody, err = encodeGeminiEmbeddingRequest(canonReq)
	}
	if err != nil {
		WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "encode_error", "Failed to encode upstream embedding request")
		return
	}

	estTokens := max(int64(1), int64(len(bodyBytes)/4))
	estUSD := max(int64(1), billing.CalculateCostNanoUSD(domain.UsageTokens{EmbeddingTokens: estTokens}, target.UpstreamModel))
	reservation, err := h.billingSvc.Reserve(r.Context(), billing.ReserveInput{
		User:             user,
		APIKey:           key,
		EstimatedTokens:  estTokens,
		EstimatedNanoUSD: estUSD,
	})
	if err != nil {
		if errors.Is(err, domain.ErrQuotaExceeded) {
			WriteProtocolError(w, ingressProtocol, http.StatusTooManyRequests, "rate_limit_error", "insufficient_quota", "Quota or balance exceeded")
			return
		}
		WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "billing_error", "Failed to check quota")
		return
	}

	upstreamURL, err := buildUpstreamURL(target.ProviderInstance.BaseURL, egressProtocol, target.UpstreamModel.UpstreamModelID, outAction, "")
	if err != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "invalid_upstream_url", "Invalid provider base URL")
		return
	}

	ctxUpstream, cancel := context.WithTimeout(r.Context(), h.upstreamTimeout)
	defer cancel()
	upReq, err := http.NewRequestWithContext(ctxUpstream, http.MethodPost, upstreamURL, bytes.NewReader(outBody))
	if err != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "request_build_error", "Failed to create upstream request")
		return
	}
	prepareUpstreamHeaders(upReq, r.Header, target, cfg)
	_ = NewProviderAuth(target.ProviderInstance, target.Credentials).Apply(ctxUpstream, upReq)

	started := time.Now()
	reqID := uuid.NewString()
	resp, err := h.httpClient.Do(upReq)
	if err != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		h.recordRequestLog(reqID, user.ID, key.ID, target, ingressProtocol, requestedModel, false, "error", http.StatusBadGateway, "upstream_unreachable", UsageResult{}, 0, int(time.Since(started).Milliseconds()), bodyRecordMeta{Reason: effectiveLog.Reason})
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "upstream_error", "Upstream provider request failed")
		return
	}
	defer resp.Body.Close()

	respBytes, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		h.recordRequestLog(reqID, user.ID, key.ID, target, ingressProtocol, requestedModel, false, "aborted", http.StatusBadGateway, "upstream_read_error", UsageResult{}, 0, int(time.Since(started).Milliseconds()), bodyRecordMeta{Reason: effectiveLog.Reason})
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "upstream_read_error", "Failed reading upstream response")
		return
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errMsg := extractUpstreamErrorMessage(respBytes)
		WriteProtocolError(w, ingressProtocol, resp.StatusCode, "api_error", fmt.Sprintf("upstream_http_%d", resp.StatusCode), errMsg)
		h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, false, "error", resp.StatusCode, fmt.Sprintf("upstream_http_%d", resp.StatusCode), UsageResult{}, started, false, cfg, effectiveLog, string(bodyBytes), string(respBytes), "")
		return
	}

	var canonResp CanonicalEmbeddingResponse
	if egressProtocol == domain.ProtocolOpenAIEmbeddings {
		canonResp, err = decodeOpenAIEmbeddingResponse(respBytes, requestedModel)
	} else {
		canonResp, err = decodeGeminiEmbeddingResponse(respBytes, requestedModel)
	}
	if err != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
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
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "encode_error", "Failed to encode embedding response")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(clientBody)

	usageRes := UsageResult{Tokens: canonResp.Usage, Known: canonResp.UsageKnown}
	h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, false, "success", http.StatusOK, "", usageRes, started, false, cfg, effectiveLog, string(bodyBytes), string(clientBody), "")
}

func (h *Handler) executeCrossProtocolGeneration(
	w http.ResponseWriter,
	r *http.Request,
	cfg domain.SystemSettings,
	effectiveLog domain.EffectiveLoggingPolicy,
	key domain.APIKey,
	user domain.User,
	target routing.ResolvedTarget,
	ingressProtocol string,
	requestedModel string,
	forceStream bool,
	bodyBytes []byte,
	jsonBody map[string]any,
) {
	canonReq, err := decodeGenerationRequest(ingressProtocol, jsonBody, requestedModel, forceStream)
	if err != nil {
		WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "invalid_request", err.Error())
		return
	}
	canonReq.UpstreamModel = target.UpstreamModel.UpstreamModelID

	// Restore previous_response_id conversation history (strictly scoped to authenticated user)
	if canonReq.PreviousResponseID != "" {
		hist, herr := h.loadResponseState(r.Context(), canonReq.PreviousResponseID, user.ID)
		if herr != nil {
			WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "previous_response_not_found", "Unknown or expired previous_response_id")
			return
		}
		if len(hist.SystemPrompts) > 0 && len(canonReq.SystemPrompts) == 0 {
			canonReq.SystemPrompts = append([]string(nil), hist.SystemPrompts...)
		}
		merged := make([]CanonicalMessage, 0, len(hist.Messages)+len(canonReq.Messages))
		merged = append(merged, hist.Messages...)
		merged = append(merged, canonReq.Messages...)
		canonReq.Messages = merged
	}

	egressProtocol := target.ProviderInstance.AdapterType
	if err := ApplyUnsupportedFeaturePolicy(canonReq, egressProtocol, target.VirtualModel.UnsupportedFeaturePolicy); err != nil {
		WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "unsupported_feature", err.Error())
		return
	}

	outAction, outQuery, outBody, err := encodeGenerationRequest(egressProtocol, canonReq)
	if err != nil {
		WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "encode_error", "Failed to encode upstream request")
		return
	}

	estTokens := max(int64(1), EstimateTokens(canonReq))
	estUSD := max(int64(1), billing.CalculateCostNanoUSD(domain.UsageTokens{InputTokens: estTokens}, target.UpstreamModel))
	reservation, err := h.billingSvc.Reserve(r.Context(), billing.ReserveInput{
		User:             user,
		APIKey:           key,
		EstimatedTokens:  estTokens,
		EstimatedNanoUSD: estUSD,
	})
	if err != nil {
		if errors.Is(err, domain.ErrQuotaExceeded) {
			WriteProtocolError(w, ingressProtocol, http.StatusTooManyRequests, "rate_limit_error", "insufficient_quota", "Quota or balance exceeded")
			return
		}
		WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "billing_error", "Failed to check quota")
		return
	}

	upstreamURL, err := buildUpstreamURL(target.ProviderInstance.BaseURL, egressProtocol, target.UpstreamModel.UpstreamModelID, outAction, outQuery)
	if err != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "invalid_upstream_url", "Invalid provider base URL")
		return
	}

	ctxUpstream := r.Context()
	var cancelUpstream context.CancelFunc
	if !canonReq.Stream {
		ctxUpstream, cancelUpstream = context.WithTimeout(ctxUpstream, h.upstreamTimeout)
		defer cancelUpstream()
	}

	upReq, err := http.NewRequestWithContext(ctxUpstream, http.MethodPost, upstreamURL, bytes.NewReader(outBody))
	if err != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "request_build_error", "Failed to create upstream request")
		return
	}
	prepareUpstreamHeaders(upReq, r.Header, target, cfg)
	_ = NewProviderAuth(target.ProviderInstance, target.Credentials).Apply(ctxUpstream, upReq)

	started := time.Now()
	reqID := uuid.NewString()
	resp, err := h.httpClient.Do(upReq)
	if err != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		h.recordRequestLog(reqID, user.ID, key.ID, target, ingressProtocol, requestedModel, canonReq.Stream, "error", http.StatusBadGateway, "upstream_unreachable", UsageResult{}, 0, int(time.Since(started).Milliseconds()), bodyRecordMeta{Reason: effectiveLog.Reason})
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "upstream_error", "Upstream provider request failed")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxCapturedBodyBytes))
		errMsg := extractUpstreamErrorMessage(respBytes)
		WriteProtocolError(w, ingressProtocol, resp.StatusCode, "api_error", fmt.Sprintf("upstream_http_%d", resp.StatusCode), errMsg)
		h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, canonReq.Stream, "error", resp.StatusCode, fmt.Sprintf("upstream_http_%d", resp.StatusCode), UsageResult{}, started, false, cfg, effectiveLog, string(bodyBytes), string(respBytes), "")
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
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
			WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "stream_emitter_error", err.Error())
			return
		}

		streamErr := streamParseUpstream(egressProtocol, resp.Body, func(ev CanonicalStreamEvent) error {
			return emitter.Emit(ev)
		})
		finalCanon, _ := emitter.Finish()
		if ingressProtocol == domain.ProtocolOpenAIResponses {
			finalCanon.ID = respID
		}

		status := "success"
		if streamErr != nil || r.Context().Err() != nil {
			status = "aborted"
		} else if ingressProtocol == domain.ProtocolOpenAIResponses {
			h.saveResponseState(context.Background(), finalCanon.ID, user.ID, cfg, canonReq, finalCanon)
		}

		canonRespBytes, _ := encodeGenerationResponse(ingressProtocol, finalCanon, requestedModel)
		canonTraceBytes, _ := json.Marshal(map[string]any{
			"request":  canonReq,
			"response": finalCanon,
		})
		usageRes := UsageResult{Tokens: finalCanon.Usage, Known: finalCanon.UsageKnown}
		h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, true, status, http.StatusOK, "", usageRes, started, false, cfg, effectiveLog, string(bodyBytes), string(canonRespBytes), string(canonTraceBytes))
		return
	}

	// Non-streaming translation path
	respBytes, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		h.recordRequestLog(reqID, user.ID, key.ID, target, ingressProtocol, requestedModel, false, "aborted", http.StatusBadGateway, "upstream_read_error", UsageResult{}, 0, int(time.Since(started).Milliseconds()), bodyRecordMeta{Reason: effectiveLog.Reason})
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "upstream_read_error", "Failed reading upstream response")
		return
	}

	canonResp, err := decodeGenerationResponse(egressProtocol, respBytes, requestedModel)
	if err != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "decode_error", "Failed to decode upstream response")
		return
	}
	if ingressProtocol == domain.ProtocolOpenAIResponses {
		canonResp.ID = "resp_air_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		h.saveResponseState(context.Background(), canonResp.ID, user.ID, cfg, canonReq, canonResp)
	}

	clientBody, err := encodeGenerationResponse(ingressProtocol, canonResp, requestedModel)
	if err != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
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
	h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, false, "success", http.StatusOK, "", usageRes, started, false, cfg, effectiveLog, string(bodyBytes), string(clientBody), string(canonTraceBytes))
}
