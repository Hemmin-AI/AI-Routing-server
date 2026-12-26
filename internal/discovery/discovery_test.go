package discovery

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
)

func TestListModelsOpenAI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-test" {
			t.Errorf("unexpected auth header %q", got)
		}
		if got := r.Header.Get("X-Title"); got != "Router" {
			t.Errorf("unexpected extra header %q", got)
		}
		fmt.Fprint(w, `{"object":"list","data":[
			{"id":"gpt-4o","object":"model","owned_by":"openai"},
			{"id":"gpt-4o-mini","object":"model","owned_by":"openai"},
			{"id":"gpt-4o","object":"model","owned_by":"openai"}
		]}`)
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.Client())
	pi := domain.ProviderInstance{
		AdapterType:  domain.ProtocolOpenAIChat,
		BaseURL:      srv.URL,
		AuthType:     domain.AuthTypeAPIKey,
		ExtraHeaders: map[string]string{"X-Title": "Router"},
	}
	models, err := c.ListModels(context.Background(), pi, routing.DecryptedCredentials{APIKey: "sk-test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(models) != 2 || models[0].ID != "gpt-4o" || models[1].ID != "gpt-4o-mini" {
		t.Fatalf("unexpected models: %+v", models)
	}
	if models[0].OwnedBy != "openai" {
		t.Fatalf("expected owned_by, got %+v", models[0])
	}
}

func TestListModelsOpenAIBaseWithV1(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"data":[{"id":"m1"}]}`)
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.Client())
	pi := domain.ProviderInstance{
		AdapterType: domain.ProtocolOpenAIResponses,
		BaseURL:     srv.URL + "/api/v1/",
		AuthType:    domain.AuthTypeNone,
	}
	models, err := c.ListModels(context.Background(), pi, routing.DecryptedCredentials{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(models) != 1 || models[0].ID != "m1" || models[0].DisplayName != "m1" {
		t.Fatalf("unexpected models: %+v", models)
	}
}

func TestListModelsAnthropicPaginates(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("x-api-key"); got != "sk-ant" {
			t.Errorf("unexpected api key header %q", got)
		}
		if got := r.Header.Get("anthropic-version"); got != anthropicVersion {
			t.Errorf("unexpected anthropic-version %q", got)
		}
		if r.URL.Query().Get("limit") != "1000" {
			t.Errorf("expected limit=1000, got %q", r.URL.RawQuery)
		}
		if r.URL.Query().Get("after_id") == "" {
			fmt.Fprint(w, `{"data":[{"id":"claude-opus-4-5","display_name":"Claude Opus 4.5"}],"has_more":true,"last_id":"claude-opus-4-5"}`)
			return
		}
		if r.URL.Query().Get("after_id") != "claude-opus-4-5" {
			t.Errorf("unexpected after_id %q", r.URL.Query().Get("after_id"))
		}
		fmt.Fprint(w, `{"data":[{"id":"claude-haiku-4-5","display_name":""}],"has_more":false}`)
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.Client())
	pi := domain.ProviderInstance{
		AdapterType: domain.ProtocolAnthropicMessages,
		BaseURL:     srv.URL,
		AuthType:    domain.AuthTypeAPIKey,
	}
	models, err := c.ListModels(context.Background(), pi, routing.DecryptedCredentials{APIKey: "sk-ant"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if requests != 2 {
		t.Fatalf("expected 2 requests, got %d", requests)
	}
	if len(models) != 2 {
		t.Fatalf("expected 2 models, got %+v", models)
	}
	if models[0].ID != "claude-haiku-4-5" || models[0].DisplayName != "claude-haiku-4-5" {
		t.Fatalf("unexpected first model: %+v", models[0])
	}
	if models[1].ID != "claude-opus-4-5" || models[1].DisplayName != "Claude Opus 4.5" {
		t.Fatalf("unexpected second model: %+v", models[1])
	}
}

func TestListModelsGeminiPaginatesAndStripsPrefix(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/v1beta/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("x-goog-api-key"); got != "AIza-test" {
			t.Errorf("unexpected google key header %q", got)
		}
		if r.URL.Query().Get("pageToken") == "" {
			fmt.Fprint(w, `{"models":[{"name":"models/gemini-2.5-pro","displayName":"Gemini 2.5 Pro"}],"nextPageToken":"p2"}`)
			return
		}
		if r.URL.Query().Get("pageToken") != "p2" {
			t.Errorf("unexpected pageToken %q", r.URL.Query().Get("pageToken"))
		}
		fmt.Fprint(w, `{"models":[{"name":"models/gemini-2.5-flash"}]}`)
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.Client())
	pi := domain.ProviderInstance{
		AdapterType: domain.ProtocolGeminiNative,
		BaseURL:     srv.URL,
		AuthType:    domain.AuthTypeAPIKey,
	}
	models, err := c.ListModels(context.Background(), pi, routing.DecryptedCredentials{APIKey: "AIza-test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if requests != 2 {
		t.Fatalf("expected 2 requests, got %d", requests)
	}
	if len(models) != 2 || models[0].ID != "gemini-2.5-flash" || models[1].ID != "gemini-2.5-pro" {
		t.Fatalf("unexpected models: %+v", models)
	}
	if models[1].DisplayName != "Gemini 2.5 Pro" {
		t.Fatalf("unexpected display name: %+v", models[1])
	}
}

func TestListModelsUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error"}}`)
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.Client())
	pi := domain.ProviderInstance{
		AdapterType: domain.ProtocolOpenAIChat,
		BaseURL:     srv.URL,
		AuthType:    domain.AuthTypeAPIKey,
	}
	_, err := c.ListModels(context.Background(), pi, routing.DecryptedCredentials{APIKey: "bad"})
	var upstreamErr *UpstreamError
	if !errors.As(err, &upstreamErr) {
		t.Fatalf("expected UpstreamError, got %v", err)
	}
	if upstreamErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unexpected status %d", upstreamErr.StatusCode)
	}
	if !strings.Contains(upstreamErr.Message, "Incorrect API key provided") {
		t.Fatalf("unexpected message %q", upstreamErr.Message)
	}
}

func TestListModelsInvalidBaseURL(t *testing.T) {
	c := NewClient()
	pi := domain.ProviderInstance{AdapterType: domain.ProtocolOpenAIChat, BaseURL: "ftp://example.com"}
	if _, err := c.ListModels(context.Background(), pi, routing.DecryptedCredentials{}); err == nil {
		t.Fatal("expected error for invalid base_url")
	}
}

func TestListModelsUnexpectedFormat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `not json`)
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.Client())
	pi := domain.ProviderInstance{AdapterType: domain.ProtocolOpenAIChat, BaseURL: srv.URL}
	if _, err := c.ListModels(context.Background(), pi, routing.DecryptedCredentials{}); err == nil {
		t.Fatal("expected error for non-JSON response")
	}
}

func TestModelsEndpoint(t *testing.T) {
	cases := []struct {
		base    string
		adapter string
		want    string
	}{
		{"https://api.openai.com", domain.ProtocolOpenAIChat, "https://api.openai.com/v1/models"},
		{"https://api.openai.com/v1", domain.ProtocolOpenAIChat, "https://api.openai.com/v1/models"},
		{"https://openrouter.ai/api/v1/", domain.ProtocolOpenAIResponses, "https://openrouter.ai/api/v1/models"},
		{"https://api.anthropic.com", domain.ProtocolAnthropicMessages, "https://api.anthropic.com/v1/models"},
		{"https://generativelanguage.googleapis.com", domain.ProtocolGeminiNative, "https://generativelanguage.googleapis.com/v1beta/models"},
		{"https://generativelanguage.googleapis.com/v1beta", domain.ProtocolGeminiEmbeddings, "https://generativelanguage.googleapis.com/v1beta/models"},
	}
	for _, tc := range cases {
		got, err := modelsEndpoint(domain.ProviderInstance{BaseURL: tc.base, AdapterType: tc.adapter}, nil)
		if err != nil {
			t.Fatalf("%s: unexpected error %v", tc.base, err)
		}
		if got != tc.want {
			t.Errorf("%s: got %s want %s", tc.base, got, tc.want)
		}
	}
}

func TestListModelsOpenAIReasoningMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[
			{"id":"m-nested","owned_by":"x","reasoning":{"supported_efforts":["high","low"],"default_effort":"high","mandatory":true}},
			{"id":"m-top","supported_reasoning_efforts":["minimal","medium","minimal"],"default_reasoning_effort":"MEDIUM"},
			{"id":"m-cap","capabilities":{"reasoning_effort":{"values":["low","high"],"default":"low"}}},
			{"id":"m-plain","owned_by":"x"}
		]}`)
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.Client())
	pi := domain.ProviderInstance{AdapterType: domain.ProtocolOpenAIChat, BaseURL: srv.URL}
	models, err := c.ListModels(context.Background(), pi, routing.DecryptedCredentials{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	byID := map[string]Model{}
	for _, m := range models {
		byID[m.ID] = m
	}
	if got := byID["m-nested"].SupportedReasoningEfforts; fmt.Sprint(got) != "[low high]" || byID["m-nested"].DefaultReasoningEffort != "high" {
		t.Fatalf("nested reasoning metadata wrong: %+v", byID["m-nested"])
	}
	if got := byID["m-top"].SupportedReasoningEfforts; fmt.Sprint(got) != "[minimal medium]" || byID["m-top"].DefaultReasoningEffort != "medium" {
		t.Fatalf("top-level reasoning metadata wrong: %+v", byID["m-top"])
	}
	if got := byID["m-cap"].SupportedReasoningEfforts; fmt.Sprint(got) != "[low high]" || byID["m-cap"].DefaultReasoningEffort != "low" {
		t.Fatalf("capabilities reasoning metadata wrong: %+v", byID["m-cap"])
	}
	if len(byID["m-plain"].SupportedReasoningEfforts) != 0 || byID["m-plain"].DefaultReasoningEffort != "" {
		t.Fatalf("plain model should have no reasoning metadata: %+v", byID["m-plain"])
	}
}

func TestListModelsAnthropicAndGeminiReasoningMetadata(t *testing.T) {
	anthropicSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"claude-x","display_name":"Claude X","capabilities":{"reasoning":{"supported_efforts":["max","medium","low"],"default_effort":"medium"}}}],"has_more":false}`)
	}))
	defer anthropicSrv.Close()
	c := NewClientWithHTTP(anthropicSrv.Client())
	pi := domain.ProviderInstance{AdapterType: domain.ProtocolAnthropicMessages, BaseURL: anthropicSrv.URL, AuthType: domain.AuthTypeNone}
	models, err := c.ListModels(context.Background(), pi, routing.DecryptedCredentials{})
	if err != nil || len(models) != 1 {
		t.Fatalf("anthropic list error: %v models=%+v", err, models)
	}
	if fmt.Sprint(models[0].SupportedReasoningEfforts) != "[low medium max]" || models[0].DefaultReasoningEffort != "medium" {
		t.Fatalf("anthropic reasoning metadata wrong: %+v", models[0])
	}

	geminiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"models":[{"name":"models/gemini-x","displayName":"Gemini X","thinkingConfig":{"supported_efforts":["high","low"],"default_effort":"high"}}]}`)
	}))
	defer geminiSrv.Close()
	c2 := NewClientWithHTTP(geminiSrv.Client())
	pi2 := domain.ProviderInstance{AdapterType: domain.ProtocolGeminiNative, BaseURL: geminiSrv.URL, AuthType: domain.AuthTypeNone}
	models2, err := c2.ListModels(context.Background(), pi2, routing.DecryptedCredentials{})
	if err != nil || len(models2) != 1 {
		t.Fatalf("gemini list error: %v models=%+v", err, models2)
	}
	if models2[0].ID != "gemini-x" || fmt.Sprint(models2[0].SupportedReasoningEfforts) != "[low high]" || models2[0].DefaultReasoningEffort != "high" {
		t.Fatalf("gemini reasoning metadata wrong: %+v", models2[0])
	}
}

func TestLookupModelCapabilitiesDetailFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"detail-model","owned_by":"x"},{"id":"plain-model","owned_by":"x"}]}`)
		case "/v1/models/detail-model":
			fmt.Fprint(w, `{"id":"detail-model","reasoning":{"supported_efforts":["medium","high"],"default_effort":"medium"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":{"message":"not found"}}`)
		}
	}))
	defer srv.Close()
	c := NewClientWithHTTP(srv.Client())
	pi := domain.ProviderInstance{AdapterType: domain.ProtocolOpenAIChat, BaseURL: srv.URL, AuthType: domain.AuthTypeNone}

	m, exists, metadata, err := c.LookupModelCapabilities(context.Background(), pi, routing.DecryptedCredentials{}, "detail-model")
	if err != nil || !exists || !metadata {
		t.Fatalf("detail lookup failed: err=%v exists=%v metadata=%v", err, exists, metadata)
	}
	if fmt.Sprint(m.SupportedReasoningEfforts) != "[medium high]" || m.DefaultReasoningEffort != "medium" {
		t.Fatalf("detail capability wrong: %+v", m)
	}

	m2, exists2, metadata2, err2 := c.LookupModelCapabilities(context.Background(), pi, routing.DecryptedCredentials{}, "plain-model")
	if err2 != nil || !exists2 || metadata2 || len(m2.SupportedReasoningEfforts) != 0 {
		t.Fatalf("plain lookup wrong: %+v exists=%v metadata=%v err=%v", m2, exists2, metadata2, err2)
	}

	_, exists3, metadata3, err3 := c.LookupModelCapabilities(context.Background(), pi, routing.DecryptedCredentials{}, "missing-model")
	if err3 != nil || exists3 || metadata3 {
		t.Fatalf("missing lookup wrong: exists=%v metadata=%v err=%v", exists3, metadata3, err3)
	}
}
