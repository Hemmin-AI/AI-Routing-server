package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/netguard"
)

type OIDCDiscovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserInfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

type OIDCIdentity struct {
	Subject       string
	Email         string
	DisplayName   string
	EmailVerified bool
	Issuer        string
}

// SSOPolicy returns the outbound network policy used for OIDC discovery,
// token exchange, JWKS and UserInfo fetches. Operators may allow explicitly
// listed private CIDRs (for internal identity providers) through the
// SSO_ALLOWED_PRIVATE_CIDRS environment variable.
func SSOPolicy() *netguard.Policy {
	raw := strings.TrimSpace(os.Getenv("SSO_ALLOWED_PRIVATE_CIDRS"))
	if raw == "" {
		return netguard.DefaultPolicy()
	}
	return netguard.NewPolicy(strings.Split(raw, ","))
}

func oidcHTTPClient() *http.Client {
	policy := SSOPolicy()
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: policy.DialContext,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if err := policy.ValidateURL(req.URL.String()); err != nil {
				return fmt.Errorf("redirect target rejected: %w", err)
			}
			return nil
		},
	}
}

// ValidateSSOURL checks that an administrator-supplied OIDC endpoint URL is
// acceptable under the current SSO network policy.
func ValidateSSOURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return SSOPolicy().ValidateURL(raw)
}

// DiscoverOIDC resolves OIDC endpoints via /.well-known/openid-configuration with manual overrides.
func DiscoverOIDC(ctx context.Context, cfg domain.OIDCConfig) (OIDCDiscovery, error) {
	disc := OIDCDiscovery{
		Issuer:                strings.TrimRight(strings.TrimSpace(cfg.IssuerURL), "/"),
		AuthorizationEndpoint: strings.TrimSpace(cfg.AuthorizationEndpoint),
		TokenEndpoint:         strings.TrimSpace(cfg.TokenEndpoint),
		UserInfoEndpoint:      strings.TrimSpace(cfg.UserInfoEndpoint),
		JWKSURI:               strings.TrimSpace(cfg.JWKSURI),
	}

	if disc.Issuer != "" && (disc.AuthorizationEndpoint == "" || disc.TokenEndpoint == "" || disc.JWKSURI == "") {
		wellKnown := disc.Issuer + "/.well-known/openid-configuration"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, wellKnown, nil)
		if err != nil {
			return disc, fmt.Errorf("build oidc discovery request: %w", err)
		}
		resp, err := oidcHTTPClient().Do(req)
		if err != nil {
			return disc, fmt.Errorf("fetch oidc discovery: %w", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if resp.StatusCode != http.StatusOK {
			return disc, fmt.Errorf("oidc discovery returned HTTP %d", resp.StatusCode)
		}
		var fetched OIDCDiscovery
		if err := json.Unmarshal(body, &fetched); err != nil {
			return disc, fmt.Errorf("decode oidc discovery: %w", err)
		}
		if fetched.Issuer != "" {
			disc.Issuer = strings.TrimRight(fetched.Issuer, "/")
		}
		if disc.AuthorizationEndpoint == "" {
			disc.AuthorizationEndpoint = fetched.AuthorizationEndpoint
		}
		if disc.TokenEndpoint == "" {
			disc.TokenEndpoint = fetched.TokenEndpoint
		}
		if disc.UserInfoEndpoint == "" {
			disc.UserInfoEndpoint = fetched.UserInfoEndpoint
		}
		if disc.JWKSURI == "" {
			disc.JWKSURI = fetched.JWKSURI
		}
	}

	if disc.AuthorizationEndpoint == "" || disc.TokenEndpoint == "" {
		return disc, fmt.Errorf("%w: OIDC authorization_endpoint and token_endpoint are required", domain.ErrValidation)
	}
	for _, u := range []string{disc.Issuer, disc.AuthorizationEndpoint, disc.TokenEndpoint, disc.UserInfoEndpoint, disc.JWKSURI} {
		if u == "" {
			continue
		}
		if err := SSOPolicy().ValidateURL(u); err != nil {
			return disc, fmt.Errorf("%w: OIDC URL %q rejected: %v", domain.ErrValidation, u, err)
		}
	}
	return disc, nil
}

// GeneratePKCEPair creates a URL-safe PKCE code_verifier and its S256 code_challenge.
func GeneratePKCEPair() (verifier, challenge string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

// BuildOIDCAuthorizeURL constructs the redirect URL for OIDC/OAuth 2.0 authorization code + PKCE flow.
func BuildOIDCAuthorizeURL(disc OIDCDiscovery, cfg domain.OIDCConfig, redirectURI, state, nonce, codeChallenge string) (string, error) {
	u, err := url.Parse(disc.AuthorizationEndpoint)
	if err != nil {
		return "", err
	}
	scopes := strings.TrimSpace(cfg.Scopes)
	if scopes == "" {
		scopes = "openid email profile"
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", strings.TrimSpace(cfg.ClientID))
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", scopes)
	q.Set("state", state)
	if nonce != "" {
		q.Set("nonce", nonce)
	}
	if codeChallenge != "" {
		q.Set("code_challenge", codeChallenge)
		q.Set("code_challenge_method", "S256")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ExchangeOIDCCode exchanges an authorization code at token_endpoint and verifies the ID token (JWKS) or UserInfo.
func ExchangeOIDCCode(
	ctx context.Context,
	disc OIDCDiscovery,
	cfg domain.OIDCConfig,
	clientSecret, redirectURI, code, codeVerifier, expectedNonce string,
) (OIDCIdentity, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", strings.TrimSpace(cfg.ClientID))
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, disc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return OIDCIdentity{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := oidcHTTPClient().Do(req)
	if err != nil {
		return OIDCIdentity{}, fmt.Errorf("oidc token exchange failed: %w", err)
	}
	defer resp.Body.Close()
	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return OIDCIdentity{}, fmt.Errorf("oidc token endpoint returned HTTP %d", resp.StatusCode)
	}

	var tok struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
	}
	if err := json.Unmarshal(rawBody, &tok); err != nil {
		return OIDCIdentity{}, fmt.Errorf("decode oidc token response: %w", err)
	}

	if tok.IDToken != "" {
		if disc.JWKSURI == "" {
			return OIDCIdentity{}, errors.New("oidc jwks_uri is required to verify id_token signature")
		}
		claims, err := VerifyJWTWithJWKS(ctx, tok.IDToken, disc.JWKSURI, disc.Issuer, strings.TrimSpace(cfg.ClientID), expectedNonce)
		if err != nil {
			return OIDCIdentity{}, fmt.Errorf("verify id_token: %w", err)
		}
		id := extractIdentityFromClaims(claims)
		if id.Issuer == "" {
			id.Issuer = disc.Issuer
		}
		if id.Email == "" && tok.AccessToken != "" && disc.UserInfoEndpoint != "" {
			if ui, uerr := fetchOIDCUserInfo(ctx, disc.UserInfoEndpoint, tok.AccessToken); uerr == nil {
				if ui.Email != "" {
					id.Email = ui.Email
					id.EmailVerified = ui.EmailVerified
				}
				if id.DisplayName == "" {
					id.DisplayName = ui.DisplayName
				}
				if id.Subject == "" {
					id.Subject = ui.Subject
				}
			}
		}
		if id.Email == "" {
			return OIDCIdentity{}, errors.New("oidc provider did not supply an email claim")
		}
		return id, nil
	}

	// Plain OAuth 2.0 fallback via UserInfo endpoint
	if tok.AccessToken != "" && disc.UserInfoEndpoint != "" {
		id, err := fetchOIDCUserInfo(ctx, disc.UserInfoEndpoint, tok.AccessToken)
		if err != nil {
			return OIDCIdentity{}, err
		}
		if id.Email == "" {
			return OIDCIdentity{}, errors.New("oauth2 userinfo did not return an email")
		}
		if id.Issuer == "" {
			id.Issuer = disc.Issuer
		}
		return id, nil
	}
	return OIDCIdentity{}, errors.New("oidc token response contained neither id_token nor userinfo access_token")
}

func fetchOIDCUserInfo(ctx context.Context, endpoint, accessToken string) (OIDCIdentity, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return OIDCIdentity{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := oidcHTTPClient().Do(req)
	if err != nil {
		return OIDCIdentity{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return OIDCIdentity{}, fmt.Errorf("userinfo returned HTTP %d", resp.StatusCode)
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		return OIDCIdentity{}, err
	}
	return extractIdentityFromClaims(claims), nil
}

func extractIdentityFromClaims(claims map[string]any) OIDCIdentity {
	str := func(k string) string {
		if v, ok := claims[k].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	emailVerified := false
	if v, ok := claims["email_verified"].(bool); ok {
		emailVerified = v
	} else if v, ok := claims["email_verified"].(string); ok {
		emailVerified = strings.EqualFold(strings.TrimSpace(v), "true")
	}
	email := strings.ToLower(str("email"))
	name := str("name")
	if name == "" {
		name = str("preferred_username")
	}
	if name == "" {
		name = str("given_name")
	}
	return OIDCIdentity{
		Subject:       str("sub"),
		Email:         email,
		DisplayName:   name,
		EmailVerified: emailVerified,
		Issuer:        str("iss"),
	}
}

type jwkKey struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

// FetchJWKS downloads and parses a JWKS key set from jwksURI.
func FetchJWKS(ctx context.Context, jwksURI string) ([]jwkKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURI, nil)
	if err != nil {
		return nil, err
	}
	resp, err := oidcHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jwks endpoint returned HTTP %d", resp.StatusCode)
	}
	var set struct {
		Keys []jwkKey `json:"keys"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		return nil, err
	}
	if len(set.Keys) == 0 {
		return nil, errors.New("jwks returned zero keys")
	}
	return set.Keys, nil
}

// VerifyJWTWithJWKS validates RS256/RS384/RS512/ES256/ES384 JWT signatures and standard OIDC claims.
func VerifyJWTWithJWKS(ctx context.Context, rawJWT, jwksURI, expectedIssuer, expectedAud, expectedNonce string) (map[string]any, error) {
	parts := strings.Split(rawJWT, ".")
	if len(parts) != 3 {
		return nil, errors.New("malformed JWT")
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("decode jwt header: %w", err)
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("decode jwt payload: %w", err)
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("decode jwt signature: %w", err)
	}

	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return nil, err
	}
	if hdr.Alg == "" || strings.EqualFold(hdr.Alg, "none") {
		return nil, errors.New("unsigned JWT rejected")
	}

	keys, err := FetchJWKS(ctx, jwksURI)
	if err != nil {
		return nil, err
	}

	signingInput := []byte(parts[0] + "." + parts[1])
	verified := false
	for _, k := range keys {
		if hdr.Kid != "" && k.Kid != "" && k.Kid != hdr.Kid {
			continue
		}
		if verifyJWKSignature(k, hdr.Alg, signingInput, sigBytes) {
			verified = true
			break
		}
	}
	if !verified {
		return nil, errors.New("jwt signature verification failed against JWKS")
	}

	var claims map[string]any
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, err
	}

	now := time.Now().UTC().Unix()
	if expVal, ok := claims["exp"].(float64); !ok || int64(expVal)+60 < now {
		return nil, errors.New("jwt is expired")
	}
	if nbfVal, ok := claims["nbf"].(float64); ok && int64(nbfVal)-60 > now {
		return nil, errors.New("jwt not yet valid")
	}
	if expectedIssuer != "" {
		iss, _ := claims["iss"].(string)
		if strings.TrimRight(iss, "/") != strings.TrimRight(expectedIssuer, "/") {
			return nil, fmt.Errorf("jwt issuer mismatch: got %q", iss)
		}
	}
	if expectedAud != "" && !jwtAudienceContains(claims["aud"], expectedAud) {
		return nil, errors.New("jwt audience mismatch")
	}
	if expectedNonce != "" {
		nonce, _ := claims["nonce"].(string)
		if nonce != expectedNonce {
			return nil, errors.New("jwt nonce mismatch")
		}
	}
	return claims, nil
}

func jwtAudienceContains(aud any, target string) bool {
	switch v := aud.(type) {
	case string:
		return v == target
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s == target {
				return true
			}
		}
	}
	return false
}

func verifyJWKSignature(k jwkKey, alg string, signingInput, sig []byte) bool {
	switch alg {
	case "RS256", "RS384", "RS512":
		if k.Kty != "RSA" {
			return false
		}
		pub, err := parseRSAPublicKeyJWK(k)
		if err != nil {
			return false
		}
		var hashFn crypto.Hash
		switch alg {
		case "RS256":
			hashFn = crypto.SHA256
		case "RS384":
			hashFn = crypto.SHA384
		case "RS512":
			hashFn = crypto.SHA512
		}
		h := hashFn.New()
		_, _ = h.Write(signingInput)
		return rsa.VerifyPKCS1v15(pub, hashFn, h.Sum(nil), sig) == nil

	case "ES256", "ES384":
		if k.Kty != "EC" {
			return false
		}
		pub, keySize, hashFn, err := parseECPublicKeyJWK(k, alg)
		if err != nil || len(sig) != 2*keySize {
			return false
		}
		h := hashFn.New()
		_, _ = h.Write(signingInput)
		r := new(big.Int).SetBytes(sig[:keySize])
		s := new(big.Int).SetBytes(sig[keySize:])
		return ecdsa.Verify(pub, h.Sum(nil), r, s)
	default:
		return false
	}
}

func parseRSAPublicKeyJWK(k jwkKey) (*rsa.PublicKey, error) {
	nBytes, err := base64.RawURLEncoding.DecodeString(k.N)
	if err != nil {
		return nil, err
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(k.E)
	if err != nil {
		return nil, err
	}
	e := 0
	for _, b := range eBytes {
		e = (e << 8) | int(b)
	}
	if e < 3 {
		return nil, errors.New("invalid rsa exponent")
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: e}, nil
}

func parseECPublicKeyJWK(k jwkKey, alg string) (*ecdsa.PublicKey, int, crypto.Hash, error) {
	var curve elliptic.Curve
	var keySize int
	var hashFn crypto.Hash
	switch alg {
	case "ES256":
		curve, keySize, hashFn = elliptic.P256(), 32, crypto.SHA256
	case "ES384":
		curve, keySize, hashFn = elliptic.P384(), 48, crypto.SHA384
	default:
		return nil, 0, 0, errors.New("unsupported ec alg")
	}
	xBytes, err := base64.RawURLEncoding.DecodeString(k.X)
	if err != nil {
		return nil, 0, 0, err
	}
	yBytes, err := base64.RawURLEncoding.DecodeString(k.Y)
	if err != nil {
		return nil, 0, 0, err
	}
	return &ecdsa.PublicKey{
		Curve: curve,
		X:     new(big.Int).SetBytes(xBytes),
		Y:     new(big.Int).SetBytes(yBytes),
	}, keySize, hashFn, nil
}
