package logging

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
	"github.com/google/uuid"
)

// Recorder masks (when enabled), AES-GCM encrypts, and stores conversation bodies via BodyStore.
type Recorder struct {
	store  storage.BodyStore
	cipher storage.KeyCipher
}

func NewRecorder(store storage.BodyStore, cipher storage.KeyCipher) *Recorder {
	return &Recorder{store: store, cipher: cipher}
}

func (r *Recorder) Record(
	ctx context.Context,
	cfg domain.SystemSettings,
	payload domain.StoredConversationPayload,
) (objectKey string, masked bool, expiresAt *time.Time, err error) {
	if r == nil || r.store == nil || r.cipher == nil {
		return "", false, nil, nil
	}

	if cfg.MaskingEnabled {
		masker, merr := NewMasker(cfg.MaskingPresets, cfg.MaskingCustomRules)
		if merr == nil {
			var c1, c2, c3 bool
			payload.RequestBody, c1 = masker.MaskJSONString(payload.RequestBody)
			payload.ResponseBody, c2 = masker.MaskJSONString(payload.ResponseBody)
			if payload.CanonicalJSON != "" {
				payload.CanonicalJSON, c3 = masker.MaskJSONString(payload.CanonicalJSON)
			}
			payload.Masked = c1 || c2 || c3
			masked = payload.Masked
		}
	}

	if payload.RecordedAt.IsZero() {
		payload.RecordedAt = time.Now().UTC()
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return "", false, nil, fmt.Errorf("marshal conversation payload: %w", err)
	}
	encrypted, err := r.cipher.Encrypt(raw)
	if err != nil {
		return "", false, nil, fmt.Errorf("encrypt conversation payload: %w", err)
	}

	objectKey = "body/" + uuid.NewString()
	if err := r.store.Put(ctx, objectKey, []byte(encrypted)); err != nil {
		return "", false, nil, fmt.Errorf("store conversation payload: %w", err)
	}

	if cfg.LogRetentionDays > 0 {
		exp := payload.RecordedAt.Add(time.Duration(cfg.LogRetentionDays) * 24 * time.Hour)
		expiresAt = &exp
	}
	return objectKey, masked, expiresAt, nil
}

// Delete removes a previously stored conversation body object.
func (r *Recorder) Delete(ctx context.Context, objectKey string) error {
	if r == nil || r.store == nil || objectKey == "" {
		return nil
	}
	return r.store.Delete(ctx, objectKey)
}

func (r *Recorder) Load(ctx context.Context, objectKey string) (domain.StoredConversationPayload, error) {
	var out domain.StoredConversationPayload
	if r == nil || r.store == nil || r.cipher == nil || objectKey == "" {
		return out, domain.ErrNotFound
	}
	encBytes, err := r.store.Get(ctx, objectKey)
	if err != nil {
		return out, err
	}
	plain, err := r.cipher.Decrypt(string(encBytes))
	if err != nil {
		return out, fmt.Errorf("decrypt conversation body: %w", err)
	}
	if err := json.Unmarshal(plain, &out); err != nil {
		return out, fmt.Errorf("unmarshal conversation body: %w", err)
	}
	return out, nil
}
