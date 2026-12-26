// Package codex implements the ChatGPT subscription (Codex) OAuth login,
// token refresh, and credential persistence used by provider instances with
// auth_type "codex_oauth".
package codex

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/config"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
)

const (
	DefaultIssuer              = config.DefaultCodexOAuthIssuer
	DefaultClientID            = config.DefaultCodexOAuthClientID
	Originator                 = "codex_cli_rs"
	ClientVersion              = "0.180.0"
	BackendBaseURL             = "https://chatgpt.com/backend-api/codex"
	CallbackPath               = "/api/codex/oauth/callback"
	DefaultLoopbackRedirectURI = "http://127.0.0.1:1455/auth/callback"
	DefaultScope               = "openid profile email offline_access api.connectors.read api.connectors.invoke"
	authorizePath              = "/oauth/authorize"
	tokenPath                  = "/oauth/token"
	userCodePath               = "/api/accounts/deviceauth/usercode"
	deviceTokenPath            = "/api/accounts/deviceauth/token"
	deviceCallbackPath         = "/deviceauth/callback"
	deviceVerificationPath     = "/codex/device"
	maxTokenResponseSize       = 1 << 20
	refreshSkew                = 2 * time.Minute
)

var (
	// ErrLoginRequired indicates that no reusable Codex OAuth grant is stored.
	ErrLoginRequired = errors.New("codex login required")
	// ErrInvalidState indicates an unknown or already consumed OAuth state.
	ErrInvalidState = errors.New("invalid or expired codex oauth state")
	// ErrStateExpired indicates an OAuth login attempt exceeded its lifetime.
	ErrStateExpired = errors.New("codex oauth login expired")
	// ErrNotCodexProvider indicates the provider does not use codex_oauth auth.
	ErrNotCodexProvider = errors.New("provider auth_type must be codex_oauth")
)

// OAuthError describes a non-2xx response from the OAuth token endpoint without
// ever including token values or raw request/response bodies.
type OAuthError struct {
	StatusCode  int
	Code        string
	Description string
}

func (e *OAuthError) Error() string {
	code := strings.TrimSpace(e.Code)
	desc := strings.TrimSpace(e.Description)
	switch {
	case code != "" && desc != "":
		return fmt.Sprintf("codex oauth token endpoint returned HTTP %d: %s (%s)", e.StatusCode, code, desc)
	case code != "":
		return fmt.Sprintf("codex oauth token endpoint returned HTTP %d: %s", e.StatusCode, code)
	case desc != "":
		return fmt.Sprintf("codex oauth token endpoint returned HTTP %d: %s", e.StatusCode, desc)
	default:
		return fmt.Sprintf("codex oauth token endpoint returned HTTP %d", e.StatusCode)
	}
}

type tokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	IDToken          string `json:"id_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int64  `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type deviceUserCodeResponse struct {
	DeviceAuthID     string          `json:"device_auth_id"`
	UserCode         string          `json:"user_code"`
	UserCodeAlt      string          `json:"usercode"`
	Interval         json.RawMessage `json:"interval"`
	Error            string          `json:"error"`
	ErrorDescription string          `json:"error_description"`
	Message          string          `json:"message"`
}

type deviceTokenResponse struct {
	AuthorizationCode string `json:"authorization_code"`
	CodeChallenge     string `json:"code_challenge"`
	CodeVerifier      string `json:"code_verifier"`
	Error             string `json:"error"`
	ErrorDescription  string `json:"error_description"`
	Message           string `json:"message"`
}

func parseIntervalSeconds(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		asString = strings.TrimSpace(asString)
		var n int
		if _, err := fmt.Sscanf(asString, "%d", &n); err == nil && n > 0 {
			return n
		}
		return 0
	}
	var asNumber float64
	if err := json.Unmarshal(raw, &asNumber); err == nil && asNumber > 0 {
		return int(asNumber)
	}
	return 0
}

// CallbackParams contains the OAuth parameters extracted from a pasted
// callback URL or query string.
type CallbackParams struct {
	State            string
	Code             string
	Error            string
	ErrorDescription string
}

// ParseCallbackInput extracts OAuth callback parameters from a full callback
// URL (for example http://127.0.0.1:1455/auth/callback?code=...&state=...), a
// bare query string, or an already query-encoded fragment.
func ParseCallbackInput(raw string) (CallbackParams, error) {
	raw = strings.Trim(strings.TrimSpace(raw), `"'`)
	if raw == "" {
		return CallbackParams{}, fmt.Errorf("%w: callback URL is required", domain.ErrValidation)
	}
	query := raw
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" && u.Host != "" {
		query = u.RawQuery
	} else if idx := strings.Index(raw, "?"); idx >= 0 {
		query = raw[idx+1:]
	}
	if idx := strings.Index(query, "#"); idx >= 0 {
		query = query[:idx]
	}
	if !strings.Contains(query, "=") {
		return CallbackParams{}, fmt.Errorf("%w: callback URL must include OAuth query parameters (code and state)", domain.ErrValidation)
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		return CallbackParams{}, fmt.Errorf("%w: callback URL has invalid query parameters", domain.ErrValidation)
	}
	params := CallbackParams{
		State:            strings.TrimSpace(values.Get("state")),
		Code:             strings.TrimSpace(values.Get("code")),
		Error:            strings.TrimSpace(values.Get("error")),
		ErrorDescription: strings.TrimSpace(values.Get("error_description")),
	}
	if params.Error != "" {
		return params, nil
	}
	if params.State == "" || params.Code == "" {
		return CallbackParams{}, fmt.Errorf("%w: callback URL must include code and state", domain.ErrValidation)
	}
	return params, nil
}

// BuildAuthorizationURL builds the Codex PKCE authorization URL.
func BuildAuthorizationURL(issuer, clientID, redirectURI, state, codeChallenge string) (string, error) {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	if issuer == "" {
		issuer = DefaultIssuer
	}
	if strings.TrimSpace(clientID) == "" {
		clientID = DefaultClientID
	}
	u, err := url.Parse(issuer + authorizePath)
	if err != nil {
		return "", fmt.Errorf("invalid codex oauth issuer: %w", err)
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	q.Set("scope", DefaultScope)
	q.Set("id_token_add_organizations", "true")
	q.Set("codex_cli_simplified_flow", "true")
	q.Set("originator", Originator)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// GeneratePKCE creates a URL-safe PKCE code verifier and its S256 challenge.
func GeneratePKCE() (verifier, challenge string, err error) {
	buf := make([]byte, 64)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func generateState() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (m *Manager) exchangeCode(ctx context.Context, code, redirectURI, verifier string) (tokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", m.clientID)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)
	endpoint := strings.TrimRight(m.issuer, "/") + tokenPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return m.doTokenRequest(req)
}

func (m *Manager) deviceRequest(ctx context.Context, path string, payload any, out any) (int, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	endpoint := strings.TrimRight(m.issuer, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(raw)))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("codex device auth request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponseSize+1))
	if err != nil {
		return resp.StatusCode, fmt.Errorf("codex device auth response read failed: %w", err)
	}
	if len(body) > maxTokenResponseSize {
		return resp.StatusCode, errors.New("codex device auth response is too large")
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if err := json.Unmarshal(body, out); err != nil {
			return resp.StatusCode, errors.New("codex device auth response has an unexpected format")
		}
		return resp.StatusCode, nil
	}
	// Decode error details into the caller's response structure when possible.
	if out != nil {
		_ = json.Unmarshal(body, out)
	}
	return resp.StatusCode, nil
}

func (m *Manager) requestDeviceUserCode(ctx context.Context) (deviceUserCodeResponse, error) {
	var out deviceUserCodeResponse
	status, err := m.deviceRequest(ctx, userCodePath, map[string]string{
		"client_id": m.clientID,
	}, &out)
	if err != nil {
		return out, err
	}
	if status < 200 || status >= 300 {
		msg := firstNonEmpty(out.Error, out.Message, out.ErrorDescription)
		if status == http.StatusNotFound {
			return out, &OAuthError{StatusCode: status, Code: msg, Description: "device code login is not enabled for this Codex server"}
		}
		return out, &OAuthError{StatusCode: status, Code: msg, Description: truncateText(out.ErrorDescription, 200)}
	}
	out.UserCode = strings.TrimSpace(firstNonEmpty(out.UserCode, out.UserCodeAlt))
	out.DeviceAuthID = strings.TrimSpace(out.DeviceAuthID)
	if out.DeviceAuthID == "" || out.UserCode == "" {
		return out, errors.New("codex device auth response is missing device_auth_id or user_code")
	}
	return out, nil
}

func (m *Manager) pollDeviceToken(ctx context.Context, deviceAuthID, userCode string) (deviceTokenResponse, int, error) {
	var out deviceTokenResponse
	status, err := m.deviceRequest(ctx, deviceTokenPath, map[string]string{
		"device_auth_id": deviceAuthID,
		"user_code":      userCode,
	}, &out)
	if err != nil {
		return out, status, err
	}
	if status >= 200 && status < 300 {
		out.AuthorizationCode = strings.TrimSpace(out.AuthorizationCode)
		out.CodeVerifier = strings.TrimSpace(out.CodeVerifier)
		if out.AuthorizationCode == "" || out.CodeVerifier == "" {
			return out, status, errors.New("codex device auth token response is missing authorization_code or code_verifier")
		}
	}
	return out, status, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func (m *Manager) refreshToken(ctx context.Context, refreshToken, issuer, clientID, reason string) (tokenResponse, error) {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	if issuer == "" {
		issuer = m.issuer
	}
	if strings.TrimSpace(clientID) == "" {
		clientID = m.clientID
	}
	payload := map[string]string{
		"grant_type":    "refresh_token",
		"client_id":     clientID,
		"refresh_token": refreshToken,
	}
	if strings.TrimSpace(reason) != "" {
		payload["refresh_reason"] = reason
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return tokenResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, issuer+tokenPath, strings.NewReader(string(raw)))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return m.doTokenRequest(req)
}

func (m *Manager) doTokenRequest(req *http.Request) (tokenResponse, error) {
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("codex oauth token request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponseSize+1))
	if err != nil {
		return tokenResponse{}, fmt.Errorf("codex oauth token response read failed: %w", err)
	}
	if len(body) > maxTokenResponseSize {
		return tokenResponse{}, errors.New("codex oauth token response is too large")
	}
	var tok tokenResponse
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = json.Unmarshal(body, &tok)
		return tokenResponse{}, &OAuthError{
			StatusCode:  resp.StatusCode,
			Code:        strings.TrimSpace(tok.Error),
			Description: truncateText(tok.ErrorDescription, 200),
		}
	}
	if err := json.Unmarshal(body, &tok); err != nil {
		return tokenResponse{}, errors.New("codex oauth token response has an unexpected format")
	}
	if strings.TrimSpace(tok.AccessToken) == "" {
		return tokenResponse{}, errors.New("codex oauth token response is missing access_token")
	}
	return tok, nil
}

// applyTokenResponse merges a token endpoint response into stored credentials.
func applyTokenResponse(creds *routing.DecryptedCredentials, tok tokenResponse, issuer, clientID string, now time.Time) {
	creds.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		creds.RefreshToken = tok.RefreshToken
	}
	if tok.IDToken != "" {
		creds.IDToken = tok.IDToken
	}
	if tok.TokenType != "" {
		creds.TokenType = tok.TokenType
	} else if creds.TokenType == "" {
		creds.TokenType = "Bearer"
	}
	creds.OAuthIssuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	creds.OAuthClientID = strings.TrimSpace(clientID)

	idClaims := parseJWTClaims(creds.IDToken)
	accessClaims := parseJWTClaims(creds.AccessToken)
	accountID, email, planType := extractIdentityClaims(idClaims, accessClaims)
	if accountID != "" {
		creds.AccountID = accountID
	}
	if email != "" {
		creds.Email = email
	}
	if planType != "" {
		creds.PlanType = planType
	}
	exp := jwtExpUnix(creds.AccessToken)
	if exp <= 0 && tok.ExpiresIn > 0 {
		exp = now.Unix() + tok.ExpiresIn
	}
	creds.ExpiresAt = exp
}

func parseJWTClaims(token string) map[string]any {
	token = strings.TrimSpace(token)
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[1] == "" {
		return nil
	}
	payload := strings.TrimRight(parts[1], "=")
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		raw, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return nil
		}
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil
	}
	return claims
}

func jwtExpUnix(token string) int64 {
	claims := parseJWTClaims(token)
	if claims == nil {
		return 0
	}
	switch v := claims["exp"].(type) {
	case float64:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	case int64:
		return v
	default:
		return 0
	}
}

func authClaims(claims map[string]any) map[string]any {
	if claims == nil {
		return nil
	}
	if auth, ok := claims["https://api.openai.com/auth"].(map[string]any); ok {
		return auth
	}
	return claims
}

func extractIdentityClaims(idClaims, accessClaims map[string]any) (accountID, email, planType string) {
	auth := authClaims(idClaims)
	if _, ok := idClaims["https://api.openai.com/auth"]; !ok {
		auth = authClaims(accessClaims)
	}
	if auth == nil {
		auth = accessClaims
	}
	accountID = claimString(auth, "chatgpt_account_id")
	planType = claimString(auth, "chatgpt_plan_type")

	for _, claims := range []map[string]any{idClaims, accessClaims} {
		if claims == nil {
			continue
		}
		if email == "" {
			email = claimString(claims, "email")
			if email == "" {
				if profile, ok := claims["https://api.openai.com/profile"].(map[string]any); ok {
					email = claimString(profile, "email")
				}
			}
		}
		if accountID == "" {
			accountID = claimString(claims, "chatgpt_account_id")
		}
		if planType == "" {
			planType = claimString(claims, "chatgpt_plan_type")
		}
	}
	return strings.TrimSpace(accountID), strings.TrimSpace(email), strings.TrimSpace(planType)
}

func claimString(claims map[string]any, key string) string {
	if claims == nil {
		return ""
	}
	if s, ok := claims[key].(string); ok {
		return s
	}
	return ""
}

func truncateText(s string, max int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
