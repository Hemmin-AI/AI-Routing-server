// Package discovery fetches the live model catalogue from an upstream provider
// using the provider instance's stored credentials.
package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/codex"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/gateway"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
)

const (
	maxResponseBytes = 4 << 20
	maxPages         = 5
	anthropicVersion = "2023-06-01"
)

// Model is a model entry returned by a provider's model listing endpoint,
// including optional reasoning effort capabilities when published by the provider.
type Model struct {
	ID                        string   `json:"id"`
	DisplayName               string   `json:"display_name,omitempty"`
	OwnedBy                   string   `json:"owned_by,omitempty"`
	SupportedReasoningEfforts []string `json:"supported_reasoning_efforts,omitempty"`
	DefaultReasoningEffort    string   `json:"default_reasoning_effort,omitempty"`
}

// UpstreamError describes a non-2xx response from the provider.
type UpstreamError struct {
	StatusCode int
	Message    string
}

func (e *UpstreamError) Error() string { return e.Message }

// Client lists models from provider endpoints.
type Client struct {
	httpClient *http.Client
	codexMgr   *codex.Manager
}

func NewClient() *Client {
	return &Client{httpClient: &http.Client{Timeout: 20 * time.Second}}
}

func NewClientWithHTTP(c *http.Client) *Client {
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Second}
	}
	return &Client{httpClient: c}
}

// WithCodexOAuth attaches the Codex OAuth manager so discovery can refresh
// expired access tokens before calling the Codex model catalog.
func (c *Client) WithCodexOAuth(mgr *codex.Manager) *Client {
	c.codexMgr = mgr
	return c
}

// ListModels calls the provider's model listing endpoint and returns a
// de-duplicated, sorted list of models.
func (c *Client) ListModels(ctx context.Context, pi domain.ProviderInstance, creds routing.DecryptedCredentials) ([]Model, error) {
	if pi.AuthType == domain.AuthTypeCodexOAuth {
		if c.codexMgr != nil {
			freshPi, freshCreds, err := c.codexMgr.EnsureFresh(ctx, pi.ID)
			if err != nil {
				return nil, err
			}
			pi, creds = freshPi, freshCreds
		}
		return c.listCodex(ctx, pi, creds)
	}
	switch pi.AdapterType {
	case domain.ProtocolGeminiNative, domain.ProtocolGeminiEmbeddings:
		return c.listGemini(ctx, pi, creds)
	case domain.ProtocolAnthropicMessages:
		return c.listAnthropic(ctx, pi, creds)
	default:
		return c.listOpenAI(ctx, pi, creds)
	}
}

func modelsEndpoint(pi domain.ProviderInstance, query url.Values) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(pi.BaseURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("provider base_url is not a valid http/https URL")
	}
	basePath := strings.TrimRight(parsed.Path, "/")
	if pi.AuthType != domain.AuthTypeCodexOAuth {
		switch pi.AdapterType {
		case domain.ProtocolGeminiNative, domain.ProtocolGeminiEmbeddings:
			if !strings.HasSuffix(basePath, "/v1beta") {
				basePath += "/v1beta"
			}
		default:
			if !strings.HasSuffix(basePath, "/v1") {
				basePath += "/v1"
			}
		}
	}
	parsed.Path = basePath + "/models"
	parsed.RawQuery = ""
	if len(query) > 0 {
		parsed.RawQuery = query.Encode()
	}
	return parsed.String(), nil
}

func (c *Client) getJSON(ctx context.Context, pi domain.ProviderInstance, creds routing.DecryptedCredentials, endpoint string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range pi.ExtraHeaders {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
	if pi.AdapterType == domain.ProtocolAnthropicMessages && req.Header.Get("anthropic-version") == "" {
		req.Header.Set("anthropic-version", anthropicVersion)
	}
	if err := gateway.NewProviderAuth(pi, creds).Apply(ctx, req); err != nil {
		return fmt.Errorf("failed to attach provider credentials: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errors.New("provider request timed out")
		}
		return fmt.Errorf("provider request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("failed to read provider response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return errors.New("provider response is too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &UpstreamError{
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("provider returned HTTP %d: %s", resp.StatusCode, extractErrorMessage(body)),
		}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return errors.New("unexpected provider response format")
	}
	return nil
}

func extractErrorMessage(body []byte) string {
	var envelope struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(body, &envelope) == nil {
		if len(envelope.Error) > 0 {
			var obj struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(envelope.Error, &obj) == nil && strings.TrimSpace(obj.Message) != "" {
				return truncate(obj.Message, 200)
			}
			var s string
			if json.Unmarshal(envelope.Error, &s) == nil && strings.TrimSpace(s) != "" {
				return truncate(s, 200)
			}
		}
		if strings.TrimSpace(envelope.Message) != "" {
			return truncate(envelope.Message, 200)
		}
	}
	text := strings.Join(strings.Fields(string(body)), " ")
	if text == "" {
		return "empty response"
	}
	return truncate(text, 200)
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

func (c *Client) listOpenAI(ctx context.Context, pi domain.ProviderInstance, creds routing.DecryptedCredentials) ([]Model, error) {
	endpoint, err := modelsEndpoint(pi, nil)
	if err != nil {
		return nil, err
	}
	var page struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := c.getJSON(ctx, pi, creds, endpoint, &page); err != nil {
		return nil, err
	}
	models := make([]Model, 0, len(page.Data))
	for _, raw := range page.Data {
		var item struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			continue
		}
		efforts, defaultEffort := extractReasoningCapabilities(raw)
		models = append(models, Model{
			ID:                        item.ID,
			DisplayName:               item.ID,
			OwnedBy:                   item.OwnedBy,
			SupportedReasoningEfforts: efforts,
			DefaultReasoningEffort:    defaultEffort,
		})
	}
	return finalize(models), nil
}

func (c *Client) listCodex(ctx context.Context, pi domain.ProviderInstance, creds routing.DecryptedCredentials) ([]Model, error) {
	query := url.Values{}
	query.Set("client_version", codex.ClientVersion)
	endpoint, err := modelsEndpoint(pi, query)
	if err != nil {
		return nil, err
	}
	var body struct {
		Models []json.RawMessage `json:"models"`
		Data   []json.RawMessage `json:"data"`
	}
	if err := c.getJSON(ctx, pi, creds, endpoint, &body); err != nil {
		return nil, err
	}
	rawModels := body.Models
	if len(rawModels) == 0 {
		rawModels = body.Data
	}
	models := make([]Model, 0, len(rawModels))
	for _, raw := range rawModels {
		var item struct {
			Slug           string `json:"slug"`
			ID             string `json:"id"`
			DisplayName    string `json:"display_name"`
			Visibility     string `json:"visibility"`
			SupportedInAPI *bool  `json:"supported_in_api"`
			OwnedBy        string `json:"owned_by"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			continue
		}
		id := strings.TrimSpace(item.Slug)
		if id == "" {
			id = strings.TrimSpace(item.ID)
		}
		if id == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(item.Visibility)) {
		case "hide", "none":
			continue
		}
		if item.SupportedInAPI != nil && !*item.SupportedInAPI {
			continue
		}
		display := strings.TrimSpace(item.DisplayName)
		if display == "" {
			display = id
		}
		efforts, defaultEffort := extractReasoningCapabilities(raw)
		models = append(models, Model{
			ID:                        id,
			DisplayName:               display,
			OwnedBy:                   item.OwnedBy,
			SupportedReasoningEfforts: efforts,
			DefaultReasoningEffort:    defaultEffort,
		})
	}
	return finalize(models), nil
}

func (c *Client) listAnthropic(ctx context.Context, pi domain.ProviderInstance, creds routing.DecryptedCredentials) ([]Model, error) {
	var models []Model
	afterID := ""
	for page := 0; page < maxPages; page++ {
		query := url.Values{}
		query.Set("limit", "1000")
		if afterID != "" {
			query.Set("after_id", afterID)
		}
		endpoint, err := modelsEndpoint(pi, query)
		if err != nil {
			return nil, err
		}
		var body struct {
			Data    []json.RawMessage `json:"data"`
			HasMore bool              `json:"has_more"`
			LastID  string            `json:"last_id"`
		}
		if err := c.getJSON(ctx, pi, creds, endpoint, &body); err != nil {
			return nil, err
		}
		for _, raw := range body.Data {
			var item struct {
				ID          string `json:"id"`
				DisplayName string `json:"display_name"`
			}
			if err := json.Unmarshal(raw, &item); err != nil {
				continue
			}
			display := strings.TrimSpace(item.DisplayName)
			if display == "" {
				display = item.ID
			}
			efforts, defaultEffort := extractReasoningCapabilities(raw)
			models = append(models, Model{
				ID:                        item.ID,
				DisplayName:               display,
				SupportedReasoningEfforts: efforts,
				DefaultReasoningEffort:    defaultEffort,
			})
		}
		if !body.HasMore || strings.TrimSpace(body.LastID) == "" || body.LastID == afterID {
			break
		}
		afterID = body.LastID
	}
	return finalize(models), nil
}

func (c *Client) listGemini(ctx context.Context, pi domain.ProviderInstance, creds routing.DecryptedCredentials) ([]Model, error) {
	var models []Model
	pageToken := ""
	for page := 0; page < maxPages; page++ {
		query := url.Values{}
		query.Set("pageSize", "1000")
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}
		endpoint, err := modelsEndpoint(pi, query)
		if err != nil {
			return nil, err
		}
		var body struct {
			Models        []json.RawMessage `json:"models"`
			NextPageToken string            `json:"nextPageToken"`
		}
		if err := c.getJSON(ctx, pi, creds, endpoint, &body); err != nil {
			return nil, err
		}
		for _, raw := range body.Models {
			var item struct {
				Name        string `json:"name"`
				DisplayName string `json:"displayName"`
			}
			if err := json.Unmarshal(raw, &item); err != nil {
				continue
			}
			id := strings.TrimPrefix(strings.TrimSpace(item.Name), "models/")
			display := strings.TrimSpace(item.DisplayName)
			if display == "" {
				display = id
			}
			efforts, defaultEffort := extractReasoningCapabilities(raw)
			models = append(models, Model{
				ID:                        id,
				DisplayName:               display,
				SupportedReasoningEfforts: efforts,
				DefaultReasoningEffort:    defaultEffort,
			})
		}
		if strings.TrimSpace(body.NextPageToken) == "" || body.NextPageToken == pageToken {
			break
		}
		pageToken = body.NextPageToken
	}
	return finalize(models), nil
}

// LookupModelCapabilities finds a single model in the provider's model list
// (with a best-effort per-model detail endpoint fallback) and returns its
// reasoning effort metadata. Return values indicate whether the model exists
// and whether reasoning metadata was present.
func (c *Client) LookupModelCapabilities(ctx context.Context, pi domain.ProviderInstance, creds routing.DecryptedCredentials, modelID string) (Model, bool, bool, error) {
	modelID = strings.TrimSpace(modelID)
	models, err := c.ListModels(ctx, pi, creds)
	if err != nil {
		return Model{}, false, false, err
	}
	var found *Model
	for i := range models {
		if models[i].ID == modelID {
			found = &models[i]
			break
		}
	}
	if found != nil && (len(found.SupportedReasoningEfforts) > 0 || found.DefaultReasoningEffort != "") {
		return *found, true, true, nil
	}
	if pi.AuthType == domain.AuthTypeCodexOAuth {
		if found != nil {
			return *found, true, false, nil
		}
		return Model{}, false, false, nil
	}
	if efforts, defaultEffort, ok := c.fetchModelDetailCapabilities(ctx, pi, creds, modelID); ok && (len(efforts) > 0 || defaultEffort != "") {
		result := Model{ID: modelID, DisplayName: modelID}
		if found != nil {
			result = *found
		}
		result.SupportedReasoningEfforts = efforts
		result.DefaultReasoningEffort = defaultEffort
		return result, true, true, nil
	}
	if found != nil {
		return *found, true, false, nil
	}
	return Model{}, false, false, nil
}

func (c *Client) fetchModelDetailCapabilities(ctx context.Context, pi domain.ProviderInstance, creds routing.DecryptedCredentials, modelID string) ([]string, string, bool) {
	baseEndpoint, err := modelsEndpoint(pi, nil)
	if err != nil || modelID == "" {
		return nil, "", false
	}
	detailURL := strings.TrimRight(baseEndpoint, "/") + "/" + url.PathEscape(modelID)
	var raw json.RawMessage
	if err := c.getJSON(ctx, pi, creds, detailURL, &raw); err != nil {
		return nil, "", false
	}
	efforts, defaultEffort := extractReasoningCapabilities(raw)
	if len(efforts) == 0 && defaultEffort == "" {
		return nil, "", false
	}
	return efforts, defaultEffort, true
}

var (
	effortListKeys = map[string]struct{}{
		"supportedefforts":          {},
		"supportedreasoningefforts": {},
		"reasoningefforts":          {},
		"reasoninglevelefforts":     {},
		"effortlevels":              {},
		"supportedeffortlevels":     {},
		"supportedreasoninglevels":  {},
		"reasoninglevels":           {},
		"reasoningeffortlevels":     {},
		"thinkingefforts":           {},
		"allowedefforts":            {},
	}
	effortDefaultKeys = map[string]struct{}{
		"defaulteffort":               {},
		"defaultreasoningeffort":      {},
		"reasoningeffortdefault":      {},
		"defaulteffortlevel":          {},
		"defaultreasoninglevel":       {},
		"defaultreasoningleveleffort": {},
	}
	effortContainerKeys = map[string]struct{}{
		"reasoning":          {},
		"reasoningeffort":    {},
		"reasoningefforts":   {},
		"reasoningeffortcfg": {},
		"reasoningconfig":    {},
		"capabilities":       {},
		"thinking":           {},
		"thinkingconfig":     {},
		"efforts":            {},
	}
)

func normalizeCapabilityKey(k string) string {
	k = strings.ToLower(strings.TrimSpace(k))
	replacer := strings.NewReplacer("_", "", "-", "", " ", "", ".", "")
	return replacer.Replace(k)
}

func extractReasoningCapabilities(raw []byte) ([]string, string) {
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, ""
	}
	var efforts []string
	defaultEffort := ""
	var walk func(v any, depth int, inContainer bool)
	appendEfforts := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || len(s) > 32 {
			return
		}
		for _, e := range efforts {
			if e == s {
				return
			}
		}
		if len(efforts) < 16 {
			efforts = append(efforts, s)
		}
	}
	parseEffortValue := func(v any) {
		switch x := v.(type) {
		case string:
			for _, part := range strings.Split(x, ",") {
				appendEfforts(part)
			}
		case []any:
			for _, item := range x {
				switch entry := item.(type) {
				case string:
					appendEfforts(entry)
				case map[string]any:
					if s, ok := entry["effort"].(string); ok {
						appendEfforts(s)
					} else if s, ok := entry["level"].(string); ok {
						appendEfforts(s)
					}
				}
			}
		}
	}
	walk = func(v any, depth int, inContainer bool) {
		if depth > 6 {
			return
		}
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				nk := normalizeCapabilityKey(k)
				if _, ok := effortListKeys[nk]; ok {
					parseEffortValue(val)
					continue
				}
				if _, ok := effortDefaultKeys[nk]; ok {
					if s, ok := val.(string); ok && len(strings.TrimSpace(s)) <= 32 {
						defaultEffort = strings.ToLower(strings.TrimSpace(s))
					}
					continue
				}
				if m, ok := val.(map[string]any); ok {
					if nk == "reasoningeffort" || nk == "reasoning" || inContainer {
						for ck, cv := range m {
							cnk := normalizeCapabilityKey(ck)
							switch cnk {
							case "supported", "values", "allowed", "options", "choices", "levels", "efforts", "supportedvalues", "allowedefforts", "supportedefforts":
								parseEffortValue(cv)
							case "default", "defaultvalue", "defaulteffort":
								if s, ok := cv.(string); ok && len(strings.TrimSpace(s)) <= 32 {
									defaultEffort = strings.ToLower(strings.TrimSpace(s))
								}
							}
						}
					}
					_, isContainer := effortContainerKeys[nk]
					walk(m, depth+1, inContainer || isContainer)
				}
			}
		}
	}
	walk(parsed, 0, false)
	efforts = canonicalEffortOrder(efforts)
	if defaultEffort != "" && len(efforts) > 0 {
		found := false
		for _, e := range efforts {
			if e == defaultEffort {
				found = true
				break
			}
		}
		if !found {
			defaultEffort = ""
		}
	}
	if len(efforts) == 0 {
		efforts = nil
	}
	return efforts, defaultEffort
}

var canonicalEffortRank = map[string]int{
	"none": 0, "minimal": 1, "low": 2, "medium": 3, "high": 4, "xhigh": 5, "max": 6,
}

func canonicalEffortOrder(efforts []string) []string {
	out := append([]string(nil), efforts...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, iok := canonicalEffortRank[out[i]]
		rj, jok := canonicalEffortRank[out[j]]
		if iok && jok {
			return ri < rj
		}
		if iok != jok {
			return iok
		}
		return out[i] < out[j]
	})
	return out
}

func finalize(models []Model) []Model {
	seen := make(map[string]struct{}, len(models))
	out := make([]Model, 0, len(models))
	for _, m := range models {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		m.ID = id
		m.DisplayName = strings.TrimSpace(m.DisplayName)
		if m.DisplayName == "" {
			m.DisplayName = id
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].ID) < strings.ToLower(out[j].ID)
	})
	return out
}
