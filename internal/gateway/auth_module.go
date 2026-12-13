package gateway

import (
	"context"
	"net/http"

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

// NewProviderAuth creates the ProviderAuth strategy for a provider instance.
func NewProviderAuth(pi domain.ProviderInstance, creds routing.DecryptedCredentials) ProviderAuth {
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

	case domain.AuthTypeAPIKey:
		if creds.HeaderName != "" {
			return apiKeyAuth{headerName: creds.HeaderName, headerValue: creds.APIKey}
		}
		switch pi.AdapterType {
		case domain.ProtocolAnthropicMessages:
			return apiKeyAuth{headerName: "x-api-key", headerValue: creds.APIKey}
		case domain.ProtocolGeminiNative, domain.ProtocolGeminiEmbeddings:
			return apiKeyAuth{headerName: "x-goog-api-key", headerValue: creds.APIKey}
		default:
			if creds.APIKey == "" {
				return noAuth{}
			}
			return apiKeyAuth{headerName: "Authorization", headerValue: "Bearer " + creds.APIKey}
		}

	default:
		return noAuth{}
	}
}
