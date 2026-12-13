package auth

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/google/uuid"
)

const SessionTTL = 7 * 24 * time.Hour

type Status struct {
	Initialized       bool                   `json:"initialized"`
	SelfSignupEnabled bool                   `json:"self_signup_enabled"`
	LegalEnabled      bool                   `json:"legal_enabled"`
	RequiredDocuments []domain.LegalDocument `json:"required_documents,omitempty"`
}

type Service struct {
	users    *repository.UserRepo
	sessions *repository.SessionRepo
	keys     *repository.APIKeyRepo
	settings *repository.SettingsRepo
	logs     *repository.LogRepo
	legal    *repository.LegalRepo
}

func (s *Service) WithLegal(legalRepo *repository.LegalRepo) *Service {
	s.legal = legalRepo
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
		Initialized:       count > 0,
		SelfSignupEnabled: cfg.SelfSignupEnabled,
		LegalEnabled:      cfg.LegalEnabled,
	}
	if count > 0 && cfg.LegalEnabled && s.legal != nil {
		if active, err := s.legal.ListActive(ctx); err == nil {
			for _, d := range active {
				if d.IsRequired {
					st.RequiredDocuments = append(st.RequiredDocuments, d)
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

func (s *Service) Signup(ctx context.Context, email, displayName, password string) (SessionBundle, error) {
	return s.SignupWithOptions(ctx, email, displayName, password, nil, "")
}

func (s *Service) SignupWithOptions(
	ctx context.Context,
	email, displayName, password string,
	acceptedDocIDs []uuid.UUID,
	locale string,
) (SessionBundle, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if _, err := mail.ParseAddress(email); err != nil {
		return SessionBundle{}, fmt.Errorf("%w: invalid email address", domain.ErrValidation)
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = strings.Split(email, "@")[0]
	}
	pwHash, err := crypto.HashPassword(password)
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

	var requiredDocs []domain.LegalDocument
	if existingCount > 0 && cfg.LegalEnabled && s.legal != nil {
		activeDocs, err := s.legal.ListActive(ctx)
		if err != nil {
			return SessionBundle{}, err
		}
		acceptedSet := map[uuid.UUID]struct{}{}
		for _, id := range acceptedDocIDs {
			acceptedSet[id] = struct{}{}
		}
		for _, d := range activeDocs {
			if d.IsRequired {
				requiredDocs = append(requiredDocs, d)
				if _, ok := acceptedSet[d.ID]; !ok {
					return SessionBundle{}, fmt.Errorf("%w: required legal documents must be accepted", domain.ErrValidation)
				}
			}
		}
	}

	user, err := s.users.CreateUserBootstrap(ctx, email, displayName, pwHash)
	if err != nil {
		return SessionBundle{}, err
	}

	if existingCount > 0 && cfg.LegalEnabled && s.legal != nil && len(requiredDocs) > 0 && user.PolicyGroup != nil {
		sig := logging.ConsentPolicySignature(cfg, *user.PolicyGroup)
		_ = s.legal.RecordConsents(ctx, user.ID, requiredDocs, locale, sig)
		user.ConsentedLoggingSignature = sig
	}

	return s.issueSession(ctx, user)
}

func (s *Service) Login(ctx context.Context, email, password string) (SessionBundle, error) {
	user, err := s.users.GetByEmail(ctx, email)
	if err != nil {
		if err == domain.ErrNotFound {
			return SessionBundle{}, domain.ErrUnauthorized
		}
		return SessionBundle{}, err
	}
	if !user.IsActive {
		return SessionBundle{}, domain.ErrForbidden
	}
	ok, err := crypto.VerifyPassword(password, user.PasswordHash)
	if err != nil || !ok {
		return SessionBundle{}, domain.ErrUnauthorized
	}
	return s.issueSession(ctx, user)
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
	return s.CreateAPIKeyWithOptions(ctx, userID, name, "", subLimitMode, subLimitValue)
}

func (s *Service) CreateAPIKeyWithOptions(ctx context.Context, userID uuid.UUID, name, forcedModel, subLimitMode string, subLimitValue int64) (domain.APIKey, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.APIKey{}, "", fmt.Errorf("%w: key name is required", domain.ErrValidation)
	}
	forcedModel = strings.TrimSpace(forcedModel)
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
		SubLimitMode:  subLimitMode,
		SubLimitValue: subLimitValue,
	})
	if err != nil {
		return domain.APIKey{}, "", err
	}
	return created, rawKey, nil
}

func (s *Service) UpdateAPIKeyOptions(ctx context.Context, keyID, userID uuid.UUID, forcedModel, subLimitMode string, subLimitValue int64) (domain.APIKey, error) {
	forcedModel = strings.TrimSpace(forcedModel)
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
	return s.keys.UpdateOptionsForUser(ctx, keyID, userID, forcedModel, subLimitMode, subLimitValue)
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
