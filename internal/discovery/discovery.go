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

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/gateway"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
)

const (
	maxResponseBytes = 4 << 20
	maxPages         = 5
	anthropicVersion = "2023-06-01"
)

// Model is a model entry returned by a provider's model listing endpoint.
type Model struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
	OwnedBy     string `json:"owned_by,omitempty"`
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

// ListModels calls the provider's model listing endpoint and returns a
// de-duplicated, sorted list of models.
func (c *Client) ListModels(ctx context.Context, pi domain.ProviderInstance, creds routing.DecryptedCredentials) ([]Model, error) {
	switch pi.AdapterType {
	case domain.ProtocolGeminiNative, domain.ProtocolGeminiEmbeddings:
		return c.listGemini(ctx, pi, creds)
	case domain.ProtocolAnthropicMessages:
		return c.listAnthropic(ctx, pi, creds)
	default:
		return c.listOpenAI(ctx, pi, creds)
	}
}

func modelsEndpoint(baseURL, adapterType string, query url.Values) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("provider base_url is not a valid http/https URL")
	}
	basePath := strings.TrimRight(parsed.Path, "/")
	switch adapterType {
	case domain.ProtocolGeminiNative, domain.ProtocolGeminiEmbeddings:
		if !strings.HasSuffix(basePath, "/v1beta") {
			basePath += "/v1beta"
		}
	default:
		if !strings.HasSuffix(basePath, "/v1") {
			basePath += "/v1"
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
	endpoint, err := modelsEndpoint(pi.BaseURL, pi.AdapterType, nil)
	if err != nil {
		return nil, err
	}
	var page struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if err := c.getJSON(ctx, pi, creds, endpoint, &page); err != nil {
		return nil, err
	}
	models := make([]Model, 0, len(page.Data))
	for _, m := range page.Data {
		models = append(models, Model{ID: m.ID, DisplayName: m.ID, OwnedBy: m.OwnedBy})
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
		endpoint, err := modelsEndpoint(pi.BaseURL, pi.AdapterType, query)
		if err != nil {
			return nil, err
		}
		var body struct {
			Data []struct {
				ID          string `json:"id"`
				DisplayName string `json:"display_name"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		if err := c.getJSON(ctx, pi, creds, endpoint, &body); err != nil {
			return nil, err
		}
		for _, m := range body.Data {
			display := strings.TrimSpace(m.DisplayName)
			if display == "" {
				display = m.ID
			}
			models = append(models, Model{ID: m.ID, DisplayName: display})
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
		endpoint, err := modelsEndpoint(pi.BaseURL, pi.AdapterType, query)
		if err != nil {
			return nil, err
		}
		var body struct {
			Models []struct {
				Name        string `json:"name"`
				DisplayName string `json:"displayName"`
			} `json:"models"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := c.getJSON(ctx, pi, creds, endpoint, &body); err != nil {
			return nil, err
		}
		for _, m := range body.Models {
			id := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
			display := strings.TrimSpace(m.DisplayName)
			if display == "" {
				display = id
			}
			models = append(models, Model{ID: id, DisplayName: display})
		}
		if strings.TrimSpace(body.NextPageToken) == "" || body.NextPageToken == pageToken {
			break
		}
		pageToken = body.NextPageToken
	}
	return finalize(models), nil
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
