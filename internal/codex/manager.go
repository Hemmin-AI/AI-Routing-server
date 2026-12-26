package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/config"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/google/uuid"
)

const (
	defaultLoginTTL       = 10 * time.Minute
	defaultDeviceLoginTTL = 15 * time.Minute
	minDevicePoll         = 50 * time.Millisecond
	defaultHTTPTimeout    = 30 * time.Second

	loginPending   = "pending"
	loginCompleted = "completed"
	loginFailed    = "failed"
	loginExpired   = "expired"
)

// CredentialStore is the subset of provider persistence required by Manager.
type CredentialStore interface {
	GetProvider(ctx context.Context, id uuid.UUID) (domain.ProviderInstance, error)
	UpdateProviderCredentials(ctx context.Context, id uuid.UUID, encrypted string) (domain.ProviderInstance, error)
}

// Options configures the Codex OAuth endpoints and login lifetimes.
type Options struct {
	Issuer      string
	ClientID    string
	RedirectURI string
	HTTPClient  *http.Client
	Now         func() time.Time
	LoginTTL    time.Duration
}

// DefaultOptions returns the public Codex CLI OAuth defaults.
func DefaultOptions() Options {
	return Options{
		Issuer:   DefaultIssuer,
		ClientID: DefaultClientID,
	}
}

// OptionsFromConfig converts bootstrap config into Manager options.
func OptionsFromConfig(cfg config.CodexOAuthConfig) Options {
	return Options{
		Issuer:      cfg.Issuer,
		ClientID:    cfg.ClientID,
		RedirectURI: cfg.RedirectURI,
	}
}

// Manager owns Codex OAuth login flow state and token refresh persistence.
type Manager struct {
	issuer      string
	clientID    string
	redirectURI string
	httpClient  *http.Client
	now         func() time.Time
	loginTTL    time.Duration
	store       CredentialStore
	cipher      storage.KeyCipher

	mu               sync.Mutex
	providerLocks    map[uuid.UUID]*sync.Mutex
	flowsByState     map[string]*loginFlow
	latestByProvider map[uuid.UUID]*loginFlow
}

type loginFlow struct {
	providerID      uuid.UUID
	device          bool
	verifier        string
	redirectURI     string
	verificationURL string
	userCode        string
	startedAt       time.Time
	expiresAt       time.Time
	status          string
	errMsg          string
	completedAt     *time.Time
	cancel          context.CancelFunc
}

// DeviceLoginStart is returned by StartDeviceLogin for the admin device login
// initiation endpoint. The user enters UserCode at VerificationURL.
type DeviceLoginStart struct {
	ProviderID      uuid.UUID `json:"provider_id"`
	VerificationURL string    `json:"verification_url"`
	UserCode        string    `json:"user_code"`
	IntervalSeconds int       `json:"interval_seconds"`
	ExpiresAt       time.Time `json:"expires_at"`
}

// LoginStart is returned by StartLogin for the admin initiation endpoint.
type LoginStart struct {
	ProviderID       uuid.UUID `json:"provider_id"`
	AuthorizationURL string    `json:"authorization_url"`
	State            string    `json:"state"`
	RedirectURI      string    `json:"redirect_uri"`
	ExpiresAt        time.Time `json:"expires_at"`
}

// LoginResult summarizes a successful authorization-code exchange.
type LoginResult struct {
	ProviderID uuid.UUID `json:"provider_id"`
	Status     string    `json:"status"`
	AccountID  string    `json:"account_id,omitempty"`
	Email      string    `json:"email,omitempty"`
	PlanType   string    `json:"plan_type,omitempty"`
}

// Status is the token-free login/auth status returned to administrators.
type Status struct {
	ProviderID      uuid.UUID  `json:"provider_id"`
	Connected       bool       `json:"connected"`
	Status          string     `json:"status"`
	LoginStatus     string     `json:"login_status,omitempty"`
	AccountID       string     `json:"account_id,omitempty"`
	Email           string     `json:"email,omitempty"`
	PlanType        string     `json:"plan_type,omitempty"`
	TokenExpiresAt  *time.Time `json:"token_expires_at,omitempty"`
	TokenExpired    bool       `json:"token_expired"`
	HasRefreshToken bool       `json:"has_refresh_token"`
	LoginExpiresAt  *time.Time `json:"login_expires_at,omitempty"`
	VerificationURL string     `json:"verification_url,omitempty"`
	UserCode        string     `json:"user_code,omitempty"`
	Error           string     `json:"error,omitempty"`
}

// NewManager constructs a Codex OAuth manager. A nil store makes login and
// refresh unavailable; discovery/gateway can still apply static credentials.
func NewManager(opts Options, store CredentialStore, cipher storage.KeyCipher) *Manager {
	issuer := strings.TrimRight(strings.TrimSpace(opts.Issuer), "/")
	if issuer == "" {
		issuer = DefaultIssuer
	}
	clientID := strings.TrimSpace(opts.ClientID)
	if clientID == "" {
		clientID = DefaultClientID
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	ttl := opts.LoginTTL
	if ttl <= 0 {
		ttl = defaultLoginTTL
	}
	return &Manager{
		issuer:           issuer,
		clientID:         clientID,
		redirectURI:      strings.TrimSpace(opts.RedirectURI),
		httpClient:       httpClient,
		now:              nowFn,
		loginTTL:         ttl,
		store:            store,
		cipher:           cipher,
		providerLocks:    map[uuid.UUID]*sync.Mutex{},
		flowsByState:     map[string]*loginFlow{},
		latestByProvider: map[uuid.UUID]*loginFlow{},
	}
}

// Issuer returns the configured OAuth issuer.
func (m *Manager) Issuer() string { return m.issuer }

// ClientID returns the configured OAuth client ID.
func (m *Manager) ClientID() string { return m.clientID }

// RedirectURI resolves the OAuth callback URL.
//
// Precedence:
//  1. CODEX_OAUTH_REDIRECT_URI when explicitly configured.
//  2. The Codex CLI loopback callback (http://127.0.0.1:1455/auth/callback)
//     when using the public Codex CLI client/issuer defaults, because OpenAI
//     only allows Codex CLI loopback redirect URIs for that client.
//  3. <request origin>/api/codex/oauth/callback for custom issuers/clients.
func (m *Manager) RedirectURI(origin string) (string, error) {
	if m.redirectURI != "" {
		if err := validateURL(m.redirectURI); err != nil {
			return "", fmt.Errorf("CODEX_OAUTH_REDIRECT_URI is invalid: %w", err)
		}
		return m.redirectURI, nil
	}
	if m.issuer == DefaultIssuer && m.clientID == DefaultClientID {
		return DefaultLoopbackRedirectURI, nil
	}
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin == "" {
		return "", errors.New("request origin is required to build the codex oauth redirect URI")
	}
	redirect := origin + CallbackPath
	if err := validateURL(redirect); err != nil {
		return "", fmt.Errorf("invalid codex oauth redirect URI: %w", err)
	}
	return redirect, nil
}

func validateURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be a valid http/https URL")
	}
	return nil
}

// StartLogin begins a PKCE authorization-code login for the given provider.
func (m *Manager) StartLogin(ctx context.Context, providerID uuid.UUID, origin string) (LoginStart, error) {
	return m.StartLoginWithRedirect(ctx, providerID, origin, "")
}

// StartLoginWithRedirect begins a PKCE authorization-code login, optionally
// overriding the callback URL. An override is useful behind a reverse proxy
// with a public callback URL or for manual callback paste flows using a
// Codex CLI allow-listed localhost redirect URI.
func (m *Manager) StartLoginWithRedirect(ctx context.Context, providerID uuid.UUID, origin, redirectOverride string) (LoginStart, error) {
	if m.store == nil {
		return LoginStart{}, errors.New("codex oauth credential store is not configured")
	}
	pi, err := m.store.GetProvider(ctx, providerID)
	if err != nil {
		return LoginStart{}, err
	}
	if pi.AuthType != domain.AuthTypeCodexOAuth {
		return LoginStart{}, ErrNotCodexProvider
	}
	var redirectURI string
	if override := strings.TrimSpace(redirectOverride); override != "" {
		if err := validateURL(override); err != nil {
			return LoginStart{}, fmt.Errorf("%w: redirect_uri %v", domain.ErrValidation, err)
		}
		redirectURI = override
	} else {
		redirectURI, err = m.RedirectURI(origin)
		if err != nil {
			return LoginStart{}, err
		}
	}
	state, err := generateState()
	if err != nil {
		return LoginStart{}, err
	}
	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		return LoginStart{}, err
	}
	authorizationURL, err := BuildAuthorizationURL(m.issuer, m.clientID, redirectURI, state, challenge)
	if err != nil {
		return LoginStart{}, err
	}
	now := m.now().UTC()
	expiresAt := now.Add(m.loginTTL)
	flow := &loginFlow{
		providerID:  providerID,
		verifier:    verifier,
		redirectURI: redirectURI,
		startedAt:   now,
		expiresAt:   expiresAt,
		status:      loginPending,
	}

	m.mu.Lock()
	m.pruneExpiredLocked(now)
	if prev := m.latestByProvider[providerID]; prev != nil && prev.cancel != nil {
		prev.cancel()
	}
	for st, existing := range m.flowsByState {
		if existing.providerID == providerID {
			delete(m.flowsByState, st)
		}
	}
	m.flowsByState[state] = flow
	m.latestByProvider[providerID] = flow
	m.mu.Unlock()

	return LoginStart{
		ProviderID:       providerID,
		AuthorizationURL: authorizationURL,
		State:            state,
		RedirectURI:      redirectURI,
		ExpiresAt:        expiresAt,
	}, nil
}

// StartDeviceLogin begins the Codex device-code login flow (equivalent to
// `codex login --device-auth`). It returns the verification URL and one-time
// user code; a background poller exchanges the issued code for tokens and
// persists them once the user approves the login in a browser.
func (m *Manager) StartDeviceLogin(ctx context.Context, providerID uuid.UUID) (DeviceLoginStart, error) {
	if m.store == nil {
		return DeviceLoginStart{}, errors.New("codex oauth credential store is not configured")
	}
	pi, err := m.store.GetProvider(ctx, providerID)
	if err != nil {
		return DeviceLoginStart{}, err
	}
	if pi.AuthType != domain.AuthTypeCodexOAuth {
		return DeviceLoginStart{}, ErrNotCodexProvider
	}
	uc, err := m.requestDeviceUserCode(ctx)
	if err != nil {
		return DeviceLoginStart{}, err
	}
	intervalSec := parseIntervalSeconds(uc.Interval)
	now := m.now().UTC()
	expiresAt := now.Add(defaultDeviceLoginTTL)
	pollCtx, cancel := context.WithTimeout(context.Background(), defaultDeviceLoginTTL)
	flow := &loginFlow{
		providerID:      providerID,
		device:          true,
		verificationURL: strings.TrimRight(m.issuer, "/") + deviceVerificationPath,
		userCode:        uc.UserCode,
		startedAt:       now,
		expiresAt:       expiresAt,
		status:          loginPending,
		cancel:          cancel,
	}

	m.mu.Lock()
	m.pruneExpiredLocked(now)
	if prev := m.latestByProvider[providerID]; prev != nil && prev.cancel != nil {
		prev.cancel()
	}
	for st, existing := range m.flowsByState {
		if existing.providerID == providerID {
			delete(m.flowsByState, st)
		}
	}
	m.latestByProvider[providerID] = flow
	m.mu.Unlock()

	pollInterval := minDevicePoll
	if intervalSec > 0 {
		pollInterval = time.Duration(intervalSec) * time.Second
		if pollInterval < minDevicePoll {
			pollInterval = minDevicePoll
		}
	}
	go m.runDeviceLogin(pollCtx, flow, uc.DeviceAuthID, uc.UserCode, pollInterval)

	return DeviceLoginStart{
		ProviderID:      providerID,
		VerificationURL: flow.verificationURL,
		UserCode:        flow.userCode,
		IntervalSeconds: intervalSec,
		ExpiresAt:       expiresAt,
	}, nil
}

func (m *Manager) runDeviceLogin(ctx context.Context, flow *loginFlow, deviceAuthID, userCode string, interval time.Duration) {
	for {
		if ctx.Err() != nil {
			m.markExpired(flow)
			return
		}
		if !m.now().UTC().Before(flow.expiresAt) {
			m.markExpired(flow)
			return
		}
		tokResp, status, err := m.pollDeviceToken(ctx, deviceAuthID, userCode)
		if err != nil {
			if ctx.Err() != nil {
				m.markExpired(flow)
				return
			}
			m.markFailed(flow, "codex device login polling failed: "+err.Error())
			return
		}
		switch {
		case status >= 200 && status < 300:
			redirectURI := strings.TrimRight(m.issuer, "/") + deviceCallbackPath
			tok, err := m.exchangeCode(ctx, tokResp.AuthorizationCode, redirectURI, tokResp.CodeVerifier)
			if err != nil {
				if ctx.Err() != nil {
					m.markExpired(flow)
					return
				}
				m.markFailed(flow, err.Error())
				return
			}
			if _, err := m.persistFlowTokens(ctx, flow, tok); err != nil {
				return
			}
			return
		case status == http.StatusForbidden || status == http.StatusNotFound:
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				m.markExpired(flow)
				return
			case <-timer.C:
			}
		default:
			msg := firstNonEmpty(tokResp.Error, tokResp.Message, tokResp.ErrorDescription)
			if msg != "" {
				m.markFailed(flow, fmt.Sprintf("codex device login failed (HTTP %d): %s", status, truncateText(msg, 160)))
			} else {
				m.markFailed(flow, fmt.Sprintf("codex device login failed (HTTP %d)", status))
			}
			return
		}
	}
}

func (m *Manager) markExpired(flow *loginFlow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.latestByProvider[flow.providerID] == flow && flow.status == loginPending {
		flow.status = loginExpired
	}
}

func (m *Manager) markCompleted(flow *loginFlow) {
	doneAt := m.now().UTC()
	m.mu.Lock()
	if m.latestByProvider[flow.providerID] == flow {
		flow.status = loginCompleted
		flow.errMsg = ""
		flow.completedAt = &doneAt
	}
	m.mu.Unlock()
}

// persistFlowTokens encrypts and stores tokens for an active login flow.
func (m *Manager) persistFlowTokens(ctx context.Context, flow *loginFlow, tok tokenResponse) (LoginResult, error) {
	providerID := flow.providerID
	m.mu.Lock()
	active := m.latestByProvider[providerID] == flow && flow.status == loginPending
	m.mu.Unlock()
	if !active {
		return LoginResult{}, errors.New("codex login was cancelled")
	}
	creds := routing.DecryptedCredentials{}
	applyTokenResponse(&creds, tok, m.issuer, m.clientID, m.now().UTC())
	encrypted, err := m.encryptCreds(creds)
	if err != nil {
		m.markFailed(flow, "failed to encrypt credentials")
		return LoginResult{}, err
	}
	if _, err := m.store.UpdateProviderCredentials(ctx, providerID, encrypted); err != nil {
		m.markFailed(flow, "failed to persist credentials")
		return LoginResult{}, err
	}
	m.markCompleted(flow)
	return LoginResult{
		ProviderID: providerID,
		Status:     loginCompleted,
		AccountID:  creds.AccountID,
		Email:      creds.Email,
		PlanType:   creds.PlanType,
	}, nil
}

// FailLogin records a provider-reported authorization error for a state.
func (m *Manager) FailLogin(state, code, description string) error {
	return m.failLogin(nil, state, code, description)
}

// FailLoginForProvider is like FailLogin but requires the state to belong to
// providerID; mismatched states are rejected without being consumed.
func (m *Manager) FailLoginForProvider(providerID uuid.UUID, state, code, description string) error {
	return m.failLogin(&providerID, state, code, description)
}

func (m *Manager) failLogin(expectedProvider *uuid.UUID, state, code, description string) error {
	state = strings.TrimSpace(state)
	if state == "" {
		return ErrInvalidState
	}
	msg := strings.TrimSpace(code)
	if desc := strings.TrimSpace(description); desc != "" {
		if msg != "" {
			msg += ": "
		}
		msg += desc
	}
	msg = truncateText(msg, 200)

	m.mu.Lock()
	defer m.mu.Unlock()
	flow := m.flowsByState[state]
	if flow == nil {
		return ErrInvalidState
	}
	if expectedProvider != nil && flow.providerID != *expectedProvider {
		return ErrInvalidState
	}
	delete(m.flowsByState, state)
	if !m.now().UTC().Before(flow.expiresAt) {
		if m.latestByProvider[flow.providerID] == flow {
			flow.status = loginExpired
		}
		return ErrStateExpired
	}
	if m.latestByProvider[flow.providerID] == flow {
		flow.status = loginFailed
		flow.errMsg = msg
		if flow.errMsg == "" {
			flow.errMsg = "authorization was denied"
		}
	}
	return nil
}

// CompleteLogin consumes the state, exchanges the authorization code, and
// persists encrypted credentials for the provider.
func (m *Manager) CompleteLogin(ctx context.Context, state, code string) (LoginResult, error) {
	return m.completeLogin(ctx, nil, state, code)
}

// CompleteLoginForProvider is like CompleteLogin but requires the state to
// belong to providerID; mismatched states are rejected without being consumed.
func (m *Manager) CompleteLoginForProvider(ctx context.Context, providerID uuid.UUID, state, code string) (LoginResult, error) {
	return m.completeLogin(ctx, &providerID, state, code)
}

func (m *Manager) completeLogin(ctx context.Context, expectedProvider *uuid.UUID, state, code string) (LoginResult, error) {
	state = strings.TrimSpace(state)
	code = strings.TrimSpace(code)
	if state == "" {
		return LoginResult{}, ErrInvalidState
	}
	if m.store == nil {
		return LoginResult{}, errors.New("codex oauth credential store is not configured")
	}

	now := m.now().UTC()
	m.mu.Lock()
	flow := m.flowsByState[state]
	if flow == nil {
		m.mu.Unlock()
		return LoginResult{}, ErrInvalidState
	}
	if expectedProvider != nil && flow.providerID != *expectedProvider {
		m.mu.Unlock()
		return LoginResult{}, ErrInvalidState
	}
	delete(m.flowsByState, state)
	if !now.Before(flow.expiresAt) {
		if m.latestByProvider[flow.providerID] == flow {
			flow.status = loginExpired
		}
		m.mu.Unlock()
		return LoginResult{}, ErrStateExpired
	}
	if code == "" {
		if m.latestByProvider[flow.providerID] == flow {
			flow.status = loginFailed
			flow.errMsg = "authorization code is missing"
		}
		m.mu.Unlock()
		return LoginResult{}, fmt.Errorf("%w: authorization code is missing", domain.ErrValidation)
	}
	redirectURI := flow.redirectURI
	verifier := flow.verifier
	m.mu.Unlock()

	tok, err := m.exchangeCode(ctx, code, redirectURI, verifier)
	if err != nil {
		m.markFailed(flow, err.Error())
		return LoginResult{}, err
	}
	return m.persistFlowTokens(ctx, flow, tok)
}

func (m *Manager) markFailed(flow *loginFlow, message string) {
	message = truncateText(message, 200)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.latestByProvider[flow.providerID] == flow {
		flow.status = loginFailed
		flow.errMsg = message
	}
}

func (m *Manager) pruneExpiredLocked(now time.Time) {
	for st, flow := range m.flowsByState {
		if !now.Before(flow.expiresAt) {
			delete(m.flowsByState, st)
			if m.latestByProvider[flow.providerID] == flow && flow.status == loginPending {
				flow.status = loginExpired
			}
		}
	}
}

// Status returns the provider's connection status and latest login attempt
// state without exposing any token material.
func (m *Manager) Status(ctx context.Context, providerID uuid.UUID) (Status, error) {
	if m.store == nil {
		return Status{}, errors.New("codex oauth credential store is not configured")
	}
	pi, err := m.store.GetProvider(ctx, providerID)
	if err != nil {
		return Status{}, err
	}
	if pi.AuthType != domain.AuthTypeCodexOAuth {
		return Status{}, ErrNotCodexProvider
	}
	creds, err := m.decryptCreds(pi.EncryptedCredentials)
	if err != nil {
		return Status{}, err
	}
	st := Status{ProviderID: providerID}
	if strings.TrimSpace(creds.AccessToken) != "" || strings.TrimSpace(creds.RefreshToken) != "" {
		st.Connected = true
		st.AccountID = creds.AccountID
		st.Email = creds.Email
		st.PlanType = creds.PlanType
		st.HasRefreshToken = strings.TrimSpace(creds.RefreshToken) != ""
		if creds.ExpiresAt > 0 {
			exp := time.Unix(creds.ExpiresAt, 0).UTC()
			st.TokenExpiresAt = &exp
			st.TokenExpired = !exp.After(m.now().UTC())
		}
	}

	now := m.now().UTC()
	m.mu.Lock()
	flow := m.latestByProvider[providerID]
	if flow != nil {
		loginStatus := flow.status
		switch loginStatus {
		case loginPending:
			if !now.Before(flow.expiresAt) {
				loginStatus = loginExpired
				flow.status = loginExpired
			} else {
				exp := flow.expiresAt.UTC()
				st.LoginExpiresAt = &exp
				if flow.device {
					st.VerificationURL = flow.verificationURL
					st.UserCode = flow.userCode
				}
			}
		}
		st.LoginStatus = loginStatus
		if loginStatus == loginFailed {
			st.Error = flow.errMsg
		}
	}
	m.mu.Unlock()

	if st.LoginStatus == loginExpired {
		st.Status = loginExpired
	} else if st.Connected {
		st.Status = "connected"
	} else if st.LoginStatus != "" {
		st.Status = st.LoginStatus
	} else {
		st.Status = "not_connected"
	}
	return st, nil
}

// Logout deletes the provider's stored encrypted credentials and clears any
// in-flight login state.
func (m *Manager) Logout(ctx context.Context, providerID uuid.UUID) error {
	if m.store == nil {
		return errors.New("codex oauth credential store is not configured")
	}
	pi, err := m.store.GetProvider(ctx, providerID)
	if err != nil {
		return err
	}
	if pi.AuthType != domain.AuthTypeCodexOAuth {
		return ErrNotCodexProvider
	}
	if _, err := m.store.UpdateProviderCredentials(ctx, providerID, ""); err != nil {
		return err
	}
	m.mu.Lock()
	if prev := m.latestByProvider[providerID]; prev != nil && prev.cancel != nil {
		prev.cancel()
	}
	delete(m.latestByProvider, providerID)
	for st, flow := range m.flowsByState {
		if flow.providerID == providerID {
			if flow.cancel != nil {
				flow.cancel()
			}
			delete(m.flowsByState, st)
		}
	}
	m.mu.Unlock()
	return nil
}

// EnsureFresh returns up-to-date credentials, refreshing the access token when
// it is expired or close to expiry and persisting the rotated token.
func (m *Manager) EnsureFresh(ctx context.Context, providerID uuid.UUID) (domain.ProviderInstance, routing.DecryptedCredentials, error) {
	lock := m.providerLock(providerID)
	lock.Lock()
	defer lock.Unlock()

	pi, creds, err := m.loadCreds(ctx, providerID)
	if err != nil {
		return pi, creds, err
	}
	if !m.needsRefresh(creds) {
		return pi, creds, nil
	}
	return m.refreshLocked(ctx, pi, creds, "proactive_expiry")
}

// ForceRefresh refreshes after an upstream 401 unless another request already
// rotated the token away from rejectedAccessToken.
func (m *Manager) ForceRefresh(ctx context.Context, providerID uuid.UUID, rejectedAccessToken string) (domain.ProviderInstance, routing.DecryptedCredentials, error) {
	lock := m.providerLock(providerID)
	lock.Lock()
	defer lock.Unlock()

	pi, creds, err := m.loadCreds(ctx, providerID)
	if err != nil {
		return pi, creds, err
	}
	if strings.TrimSpace(rejectedAccessToken) != "" &&
		strings.TrimSpace(creds.AccessToken) != "" &&
		creds.AccessToken != rejectedAccessToken {
		return pi, creds, nil
	}
	return m.refreshLocked(ctx, pi, creds, "unauthorized_recovery")
}

func (m *Manager) providerLock(id uuid.UUID) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	lock := m.providerLocks[id]
	if lock == nil {
		lock = &sync.Mutex{}
		m.providerLocks[id] = lock
	}
	return lock
}

func (m *Manager) needsRefresh(creds routing.DecryptedCredentials) bool {
	if strings.TrimSpace(creds.AccessToken) == "" {
		return true
	}
	if creds.ExpiresAt <= 0 {
		return false
	}
	return !m.now().UTC().Add(refreshSkew).Before(time.Unix(creds.ExpiresAt, 0).UTC())
}

func (m *Manager) loadCreds(ctx context.Context, providerID uuid.UUID) (domain.ProviderInstance, routing.DecryptedCredentials, error) {
	if m.store == nil {
		return domain.ProviderInstance{}, routing.DecryptedCredentials{}, errors.New("codex oauth credential store is not configured")
	}
	pi, err := m.store.GetProvider(ctx, providerID)
	if err != nil {
		return pi, routing.DecryptedCredentials{}, err
	}
	if pi.AuthType != domain.AuthTypeCodexOAuth {
		return pi, routing.DecryptedCredentials{}, ErrNotCodexProvider
	}
	creds, err := m.decryptCreds(pi.EncryptedCredentials)
	if err != nil {
		return pi, routing.DecryptedCredentials{}, err
	}
	return pi, creds, nil
}

func (m *Manager) refreshLocked(ctx context.Context, pi domain.ProviderInstance, creds routing.DecryptedCredentials, reason string) (domain.ProviderInstance, routing.DecryptedCredentials, error) {
	if strings.TrimSpace(creds.RefreshToken) == "" {
		return pi, creds, ErrLoginRequired
	}
	issuer := strings.TrimSpace(creds.OAuthIssuer)
	if issuer == "" {
		issuer = m.issuer
	}
	clientID := strings.TrimSpace(creds.OAuthClientID)
	if clientID == "" {
		clientID = m.clientID
	}
	tok, err := m.refreshToken(ctx, creds.RefreshToken, issuer, clientID, reason)
	if err != nil {
		return pi, creds, err
	}
	updated := creds
	applyTokenResponse(&updated, tok, issuer, clientID, m.now().UTC())
	encrypted, err := m.encryptCreds(updated)
	if err != nil {
		return pi, creds, err
	}
	saved, err := m.store.UpdateProviderCredentials(ctx, pi.ID, encrypted)
	if err != nil {
		return pi, creds, err
	}
	return saved, updated, nil
}

func (m *Manager) decryptCreds(encrypted string) (routing.DecryptedCredentials, error) {
	var creds routing.DecryptedCredentials
	if strings.TrimSpace(encrypted) == "" {
		return creds, nil
	}
	if m.cipher == nil {
		return creds, errors.New("credential cipher is not configured")
	}
	raw, err := m.cipher.Decrypt(encrypted)
	if err != nil {
		return creds, errors.New("failed to decrypt codex credentials")
	}
	if err := json.Unmarshal(raw, &creds); err != nil {
		return creds, errors.New("failed to decode codex credentials")
	}
	return creds, nil
}

func (m *Manager) encryptCreds(creds routing.DecryptedCredentials) (string, error) {
	if m.cipher == nil {
		return "", errors.New("credential cipher is not configured")
	}
	raw, err := json.Marshal(creds)
	if err != nil {
		return "", err
	}
	return m.cipher.Encrypt(raw)
}
