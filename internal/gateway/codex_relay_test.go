package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/codex"
	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/google/uuid"
)

type codexTestStore struct {
	mu      sync.Mutex
	id      uuid.UUID
	baseURL string
	enc     string
	updates int
}

func (s *codexTestStore) GetProvider(_ context.Context, id uuid.UUID) (domain.ProviderInstance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return domain.ProviderInstance{
		ID:                   s.id,
		Name:                 "codex-sub",
		AdapterType:          domain.ProtocolOpenAIResponses,
		BaseURL:              s.baseURL,
		AuthType:             domain.AuthTypeCodexOAuth,
		EncryptedCredentials: s.enc,
		Enabled:              true,
	}, nil
}

func (s *codexTestStore) UpdateProviderCredentials(_ context.Context, id uuid.UUID, encrypted string) (domain.ProviderInstance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enc = encrypted
	s.updates++
	return domain.ProviderInstance{
		ID:                   s.id,
		Name:                 "codex-sub",
		AdapterType:          domain.ProtocolOpenAIResponses,
		BaseURL:              s.baseURL,
		AuthType:             domain.AuthTypeCodexOAuth,
		EncryptedCredentials: encrypted,
		Enabled:              true,
	}, nil
}

func newCodexRelayFixture(t *testing.T, creds routing.DecryptedCredentials, tokenHandler http.HandlerFunc) (*Handler, *codexTestStore, *crypto.Cipher, *httptest.Server) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 3)
	}
	cipher, err := crypto.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	raw, _ := json.Marshal(creds)
	enc, err := cipher.Encrypt(raw)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	store := &codexTestStore{enc: enc}
	tokenSrv := httptest.NewServer(tokenHandler)
	t.Cleanup(tokenSrv.Close)
	opts := codex.Options{
		Issuer:     tokenSrv.URL,
		ClientID:   "test-client",
		HTTPClient: tokenSrv.Client(),
	}
	mgr := codex.NewManager(opts, store, cipher)
	h := NewHandler(nil, nil, nil, nil, nil, nil, 5*time.Second).
		WithProviderAllowedPrivateCIDRs([]string{"127.0.0.1/32"}).
		WithCodexOAuth(mgr)
	return h, store, cipher, tokenSrv
}

func TestCodexOAuthProviderAuthHeaders(t *testing.T) {
	pi := domain.ProviderInstance{AuthType: domain.AuthTypeCodexOAuth, AdapterType: domain.ProtocolOpenAIResponses}
	creds := routing.DecryptedCredentials{AccessToken: "tok-1", AccountID: "acct-1"}
	req := httptest.NewRequest(http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", nil)
	req.Header.Set("originator", "spoofed")
	if err := NewProviderAuth(pi, creds).Apply(context.Background(), req); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer tok-1" {
		t.Fatalf("Authorization = %q", got)
	}
	if got := req.Header.Get("chatgpt-account-id"); got != "acct-1" {
		t.Fatalf("chatgpt-account-id = %q", got)
	}
	if got := req.Header.Get("originator"); got != codex.Originator {
		t.Fatalf("originator = %q, want %q", got, codex.Originator)
	}
	if got := req.Header.Get("version"); got != codex.ClientVersion {
		t.Fatalf("version = %q, want %q", got, codex.ClientVersion)
	}
}

func TestBuildUpstreamURLCodexBackend(t *testing.T) {
	cases := []struct {
		name     string
		baseURL  string
		protocol string
		action   string
		codex    bool
		wantURL  string
	}{
		{"codex responses", "https://chatgpt.com/backend-api/codex", domain.ProtocolOpenAIResponses, "/responses", true, "https://chatgpt.com/backend-api/codex/responses"},
		{"codex trailing slash", "https://chatgpt.com/backend-api/codex/", domain.ProtocolOpenAIResponses, "/responses", true, "https://chatgpt.com/backend-api/codex/responses"},
		{"standard openai responses", "https://api.openai.com", domain.ProtocolOpenAIResponses, "/responses", false, "https://api.openai.com/v1/responses"},
		{"codex query preserved", "https://chatgpt.com/backend-api/codex", domain.ProtocolOpenAIResponses, "/responses", true, "https://chatgpt.com/backend-api/codex/responses?foo=bar"},
	}
	for _, tc := range cases {
		rawQuery := ""
		if strings.Contains(tc.wantURL, "?") {
			rawQuery = "foo=bar&key=router-secret"
		}
		got, err := buildUpstreamURL(tc.baseURL, tc.protocol, "gpt-5-codex", tc.action, rawQuery, tc.codex)
		if err != nil {
			t.Fatalf("%s: buildUpstreamURL: %v", tc.name, err)
		}
		if got != tc.wantURL {
			t.Fatalf("%s: got %q, want %q", tc.name, got, tc.wantURL)
		}
	}
}

func TestDoWithKeyPoolCodexRefreshesExpiredTokenAndRelays(t *testing.T) {
	now := time.Now().UTC()
	var (
		mu         sync.Mutex
		refreshReq map[string]any
	)
	h, store, cipher, tokenSrv := newCodexRelayFixture(t, routing.DecryptedCredentials{
		AccessToken:   "expired-access",
		RefreshToken:  "rt-1",
		AccountID:     "acct-1",
		ExpiresAt:     now.Add(-time.Minute).Unix(),
		OAuthClientID: "test-client",
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&refreshReq)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"access_token":"fresh-access","refresh_token":"rt-2","expires_in":3600}`)
	}))
	// Patch stored OAuth issuer to the test token server.
	decryptedRaw, _ := cipher.Decrypt(store.enc)
	var dec routing.DecryptedCredentials
	_ = json.Unmarshal(decryptedRaw, &dec)
	dec.OAuthIssuer = tokenSrv.URL
	patched, _ := json.Marshal(dec)
	store.enc, _ = cipher.Encrypt(patched)

	var (
		gotPath, gotAuth, gotAccount, gotOriginator, gotVersion, gotBody, gotCustom string
	)
	codexSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotAccount = r.Header.Get("chatgpt-account-id")
		gotOriginator = r.Header.Get("originator")
		gotVersion = r.Header.Get("version")
		gotBody = string(body)
		gotCustom = r.Header.Get("X-Custom")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_codex","object":"response","status":"completed"}`))
	}))
	defer codexSrv.Close()

	target := routing.ResolvedTarget{
		VirtualModel: domain.VirtualModel{Name: "gpt-5-codex", Enabled: true},
		UpstreamModel: domain.UpstreamModel{
			ProviderInstanceID: uuid.New(),
			UpstreamModelID:    "gpt-5-codex",
			DisplayName:        "gpt-5-codex",
			Enabled:            true,
		},
		ProviderInstance: domain.ProviderInstance{
			ID:           uuid.New(),
			Name:         "codex-sub",
			AdapterType:  domain.ProtocolOpenAIResponses,
			BaseURL:      codexSrv.URL + "/backend-api/codex",
			AuthType:     domain.AuthTypeCodexOAuth,
			ExtraHeaders: map[string]string{"X-Custom": "ok"},
			Enabled:      true,
		},
		Credentials: routing.DecryptedCredentials{
			AccessToken:  "expired-access",
			RefreshToken: "rt-1",
			AccountID:    "acct-1",
			ExpiresAt:    now.Add(-time.Minute).Unix(),
		},
	}
	upstreamURL, err := buildUpstreamURL(target.ProviderInstance.BaseURL, domain.ProtocolOpenAIResponses, "gpt-5-codex", "/responses", "", true)
	if err != nil {
		t.Fatalf("buildUpstreamURL: %v", err)
	}
	if upstreamURL != codexSrv.URL+"/backend-api/codex/responses" {
		t.Fatalf("upstreamURL = %q", upstreamURL)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	req.Header.Set("Authorization", "Bearer router-api-key")
	req.Header.Set("Content-Type", "application/json")
	outboundBody := []byte(`{"model":"gpt-5-codex","input":"hello","stream":false}`)

	resp, err := h.doWithKeyPool(context.Background(), req, target, domain.SystemSettings{}, upstreamURL, outboundBody)
	if err != nil {
		t.Fatalf("doWithKeyPool: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "resp_codex") {
		t.Fatalf("unexpected relay response: %d %s", resp.StatusCode, body)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/backend-api/codex/responses" {
		t.Fatalf("upstream path = %q", gotPath)
	}
	if gotAuth != "Bearer fresh-access" {
		t.Fatalf("upstream Authorization = %q, want refreshed token", gotAuth)
	}
	if gotAccount != "acct-1" || gotOriginator != codex.Originator || gotVersion != codex.ClientVersion {
		t.Fatalf("upstream codex headers wrong: account=%q originator=%q version=%q", gotAccount, gotOriginator, gotVersion)
	}
	if gotBody != string(outboundBody) {
		t.Fatalf("upstream body = %q, want passthrough", gotBody)
	}
	if gotCustom != "ok" {
		t.Fatalf("extra header missing: %q", gotCustom)
	}
	if refreshReq["grant_type"] != "refresh_token" || refreshReq["refresh_token"] != "rt-1" || refreshReq["refresh_reason"] != "proactive_expiry" {
		t.Fatalf("unexpected refresh request: %+v", refreshReq)
	}
	if store.updates != 1 {
		t.Fatalf("expected refreshed credentials persisted once, got %d", store.updates)
	}
}

func TestDoWithKeyPoolCodexRetriesUnauthorizedAfterRefresh(t *testing.T) {
	now := time.Now().UTC()
	var (
		mu           sync.Mutex
		backendCalls int
		authSeen     []string
		refreshReq   map[string]any
	)
	codexSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		backendCalls++
		call := backendCalls
		authSeen = append(authSeen, r.Header.Get("Authorization"))
		mu.Unlock()
		if call == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"expired token"}}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer recovered-access" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_recovered","status":"completed"}`))
	}))
	defer codexSrv.Close()

	h, store, cipher, tokenSrv := newCodexRelayFixture(t, routing.DecryptedCredentials{
		AccessToken:   "initial-valid-access",
		RefreshToken:  "rt-1",
		AccountID:     "acct-1",
		ExpiresAt:     now.Add(time.Hour).Unix(),
		OAuthClientID: "test-client",
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&refreshReq)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"access_token":"recovered-access","refresh_token":"rt-2","expires_in":3600}`)
	}))
	decryptedRaw, _ := cipher.Decrypt(store.enc)
	var dec routing.DecryptedCredentials
	_ = json.Unmarshal(decryptedRaw, &dec)
	dec.OAuthIssuer = tokenSrv.URL
	patched, _ := json.Marshal(dec)
	store.enc, _ = cipher.Encrypt(patched)

	target := routing.ResolvedTarget{
		VirtualModel: domain.VirtualModel{Name: "gpt-5-codex", Enabled: true},
		UpstreamModel: domain.UpstreamModel{
			ProviderInstanceID: uuid.New(),
			UpstreamModelID:    "gpt-5-codex",
			Enabled:            true,
		},
		ProviderInstance: domain.ProviderInstance{
			ID:          uuid.New(),
			Name:        "codex-sub",
			AdapterType: domain.ProtocolOpenAIResponses,
			BaseURL:     codexSrv.URL + "/backend-api/codex",
			AuthType:    domain.AuthTypeCodexOAuth,
			Enabled:     true,
		},
		Credentials: routing.DecryptedCredentials{
			AccessToken:  "initial-valid-access",
			RefreshToken: "rt-1",
			AccountID:    "acct-1",
			ExpiresAt:    now.Add(time.Hour).Unix(),
		},
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	upstreamURL := codexSrv.URL + "/backend-api/codex/responses"
	resp, err := h.doWithKeyPool(context.Background(), req, target, domain.SystemSettings{}, upstreamURL, []byte(`{"model":"gpt-5-codex","input":"hi"}`))
	if err != nil {
		t.Fatalf("doWithKeyPool: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "resp_recovered") {
		t.Fatalf("unexpected recovered response: %d %s", resp.StatusCode, body)
	}
	mu.Lock()
	defer mu.Unlock()
	if backendCalls != 2 {
		t.Fatalf("expected 2 backend calls (401 then retry), got %d", backendCalls)
	}
	if len(authSeen) != 2 || authSeen[0] != "Bearer initial-valid-access" || authSeen[1] != "Bearer recovered-access" {
		t.Fatalf("unexpected backend auth sequence: %v", authSeen)
	}
	if refreshReq["refresh_reason"] != "unauthorized_recovery" || refreshReq["refresh_token"] != "rt-1" {
		t.Fatalf("unexpected refresh request: %+v", refreshReq)
	}
	if store.updates != 1 {
		t.Fatalf("expected persisted rotated credentials, updates=%d", store.updates)
	}
}

func TestPrepareAttemptForcesStoreFalseForCodexBackend(t *testing.T) {
	pi := domain.ProviderInstance{
		ID:          uuid.New(),
		Name:        "codex-sub",
		AdapterType: domain.ProtocolOpenAIResponses,
		BaseURL:     "https://chatgpt.com/backend-api/codex",
		AuthType:    domain.AuthTypeCodexOAuth,
		Enabled:     true,
	}
	target := routing.ResolvedTarget{
		VirtualModel:     domain.VirtualModel{Name: "gpt-5-codex", UnsupportedFeaturePolicy: domain.UnsupportedPolicyError, Enabled: true},
		UpstreamModel:    domain.UpstreamModel{ProviderInstanceID: pi.ID, UpstreamModelID: "gpt-5-codex", Enabled: true},
		ProviderInstance: pi,
		Credentials:      routing.DecryptedCredentials{AccessToken: "tok"},
	}
	h := NewHandler(nil, nil, nil, nil, nil, nil, time.Second)

	// Same-protocol Responses passthrough: client omits store or sets true.
	for _, body := range []string{
		`{"model":"gpt-5-codex","input":"hi","stream":true}`,
		`{"model":"gpt-5-codex","input":"hi","stream":true,"store":true}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		prep, ok := h.prepareAttempt(req, target, domain.User{}, domain.ProtocolOpenAIResponses, "gpt-5-codex", "/responses", false, false, []byte(body))
		if !ok {
			t.Fatalf("prepareAttempt failed: %+v", prep)
		}
		var out map[string]any
		if err := json.Unmarshal(prep.outboundBody, &out); err != nil {
			t.Fatalf("unmarshal outbound body: %v", err)
		}
		if out["store"] != false {
			t.Fatalf("codex backend outbound store = %v, want false (body=%s)", out["store"], prep.outboundBody)
		}
		if out["model"] != "gpt-5-codex" {
			t.Fatalf("outbound body changed unexpectedly: %s", prep.outboundBody)
		}
		if list, ok := out["input"].([]any); !ok || len(list) != 1 {
			t.Fatalf("string input was not normalized to a list: %s", prep.outboundBody)
		}
		if prep.upstreamURL != "https://chatgpt.com/backend-api/codex/responses" {
			t.Fatalf("upstreamURL = %q", prep.upstreamURL)
		}
	}

	// Cross-protocol chat -> Codex Responses must also force store:false.
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	prep, ok := h.prepareAttempt(req, target, domain.User{}, domain.ProtocolOpenAIChat, "gpt-5-codex", "/chat/completions", false, false,
		[]byte(`{"model":"gpt-5-codex","messages":[{"role":"user","content":"hi"}],"store":true}`))
	if !ok {
		t.Fatalf("cross prepareAttempt failed: %+v", prep)
	}
	var out map[string]any
	if err := json.Unmarshal(prep.outboundBody, &out); err != nil {
		t.Fatalf("unmarshal cross outbound body: %v", err)
	}
	if out["store"] != false {
		t.Fatalf("cross-protocol codex outbound store = %v, want false (%s)", out["store"], prep.outboundBody)
	}

	// Non-Codex Responses providers keep the client's store value.
	standard := target
	standard.ProviderInstance.AuthType = domain.AuthTypeAPIKey
	standard.ProviderInstance.BaseURL = "https://api.openai.com"
	req2 := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	prep2, ok := h.prepareAttempt(req2, standard, domain.User{}, domain.ProtocolOpenAIResponses, "gpt-5-codex", "/responses", false, false,
		[]byte(`{"model":"gpt-5-codex","input":"hi","store":true}`))
	if !ok {
		t.Fatalf("standard prepareAttempt failed: %+v", prep2)
	}
	var out2 map[string]any
	if err := json.Unmarshal(prep2.outboundBody, &out2); err != nil {
		t.Fatalf("unmarshal standard outbound body: %v", err)
	}
	if out2["store"] != true {
		t.Fatalf("non-codex provider store changed to %v", out2["store"])
	}
}

func TestPrepareAttemptCodexSanitizesUnsupportedParamsAndForcesStream(t *testing.T) {
	pi := domain.ProviderInstance{
		ID:          uuid.New(),
		Name:        "codex-sub",
		AdapterType: domain.ProtocolOpenAIResponses,
		BaseURL:     "https://chatgpt.com/backend-api/codex",
		AuthType:    domain.AuthTypeCodexOAuth,
		Enabled:     true,
	}
	target := routing.ResolvedTarget{
		VirtualModel:     domain.VirtualModel{Name: "gpt-5-codex", UnsupportedFeaturePolicy: domain.UnsupportedPolicyError, Enabled: true},
		UpstreamModel:    domain.UpstreamModel{ProviderInstanceID: pi.ID, UpstreamModelID: "gpt-5-codex", Enabled: true},
		ProviderInstance: pi,
		Credentials:      routing.DecryptedCredentials{AccessToken: "tok"},
	}
	h := NewHandler(nil, nil, nil, nil, nil, nil, time.Second)

	// Responses passthrough: sampling params removed, stream forced to true, store false,
	// and reasoning effort/summary preserved.
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	body := `{"model":"gpt-5-codex","input":"hi","temperature":0.7,"top_p":0.9,"max_output_tokens":128,"logprobs":true,"stream":false,"store":true,"metadata":{"k":"v"},"instructions":"be brief","reasoning":{"effort":"high","summary":"auto"}}`
	prep, ok := h.prepareAttempt(req, target, domain.User{}, domain.ProtocolOpenAIResponses, "gpt-5-codex", "/responses", false, false, []byte(body))
	if !ok {
		t.Fatalf("prepareAttempt failed: %+v", prep)
	}
	var out map[string]any
	if err := json.Unmarshal(prep.outboundBody, &out); err != nil {
		t.Fatalf("unmarshal outbound: %v", err)
	}
	for _, forbidden := range []string{"temperature", "top_p", "logprobs", "metadata"} {
		if _, exists := out[forbidden]; exists {
			t.Fatalf("unsupported field %q was not stripped: %s", forbidden, prep.outboundBody)
		}
	}
	if out["store"] != false || out["stream"] != true {
		t.Fatalf("store/stream = %v/%v, want false/true", out["store"], out["stream"])
	}
	if out["max_output_tokens"] != float64(128) || out["instructions"] != "be brief" {
		t.Fatalf("supported fields changed: %s", prep.outboundBody)
	}
	inputList, ok := out["input"].([]any)
	if !ok || len(inputList) != 1 {
		t.Fatalf("string input was not normalized to a list: %s", prep.outboundBody)
	}
	firstItem, _ := inputList[0].(map[string]any)
	if firstItem["type"] != "message" || firstItem["role"] != "user" {
		t.Fatalf("normalized input item unexpected: %s", prep.outboundBody)
	}
	contentList, _ := firstItem["content"].([]any)
	if len(contentList) != 1 {
		t.Fatalf("normalized input content unexpected: %s", prep.outboundBody)
	}
	contentPart, _ := contentList[0].(map[string]any)
	if contentPart["type"] != "input_text" || contentPart["text"] != "hi" {
		t.Fatalf("normalized input text unexpected: %s", prep.outboundBody)
	}
	reasoningOut, ok := out["reasoning"].(map[string]any)
	if !ok || reasoningOut["effort"] != "high" || reasoningOut["summary"] != "auto" {
		t.Fatalf("reasoning effort/summary not forwarded: %s", prep.outboundBody)
	}
	if !prep.codexForcedStream {
		t.Fatal("expected codexForcedStream=true for non-streaming client request")
	}
	if prep.isStreaming {
		t.Fatal("client request was not streaming; isStreaming must remain false")
	}

	// Cross-protocol chat -> Codex Responses: temperature stripped, stream forced,
	// reasoning_effort mapped to reasoning.effort.
	cReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	cPrep, ok := h.prepareAttempt(cReq, target, domain.User{}, domain.ProtocolOpenAIChat, "gpt-5-codex", "/chat/completions", false, false,
		[]byte(`{"model":"gpt-5-codex","messages":[{"role":"user","content":"hi"}],"temperature":0.5,"top_p":0.8,"stream":false,"reasoning_effort":"low"}`))
	if !ok {
		t.Fatalf("cross prepareAttempt failed: %+v", cPrep)
	}
	var cOut map[string]any
	if err := json.Unmarshal(cPrep.outboundBody, &cOut); err != nil {
		t.Fatalf("unmarshal cross outbound: %v", err)
	}
	for _, forbidden := range []string{"temperature", "top_p"} {
		if _, exists := cOut[forbidden]; exists {
			t.Fatalf("cross unsupported field %q was not stripped: %s", forbidden, cPrep.outboundBody)
		}
	}
	if cOut["store"] != false || cOut["stream"] != true {
		t.Fatalf("cross store/stream = %v/%v, want false/true", cOut["store"], cOut["stream"])
	}
	cReasoning, ok := cOut["reasoning"].(map[string]any)
	if !ok || cReasoning["effort"] != "low" {
		t.Fatalf("cross-protocol reasoning_effort not mapped to reasoning.effort: %s", cPrep.outboundBody)
	}
	if !cPrep.codexForcedStream || cPrep.crossCanonReq.Stream {
		t.Fatalf("expected forced upstream stream with non-stream client canon request: forced=%v canonStream=%v", cPrep.codexForcedStream, cPrep.crossCanonReq.Stream)
	}

	// Streaming client request does not need forced-stream collection.
	sReq := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	sPrep, ok := h.prepareAttempt(sReq, target, domain.User{}, domain.ProtocolOpenAIResponses, "gpt-5-codex", "/responses", false, false,
		[]byte(`{"model":"gpt-5-codex","input":"hi","stream":true,"temperature":1}`))
	if !ok {
		t.Fatalf("stream prepareAttempt failed: %+v", sPrep)
	}
	if sPrep.codexForcedStream || !sPrep.isStreaming {
		t.Fatalf("unexpected streaming flags: forced=%v isStreaming=%v", sPrep.codexForcedStream, sPrep.isStreaming)
	}
	// Non-Codex providers must not be sanitized.
	standard := target
	standard.ProviderInstance.AuthType = domain.AuthTypeAPIKey
	standard.ProviderInstance.BaseURL = "https://api.openai.com"
	nReq := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	nPrep, ok := h.prepareAttempt(nReq, standard, domain.User{}, domain.ProtocolOpenAIResponses, "gpt-5-codex", "/responses", false, false,
		[]byte(`{"model":"gpt-5-codex","input":"hi","temperature":0.7,"store":true}`))
	if !ok {
		t.Fatalf("standard prepareAttempt failed: %+v", nPrep)
	}
	var nOut map[string]any
	_ = json.Unmarshal(nPrep.outboundBody, &nOut)
	if nOut["temperature"] != 0.7 || nOut["store"] != true {
		t.Fatalf("non-codex request was altered: %s", nPrep.outboundBody)
	}
}
