package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
)

type DecryptedCredentials struct {
	APIKey      string            `json:"api_key"`
	HeaderName  string            `json:"header_name"`
	HeaderValue string            `json:"header_value"`
	Extra       map[string]string `json:"extra,omitempty"`
}

type ResolvedTarget struct {
	VirtualModel     domain.VirtualModel
	UpstreamModel    domain.UpstreamModel
	ProviderInstance domain.ProviderInstance
	Credentials      DecryptedCredentials
	Context1M        bool
}

type Resolver struct {
	providers *repository.ProviderRepo
	cipher    storage.KeyCipher
}

func NewResolver(providers *repository.ProviderRepo, cipher storage.KeyCipher) *Resolver {
	return &Resolver{providers: providers, cipher: cipher}
}

func (r *Resolver) ListAllowedModels(ctx context.Context, group domain.PolicyGroup) ([]domain.VirtualModel, error) {
	return r.providers.ListAllowedVirtualModelsForGroup(ctx, group)
}

// Resolve translates a client-requested model string (with optional "[1m]" suffix or glob alias)
// into the highest-priority enabled upstream model target allowed for the user's policy group.
func (r *Resolver) Resolve(ctx context.Context, group domain.PolicyGroup, requestedModel string) (ResolvedTarget, error) {
	allVMs, err := r.providers.ListVirtualModels(ctx)
	if err != nil {
		return ResolvedTarget{}, err
	}

	// 1. Explicit match (exact name or alias/glob) using full requestedModel takes highest precedence.
	vm, ok := findVirtualModel(allVMs, requestedModel)
	context1M := false
	if !ok {
		// 2. Strip "[1m]" / "[1M]" modifier and retry matching base model name.
		base, has1M := ParseModelSuffix(requestedModel)
		if has1M {
			vm, ok = findVirtualModel(allVMs, base)
			if ok {
				context1M = true
			}
		}
	}
	if !ok {
		return ResolvedTarget{}, domain.ErrModelNotFound
	}

	if !group.AllowAllModels && !slices.Contains(group.AllowedModelIDs, vm.ID) {
		return ResolvedTarget{}, domain.ErrModelNotAllowed
	}

	if len(vm.Targets) == 0 {
		return ResolvedTarget{}, domain.ErrNoHealthyTarget
	}

	targets := append([]domain.VirtualModelTarget(nil), vm.Targets...)
	sort.SliceStable(targets, func(i, j int) bool {
		return targets[i].Priority < targets[j].Priority
	})

	for _, t := range targets {
		if !t.Enabled {
			continue
		}
		um, err := r.providers.GetUpstreamModel(ctx, t.UpstreamModelID)
		if err != nil || !um.Enabled {
			continue
		}
		pi, err := r.providers.GetProvider(ctx, um.ProviderInstanceID)
		if err != nil || !pi.Enabled {
			continue
		}
		creds, err := r.decryptCredentials(pi)
		if err != nil {
			return ResolvedTarget{}, fmt.Errorf("decrypt credentials for provider %s: %w", pi.Name, err)
		}
		return ResolvedTarget{
			VirtualModel:     vm,
			UpstreamModel:    um,
			ProviderInstance: pi,
			Credentials:      creds,
			Context1M:        context1M,
		}, nil
	}

	return ResolvedTarget{}, domain.ErrNoHealthyTarget
}

func (r *Resolver) decryptCredentials(pi domain.ProviderInstance) (DecryptedCredentials, error) {
	var creds DecryptedCredentials
	if pi.EncryptedCredentials == "" {
		return creds, nil
	}
	raw, err := r.cipher.Decrypt(pi.EncryptedCredentials)
	if err != nil {
		return creds, err
	}
	if err := json.Unmarshal(raw, &creds); err != nil {
		return creds, err
	}
	return creds, nil
}

func findVirtualModel(vms []domain.VirtualModel, candidate string) (domain.VirtualModel, bool) {
	// Pass 1: exact name match
	for _, vm := range vms {
		if !vm.Enabled {
			continue
		}
		if vm.Name == candidate {
			return vm, true
		}
	}
	// Pass 2: exact alias match
	for _, vm := range vms {
		if !vm.Enabled {
			continue
		}
		for _, alias := range vm.Aliases {
			if !containsWildcard(alias) && alias == candidate {
				return vm, true
			}
		}
	}
	// Pass 3: glob alias match
	for _, vm := range vms {
		if !vm.Enabled {
			continue
		}
		for _, alias := range vm.Aliases {
			if containsWildcard(alias) && MatchModelPattern(alias, candidate) {
				return vm, true
			}
		}
	}
	return domain.VirtualModel{}, false
}

func containsWildcard(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '*' || s[i] == '?' {
			return true
		}
	}
	return false
}
