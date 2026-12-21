package storage

import (
	"context"
	"sync"
	"time"
)

// KeyCipher encrypts and decrypts sensitive configuration secrets (provider keys, BYOK, etc.).
type KeyCipher interface {
	Encrypt(plaintext []byte) (string, error)
	Decrypt(ciphertext string) ([]byte, error)
}

// RateLimiter checks and records short-lived request/token rate windows.
// Backed by memory in single-node deployments and replaceable by Redis in Phase 4.
type RateLimiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, error)
}

// BodyStore persists encrypted conversation request/response payloads.
// Stubbed here for Phase 2/4 (PostgreSQL or S3-compatible object storage).
type BodyStore interface {
	Put(ctx context.Context, objectKey string, encryptedPayload []byte) error
	Get(ctx context.Context, objectKey string) ([]byte, error)
	Delete(ctx context.Context, objectKey string) error
}

type rateBucket struct {
	count   int
	resetAt time.Time
}

// MemoryRateLimiter is a thread-safe fixed-window in-memory RateLimiter.
type MemoryRateLimiter struct {
	mu        sync.Mutex
	buckets   map[string]rateBucket
	lastSweep time.Time
}

const (
	maxRateLimiterBuckets    = 10000
	rateLimiterSweepInterval = time.Second
)

// NewMemoryRateLimiter creates an in-memory RateLimiter.
func NewMemoryRateLimiter() *MemoryRateLimiter {
	return &MemoryRateLimiter{buckets: make(map[string]rateBucket)}
}

func (m *MemoryRateLimiter) sweepLocked(now time.Time) {
	for k, b := range m.buckets {
		if !now.Before(b.resetAt) {
			delete(m.buckets, k)
		}
	}
	// If the map is still over the cap after removing expired entries, evict
	// the entries that expire soonest until the cap is respected.
	for len(m.buckets) >= maxRateLimiterBuckets {
		var evictKey string
		var evictAt time.Time
		first := true
		for k, b := range m.buckets {
			if first || b.resetAt.Before(evictAt) {
				evictKey, evictAt, first = k, b.resetAt, false
			}
		}
		if first {
			break
		}
		delete(m.buckets, evictKey)
	}
	m.lastSweep = now
}

// Allow increments the counter for key within window and reports whether limit is respected.
// Non-positive limit or window disables rate limiting and always returns true.
func (m *MemoryRateLimiter) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, error) {
	if limit <= 0 || window <= 0 {
		return true, nil
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.buckets) >= maxRateLimiterBuckets || now.Sub(m.lastSweep) >= rateLimiterSweepInterval {
		if len(m.buckets) > 0 {
			m.sweepLocked(now)
		} else {
			m.lastSweep = now
		}
	}
	if _, exists := m.buckets[key]; !exists && len(m.buckets) >= maxRateLimiterBuckets {
		m.sweepLocked(now)
	}

	b, ok := m.buckets[key]
	if !ok || !now.Before(b.resetAt) {
		m.buckets[key] = rateBucket{count: 1, resetAt: now.Add(window)}
		return true, nil
	}
	if b.count >= limit {
		return false, nil
	}
	b.count++
	m.buckets[key] = b
	return true, nil
}
