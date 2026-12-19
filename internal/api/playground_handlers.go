package api

import (
	"io"
	"net/http"
)

const maxPlaygroundBodyBytes = 1 << 20 // 1 MiB

// PlaygroundChat proxies an admin playground chat request to the gateway's
// shared routing/translation pipeline without billing or request logging.
func (h *AdminHandlers) PlaygroundChat(w http.ResponseWriter, r *http.Request) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}
	if h.gateway == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "playground_unavailable", "Model playground is not available")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPlaygroundBodyBytes+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "read_error", "Failed to read request body")
		return
	}
	if len(body) > maxPlaygroundBodyBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "Playground request body exceeds 1 MiB limit")
		return
	}
	h.gateway.PlaygroundChat(w, r, user, body)
}
