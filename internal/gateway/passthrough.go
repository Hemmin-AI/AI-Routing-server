package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/codex"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/netguard"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const maxGatewayRequestBodyBytes = 32 << 20 // 32 MiB
const defaultReservedOutputTokens = 4096

type bodyRecordMeta struct {
	Logged     bool
	Reason     string
	ObjectKey  string
	Masked     bool
	ExpiresAt  *time.Time
	ResponseID string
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
	byokRepo        *repository.BYOKRepo
	keyRepo         *repository.APIKeyRepo
	codexMgr        *codex.Manager
	httpClient      *http.Client
	byokHTTPClient  *http.Client
	upstreamTimeout time.Duration
	byokPolicy      *netguard.Policy
	providerPolicy  *netguard.Policy
}

// WithPhase2 attaches the Phase 2 conversation body recorder and Responses API state store.
func (h *Handler) WithPhase2(recorder *logging.Recorder, states *repository.ResponseStateRepo, cipher storage.KeyCipher) *Handler {
	h.recorder = recorder
	h.states = states
	h.cipher = cipher
	return h
}

// WithPhase3 attaches BYOK repository and API key repository for BYOK attribution and key usage updates.
func (h *Handler) WithPhase3(byokRepo *repository.BYOKRepo, keyRepo *repository.APIKeyRepo) *Handler {
	h.byokRepo = byokRepo
	h.keyRepo = keyRepo
	return h
}

// WithCodexOAuth attaches the Codex OAuth token manager used to refresh
// credentials before proxying requests to the Codex backend.
func (h *Handler) WithCodexOAuth(mgr *codex.Manager) *Handler {
	h.codexMgr = mgr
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
	h := &Handler{
		authSvc:         authSvc,
		billingSvc:      billingSvc,
		resolver:        resolver,
		settings:        settings,
		logs:            logs,
		rateLimiter:     rateLimiter,
		upstreamTimeout: upstreamTimeout,
		byokPolicy:      netguard.DefaultPolicy(),
		providerPolicy:  netguard.DefaultPolicy(),
	}
	transport := &http.Transport{
		MaxIdleConns:          200,
		MaxIdleConnsPerHost:   50,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		DialContext:           h.dialUpstream,
	}
	h.httpClient = &http.Client{Transport: transport}
	byokTransport := &http.Transport{
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		DialContext:           h.dialUpstream,
	}
	h.byokHTTPClient = &http.Client{Transport: byokTransport}
	return h
}

type ctxKeyBYOKNetwork struct{}

// WithBYOKAllowedPrivateCIDRs allows BYOK targets to dial additional private
// CIDRs. Intended for tests; production keeps the strict public-only policy.
func (h *Handler) WithBYOKAllowedPrivateCIDRs(cidrs []string) *Handler {
	h.byokPolicy = netguard.NewPolicy(cidrs)
	return h
}

func (h *Handler) dialUpstream(ctx context.Context, network, addr string) (net.Conn, error) {
	if byok, _ := ctx.Value(ctxKeyBYOKNetwork{}).(bool); byok {
		policy := h.byokPolicy
		if policy == nil {
			policy = netguard.DefaultPolicy()
		}
		return policy.DialContext(ctx, network, addr)
	}
	policy := h.providerPolicy
	if policy == nil {
		policy = netguard.DefaultPolicy()
	}
	return policy.DialContext(ctx, network, addr)
}

// WithProviderAllowedPrivateCIDRs allows shared providers to dial additional
// private CIDRs (operator-controlled allowlist, primarily for internal
// gateways and tests). Production keeps the strict public-only policy.
func (h *Handler) WithProviderAllowedPrivateCIDRs(cidrs []string) *Handler {
	h.providerPolicy = netguard.NewPolicy(cidrs)
	return h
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
	key, user, ok := h.authenticateRequest(w, r, domain.ProtocolOpenAIChat)
	if !ok {
		return
	}
	names, err := h.resolver.ListAllowedModelsForUser(r.Context(), user, &key)
	if err != nil {
		WriteProtocolError(w, domain.ProtocolOpenAIChat, http.StatusInternalServerError, "api_error", "internal_error", "Failed to list models")
		return
	}
	type modelEntry struct {
		ID                        string   `json:"id"`
		Object                    string   `json:"object"`
		Created                   int64    `json:"created"`
		OwnedBy                   string   `json:"owned_by"`
		SupportedReasoningEfforts []string `json:"supported_reasoning_efforts,omitempty"`
		DefaultReasoningEffort    string   `json:"default_reasoning_effort,omitempty"`
	}
	caps := map[string]routing.ModelReasoningCapabilities{}
	byokMode := key.BYOKMode
	if byokMode == "" {
		byokMode = domain.BYOKModeAuto
	}
	if byokMode != domain.BYOKModeOnly && user.PolicyGroup != nil {
		caps = h.resolver.ReasoningCapabilitiesForGroup(r.Context(), *user.PolicyGroup)
	}
	nowUnix := time.Now().UTC().Unix()
	data := make([]modelEntry, 0, len(names))
	for _, name := range names {
		entry := modelEntry{
			ID:      name,
			Object:  "model",
			Created: nowUnix,
			OwnedBy: "ai-routing-server",
		}
		if c, ok := caps[name]; ok {
			entry.SupportedReasoningEfforts = c.SupportedReasoningEfforts
			entry.DefaultReasoningEffort = c.DefaultReasoningEffort
		}
		data = append(data, entry)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object": "list",
		"data":   data,
	})
}

func (h *Handler) HandleGeminiListModels(w http.ResponseWriter, r *http.Request) {
	key, user, ok := h.authenticateRequest(w, r, domain.ProtocolGeminiNative)
	if !ok {
		return
	}
	names, err := h.resolver.ListAllowedModelsForUser(r.Context(), user, &key)
	if err != nil {
		WriteProtocolError(w, domain.ProtocolGeminiNative, http.StatusInternalServerError, "api_error", "internal_error", "Failed to list models")
		return
	}
	type geminiModel struct {
		Name                       string   `json:"name"`
		DisplayName                string   `json:"displayName"`
		SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
	}
	items := make([]geminiModel, 0, len(names))
	for _, name := range names {
		items = append(items, geminiModel{
			Name:                       "models/" + name,
			DisplayName:                name,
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

// invalidModelName rejects model names containing NUL/control characters or
// invalid UTF-8 (PostgreSQL text columns cannot store NUL bytes).
func invalidModelName(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if r == 0 || (r < 0x20 && r != '\t') || r == 0x7f {
			return true
		}
	}
	return false
}

func isCountTokensAction(actionOrPath string) bool {
	return actionOrPath == "/messages/count_tokens" || actionOrPath == ":countTokens"
}

func decodeJSONBodyMap(raw []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func isRetryableFallbackStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
		529:
		return true
	default:
		return false
	}
}

func (h *Handler) doWithKeyPool(
	ctx context.Context,
	r *http.Request,
	target routing.ResolvedTarget,
	cfg domain.SystemSettings,
	upstreamURL string,
	outboundBody []byte,
) (*http.Response, error) {
	keys := target.KeyPool
	if target.ProviderInstance.AuthType != domain.AuthTypeAPIKey || len(keys) == 0 {
		keys = []string{""}
	}

	var lastResp *http.Response
	var lastErr error
	forceRefreshed := false
	for i, apiKey := range keys {
		pi := target.ProviderInstance
		creds := target.Credentials
		if pi.AuthType == domain.AuthTypeCodexOAuth && h.codexMgr != nil && !target.IsBYOK {
			freshPi, freshCreds, err := h.codexMgr.EnsureFresh(ctx, pi.ID)
			if err != nil {
				return nil, err
			}
			pi, creds = freshPi, freshCreds
		}
		for {
			upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, bytes.NewReader(outboundBody))
			if err != nil {
				return nil, err
			}
			prepareUpstreamHeaders(upReq, r.Header, target, cfg)
			_ = NewProviderAuthWithKey(pi, creds, apiKey).Apply(ctx, upReq)

			client := h.httpClient
			if target.IsBYOK && h.byokHTTPClient != nil {
				client = h.byokHTTPClient
			}
			resp, err := client.Do(upReq)
			if err != nil {
				lastErr = err
				// Network failure affects the host, not just one API key; stop key rotation and let provider fallback handle it.
				return nil, err
			}
			if resp.StatusCode == http.StatusUnauthorized && pi.AuthType == domain.AuthTypeCodexOAuth && h.codexMgr != nil && !target.IsBYOK && !forceRefreshed {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
				_ = resp.Body.Close()
				freshPi, freshCreds, rerr := h.codexMgr.ForceRefresh(ctx, pi.ID, creds.AccessToken)
				if rerr != nil {
					return nil, rerr
				}
				pi, creds = freshPi, freshCreds
				forceRefreshed = true
				continue
			}
			if resp.StatusCode == http.StatusTooManyRequests && i < len(keys)-1 {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
				_ = resp.Body.Close()
				lastResp = resp
				break
			}
			return resp, nil
		}
	}
	return lastResp, lastErr
}

type preparedAttempt struct {
	target                routing.ResolvedTarget
	mode                  string // "passthrough" | "cross_generation" | "cross_embeddings"
	upstreamURL           string
	outboundBody          []byte
	isStreaming           bool
	codexForcedStream     bool
	passthroughCanon      *CanonicalRequest
	crossCanonReq         *CanonicalRequest
	crossEmbedCanon       *CanonicalEmbeddingRequest
	responsesInputItems   []any
	responsesInstructions string
	sessionID             string
	sessionSource         string
	byokReservedTokens    int64
	byokReserveKeyID      uuid.UUID
	httpErrStatus         int
	httpErrType           string
	httpErrCode           string
	httpErrMsg            string
}

func (h *Handler) prepareAttempt(
	r *http.Request,
	target routing.ResolvedTarget,
	user domain.User,
	ingressProtocol string,
	requestedModel string,
	actionOrPath string,
	skipBilling bool,
	forceStream bool,
	bodyBytes []byte,
) (*preparedAttempt, bool) {
	egressProtocol := target.ProviderInstance.AdapterType
	if IsGenerationProtocol(ingressProtocol) != IsGenerationProtocol(egressProtocol) ||
		IsEmbeddingProtocol(ingressProtocol) != IsEmbeddingProtocol(egressProtocol) {
		return &preparedAttempt{
			target:        target,
			httpErrStatus: http.StatusBadRequest,
			httpErrType:   "invalid_request_error",
			httpErrCode:   "unsupported_protocol_family",
			httpErrMsg:    fmt.Sprintf("Cannot route %s request to %s adapter", ingressProtocol, egressProtocol),
		}, false
	}
	if isCountTokensAction(actionOrPath) && egressProtocol != ingressProtocol {
		return &preparedAttempt{
			target:        target,
			httpErrStatus: http.StatusBadRequest,
			httpErrType:   "invalid_request_error",
			httpErrCode:   "count_tokens_unsupported",
			httpErrMsg:    "count_tokens requires a same-protocol upstream adapter; refusing to send a generation request",
		}, false
	}

	jsonBody, err := decodeJSONBodyMap(bodyBytes)
	if err != nil {
		return &preparedAttempt{
			target:        target,
			httpErrStatus: http.StatusBadRequest,
			httpErrType:   "invalid_request_error",
			httpErrCode:   "invalid_json",
			httpErrMsg:    "Invalid JSON request body",
		}, false
	}
	var rawResponsesInput []any
	var rawResponsesInstructions string
	if ingressProtocol == domain.ProtocolOpenAIResponses {
		rawResponsesInput = extractResponsesRawInputItems(jsonBody["input"])
		rawResponsesInstructions = strField(jsonBody, "instructions")
	}

	// Cross-protocol embeddings
	if egressProtocol != ingressProtocol && IsEmbeddingProtocol(ingressProtocol) {
		var canonReq *CanonicalEmbeddingRequest
		if ingressProtocol == domain.ProtocolOpenAIEmbeddings {
			canonReq, err = decodeOpenAIEmbeddingRequest(jsonBody, requestedModel)
		} else {
			canonReq, err = decodeGeminiEmbeddingRequest(jsonBody, requestedModel, actionOrPath)
		}
		if err != nil {
			return &preparedAttempt{target: target, httpErrStatus: http.StatusBadRequest, httpErrType: "invalid_request_error", httpErrCode: "invalid_request", httpErrMsg: err.Error()}, false
		}
		if len(canonReq.UnsupportedFeatures) > 0 {
			if target.VirtualModel.UnsupportedFeaturePolicy != domain.UnsupportedPolicyStrip {
				return &preparedAttempt{target: target, httpErrStatus: http.StatusBadRequest, httpErrType: "invalid_request_error", httpErrCode: "unsupported_feature", httpErrMsg: (&UnsupportedFeatureError{Features: canonReq.UnsupportedFeatures}).Error()}, false
			}
			if len(canonReq.Inputs) == 0 {
				return &preparedAttempt{target: target, httpErrStatus: http.StatusBadRequest, httpErrType: "invalid_request_error", httpErrCode: "invalid_request", httpErrMsg: "No supported text inputs remain after stripping unsupported features"}, false
			}
		}
		canonReq.UpstreamModel = target.UpstreamModel.UpstreamModelID
		var outAction string
		var outBody []byte
		if egressProtocol == domain.ProtocolOpenAIEmbeddings {
			outAction = "/embeddings"
			outBody, err = encodeOpenAIEmbeddingRequest(canonReq)
		} else {
			outAction, outBody, err = encodeGeminiEmbeddingRequest(canonReq)
		}
		if err != nil {
			return &preparedAttempt{target: target, httpErrStatus: http.StatusInternalServerError, httpErrType: "api_error", httpErrCode: "encode_error", httpErrMsg: "Failed to encode upstream embedding request"}, false
		}
		upstreamURL, err := buildUpstreamURL(target.ProviderInstance.BaseURL, egressProtocol, target.UpstreamModel.UpstreamModelID, outAction, "", isCodexBackend(target.ProviderInstance))
		if err != nil {
			return &preparedAttempt{target: target, httpErrStatus: http.StatusBadGateway, httpErrType: "api_error", httpErrCode: "invalid_upstream_url", httpErrMsg: "Invalid provider base URL"}, false
		}
		return &preparedAttempt{
			target:          target,
			mode:            "cross_embeddings",
			upstreamURL:     upstreamURL,
			outboundBody:    outBody,
			isStreaming:     false,
			crossEmbedCanon: canonReq,
		}, true
	}

	// Cross-protocol generation
	if egressProtocol != ingressProtocol {
		canonReq, err := decodeGenerationRequest(ingressProtocol, jsonBody, requestedModel, forceStream)
		if err != nil {
			return &preparedAttempt{target: target, httpErrStatus: http.StatusBadRequest, httpErrType: "invalid_request_error", httpErrCode: "invalid_request", httpErrMsg: err.Error()}, false
		}
		canonReq.UpstreamModel = target.UpstreamModel.UpstreamModelID
		if canonReq.Reasoning != nil {
			effort := strings.TrimSpace(canonReq.Reasoning.Effort)
			if effort == "" && canonReq.Reasoning.BudgetTokens > 0 &&
				(egressProtocol == domain.ProtocolOpenAIChat || egressProtocol == domain.ProtocolOpenAIResponses) {
				effort = reasoningBudgetToEffort(canonReq.Reasoning)
			}
			if effort != "" {
				eff, rerr := validateReasoningEffortForTarget(effort, target.UpstreamModel)
				if rerr != nil {
					return &preparedAttempt{target: target, httpErrStatus: http.StatusBadRequest, httpErrType: "invalid_request_error", httpErrCode: "reasoning_effort_unsupported", httpErrMsg: rerr.Error()}, false
				}
				if canonReq.Reasoning.Effort != "" ||
					egressProtocol == domain.ProtocolOpenAIChat || egressProtocol == domain.ProtocolOpenAIResponses {
					canonReq.Reasoning.Effort = eff
				}
			}
		}

		responsesInputItems := rawResponsesInput
		responsesInstructions := rawResponsesInstructions
		if canonReq.PreviousResponseID != "" {
			hist, herr := h.loadResponseState(r.Context(), canonReq.PreviousResponseID, user.ID)
			if herr != nil {
				return &preparedAttempt{target: target, httpErrStatus: http.StatusBadRequest, httpErrType: "invalid_request_error", httpErrCode: "previous_response_not_found", httpErrMsg: "Unknown or expired previous_response_id"}, false
			}
			if ingressProtocol == domain.ProtocolOpenAIResponses {
				historyItems := hist.responsesTranscriptItems()
				combined := make([]any, 0, len(historyItems)+len(rawResponsesInput))
				combined = append(combined, historyItems...)
				combined = append(combined, rawResponsesInput...)
				responsesInputItems = combined
				if responsesInstructions == "" {
					responsesInstructions = hist.ResponsesInstructions
				}
			}
			if len(hist.SystemPrompts) > 0 && len(canonReq.SystemPrompts) == 0 {
				canonReq.SystemPrompts = append([]string(nil), hist.SystemPrompts...)
			}
			merged := make([]CanonicalMessage, 0, len(hist.Messages)+len(canonReq.Messages))
			merged = append(merged, hist.Messages...)
			merged = append(merged, canonReq.Messages...)
			canonReq.Messages = merged
		}

		if err := ApplyUnsupportedFeaturePolicy(canonReq, egressProtocol, target.VirtualModel.UnsupportedFeaturePolicy); err != nil {
			return &preparedAttempt{target: target, httpErrStatus: http.StatusBadRequest, httpErrType: "invalid_request_error", httpErrCode: "unsupported_feature", httpErrMsg: err.Error()}, false
		}

		codexResponses := isCodexBackend(target.ProviderInstance) && egressProtocol == domain.ProtocolOpenAIResponses
		encodeReq := canonReq
		if codexResponses {
			// The Codex backend only accepts streaming Responses requests with store=false.
			clone := *canonReq
			clone.Stream = true
			clone.StoreState = false
			encodeReq = &clone
		}
		outAction, outQuery, outBody, err := encodeGenerationRequest(egressProtocol, encodeReq)
		if err != nil {
			return &preparedAttempt{target: target, httpErrStatus: http.StatusInternalServerError, httpErrType: "api_error", httpErrCode: "encode_error", httpErrMsg: "Failed to encode upstream request"}, false
		}
		if codexResponses {
			outBody = sanitizeCodexResponsesBody(outBody)
		}
		upstreamURL, err := buildUpstreamURL(target.ProviderInstance.BaseURL, egressProtocol, target.UpstreamModel.UpstreamModelID, outAction, outQuery, isCodexBackend(target.ProviderInstance))
		if err != nil {
			return &preparedAttempt{target: target, httpErrStatus: http.StatusBadGateway, httpErrType: "api_error", httpErrCode: "invalid_upstream_url", httpErrMsg: "Invalid provider base URL"}, false
		}
		return &preparedAttempt{
			target:                target,
			mode:                  "cross_generation",
			upstreamURL:           upstreamURL,
			outboundBody:          outBody,
			isStreaming:           canonReq.Stream,
			codexForcedStream:     codexResponses && !canonReq.Stream,
			crossCanonReq:         canonReq,
			responsesInputItems:   responsesInputItems,
			responsesInstructions: responsesInstructions,
		}, true
	}

	// Same-protocol direct passthrough
	var passthroughCanonReq *CanonicalRequest
	responsesInputItems := rawResponsesInput
	responsesInstructions := rawResponsesInstructions
	if ingressProtocol == domain.ProtocolOpenAIResponses && !skipBilling {
		passthroughCanonReq, _ = decodeOpenAIResponsesRequest(jsonBody, requestedModel)
		if prevID := strings.TrimSpace(strField(jsonBody, "previous_response_id")); prevID != "" {
			// Codex backend is stateless (store=false); reconstruct history locally
			// even for upstream-assigned response IDs.
			isLocalID := strings.HasPrefix(prevID, "resp_air_") || isCodexBackend(target.ProviderInstance)
			if hist, herr := h.loadResponseState(r.Context(), prevID, user.ID); herr == nil {
				historyItems := hist.responsesTranscriptItems()
				combined := make([]any, 0, len(historyItems)+len(rawResponsesInput))
				combined = append(combined, historyItems...)
				combined = append(combined, rawResponsesInput...)
				responsesInputItems = combined
				if responsesInstructions == "" {
					responsesInstructions = hist.ResponsesInstructions
				}
				if isLocalID {
					// Local router-generated history must be reconstructed for the
					// stateless upstream, preserving original Responses items/order.
					if responsesInstructions != "" && strField(jsonBody, "instructions") == "" {
						jsonBody["instructions"] = responsesInstructions
					}
					jsonBody["input"] = combined
					delete(jsonBody, "previous_response_id")
					if !hist.hasRawResponsesTranscript() {
						if len(hist.SystemPrompts) > 0 && strField(jsonBody, "instructions") == "" {
							jsonBody["instructions"] = strings.Join(hist.SystemPrompts, "\n\n")
						}
						merged := make([]CanonicalMessage, 0, len(hist.Messages)+len(passthroughCanonReq.Messages))
						merged = append(merged, hist.Messages...)
						merged = append(merged, passthroughCanonReq.Messages...)
						passthroughCanonReq.Messages = merged
						jsonBody["input"] = encodeCanonicalMessagesToResponsesInput(merged)
					}
				}
				// Upstream-native response IDs are kept intact so the Responses
				// upstream can reference its own previous response directly.
			} else {
				// The response state is not owned by the caller (or expired). Do not
				// forward an ID that belongs to another tenant to the shared upstream.
				return &preparedAttempt{target: target, httpErrStatus: http.StatusBadRequest, httpErrType: "invalid_request_error", httpErrCode: "previous_response_not_found", httpErrMsg: "Unknown or expired previous_response_id"}, false
			}
		}
	}

	if err := normalizePassthroughReasoningEffort(ingressProtocol, jsonBody, target.UpstreamModel); err != nil {
		return &preparedAttempt{target: target, httpErrStatus: http.StatusBadRequest, httpErrType: "invalid_request_error", httpErrCode: "reasoning_effort_unsupported", httpErrMsg: err.Error()}, false
	}

	isStreaming := forceStream
	if streamFlag, ok := jsonBody["stream"].(bool); ok && streamFlag {
		isStreaming = true
	}
	codexResponses := isCodexBackend(target.ProviderInstance) && ingressProtocol == domain.ProtocolOpenAIResponses
	codexForcedStream := codexResponses && !isStreaming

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
			if b, merr := json.Marshal(jsonBody); merr == nil {
				outboundBody = b
			}
		}
	default:
		jsonBody["model"] = target.UpstreamModel.UpstreamModelID
		if codexResponses {
			// The Codex backend requires stream=true and store=false and rejects
			// unsupported sampling parameters such as temperature/top_p.
			jsonBody["store"] = false
			jsonBody["stream"] = true
		}
		if ingressProtocol == domain.ProtocolOpenAIChat && isStreaming {
			opts, _ := jsonBody["stream_options"].(map[string]any)
			if opts == nil {
				opts = map[string]any{}
			}
			opts["include_usage"] = true
			jsonBody["stream_options"] = opts
		}
		b, merr := json.Marshal(jsonBody)
		if merr != nil {
			return &preparedAttempt{target: target, httpErrStatus: http.StatusInternalServerError, httpErrType: "api_error", httpErrCode: "marshal_error", httpErrMsg: "Failed to encode upstream request"}, false
		}
		if codexResponses {
			b = sanitizeCodexResponsesBody(b)
		}
		outboundBody = b
	}

	upstreamURL, err := buildUpstreamURL(target.ProviderInstance.BaseURL, ingressProtocol, target.UpstreamModel.UpstreamModelID, actionOrPath, r.URL.RawQuery, isCodexBackend(target.ProviderInstance))
	if err != nil {
		return &preparedAttempt{target: target, httpErrStatus: http.StatusBadGateway, httpErrType: "api_error", httpErrCode: "invalid_upstream_url", httpErrMsg: "Invalid provider base URL"}, false
	}

	return &preparedAttempt{
		target:                target,
		mode:                  "passthrough",
		upstreamURL:           upstreamURL,
		outboundBody:          outboundBody,
		isStreaming:           isStreaming,
		codexForcedStream:     codexForcedStream,
		passthroughCanon:      passthroughCanonReq,
		responsesInputItems:   responsesInputItems,
		responsesInstructions: responsesInstructions,
	}, true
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
	bodyBytes, ok := readGatewayBody(w, r, ingressProtocol)
	if !ok {
		return
	}
	h.executeResolved(w, r, key, user, ingressProtocol, pathModel, actionOrPath, skipBilling, false, forceStream, bodyBytes)
}

func readGatewayBody(w http.ResponseWriter, r *http.Request, protocol string) ([]byte, bool) {
	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, maxGatewayRequestBodyBytes+1))
	if err != nil {
		WriteProtocolError(w, protocol, http.StatusBadRequest, "invalid_request_error", "read_error", "Failed to read request body")
		return nil, false
	}
	if len(bodyBytes) > maxGatewayRequestBodyBytes {
		WriteProtocolError(w, protocol, http.StatusRequestEntityTooLarge, "invalid_request_error", "payload_too_large", "Request body exceeds 32 MiB limit")
		return nil, false
	}
	return bodyBytes, true
}

func requestedMaxOutputTokens(protocol string, jsonBody map[string]any, prep *preparedAttempt) int64 {
	if prep != nil && prep.crossCanonReq != nil && prep.crossCanonReq.MaxTokens != nil {
		return max(int64(0), *prep.crossCanonReq.MaxTokens)
	}
	if jsonBody == nil {
		return 0
	}
	switch protocol {
	case domain.ProtocolOpenAIChat:
		if v := int64Field(jsonBody, "max_completion_tokens"); v > 0 {
			return v
		}
		return max(int64(0), int64Field(jsonBody, "max_tokens"))
	case domain.ProtocolOpenAIResponses:
		return max(int64(0), int64Field(jsonBody, "max_output_tokens"))
	case domain.ProtocolAnthropicMessages:
		return max(int64(0), int64Field(jsonBody, "max_tokens"))
	case domain.ProtocolGeminiNative:
		if gc, ok := jsonBody["generationConfig"].(map[string]any); ok {
			return max(int64(0), int64Field(gc, "maxOutputTokens"))
		}
	}
	return 0
}

// PlaygroundChat executes an OpenAI Chat Completions request for an
// authenticated user (session-based playground) through the normal
// routing/translation pipeline. It enforces policy group quota/top-up balances,
// allowed models, RPM limits, and standard request logging, but runs without a
// router API key (sub-limits are not applied).
func (h *Handler) PlaygroundChat(w http.ResponseWriter, r *http.Request, user domain.User, bodyBytes []byte) {
	if user.PolicyGroup == nil {
		WriteProtocolError(w, domain.ProtocolOpenAIChat, http.StatusForbidden, "permission_error", "no_policy_group", "User has no policy group")
		return
	}
	if len(bodyBytes) > maxGatewayRequestBodyBytes {
		WriteProtocolError(w, domain.ProtocolOpenAIChat, http.StatusRequestEntityTooLarge, "invalid_request_error", "payload_too_large", "Request body exceeds 32 MiB limit")
		return
	}
	decoded, err := decodeJSONBodyMap(bodyBytes)
	if err != nil {
		WriteProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request_error", "invalid_json", "Invalid JSON request body")
		return
	}
	// Ensure OpenAI-compatible streaming upstreams include final usage so
	// playground calls are settled against the requester's quota/top-up balance.
	if stream, _ := decoded["stream"].(bool); stream {
		opts, _ := decoded["stream_options"].(map[string]any)
		if opts == nil {
			opts = map[string]any{}
		}
		opts["include_usage"] = true
		decoded["stream_options"] = opts
		if updated, merr := json.Marshal(decoded); merr == nil {
			bodyBytes = updated
		}
	}
	key := domain.APIKey{ID: uuid.Nil, Status: "active", BYOKMode: domain.BYOKModeSharedOnly}
	h.executeResolved(w, r, key, user, domain.ProtocolOpenAIChat, "", "/chat/completions", false, false, false, bodyBytes)
}

func (h *Handler) executeResolved(
	w http.ResponseWriter,
	r *http.Request,
	key domain.APIKey,
	user domain.User,
	ingressProtocol string,
	pathModel string,
	actionOrPath string,
	skipBilling bool,
	playground bool,
	forceStream bool,
	bodyBytes []byte,
) {
	jsonBody, err := decodeJSONBodyMap(bodyBytes)
	if err != nil {
		WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "invalid_json", "Invalid JSON request body")
		return
	}

	// Re-validate the API key and account state after the request body has been
	// read so a revocation or disable during body upload is still enforced.
	if !playground && h.authSvc != nil {
		if rawKey := auth.ExtractAPIKey(r); rawKey != "" {
			refreshedKey, refreshedUser, aerr := h.authSvc.AuthenticateAPIKey(r.Context(), rawKey)
			if aerr != nil {
				WriteProtocolError(w, ingressProtocol, http.StatusUnauthorized, "authentication_error", "invalid_api_key", "Invalid or inactive router API key")
				return
			}
			key = refreshedKey
			user = refreshedUser
		}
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
	if invalidModelName(requestedModel) || invalidModelName(resolveModel) {
		WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "invalid_model", "model field contains invalid characters")
		return
	}

	// Optional group RPM rate check
	if !playground && user.PolicyGroup.RPMLimit > 0 && h.rateLimiter != nil {
		allowed, err := h.rateLimiter.Allow(r.Context(), fmt.Sprintf("rpm:user:%s", user.ID), user.PolicyGroup.RPMLimit, time.Minute)
		if err == nil && !allowed {
			WriteProtocolError(w, ingressProtocol, http.StatusTooManyRequests, "rate_limit_error", "rpm_limit_exceeded", "Requests per minute limit exceeded")
			return
		}
	}

	candidates, err := h.resolver.ResolveCandidates(r.Context(), user, key, resolveModel)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrBYOKDisabled):
			WriteProtocolError(w, ingressProtocol, http.StatusForbidden, "permission_error", "byok_disabled", "BYOK is disabled by administrator")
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

	isCountTokens := isCountTokensAction(actionOrPath)
	// Cross-protocol count_tokens fast path
	if isCountTokens && candidates[0].ProviderInstance.AdapterType != ingressProtocol {
		if IsGenerationProtocol(ingressProtocol) != IsGenerationProtocol(candidates[0].ProviderInstance.AdapterType) {
			WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "unsupported_protocol_family",
				fmt.Sprintf("Cannot route %s request to %s adapter", ingressProtocol, candidates[0].ProviderInstance.AdapterType))
			return
		}
		h.executeCrossProtocolCountTokens(w, ingressProtocol, jsonBody, requestedModel)
		return
	}

	started := time.Now()
	reqID := uuid.NewString()
	session := h.resolveSession(r, ingressProtocol, jsonBody, user.ID, key.ID).normalized()

	var (
		sharedReservation *billing.Reservation
		winningAttempt    *preparedAttempt
		winningResp       *http.Response
		fallbackAttempts  int
		lastNetErr        error
		lastPrepErr       *preparedAttempt
		lastCandidate     routing.ResolvedTarget
	)

	releaseSharedReservation := func() {
		if sharedReservation != nil {
			_ = h.billingSvc.Settle(context.Background(), sharedReservation, 0, 0, false)
			sharedReservation = nil
		}
	}

	// Candidate + key-pool retry loop — runs strictly BEFORE any headers/bytes are sent to the client.
	for idx, cand := range candidates {
		lastCandidate = cand

		// Never transform a count_tokens request into a generation request when
		// falling back to a provider with a different adapter protocol.
		if isCountTokens && cand.ProviderInstance.AdapterType != ingressProtocol {
			if IsGenerationProtocol(ingressProtocol) != IsGenerationProtocol(cand.ProviderInstance.AdapterType) {
				releaseSharedReservation()
				WriteProtocolError(w, ingressProtocol, http.StatusBadRequest, "invalid_request_error", "unsupported_protocol_family",
					fmt.Sprintf("Cannot route %s request to %s adapter", ingressProtocol, cand.ProviderInstance.AdapterType))
				return
			}
			releaseSharedReservation()
			h.executeCrossProtocolCountTokens(w, ingressProtocol, jsonBody, requestedModel)
			return
		}

		prep, ok := h.prepareAttempt(r, cand, user, ingressProtocol, requestedModel, actionOrPath, skipBilling, forceStream, bodyBytes)
		if prep != nil {
			prep.sessionID = session.ID
			prep.sessionSource = session.Source
		}
		if !ok {
			lastPrepErr = prep
			// If this is a client payload error (like invalid JSON or unknown previous_response_id) or single candidate, stop immediately.
			if idx == len(candidates)-1 || (prep.httpErrCode != "unsupported_feature" && prep.httpErrCode != "invalid_upstream_url" && prep.httpErrCode != "reasoning_effort_unsupported" && prep.httpErrCode != "count_tokens_unsupported") {
				releaseSharedReservation()
				WriteProtocolError(w, ingressProtocol, prep.httpErrStatus, prep.httpErrType, prep.httpErrCode, prep.httpErrMsg)
				return
			}
			fallbackAttempts++
			continue
		}

		// Billing / sub-limit check BEFORE contacting upstream
		if !skipBilling && !playground {
			// Estimate from the actual outbound request so server-side history
			// merged from previous_response_id is included.
			estimateBody := bodyBytes
			if len(prep.outboundBody) > len(estimateBody) {
				estimateBody = prep.outboundBody
			}
			inputTokens := max(int64(1), int64(len(estimateBody)/4))
			if prep.crossCanonReq != nil {
				inputTokens = max(int64(1), EstimateTokens(prep.crossCanonReq))
			}
			estUsage := domain.UsageTokens{InputTokens: inputTokens}
			estTokens := inputTokens
			if IsEmbeddingProtocol(ingressProtocol) {
				estUsage = domain.UsageTokens{EmbeddingTokens: inputTokens}
			} else {
				maxOut := requestedMaxOutputTokens(ingressProtocol, jsonBody, prep)
				if maxOut <= 0 {
					// No client-supplied cap: reserve a conservative default output
					// budget so the reservation covers typical generation.
					maxOut = defaultReservedOutputTokens
				}
				estUsage.OutputTokens = maxOut
				estTokens += maxOut
			}
			estUSD := max(int64(1), billing.CalculateCostNanoUSD(estUsage, cand.UpstreamModel))

			if cand.IsBYOK {
				// BYOK calls NEVER deduct group quota or personal top-up balance (docs/auth-and-accounts.md).
				// Only enforce optional per-API-key sub-limit if the user set one on this router key.
				if key.SubLimitMode == domain.SubLimitUSD {
					// BYOK targets have no router pricing, so a per-key USD sub-limit
					// cannot be accounted for; fail closed instead of allowing it.
					releaseSharedReservation()
					WriteProtocolError(w, ingressProtocol, http.StatusTooManyRequests, "rate_limit_error", "insufficient_quota", "API key USD sub-limit cannot be enforced for BYOK requests")
					return
				}
				if key.SubLimitMode == domain.SubLimitTokens {
					if h.keyRepo != nil && key.ID != uuid.Nil {
						if rerr := h.keyRepo.ReserveSubLimit(r.Context(), key.ID, estTokens); rerr != nil {
							releaseSharedReservation()
							if errors.Is(rerr, domain.ErrQuotaExceeded) {
								WriteProtocolError(w, ingressProtocol, http.StatusTooManyRequests, "rate_limit_error", "insufficient_quota", "API key token sub-limit exceeded")
								return
							}
							WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "billing_error", "Failed to check API key sub-limit")
							return
						}
						prep.byokReservedTokens = estTokens
						prep.byokReserveKeyID = key.ID
					} else if key.UsedTokens >= key.SubLimitValue || key.UsedTokens+estTokens > key.SubLimitValue {
						releaseSharedReservation()
						WriteProtocolError(w, ingressProtocol, http.StatusTooManyRequests, "rate_limit_error", "insufficient_quota", "API key token sub-limit exceeded")
						return
					}
				}
			} else {
				// Re-estimate and refresh the shared reservation for every fallback
				// candidate so a pricier target cannot exceed remaining quota.
				releaseSharedReservation()
				res, rerr := h.billingSvc.Reserve(r.Context(), billing.ReserveInput{
					User:             user,
					APIKey:           key,
					EstimatedTokens:  estTokens,
					EstimatedNanoUSD: estUSD,
				})
				if rerr != nil {
					if errors.Is(rerr, billing.ErrAPIKeyLimitExceeded) {
						WriteProtocolError(w, ingressProtocol, http.StatusTooManyRequests, "rate_limit_error", "insufficient_quota", "API key usage limit exceeded")
						return
					}
					if errors.Is(rerr, domain.ErrQuotaExceeded) {
						if idx < len(candidates)-1 {
							fallbackAttempts++
							continue
						}
						WriteProtocolError(w, ingressProtocol, http.StatusTooManyRequests, "rate_limit_error", "insufficient_quota", "Quota or balance exceeded")
						return
					}
					WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "billing_error", "Failed to check quota")
					return
				}
				sharedReservation = res
			}
		}

		ctxUpstream := r.Context()
		if cand.IsBYOK {
			ctxUpstream = context.WithValue(ctxUpstream, ctxKeyBYOKNetwork{}, true)
		}
		// Apply an absolute timeout to both streaming and non-streaming upstream
		// requests so a stream cannot stay in flight (or hold a reservation) forever.
		ctxUpstream, cancelUpstream := context.WithTimeout(ctxUpstream, h.upstreamTimeout)

		resp, doErr := h.doWithKeyPool(ctxUpstream, r, cand, cfg, prep.upstreamURL, prep.outboundBody)
		if doErr != nil {
			if cancelUpstream != nil {
				cancelUpstream()
			}
			h.releaseBYOKReservation(prep)
			lastNetErr = doErr
			if idx < len(candidates)-1 {
				fallbackAttempts++
				continue
			}
			break
		}

		if isRetryableFallbackStatus(resp.StatusCode) && idx < len(candidates)-1 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			if cancelUpstream != nil {
				cancelUpstream()
			}
			h.releaseBYOKReservation(prep)
			fallbackAttempts++
			continue
		}

		// Commit to this candidate and response (defer cancel when function returns).
		if cancelUpstream != nil {
			defer cancelUpstream()
		}
		winningAttempt = prep
		winningResp = resp
		break
	}

	if winningResp == nil || winningAttempt == nil {
		releaseSharedReservation()
		if lastPrepErr != nil && lastNetErr == nil {
			WriteProtocolError(w, ingressProtocol, lastPrepErr.httpErrStatus, lastPrepErr.httpErrType, lastPrepErr.httpErrCode, lastPrepErr.httpErrMsg)
			return
		}
		if !skipBilling && !playground {
			h.recordRequestLog(reqID, user.ID, key.ID, lastCandidate, ingressProtocol, requestedModel, forceStream, "error", http.StatusBadGateway, "upstream_unreachable", UsageResult{}, 0, int(time.Since(started).Milliseconds()), bodyRecordMeta{Reason: effectiveLog.Reason}, fallbackAttempts, session.ID, session.Source)
		}
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "upstream_error", "Upstream provider request failed")
		return
	}
	defer winningResp.Body.Close()

	// If a shared reservation was held from an earlier failed shared primary, but a BYOK fallback won,
	// release the shared reservation immediately so BYOK spends 0 shared quota/balance.
	activeReservation := sharedReservation
	if winningAttempt.target.IsBYOK && sharedReservation != nil {
		releaseSharedReservation()
		activeReservation = nil
	}

	switch winningAttempt.mode {
	case "cross_embeddings":
		h.deliverCrossProtocolEmbeddings(w, r, cfg, effectiveLog, key, user, activeReservation, winningAttempt, winningResp, ingressProtocol, requestedModel, bodyBytes, reqID, started, fallbackAttempts, skipBilling, playground)
		return
	case "cross_generation":
		h.deliverCrossProtocolGeneration(w, r, cfg, effectiveLog, key, user, activeReservation, winningAttempt, winningResp, ingressProtocol, requestedModel, bodyBytes, reqID, started, fallbackAttempts, skipBilling, playground)
		return
	}

	// Same-protocol passthrough response delivery
	target := winningAttempt.target
	if winningAttempt.codexForcedStream && winningResp.StatusCode >= 200 && winningResp.StatusCode < 300 {
		// Client requested a non-streaming Responses reply, but the Codex backend
		// requires stream=true. Collect the SSE stream and return JSON.
		h.deliverCodexForcedStreamJSON(w, cfg, effectiveLog, key, user, activeReservation, winningAttempt, winningResp, ingressProtocol, requestedModel, bodyBytes, reqID, started, fallbackAttempts, skipBilling, playground, session.ID, session.Source)
		return
	}
	copyResponseHeaders(w.Header(), winningResp.Header)

	isSSEOrStream := winningAttempt.isStreaming || strings.Contains(strings.ToLower(winningResp.Header.Get("Content-Type")), "text/event-stream")
	captureStream := (!skipBilling && !playground && effectiveLog.ShouldLog) || (ingressProtocol == domain.ProtocolOpenAIResponses && !skipBilling && !playground)

	if isSSEOrStream && winningResp.StatusCode >= 200 && winningResp.StatusCode < 300 {
		w.WriteHeader(winningResp.StatusCode)
		flusher, canFlush := w.(http.Flusher)
		acc := NewSSEUsageAccumulator(ingressProtocol)
		var capturedBuf bytes.Buffer
		buf := make([]byte, 4096)
		aborted := false
		streamLimitExceeded := false
		var streamedBytes int64

		for {
			n, readErr := winningResp.Body.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				streamedBytes += int64(n)
				acc.Write(chunk)
				if acc.Err() != nil {
					streamLimitExceeded = true
					break
				}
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
		errCode := ""
		if streamLimitExceeded {
			status = "error"
			errCode = "upstream_stream_error"
		} else if aborted || r.Context().Err() != nil {
			status = "aborted"
			if r.Context().Err() != nil {
				errCode = "client_aborted"
			}
		}
		if status == "aborted" && !usageRes.Known {
			// Bill conservatively for output already streamed before the client
			// disconnected rather than releasing the reservation at partial usage.
			usageRes = estimateAbortedStreamUsage(max(int64(1), int64(len(bodyBytes)/4)), streamedBytes)
		}
		respStateID := ""
		if !playground && status == "success" && ingressProtocol == domain.ProtocolOpenAIResponses && winningAttempt.passthroughCanon != nil && capturedBuf.Len() > 0 {
			collector := NewStreamCollector("", requestedModel)
			parseErr := streamParseOpenAIResponses(bytes.NewReader(capturedBuf.Bytes()), func(ev CanonicalStreamEvent) error {
				return collector.Observe(ev)
			})
			if parseErr != nil {
				if errors.Is(parseErr, ErrStreamLimitExceeded) {
					status = "error"
					errCode = "upstream_stream_error"
				} else {
					status = "error"
					errCode = "upstream_stream_error"
					var decodeErr *StreamDecodeError
					if errors.As(parseErr, &decodeErr) {
						errCode = "stream_parse_error"
					}
				}
			} else {
				cRes := collector.Result()
				if cRes.ID != "" {
					respStateID = cRes.ID
					outItems := extractResponsesStreamOutputItems(capturedBuf.Bytes())
					if len(outItems) == 0 {
						outItems = responsesOutputItemsFromCanonical(cRes)
					}
					h.saveResponseStateRaw(context.Background(), cRes.ID, user.ID, cfg, winningAttempt.passthroughCanon, cRes, winningAttempt.responsesInputItems, outItems, winningAttempt.responsesInstructions, session.ID)
				}
			}
		}
		h.finalizeCall(reqID, user.ID, key.ID, activeReservation, target, ingressProtocol, requestedModel, true, status, winningResp.StatusCode, errCode, usageRes, started, skipBilling || playground, cfg, effectiveLog, string(bodyBytes), capturedBuf.String(), "", fallbackAttempts, session.ID, session.Source, winningAttempt.byokReservedTokens, respStateID)
		return
	}

	respBytes, readErr := readLimitedUpstreamBody(winningResp.Body)
	if readErr != nil {
		if activeReservation != nil {
			_ = h.billingSvc.Settle(context.Background(), activeReservation, 0, 0, false)
			h.releaseBYOKReservation(winningAttempt)
		}
		errStatus := "aborted"
		errCode := "upstream_read_error"
		if errors.Is(readErr, errUpstreamResponseTooLarge) {
			errStatus = "error"
			errCode = "upstream_response_too_large"
		}
		if !skipBilling && !playground {
			h.recordRequestLog(reqID, user.ID, key.ID, target, ingressProtocol, requestedModel, winningAttempt.isStreaming, errStatus, http.StatusBadGateway, errCode, UsageResult{}, 0, int(time.Since(started).Milliseconds()), bodyRecordMeta{Reason: effectiveLog.Reason}, fallbackAttempts, session.ID, session.Source)
		}
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", errCode, "Failed reading upstream response")
		return
	}

	w.WriteHeader(winningResp.StatusCode)
	_, _ = w.Write(respBytes)

	status := "success"
	errCode := ""
	var usageRes UsageResult
	respStateID := ""
	if winningResp.StatusCode >= 200 && winningResp.StatusCode < 300 {
		if !skipBilling && !playground {
			usageRes = ParseNonStreamingUsage(ingressProtocol, respBytes)
			if ingressProtocol == domain.ProtocolOpenAIResponses && winningAttempt.passthroughCanon != nil {
				if cRes, derr := decodeOpenAIResponsesResponse(respBytes, requestedModel); derr == nil && cRes.ID != "" {
					respStateID = cRes.ID
					outItems := extractResponsesOutputItemsFromJSON(respBytes)
					if len(outItems) == 0 {
						outItems = responsesOutputItemsFromCanonical(cRes)
					}
					h.saveResponseStateRaw(context.Background(), cRes.ID, user.ID, cfg, winningAttempt.passthroughCanon, cRes, winningAttempt.responsesInputItems, outItems, winningAttempt.responsesInstructions, session.ID)
				}
			}
		}
	} else {
		status = "error"
		errCode = fmt.Sprintf("upstream_http_%d", winningResp.StatusCode)
	}
	h.finalizeCall(reqID, user.ID, key.ID, activeReservation, target, ingressProtocol, requestedModel, winningAttempt.isStreaming, status, winningResp.StatusCode, errCode, usageRes, started, skipBilling || playground, cfg, effectiveLog, string(bodyBytes), string(respBytes), "", fallbackAttempts, session.ID, session.Source, winningAttempt.byokReservedTokens, respStateID)
}

func (h *Handler) releaseBYOKReservation(prep *preparedAttempt) {
	if prep == nil || prep.byokReservedTokens <= 0 || h.keyRepo == nil || prep.byokReserveKeyID == uuid.Nil {
		return
	}
	_ = h.keyRepo.ReleaseSubLimit(context.Background(), prep.byokReserveKeyID, prep.byokReservedTokens)
	prep.byokReservedTokens = 0
}

// deliverCodexForcedStreamJSON collects a forced Codex SSE stream and returns a
// non-streaming Responses JSON payload to the client.
func (h *Handler) deliverCodexForcedStreamJSON(
	w http.ResponseWriter,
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
	sessionID string,
	sessionSource string,
) {
	target := attempt.target
	collector := NewStreamCollector("", requestedModel)
	if streamErr := streamParseOpenAIResponses(resp.Body, collector.Observe); streamErr != nil {
		if reservation != nil {
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		}
		h.releaseBYOKReservation(attempt)
		WriteProtocolError(w, ingressProtocol, http.StatusBadGateway, "api_error", "upstream_stream_error", "Failed to parse upstream stream")
		return
	}
	cRes := collector.Result()
	respBytes, err := encodeOpenAIResponsesResponse(cRes, requestedModel)
	if err != nil {
		if reservation != nil {
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		}
		h.releaseBYOKReservation(attempt)
		WriteProtocolError(w, ingressProtocol, http.StatusInternalServerError, "api_error", "encode_error", "Failed to encode client response")
		return
	}
	respStateID := ""
	if !playground && ingressProtocol == domain.ProtocolOpenAIResponses && attempt.passthroughCanon != nil && cRes.ID != "" {
		respStateID = cRes.ID
		outItems := responsesOutputItemsFromCanonical(cRes)
		h.saveResponseStateRaw(context.Background(), cRes.ID, user.ID, cfg, attempt.passthroughCanon, cRes, attempt.responsesInputItems, outItems, attempt.responsesInstructions, sessionID)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(respBytes)
	usageRes := UsageResult{Tokens: cRes.Usage, Known: cRes.UsageKnown}
	h.finalizeCall(reqID, user.ID, key.ID, reservation, target, ingressProtocol, requestedModel, false, "success", http.StatusOK, "", usageRes, started, skipBilling || playground, cfg, effectiveLog, string(bodyBytes), string(respBytes), "", fallbackAttempts, sessionID, sessionSource, attempt.byokReservedTokens, respStateID)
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
	fallbackAttempts int,
	sessionID string,
	sessionSource string,
	byokReservedTokens int64,
	responseID string,
) {
	if skipBilling {
		return
	}
	var totalTokens, costNanoUSD int64
	if usageRes.Known {
		totalTokens = billing.SimpleSumTokens(usageRes.Tokens)
		if !target.IsBYOK {
			costNanoUSD = billing.CalculateCostNanoUSD(usageRes.Tokens, target.UpstreamModel)
		}
	}
	if target.IsBYOK {
		if reservation != nil {
			_ = h.billingSvc.Settle(context.Background(), reservation, 0, 0, false)
		}
		if h.byokRepo != nil && target.BYOKKeyID != nil {
			_ = h.byokRepo.TouchLastUsed(context.Background(), *target.BYOKKeyID)
		}
		if h.keyRepo != nil {
			if byokReservedTokens > 0 {
				_ = h.keyRepo.SettleSubLimit(context.Background(), keyID, byokReservedTokens, totalTokens)
			} else {
				_ = h.keyRepo.TouchUsageOnly(context.Background(), keyID, totalTokens, 0)
			}
		}
	} else if reservation != nil {
		_ = h.billingSvc.Settle(context.Background(), reservation, totalTokens, costNanoUSD, usageRes.Known)
	}

	meta := bodyRecordMeta{Reason: effectiveLog.Reason, ResponseID: responseID}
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
		int(time.Since(started).Milliseconds()), meta, fallbackAttempts,
		sessionID, sessionSource,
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
	fallbackAttempts int,
	sessionID string,
	sessionSource string,
) {
	usageStatus := "unknown"
	if usageRes.Known {
		usageStatus = "settled"
	}
	totalTok := billing.SimpleSumTokens(usageRes.Tokens)
	var piID *uuid.UUID
	if !target.IsBYOK && target.ProviderInstance.ID != uuid.Nil {
		id := target.ProviderInstance.ID
		piID = &id
	}
	var apiKeyID *uuid.UUID
	if keyID != uuid.Nil {
		kID := keyID
		apiKeyID = &kID
	}
	entry := domain.RequestLog{
		RequestID:          reqID,
		UserID:             userID,
		APIKeyID:           apiKeyID,
		IngressProtocol:    ingressProtocol,
		EgressProtocol:     target.ProviderInstance.AdapterType,
		RequestedModel:     requestedModel,
		VirtualModelName:   target.VirtualModel.Name,
		ProviderInstanceID: piID,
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
		IsBYOK:             target.IsBYOK,
		BYOKKeyID:          target.BYOKKeyID,
		FallbackAttempts:   fallbackAttempts,
		SessionID:          sessionID,
		SessionSource:      sessionSource,
		ResponseID:         bodyMeta.ResponseID,
	}
	if err := h.logs.InsertRequestLog(context.Background(), entry); err != nil {
		// A BYOK key deleted while the request was in flight breaks the foreign
		// key on request_logs.byok_key_id; retry without the dangling reference so
		// the log and usage record are not silently dropped.
		if entry.BYOKKeyID != nil {
			entry.BYOKKeyID = nil
			err = h.logs.InsertRequestLog(context.Background(), entry)
		}
		if err != nil {
			log.Printf("gateway: failed to insert request log %s: %v", reqID, err)
			// Do not leave an orphaned conversation body when its log row could not be written.
			if bodyMeta.ObjectKey != "" && h.recorder != nil {
				if derr := h.recorder.Delete(context.Background(), bodyMeta.ObjectKey); derr != nil {
					log.Printf("gateway: failed to delete orphaned body %s: %v", bodyMeta.ObjectKey, derr)
				}
			}
		}
	}
}

func isCodexBackend(pi domain.ProviderInstance) bool {
	return pi.AuthType == domain.AuthTypeCodexOAuth
}

// codexResponsesAllowedFields mirrors the Responses parameters accepted by the
// Codex (ChatGPT) backend. Unsupported fields are dropped before forwarding.
var codexResponsesAllowedFields = map[string]struct{}{
	"model":                {},
	"instructions":         {},
	"input":                {},
	"tools":                {},
	"tool_choice":          {},
	"parallel_tool_calls":  {},
	"reasoning":            {},
	"include":              {},
	"prompt_cache_key":     {},
	"prompt_cache_options": {},
	"text":                 {},
	"client_metadata":      {},
	"access_programs":      {},
	"request_country":      {},
	"service_tier":         {},
	"stream_options":       {},
	"truncation":           {},
	"max_output_tokens":    {},
	"previous_response_id": {},
}

// sanitizeCodexResponsesBody enforces the Codex backend contract: store=false,
// stream=true, input as a list, and only supported Responses parameters
// (dropping unsupported sampling parameters such as temperature/top_p).
func sanitizeCodexResponsesBody(body []byte) []byte {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
		return body
	}
	out := make(map[string]any, len(payload)+2)
	for k, v := range payload {
		if _, ok := codexResponsesAllowedFields[k]; ok {
			out[k] = v
		}
	}
	if input, ok := out["input"].(string); ok {
		// The Codex backend rejects string input ("Input must be a list").
		out["input"] = []any{map[string]any{
			"type": "message",
			"role": "user",
			"content": []any{map[string]any{
				"type": "input_text",
				"text": input,
			}},
		}}
	}
	out["store"] = false
	out["stream"] = true
	if updated, err := json.Marshal(out); err == nil {
		return updated
	}
	return body
}

func buildUpstreamURL(baseURL, protocol, upstreamModelID, actionOrPath, rawQuery string, codexBackend bool) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("invalid base_url")
	}

	basePath := strings.TrimRight(parsed.Path, "/")
	switch {
	case codexBackend:
		// Codex backend exposes /responses directly under the configured
		// .../backend-api/codex base path (no /v1 prefix).
		parsed.Path = basePath + actionOrPath
	case protocol == domain.ProtocolGeminiNative || protocol == domain.ProtocolGeminiEmbeddings:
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
		if lk == "accept-encoding" {
			continue // gateway manages upstream compression so bodies can be read/analyzed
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
