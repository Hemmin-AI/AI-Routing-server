package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const maxGatewayRequestBodyBytes = 32 << 20 // 32 MiB

type bodyRecordMeta struct {
	Logged    bool
	Reason    string
	ObjectKey string
	Masked    bool
	ExpiresAt *time.Time
}

type Handler struct {
	authSvc         *auth.Service
	billingSvc      *billing.Service
	resolver        *routing.Resolver
	settings        *repository.SettingsRepo
	logs            *repository.LogRepo
	rateLimiter     storage.RateLimiter
	recorder        *logging.Recorder
	states          *repository.ResponseStateRepo
	cipher          storage.KeyCipher
	httpClient      *http.Client
	upstreamTimeout time.Duration
}

// WithPhase2 attaches the Phase 2 conversation body recorder and Responses API state store.
func (h *Handler) WithPhase2(recorder *logging.Recorder, states *repository.ResponseStateRepo, cipher storage.KeyCipher) *Handler {
	h.recorder = recorder
	h.states = states
	h.cipher = cipher
	return h
}

func NewHandler(
	authSvc *auth.Service,
	billingSvc *billing.Service,
	resolver *routing.Resolver,
	settings *repository.SettingsRepo,
	logs *repository.LogRepo,
	rateLimiter storage.RateLimiter,
	upstreamTimeout time.Duration,
) *Handler {
	if upstreamTimeout <= 0 {
		upstreamTimeout = 10 * time.Minute
	}
	transport := &http.Transport{
		MaxIdleConns:          200,
		MaxIdleConnsPerHost:   50,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
	return &Handler{
		authSvc:         authSvc,
		billingSvc:      billingSvc,
		resolver:        resolver,
		settings:        settings,
		logs:            logs,
		rateLimiter:     rateLimiter,
		httpClient:      &http.Client{Transport: transport},
		upstreamTimeout: upstreamTimeout,
	}
}

func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Get("/v1/models", h.HandleOpenAIListModels)
	r.Post("/v1/chat/completions", h.HandlePassthrough(domain.ProtocolOpenAIChat, "/chat/completions", false))
	r.Post("/v1/responses", h.HandlePassthrough(domain.ProtocolOpenAIResponses, "/responses", false))
	r.Post("/v1/messages", h.HandlePassthrough(domain.ProtocolAnthropicMessages, "/messages", false))
	r.Post("/v1/messages/count_tokens", h.HandlePassthrough(domain.ProtocolAnthropicMessages, "/messages/count_tokens", true))
	r.Post("/v1/embeddings", h.HandlePassthrough(domain.ProtocolOpenAIEmbeddings, "/embeddings", false))

	r.Get("/v1beta/models", h.HandleGeminiListModels)
	r.Post("/v1beta/models/{modelAction}", h.HandleGeminiAction)
}

func (h *Handler) authenticateRequest(w http.ResponseWriter, r *http.Request, protocol string) (domain.APIKey, domain.User, bool) {
	rawKey := auth.ExtractAPIKey(r)
	if rawKey == "" {
		WriteProtocolError(w, protocol, http.StatusUnauthorized, "authentication_error", "missing_api_key", "Missing router API key")
		return domain.APIKey{}, domain.User{}, false
	}
	key, user, err := h.authSvc.AuthenticateAPIKey(r.Context(), rawKey)
	if err != nil {
		WriteProtocolError(w, protocol, http.StatusUnauthorized, "authentication_error", "invalid_api_key", "Invalid or inactive router API key")
		return domain.APIKey{}, domain.User{}, false
	}
	return key, user, true
}

func (h *Handler) HandleOpenAIListModels(w http.ResponseWriter, r *http.Request) {
	_, user, ok := h.authenticateRequest(w, r, domain.ProtocolOpenAIChat)
	if !ok {
		return
	}
	models, err := h.resolver.ListAllowedModels(r.Context(), *user.PolicyGroup)
	if err != nil {
		WriteProtocolError(w, domain.ProtocolOpenAIChat, http.StatusInternalServerError, "api_error", "internal_error", "Failed to list models")
		return
	}
	type modelEntry struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		OwnedBy string `json:"owned_by"`
	}
	data := make([]modelEntry, 0, len(models))
	for _, m := range models {
		data = append(data, modelEntry{
			ID:      m.Name,
			Object:  "model",
			Created: m.CreatedAt.Unix(),
			OwnedBy: "ai-routing-server",
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object": "list",
		"data":   data,
	})
}

func (h *Handler) HandleGeminiListModels(w http.ResponseWriter, r *http.Request) {
	_, user, ok := h.authenticateRequest(w, r, domain.ProtocolGeminiNative)
	if !ok {
		return
	}
	models, err := h.resolver.ListAllowedModels(r.Context(), *user.PolicyGroup)
	if err != nil {
		WriteProtocolError(w, domain.ProtocolGeminiNative, http.StatusInternalServerError, "api_error", "internal_error", "Failed to list models")
		return
	}
	type geminiModel struct {
		Name                       string   `json:"name"`
		DisplayName                string   `json:"displayName"`
		SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
	}
	items := make([]geminiModel, 0, len(models))
	for _, m := range models {
		items = append(items, geminiModel{
			Name:                       "models/" + m.Name,
			DisplayName:                m.Name,
			SupportedGenerationMethods: []string{"generateContent", "streamGenerateContent", "embedContent", "batchEmbedContents", "countTokens"},
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"models": items,
	})
}

func (h *Handler) HandleGeminiAction(w http.ResponseWriter, r *http.Request) {
	modelAction := chi.URLParam(r, "modelAction")
	colonIdx := strings.LastIndex(modelAction, ":")
	if colonIdx <= 0 || colonIdx == len(modelAction)-1 {
		WriteProtocolError(w, domain.ProtocolGeminiNative, http.StatusBadRequest, "invalid_request_error", "invalid_path", "Expected /v1beta/models/{model}:{action}")
		return
	}
	modelName := modelAction[:colonIdx]
	action := modelAction[colonIdx+1:]

	var protocol string
	var skipBilling bool
	var forceStream bool

	switch action {
	case "generateContent":
		protocol = domain.ProtocolGeminiNative
	case "streamGenerateContent":
		protocol = domain.ProtocolGeminiNative
		forceStream = true
	case "countTokens":
		protocol = domain.ProtocolGeminiNative
		skipBilling = true
	case "embedContent", "batchEmbedContents":
		protocol = domain.ProtocolGeminiEmbeddings
	default:
		WriteProtocolError(w, domain.ProtocolGeminiNative, http.StatusNotFound, "not_found", "unsupported_action", "Unsupported Gemini action: "+action)
		return
	}

	h.executePassthrough(w, r, protocol, modelName, ":"+action, skipBilling, forceStream)
}

func (h *Handler) HandlePassthrough(protocol, v1ResourcePath string, skipBilling bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.executePassthrough(w, r, protocol, "", v1ResourcePath, skipBilling, false)
	}
}

func (h *Handler) executePassthrough(
	w http.ResponseWriter,
	r *http.Request,
	ingressProtocol string,
	pathModel string,
	actionOrPath string,
	skipBilling bool,
	forceStream bool,
) {
	key, user, ok := h.authenticateRequest(w, r, ingressProtocol)
	if !ok {
		return
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, maxGatewayRequestBodyBytes+1))
	if err != nil {
		WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "read_error", "Failed to read request body")
		return
	}
	if len(bodyBytes) > maxGatewayRequestBodyBytes {
		WriteProtocolError(w, ingressProtocol, http.StatusRequestEntityTooLarge, "invalid_request_error", "payload_too_large", "Request body exceeds 32 MiB limit")
		return
	}

	var jsonBody map[string]any
	if len(bytes.TrimSpace(bodyBytes)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(bodyBytes))
		dec.UseNumber()
		if err := dec.Decode(&jsonBody); err != nil {
			WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "invalid_json", "Invalid JSON request body")
			return
		}
	} else {
		jsonBody = map[string]any{}
	}

	requestedModel := pathModel
	if requestedModel == "" {
		if m, ok := jsonBody["model"].(string); ok {
			requestedModel = strings.TrimSpace(m)
		}
	}
	resolveModel := requestedModel
	if forced := strings.TrimSpace(key.ForcedModel); forced != "" {
		resolveModel = forced
		if requestedModel == "" {
			requestedModel = forced
		}
	}
	if resolveModel == "" {
		WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "missing_model", "model field is required")
		return
	}

	// Optional group RPM rate check
	if user.PolicyGroup.RPMLimit > 0 && h.rateLimiter != nil {
		allowed, err := h.rateLimiter.Allow(r.Context(), fmt.Sprintf("rpm:user:%s", user.ID), user.PolicyGroup.RPMLimit, time.Minute)
		if err == nil && !allowed {
			WriteProtocolError(w, ingressProtocol, http.StatusTooManyRequests, "rate_limit_error", "rpm_limit_exceeded", "Requests per minute limit exceeded")
			return
		}
	}

	target, err := h.resolver.Resolve(r.Context(), *user.PolicyGroup, resolveModel)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrModelNotFound):
			WriteProtocolError(w, ingressProtocol, http.StatusNotFound, "not_found_error", "model_not_found", "Requested model not found")
		case errors.Is(err, domain.ErrModelNotAllowed):
			WriteProtocolError(w, ingressProtocol, http.StatusForbidden, "permission_error", "model_not_allowed", "Model is not permitted for your policy group")
		case errors.Is(err, domain.ErrNoHealthyTarget):
			WriteProtocolError(w, ingressProtocol, http.StatusServiceUnavailable, "api_error", "no_upstream_target", "No enabled upstream provider target available")
		default:
			WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "routing_error", "Failed to resolve model")
		}
		return
	}

	cfg, _ := h.settings.GetTyped(r.Context())
	effectiveLog := logging.Evaluate(cfg, *user.PolicyGroup, user)
	egressProtocol := target.ProviderInstance.AdapterType

	// Verify generation vs embedding protocol family compatibility.
	if IsGenerationProtocol(ingressProtocol) != IsGenerationProtocol(egressProtocol) ||
		IsEmbeddingProtocol(ingressProtocol) != IsEmbeddingProtocol(egressProtocol) {
		WriteProtocolError(
			w,
			ingressProtocol,
			http.StatusBadRequest,
			"invalid_request_error",
			"unsupported_protocol_family",
			fmt.Sprintf("Cannot route %s request to %s adapter", ingressProtocol, egressProtocol),
		)
		return
	}

	// Cross-protocol dispatch (ingress != egress)
	if egressProtocol != ingressProtocol {
		if skipBilling {
			h.executeCrossProtocolCountTokens(w, ingressProtocol, jsonBody, requestedModel)
			return
		}
		if IsEmbeddingProtocol(ingressProtocol) {
			h.executeCrossProtocolEmbeddings(w, r, cfg, effectiveLog, key, user, target, ingressProtocol, requestedModel, actionOrPath, bodyBytes, jsonBody)
			return
		}
		h.executeCrossProtocolGeneration(w, r, cfg, effectiveLog, key, user, target, ingressProtocol, requestedModel, forceStream, bodyBytes, jsonBody)
		return
	}

	// Same-protocol direct passthrough path.
	// If ingress is openai_responses and previous_response_id matches a router-stored state, expand history transparently.
	var passthroughCanonReq *CanonicalRequest
	if ingressProtocol == domain.ProtocolOpenAIResponses && !skipBilling {
		passthroughCanonReq, _ = decodeOpenAIResponsesRequest(jsonBody, requestedModel)
		if prevID := strings.TrimSpace(strField(jsonBody, "previous_response_id")); prevID != "" {
			if hist, herr := h.loadResponseState(r.Context(), prevID, user.ID); herr == nil {
				if len(hist.SystemPrompts) > 0 && strField(jsonBody, "instructions") == "" {
					jsonBody["instructions"] = strings.Join(hist.SystemPrompts, "\n\n")
				}
				merged := make([]CanonicalMessage, 0, len(hist.Messages)+len(passthroughCanonReq.Messages))
				merged = append(merged, hist.Messages...)
				merged = append(merged, passthroughCanonReq.Messages...)
				passthroughCanonReq.Messages = merged
				jsonBody["input"] = encodeCanonicalMessagesToResponsesInput(merged)
				delete(jsonBody, "previous_response_id")
			} else if strings.HasPrefix(prevID, "resp_air_") {
				WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "previous_response_not_found", "Unknown or expired previous_response_id")
				return
			}
		}
	}

	isStreaming := forceStream
	if streamFlag, ok := jsonBody["stream"].(bool); ok && streamFlag {
		isStreaming = true
	}

	var reservation *billing.Reservation
	if !skipBilling {
		estTokens := max(int64(1), int64(len(bodyBytes)/4))
		estUSD := billing.CalculateCostNanoUSD(domain.UsageTokens{InputTokens: estTokens}, target.UpstreamModel)
		estUSD = max(int64(1), estUSD)

		res, err := h.billingSvc.Reserve(r.Context(), billing.ReserveInput{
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
		reservation = res
	}

	// Rewrite model name for upstream without altering unrelated fields.
	outboundBody := bodyBytes
	switch ingressProtocol {
	case domain.ProtocolGeminiNative:
		// Model sits in URL path; keep JSON payload verbatim.
	case domain.ProtocolGeminiEmbeddings:
		modified := false
		if _, hasTopModel := jsonBody["model"]; hasTopModel {
			jsonBody["model"] = "models/" + target.UpstreamModel.UpstreamModelID
			modified = true
		}
		if reqs, okReqs := jsonBody["requests"].([]any); okReqs {
			for _, item := range reqs {
				if itemMap, okMap := item.(map[string]any); okMap {
					if _, hasSubModel := itemMap["model"]; hasSubModel {
						itemMap["model"] = "models/" + target.UpstreamModel.UpstreamModelID
						modified = true
					}
				}
			}
		}
		if modified {
			if b, err := json.Marshal(jsonBody); err == nil {
				outboundBody = b
			}
		}
	default:
		jsonBody["model"] = target.UpstreamModel.UpstreamModelID
		b, err := json.Marshal(jsonBody)
		if err != nil {
			if reservation != nil {
				_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
			}
			WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "marshal_error", "Failed to encode upstream request")
			return
		}
		outboundBody = b
	}

	upstreamURL, err := buildUpstreamURL(target.ProviderInstance.BaseURL, ingressProtocol, target.UpstreamModel.UpstreamModelID, actionOrPath, r.URL.RawQuery)
	if err != nil {
		if reservation != nil {
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		}
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "invalid_upstream_url", "Invalid provider base URL")
		return
	}

	ctxUpstream := r.Context()
	var cancelUpstream context.CancelFunc
	if !isStreaming {
		ctxUpstream, cancelUpstream = context.WithTimeout(ctxUpstream, h.upstreamTimeout)
		defer cancelUpstream()
	}

	upReq, err := http.NewRequestWithContext(ctxUpstream, http.MethodPost, upstreamURL, bytes.NewReader(outboundBody))
	if err != nil {
		if reservation != nil {
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		}
		WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "request_build_error", "Failed to create upstream request")
		return
	}

	prepareUpstreamHeaders(upReq, r.Header, target, cfg)
	_ = NewProviderAuth(target.ProviderInstance, target.Credentials).Apply(ctxUpstream, upReq)

	started := time.Now()
	reqID := uuid.NewString()

	resp, err := h.httpClient.Do(upReq)
	if err != nil {
		if reservation != nil {
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		}
		if !skipBilling {
			h.recordRequestLog(reqID, user.ID, key.ID, target, ingressProtocol, requestedModel, isStreaming, "error", http.StatusBadGateway, "upstream_unreachable", UsageResult{}, 0, int(time.Since(started).Milliseconds()), bodyRecordMeta{Reason: effectiveLog.Reason})
		}
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "upstream_error", "Upstream provider request failed")
		return
	}
	defer resp.Body.Close()

	copyResponseHeaders(w.Header(), resp.Header)

	isSSEOrStream := isStreaming || strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	captureStream := (!skipBilling && effectiveLog.ShouldLog) || (ingressProtocol == domain.ProtocolOpenAIResponses && !skipBilling)

	if isSSEOrStream && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		w.WriteHeader(resp.StatusCode)
		flusher, canFlush := w.(http.Flusher)
		acc := NewSSEUsageAccumulator(ingressProtocol)
		var capturedBuf bytes.Buffer
		buf := make([]byte, 4096)
		aborted := false

		for {
			n, readErr := resp.Body.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				acc.Write(chunk)
				if captureStream && capturedBuf.Len() < maxCapturedBodyBytes {
					remaining := maxCapturedBodyBytes - capturedBuf.Len()
					if len(chunk) > remaining {
						capturedBuf.Write(chunk[:remaining])
					} else {
						capturedBuf.Write(chunk)
					}
				}
				if _, writeErr := w.Write(chunk); writeErr != nil {
					aborted = true
					break
				}
				if canFlush {
					flusher.Flush()
				}
			}
			if readErr != nil {
				if readErr != io.EOF {
					aborted = true
				}
				break
			}
		}

		usageRes := acc.Finish()
		status := "success"
		if aborted || r.Context().Err() != nil {
			status = "aborted"
		}
		if status == "success" && ingressProtocol == domain.ProtocolOpenAIResponses && passthroughCanonReq != nil && capturedBuf.Len() > 0 {
			collector := NewStreamCollector("", requestedModel)
			_ = streamParseOpenAIResponses(bytes.NewReader(capturedBuf.Bytes()), func(ev CanonicalStreamEvent) error {
				collector.Observe(ev)
				return nil
			})
			cRes := collector.Result()
			if cRes.ID != "" {
				h.saveResponseState(context.Background(), cRes.ID, user.ID, cfg, passthroughCanonReq, cRes)
			}
		}
		h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, true, status, resp.StatusCode, "", usageRes, started, skipBilling, cfg, effectiveLog, string(bodyBytes), capturedBuf.String(), "")
		return
	}

	respBytes, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		if reservation != nil {
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		}
		if !skipBilling {
			h.recordRequestLog(reqID, user.ID, key.ID, target, ingressProtocol, requestedModel, isStreaming, "aborted", http.StatusBadGateway, "upstream_read_error", UsageResult{}, 0, int(time.Since(started).Milliseconds()), bodyRecordMeta{Reason: effectiveLog.Reason})
		}
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "upstream_read_error", "Failed reading upstream response")
		return
	}

	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBytes)

	status := "success"
	errCode := ""
	var usageRes UsageResult
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if !skipBilling {
			usageRes = ParseNonStreamingUsage(ingressProtocol, respBytes)
			if ingressProtocol == domain.ProtocolOpenAIResponses && passthroughCanonReq != nil {
				if cRes, derr := decodeOpenAIResponsesResponse(respBytes, requestedModel); derr == nil && cRes.ID != "" {
					h.saveResponseState(context.Background(), cRes.ID, user.ID, cfg, passthroughCanonReq, cRes)
				}
			}
		}
	} else {
		status = "error"
		errCode = fmt.Sprintf("upstream_http_%d", resp.StatusCode)
	}
	h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, isStreaming, status, resp.StatusCode, errCode, usageRes, started, skipBilling, cfg, effectiveLog, string(bodyBytes), string(respBytes), "")
}

func (h *Handler) finalizeCall(
	reqID string,
	userID uuid.UUID,
	keyID uuid.UUID,
	reservation *billing.Reservation,
	target routing.ResolvedTarget,
	ingressProtocol string,
	requestedModel string,
	isStreaming bool,
	status string,
	httpStatus int,
	errCode string,
	usageRes UsageResult,
	started time.Time,
	skipBilling bool,
	cfg domain.SystemSettings,
	effectiveLog domain.EffectiveLoggingPolicy,
	rawReqBody string,
	rawRespBody string,
	canonicalJSON string,
) {
	if skipBilling {
		return
	}
	var totalTokens, costNanoUSD int64
	if usageRes.Known {
		totalTokens = billing.SimpleSumTokens(usageRes.Tokens)
		costNanoUSD = billing.CalculateCostNanoUSD(usageRes.Tokens, target.UpstreamModel)
	}
	if reservation != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, totalTokens, costNanoUSD, usageRes.Known)
	}

	meta := bodyRecordMeta{Reason: effectiveLog.Reason}
	if effectiveLog.ShouldLog && h.recorder != nil {
		objKey, masked, expAt, err := h.recorder.Record(context.Background(), cfg, domain.StoredConversationPayload{
			RequestID:       reqID,
			IngressProtocol: ingressProtocol,
			EgressProtocol:  target.ProviderInstance.AdapterType,
			RequestedModel:  requestedModel,
			Stream:          isStreaming,
			Aborted:         status == "aborted",
			RequestBody:     rawReqBody,
			ResponseBody:    rawRespBody,
			CanonicalJSON:   canonicalJSON,
			RecordedAt:      time.Now().UTC(),
		})
		if err == nil && objKey != "" {
			meta.Logged = true
			meta.ObjectKey = objKey
			meta.Masked = masked
			meta.ExpiresAt = expAt
		}
	}

	h.recordRequestLog(
		reqID, userID, keyID, target, ingressProtocol, requestedModel,
		isStreaming, status, httpStatus, errCode, usageRes, costNanoUSD,
		int(time.Since(started).Milliseconds()), meta,
	)
}

func (h *Handler) recordRequestLog(
	reqID string,
	userID uuid.UUID,
	keyID uuid.UUID,
	target routing.ResolvedTarget,
	ingressProtocol string,
	requestedModel string,
	isStreaming bool,
	status string,
	httpStatus int,
	errCode string,
	usageRes UsageResult,
	costNanoUSD int64,
	latencyMS int,
	bodyMeta bodyRecordMeta,
) {
	usageStatus := "unknown"
	if usageRes.Known {
		usageStatus = "settled"
	}
	totalTok := billing.SimpleSumTokens(usageRes.Tokens)
	piID := target.ProviderInstance.ID
	kID := keyID
	_ = h.logs.InsertRequestLog(context.Background(), domain.RequestLog{
		RequestID:          reqID,
		UserID:             userID,
		APIKeyID:           &kID,
		IngressProtocol:    ingressProtocol,
		EgressProtocol:     target.ProviderInstance.AdapterType,
		RequestedModel:     requestedModel,
		VirtualModelName:   target.VirtualModel.Name,
		ProviderInstanceID: &piID,
		ProviderName:       target.ProviderInstance.Name,
		UpstreamModelID:    target.UpstreamModel.UpstreamModelID,
		Context1M:          target.Context1M,
		IsStreaming:        isStreaming,
		Status:             status,
		HTTPStatus:         httpStatus,
		ErrorCode:          errCode,
		UsageStatus:        usageStatus,
		InputTokens:        usageRes.Tokens.InputTokens,
		OutputTokens:       usageRes.Tokens.OutputTokens,
		CacheReadTokens:    usageRes.Tokens.CacheReadTokens,
		CacheWriteTokens:   usageRes.Tokens.CacheWriteTokens,
		ReasoningTokens:    usageRes.Tokens.ReasoningTokens,
		TotalTokens:        totalTok,
		CostNanoUSD:        costNanoUSD,
		PricingVersion:     target.UpstreamModel.PricingVersion,
		LatencyMS:          latencyMS,
		BodyLogged:         bodyMeta.Logged,
		BodyLogReason:      bodyMeta.Reason,
		BodyObjectKey:      bodyMeta.ObjectKey,
		BodyMasked:         bodyMeta.Masked,
		BodyExpiresAt:      bodyMeta.ExpiresAt,
	})
}

func buildUpstreamURL(baseURL, protocol, upstreamModelID, actionOrPath, rawQuery string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("invalid base_url")
	}

	basePath := strings.TrimRight(parsed.Path, "/")
	switch protocol {
	case domain.ProtocolGeminiNative, domain.ProtocolGeminiEmbeddings:
		escapedModel := url.PathEscape(upstreamModelID)
		if strings.HasSuffix(basePath, "/v1beta") {
			parsed.Path = basePath + "/models/" + escapedModel + actionOrPath
		} else {
			parsed.Path = basePath + "/v1beta/models/" + escapedModel + actionOrPath
		}
	default:
		if strings.HasSuffix(basePath, "/v1") {
			parsed.Path = basePath + actionOrPath
		} else {
			parsed.Path = basePath + "/v1" + actionOrPath
		}
	}

	// Preserve query parameters except client router key "?key=".
	if rawQuery != "" {
		q, err := url.ParseQuery(rawQuery)
		if err == nil {
			q.Del("key")
			parsed.RawQuery = q.Encode()
		}
	}
	return parsed.String(), nil
}

var hopByHopHeaders = map[string]struct{}{
	"connection":          {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailers":            {},
	"transfer-encoding":   {},
	"upgrade":             {},
	"host":                {},
	"content-length":      {},
}

func prepareUpstreamHeaders(upReq *http.Request, clientHeaders http.Header, target routing.ResolvedTarget, cfg domain.SystemSettings) {
	for k, vals := range clientHeaders {
		lk := strings.ToLower(k)
		if _, isHop := hopByHopHeaders[lk]; isHop {
			continue
		}
		// Never forward client auth credentials or cookies to upstream providers.
		if lk == "authorization" || lk == "x-api-key" || lk == "x-goog-api-key" || lk == "cookie" {
			continue
		}
		if lk == "anthropic-beta" {
			continue // handled cleanly below
		}
		for _, v := range vals {
			upReq.Header.Add(k, v)
		}
	}
	if upReq.Header.Get("Content-Type") == "" {
		upReq.Header.Set("Content-Type", "application/json")
	}

	// Apply provider instance custom extra headers
	for k, v := range target.ProviderInstance.ExtraHeaders {
		if k != "" {
			upReq.Header.Set(k, v)
		}
	}

	// Anthropic-specific headers & [1m] beta merging
	beta1M := strings.TrimSpace(cfg.Anthropic1MBetaHeader)
	if target.ProviderInstance.AdapterType == domain.ProtocolAnthropicMessages {
		if upReq.Header.Get("anthropic-version") == "" {
			upReq.Header.Set("anthropic-version", "2023-06-01")
		}
		betas := splitCommaHeaders(clientHeaders.Values("anthropic-beta"))
		if target.Context1M && beta1M != "" {
			betas = appendUniqueFold(betas, beta1M)
		}
		if len(betas) > 0 {
			upReq.Header.Set("anthropic-beta", strings.Join(betas, ","))
		}
	} else if beta1M != "" {
		// Non-Anthropic upstream: strip any 1M Anthropic beta flag if client passed it.
		var kept []string
		for _, b := range splitCommaHeaders(clientHeaders.Values("anthropic-beta")) {
			if !strings.EqualFold(b, beta1M) && !strings.HasPrefix(strings.ToLower(b), "context-1m") {
				kept = append(kept, b)
			}
		}
		if len(kept) > 0 {
			upReq.Header.Set("anthropic-beta", strings.Join(kept, ","))
		}
	}
}

func copyResponseHeaders(dst, src http.Header) {
	for k, vals := range src {
		lk := strings.ToLower(k)
		if _, isHop := hopByHopHeaders[lk]; isHop {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func splitCommaHeaders(vals []string) []string {
	var out []string
	for _, v := range vals {
		for _, part := range strings.Split(v, ",") {
			p := strings.TrimSpace(part)
			if p != "" {
				out = appendUniqueFold(out, p)
			}
		}
	}
	return out
}

func appendUniqueFold(slice []string, item string) []string {
	for _, existing := range slice {
		if strings.EqualFold(existing, item) {
			return slice
		}
	}
	return append(slice, item)
}
