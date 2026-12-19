package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

func TestValidateReasoningEffortForTarget(t *testing.T) {
	up := domain.UpstreamModel{UpstreamModelID: "m", SupportedReasoningEfforts: []string{"high", "low"}}
	if eff, err := validateReasoningEffortForTarget(" LOW ", up); err != nil || eff != "low" {
		t.Fatalf("normalize failed: eff=%q err=%v", eff, err)
	}
	if _, err := validateReasoningEffortForTarget("medium", up); err == nil || !strings.Contains(err.Error(), "low, high") {
		t.Fatalf("expected unsupported error listing levels, got %v", err)
	}
}

func TestEncodeGeminiExplicitNone(t *testing.T) {
	base := &CanonicalRequest{
		UpstreamModel: "gemini-x",
		Messages:      []CanonicalMessage{{Role: "user", Parts: []CanonicalPart{{Type: "text", Text: "hi"}}}},
	}
	// reasoning_effort=none -> explicit thinkingBudget 0.
	reqNone := *base
	reqNone.Reasoning = &CanonicalReasoning{Effort: "none"}
	b, err := encodeGeminiRequest(&reqNone)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	_ = json.Unmarshal(b, &parsed)
	gc, _ := parsed["generationConfig"].(map[string]any)
	tc, _ := gc["thinkingConfig"].(map[string]any)
	if tc == nil || tc["thinkingBudget"] != float64(0) {
		t.Fatalf("none did not emit thinkingBudget 0: %s", b)
	}
	// Omitted reasoning -> no thinkingConfig.
	b2, _ := encodeGeminiRequest(base)
	if strings.Contains(string(b2), "thinkingConfig") {
		t.Fatalf("omitted reasoning should not set thinkingConfig: %s", b2)
	}
	// Positive budget preserved.
	reqPos := *base
	reqPos.Reasoning = &CanonicalReasoning{BudgetTokens: 2048}
	b3, _ := encodeGeminiRequest(&reqPos)
	var p3 map[string]any
	_ = json.Unmarshal(b3, &p3)
	tc3, _ := p3["generationConfig"].(map[string]any)["thinkingConfig"].(map[string]any)
	if tc3["thinkingBudget"] != float64(2048) {
		t.Fatalf("positive budget wrong: %s", b3)
	}
}

func TestOpenAIChatReasoningFieldVariants(t *testing.T) {
	body := []byte(`{"choices":[{"message":{"content":"answer","reasoning_details":[{"type":"reasoning.text","text":"because"},{"type":"reasoning.encrypted","data":"opaque"}]}}]}`)
	res, err := decodeOpenAIChatResponse(body, "m")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Parts) != 2 || res.Parts[0].Type != "thinking" || res.Parts[0].Thinking != "because" || res.Parts[1].Text != "answer" {
		t.Fatalf("non-stream reasoning_details not decoded: %+v", res.Parts)
	}

	stream := "data: {\"choices\":[{\"delta\":{\"reasoning\":\"step1\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"reasoning_details\":[{\"type\":\"reasoning.text\",\"text\":\"step2\"}]}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"reasoning\":\"dup\",\"reasoning_details\":[{\"type\":\"reasoning.text\",\"text\":\"dup\"}]}}]}\n\n"
	var thinking strings.Builder
	err = streamParseOpenAIChat(strings.NewReader(stream), func(ev CanonicalStreamEvent) error {
		if ev.Type == StreamEventThinkingDelta {
			thinking.WriteString(ev.Text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if thinking.String() != "step1step2dup" {
		t.Fatalf("stream reasoning fields wrong: %q", thinking.String())
	}
}
