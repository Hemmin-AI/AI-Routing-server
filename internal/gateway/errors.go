package gateway

import (
	"encoding/json"
	"net/http"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

// WriteProtocolError writes an error payload formatted in the client's ingress protocol.
func WriteProtocolError(w http.ResponseWriter, protocol string, status int, errType, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	switch protocol {
	case domain.ProtocolAnthropicMessages:
		_ = json.NewEncoder(w).Encode(map[string]any{
			"type": "error",
			"error": map[string]any{
				"type":    anthropicErrorType(status, errType),
				"message": message,
			},
		})

	case domain.ProtocolGeminiNative, domain.ProtocolGeminiEmbeddings:
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"code":    status,
				"message": message,
				"status":  geminiStatusText(status),
			},
		})

	default:
		// OpenAI Chat Completions, Responses, and Embeddings error format
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"message": message,
				"type":    errType,
				"code":    code,
			},
		})
	}
}

func anthropicErrorType(status int, fallback string) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusBadRequest:
		return "invalid_request_error"
	default:
		if fallback != "" {
			return fallback
		}
		return "api_error"
	}
}

func geminiStatusText(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "INVALID_ARGUMENT"
	case http.StatusUnauthorized:
		return "UNAUTHENTICATED"
	case http.StatusForbidden:
		return "PERMISSION_DENIED"
	case http.StatusNotFound:
		return "NOT_FOUND"
	case http.StatusTooManyRequests:
		return "RESOURCE_EXHAUSTED"
	case http.StatusNotImplemented:
		return "UNIMPLEMENTED"
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		return "UNAVAILABLE"
	default:
		return "INTERNAL"
	}
}
