package routing

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/db"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/google/uuid"
)

func TestParseModelSuffixAndWildcard(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		want1M bool
	}{
		{"claude-sonnet-4-5[1m]", "claude-sonnet-4-5", true},
		{"claude-sonnet-4-5[1M]", "claude-sonnet-4-5", true},
		{"gpt-5", "gpt-5", false},
		{"[1m]", "[1m]", false},
	}
	for _, tc := range cases {
		base, has1M := ParseModelSuffix(tc.in)
		if base != tc.want || has1M != tc.want1M {
			t.Fatalf("ParseModelSuffix(%q) = (%q, %v), want (%q, %v)", tc.in, base, has1M, tc.want, tc.want1M)
		}
	}

	if !MatchModelPattern("claude-*-haiku*", "claude-3-5-haiku-20241022") {
		t.Fatal("expected wildcard match")
	}
	if MatchModelPattern("claude-*-haiku*", "gpt-5-mini") {
		t.Fatal("expected non-match")
	}
}

func TestResolverSuffixAliasesAndPermissions(t *testing.T) {
	ctx := context.Background()
	pool, err := db.OpenIsolatedTestDB(ctx)
	if errors.Is(err, db.ErrTestDatabaseNotConfigured) {
		t.Skip("TEST_DATABASE_URL is not set; skipping isolated database test")
	}
	if err != nil {
		t.Fatalf("OpenIsolatedTestDB error: %v", err)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate error: %v", err)
	}
	// Clean routing tables for isolated test run
	if err := db.ResetTestDatabase(ctx, pool, "TRUNCATE virtual_models, upstream_models, provider_instances RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("reset routing tables: %v", err)
	}

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	cipher, err := crypto.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher error: %v", err)
	}
	credsJSON, _ := json.Marshal(DecryptedCredentials{APIKey: "sk-ant-real-secret"})
	encCreds, err := cipher.Encrypt(credsJSON)
	if err != nil {
		t.Fatalf("Encrypt error: %v", err)
	}

	provRepo := repository.NewProviderRepo(pool)
	pi, err := provRepo.CreateProvider(ctx, domain.ProviderInstance{
		Name:                 "anthropic-official",
		AdapterType:          domain.ProtocolAnthropicMessages,
		BaseURL:              "https://api.anthropic.com",
		AuthType:             domain.AuthTypeAPIKey,
		EncryptedCredentials: encCreds,
		Enabled:              true,
	})
	if err != nil {
		t.Fatalf("CreateProvider error: %v", err)
	}

	um1, err := provRepo.CreateUpstreamModel(ctx, domain.UpstreamModel{
		ProviderInstanceID: pi.ID,
		UpstreamModelID:    "claude-sonnet-4-5",
		DisplayName:        "Claude Sonnet 4.5",
		Enabled:            true,
	})
	if err != nil {
		t.Fatalf("CreateUpstreamModel 1 error: %v", err)
	}
	um2, err := provRepo.CreateUpstreamModel(ctx, domain.UpstreamModel{
		ProviderInstanceID: pi.ID,
		UpstreamModelID:    "claude-haiku-4-5",
		DisplayName:        "Claude Haiku 4.5",
		Enabled:            true,
	})
	if err != nil {
		t.Fatalf("CreateUpstreamModel 2 error: %v", err)
	}

	vmMain, err := provRepo.CreateVirtualModel(ctx, domain.VirtualModel{
		Name:    "claude-sonnet",
		Aliases: []string{"sonnet"},
		Enabled: true,
		Targets: []domain.VirtualModelTarget{{UpstreamModelID: um1.ID, Priority: 1, Weight: 100, Enabled: true}},
	})
	if err != nil {
		t.Fatalf("CreateVirtualModel main error: %v", err)
	}

	// Explicit [1m] virtual model should override automatic suffix stripping.
	vmExplicit1M, err := provRepo.CreateVirtualModel(ctx, domain.VirtualModel{
		Name:    "special[1m]",
		Enabled: true,
		Targets: []domain.VirtualModelTarget{{UpstreamModelID: um2.ID, Priority: 1, Weight: 100, Enabled: true}},
	})
	if err != nil {
		t.Fatalf("CreateVirtualModel special error: %v", err)
	}

	// Glob alias model
	_, err = provRepo.CreateVirtualModel(ctx, domain.VirtualModel{
		Name:    "haiku-pool",
		Aliases: []string{"claude-*-haiku*"},
		Enabled: true,
		Targets: []domain.VirtualModelTarget{{UpstreamModelID: um2.ID, Priority: 1, Weight: 100, Enabled: true}},
	})
	if err != nil {
		t.Fatalf("CreateVirtualModel haiku error: %v", err)
	}

	resolver := NewResolver(provRepo, cipher)
	allowAllGroup := domain.PolicyGroup{AllowAllModels: true}

	// 1. Base model with [1m] suffix -> Context1M=true, resolves to um1
	res, err := resolver.Resolve(ctx, allowAllGroup, "claude-sonnet[1m]")
	if err != nil {
		t.Fatalf("Resolve [1m] error: %v", err)
	}
	if !res.Context1M || res.UpstreamModel.UpstreamModelID != "claude-sonnet-4-5" || res.Credentials.APIKey != "sk-ant-real-secret" {
		t.Fatalf("unexpected resolved target: %+v", res)
	}

	// 2. Alias with [1M] suffix -> Context1M=true
	res, err = resolver.Resolve(ctx, allowAllGroup, "sonnet[1M]")
	if err != nil {
		t.Fatalf("Resolve alias [1M] error: %v", err)
	}
	if !res.Context1M || res.VirtualModel.ID != vmMain.ID {
		t.Fatalf("unexpected alias [1M] result: %+v", res)
	}

	// 3. Explicit [1m] registration takes precedence -> Context1M=false, maps to special[1m]
	res, err = resolver.Resolve(ctx, allowAllGroup, "special[1m]")
	if err != nil {
		t.Fatalf("Resolve explicit [1m] error: %v", err)
	}
	if res.Context1M || res.VirtualModel.ID != vmExplicit1M.ID {
		t.Fatalf("expected explicit [1m] model precedence, got context1M=%v vm=%s", res.Context1M, res.VirtualModel.Name)
	}

	// 4. Glob alias match
	res, err = resolver.Resolve(ctx, allowAllGroup, "claude-3-5-haiku-20241022")
	if err != nil {
		t.Fatalf("Resolve glob error: %v", err)
	}
	if res.UpstreamModel.UpstreamModelID != "claude-haiku-4-5" {
		t.Fatalf("unexpected glob target: %s", res.UpstreamModel.UpstreamModelID)
	}

	// 5. Restricted group rejects disallowed model
	restrictedGroup := domain.PolicyGroup{
		AllowAllModels:  false,
		AllowedModelIDs: []uuid.UUID{vmExplicit1M.ID},
	}
	if _, err := resolver.Resolve(ctx, restrictedGroup, "claude-sonnet[1m]"); err != domain.ErrModelNotAllowed {
		t.Fatalf("expected ErrModelNotAllowed, got %v", err)
	}
}
