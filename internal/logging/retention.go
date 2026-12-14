package logging

import (
	"context"
	"log"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/storage"
)

// RetentionWorker periodically expires conversation bodies beyond log_retention_days
// while preserving non-body usage & billing metadata, and cleans up expired response_states.
type RetentionWorker struct {
	settings   *repository.SettingsRepo
	logs       *repository.LogRepo
	states     *repository.ResponseStateRepo
	store      storage.BodyStore
	challenges *repository.Phase3AuthRepo
}

func (w *RetentionWorker) WithChallenges(challenges *repository.Phase3AuthRepo) *RetentionWorker {
	w.challenges = challenges
	return w
}

func NewRetentionWorker(
	settings *repository.SettingsRepo,
	logs *repository.LogRepo,
	states *repository.ResponseStateRepo,
	store storage.BodyStore,
) *RetentionWorker {
	return &RetentionWorker{
		settings: settings,
		logs:     logs,
		states:   states,
		store:    store,
	}
}

func (w *RetentionWorker) Start(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	go func() {
		_, _, _ = w.RunOnce(ctx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				bodies, states, err := w.RunOnce(ctx)
				if err != nil {
					log.Printf("retention worker error: %v", err)
				} else if bodies > 0 || states > 0 {
					log.Printf("retention worker cleaned up %d expired bodies and %d expired response states", bodies, states)
				}
			}
		}
	}()
}

type RetentionPreview struct {
	ActiveBodies           int64 `json:"active_bodies"`
	ExpiredBodies          int64 `json:"expired_bodies"`
	ExpiredStates          int64 `json:"expired_states"`
	EffectiveRetentionDays int   `json:"effective_retention_days"`
}

func (w *RetentionWorker) Preview(ctx context.Context, overrideRetentionDays *int) (RetentionPreview, error) {
	cfg, err := w.settings.GetTyped(ctx)
	if err != nil {
		return RetentionPreview{}, err
	}
	days := cfg.LogRetentionDays
	if overrideRetentionDays != nil && *overrideRetentionDays >= 0 {
		days = *overrideRetentionDays
	}

	active, err := w.logs.CountActiveBodyLogs(ctx)
	if err != nil {
		return RetentionPreview{}, err
	}
	expiredBodies, err := w.logs.CountExpiredBodyLogs(ctx, days)
	if err != nil {
		return RetentionPreview{}, err
	}
	var expiredStates int64
	if w.states != nil {
		expiredStates, err = w.states.CountExpired(ctx)
		if err != nil {
			return RetentionPreview{}, err
		}
	}
	return RetentionPreview{
		ActiveBodies:           active,
		ExpiredBodies:          expiredBodies,
		ExpiredStates:          expiredStates,
		EffectiveRetentionDays: days,
	}, nil
}

func (w *RetentionWorker) RunOnce(ctx context.Context) (int, int, error) {
	cfg, err := w.settings.GetTyped(ctx)
	if err != nil {
		return 0, 0, err
	}

	refs, err := w.logs.ListExpiredBodyLogs(ctx, cfg.LogRetentionDays, 500)
	if err != nil {
		return 0, 0, err
	}

	expiredBodies := 0
	for _, ref := range refs {
		if ref.ObjectKey != "" && w.store != nil {
			if err := w.store.Delete(ctx, ref.ObjectKey); err != nil {
				return expiredBodies, 0, err
			}
		}
		if err := w.logs.MarkBodyExpired(ctx, ref.LogID); err != nil {
			return expiredBodies, 0, err
		}
		expiredBodies++
	}

	var expiredStates int64
	if w.states != nil {
		expiredStates, err = w.states.DeleteExpired(ctx)
		if err != nil {
			return expiredBodies, 0, err
		}
	}
	if w.challenges != nil {
		_, _ = w.challenges.DeleteExpiredChallenges(ctx)
	}

	return expiredBodies, int(expiredStates), nil
}
