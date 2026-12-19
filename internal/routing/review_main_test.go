package routing

import (
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

func TestReviewOneMSuffixAfterExplicitMapping(t *testing.T) {
	vms := []domain.VirtualModel{
		{Name: "claude-pool", Aliases: []string{"claude-*"}, Enabled: true},
		{Name: "special[1m]", Enabled: true},
		{Name: "exact-alias", Aliases: []string{"alias-with-1m[1m]"}, Enabled: true},
	}
	vm, ctx1m, ok := findVirtualModelForRequest(vms, "claude-sonnet[1m]")
	if !ok || vm.Name != "claude-pool" || !ctx1m {
		t.Fatalf("wildcard suffix resolution got vm=%+v ctx1m=%v ok=%v", vm, ctx1m, ok)
	}
	vm, ctx1m, ok = findVirtualModelForRequest(vms, "special[1m]")
	if !ok || vm.Name != "special[1m]" || ctx1m {
		t.Fatalf("explicit full mapping precedence got vm=%+v ctx1m=%v ok=%v", vm, ctx1m, ok)
	}
	vm, ctx1m, ok = findVirtualModelForRequest(vms, "alias-with-1m[1m]")
	if !ok || vm.Name != "exact-alias" || ctx1m {
		t.Fatalf("explicit alias mapping precedence got vm=%+v ctx1m=%v ok=%v", vm, ctx1m, ok)
	}
}

func TestReviewBYOKOneMSuffixAfterExplicitMapping(t *testing.T) {
	matched, ctx1m := matchBYOKModels([]string{"claude-*"}, "claude-sonnet[1m]", "claude-sonnet", true)
	if !matched || !ctx1m {
		t.Fatalf("wildcard BYOK should strip suffix and set 1M: matched=%v ctx1m=%v", matched, ctx1m)
	}
	matched, ctx1m = matchBYOKModels([]string{"explicit[1m]", "claude-*"}, "explicit[1m]", "explicit", true)
	if !matched || ctx1m {
		t.Fatalf("explicit full BYOK mapping should win: matched=%v ctx1m=%v", matched, ctx1m)
	}
	matched, ctx1m = matchBYOKModels([]string{"exact[1m]"}, "exact[1m]", "exact", true)
	if !matched || ctx1m {
		t.Fatalf("explicit full BYOK name should win: matched=%v ctx1m=%v", matched, ctx1m)
	}
	matched, ctx1m = matchBYOKModels([]string{"claude-sonnet"}, "claude-sonnet[1m]", "claude-sonnet", true)
	if !matched || !ctx1m {
		t.Fatalf("base BYOK name should set 1M: matched=%v ctx1m=%v", matched, ctx1m)
	}
}
