package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/google/uuid"
)

type AuthHandlers struct {
	authSvc       *auth.Service
	secureCookies bool
	legal         *repository.LegalRepo
	settings      *repository.SettingsRepo
}

func NewAuthHandlers(authSvc *auth.Service, secureCookies bool) *AuthHandlers {
	return &AuthHandlers{authSvc: authSvc, secureCookies: secureCookies}
}

func (h *AuthHandlers) WithPhase2(legalRepo *repository.LegalRepo, settings *repository.SettingsRepo) *AuthHandlers {
	h.legal = legalRepo
	h.settings = settings
	return h
}

func (h *AuthHandlers) ActiveLegal(w http.ResponseWriter, r *http.Request) {
	var cfg domain.SystemSettings
	if h.settings != nil {
		var err error
		cfg, err = h.settings.GetTyped(r.Context())
		if err != nil {
			mapDomainError(w, err)
			return
		}
	}
	docs := []domain.LegalDocument{}
	if h.legal != nil {
		if active, err := h.legal.ListActive(r.Context()); err == nil {
			docs = active
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"legal_enabled":   cfg.LegalEnabled,
		"documents":       docs,
		"logging_summary": logging.SystemLoggingSummary(cfg),
	})
}

func (h *AuthHandlers) Status(w http.ResponseWriter, r *http.Request) {
	st, err := h.authSvc.GetStatus(r.Context())
	if err != nil {
		mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *AuthHandlers) Signup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email               string      `json:"email"`
		DisplayName         string      `json:"display_name"`
		Password            string      `json:"password"`
		AcceptedDocumentIDs []uuid.UUID `json:"accepted_document_ids"`
		Locale              string      `json:"locale"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request payload")
		return
	}
	bundle, err := h.authSvc.SignupWithOptions(r.Context(), req.Email, req.DisplayName, req.Password, req.AcceptedDocumentIDs, req.Locale)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	h.setSessionCookie(w, bundle.SessionToken, bundle.ExpiresAt)
	writeJSON(w, http.StatusCreated, map[string]any{
		"user":       bundle.User,
		"csrf_token": bundle.CSRFToken,
	})
}

func (h *AuthHandlers) Login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request payload")
		return
	}
	bundle, err := h.authSvc.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		mapDomainError(w, err)
		return
	}
	h.setSessionCookie(w, bundle.SessionToken, bundle.ExpiresAt)
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       bundle.User,
		"csrf_token": bundle.CSRFToken,
	})
}

func (h *AuthHandlers) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		_ = h.authSvc.Logout(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.secureCookies,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *AuthHandlers) setSessionCookie(w http.ResponseWriter, token string, expiresAt time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.secureCookies,
	})
}
