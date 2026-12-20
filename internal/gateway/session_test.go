package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

func TestExplicitSessionHeadersAndMetadata(t *testing.T) {
	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	req.Header.Set("X-Session-ID", "my conv/1")
	got := (&Handler{}).resolveSession(req, domain.ProtocolOpenAIChat, map[string]any{}, uuid.New(), uuid.New())
	if got.Source != SessionSourceHeader || got.ID != "my_conv_1" {
		t.Fatalf("unexpected header session: %+v", got)
	}

	body := map[string]any{"metadata": map[string]any{"conversation_id": "conv-abc"}}
	got = (&Handler{}).resolveSession(httptest.NewRequest("POST", "/", nil), domain.ProtocolOpenAIChat, body, uuid.New(), uuid.New())
	if got.Source != SessionSourceMetadata || got.ID != "conv-abc" {
		t.Fatalf("unexpected metadata session: %+v", got)
	}

	body = map[string]any{"prompt_cache_key": "cache-key-1"}
	got = (&Handler{}).resolveSession(httptest.NewRequest("POST", "/", nil), domain.ProtocolOpenAIChat, body, uuid.New(), uuid.New())
	if got.Source != SessionSourcePromptCacheKey || got.ID != "cache-key-1" {
		t.Fatalf("unexpected prompt_cache_key session: %+v", got)
	}
}

func TestDerivedSessionGroupsStatelessConversations(t *testing.T) {
	h := &Handler{}
	userID, keyID := uuid.New(), uuid.New()
	first := map[string]any{
		"model": "m",
		"messages": []any{
			map[string]any{"role": "system", "content": "You are helpful."},
			map[string]any{"role": "user", "content": "Hello"},
		},
	}
	second := map[string]any{
		"model": "m",
		"messages": []any{
			map[string]any{"role": "system", "content": "You are helpful."},
			map[string]any{"role": "user", "content": "Hello"},
			map[string]any{"role": "assistant", "content": "Hi!"},
			map[string]any{"role": "user", "content": "Follow-up"},
		},
	}
	other := map[string]any{
		"model": "m",
		"messages": []any{
			map[string]any{"role": "system", "content": "You are helpful."},
			map[string]any{"role": "user", "content": "Different conversation"},
		},
	}
	s1 := h.resolveSession(httptest.NewRequest("POST", "/", nil), domain.ProtocolOpenAIChat, first, userID, keyID)
	s2 := h.resolveSession(httptest.NewRequest("POST", "/", nil), domain.ProtocolOpenAIChat, second, userID, keyID)
	s3 := h.resolveSession(httptest.NewRequest("POST", "/", nil), domain.ProtocolOpenAIChat, other, userID, keyID)
	if s1.Source != SessionSourceDerived || s1.ID != s2.ID {
		t.Fatalf("expected same derived session, got %+v vs %+v", s1, s2)
	}
	if s1.ID == s3.ID {
		t.Fatalf("expected different derived sessions for different openings")
	}
}

func TestAnthropicSystemArrayFingerprint(t *testing.T) {
	raw := map[string]any{
		"system": []any{map[string]any{"type": "text", "text": "sys"}},
		"messages": []any{
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "hello"}}},
		},
	}
	b, _ := json.Marshal(raw)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	fp := extractSessionFingerprint(domain.ProtocolAnthropicMessages, m)
	if fp == "" {
		t.Fatalf("expected anthropic fingerprint")
	}
}
