package logging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

type compiledRule struct {
	name        string
	re          *regexp.Regexp
	replacement string
}

// Masker redacts sensitive data from stored conversation bodies.
// Uses Go's RE2 regexp engine so custom rules are guaranteed linear-time and immune to ReDoS.
type Masker struct {
	rules []compiledRule
}

type presetDef struct {
	key         string
	name        string
	pattern     string
	replacement string
}

var builtInPresets = []presetDef{
	{
		key:         "llm_api_keys",
		name:        "LLM API Keys (OpenAI/Anthropic/Gemini/Router/HF)",
		pattern:     `\b(?:sk-ant-[A-Za-z0-9_-]{16,}|sk-air-[A-Za-z0-9_-]{16,}|sk-or-v1-[A-Za-z0-9_-]{16,}|sk-(?:proj-|svcacct-)?[A-Za-z0-9_-]{20,}|AIza[0-9A-Za-z_-]{35}|hf_[A-Za-z0-9]{20,})\b`,
		replacement: "[REDACTED_API_KEY]",
	},
	{
		key:         "cloud_keys",
		name:        "Cloud & VCS Secrets (AWS/GitHub/Slack/PEM)",
		pattern:     `(?:-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----|\bAKIA[0-9A-Z]{16}\b|\bgh[pousr]_[A-Za-z0-9_]{20,}\b|\bgithub_pat_[A-Za-z0-9_]{20,}\b|\bxox[baprs]-[A-Za-z0-9-]{10,}\b)`,
		replacement: "[REDACTED_CLOUD_SECRET]",
	},
	{
		key:         "bearer_jwt",
		name:        "Bearer Tokens & JWTs",
		pattern:     `(?:\bBearer\s+[A-Za-z0-9._~+/-]{12,}=*|\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b)`,
		replacement: "[REDACTED_TOKEN]",
	},
	{
		key:         "password_assignment",
		name:        "Password / Secret Assignments",
		pattern:     `(?i)\b(password|passwd|pwd|client_secret|api_secret|db_password)\b(\s*[:=]\s*["']?)([^\s"',;]{4,})(["']?)`,
		replacement: "${1}${2}[REDACTED_SECRET]${4}",
	},
	{
		key:         "email",
		name:        "Email Addresses",
		pattern:     `\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`,
		replacement: "[REDACTED_EMAIL]",
	},
	{
		key:         "phone",
		name:        "Phone Numbers",
		pattern:     `(?:\+?\d{1,3}[-.\s]?)?(?:01[016789]|02|0[3-9]\d)[-.\s]?\d{3,4}[-.\s]?\d{4}\b`,
		replacement: "[REDACTED_PHONE]",
	},
}

func presetActive(p domain.MaskingPresets, key string) bool {
	switch key {
	case "llm_api_keys":
		return p.LLMAPIKeys
	case "cloud_keys":
		return p.CloudKeys
	case "bearer_jwt":
		return p.BearerJWT
	case "password_assignment":
		return p.PasswordAssignment
	case "email":
		return p.Email
	case "phone":
		return p.Phone
	default:
		return false
	}
}

// ValidateCustomRules ensures every custom rule has a valid RE2 regular expression.
func ValidateCustomRules(rules []domain.MaskingRule) error {
	for i, r := range rules {
		if strings.TrimSpace(r.Pattern) == "" {
			return fmt.Errorf("%w: custom rule #%d pattern cannot be empty", domain.ErrValidation, i+1)
		}
		if _, err := regexp.Compile(r.Pattern); err != nil {
			return fmt.Errorf("%w: invalid regex in rule %q: %v", domain.ErrValidation, r.Name, err)
		}
	}
	return nil
}

// NewMasker compiles enabled presets and custom rules into a reusable Masker.
func NewMasker(presets domain.MaskingPresets, customRules []domain.MaskingRule) (*Masker, error) {
	var compiled []compiledRule
	for _, p := range builtInPresets {
		if !presetActive(presets, p.key) {
			continue
		}
		re, err := regexp.Compile(p.pattern)
		if err != nil {
			return nil, fmt.Errorf("compile built-in preset %s: %w", p.key, err)
		}
		compiled = append(compiled, compiledRule{
			name:        p.key,
			re:          re,
			replacement: p.replacement,
		})
	}
	for _, r := range customRules {
		if !r.Enabled || strings.TrimSpace(r.Pattern) == "" {
			continue
		}
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid custom rule %q: %v", domain.ErrValidation, r.Name, err)
		}
		rep := r.Replacement
		if rep == "" {
			rep = "[REDACTED]"
		}
		name := strings.TrimSpace(r.Name)
		if name == "" {
			name = "custom"
		}
		compiled = append(compiled, compiledRule{
			name:        name,
			re:          re,
			replacement: rep,
		})
	}
	return &Masker{rules: compiled}, nil
}

// MaskText runs all compiled rules on input text and returns the masked text, total match count, and matched rule names.
func (m *Masker) MaskText(input string) (string, int, []string) {
	if m == nil || len(m.rules) == 0 || input == "" {
		return input, 0, []string{}
	}
	out := input
	totalMatches := 0
	matchedSet := map[string]struct{}{}
	matchedList := []string{}
	for _, rule := range m.rules {
		matches := rule.re.FindAllStringIndex(out, -1)
		if len(matches) == 0 {
			continue
		}
		totalMatches += len(matches)
		if _, seen := matchedSet[rule.name]; !seen {
			matchedSet[rule.name] = struct{}{}
			matchedList = append(matchedList, rule.name)
		}
		out = rule.re.ReplaceAllString(out, rule.replacement)
	}
	return out, totalMatches, matchedList
}

// MaskJSONString safely masks string values inside a JSON payload without breaking JSON syntax.
// If raw is not valid JSON, falls back to direct text masking.
func (m *Masker) MaskJSONString(raw string) (string, bool) {
	if m == nil || len(m.rules) == 0 || strings.TrimSpace(raw) == "" {
		return raw, false
	}
	var parsed any
	dec := json.NewDecoder(bytes.NewBufferString(raw))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		masked, count, _ := m.MaskText(raw)
		return masked, count > 0
	}
	changed := false
	maskedVal := m.maskAny(parsed, &changed)
	if !changed {
		return raw, false
	}
	b, err := json.Marshal(maskedVal)
	if err != nil {
		masked, count, _ := m.MaskText(raw)
		return masked, count > 0
	}
	return string(b), true
}

func (m *Masker) maskAny(v any, changed *bool) any {
	switch x := v.(type) {
	case string:
		out, count, _ := m.MaskText(x)
		if count > 0 {
			*changed = true
		}
		return out
	case []any:
		for i := range x {
			x[i] = m.maskAny(x[i], changed)
		}
		return x
	case map[string]any:
		for k, val := range x {
			x[k] = m.maskAny(val, changed)
		}
		return x
	default:
		return v
	}
}
