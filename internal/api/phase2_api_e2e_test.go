package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/api"
	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/billing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
	"github.com/Hemmin-AI/AI-Routing-server/internal/db"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/gateway"
	"github.com/Hemmin-AI/AI-Routing-server/internal/legal"
	"github.com/Hemmin-AI/AI-Routing-server/internal/logging"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/routing"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/google/uuid"
)

func TestPhase2LoggingMaskingSoftDeleteRetentionAndLegalReconsent(t *testing.T) {
	t.Setenv("PROVIDER_ALLOWED_PRIVATE_CIDRS", "127.0.0.1/32,::1/128")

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
	resetSQL := `
		TRUNCATE users, sessions, api_keys, user_balances, quota_usage_periods,
		         balance_ledger, request_logs, audit_logs, virtual_models,
		         upstream_models, provider_instances, policy_group_models,
		         conversation_bodies, response_states, user_legal_consents, legal_documents,
		         billing_reservations
		RESTART IDENTITY CASCADE;
		DELETE FROM policy_groups WHERE is_system = false;
		UPDATE policy_groups
		SET quota_mode='tokens', quota_limit=0, reset_cycle='monthly_day', reset_day=1, allow_all_models=true,
		    log_force_override=NULL, log_user_choice_override=NULL, log_self_view_override=NULL, log_self_delete_override=NULL, log_self_usage_override=NULL
		WHERE slug='user';
		UPDATE system_settings SET value_json='true'::jsonb WHERE key IN ('self_signup_enabled','log_user_opt_in_allowed','log_self_view_allowed','log_self_delete_allowed','log_self_usage_allowed');
		UPDATE system_settings SET value_json='false'::jsonb WHERE key IN ('log_force_enabled','masking_enabled','legal_enabled');
		UPDATE system_settings SET value_json='0'::jsonb WHERE key='log_retention_days';
	`
	if err := db.ResetTestDatabase(ctx, pool, resetSQL); err != nil {
		t.Fatalf("reset db: %v", err)
	}
	t.Cleanup(func() {
		_ = db.ResetTestDatabase(context.Background(), pool, resetSQL)
	})

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 33)
	}
	cipher, _ := crypto.NewCipher(key)

	settingsRepo := repository.NewSettingsRepo(pool)
	groupRepo := repository.NewPolicyGroupRepo(pool)
	userRepo := repository.NewUserRepo(pool)
	sessionRepo := repository.NewSessionRepo(pool)
	keyRepo := repository.NewAPIKeyRepo(pool)
	providerRepo := repository.NewProviderRepo(pool)
	billingRepo := repository.NewBillingRepo(pool)
	logRepo := repository.NewLogRepo(pool)
	stateRepo := repository.NewResponseStateRepo(pool)
	legalRepo := repository.NewLegalRepo(pool)

	if err := legal.EnsureDefaultLegalDocuments(ctx, legalRepo); err != nil {
		t.Fatalf("EnsureDefaultLegalDocuments: %v", err)
	}

	bodyStore := storage.NewPostgresBodyStore(pool)
	recorder := logging.NewRecorder(bodyStore, cipher)
	retWorker := logging.NewRetentionWorker(settingsRepo, logRepo, stateRepo, bodyStore)

	authSvc := auth.NewService(userRepo, sessionRepo, keyRepo, settingsRepo, logRepo).WithLegal(legalRepo)
	billingSvc := billing.NewService(billingRepo, settingsRepo, logRepo)
	resolver := routing.NewResolver(providerRepo, cipher)
	gw := gateway.NewHandler(authSvc, billingSvc, resolver, settingsRepo, logRepo, storage.NewMemoryRateLimiter(), 30*time.Second).WithPhase2(recorder, stateRepo, cipher).WithProviderAllowedPrivateCIDRs([]string{"127.0.0.1/32", "::1/128"})

	deps := api.RouterDeps{
		MW:      api.NewMiddleware(authSvc, false),
		Auth:    api.NewAuthHandlers(authSvc, false).WithPhase2(legalRepo, settingsRepo),
		Me:      api.NewMeHandlers(authSvc, keyRepo, billingRepo, settingsRepo, logRepo, providerRepo).WithPhase2(userRepo, legalRepo, recorder),
		Admin:   api.NewAdminHandlers(settingsRepo, providerRepo, groupRepo, userRepo, keyRepo, billingSvc, billingRepo, logRepo, billing.NewExchangeRateRefresher(settingsRepo, ""), cipher).WithPhase2(legalRepo, recorder, retWorker).WithPhase3(nil, authSvc, bodyStore, nil),
		Gateway: gw,
	}

	var (
		upMu           sync.Mutex
		lastUpstreamIn string
	)
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		upMu.Lock()
		lastUpstreamIn = string(b)
		upMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-p2","choices":[{"index":0,"message":{"role":"assistant","content":"Done processing your token AKIAIOSFODNN7EXAMPLE"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":15,"total_tokens":25}}`))
	}))
	defer upSrv.Close()

	srv := httptest.NewServer(api.BuildMainRouter(deps, true))
	defer srv.Close()

	// 1. Legal documents disabled by default -> first admin signs up freely!
	adminCli := newSessionClient(srv.URL)
	code, body := adminCli.do(t, "GET", "/api/auth/status", nil, false)
	if code != 200 || strings.Contains(string(body), `"legal_enabled":true`) {
		t.Fatalf("expected legal_enabled=false by default: %d %s", code, body)
	}
	code, body = adminCli.do(t, "POST", "/api/auth/signup", map[string]any{
		"email": "admin@p2.local", "display_name": "Admin", "password": "password123",
	}, false)
	if code != http.StatusCreated {
		t.Fatalf("first admin signup failed: %d %s", code, body)
	}
	var authResp struct {
		User      domain.User `json:"user"`
		CSRFToken string      `json:"csrf_token"`
	}
	_ = json.Unmarshal(body, &authResp)
	adminCli.csrfToken = authResp.CSRFToken

	// Admin configures provider, upstream, virtual model, masking + custom regex, and enables legal documents!
	code, body = adminCli.do(t, "POST", "/admin/providers", map[string]any{
		"name": "p2-oai", "adapter_type": domain.ProtocolOpenAIChat, "base_url": upSrv.URL,
		"auth_type": domain.AuthTypeNone, "enabled": true,
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create provider: %d %s", code, body)
	}
	var pi domain.ProviderInstance
	_ = json.Unmarshal(body, &pi)
	code, body = adminCli.do(t, "POST", "/admin/upstream-models", map[string]any{
		"provider_instance_id": pi.ID, "upstream_model_id": "gpt-p2", "display_name": "GPT P2", "enabled": true,
	}, true)
	var um domain.UpstreamModel
	_ = json.Unmarshal(body, &um)
	code, _ = adminCli.do(t, "POST", "/admin/virtual-models", map[string]any{
		"name": "p2-model", "enabled": true,
		"targets": []map[string]any{{"upstream_model_id": um.ID, "priority": 1, "weight": 100, "enabled": true}},
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create vm: %d", code)
	}

	// Test masking sample endpoint first
	code, body = adminCli.do(t, "POST", "/admin/masking/test", map[string]any{
		"masking_presets":      domain.MaskingPresets{LLMAPIKeys: true, CloudKeys: true},
		"masking_custom_rules": []domain.MaskingRule{{ID: "c1", Name: "internal-id", Pattern: `INT-[0-9]{4}`, Replacement: "[INT_MASK]", Enabled: true}},
		"sample_text":          "Key sk-proj-1234567890abcdefghij and INT-9876",
	}, true)
	if code != 200 || strings.Contains(string(body), "sk-proj-") || !strings.Contains(string(body), "[INT_MASK]") {
		t.Fatalf("masking test failed: %d %s", code, body)
	}

	// Enable masking + custom rule + legal_enabled
	code, body = adminCli.do(t, "PUT", "/admin/settings", map[string]any{
		"masking_enabled":      true,
		"masking_presets":      domain.MaskingPresets{LLMAPIKeys: true, CloudKeys: true, BearerJWT: true, PasswordAssignment: true},
		"masking_custom_rules": []domain.MaskingRule{{ID: "c1", Name: "internal-id", Pattern: `INT-[0-9]{4}`, Replacement: "[INT_MASK]", Enabled: true}},
		"legal_enabled":        true,
	}, true)
	if code != 200 {
		t.Fatalf("update settings failed: %d %s", code, body)
	}

	// 2. Second user signup blocked until accepting required legal docs!
	code, body = adminCli.do(t, "GET", "/api/legal/active", nil, false)
	if code != 200 {
		t.Fatalf("GET /api/legal/active failed: %d %s", code, body)
	}
	var legalActive struct {
		LegalEnabled bool                   `json:"legal_enabled"`
		Documents    []domain.LegalDocument `json:"documents"`
	}
	_ = json.Unmarshal(body, &legalActive)
	if !legalActive.LegalEnabled || len(legalActive.Documents) != 3 {
		t.Fatalf("expected 3 seeded legal documents, got %+v", legalActive)
	}
	reqDocIDs := make([]uuid.UUID, 0, len(legalActive.Documents))
	reqAccepted := make([]map[string]any, 0, len(legalActive.Documents))
	for _, d := range legalActive.Documents {
		reqDocIDs = append(reqDocIDs, d.ID)
		reqAccepted = append(reqAccepted, map[string]any{"id": d.ID, "version": d.Version})
	}
	code, body = adminCli.do(t, "GET", "/api/auth/status", nil, false)
	if code != 200 {
		t.Fatalf("GET /api/auth/status failed: %d %s", code, body)
	}
	var signupStatus struct {
		LoggingPolicySignature string `json:"logging_policy_signature"`
	}
	_ = json.Unmarshal(body, &signupStatus)
	if signupStatus.LoggingPolicySignature == "" {
		t.Fatalf("expected logging_policy_signature in auth status: %s", body)
	}

	userA := newSessionClient(srv.URL)
	code, _ = userA.do(t, "POST", "/api/auth/signup", map[string]any{
		"email": "a@p2.local", "display_name": "A", "password": "password123",
	}, false)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 signup without legal consent, got %d", code)
	}

	code, body = userA.do(t, "POST", "/api/auth/signup", map[string]any{
		"email": "a@p2.local", "display_name": "A", "password": "password123",
		"accepted_document_ids": reqDocIDs, "accepted_documents": reqAccepted,
		"logging_policy_signature": signupStatus.LoggingPolicySignature, "locale": "ko",
	}, false)
	if code != http.StatusCreated {
		t.Fatalf("user A signup with legal consent failed: %d %s", code, body)
	}
	_ = json.Unmarshal(body, &authResp)
	userA.csrfToken = authResp.CSRFToken
	userAID := authResp.User.ID

	// User B also signs up (for IDOR checks)
	userB := newSessionClient(srv.URL)
	code, body = userB.do(t, "POST", "/api/auth/signup", map[string]any{
		"email": "b@p2.local", "display_name": "B", "password": "password123",
		"accepted_document_ids": reqDocIDs, "accepted_documents": reqAccepted,
		"logging_policy_signature": signupStatus.LoggingPolicySignature, "locale": "en",
	}, false)
	if code != http.StatusCreated {
		t.Fatalf("user B signup failed: %d %s", code, body)
	}
	_ = json.Unmarshal(body, &authResp)
	userB.csrfToken = authResp.CSRFToken

	// Top up User A and complete onboarding with data_sharing_enabled = true!
	code, _ = adminCli.do(t, "POST", "/admin/users/"+userAID.String()+"/topup", map[string]any{"delta_tokens": 50000, "memo": "grant"}, true)
	if code != 200 {
		t.Fatalf("topup A failed: %d", code)
	}
	code, body = userA.do(t, "PUT", "/me/preferences", map[string]any{"data_sharing_enabled": true, "complete_onboarding": true}, true)
	if code != 200 || !strings.Contains(string(body), `"should_log":true`) || !strings.Contains(string(body), `"reason":"user_opt_in"`) {
		t.Fatalf("preferences update unexpected: %d %s", code, body)
	}

	// User A creates router API key and invokes gateway with sensitive data in prompt!
	code, body = userA.do(t, "POST", "/me/keys", map[string]any{"name": "k1"}, true)
	if code != http.StatusCreated {
		t.Fatalf("create key: %d %s", code, body)
	}
	var keyResp struct {
		RawKey string `json:"raw_key"`
	}
	_ = json.Unmarshal(body, &keyResp)

	secretPrompt := "Check secret sk-proj-99998888777766665555 and INT-4321"
	gwReq, _ := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"p2-model","messages":[{"role":"user","content":"`+secretPrompt+`"}]}`))
	gwReq.Header.Set("Authorization", "Bearer "+keyResp.RawKey)
	gwResp, err := http.DefaultClient.Do(gwReq)
	if err != nil || gwResp.StatusCode != 200 {
		t.Fatalf("gateway call failed: err=%v resp=%v", err, gwResp)
	}
	_ = gwResp.Body.Close()

	// Verify live upstream received UNMASKED original prompt!
	upMu.Lock()
	gotUpstream := lastUpstreamIn
	upMu.Unlock()
	if !strings.Contains(gotUpstream, "sk-proj-99998888777766665555") || !strings.Contains(gotUpstream, "INT-4321") {
		t.Fatalf("live upstream request should NOT be masked, got: %s", gotUpstream)
	}

	// Verify stored body via /me/logs and /me/logs/{id}/body IS masked and hides egress_protocol!
	code, body = userA.do(t, "GET", "/me/logs", nil, false)
	if code != 200 {
		t.Fatalf("userA /me/logs: %d %s", code, body)
	}
	var userLogsResp struct {
		Logs []repository.UserLogDTO `json:"logs"`
	}
	_ = json.Unmarshal(body, &userLogsResp)
	if len(userLogsResp.Logs) != 1 || !userLogsResp.Logs[0].BodyLogged || !userLogsResp.Logs[0].BodyMasked {
		t.Fatalf("expected 1 logged & masked user log, got %+v", userLogsResp.Logs)
	}
	logID := userLogsResp.Logs[0].ID

	code, body = userA.do(t, "GET", "/me/logs/"+logID.String()+"/body", nil, false)
	if code != 200 {
		t.Fatalf("userA /me/logs/{id}/body failed: %d %s", code, body)
	}
	bodyStr := string(body)
	if strings.Contains(bodyStr, "sk-proj-99998888777766665555") ||
		strings.Contains(bodyStr, "INT-4321") ||
		strings.Contains(bodyStr, "AKIAIOSFODNN7EXAMPLE") ||
		!strings.Contains(bodyStr, "[REDACTED_API_KEY]") ||
		!strings.Contains(bodyStr, "[INT_MASK]") ||
		!strings.Contains(bodyStr, "[REDACTED_CLOUD_SECRET]") ||
		strings.Contains(bodyStr, "egress_protocol") {
		t.Fatalf("unexpected masked body or egress leak: %s", bodyStr)
	}

	// IDOR check: User B gets 404 on User A's body and soft delete!
	code, _ = userB.do(t, "GET", "/me/logs/"+logID.String()+"/body", nil, false)
	if code != http.StatusNotFound {
		t.Fatalf("IDOR GET /me/logs/{A}/body expected 404, got %d", code)
	}
	code, _ = userB.do(t, "DELETE", "/me/logs/"+logID.String(), nil, true)
	if code != http.StatusNotFound {
		t.Fatalf("IDOR DELETE /me/logs/{A} expected 404, got %d", code)
	}

	// User A soft-deletes log -> hidden from /me/logs & /me/logs/{id}/body, STILL visible to Admin + audit logged!
	code, _ = userA.do(t, "DELETE", "/me/logs/"+logID.String(), nil, true)
	if code != 200 {
		t.Fatalf("soft delete failed: %d", code)
	}
	code, body = userA.do(t, "GET", "/me/logs", nil, false)
	_ = json.Unmarshal(body, &userLogsResp)
	if len(userLogsResp.Logs) != 0 {
		t.Fatalf("expected 0 visible user logs after soft delete, got %d", len(userLogsResp.Logs))
	}
	code, body = adminCli.do(t, "GET", "/admin/logs/"+logID.String()+"/body", nil, false)
	if code != 200 || !strings.Contains(string(body), "user_deleted_at") {
		t.Fatalf("admin should still see soft-deleted body: %d %s", code, body)
	}
	code, body = adminCli.do(t, "GET", "/admin/audit-logs", nil, false)
	if code != 200 || !strings.Contains(string(body), "log.admin_body_view") || !strings.Contains(string(body), "log.user_soft_delete") {
		t.Fatalf("expected body view & soft delete audit logs: %s", body)
	}

	// 3. Re-consent rule: Admin switches logging policy (log_force_enabled: false -> true)
	//    -> User A /me/profile requires_consent=true, BUT User A's Router API Key STILL works (200 OK)!
	code, _ = adminCli.do(t, "PUT", "/admin/settings", map[string]any{"log_force_enabled": true}, true)
	if code != 200 {
		t.Fatalf("enable forced logging failed: %d", code)
	}
	code, body = userA.do(t, "GET", "/me/profile", nil, false)
	if code != 200 || !strings.Contains(string(body), `"requires_consent":true`) || !strings.Contains(string(body), `"reason":"logging_policy_changed"`) {
		t.Fatalf("expected web re-consent after forced logging policy change: %d %s", code, body)
	}
	var reconsentProfile struct {
		LegalConsent struct {
			LoggingPolicySignature string                 `json:"logging_policy_signature"`
			PendingDocuments       []domain.LegalDocument `json:"pending_documents"`
		} `json:"legal_consent"`
	}
	_ = json.Unmarshal(body, &reconsentProfile)
	reconsentDocs := make([]map[string]any, 0, len(reconsentProfile.LegalConsent.PendingDocuments))
	reconsentIDs := make([]uuid.UUID, 0, len(reconsentProfile.LegalConsent.PendingDocuments))
	for _, d := range reconsentProfile.LegalConsent.PendingDocuments {
		reconsentIDs = append(reconsentIDs, d.ID)
		reconsentDocs = append(reconsentDocs, map[string]any{"id": d.ID, "version": d.Version})
	}
	// Existing API Key call MUST NOT be blocked by pending web re-consent!
	gwReq2, _ := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"p2-model","messages":[{"role":"user","content":"still works"}]}`))
	gwReq2.Header.Set("Authorization", "Bearer "+keyResp.RawKey)
	gwResp2, err := http.DefaultClient.Do(gwReq2)
	if err != nil || gwResp2.StatusCode != 200 {
		t.Fatalf("API key call must NOT be blocked during pending web re-consent: err=%v resp=%v", err, gwResp2)
	}
	_ = gwResp2.Body.Close()

	// User A re-consents on web -> requires_consent becomes false!
	code, body = userA.do(t, "POST", "/me/legal/consent", map[string]any{
		"accepted_document_ids": reconsentIDs, "accepted_documents": reconsentDocs,
		"logging_policy_signature": reconsentProfile.LegalConsent.LoggingPolicySignature, "locale": "ko",
	}, true)
	if code != 200 || !strings.Contains(string(body), `"requires_consent":false`) {
		t.Fatalf("re-consent submit failed: %d %s", code, body)
	}

	// Admin bumps version of Terms of Service -> triggers re-consent again!
	termsDoc := legalActive.Documents[0]
	code, body = adminCli.do(t, "PUT", "/admin/legal-documents/"+termsDoc.ID.String(), map[string]any{
		"doc_type":      termsDoc.DocType,
		"is_required":   true,
		"enabled":       true,
		"display_order": termsDoc.DisplayOrder,
		"translations":  termsDoc.Translations,
		"bump_version":  true,
	}, true)
	if code != 200 || !strings.Contains(string(body), `"version":2`) {
		t.Fatalf("bump legal doc version failed: %d %s", code, body)
	}
	code, body = userA.do(t, "GET", "/me/profile", nil, false)
	if code != 200 || !strings.Contains(string(body), `"requires_consent":true`) || !strings.Contains(string(body), `"reason":"document_updated"`) {
		t.Fatalf("expected document_updated re-consent after version bump: %d %s", code, body)
	}

	// 4. Policy ⑥ disabled -> User A blocked from /me/usage and /me/logs with 403!
	code, _ = adminCli.do(t, "PUT", "/admin/settings", map[string]any{"log_self_usage_allowed": false}, true)
	if code != 200 {
		t.Fatalf("disable self usage failed: %d", code)
	}
	code, _ = userA.do(t, "GET", "/me/usage", nil, false)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 on /me/usage when policy ⑥ disabled, got %d", code)
	}
	code, _ = userA.do(t, "GET", "/me/logs", nil, false)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 on /me/logs when policy ⑥ disabled, got %d", code)
	}

	// 5. Retention preview & run via Admin endpoint cleans up expired body while preserving usage summary
	_, _ = pool.Exec(ctx, "UPDATE request_logs SET body_expires_at = now() - interval '1 hour' WHERE id = $1", logID)
	code, body = adminCli.do(t, "GET", "/admin/logs/retention-preview", nil, false)
	if code != 200 || !strings.Contains(string(body), `"expired_bodies":1`) || !strings.Contains(string(body), `"active_bodies":2`) {
		t.Fatalf("retention preview unexpected: %d %s", code, body)
	}
	code, body = adminCli.do(t, "POST", "/admin/logs/run-retention", nil, true)
	if code != 200 || !strings.Contains(string(body), `"expired_bodies":1`) {
		t.Fatalf("run retention unexpected: %d %s", code, body)
	}
	code, _ = adminCli.do(t, "GET", "/admin/logs/"+logID.String()+"/body", nil, false)
	if code != http.StatusNotFound {
		t.Fatalf("expected 404 on expired body, got %d", code)
	}
	code, body = adminCli.do(t, "GET", "/admin/usage/summary", nil, false)
	if code != 200 || !strings.Contains(string(body), `"total_tokens":50`) {
		t.Fatalf("expected usage summary preserved (2 calls * 25 tok = 50), got %d %s", code, body)
	}

	// 6. Admin purge: bodies-only mode clears stored bodies but preserves request logs and usage totals.
	code, body = adminCli.do(t, "GET", "/admin/logs/purge-preview?mode=bodies", nil, false)
	if code != 200 || !strings.Contains(string(body), `"request_logs":2`) || !strings.Contains(string(body), `"bodies":1`) {
		t.Fatalf("purge preview (bodies) unexpected: %d %s", code, body)
	}
	code, _ = userA.do(t, "GET", "/admin/logs/purge-preview?mode=logs", nil, false)
	if code != http.StatusForbidden {
		t.Fatalf("non-admin purge preview expected 403, got %d", code)
	}
	code, _ = adminCli.do(t, "POST", "/admin/logs/purge", map[string]any{"mode": "invalid"}, true)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid purge mode expected 400, got %d", code)
	}
	code, body = adminCli.do(t, "POST", "/admin/logs/purge", map[string]any{
		"mode": "bodies", "user_id": userAID.String(), "reason": "bodies purge test",
	}, true)
	if code != 200 || !strings.Contains(string(body), `"deleted_bodies":1`) || !strings.Contains(string(body), `"deleted_request_logs":0`) {
		t.Fatalf("purge bodies failed: %d %s", code, body)
	}
	code, body = adminCli.do(t, "GET", "/admin/logs?limit=50", nil, false)
	if code != 200 || !strings.Contains(string(body), `"total":2`) {
		t.Fatalf("request logs should remain after bodies purge: %d %s", code, body)
	}
	code, body = adminCli.do(t, "GET", "/admin/usage/summary", nil, false)
	if code != 200 || !strings.Contains(string(body), `"total_tokens":50`) {
		t.Fatalf("bodies purge must preserve usage summary: %d %s", code, body)
	}

	// 7. Admin purge: logs mode permanently deletes request logs, bodies, and linked response_states.
	code, body = adminCli.do(t, "GET", "/admin/logs/purge-preview?mode=logs&user_id="+userAID.String(), nil, false)
	if code != 200 || !strings.Contains(string(body), `"request_logs":2`) {
		t.Fatalf("purge preview (logs) unexpected: %d %s", code, body)
	}
	code, body = adminCli.do(t, "POST", "/admin/logs/purge", map[string]any{
		"mode": "logs", "user_id": userAID.String(), "reason": "logs purge test",
	}, true)
	if code != 200 || !strings.Contains(string(body), `"deleted_request_logs":2`) {
		t.Fatalf("purge logs failed: %d %s", code, body)
	}
	code, body = adminCli.do(t, "GET", "/admin/logs?limit=50", nil, false)
	if code != 200 || !strings.Contains(string(body), `"total":0`) {
		t.Fatalf("request logs should be deleted after logs purge: %d %s", code, body)
	}
	code, _ = adminCli.do(t, "GET", "/admin/logs/"+logID.String()+"/body", nil, false)
	if code != http.StatusNotFound {
		t.Fatalf("expected 404 for purged log body, got %d", code)
	}
	code, body = adminCli.do(t, "GET", "/admin/usage/summary", nil, false)
	if code != 200 || !strings.Contains(string(body), `"total_tokens":0`) {
		t.Fatalf("logs purge should remove usage from summary: %d %s", code, body)
	}
	code, body = adminCli.do(t, "GET", "/admin/audit-logs?limit=20", nil, false)
	if code != 200 || !strings.Contains(string(body), `"log.admin_purge"`) || !strings.Contains(string(body), "logs purge test") {
		t.Fatalf("purge audit log missing: %d %s", code, body)
	}
}
