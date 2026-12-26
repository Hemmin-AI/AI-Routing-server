package codex

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/google/uuid"
)

type memoryStore struct {
	mu        sync.Mutex
	providers map[uuid.UUID]domain.ProviderInstance
	updates   int
}

func newMemoryStore(p domain.ProviderInstance) *memoryStore {
	return &memoryStore{providers: map[uuid.UUID]domain.ProviderInstance{p.ID: p}}
}

func (s *memoryStore) GetProvider(_ context.Context, id uuid.UUID) (domain.ProviderInstance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.providers[id]
	if !ok {
		return domain.ProviderInstance{}, domain.ErrNotFound
	}
	return p, nil
}

func (s *memoryStore) UpdateProviderCredentials(_ context.Context, id uuid.UUID, encrypted string) (domain.ProviderInstance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.providers[id]
	if !ok {
		return domain.ProviderInstance{}, domain.ErrNotFound
	}
	p.EncryptedCredentials = encrypted
	p.HasCredentials = encrypted != ""
	s.providers[id] = p
	s.updates++
	return p, nil
}

func (s *memoryStore) rawEncrypted(id uuid.UUID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.providers[id].EncryptedCredentials
}

func (s *memoryStore) updateCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updates
}

func testCipher(t *testing.T) *crypto.Cipher {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	c, err := crypto.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	return c
}

func makeTestJWT(claims map[string]any) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload, _ := json.Marshal(claims)
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
}

func chainedAccessClaims(exp time.Time, accountID, email, plan string) map[string]any {
	return map[string]any{
		"exp":   exp.Unix(),
		"email": email,
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": accountID,
			"chatgpt_plan_type":  plan,
			"chatgpt_user_id":    "user-1",
		},
	}
}

func encryptCreds(t *testing.T, c *crypto.Cipher, creds routing.DecryptedCredentials) string {
	t.Helper()
	raw, err := json.Marshal(creds)
	if err != nil {
		t.Fatalf("json.Marshal creds: %v", err)
	}
	enc, err := c.Encrypt(raw)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	return enc
}

func decryptCreds(t *testing.T, c *crypto.Cipher, encrypted string) routing.DecryptedCredentials {
	t.Helper()
	raw, err := c.Decrypt(encrypted)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	var creds routing.DecryptedCredentials
	if err := json.Unmarshal(raw, &creds); err != nil {
		t.Fatalf("json.Unmarshal creds: %v", err)
	}
	return creds
}

func TestLoginFlowPKCEPersistsEncryptedTokensAndLogout(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	accessToken := makeTestJWT(chainedAccessClaims(now.Add(time.Hour), "acct-1", "codex@example.com", "plus"))
	idToken := makeTestJWT(map[string]any{
		"email": "codex@example.com",
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-1",
			"chatgpt_plan_type":  "plus",
		},
	})
	var (
		mu            sync.Mutex
		tokenRequests []string
		challengeSeen string
		verifierSeen  string
		redirectSeen  string
		grantTypeSeen string
	)
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth/token" || r.Method != http.MethodPost {
			http.Error(w, "bad endpoint", http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(body))
		mu.Lock()
		tokenRequests = append(tokenRequests, r.URL.Path)
		grantTypeSeen = form.Get("grant_type")
		redirectSeen = form.Get("redirect_uri")
		verifierSeen = form.Get("code_verifier")
		mu.Unlock()
		if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			http.Error(w, "bad content type", http.StatusBadRequest)
			return
		}
		if form.Get("grant_type") != "authorization_code" ||
			form.Get("code") != "auth-code-1" ||
			form.Get("client_id") != "test-client" {
			http.Error(w, `{"error":"invalid_request"}`, http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256([]byte(form.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != challengeSeen {
			http.Error(w, "pkce mismatch", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"refresh-1","id_token":%q,"token_type":"Bearer","expires_in":3600}`,
			accessToken, idToken)
	}))
	defer tokenSrv.Close()

	cipher := testCipher(t)
	providerID := uuid.New()
	store := newMemoryStore(domain.ProviderInstance{
		ID:          providerID,
		Name:        "codex",
		AdapterType: domain.ProtocolOpenAIResponses,
		BaseURL:     BackendBaseURL,
		AuthType:    domain.AuthTypeCodexOAuth,
		Enabled:     true,
	})
	mgr := NewManager(Options{
		Issuer:      tokenSrv.URL,
		ClientID:    "test-client",
		RedirectURI: "http://127.0.0.1:8080/api/codex/oauth/callback",
		HTTPClient:  tokenSrv.Client(),
		Now:         func() time.Time { return now },
	}, store, cipher)

	start, err := mgr.StartLogin(context.Background(), providerID, "http://router.local")
	if err != nil {
		t.Fatalf("StartLogin: %v", err)
	}
	if start.RedirectURI != "http://127.0.0.1:8080/api/codex/oauth/callback" {
		t.Fatalf("unexpected redirect URI %q", start.RedirectURI)
	}
	authURL, err := url.Parse(start.AuthorizationURL)
	if err != nil {
		t.Fatalf("parse authorization URL: %v", err)
	}
	if authURL.Path != "/oauth/authorize" {
		t.Fatalf("unexpected authorize path %q", authURL.Path)
	}
	q := authURL.Query()
	for key, want := range map[string]string{
		"response_type":              "code",
		"client_id":                  "test-client",
		"redirect_uri":               "http://127.0.0.1:8080/api/codex/oauth/callback",
		"state":                      start.State,
		"code_challenge_method":      "S256",
		"scope":                      DefaultScope,
		"id_token_add_organizations": "true",
		"codex_cli_simplified_flow":  "true",
		"originator":                 Originator,
	} {
		if got := q.Get(key); got != want {
			t.Fatalf("authorize param %s = %q, want %q", key, got, want)
		}
	}
	challengeSeen = q.Get("code_challenge")
	if challengeSeen == "" {
		t.Fatal("authorize URL is missing code_challenge")
	}

	// Pending status before callback must not expose any tokens.
	pending, err := mgr.Status(context.Background(), providerID)
	if err != nil {
		t.Fatalf("Status pending: %v", err)
	}
	if pending.Connected || pending.Status != loginPending || pending.LoginStatus != loginPending {
		t.Fatalf("unexpected pending status: %+v", pending)
	}

	if _, err := mgr.CompleteLogin(context.Background(), "unknown-state", "code"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState for unknown state, got %v", err)
	}

	res, err := mgr.CompleteLogin(context.Background(), start.State, "auth-code-1")
	if err != nil {
		t.Fatalf("CompleteLogin: %v", err)
	}
	if res.Status != loginCompleted || res.AccountID != "acct-1" || res.Email != "codex@example.com" || res.PlanType != "plus" {
		t.Fatalf("unexpected login result: %+v", res)
	}
	mu.Lock()
	gotGrant := grantTypeSeen
	gotRedirect := redirectSeen
	gotVerifier := verifierSeen
	mu.Unlock()
	if gotGrant != "authorization_code" || gotRedirect != "http://127.0.0.1:8080/api/codex/oauth/callback" || gotVerifier == "" {
		t.Fatalf("unexpected token exchange request: grant=%q redirect=%q verifier=%q", gotGrant, gotRedirect, gotVerifier)
	}

	encrypted := store.rawEncrypted(providerID)
	if encrypted == "" {
		t.Fatal("expected encrypted credentials to be stored")
	}
	for _, secret := range []string{accessToken, "refresh-1", idToken} {
		if strings.Contains(encrypted, secret) {
			t.Fatal("encrypted credentials contain plaintext token material")
		}
	}
	creds := decryptCreds(t, cipher, encrypted)
	if creds.AccessToken != accessToken || creds.RefreshToken != "refresh-1" || creds.IDToken != idToken {
		t.Fatalf("stored tokens mismatch: %+v", creds)
	}
	if creds.AccountID != "acct-1" || creds.Email != "codex@example.com" || creds.PlanType != "plus" {
		t.Fatalf("stored identity mismatch: %+v", creds)
	}
	if creds.ExpiresAt != now.Add(time.Hour).Unix() {
		t.Fatalf("stored expires_at = %d, want %d", creds.ExpiresAt, now.Add(time.Hour).Unix())
	}
	if creds.OAuthIssuer != tokenSrv.URL || creds.OAuthClientID != "test-client" {
		t.Fatalf("stored oauth provenance mismatch: %+v", creds)
	}

	// State is single-use.
	if _, err := mgr.CompleteLogin(context.Background(), start.State, "auth-code-1"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected state replay to fail, got %v", err)
	}

	status, err := mgr.Status(context.Background(), providerID)
	if err != nil {
		t.Fatalf("Status connected: %v", err)
	}
	if !status.Connected || status.Status != "connected" || status.AccountID != "acct-1" ||
		status.Email != "codex@example.com" || status.PlanType != "plus" || !status.HasRefreshToken ||
		status.TokenExpiresAt == nil || !status.TokenExpiresAt.Equal(now.Add(time.Hour)) || status.TokenExpired {
		t.Fatalf("unexpected connected status: %+v", status)
	}
	statusRaw, _ := json.Marshal(status)
	for _, secret := range []string{accessToken, "refresh-1", idToken} {
		if strings.Contains(string(statusRaw), secret) {
			t.Fatalf("status JSON leaked token material: %s", statusRaw)
		}
	}

	if err := mgr.Logout(context.Background(), providerID); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if store.rawEncrypted(providerID) != "" {
		t.Fatal("Logout did not clear encrypted credentials")
	}
	afterLogout, err := mgr.Status(context.Background(), providerID)
	if err != nil {
		t.Fatalf("Status after logout: %v", err)
	}
	if afterLogout.Connected || afterLogout.Status != "not_connected" {
		t.Fatalf("unexpected status after logout: %+v", afterLogout)
	}
}

func TestLoginFailureAndStateExpiry(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"code was already used"}`))
	}))
	defer tokenSrv.Close()

	cipher := testCipher(t)
	providerID := uuid.New()
	store := newMemoryStore(domain.ProviderInstance{
		ID:       providerID,
		Name:     "codex",
		AuthType: domain.AuthTypeCodexOAuth,
		Enabled:  true,
	})
	mgr := NewManager(Options{
		Issuer:      tokenSrv.URL,
		ClientID:    "test-client",
		RedirectURI: "http://127.0.0.1:8080/api/codex/oauth/callback",
		HTTPClient:  tokenSrv.Client(),
		Now:         func() time.Time { return now },
		LoginTTL:    5 * time.Minute,
	}, store, cipher)

	start, err := mgr.StartLogin(context.Background(), providerID, "")
	if err != nil {
		t.Fatalf("StartLogin: %v", err)
	}
	_, err = mgr.CompleteLogin(context.Background(), start.State, "bad-code")
	var oauthErr *OAuthError
	if !errors.As(err, &oauthErr) {
		t.Fatalf("expected OAuthError, got %v", err)
	}
	if oauthErr.StatusCode != http.StatusBadRequest || oauthErr.Code != "invalid_grant" {
		t.Fatalf("unexpected OAuthError: %+v", oauthErr)
	}
	if strings.Contains(err.Error(), "bad-code") {
		t.Fatal("OAuth error leaked authorization code")
	}
	status, err := mgr.Status(context.Background(), providerID)
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if status.Connected || status.Status != loginFailed || status.LoginStatus != loginFailed || status.Error == "" {
		t.Fatalf("unexpected failed status: %+v", status)
	}

	// State expiry
	start2, err := mgr.StartLogin(context.Background(), providerID, "")
	if err != nil {
		t.Fatalf("StartLogin 2: %v", err)
	}
	now = now.Add(6 * time.Minute)
	if _, err := mgr.CompleteLogin(context.Background(), start2.State, "code"); !errors.Is(err, ErrStateExpired) {
		t.Fatalf("expected ErrStateExpired, got %v", err)
	}
	expired, err := mgr.Status(context.Background(), providerID)
	if err != nil {
		t.Fatalf("Status expired: %v", err)
	}
	if expired.Status != loginExpired && expired.LoginStatus != loginExpired {
		t.Fatalf("expected login expired status, got %+v", expired)
	}

	// Non-codex providers are rejected.
	if _, err := mgr.StartLogin(context.Background(), uuid.New(), ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found for unknown provider, got %v", err)
	}
	apiProviderID := uuid.New()
	store.providers[apiProviderID] = domain.ProviderInstance{ID: apiProviderID, AuthType: domain.AuthTypeAPIKey}
	if _, err := mgr.StartLogin(context.Background(), apiProviderID, ""); !errors.Is(err, ErrNotCodexProvider) {
		t.Fatalf("expected ErrNotCodexProvider, got %v", err)
	}
}

func TestEnsureFreshRefreshesProactivelyAndAfterUnauthorized(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	clock := func() time.Time { return now }

	var (
		mu       sync.Mutex
		requests []map[string]any
		tokens   = []string{"access-new-1", "access-new-2"}
	)
	exp := now.Add(time.Hour)
	accessClaims := func(token string) map[string]any {
		return chainedAccessClaims(exp, "acct-1", "codex@example.com", "pro")
	}
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth/token" || r.Method != http.MethodPost {
			http.Error(w, "bad endpoint", http.StatusNotFound)
			return
		}
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "expected JSON refresh request", http.StatusBadRequest)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		mu.Lock()
		requests = append(requests, body)
		idx := len(requests) - 1
		if idx >= len(tokens) {
			idx = len(tokens) - 1
		}
		accessTok := tokens[idx]
		mu.Unlock()
		access := makeTestJWT(accessClaims(accessTok))
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"refresh-%d","expires_in":3600}`,
			access, idx+2)
	}))
	defer tokenSrv.Close()

	cipher := testCipher(t)
	providerID := uuid.New()
	initial := routing.DecryptedCredentials{
		AccessToken:   "access-expired",
		RefreshToken:  "refresh-1",
		AccountID:     "acct-1",
		Email:         "codex@example.com",
		PlanType:      "plus",
		ExpiresAt:     now.Add(-time.Minute).Unix(),
		OAuthIssuer:   tokenSrv.URL,
		OAuthClientID: "test-client",
	}
	store := newMemoryStore(domain.ProviderInstance{
		ID:                   providerID,
		Name:                 "codex",
		AdapterType:          domain.ProtocolOpenAIResponses,
		BaseURL:              BackendBaseURL,
		AuthType:             domain.AuthTypeCodexOAuth,
		EncryptedCredentials: encryptCreds(t, cipher, initial),
		Enabled:              true,
	})
	mgr := NewManager(Options{
		Issuer:     tokenSrv.URL,
		ClientID:   "test-client",
		HTTPClient: tokenSrv.Client(),
		Now:        clock,
	}, store, cipher)

	_, fresh, err := mgr.EnsureFresh(context.Background(), providerID)
	if err != nil {
		t.Fatalf("EnsureFresh: %v", err)
	}
	if fresh.AccessToken != makeTestJWT(accessClaims("access-new-1")) {
		t.Fatalf("expected refreshed access token, got %q", fresh.AccessToken)
	}
	if fresh.RefreshToken != "refresh-2" {
		t.Fatalf("expected rotated refresh token refresh-2, got %q", fresh.RefreshToken)
	}
	if fresh.ExpiresAt != exp.Unix() {
		t.Fatalf("expected expires_at %d, got %d", exp.Unix(), fresh.ExpiresAt)
	}
	if fresh.AccountID != "acct-1" || fresh.Email != "codex@example.com" || fresh.PlanType != "pro" {
		t.Fatalf("expected identity claims refreshed, got %+v", fresh)
	}
	stored := decryptCreds(t, cipher, store.rawEncrypted(providerID))
	if stored.AccessToken != fresh.AccessToken || stored.RefreshToken != "refresh-2" {
		t.Fatalf("rotated credentials were not persisted: %+v", stored)
	}
	mu.Lock()
	if len(requests) != 1 {
		t.Fatalf("expected 1 refresh request, got %d", len(requests))
	}
	req0 := requests[0]
	mu.Unlock()
	if req0["grant_type"] != "refresh_token" || req0["client_id"] != "test-client" ||
		req0["refresh_token"] != "refresh-1" || req0["refresh_reason"] != "proactive_expiry" {
		t.Fatalf("unexpected proactive refresh request: %+v", req0)
	}

	// Still fresh: no second token request.
	if _, _, err := mgr.EnsureFresh(context.Background(), providerID); err != nil {
		t.Fatalf("second EnsureFresh: %v", err)
	}
	mu.Lock()
	if len(requests) != 1 {
		t.Fatalf("expected no refresh while token is fresh, got %d requests", len(requests))
	}
	mu.Unlock()

	// ForceRefresh with a non-matching rejected token must reuse the rotated token.
	if _, creds, err := mgr.ForceRefresh(context.Background(), providerID, "some-older-token"); err != nil || creds.AccessToken != fresh.AccessToken {
		t.Fatalf("ForceRefresh with stale rejected token = %+v, err=%v", creds, err)
	}
	mu.Lock()
	if len(requests) != 1 {
		t.Fatalf("expected no refresh for non-matching rejected token, got %d", len(requests))
	}
	mu.Unlock()

	// Actual 401 recovery forces refresh with unauthorized_recovery reason.
	_, recovered, err := mgr.ForceRefresh(context.Background(), providerID, fresh.AccessToken)
	if err != nil {
		t.Fatalf("ForceRefresh unauthorized recovery: %v", err)
	}
	if recovered.AccessToken != makeTestJWT(accessClaims("access-new-2")) || recovered.RefreshToken != "refresh-3" {
		t.Fatalf("unexpected unauthorized recovery credentials: %+v", recovered)
	}
	mu.Lock()
	if len(requests) != 2 {
		t.Fatalf("expected 2 refresh requests total, got %d", len(requests))
	}
	req1 := requests[1]
	mu.Unlock()
	if req1["refresh_reason"] != "unauthorized_recovery" || req1["refresh_token"] != "refresh-2" {
		t.Fatalf("unexpected recovery refresh request: %+v", req1)
	}
	if store.updateCount() != 2 {
		t.Fatalf("expected 2 credential persisting updates, got %d", store.updateCount())
	}
}

func TestEnsureFreshRequiresRefreshToken(t *testing.T) {
	now := time.Now().UTC()
	cipher := testCipher(t)
	providerID := uuid.New()
	store := newMemoryStore(domain.ProviderInstance{
		ID:       providerID,
		Name:     "codex",
		AuthType: domain.AuthTypeCodexOAuth,
		EncryptedCredentials: encryptCreds(t, cipher, routing.DecryptedCredentials{
			AccessToken: "expired",
			ExpiresAt:   now.Add(-time.Minute).Unix(),
		}),
		Enabled: true,
	})
	mgr := NewManager(Options{HTTPClient: http.DefaultClient, Now: func() time.Time { return now }}, store, cipher)
	if _, _, err := mgr.EnsureFresh(context.Background(), providerID); !errors.Is(err, ErrLoginRequired) {
		t.Fatalf("expected ErrLoginRequired when refresh token is missing, got %v", err)
	}
}

func TestParseCallbackInput(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		want      CallbackParams
		wantError bool
	}{
		{
			name: "full localhost callback URL",
			raw:  "http://127.0.0.1:1455/auth/callback?code=abc%2F123&state=st-1",
			want: CallbackParams{State: "st-1", Code: "abc/123"},
		},
		{
			name: "public router callback URL with fragment",
			raw:  "https://router.example.com/api/codex/oauth/callback?state=st-2&code=xyz#done",
			want: CallbackParams{State: "st-2", Code: "xyz"},
		},
		{
			name: "bare query string",
			raw:  "?code=bare-code&state=bare-state",
			want: CallbackParams{State: "bare-state", Code: "bare-code"},
		},
		{
			name: "query without leading question mark",
			raw:  "state=q-state&code=q-code",
			want: CallbackParams{State: "q-state", Code: "q-code"},
		},
		{
			name: "quoted input",
			raw:  `"http://127.0.0.1:1457/auth/callback?code=c1&state=s1"`,
			want: CallbackParams{State: "s1", Code: "c1"},
		},
		{
			name: "provider error callback",
			raw:  "http://127.0.0.1:1455/auth/callback?error=access_denied&error_description=User%20denied&state=st-3",
			want: CallbackParams{State: "st-3", Error: "access_denied", ErrorDescription: "User denied"},
		},
		{name: "empty", raw: "  ", wantError: true},
		{name: "no query params", raw: "http://127.0.0.1:1455/auth/callback", wantError: true},
		{name: "missing state", raw: "http://127.0.0.1:1455/auth/callback?code=only-code", wantError: true},
		{name: "missing code", raw: "http://127.0.0.1:1455/auth/callback?state=only-state", wantError: true},
	}
	for _, tc := range cases {
		got, err := ParseCallbackInput(tc.raw)
		if tc.wantError {
			if err == nil {
				t.Fatalf("%s: expected error, got %+v", tc.name, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
		if got != tc.want {
			t.Fatalf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestManualRedirectOverrideAndProviderScopedCompletion(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	const manualRedirect = "http://127.0.0.1:1455/auth/callback"
	var (
		mu           sync.Mutex
		redirectUsed string
	)
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		redirectUsed = r.Form.Get("redirect_uri")
		mu.Unlock()
		if r.Form.Get("redirect_uri") != manualRedirect || r.Form.Get("code") != "manual-code" {
			http.Error(w, `{"error":"invalid_request"}`, http.StatusBadRequest)
			return
		}
		access := makeTestJWT(chainedAccessClaims(now.Add(time.Hour), "acct-m", "manual@example.com", "pro"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"rt-m","expires_in":3600}`, access)
	}))
	defer tokenSrv.Close()

	cipher := testCipher(t)
	providerA := uuid.New()
	providerB := uuid.New()
	store := newMemoryStore(domain.ProviderInstance{
		ID:       providerA,
		Name:     "codex-a",
		AuthType: domain.AuthTypeCodexOAuth,
		Enabled:  true,
	})
	store.providers[providerB] = domain.ProviderInstance{
		ID:       providerB,
		Name:     "codex-b",
		AuthType: domain.AuthTypeCodexOAuth,
		Enabled:  true,
	}
	mgr := NewManager(Options{
		Issuer:     tokenSrv.URL,
		ClientID:   "test-client",
		HTTPClient: tokenSrv.Client(),
		Now:        func() time.Time { return now },
	}, store, cipher)

	// Invalid redirect URI override is rejected as validation error.
	if _, err := mgr.StartLoginWithRedirect(context.Background(), providerA, "", "ftp://bad.example/cb"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected validation error for invalid redirect override, got %v", err)
	}

	start, err := mgr.StartLoginWithRedirect(context.Background(), providerA, "", manualRedirect)
	if err != nil {
		t.Fatalf("StartLoginWithRedirect: %v", err)
	}
	if start.RedirectURI != manualRedirect {
		t.Fatalf("start.RedirectURI = %q, want %q", start.RedirectURI, manualRedirect)
	}
	authURL, err := url.Parse(start.AuthorizationURL)
	if err != nil {
		t.Fatalf("parse authorize URL: %v", err)
	}
	if authURL.Query().Get("redirect_uri") != manualRedirect {
		t.Fatalf("authorize redirect_uri = %q, want %q", authURL.Query().Get("redirect_uri"), manualRedirect)
	}

	// A state belonging to provider A must not be consumable or failable through provider B.
	if _, err := mgr.CompleteLoginForProvider(context.Background(), providerB, start.State, "manual-code"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState for wrong provider completion, got %v", err)
	}
	if err := mgr.FailLoginForProvider(providerB, start.State, "access_denied", ""); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState for wrong provider failure, got %v", err)
	}
	if st, err := mgr.Status(context.Background(), providerA); err != nil || st.LoginStatus != loginPending {
		t.Fatalf("wrong-provider calls must not consume or fail the flow: %+v err=%v", st, err)
	}

	// Parsing a pasted callback URL and completing on the owning provider succeeds.
	params, err := ParseCallbackInput(manualRedirect + "?code=manual-code&state=" + url.QueryEscape(start.State))
	if err != nil {
		t.Fatalf("ParseCallbackInput: %v", err)
	}
	res, err := mgr.CompleteLoginForProvider(context.Background(), providerA, params.State, params.Code)
	if err != nil {
		t.Fatalf("CompleteLoginForProvider: %v", err)
	}
	if res.ProviderID != providerA || res.AccountID != "acct-m" || res.Email != "manual@example.com" || res.PlanType != "pro" {
		t.Fatalf("unexpected manual login result: %+v", res)
	}
	mu.Lock()
	gotRedirect := redirectUsed
	mu.Unlock()
	if gotRedirect != manualRedirect {
		t.Fatalf("token exchange used redirect_uri %q, want %q", gotRedirect, manualRedirect)
	}
	creds := decryptCreds(t, cipher, store.rawEncrypted(providerA))
	if creds.AccessToken == "" || creds.RefreshToken != "rt-m" {
		t.Fatalf("manual login credentials not persisted: %+v", creds)
	}
	if store.rawEncrypted(providerB) != "" {
		t.Fatal("provider B must not receive provider A's credentials")
	}
}

func TestDefaultRedirectURIUsesCodexLoopbackForPublicClient(t *testing.T) {
	mgr := NewManager(DefaultOptions(), nil, nil)
	// Default Codex CLI client/issuer: OpenAI only allows loopback redirect URIs,
	// so the router origin callback must not be used by default.
	got, err := mgr.RedirectURI("https://router.example.com")
	if err != nil {
		t.Fatalf("RedirectURI: %v", err)
	}
	if got != DefaultLoopbackRedirectURI {
		t.Fatalf("RedirectURI = %q, want %q", got, DefaultLoopbackRedirectURI)
	}

	// Custom issuer/client keeps the origin-based router callback.
	custom := NewManager(Options{Issuer: "https://issuer.example.test", ClientID: "custom-client"}, nil, nil)
	got, err = custom.RedirectURI("https://router.example.com")
	if err != nil {
		t.Fatalf("custom RedirectURI: %v", err)
	}
	if got != "https://router.example.com"+CallbackPath {
		t.Fatalf("custom RedirectURI = %q", got)
	}

	// Explicit redirect override always wins.
	explicit := NewManager(Options{Issuer: DefaultIssuer, ClientID: DefaultClientID, RedirectURI: "https://proxy.example.com/cb"}, nil, nil)
	got, err = explicit.RedirectURI("https://router.example.com")
	if err != nil || got != "https://proxy.example.com/cb" {
		t.Fatalf("explicit RedirectURI = %q, err=%v", got, err)
	}
}

func TestDeviceLoginPollsAndPersistsTokens(t *testing.T) {
	now := time.Now().UTC()
	access := makeTestJWT(chainedAccessClaims(now.Add(time.Hour), "acct-dev", "device@example.com", "pro"))

	var (
		mu           sync.Mutex
		usercodeHits int
		pollHits     int
		tokenForm    map[string]string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/accounts/deviceauth/usercode":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			usercodeHits++
			mu.Unlock()
			if body["client_id"] != "test-client" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
				return
			}
			_, _ = w.Write([]byte(`{"device_auth_id":"dev-1","user_code":"ABCD-1234","interval":"0"}`))
		case r.URL.Path == "/api/accounts/deviceauth/token":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			pollHits++
			hit := pollHits
			mu.Unlock()
			if body["device_auth_id"] != "dev-1" || body["user_code"] != "ABCD-1234" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if hit == 1 {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
				return
			}
			_, _ = w.Write([]byte(`{"authorization_code":"device-code-1","code_challenge":"ch","code_verifier":"device-verifier-1"}`))
		case r.URL.Path == "/oauth/token":
			if err := r.ParseForm(); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			tokenForm = map[string]string{
				"grant_type":    r.Form.Get("grant_type"),
				"code":          r.Form.Get("code"),
				"redirect_uri":  r.Form.Get("redirect_uri"),
				"code_verifier": r.Form.Get("code_verifier"),
				"client_id":     r.Form.Get("client_id"),
			}
			mu.Unlock()
			_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"rt-dev","expires_in":3600}`, access)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cipher := testCipher(t)
	providerID := uuid.New()
	store := newMemoryStore(domain.ProviderInstance{
		ID:       providerID,
		Name:     "codex-dev",
		AuthType: domain.AuthTypeCodexOAuth,
		Enabled:  true,
	})
	mgr := NewManager(Options{
		Issuer:     srv.URL,
		ClientID:   "test-client",
		HTTPClient: srv.Client(),
		Now:        func() time.Time { return now },
	}, store, cipher)

	start, err := mgr.StartDeviceLogin(context.Background(), providerID)
	if err != nil {
		t.Fatalf("StartDeviceLogin: %v", err)
	}
	if start.VerificationURL != srv.URL+"/codex/device" || start.UserCode != "ABCD-1234" {
		t.Fatalf("unexpected device start: %+v", start)
	}

	deadline := time.Now().Add(5 * time.Second)
	var status Status
	for time.Now().Before(deadline) {
		status, err = mgr.Status(context.Background(), providerID)
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
		if status.Connected {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !status.Connected || status.Status != "connected" || status.AccountID != "acct-dev" ||
		status.Email != "device@example.com" || status.PlanType != "pro" {
		t.Fatalf("device login did not complete: %+v", status)
	}
	mu.Lock()
	gotForm := tokenForm
	hits := pollHits
	mu.Unlock()
	if usercodeHits != 1 || hits != 2 {
		t.Fatalf("unexpected device request counts: usercode=%d polls=%d", usercodeHits, hits)
	}
	if gotForm["grant_type"] != "authorization_code" || gotForm["code"] != "device-code-1" ||
		gotForm["code_verifier"] != "device-verifier-1" || gotForm["client_id"] != "test-client" ||
		gotForm["redirect_uri"] != srv.URL+"/deviceauth/callback" {
		t.Fatalf("unexpected device token exchange: %+v", gotForm)
	}
	creds := decryptCreds(t, cipher, store.rawEncrypted(providerID))
	if creds.AccessToken != access || creds.RefreshToken != "rt-dev" || creds.AccountID != "acct-dev" {
		t.Fatalf("device login credentials not persisted: %+v", creds)
	}
}

func TestDeviceLoginFailureMarksFailed(t *testing.T) {
	now := time.Now().UTC()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/accounts/deviceauth/usercode":
			_, _ = w.Write([]byte(`{"device_auth_id":"dev-bad","user_code":"DENY-0000","interval":"0"}`))
		case "/api/accounts/deviceauth/token":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"authorization_declined"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cipher := testCipher(t)
	providerID := uuid.New()
	store := newMemoryStore(domain.ProviderInstance{
		ID:       providerID,
		Name:     "codex-dev",
		AuthType: domain.AuthTypeCodexOAuth,
		Enabled:  true,
	})
	mgr := NewManager(Options{
		Issuer:     srv.URL,
		ClientID:   "test-client",
		HTTPClient: srv.Client(),
		Now:        func() time.Time { return now },
	}, store, cipher)

	if _, err := mgr.StartDeviceLogin(context.Background(), providerID); err != nil {
		t.Fatalf("StartDeviceLogin: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var status Status
	for time.Now().Before(deadline) {
		st, err := mgr.Status(context.Background(), providerID)
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
		status = st
		if status.LoginStatus == loginFailed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if status.Connected || status.LoginStatus != loginFailed || !strings.Contains(status.Error, "authorization_declined") {
		t.Fatalf("expected failed device login status, got %+v", status)
	}
	if store.rawEncrypted(providerID) != "" {
		t.Fatal("failed device login must not store credentials")
	}
}
