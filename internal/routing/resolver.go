package routing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/google/uuid"
)

type KeyPoolEntry struct {
	ID     string `json:"id,omitempty"`
	Label  string `json:"label,omitempty"`
	APIKey string `json:"api_key"`
}

type DecryptedCredentials struct {
	APIKey      string            `json:"api_key,omitempty"`
	APIKeys     []KeyPoolEntry    `json:"api_keys,omitempty"`
	HeaderName  string            `json:"header_name,omitempty"`
	HeaderValue string            `json:"header_value,omitempty"`
	Extra       map[string]string `json:"extra,omitempty"`

	// OAuth credentials for Codex / ChatGPT subscription providers.
	AccessToken   string `json:"access_token,omitempty"`
	RefreshToken  string `json:"refresh_token,omitempty"`
	IDToken       string `json:"id_token,omitempty"`
	TokenType     string `json:"token_type,omitempty"`
	ExpiresAt     int64  `json:"expires_at,omitempty"` // Unix seconds
	AccountID     string `json:"account_id,omitempty"`
	Email         string `json:"email,omitempty"`
	PlanType      string `json:"plan_type,omitempty"`
	OAuthIssuer   string `json:"oauth_issuer,omitempty"`
	OAuthClientID string `json:"oauth_client_id,omitempty"`
}

// EffectiveAPIKeys returns all configured non-empty API keys in pool order (falling back to single APIKey).
func (c DecryptedCredentials) EffectiveAPIKeys() []string {
	var out []string
	for _, entry := range c.APIKeys {
		if k := strings.TrimSpace(entry.APIKey); k != "" {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		if k := strings.TrimSpace(c.APIKey); k != "" {
			out = append(out, k)
		}
	}
	return out
}

// SummarizeCredentials returns the number of API keys and non-sensitive masked hints for UI display.
func SummarizeCredentials(creds DecryptedCredentials) (int, []string) {
	if len(creds.APIKeys) > 0 {
		hints := make([]string, 0, len(creds.APIKeys))
		count := 0
		for i, e := range creds.APIKeys {
			k := strings.TrimSpace(e.APIKey)
			if k == "" {
				continue
			}
			count++
			prefix := maskKeyPrefix(k)
			label := strings.TrimSpace(e.Label)
			if label == "" {
				label = fmt.Sprintf("Key #%d", i+1)
			}
			hints = append(hints, fmt.Sprintf("%s (%s)", label, prefix))
		}
		if count > 0 {
			return count, hints
		}
	}
	if k := strings.TrimSpace(creds.APIKey); k != "" {
		return 1, []string{maskKeyPrefix(k)}
	}
	if strings.TrimSpace(creds.HeaderValue) != "" {
		return 1, []string{strings.TrimSpace(creds.HeaderName)}
	}
	return 0, nil
}

func maskKeyPrefix(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) <= 8 {
		if len(raw) <= 3 {
			return "***"
		}
		return raw[:3] + "…"
	}
	return raw[:8] + "…"
}

type ResolvedTarget struct {
	VirtualModel     domain.VirtualModel
	UpstreamModel    domain.UpstreamModel
	ProviderInstance domain.ProviderInstance
	Credentials      DecryptedCredentials
	KeyPool          []string
	Context1M        bool
	IsBYOK           bool
	BYOKKeyID        *uuid.UUID
}

type Resolver struct {
	providers  *repository.ProviderRepo
	cipher     storage.KeyCipher
	byok       *repository.BYOKRepo
	settings   *repository.SettingsRepo
	rrMu       sync.Mutex
	rrCounters map[string]uint64
}

func NewResolver(providers *repository.ProviderRepo, cipher storage.KeyCipher) *Resolver {
	return &Resolver{
		providers:  providers,
		cipher:     cipher,
		rrCounters: map[string]uint64{},
	}
}

func (r *Resolver) WithBYOK(byok *repository.BYOKRepo, settings *repository.SettingsRepo) *Resolver {
	r.byok = byok
	r.settings = settings
	return r
}

func (r *Resolver) nextCounter(key string) uint64 {
	r.rrMu.Lock()
	defer r.rrMu.Unlock()
	if r.rrCounters == nil {
		r.rrCounters = map[string]uint64{}
	}
	v := r.rrCounters[key]
	r.rrCounters[key] = v + 1
	return v
}

func (r *Resolver) rotateKeyPool(providerKey string, keys []string) []string {
	if len(keys) <= 1 {
		return append([]string(nil), keys...)
	}
	start := int(r.nextCounter("keypool:"+providerKey) % uint64(len(keys)))
	rotated := make([]string, 0, len(keys))
	for i := 0; i < len(keys); i++ {
		rotated = append(rotated, keys[(start+i)%len(keys)])
	}
	return rotated
}

func (r *Resolver) ListAllowedModels(ctx context.Context, group domain.PolicyGroup) ([]domain.VirtualModel, error) {
	return r.providers.ListAllowedVirtualModelsForGroup(ctx, group)
}

// ListAllowedModelsForUser returns model names permitted for the user's policy group plus
// the user's own enabled BYOK models (respecting system byok_enabled, self.byok, and optional API key byok_mode).
func (r *Resolver) ListAllowedModelsForUser(ctx context.Context, user domain.User, key *domain.APIKey) ([]string, error) {
	seen := map[string]struct{}{}
	out := []string{}
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || containsWildcard(name) {
			return
		}
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}

	byokMode := domain.BYOKModeAuto
	if key != nil && key.BYOKMode != "" {
		byokMode = key.BYOKMode
	}

	if byokMode != domain.BYOKModeOnly && user.PolicyGroup != nil {
		vms, err := r.providers.ListAllowedVirtualModelsForGroup(ctx, *user.PolicyGroup)
		if err != nil {
			return nil, err
		}
		for _, vm := range vms {
			add(vm.Name)
		}
	}

	if byokMode != domain.BYOKModeSharedOnly && r.canUseBYOK(ctx, user) {
		bkeys, err := r.byok.ListByUser(ctx, user.ID)
		if err == nil {
			for _, bk := range bkeys {
				if !bk.Enabled {
					continue
				}
				for _, m := range bk.AllowedModels {
					add(m)
				}
			}
		}
	}
	return out, nil
}

// ModelReasoningCapabilities describes the reasoning effort options exposed by
// a virtual model across its enabled routing targets.
type ModelReasoningCapabilities struct {
	SupportedReasoningEfforts []string
	DefaultReasoningEffort    string
}

// ReasoningCapabilitiesByModel computes the union of supported reasoning effort
// levels for each requested virtual model name. Unknown names or models without
// declared reasoning capabilities are omitted from the result.
func (r *Resolver) ReasoningCapabilitiesByModel(ctx context.Context, names []string) map[string]ModelReasoningCapabilities {
	out := map[string]ModelReasoningCapabilities{}
	if len(names) == 0 {
		return out
	}
	allowed := make(map[string]struct{}, len(names))
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			allowed[name] = struct{}{}
		}
	}
	vms, err := r.providers.ListVirtualModels(ctx)
	if err != nil {
		return out
	}
	filtered := make([]domain.VirtualModel, 0, len(vms))
	for _, vm := range vms {
		if _, ok := allowed[vm.Name]; ok {
			filtered = append(filtered, vm)
		}
	}
	return r.capabilitiesForVirtualModels(ctx, filtered)
}

// ReasoningCapabilitiesForGroup returns reasoning capabilities only for virtual
// models the supplied policy group is allowed to use.
func (r *Resolver) ReasoningCapabilitiesForGroup(ctx context.Context, group domain.PolicyGroup) map[string]ModelReasoningCapabilities {
	vms, err := r.providers.ListAllowedVirtualModelsForGroup(ctx, group)
	if err != nil {
		return map[string]ModelReasoningCapabilities{}
	}
	return r.capabilitiesForVirtualModels(ctx, vms)
}

func (r *Resolver) capabilitiesForVirtualModels(ctx context.Context, vms []domain.VirtualModel) map[string]ModelReasoningCapabilities {
	out := map[string]ModelReasoningCapabilities{}
	if len(vms) == 0 {
		return out
	}
	upstreams, err := r.providers.ListUpstreamModels(ctx)
	if err != nil {
		return out
	}
	providers, err := r.providers.ListProviders(ctx)
	if err != nil {
		return out
	}
	upstreamByID := make(map[uuid.UUID]domain.UpstreamModel, len(upstreams))
	for _, u := range upstreams {
		upstreamByID[u.ID] = u
	}
	providerByID := make(map[uuid.UUID]domain.ProviderInstance, len(providers))
	for _, pi := range providers {
		providerByID[pi.ID] = pi
	}
	for _, vm := range vms {
		if !vm.Enabled {
			continue
		}
		seen := map[string]struct{}{}
		efforts := []string{}
		defaultEffort := ""
		for _, target := range vm.Targets {
			if !target.Enabled {
				continue
			}
			up, ok := upstreamByID[target.UpstreamModelID]
			if !ok || !up.Enabled {
				continue
			}
			pi, ok := providerByID[up.ProviderInstanceID]
			if !ok || !pi.Enabled {
				continue
			}
			for _, raw := range up.SupportedReasoningEfforts {
				e := strings.ToLower(strings.TrimSpace(raw))
				if e == "" {
					continue
				}
				if _, dup := seen[e]; dup {
					continue
				}
				seen[e] = struct{}{}
				efforts = append(efforts, e)
			}
			if defaultEffort == "" {
				if def := strings.ToLower(strings.TrimSpace(up.DefaultReasoningEffort)); def != "" {
					defaultEffort = def
				}
			}
		}
		if len(efforts) == 0 {
			continue
		}
		efforts = domain.SortReasoningEfforts(efforts)
		if defaultEffort != "" && !slices.Contains(efforts, defaultEffort) {
			defaultEffort = ""
		}
		out[vm.Name] = ModelReasoningCapabilities{
			SupportedReasoningEfforts: efforts,
			DefaultReasoningEffort:    defaultEffort,
		}
	}
	return out
}

func (r *Resolver) canUseBYOK(ctx context.Context, user domain.User) bool {
	if r.byok == nil || user.PolicyGroup == nil {
		return false
	}
	if !domain.HasPermission(user.PolicyGroup.Permissions, domain.PermSelfBYOK) {
		return false
	}
	if r.settings != nil {
		cfg, err := r.settings.GetTyped(ctx)
		if err != nil || !cfg.BYOKEnabled {
			return false
		}
	}
	return true
}

// Resolve translates a client-requested model string (with optional "[1m]" suffix or glob alias)
// into the highest-priority enabled shared upstream model target allowed for the user's policy group.
func (r *Resolver) Resolve(ctx context.Context, group domain.PolicyGroup, requestedModel string) (ResolvedTarget, error) {
	candidates, err := r.ResolveSharedCandidates(ctx, group, requestedModel)
	if err != nil {
		return ResolvedTarget{}, err
	}
	return candidates[0], nil
}

// ResolveCandidates returns the ordered list of execution candidates (combining user BYOK keys
// and shared virtual model targets with weighted load-balancing and priority-ordered Fallback).
func (r *Resolver) ResolveCandidates(
	ctx context.Context,
	user domain.User,
	key domain.APIKey,
	requestedModel string,
) ([]ResolvedTarget, error) {
	if user.PolicyGroup == nil {
		return nil, domain.ErrModelNotAllowed
	}
	byokMode := key.BYOKMode
	if byokMode == "" {
		byokMode = domain.BYOKModeAuto
	}

	var preferBYOK, fallbackBYOK []ResolvedTarget
	if byokMode != domain.BYOKModeSharedOnly && r.canUseBYOK(ctx, user) {
		pList, fList, err := r.resolveBYOKCandidates(ctx, user.ID, requestedModel)
		if err == nil {
			preferBYOK = pList
			fallbackBYOK = fList
		}
	}

	if byokMode == domain.BYOKModeOnly {
		all := append(preferBYOK, fallbackBYOK...)
		if len(all) == 0 {
			if !r.canUseBYOK(ctx, user) {
				return nil, domain.ErrBYOKDisabled
			}
			return nil, domain.ErrModelNotFound
		}
		return all, nil
	}

	shared, sharedErr := r.ResolveSharedCandidates(ctx, *user.PolicyGroup, requestedModel)
	if byokMode == domain.BYOKModeSharedOnly {
		if sharedErr != nil {
			return nil, sharedErr
		}
		return shared, nil
	}

	// Auto mode: prefer_byok=true first -> shared virtual model targets -> prefer_byok=false BYOK
	combined := make([]ResolvedTarget, 0, len(preferBYOK)+len(shared)+len(fallbackBYOK))
	combined = append(combined, preferBYOK...)
	combined = append(combined, shared...)
	combined = append(combined, fallbackBYOK...)
	if len(combined) == 0 {
		if sharedErr != nil {
			return nil, sharedErr
		}
		return nil, domain.ErrModelNotFound
	}
	return combined, nil
}

// ResolveSharedCandidates returns all enabled shared upstream targets for a virtual model,
// ordered by priority ascending with weighted round-robin ordering within equal priority tiers.
func (r *Resolver) ResolveSharedCandidates(ctx context.Context, group domain.PolicyGroup, requestedModel string) ([]ResolvedTarget, error) {
	allVMs, err := r.providers.ListVirtualModels(ctx)
	if err != nil {
		return nil, err
	}

	vm, context1M, ok := findVirtualModelForRequest(allVMs, requestedModel)
	if !ok {
		return nil, domain.ErrModelNotFound
	}

	if !group.AllowAllModels && !slices.Contains(group.AllowedModelIDs, vm.ID) {
		return nil, domain.ErrModelNotAllowed
	}

	if len(vm.Targets) == 0 {
		return nil, domain.ErrNoHealthyTarget
	}

	// Resolve only usable targets BEFORE weighted ordering so disabled or
	// misconfigured targets never distort the weights of remaining candidates.
	availableTargets := make([]domain.VirtualModelTarget, 0, len(vm.Targets))
	resolvedByTarget := make(map[string]ResolvedTarget, len(vm.Targets))
	targetKey := func(t domain.VirtualModelTarget) string {
		return t.ID.String() + "|" + t.UpstreamModelID.String() + "|" + fmt.Sprintf("%d|%d", t.Priority, t.Weight)
	}
	for _, t := range vm.Targets {
		if !t.Enabled {
			continue
		}
		um, uerr := r.providers.GetUpstreamModel(ctx, t.UpstreamModelID)
		if uerr != nil || !um.Enabled {
			continue
		}
		pi, perr := r.providers.GetProvider(ctx, um.ProviderInstanceID)
		if perr != nil || !pi.Enabled {
			continue
		}
		creds, derr := r.decryptCredentials(pi.EncryptedCredentials)
		if derr != nil {
			// Isolate a broken secondary candidate instead of failing the whole request.
			log.Printf("routing: skipping provider %s (%s): decrypt credentials: %v", pi.Name, pi.ID, derr)
			continue
		}
		availableTargets = append(availableTargets, t)
		resolvedByTarget[targetKey(t)] = ResolvedTarget{
			VirtualModel:     vm,
			UpstreamModel:    um,
			ProviderInstance: pi,
			Credentials:      creds,
			KeyPool:          r.rotateKeyPool(pi.ID.String(), creds.EffectiveAPIKeys()),
			Context1M:        context1M,
			IsBYOK:           false,
		}
	}
	if len(availableTargets) == 0 {
		return nil, domain.ErrNoHealthyTarget
	}
	orderedTargets := r.orderTargetsByPriorityAndWeight(vm.ID.String(), availableTargets)
	candidates := make([]ResolvedTarget, 0, len(orderedTargets))
	for _, t := range orderedTargets {
		if cand, ok := resolvedByTarget[targetKey(t)]; ok {
			candidates = append(candidates, cand)
		}
	}
	if len(candidates) == 0 {
		return nil, domain.ErrNoHealthyTarget
	}
	return candidates, nil
}

func (r *Resolver) resolveBYOKCandidates(ctx context.Context, userID uuid.UUID, requestedModel string) (prefer []ResolvedTarget, fallback []ResolvedTarget, err error) {
	keys, err := r.byok.ListByUser(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	base, has1M := ParseModelSuffix(requestedModel)
	for _, bk := range keys {
		if !bk.Enabled {
			continue
		}
		matched, use1M := matchBYOKModels(bk.AllowedModels, requestedModel, base, has1M)
		if !matched {
			continue
		}
		creds, derr := r.decryptCredentials(bk.EncryptedCredentials)
		if derr != nil {
			continue
		}
		upstreamCode := requestedModel
		if use1M {
			upstreamCode = base
		}
		bkID := bk.ID
		cand := ResolvedTarget{
			VirtualModel: domain.VirtualModel{
				Name:                     requestedModel,
				UnsupportedFeaturePolicy: domain.UnsupportedPolicyError,
				Enabled:                  true,
			},
			UpstreamModel: domain.UpstreamModel{
				ProviderInstanceID: bk.ID,
				ProviderName:       "BYOK:" + bk.Name,
				AdapterType:        bk.AdapterType,
				UpstreamModelID:    upstreamCode,
				DisplayName:        upstreamCode,
				PricingVersion:     1,
				Enabled:            true,
			},
			ProviderInstance: domain.ProviderInstance{
				ID:          bk.ID,
				Name:        "BYOK:" + bk.Name,
				AdapterType: bk.AdapterType,
				BaseURL:     bk.BaseURL,
				AuthType:    bk.AuthType,
				Enabled:     true,
			},
			Credentials: creds,
			KeyPool:     r.rotateKeyPool("byok:"+bk.ID.String(), creds.EffectiveAPIKeys()),
			Context1M:   use1M,
			IsBYOK:      true,
			BYOKKeyID:   &bkID,
		}
		if bk.PreferBYOK {
			prefer = append(prefer, cand)
		} else {
			fallback = append(fallback, cand)
		}
	}
	return prefer, fallback, nil
}

func matchBYOKModels(allowed []string, requested, base string, has1M bool) (matched bool, context1M bool) {
	// Explicit full-name mapping always wins over suffix stripping.
	for _, m := range allowed {
		m = strings.TrimSpace(m)
		if m != "" && !containsWildcard(m) && m == requested {
			return true, false
		}
	}
	if has1M {
		// Strip the [1m] suffix before evaluating base-name or wildcard mappings
		// so patterns like claude-* keep the 1M extended-context header enabled.
		for _, m := range allowed {
			m = strings.TrimSpace(m)
			if m != "" && !containsWildcard(m) && m == base {
				return true, true
			}
		}
		for _, m := range allowed {
			m = strings.TrimSpace(m)
			if m != "" && containsWildcard(m) && MatchModelPattern(m, base) {
				return true, true
			}
		}
		return false, false
	}
	for _, m := range allowed {
		m = strings.TrimSpace(m)
		if m != "" && containsWildcard(m) && MatchModelPattern(m, requested) {
			return true, false
		}
	}
	return false, false
}

func (r *Resolver) orderTargetsByPriorityAndWeight(vmKey string, raw []domain.VirtualModelTarget) []domain.VirtualModelTarget {
	targets := append([]domain.VirtualModelTarget(nil), raw...)
	sort.SliceStable(targets, func(i, j int) bool {
		return targets[i].Priority < targets[j].Priority
	})

	out := make([]domain.VirtualModelTarget, 0, len(targets))
	for i := 0; i < len(targets); {
		j := i + 1
		for j < len(targets) && targets[j].Priority == targets[i].Priority {
			j++
		}
		tier := targets[i:j]
		if len(tier) == 1 {
			out = append(out, tier[0])
		} else {
			totalWeight := 0
			for _, t := range tier {
				w := t.Weight
				if w <= 0 {
					w = 1
				}
				totalWeight += w
			}
			slot := int(r.nextCounter(fmt.Sprintf("vm:%s:prio:%d", vmKey, tier[0].Priority)) % uint64(totalWeight))
			primaryIdx := 0
			acc := 0
			for idx, t := range tier {
				w := t.Weight
				if w <= 0 {
					w = 1
				}
				acc += w
				if slot < acc {
					primaryIdx = idx
					break
				}
			}
			for k := 0; k < len(tier); k++ {
				out = append(out, tier[(primaryIdx+k)%len(tier)])
			}
		}
		i = j
	}
	return out
}

func (r *Resolver) decryptCredentials(encrypted string) (DecryptedCredentials, error) {
	var creds DecryptedCredentials
	if encrypted == "" {
		return creds, nil
	}
	if r.cipher == nil {
		return creds, errors.New("cipher not configured")
	}
	raw, err := r.cipher.Decrypt(encrypted)
	if err != nil {
		return creds, err
	}
	if err := json.Unmarshal(raw, &creds); err != nil {
		return creds, err
	}
	return creds, nil
}

func findVirtualModelExplicit(vms []domain.VirtualModel, candidate string) (domain.VirtualModel, bool) {
	for _, vm := range vms {
		if !vm.Enabled {
			continue
		}
		if vm.Name == candidate {
			return vm, true
		}
		for _, alias := range vm.Aliases {
			if !containsWildcard(alias) && alias == candidate {
				return vm, true
			}
		}
	}
	return domain.VirtualModel{}, false
}

// findVirtualModelForRequest prefers an explicit full-name mapping, then strips
// a trailing [1m] modifier and evaluates base-name/alias/wildcard mappings.
func findVirtualModelForRequest(vms []domain.VirtualModel, requestedModel string) (domain.VirtualModel, bool, bool) {
	if vm, ok := findVirtualModelExplicit(vms, requestedModel); ok {
		return vm, false, true
	}
	base, has1M := ParseModelSuffix(requestedModel)
	if has1M {
		if vm, ok := findVirtualModel(vms, base); ok {
			return vm, true, true
		}
		return domain.VirtualModel{}, false, false
	}
	if vm, ok := findVirtualModel(vms, requestedModel); ok {
		return vm, false, true
	}
	return domain.VirtualModel{}, false, false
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
