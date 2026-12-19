package logging_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/db"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/google/uuid"
)

func boolPtr(v bool) *bool { return &v }

func TestEvaluatePolicyMatrixAndOverrides(t *testing.T) {
	baseCfg := domain.SystemSettings{
		LogForceEnabled:      false,
		LogUserOptInAllowed:  true,
		LogSelfViewAllowed:   true,
		LogSelfDeleteAllowed: true,
		LogSelfUsageAllowed:  true,
		LogRetentionDays:     90,
		MaskingEnabled:       true,
	}

	// Row 1: ① force = true -> always log regardless of ② or ③
	p := logging.Evaluate(baseCfg, domain.PolicyGroup{LogForceOverride: boolPtr(true), LogUserChoiceOverride: boolPtr(false)}, domain.User{DataSharingEnabled: false})
	if !p.ShouldLog || p.Reason != "forced" {
		t.Fatalf("expected forced logging, got %+v", p)
	}

	// Row 2: ① false, ② false -> never log even if ③ is true
	p = logging.Evaluate(baseCfg, domain.PolicyGroup{LogForceOverride: boolPtr(false), LogUserChoiceOverride: boolPtr(false)}, domain.User{DataSharingEnabled: true})
	if p.ShouldLog || p.Reason != "disabled" {
		t.Fatalf("expected disabled logging, got %+v", p)
	}

	// Row 3: ① false, ② true, ③ true -> user_opt_in
	p = logging.Evaluate(baseCfg, domain.PolicyGroup{}, domain.User{DataSharingEnabled: true})
	if !p.ShouldLog || p.Reason != "user_opt_in" {
		t.Fatalf("expected user_opt_in, got %+v", p)
	}

	// Row 4: ① false, ② true, ③ false -> opt_out
	p = logging.Evaluate(baseCfg, domain.PolicyGroup{}, domain.User{DataSharingEnabled: false})
	if p.ShouldLog || p.Reason != "opt_out" {
		t.Fatalf("expected opt_out, got %+v", p)
	}

	// ④ ⑤ ⑥ independent overrides
	p = logging.Evaluate(baseCfg, domain.PolicyGroup{
		LogSelfViewOverride:   boolPtr(false),
		LogSelfDeleteOverride: boolPtr(false),
		LogSelfUsageOverride:  boolPtr(false),
	}, domain.User{DataSharingEnabled: true})
	if !p.ShouldLog || p.SelfViewAllowed || p.SelfDeleteAllowed || p.SelfUsageAllowed {
		t.Fatalf("expected independent 4/5/6 overrides, got %+v", p)
	}
}

func TestMaskerPresetsCustomRulesAndJSONPreservation(t *testing.T) {
	presets := domain.MaskingPresets{
		LLMAPIKeys:         true,
		CloudKeys:          true,
		BearerJWT:          true,
		PasswordAssignment: true,
		Email:              true,
		Phone:              true,
	}
	custom := []domain.MaskingRule{
		{ID: "corp", Name: "corp-token", Pattern: `CORP-[0-9]{6}`, Replacement: "[CORP_SECRET]", Enabled: true},
	}
	if err := logging.ValidateCustomRules(custom); err != nil {
		t.Fatalf("ValidateCustomRules failed: %v", err)
	}
	if err := logging.ValidateCustomRules([]domain.MaskingRule{{Name: "bad", Pattern: "[invalid", Enabled: true}}); err == nil {
		t.Fatal("expected invalid regex error")
	}

	masker, err := logging.NewMasker(presets, custom)
	if err != nil {
		t.Fatalf("NewMasker error: %v", err)
	}

	sampleJSON := `{"messages":[{"role":"user","content":"My keys: sk-proj-abcdefghijklmnopqrstuvwxyz1234, sk-ant-api03-secretvalue1234567890, AKIAIOSFODNN7EXAMPLE, password=\"SuperSecret99!\", CORP-123456, user@company.com, 010-1234-5678"}]}`
	maskedJSON, changed := masker.MaskJSONString(sampleJSON)
	if !changed {
		t.Fatal("expected JSON to be masked")
	}
	var verify map[string]any
	if err := json.Unmarshal([]byte(maskedJSON), &verify); err != nil {
		t.Fatalf("masked output broke JSON syntax: %v\n%s", err, maskedJSON)
	}
	for _, secret := range []string{"sk-proj-abcdefghijklmnopqrstuvwxyz1234", "sk-ant-api03-secretvalue1234567890", "AKIAIOSFODNN7EXAMPLE", "SuperSecret99!", "CORP-123456", "user@company.com", "010-1234-5678"} {
		if strings.Contains(maskedJSON, secret) {
			t.Fatalf("secret %q leaked into masked JSON: %s", secret, maskedJSON)
		}
	}
	if !strings.Contains(maskedJSON, "[REDACTED_API_KEY]") || !strings.Contains(maskedJSON, "[CORP_SECRET]") {
		t.Fatalf("missing expected redaction placeholders: %s", maskedJSON)
	}
}

func TestRecorderEncryptionAndRetentionPreservesUsageMetadata(t *testing.T) {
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
	err = db.ResetTestDatabase(ctx, pool, `
		TRUNCATE users, sessions, api_keys, request_logs, conversation_bodies, response_states, user_legal_consents, billing_reservations RESTART IDENTITY CASCADE;
		UPDATE system_settings SET value_json = '0'::jsonb WHERE key = 'log_retention_days';
	`)
	if err != nil {
		t.Fatalf("reset db: %v", err)
	}

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 51)
	}
	cipher, err := crypto.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}

	store := storage.NewPostgresBodyStore(pool)
	rec := logging.NewRecorder(store, cipher)
	settingsRepo := repository.NewSettingsRepo(pool)
	logRepo := repository.NewLogRepo(pool)
	stateRepo := repository.NewResponseStateRepo(pool)
	userRepo := repository.NewUserRepo(pool)

	user, err := userRepo.CreateUserBootstrap(ctx, "ret@test.local", "Ret", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	cfg, _ := settingsRepo.GetTyped(ctx)
	cfg.MaskingEnabled = true
	cfg.LogRetentionDays = 30

	objKey, masked, _, err := rec.Record(ctx, cfg, domain.StoredConversationPayload{
		RequestID:       "req-1",
		IngressProtocol: domain.ProtocolOpenAIChat,
		RequestedModel:  "gpt-5",
		RequestBody:     `{"prompt":"secret sk-ant-1234567890abcdefghij"}`,
		ResponseBody:    `{"reply":"ok"}`,
	})
	if err != nil {
		t.Fatalf("Record error: %v", err)
	}
	if !masked {
		t.Fatal("expected masked=true")
	}

	// Raw DB payload must be encrypted (not containing plaintext)
	rawEnc, err := store.Get(ctx, objKey)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if strings.Contains(string(rawEnc), "REDACTED") || strings.Contains(string(rawEnc), "reply") {
		t.Fatalf("expected encrypted payload in DB, got plaintext: %s", string(rawEnc))
	}

	loaded, err := rec.Load(ctx, objKey)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if strings.Contains(loaded.RequestBody, "sk-ant-1234567890abcdefghij") || !strings.Contains(loaded.RequestBody, "[REDACTED_API_KEY]") {
		t.Fatalf("unexpected decrypted masked body: %s", loaded.RequestBody)
	}

	// Insert request log with already-expired body_expires_at
	past := time.Now().UTC().Add(-2 * time.Hour)
	logID := uuid.New()
	if err := logRepo.InsertRequestLog(ctx, domain.RequestLog{
		ID:              logID,
		RequestID:       "req-1",
		UserID:          user.ID,
		IngressProtocol: domain.ProtocolOpenAIChat,
		EgressProtocol:  domain.ProtocolOpenAIChat,
		RequestedModel:  "gpt-5",
		Status:          "success",
		HTTPStatus:      200,
		TotalTokens:     250,
		CostNanoUSD:     500_000,
		BodyLogged:      true,
		BodyLogReason:   "forced",
		BodyObjectKey:   objKey,
		BodyMasked:      true,
		BodyExpiresAt:   &past,
	}); err != nil {
		t.Fatalf("InsertRequestLog: %v", err)
	}

	// Also insert an expired response state
	if err := stateRepo.Save(ctx, "resp_air_old", user.ID, "v1:enc", past); err != nil {
		t.Fatalf("stateRepo.Save: %v", err)
	}

	worker := logging.NewRetentionWorker(settingsRepo, logRepo, stateRepo, store)
	bodies, states, err := worker.RunOnce(ctx)
	if err != nil {
		t.Fatalf("RunOnce error: %v", err)
	}
	if bodies != 1 || states != 1 {
		t.Fatalf("expected 1 expired body & 1 expired state, got bodies=%d states=%d", bodies, states)
	}

	// Body is deleted from store, but aggregated usage metadata remains intact!
	if _, err := store.Get(ctx, objKey); err != domain.ErrNotFound {
		t.Fatalf("expected ErrNotFound after retention expiry, got %v", err)
	}
	summary, err := logRepo.GetUsageSummary(ctx, &user.ID, nil, nil)
	if err != nil {
		t.Fatalf("GetUsageSummary: %v", err)
	}
	if summary.TotalTokens != 250 || summary.TotalNanoUSD != 500_000 {
		t.Fatalf("expected billing metadata preserved after expiry, got %+v", summary)
	}
}
