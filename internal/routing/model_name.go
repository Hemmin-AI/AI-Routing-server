package routing

import (
	"strings"
)

// ParseModelSuffix separates trailing "[1m]" / "[1M]" extended-context modifiers
// used by clients such as Claude Code.
func ParseModelSuffix(raw string) (base string, context1M bool) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > 4 && strings.EqualFold(trimmed[len(trimmed)-4:], "[1m]") {
		return strings.TrimSpace(trimmed[:len(trimmed)-4]), true
	}
	return trimmed, false
}

// MatchModelPattern matches a model name against an alias pattern supporting '*' and '?'.
func MatchModelPattern(pattern, name string) bool {
	pattern = strings.TrimSpace(pattern)
	name = strings.TrimSpace(name)
	if pattern == "" || name == "" {
		return false
	}
	if !strings.ContainsAny(pattern, "*?") {
		return pattern == name
	}
	return wildcardMatch(pattern, name)
}

func wildcardMatch(p, s string) bool {
	pi, si := 0, 0
	starIdx, matchIdx := -1, 0

	for si < len(s) {
		if pi < len(p) && (p[pi] == '?' || p[pi] == s[si]) {
			pi++
			si++
		} else if pi < len(p) && p[pi] == '*' {
			starIdx = pi
			matchIdx = si
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			si = matchIdx
		} else {
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}
