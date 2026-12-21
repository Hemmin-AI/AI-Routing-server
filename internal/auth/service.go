package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"sync"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/google/uuid"
)

const (
	SessionTTL          = 7 * 24 * time.Hour
	maxMFAFailures      = 5
	maxEmailVerifyFails = 5
	maxEmailVerifySends = 5
	maxAccountFailures  = 10
	accountFailureTTL   = 15 * time.Minute
	maxTrackedAccounts  = 10000
)

type authFailureRecord struct {
	failures int
	expires  time.Time
}

var (
	dummyHashOnce sync.Once
	dummyHash     string
)

// verifyDummyPassword performs an Argon2 verification against a throwaway hash
// so unknown accounts take comparable time to real ones.
func verifyDummyPassword(password string) {
	dummyHashOnce.Do(func() {
		h, err := crypto.HashPassword("timing-equalization-placeholder")
		if err == nil {
			dummyHash = h
		}
	})
	if dummyHash != "" {
		_, _ = crypto.VerifyPassword(password, dummyHash)
	}
}

func passwordFingerprint(hash string) string {
	return crypto.HashTokenHex("pwfp:" + hash)
}

type Status struct {
	Initialized               bool                   `json:"initialized"`
	SelfSignupEnabled         bool                   `json:"self_signup_enabled"`
	LegalEnabled              bool                   `json:"legal_enabled"`
	RequiredDocuments         []domain.LegalDocument `json:"required_documents,omitempty"`
	DomainRestrictionEnabled  bool                   `json:"domain_restriction_enabled"`
	AllowedEmailDomains       []string               `json:"allowed_email_domains,omitempty"`
	EmailVerificationRequired bool                   `json:"email_verification_required"`
	OIDCEnabled               bool                   `json:"oidc_enabled"`
	OIDCProviderName          string                 `json:"oidc_provider_name,omitempty"`
	SAMLEnabled               bool                   `json:"saml_enabled"`
	SAMLProviderName          string                 `json:"saml_provider_name,omitempty"`
	TOTPEnabled               bool                   `json:"totp_enabled"`
	BYOKEnabled               bool                   `json:"byok_enabled"`
	LoggingPolicySignature    string                 `json:"logging_policy_signature,omitempty"`
}

type Service struct {
	users    *repository.UserRepo
	sessions *repository.SessionRepo
	keys     *repository.APIKeyRepo
	settings *repository.SettingsRepo
	logs     *repository.LogRepo
	legal    *repository.LegalRepo
	phase3   *repository.Phase3AuthRepo
	cipher   storage.KeyCipher

	failMu sync.Mutex
	fails  map[string]authFailureRecord
}

func (s *Service) accountLocked(key string) bool {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	rec, ok := s.fails[key]
	if !ok {
		return false
	}
	if time.Now().After(rec.expires) {
		delete(s.fails, key)
		return false
	}
	return rec.failures >= maxAccountFailures
}

func (s *Service) recordAccountFailure(key string) {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	if s.fails == nil {
		s.fails = map[string]authFailureRecord{}
	}
	now := time.Now()
	if len(s.fails) >= maxTrackedAccounts {
		for k, v := range s.fails {
			if now.After(v.expires) {
				delete(s.fails, k)
			}
		}
	}
	rec := s.fails[key]
	if now.After(rec.expires) {
		rec = authFailureRecord{}
	}
	rec.failures++
	rec.expires = now.Add(accountFailureTTL)
	s.fails[key] = rec
}

func (s *Service) clearAccountFailures(key string) {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	delete(s.fails, key)
}

func (s *Service) WithLegal(legalRepo *repository.LegalRepo) *Service {
	s.legal = legalRepo
	return s
}

func (s *Service) WithPhase3(phase3Repo *repository.Phase3AuthRepo, cipher storage.KeyCipher) *Service {
	s.phase3 = phase3Repo
	s.cipher = cipher
	return s
}

func NewService(
	users *repository.UserRepo,
	sessions *repository.SessionRepo,
	keys *repository.APIKeyRepo,
	settings *repository.SettingsRepo,
	logs *repository.LogRepo,
) *Service {
	return &Service{
		users:    users,
		sessions: sessions,
		keys:     keys,
		settings: settings,
		logs:     logs,
	}
}

func (s *Service) GetStatus(ctx context.Context) (Status, error) {
	count, err := s.users.CountUsers(ctx)
	if err != nil {
		return Status{}, err
	}
	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return Status{}, err
	}
	st := Status{
		Initialized:               count > 0,
		SelfSignupEnabled:         cfg.SelfSignupEnabled,
		LegalEnabled:              cfg.LegalEnabled,
		DomainRestrictionEnabled:  cfg.DomainRestrictionEnabled,
		AllowedEmailDomains:       cfg.AllowedEmailDomains,
		EmailVerificationRequired: cfg.EmailVerificationRequired && cfg.SMTPEnabled,
		OIDCEnabled:               cfg.OIDCEnabled,
		OIDCProviderName:          cfg.OIDCConfig.ProviderName,
		SAMLEnabled:               cfg.SAMLEnabled,
		SAMLProviderName:          cfg.SAMLConfig.ProviderName,
		TOTPEnabled:               cfg.TOTPEnabled,
		BYOKEnabled:               cfg.BYOKEnabled,
	}
	if count > 0 && cfg.LegalEnabled && s.legal != nil {
		if active, err := s.legal.ListActive(ctx); err == nil {
			for _, d := range active {
				if d.IsRequired {
					st.RequiredDocuments = append(st.RequiredDocuments, d)
				}
			}
			if len(st.RequiredDocuments) > 0 {
				group, gerr := s.users.GetDefaultPolicyGroupLogging(ctx)
				if gerr == nil {
					st.LoggingPolicySignature = logging.ConsentPolicySignature(cfg, group)
				} else {
					st.LoggingPolicySignature = logging.ConsentPolicySignature(cfg, domain.PolicyGroup{})
				}
			}
		}
	}
	return st, nil
}

type SessionBundle struct {
	User         domain.User
	SessionToken string
	CSRFToken    string
	ExpiresAt    time.Time
}

type LoginResult struct {
	Bundle       SessionBundle
	MFARequired  bool
	MFAToken     string
	MFABindToken string
}

type AcceptedDocument struct {
	ID      uuid.UUID `json:"id"`
	Version int       `json:"version"`
}

type SignupInput struct {
	Email                  string
	DisplayName            string
	Password               string
	AcceptedDocumentIDs    []uuid.UUID
	AcceptedDocuments      []AcceptedDocument
	LoggingPolicySignature string
	Locale                 string
	InviteCode             string
	VerificationCode       string
}

func IsEmailDomainAllowed(email string, cfg domain.SystemSettings) bool {
	if !cfg.DomainRestrictionEnabled {
		return true
	}
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return false
	}
	domainPart := strings.ToLower(strings.TrimSpace(email[at+1:]))
	for _, allowed := range cfg.AllowedEmailDomains {
		clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(allowed), "@"))
		if clean != "" && domainPart == clean {
			return true
		}
	}
	return false
}

func (s *Service) Signup(ctx context.Context, email, displayName, password string) (SessionBundle, error) {
	return s.SignupWithOptions(ctx, email, displayName, password, nil, "")
}

func (s *Service) SignupWithOptions(
	ctx context.Context,
	email, displayName, password string,
	acceptedDocIDs []uuid.UUID,
	locale string,
) (SessionBundle, error) {
	return s.SignupPhase3(ctx, SignupInput{
		Email:               email,
		DisplayName:         displayName,
		Password:            password,
		AcceptedDocumentIDs: acceptedDocIDs,
		Locale:              locale,
	})
}

func (s *Service) SignupPhase3(ctx context.Context, in SignupInput) (SessionBundle, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if _, err := mail.ParseAddress(email); err != nil {
		return SessionBundle{}, fmt.Errorf("%w: invalid email address", domain.ErrValidation)
	}
	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" {
		displayName = strings.Split(email, "@")[0]
	}
	pwHash, err := crypto.HashPassword(in.Password)
	if err != nil {
		return SessionBundle{}, fmt.Errorf("%w: %v", domain.ErrValidation, err)
	}

	existingCount, err := s.users.CountUsers(ctx)
	if err != nil {
		return SessionBundle{}, err
	}
	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return SessionBundle{}, err
	}

	inviteCode := strings.TrimSpace(in.InviteCode)
	var validInvite *domain.InviteLink
	var verificationEmail, verificationCodeHash string

	if existingCount > 0 {
		if inviteCode != "" {
			if s.phase3 == nil {
				return SessionBundle{}, domain.ErrInviteInvalid
			}
			inv, ierr := s.phase3.GetValidInviteByCode(ctx, inviteCode)
			if ierr != nil {
				return SessionBundle{}, domain.ErrInviteInvalid
			}
			if inv.InvitedEmail != "" {
				if !strings.EqualFold(strings.TrimSpace(inv.InvitedEmail), email) {
					return SessionBundle{}, fmt.Errorf("%w: invite is bound to a different email", domain.ErrInviteInvalid)
				}
			} else if !IsEmailDomainAllowed(email, cfg) {
				return SessionBundle{}, domain.ErrDomainNotAllowed
			}
			validInvite = &inv
		} else {
			if !cfg.SelfSignupEnabled {
				return SessionBundle{}, domain.ErrSignupDisabled
			}
			if !IsEmailDomainAllowed(email, cfg) {
				return SessionBundle{}, domain.ErrDomainNotAllowed
			}
			if cfg.EmailVerificationRequired && cfg.SMTPEnabled {
				if s.phase3 == nil || strings.TrimSpace(in.VerificationCode) == "" {
					return SessionBundle{}, domain.ErrEmailVerificationRequired
				}
				verificationEmail = email
				verificationCodeHash = crypto.HashTokenHex("email_verify:" + email + ":" + strings.TrimSpace(in.VerificationCode))
			}
		}
	}

	var requiredDocs []domain.LegalDocument
	if existingCount > 0 && cfg.LegalEnabled && s.legal != nil {
		activeDocs, err := s.legal.ListActive(ctx)
		if err != nil {
			return SessionBundle{}, err
		}
		acceptedSet := map[uuid.UUID]struct{}{}
		for _, id := range in.AcceptedDocumentIDs {
			acceptedSet[id] = struct{}{}
		}
		acceptedVersions := map[uuid.UUID]int{}
		for _, accepted := range in.AcceptedDocuments {
			acceptedSet[accepted.ID] = struct{}{}
			acceptedVersions[accepted.ID] = accepted.Version
		}
		for _, d := range activeDocs {
			if d.IsRequired {
				requiredDocs = append(requiredDocs, d)
				if _, ok := acceptedSet[d.ID]; !ok {
					return SessionBundle{}, fmt.Errorf("%w: required legal documents must be accepted", domain.ErrValidation)
				}
			}
		}
		if len(requiredDocs) > 0 {
			var expectedSig string
			if validInvite != nil && s.phase3 != nil {
				if group, gerr := s.phase3.GetPolicyGroupLogging(ctx, validInvite.PolicyGroupID); gerr == nil {
					expectedSig = logging.ConsentPolicySignature(cfg, group)
				}
			}
			if expectedSig == "" {
				if group, gerr := s.users.GetDefaultPolicyGroupLogging(ctx); gerr == nil {
					expectedSig = logging.ConsentPolicySignature(cfg, group)
				} else {
					expectedSig = logging.ConsentPolicySignature(cfg, domain.PolicyGroup{})
				}
			}
			for _, d := range requiredDocs {
				ver, ok := acceptedVersions[d.ID]
				if !ok || ver != d.Version {
					return SessionBundle{}, fmt.Errorf("%w: legal document version changed", domain.ErrConsentOutdated)
				}
			}
			if strings.TrimSpace(in.LoggingPolicySignature) != expectedSig {
				return SessionBundle{}, fmt.Errorf("%w: logging policy changed", domain.ErrConsentOutdated)
			}
		}
	}

	var user domain.User
	if existingCount > 0 && validInvite != nil {
		var redeemed domain.InviteLink
		user, redeemed, err = s.users.CreateUserWithInvite(ctx, email, displayName, pwHash, inviteCode)
		if err != nil {
			return SessionBundle{}, err
		}
		if s.logs != nil {
			_ = s.logs.InsertAuditLog(ctx, &user.ID, "invite.redeemed", "invite_link", redeemed.ID.String(), map[string]any{
				"invite_id":       redeemed.ID.String(),
				"policy_group_id": redeemed.PolicyGroupID.String(),
			})
		}
	} else if verificationCodeHash != "" {
		user, err = s.users.CreateUserBootstrapWithEmailVerification(ctx, email, displayName, pwHash, verificationEmail, verificationCodeHash)
		if err != nil {
			return SessionBundle{}, err
		}
	} else {
		user, err = s.users.CreateUserBootstrap(ctx, email, displayName, pwHash)
		if err != nil {
			return SessionBundle{}, err
		}
	}

	if existingCount > 0 && cfg.LegalEnabled && s.legal != nil && len(requiredDocs) > 0 && user.PolicyGroup != nil {
		sig := logging.ConsentPolicySignature(cfg, *user.PolicyGroup)
		_ = s.legal.RecordConsents(ctx, user.ID, requiredDocs, in.Locale, sig)
		user.ConsentedLoggingSignature = sig
	}

	return s.issueSession(ctx, user)
}

func (s *Service) SendSignupVerificationCode(ctx context.Context, email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if _, err := mail.ParseAddress(email); err != nil {
		return fmt.Errorf("%w: invalid email address", domain.ErrValidation)
	}
	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return err
	}
	if !cfg.SMTPEnabled {
		return fmt.Errorf("%w: SMTP mail server is not enabled", domain.ErrValidation)
	}
	if !cfg.SelfSignupEnabled {
		return domain.ErrSignupDisabled
	}
	if !IsEmailDomainAllowed(email, cfg) {
		return domain.ErrDomainNotAllowed
	}
	if s.phase3 == nil {
		return fmt.Errorf("%w: auth challenges repository not configured", domain.ErrValidation)
	}

	recent, cerr := s.phase3.CountRecentEmailVerifyChallenges(ctx, email, time.Now().UTC().Add(-time.Hour))
	if cerr == nil && recent >= maxEmailVerifySends {
		return fmt.Errorf("%w: too many verification codes requested for this email", domain.ErrValidation)
	}
	// Only the newest code stays valid for an address.
	if err := s.phase3.InvalidateEmailVerifyChallenges(ctx, email); err != nil {
		return err
	}

	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	code := fmt.Sprintf("%06d", binary.BigEndian.Uint32(rnd[:])%1_000_000)
	codeHash := crypto.HashTokenHex("email_verify:" + email + ":" + code)
	if err := s.phase3.CreateChallenge(ctx, domain.AuthChallenge{
		ID:            codeHash,
		ChallengeType: "email_verify",
		TargetEmail:   email,
		ExpiresAt:     time.Now().UTC().Add(10 * time.Minute),
	}); err != nil {
		return err
	}

	smtpPass, err := s.DecryptSMTPPassword(cfg)
	if err != nil {
		return err
	}
	body := fmt.Sprintf("AI-Routing-server 가입 인증 코드: %s\n이 코드는 10분 동안 유효합니다.\n\nYour AI-Routing-server signup verification code is: %s (valid for 10 minutes).", code, code)
	return SendSMTPMail(ctx, cfg.SMTPConfig, smtpPass, email, "[AI-Routing-server] Email Verification Code", body)
}

func (s *Service) Login(ctx context.Context, email, password string) (SessionBundle, error) {
	res, err := s.LoginWith2FA(ctx, email, password)
	if err != nil {
		return SessionBundle{}, err
	}
	if res.MFARequired {
		return SessionBundle{}, domain.ErrTOTPRequired
	}
	return res.Bundle, nil
}

func (s *Service) LoginWith2FA(ctx context.Context, email, password string) (LoginResult, error) {
	normEmail := strings.ToLower(strings.TrimSpace(email))
	accountKey := "login:" + normEmail
	// Per-account attempt counter shared across source IPs so address rotation
	// cannot bypass brute-force throttling. The IP rate limiter is an outer bound.
	if s.accountLocked(accountKey) {
		verifyDummyPassword(password)
		return LoginResult{}, domain.ErrTooManyAttempts
	}
	user, err := s.users.GetByEmail(ctx, normEmail)
	if err != nil {
		if err == domain.ErrNotFound {
			verifyDummyPassword(password)
			s.recordAccountFailure(accountKey)
			return LoginResult{}, domain.ErrUnauthorized
		}
		return LoginResult{}, err
	}
	// Verify the password before disclosing account state; unknown, inactive
	// and SSO-only accounts all return the same generic error.
	if strings.TrimSpace(user.PasswordHash) == "" {
		verifyDummyPassword(password)
		s.recordAccountFailure(accountKey)
		return LoginResult{}, domain.ErrUnauthorized
	}
	ok, err := crypto.VerifyPassword(password, user.PasswordHash)
	if err != nil || !ok {
		s.recordAccountFailure(accountKey)
		return LoginResult{}, domain.ErrUnauthorized
	}
	if !user.IsActive {
		return LoginResult{}, domain.ErrForbidden
	}
	s.clearAccountFailures(accountKey)
	return s.finalizeLoginForUser(ctx, user)
}

func (s *Service) finalizeLoginForUser(ctx context.Context, user domain.User) (LoginResult, error) {
	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return LoginResult{}, err
	}
	if cfg.TOTPEnabled && user.TOTPEnabled && s.phase3 != nil {
		rawMFA, mfaHash, _, err := crypto.GenerateRandomToken("mfa_", 24)
		if err != nil {
			return LoginResult{}, err
		}
		uid := user.ID
		rawBind, bindHash, _, berr := crypto.GenerateRandomToken("mfab_", 24)
		if berr != nil {
			return LoginResult{}, berr
		}
		if err := s.phase3.CreateChallenge(ctx, domain.AuthChallenge{
			ID:            mfaHash,
			ChallengeType: "mfa_login",
			UserID:        &uid,
			TargetEmail:   user.Email,
			Payload: map[string]any{
				"pw_fp":     passwordFingerprint(user.PasswordHash),
				"bind_hash": bindHash,
			},
			ExpiresAt: time.Now().UTC().Add(5 * time.Minute),
		}); err != nil {
			return LoginResult{}, err
		}
		return LoginResult{
			MFARequired:  true,
			MFAToken:     rawMFA,
			MFABindToken: rawBind,
		}, nil
	}
	bundle, err := s.issueSession(ctx, user)
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Bundle: bundle}, nil
}

func (s *Service) VerifyLogin2FA(ctx context.Context, rawMFAToken, bindToken, code string) (SessionBundle, error) {
	if s.phase3 == nil || s.cipher == nil || strings.TrimSpace(rawMFAToken) == "" || strings.TrimSpace(code) == "" {
		return SessionBundle{}, domain.ErrUnauthorized
	}
	mfaHash := crypto.HashTokenHex(strings.TrimSpace(rawMFAToken))
	ch, err := s.phase3.PeekChallenge(ctx, mfaHash, "mfa_login")
	if err != nil || ch.UserID == nil {
		return SessionBundle{}, domain.ErrUnauthorized
	}
	mfaAccountKey := "mfa:" + ch.UserID.String()
	if s.accountLocked(mfaAccountKey) {
		return SessionBundle{}, domain.ErrTooManyAttempts
	}
	user, err := s.users.GetWithGroupByID(ctx, *ch.UserID)
	if err != nil || !user.IsActive {
		return SessionBundle{}, domain.ErrUnauthorized
	}
	if !user.TOTPEnabled || user.TOTPSecretEnc == "" {
		return SessionBundle{}, domain.ErrUnauthorized
	}
	payloadFP, _ := ch.Payload["pw_fp"].(string)
	if payloadFP == "" || subtle.ConstantTimeCompare([]byte(payloadFP), []byte(passwordFingerprint(user.PasswordHash))) != 1 {
		return SessionBundle{}, domain.ErrUnauthorized
	}
	payloadBind, _ := ch.Payload["bind_hash"].(string)
	providedBind := crypto.HashTokenHex(strings.TrimSpace(bindToken))
	if payloadBind == "" || subtle.ConstantTimeCompare([]byte(payloadBind), []byte(providedBind)) != 1 {
		return SessionBundle{}, domain.ErrUnauthorized
	}
	secretBytes, err := s.cipher.Decrypt(user.TOTPSecretEnc)
	if err != nil {
		return SessionBundle{}, domain.ErrUnauthorized
	}

	matchedStep := VerifyTOTPCodeStep(string(secretBytes), code, time.Now().UTC())
	valid := matchedStep >= 0
	usedRecovery := false
	if !valid {
		consumed, cerr := s.users.ConsumeRecoveryHash(ctx, user.ID, HashRecoveryCodeForUser(user.ID, code))
		if cerr == nil && consumed {
			valid = true
			usedRecovery = true
		}
	}
	if !valid {
		_, _ = s.phase3.IncrementChallengeAttempts(ctx, mfaHash, "mfa_login", maxMFAFailures)
		s.recordAccountFailure(mfaAccountKey)
		return SessionBundle{}, domain.ErrUnauthorized
	}
	if matchedStep >= 0 {
		okStep, serr := s.users.VerifyAndRecordTOTPStep(ctx, user.ID, matchedStep)
		if serr != nil || !okStep {
			_, _ = s.phase3.IncrementChallengeAttempts(ctx, mfaHash, "mfa_login", maxMFAFailures)
			s.recordAccountFailure(mfaAccountKey)
			return SessionBundle{}, domain.ErrUnauthorized
		}
	}

	if _, err := s.phase3.ConsumeChallenge(ctx, mfaHash, "mfa_login"); err != nil {
		return SessionBundle{}, domain.ErrUnauthorized
	}
	s.clearAccountFailures(mfaAccountKey)
	if usedRecovery && s.logs != nil {
		_ = s.logs.InsertAuditLog(ctx, &user.ID, "auth.totp_recovery_used", "user", user.ID.String(), nil)
	}
	return s.issueSession(ctx, user)
}

func (s *Service) ComputeTOTPStatus(cfg domain.SystemSettings, user domain.User) domain.TOTPStatus {
	isAdmin := user.PolicyGroup != nil && domain.HasAnyAdminPermission(user.PolicyGroup.Permissions)
	policy := cfg.TOTPUserPolicy
	if isAdmin {
		policy = cfg.TOTPAdminPolicy
	}
	if policy != "required" {
		policy = "optional"
	}
	return domain.TOTPStatus{
		SystemEnabled:      cfg.TOTPEnabled,
		UserEnabled:        user.TOTPEnabled,
		Policy:             policy,
		EnrollmentRequired: cfg.TOTPEnabled && policy == "required" && !user.TOTPEnabled,
	}
}

func (s *Service) BeginTOTPSetup(ctx context.Context, user domain.User) (secret, otpauthURL string, err error) {
	if s.cipher == nil {
		return "", "", fmt.Errorf("%w: cipher not configured", domain.ErrValidation)
	}
	fresh, ferr := s.users.GetWithGroupByID(ctx, user.ID)
	if ferr != nil {
		return "", "", ferr
	}
	if fresh.TOTPEnabled {
		return "", "", fmt.Errorf("%w: two-factor authentication is already enabled; disable it with your current authenticator first", domain.ErrValidation)
	}
	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return "", "", err
	}
	if !cfg.TOTPEnabled {
		return "", "", fmt.Errorf("%w: two-factor authentication is disabled by administrator", domain.ErrValidation)
	}
	secret, err = GenerateTOTPSecret()
	if err != nil {
		return "", "", err
	}
	enc, err := s.cipher.Encrypt([]byte(secret))
	if err != nil {
		return "", "", err
	}
	if err := s.users.SetPendingTOTPSecret(ctx, user.ID, enc); err != nil {
		return "", "", err
	}
	return secret, BuildOTPAuthURL(user.Email, secret), nil
}

func (s *Service) ConfirmTOTPSetup(ctx context.Context, user domain.User, code string) ([]string, error) {
	if s.cipher == nil {
		return nil, fmt.Errorf("%w: cipher not configured", domain.ErrValidation)
	}
	fresh, err := s.users.GetWithGroupByID(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	if fresh.TOTPEnabled {
		return nil, fmt.Errorf("%w: two-factor authentication is already enabled; disable it before re-enrolling", domain.ErrValidation)
	}
	if fresh.TOTPPendingSecretEnc == "" {
		return nil, fmt.Errorf("%w: no pending 2FA setup found; start setup first", domain.ErrValidation)
	}
	secretBytes, err := s.cipher.Decrypt(fresh.TOTPPendingSecretEnc)
	if err != nil {
		return nil, err
	}
	matchedStep := VerifyTOTPCodeStep(string(secretBytes), code, time.Now().UTC())
	if matchedStep < 0 {
		return nil, fmt.Errorf("%w: invalid 6-digit TOTP code", domain.ErrValidation)
	}
	plainCodes, hashes, err := GenerateRecoveryCodesForUser(user.ID, 8)
	if err != nil {
		return nil, err
	}
	if err := s.users.EnableTOTP(ctx, user.ID, fresh.TOTPPendingSecretEnc, hashes); err != nil {
		return nil, err
	}
	if _, serr := s.users.VerifyAndRecordTOTPStep(ctx, user.ID, matchedStep); serr != nil {
		return nil, serr
	}
	if s.logs != nil {
		_ = s.logs.InsertAuditLog(ctx, &user.ID, "auth.totp_enabled", "user", user.ID.String(), nil)
	}
	return plainCodes, nil
}

func (s *Service) DisableUserTOTP(ctx context.Context, user domain.User, password, code string) error {
	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return err
	}
	st := s.ComputeTOTPStatus(cfg, user)
	if st.SystemEnabled && st.Policy == "required" {
		return fmt.Errorf("%w: two-factor authentication is required by administrator policy", domain.ErrForbidden)
	}
	fresh, err := s.users.GetWithGroupByID(ctx, user.ID)
	if err != nil {
		return err
	}
	if !fresh.TOTPEnabled {
		return nil
	}
	if fresh.PasswordHash != "" {
		ok, perr := crypto.VerifyPassword(password, fresh.PasswordHash)
		if perr != nil || !ok {
			return domain.ErrUnauthorized
		}
	}
	if s.cipher != nil && fresh.TOTPSecretEnc != "" {
		secretBytes, derr := s.cipher.Decrypt(fresh.TOTPSecretEnc)
		if derr != nil || !VerifyTOTPCode(string(secretBytes), code, time.Now().UTC()) {
			return fmt.Errorf("%w: valid TOTP code is required to disable 2FA", domain.ErrValidation)
		}
	}
	if err := s.users.DisableTOTP(ctx, user.ID); err != nil {
		return err
	}
	if s.logs != nil {
		_ = s.logs.InsertAuditLog(ctx, &user.ID, "auth.totp_disabled", "user", user.ID.String(), nil)
	}
	return nil
}

func (s *Service) ChangePassword(ctx context.Context, user domain.User, currentPassword, newPassword string) error {
	fresh, err := s.users.GetWithGroupByID(ctx, user.ID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(fresh.PasswordHash) == "" {
		return fmt.Errorf("%w: password login is not enabled for this account", domain.ErrValidation)
	}
	ok, err := crypto.VerifyPassword(currentPassword, fresh.PasswordHash)
	if err != nil || !ok {
		return domain.ErrUnauthorized
	}
	newHash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("%w: %v", domain.ErrValidation, err)
	}
	if err := s.users.UpdatePasswordHash(ctx, fresh.ID, newHash); err != nil {
		return err
	}
	if s.logs != nil {
		_ = s.logs.InsertAuditLog(ctx, &fresh.ID, "auth.password_changed", "user", fresh.ID.String(), nil)
	}
	return nil
}

// OIDC / SAML SSO flows

func (s *Service) StartOIDCLogin(ctx context.Context, origin string) (string, string, error) {
	if s.phase3 == nil {
		return "", "", fmt.Errorf("%w: auth challenges not configured", domain.ErrValidation)
	}
	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return "", "", err
	}
	if !cfg.OIDCEnabled {
		return "", "", fmt.Errorf("%w: OIDC SSO is disabled", domain.ErrForbidden)
	}
	disc, err := DiscoverOIDC(ctx, cfg.OIDCConfig)
	if err != nil {
		return "", "", err
	}
	redirectURI := strings.TrimSpace(cfg.OIDCConfig.RedirectURL)
	if redirectURI == "" {
		return "", "", fmt.Errorf("%w: OIDC redirect_url must be configured", domain.ErrValidation)
	}
	state, stateHash, _, err := crypto.GenerateRandomToken("oidc_", 24)
	if err != nil {
		return "", "", err
	}
	nonce, _, _, err := crypto.GenerateRandomToken("nonce_", 16)
	if err != nil {
		return "", "", err
	}
	verifier, challenge, err := GeneratePKCEPair()
	if err != nil {
		return "", "", err
	}
	rawBind, bindHash, _, err := crypto.GenerateRandomToken("ssob_", 24)
	if err != nil {
		return "", "", err
	}
	if err := s.phase3.CreateChallenge(ctx, domain.AuthChallenge{
		ID:            stateHash,
		ChallengeType: "oidc_state",
		Payload: map[string]any{
			"nonce":        nonce,
			"verifier":     verifier,
			"redirect_uri": redirectURI,
			"bind_hash":    bindHash,
		},
		ExpiresAt: time.Now().UTC().Add(10 * time.Minute),
	}); err != nil {
		return "", "", err
	}
	url, err := BuildOIDCAuthorizeURL(disc, cfg.OIDCConfig, redirectURI, state, nonce, challenge)
	if err != nil {
		return "", "", err
	}
	return url, rawBind, nil
}

func (s *Service) CompleteOIDCCallback(ctx context.Context, state, code, bindToken string) (LoginResult, error) {
	if s.phase3 == nil {
		return LoginResult{}, domain.ErrUnauthorized
	}
	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return LoginResult{}, err
	}
	if !cfg.OIDCEnabled {
		return LoginResult{}, domain.ErrForbidden
	}
	ch, err := s.phase3.ConsumeChallenge(ctx, crypto.HashTokenHex(strings.TrimSpace(state)), "oidc_state")
	if err != nil {
		return LoginResult{}, fmt.Errorf("%w: invalid or expired OIDC state", domain.ErrUnauthorized)
	}
	chBind, _ := ch.Payload["bind_hash"].(string)
	if chBind == "" || subtle.ConstantTimeCompare([]byte(chBind), []byte(crypto.HashTokenHex(strings.TrimSpace(bindToken)))) != 1 {
		return LoginResult{}, fmt.Errorf("%w: OIDC login is not bound to this browser", domain.ErrUnauthorized)
	}
	nonce, _ := ch.Payload["nonce"].(string)
	verifier, _ := ch.Payload["verifier"].(string)
	redirectURI, _ := ch.Payload["redirect_uri"].(string)

	disc, err := DiscoverOIDC(ctx, cfg.OIDCConfig)
	if err != nil {
		return LoginResult{}, err
	}
	clientSecret, err := s.DecryptOIDCSecret(cfg)
	if err != nil {
		return LoginResult{}, err
	}
	ident, err := ExchangeOIDCCode(ctx, disc, cfg.OIDCConfig, clientSecret, redirectURI, code, verifier, nonce)
	if err != nil {
		return LoginResult{}, fmt.Errorf("%w: %v", domain.ErrUnauthorized, err)
	}
	if !IsEmailDomainAllowed(ident.Email, cfg) {
		return LoginResult{}, domain.ErrDomainNotAllowed
	}
	if strings.TrimSpace(ident.Subject) == "" {
		return LoginResult{}, fmt.Errorf("%w: OIDC provider did not supply a subject", domain.ErrUnauthorized)
	}
	oidcIssuer := strings.TrimRight(strings.TrimSpace(ident.Issuer), "/")
	if oidcIssuer == "" {
		oidcIssuer = strings.TrimRight(strings.TrimSpace(disc.Issuer), "/")
	}
	if oidcIssuer == "" {
		oidcIssuer = strings.TrimRight(strings.TrimSpace(cfg.OIDCConfig.IssuerURL), "/")
	}
	if oidcIssuer == "" {
		oidcIssuer = strings.TrimRight(strings.TrimSpace(disc.AuthorizationEndpoint), "/")
	}
	idpKey := "oidc:" + oidcIssuer
	user, created, err := s.users.FindOrCreateExternalUser(ctx, idpKey, ident.Subject, ident.Email, ident.DisplayName, ident.EmailVerified, cfg.OIDCConfig.AutoCreateUsers)
	if err != nil {
		return LoginResult{}, err
	}
	if !user.IsActive {
		return LoginResult{}, domain.ErrForbidden
	}
	if err := s.requireLegalConsent(ctx, cfg, user); err != nil {
		return LoginResult{}, err
	}
	if s.logs != nil {
		_ = s.logs.InsertAuditLog(ctx, &user.ID, "auth.oidc_login", "user", user.ID.String(), map[string]any{"created": created})
	}
	return s.finalizeLoginForUser(ctx, user)
}

func (s *Service) ResolveSAMLURLs(cfg domain.SAMLConfig, origin string) (spEntityID, acsURL string) {
	origin = strings.TrimRight(origin, "/")
	spEntityID = strings.TrimSpace(cfg.SPEntityID)
	if spEntityID == "" {
		spEntityID = origin + "/api/auth/sso/saml/metadata"
	}
	acsURL = strings.TrimSpace(cfg.ACSURL)
	if acsURL == "" {
		acsURL = origin + "/api/auth/sso/saml/acs"
	}
	return spEntityID, acsURL
}

func (s *Service) requireConfiguredSAMLURLs(cfg domain.SAMLConfig) (spEntityID, acsURL string, err error) {
	spEntityID = strings.TrimSpace(cfg.SPEntityID)
	acsURL = strings.TrimSpace(cfg.ACSURL)
	if spEntityID == "" || acsURL == "" {
		return "", "", fmt.Errorf("%w: SAML sp_entity_id and acs_url must be configured", domain.ErrValidation)
	}
	return spEntityID, acsURL, nil
}

func (s *Service) BuildSAMLMetadata(ctx context.Context, origin string) (string, error) {
	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return "", err
	}
	spEntityID, acsURL, err := s.requireConfiguredSAMLURLs(cfg.SAMLConfig)
	if err != nil {
		return "", err
	}
	return BuildSAMLSPMetadata(spEntityID, acsURL), nil
}

func (s *Service) StartSAMLLogin(ctx context.Context, origin string) (string, string, error) {
	if s.phase3 == nil {
		return "", "", fmt.Errorf("%w: auth challenges not configured", domain.ErrValidation)
	}
	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return "", "", err
	}
	if !cfg.SAMLEnabled {
		return "", "", fmt.Errorf("%w: SAML SSO is disabled", domain.ErrForbidden)
	}
	spEntityID, acsURL, err := s.requireConfiguredSAMLURLs(cfg.SAMLConfig)
	if err != nil {
		return "", "", err
	}
	reqID, redirectURL, err := BuildSAMLAuthnRequestURL(cfg.SAMLConfig, spEntityID, acsURL, "/")
	if err != nil {
		return "", "", err
	}
	rawBind, bindHash, _, err := crypto.GenerateRandomToken("ssob_", 24)
	if err != nil {
		return "", "", err
	}
	if err := s.phase3.CreateChallenge(ctx, domain.AuthChallenge{
		ID:            crypto.HashTokenHex("saml:" + reqID),
		ChallengeType: "saml_request",
		Payload: map[string]any{
			"sp_entity_id": spEntityID,
			"bind_hash":    bindHash,
		},
		ExpiresAt: time.Now().UTC().Add(10 * time.Minute),
	}); err != nil {
		return "", "", err
	}
	return redirectURL, rawBind, nil
}

func (s *Service) CompleteSAMLACS(ctx context.Context, samlResponseB64, origin, bindToken string) (LoginResult, error) {
	cfg, err := s.settings.GetTyped(ctx)
	if err != nil {
		return LoginResult{}, err
	}
	if !cfg.SAMLEnabled {
		return LoginResult{}, domain.ErrForbidden
	}
	spEntityID, _, err := s.requireConfiguredSAMLURLs(cfg.SAMLConfig)
	if err != nil {
		return LoginResult{}, err
	}
	ident, err := ValidateSAMLResponse(samlResponseB64, cfg.SAMLConfig, spEntityID, time.Now().UTC())
	if err != nil {
		return LoginResult{}, fmt.Errorf("%w: %v", domain.ErrUnauthorized, err)
	}
	if ident.InResponseTo != "" {
		if s.phase3 == nil {
			return LoginResult{}, fmt.Errorf("%w: invalid or replayed SAML InResponseTo", domain.ErrUnauthorized)
		}
		ch, cerr := s.phase3.ConsumeChallenge(ctx, crypto.HashTokenHex("saml:"+ident.InResponseTo), "saml_request")
		if cerr != nil {
			return LoginResult{}, fmt.Errorf("%w: invalid or replayed SAML InResponseTo", domain.ErrUnauthorized)
		}
		chBind, _ := ch.Payload["bind_hash"].(string)
		if chBind == "" || subtle.ConstantTimeCompare([]byte(chBind), []byte(crypto.HashTokenHex(strings.TrimSpace(bindToken)))) != 1 {
			return LoginResult{}, fmt.Errorf("%w: SAML login is not bound to this browser", domain.ErrUnauthorized)
		}
	}
	if s.phase3 != nil {
		replayID := strings.TrimSpace(ident.AssertionID)
		if replayID == "" {
			replayID = strings.TrimSpace(ident.ResponseID)
		}
		if replayID == "" {
			return LoginResult{}, fmt.Errorf("%w: SAML response is missing an assertion/response ID", domain.ErrUnauthorized)
		}
		// Retain the replay tombstone through the full ±60s clock-skew window.
		expiry := ident.ExpiresAt.Add(60 * time.Second)
		if cerr := s.phase3.CreateChallenge(ctx, domain.AuthChallenge{
			ID:            crypto.HashTokenHex("saml_replay:" + replayID),
			ChallengeType: "saml_replay",
			ExpiresAt:     expiry,
		}); cerr != nil {
			if errors.Is(cerr, domain.ErrConflict) {
				return LoginResult{}, fmt.Errorf("%w: replayed SAML assertion", domain.ErrUnauthorized)
			}
			return LoginResult{}, cerr
		}
	}
	if !IsEmailDomainAllowed(ident.Email, cfg) {
		return LoginResult{}, domain.ErrDomainNotAllowed
	}
	samlIssuer := strings.TrimSpace(ident.Issuer)
	if samlIssuer == "" {
		samlIssuer = strings.TrimSpace(cfg.SAMLConfig.IdPEntityID)
	}
	if samlIssuer == "" && strings.TrimSpace(cfg.SAMLConfig.IdPMetadataXML) != "" {
		if eid, _, _, merr := ParseSAMLIdPMetadata(cfg.SAMLConfig.IdPMetadataXML); merr == nil {
			samlIssuer = strings.TrimSpace(eid)
		}
	}
	if samlIssuer == "" {
		samlIssuer = strings.TrimRight(strings.TrimSpace(cfg.SAMLConfig.IdPSSOURL), "/")
	}
	samlIdPKey := "saml:" + samlIssuer
	user, created, err := s.users.FindOrCreateExternalUser(ctx, samlIdPKey, ident.Subject, ident.Email, ident.DisplayName, ident.EmailVerified, cfg.SAMLConfig.AutoCreateUsers)
	if err != nil {
		return LoginResult{}, err
	}
	if !user.IsActive {
		return LoginResult{}, domain.ErrForbidden
	}
	if err := s.requireLegalConsent(ctx, cfg, user); err != nil {
		return LoginResult{}, err
	}
	if s.logs != nil {
		_ = s.logs.InsertAuditLog(ctx, &user.ID, "auth.saml_login", "user", user.ID.String(), map[string]any{"created": created})
	}
	return s.finalizeLoginForUser(ctx, user)
}

// requireLegalConsent enforces the mandatory legal-consent gate for SSO
// accounts, which do not pass through the signup consent submission form.
func (s *Service) requireLegalConsent(ctx context.Context, cfg domain.SystemSettings, user domain.User) error {
	if !cfg.LegalEnabled || s.legal == nil || user.PolicyGroup == nil {
		return nil
	}
	activeDocs, err := s.legal.ListActive(ctx)
	if err != nil {
		return err
	}
	var required []domain.LegalDocument
	for _, d := range activeDocs {
		if d.IsRequired {
			required = append(required, d)
		}
	}
	if len(required) == 0 {
		return nil
	}
	consented, err := s.legal.GetUserConsentedVersions(ctx, user.ID)
	if err != nil {
		return err
	}
	for _, d := range required {
		ver, ok := consented[d.ID]
		if !ok || ver != d.Version {
			return fmt.Errorf("%w: required legal documents must be accepted before signing in", domain.ErrConsentOutdated)
		}
	}
	expectedSig := logging.ConsentPolicySignature(cfg, *user.PolicyGroup)
	if strings.TrimSpace(user.ConsentedLoggingSignature) != expectedSig {
		return fmt.Errorf("%w: logging policy consent is outdated", domain.ErrConsentOutdated)
	}
	return nil
}

func (s *Service) DecryptSMTPPassword(cfg domain.SystemSettings) (string, error) {
	if cfg.SMTPPasswordEnc == "" {
		return "", nil
	}
	if s.cipher == nil {
		return "", fmt.Errorf("cipher not configured")
	}
	plain, err := s.cipher.Decrypt(cfg.SMTPPasswordEnc)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (s *Service) DecryptOIDCSecret(cfg domain.SystemSettings) (string, error) {
	if cfg.OIDCClientSecretEnc == "" {
		return "", nil
	}
	if s.cipher == nil {
		return "", fmt.Errorf("cipher not configured")
	}
	plain, err := s.cipher.Decrypt(cfg.OIDCClientSecretEnc)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (s *Service) issueSession(ctx context.Context, user domain.User) (SessionBundle, error) {
	rawSess, sessHash, _, err := crypto.GenerateRandomToken("sess_", 32)
	if err != nil {
		return SessionBundle{}, err
	}
	rawCSRF, _, _, err := crypto.GenerateRandomToken("csrf_", 24)
	if err != nil {
		return SessionBundle{}, err
	}
	expiresAt := time.Now().UTC().Add(SessionTTL)
	if _, err := s.sessions.Create(ctx, user.ID, sessHash, rawCSRF, expiresAt); err != nil {
		return SessionBundle{}, err
	}
	return SessionBundle{
		User:         user,
		SessionToken: rawSess,
		CSRFToken:    rawCSRF,
		ExpiresAt:    expiresAt,
	}, nil
}

func (s *Service) Logout(ctx context.Context, rawSessionToken string) error {
	if rawSessionToken == "" {
		return nil
	}
	return s.sessions.RevokeByTokenHash(ctx, crypto.HashTokenHex(rawSessionToken))
}

func (s *Service) AuthenticateSession(ctx context.Context, rawSessionToken string) (domain.User, domain.Session, error) {
	if rawSessionToken == "" {
		return domain.User{}, domain.Session{}, domain.ErrUnauthorized
	}
	sess, err := s.sessions.GetActiveByTokenHash(ctx, crypto.HashTokenHex(rawSessionToken))
	if err != nil {
		return domain.User{}, domain.Session{}, domain.ErrUnauthorized
	}
	user, err := s.users.GetWithGroupByID(ctx, sess.UserID)
	if err != nil {
		return domain.User{}, domain.Session{}, domain.ErrUnauthorized
	}
	if !user.IsActive {
		return domain.User{}, domain.Session{}, domain.ErrForbidden
	}
	return user, sess, nil
}

func (s *Service) CreateAPIKey(ctx context.Context, userID uuid.UUID, name, subLimitMode string, subLimitValue int64) (domain.APIKey, string, error) {
	return s.CreateAPIKeyWithBYOK(ctx, userID, name, "", domain.BYOKModeAuto, subLimitMode, subLimitValue)
}

func (s *Service) CreateAPIKeyWithOptions(ctx context.Context, userID uuid.UUID, name, forcedModel, subLimitMode string, subLimitValue int64) (domain.APIKey, string, error) {
	return s.CreateAPIKeyWithBYOK(ctx, userID, name, forcedModel, domain.BYOKModeAuto, subLimitMode, subLimitValue)
}

func (s *Service) CreateAPIKeyWithBYOK(ctx context.Context, userID uuid.UUID, name, forcedModel, byokMode, subLimitMode string, subLimitValue int64) (domain.APIKey, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.APIKey{}, "", fmt.Errorf("%w: key name is required", domain.ErrValidation)
	}
	forcedModel = strings.TrimSpace(forcedModel)
	byokMode, err := normalizeBYOKMode(byokMode)
	if err != nil {
		return domain.APIKey{}, "", err
	}
	if subLimitMode == "" {
		subLimitMode = domain.SubLimitNone
	}
	switch subLimitMode {
	case domain.SubLimitNone:
		subLimitValue = 0
	case domain.SubLimitTokens, domain.SubLimitUSD:
		if subLimitValue < 0 {
			return domain.APIKey{}, "", fmt.Errorf("%w: sub_limit_value must be non-negative", domain.ErrValidation)
		}
	default:
		return domain.APIKey{}, "", fmt.Errorf("%w: invalid sub_limit_mode", domain.ErrValidation)
	}

	rawKey, keyHash, prefix, err := crypto.GenerateRandomToken("sk-air-", 32)
	if err != nil {
		return domain.APIKey{}, "", err
	}
	created, err := s.keys.Create(ctx, domain.APIKey{
		UserID:        userID,
		Name:          name,
		KeyPrefix:     prefix,
		KeyHash:       keyHash,
		ForcedModel:   forcedModel,
		BYOKMode:      byokMode,
		SubLimitMode:  subLimitMode,
		SubLimitValue: subLimitValue,
	})
	if err != nil {
		return domain.APIKey{}, "", err
	}
	return created, rawKey, nil
}

func (s *Service) UpdateAPIKeyOptions(ctx context.Context, keyID, userID uuid.UUID, forcedModel, subLimitMode string, subLimitValue int64) (domain.APIKey, error) {
	return s.UpdateAPIKeyOptionsWithBYOK(ctx, keyID, userID, forcedModel, "", subLimitMode, subLimitValue)
}

func (s *Service) UpdateAPIKeyOptionsWithBYOK(ctx context.Context, keyID, userID uuid.UUID, forcedModel, byokMode, subLimitMode string, subLimitValue int64) (domain.APIKey, error) {
	forcedModel = strings.TrimSpace(forcedModel)
	if byokMode != "" {
		var err error
		byokMode, err = normalizeBYOKMode(byokMode)
		if err != nil {
			return domain.APIKey{}, err
		}
	}
	if subLimitMode == "" {
		subLimitMode = domain.SubLimitNone
	}
	switch subLimitMode {
	case domain.SubLimitNone:
		subLimitValue = 0
	case domain.SubLimitTokens, domain.SubLimitUSD:
		if subLimitValue < 0 {
			return domain.APIKey{}, fmt.Errorf("%w: sub_limit_value must be non-negative", domain.ErrValidation)
		}
	default:
		return domain.APIKey{}, fmt.Errorf("%w: invalid sub_limit_mode", domain.ErrValidation)
	}
	return s.keys.UpdateOptionsWithBYOKForUser(ctx, keyID, userID, forcedModel, byokMode, subLimitMode, subLimitValue)
}

func normalizeBYOKMode(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return domain.BYOKModeAuto, nil
	}
	switch raw {
	case domain.BYOKModeAuto, domain.BYOKModeSharedOnly, domain.BYOKModeOnly:
		return raw, nil
	default:
		return "", fmt.Errorf("%w: invalid byok_mode", domain.ErrValidation)
	}
}

func (s *Service) AuthenticateAPIKey(ctx context.Context, rawKey string) (domain.APIKey, domain.User, error) {
	if rawKey == "" {
		return domain.APIKey{}, domain.User{}, domain.ErrUnauthorized
	}
	key, err := s.keys.GetActiveByHash(ctx, crypto.HashTokenHex(rawKey))
	if err != nil {
		return domain.APIKey{}, domain.User{}, domain.ErrUnauthorized
	}
	user, err := s.users.GetWithGroupByID(ctx, key.UserID)
	if err != nil || !user.IsActive {
		return domain.APIKey{}, domain.User{}, domain.ErrUnauthorized
	}
	return key, user, nil
}
