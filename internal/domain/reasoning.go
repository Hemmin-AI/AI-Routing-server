package domain

import "sort"

var ReasoningEffortRank = map[string]int{
	"none": 0, "minimal": 1, "low": 2, "medium": 3, "high": 4, "xhigh": 5, "max": 6,
}

// SortReasoningEfforts returns a copy sorted in canonical reasoning effort order.
// Unknown effort values are placed after known values in lexical order.
func SortReasoningEfforts(efforts []string) []string {
	out := append([]string(nil), efforts...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, iok := ReasoningEffortRank[out[i]]
		rj, jok := ReasoningEffortRank[out[j]]
		if iok && jok {
			return ri < rj
		}
		if iok != jok {
			return iok
		}
		return out[i] < out[j]
	})
	return out
}
