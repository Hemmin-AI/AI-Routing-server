package gateway

import (
	"context"
	"net/http"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/codex"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
)

// ProviderAuth attaches authentication credentials to an outbound provider request.
// Phase 4 OAuth modules implement this same interface.
type ProviderAuth interface {
	Apply(ctx context.Context, req *http.Request) error
}

type noAuth struct{}

func (noAuth) Apply(_ context.Context, _ *http.Request) error { return nil }

type apiKeyAuth struct {
	headerName  string
	headerValue string
}

func (a apiKeyAuth) Apply(_ context.Context, req *http.Request) error {
	if a.headerName != "" && a.headerValue != "" {
		req.Header.Set(a.headerName, a.headerValue)
	}
	return nil
}

type customHeaderAuth struct {
	headers map[string]string
}

func (c customHeaderAuth) Apply(_ context.Context, req *http.Request) error {
	for k, v := range c.headers {
		if k != "" {
			req.Header.Set(k, v)
		}
	}
	return nil
}

type codexOAuthAuth struct {
	creds routing.DecryptedCredentials
}

func (a codexOAuthAuth) Apply(_ context.Context, req *http.Request) error {
	if token := strings.TrimSpace(a.creds.AccessToken); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if accountID := strings.TrimSpace(a.creds.AccountID); accountID != "" {
		req.Header.Set("chatgpt-account-id", accountID)
	}
	req.Header.Set("originator", codex.Originator)
	req.Header.Set("version", codex.ClientVersion)
	return nil
}

// NewProviderAuth creates the ProviderAuth strategy for a provider instance.
func NewProviderAuth(pi domain.ProviderInstance, creds routing.DecryptedCredentials) ProviderAuth {
	return NewProviderAuthWithKey(pi, creds, "")
}

// NewProviderAuthWithKey creates the ProviderAuth strategy using an optional rotated key from a key pool.
func NewProviderAuthWithKey(pi domain.ProviderInstance, creds routing.DecryptedCredentials, overrideAPIKey string) ProviderAuth {
	switch pi.AuthType {
	case domain.AuthTypeNone:
		return noAuth{}

	case domain.AuthTypeCustomHeader:
		headers := make(map[string]string)
		for k, v := range creds.Extra {
			headers[k] = v
		}
		if creds.HeaderName != "" {
			headers[creds.HeaderName] = creds.HeaderValue
		}
		return customHeaderAuth{headers: headers}

	case domain.AuthTypeCodexOAuth:
		return codexOAuthAuth{creds: creds}

	case domain.AuthTypeAPIKey:
		apiKey := overrideAPIKey
		if apiKey == "" {
			if keys := creds.EffectiveAPIKeys(); len(keys) > 0 {
				apiKey = keys[0]
			}
		}
		if creds.HeaderName != "" {
			return apiKeyAuth{headerName: creds.HeaderName, headerValue: apiKey}
		}
		switch pi.AdapterType {
		case domain.ProtocolAnthropicMessages:
			return apiKeyAuth{headerName: "x-api-key", headerValue: apiKey}
		case domain.ProtocolGeminiNative, domain.ProtocolGeminiEmbeddings:
			return apiKeyAuth{headerName: "x-goog-api-key", headerValue: apiKey}
		default:
			if apiKey == "" {
				return noAuth{}
			}
			return apiKeyAuth{headerName: "Authorization", headerValue: "Bearer " + apiKey}
		}

	default:
		return noAuth{}
	}
}
