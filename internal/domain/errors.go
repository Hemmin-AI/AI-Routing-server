package domain

import "errors"

var (
	ErrNotFound            = errors.New("not found")
	ErrUnauthorized        = errors.New("unauthorized")
	ErrForbidden           = errors.New("forbidden")
	ErrConflict            = errors.New("conflict")
	ErrValidation          = errors.New("validation error")
	ErrSignupDisabled      = errors.New("self signup is disabled")
	ErrQuotaExceeded       = errors.New("quota or balance exceeded")
	ErrModelNotAllowed     = errors.New("model not allowed for policy group")
	ErrModelNotFound       = errors.New("model not found")
	ErrNoHealthyTarget     = errors.New("no enabled upstream target")
	ErrLastAdminProtected  = errors.New("cannot remove or deactivate the last active admin")
	ErrSystemGroupProtected = errors.New("cannot delete system policy group")
	ErrPrivilegeEscalation = errors.New("cannot grant permissions you do not hold")
	ErrCrossProtocol       = errors.New("cross-protocol translation is not enabled in phase 1")
)
