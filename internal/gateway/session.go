package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

// Session sources, in priority order.
const (
	SessionSourceHeader           = "header"
	SessionSourceMetadata         = "metadata"
	SessionSourcePromptCacheKey   = "prompt_cache_key"
	SessionSourcePreviousResponse = "previous_response"
	SessionSourceDerived          = "derived"
	SessionSourceGenerated        = "generated"
)

const maxSessionIDLen = 128

type requestSession struct {
	ID     string
	Source string
}

// sanitizeSessionID trims and restricts an explicit session identifier to a
// safe, bounded token so it can be stored and displayed without escaping.
func sanitizeSessionID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxSessionIDLen))
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.', r == ':', r == '@':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= maxSessionIDLen {
			break
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return ""
	}
	return out
}

func firstNonEmptySession(candidates ...string) string {
	for _, c := range candidates {
		if v := sanitizeSessionID(c); v != "" {
			return v
		}
	}
	return ""
}

func metadataString(jsonBody map[string]any, key string) string {
	meta, ok := jsonBody["metadata"].(map[string]any)
	if !ok {
		return ""
	}
	v, _ := meta[key].(string)
	return v
}

// explicitSessionFromRequest checks client-controlled session hints. There is
// no session standard shared by AI clients, so we accept common custom
// headers/metadata keys and OpenAI's prompt_cache_key.
func explicitSessionFromRequest(r *http.Request, jsonBody map[string]any) (string, string) {
	if r != nil {
		if v := firstNonEmptySession(
			r.Header.Get("X-Session-ID"),
			r.Header.Get("X-Conversation-ID"),
			r.Header.Get("X-Thread-ID"),
		); v != "" {
			return v, SessionSourceHeader
		}
	}
	metaKeys := []string{"session_id", "conversation_id", "thread_id"}
	metaVals := make([]string, 0, len(metaKeys)*2)
	for _, k := range metaKeys {
		metaVals = append(metaVals, metadataString(jsonBody, k))
	}
	for _, k := range metaKeys {
		if v, ok := jsonBody[k].(string); ok {
			metaVals = append(metaVals, v)
		}
	}
	if v := firstNonEmptySession(metaVals...); v != "" {
		return v, SessionSourceMetadata
	}
	if v := firstNonEmptySession(strField(jsonBody, "prompt_cache_key")); v != "" {
		return v, SessionSourcePromptCacheKey
	}
	return "", ""
}

// extractSessionFingerprint pulls the stable opening of a conversation (first
// system prompt and first user message) for heuristic session grouping of
// stateless clients that resend full history on every request.
func extractSessionFingerprint(protocol string, jsonBody map[string]any) string {
	switch protocol {
	case domain.ProtocolOpenAIChat:
		msgs, _ := jsonBody["messages"].([]any)
		var sys, firstUser string
		for _, item := range msgs {
			mm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			role := strField(mm, "role")
			text := extractOpenAIText(mm["content"])
			if text == "" {
				continue
			}
			if role == "system" || role == "developer" {
				if sys == "" {
					sys = text
				}
				continue
			}
			if role == "user" {
				firstUser = text
				break
			}
		}
		if firstUser == "" && sys == "" {
			return ""
		}
		return sys + "\n\x00\n" + firstUser
	case domain.ProtocolAnthropicMessages:
		msgs, _ := jsonBody["messages"].([]any)
		var sys, firstUser string
		switch s := jsonBody["system"].(type) {
		case string:
			sys = s
		case []any:
			var sb strings.Builder
			for _, blk := range s {
				if bm, ok := blk.(map[string]any); ok {
					sb.WriteString(strField(bm, "text"))
				}
			}
			sys = sb.String()
		}
		for _, item := range msgs {
			mm, ok := item.(map[string]any)
			if !ok || strField(mm, "role") != "user" {
				continue
			}
			switch c := mm["content"].(type) {
			case string:
				firstUser = c
			case []any:
				var sb strings.Builder
				for _, blk := range c {
					if bm, ok := blk.(map[string]any); ok && strField(bm, "type") == "text" {
						sb.WriteString(strField(bm, "text"))
					}
				}
				firstUser = sb.String()
			}
			break
		}
		if firstUser == "" && sys == "" {
			return ""
		}
		return sys + "\n\x00\n" + firstUser
	case domain.ProtocolOpenAIResponses:
		sys := strField(jsonBody, "instructions")
		var firstUser string
		switch inp := jsonBody["input"].(type) {
		case string:
			firstUser = inp
		case []any:
			for _, item := range inp {
				im, ok := item.(map[string]any)
				if !ok {
					continue
				}
				role := strField(im, "role")
				if role == "system" || role == "developer" {
					if sys == "" {
						sys = extractOpenAIText(im["content"])
					}
					continue
				}
				if role == "" || role == "user" {
					if t := extractOpenAIText(im["content"]); t != "" {
						firstUser = t
						break
					}
				}
			}
		}
		if firstUser == "" && sys == "" {
			return ""
		}
		return sys + "\n\x00\n" + firstUser
	case domain.ProtocolGeminiNative:
		var sys, firstUser string
		if si, ok := jsonBody["systemInstruction"].(map[string]any); ok {
			sys = extractGeminiPartsText(si["parts"])
		}
		if contents, ok := jsonBody["contents"].([]any); ok {
			for _, item := range contents {
				cm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				role := strField(cm, "role")
				if role == "" || role == "user" {
					if t := extractGeminiPartsText(cm["parts"]); t != "" {
						firstUser = t
						break
					}
				}
			}
		}
		if firstUser == "" && sys == "" {
			return ""
		}
		return sys + "\n\x00\n" + firstUser
	default:
		return ""
	}
}

func extractGeminiPartsText(raw any) string {
	parts, _ := raw.([]any)
	var sb strings.Builder
	for _, p := range parts {
		if pm, ok := p.(map[string]any); ok {
			sb.WriteString(strField(pm, "text"))
		}
	}
	return sb.String()
}

func derivedSessionID(ownerKey string, protocol string, fingerprint string) string {
	sum := sha256.Sum256([]byte(ownerKey + "\n" + protocol + "\n" + fingerprint))
	return "conv_" + hex.EncodeToString(sum[:8])
}

func (h *Handler) resolveSession(
	r *http.Request,
	ingressProtocol string,
	jsonBody map[string]any,
	userID uuid.UUID,
	apiKeyID uuid.UUID,
) requestSession {
	if jsonBody == nil {
		jsonBody = map[string]any{}
	}
	if id, source := explicitSessionFromRequest(r, jsonBody); id != "" {
		return requestSession{ID: id, Source: source}
	}
	if prevID := strings.TrimSpace(strField(jsonBody, "previous_response_id")); prevID != "" {
		if hist, err := h.loadResponseState(r.Context(), prevID, userID); err == nil && hist != nil && hist.SessionID != "" {
			return requestSession{ID: hist.SessionID, Source: SessionSourcePreviousResponse}
		}
	}
	if fp := extractSessionFingerprint(ingressProtocol, jsonBody); fp != "" {
		owner := "playground"
		if apiKeyID != uuid.Nil {
			owner = "key:" + apiKeyID.String()
		}
		return requestSession{
			ID:     derivedSessionID(owner, ingressProtocol, fp),
			Source: SessionSourceDerived,
		}
	}
	return requestSession{ID: "sess_" + strings.ReplaceAll(uuid.NewString(), "-", ""), Source: SessionSourceGenerated}
}

func (s requestSession) normalized() requestSession {
	if s.ID == "" {
		s.ID = "sess_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		s.Source = SessionSourceGenerated
	}
	return s
}
