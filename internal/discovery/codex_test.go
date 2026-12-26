package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/codex"
	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/google/uuid"
)

func TestListModelsCodexBackendCatalog(t *testing.T) {
	var gotPath, gotQuery, gotAuth, gotAccount, gotOriginator, gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotAuth = r.Header.Get("Authorization")
		gotAccount = r.Header.Get("chatgpt-account-id")
		gotOriginator = r.Header.Get("originator")
		gotVersion = r.Header.Get("version")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[
			{"slug":"gpt-5-codex","display_name":"GPT-5 Codex","visibility":"list","supported_in_api":true,
			 "default_reasoning_level":"medium",
			 "supported_reasoning_levels":[{"effort":"low","description":"low"},{"effort":"medium","description":"medium"},{"effort":"high","description":"high"}]},
			{"slug":"hidden-model","display_name":"Hidden","visibility":"hide","supported_in_api":true},
			{"slug":"not-in-api","display_name":"Not API","visibility":"list","supported_in_api":false},
			{"slug":"legacy-id-model","id":"legacy-id-model","display_name":"Legacy","owned_by":"openai"}
		]}`))
	}))
	defer srv.Close()

	c := NewClientWithHTTP(srv.Client())
	pi := domain.ProviderInstance{
		ID:           uuid.New(),
		AdapterType:  domain.ProtocolOpenAIResponses,
		BaseURL:      srv.URL + "/backend-api/codex",
		AuthType:     domain.AuthTypeCodexOAuth,
		ExtraHeaders: map[string]string{},
	}
	creds := routing.DecryptedCredentials{AccessToken: "codex-access", AccountID: "acct-123"}

	models, err := c.ListModels(context.Background(), pi, creds)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if gotPath != "/backend-api/codex/models" {
		t.Fatalf("path = %q, want /backend-api/codex/models", gotPath)
	}
	if gotQuery != "client_version="+codex.ClientVersion {
		t.Fatalf("query = %q, want client_version=%s", gotQuery, codex.ClientVersion)
	}
	if gotAuth != "Bearer codex-access" || gotAccount != "acct-123" {
		t.Fatalf("unexpected codex auth headers: Authorization=%q chatgpt-account-id=%q", gotAuth, gotAccount)
	}
	if gotOriginator != codex.Originator || gotVersion != codex.ClientVersion {
		t.Fatalf("unexpected codex client headers: originator=%q version=%q", gotOriginator, gotVersion)
	}
	if len(models) != 2 {
		t.Fatalf("expected 2 exposed models, got %+v", models)
	}
	// finalized() sorts by ID: gpt-5-codex then legacy-id-model
	if models[0].ID != "gpt-5-codex" || models[0].DisplayName != "GPT-5 Codex" ||
		models[0].DefaultReasoningEffort != "medium" || len(models[0].SupportedReasoningEfforts) != 3 {
		t.Fatalf("unexpected gpt-5-codex entry: %+v", models[0])
	}
	if models[1].ID != "legacy-id-model" || models[1].DisplayName != "Legacy" {
		t.Fatalf("unexpected legacy entry: %+v", models[1])
	}
}

type discoveryStore struct {
	mu      sync.Mutex
	id      uuid.UUID
	baseURL string
	enc     string
	updates int
}

func (s *discoveryStore) GetProvider(context.Context, uuid.UUID) (domain.ProviderInstance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return domain.ProviderInstance{
		ID:                   s.id,
		AdapterType:          domain.ProtocolOpenAIResponses,
		BaseURL:              s.baseURL,
		AuthType:             domain.AuthTypeCodexOAuth,
		EncryptedCredentials: s.enc,
	}, nil
}

func (s *discoveryStore) UpdateProviderCredentials(_ context.Context, id uuid.UUID, encrypted string) (domain.ProviderInstance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enc = encrypted
	s.updates++
	return domain.ProviderInstance{
		ID:                   s.id,
		AdapterType:          domain.ProtocolOpenAIResponses,
		BaseURL:              s.baseURL,
		AuthType:             domain.AuthTypeCodexOAuth,
		EncryptedCredentials: encrypted,
	}, nil
}

func TestListModelsCodexRefreshesExpiredToken(t *testing.T) {
	now := time.Now().UTC()
	var (
		mu         sync.Mutex
		authHeader string
	)
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["grant_type"] != "refresh_token" || req["refresh_token"] != "rt-1" {
			http.Error(w, "unexpected grant", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":"new-access","refresh_token":"rt-2","expires_in":3600}`)
	}))
	defer tokenSrv.Close()

	codexSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeader = r.Header.Get("Authorization")
		mu.Unlock()
		if r.URL.Path != "/backend-api/codex/models" {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-5.1-codex","display_name":"GPT-5.1 Codex","visibility":"list","supported_in_api":true}]}`))
	}))
	defer codexSrv.Close()

	cipher, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	raw, _ := json.Marshal(routing.DecryptedCredentials{
		AccessToken:   "expired-access",
		RefreshToken:  "rt-1",
		ExpiresAt:     now.Add(-time.Minute).Unix(),
		OAuthIssuer:   tokenSrv.URL,
		OAuthClientID: "test-client",
	})
	enc, err := cipher.Encrypt(raw)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	store := &discoveryStore{id: uuid.New(), baseURL: codexSrv.URL + "/backend-api/codex", enc: enc}
	providerID := store.id
	mgr := codex.NewManager(codex.Options{
		Issuer:     tokenSrv.URL,
		ClientID:   "test-client",
		HTTPClient: tokenSrv.Client(),
		Now:        func() time.Time { return now },
	}, store, cipher)

	c := NewClientWithHTTP(codexSrv.Client()).WithCodexOAuth(mgr)
	pi := domain.ProviderInstance{
		ID:          providerID,
		AdapterType: domain.ProtocolOpenAIResponses,
		BaseURL:     codexSrv.URL + "/backend-api/codex",
		AuthType:    domain.AuthTypeCodexOAuth,
	}
	models, err := c.ListModels(context.Background(), pi, routing.DecryptedCredentials{AccessToken: "expired-access"})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "gpt-5.1-codex" {
		t.Fatalf("unexpected models: %+v", models)
	}
	mu.Lock()
	gotAuth := authHeader
	mu.Unlock()
	if gotAuth != "Bearer new-access" {
		t.Fatalf("expected refreshed access token in catalog request, got %q", gotAuth)
	}
	if store.updates != 1 {
		t.Fatalf("expected refreshed credentials to be persisted, updates=%d", store.updates)
	}
}
