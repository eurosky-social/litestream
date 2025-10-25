package litestream

import (
	"sync"
	"time"
)

// ExponentialBackoff manages exponential backoff for retries.
// Thread-safe for concurrent use across multiple goroutines.
type ExponentialBackoff struct {
	mu              sync.Mutex
	baseInterval    time.Duration
	currentInterval time.Duration
	maxInterval     time.Duration
}

// NewExponentialBackoff creates a new exponential backoff with base interval.
// Default max is 10 minutes.
func NewExponentialBackoff(baseInterval time.Duration) *ExponentialBackoff {
	return NewExponentialBackoffWithMax(baseInterval, 10*time.Minute)
}

// NewExponentialBackoffWithMax creates an exponential backoff with custom max.
func NewExponentialBackoffWithMax(baseInterval, maxInterval time.Duration) *ExponentialBackoff {
	return &ExponentialBackoff{
		baseInterval:    baseInterval,
		currentInterval: baseInterval,
		maxInterval:     maxInterval,
	}
}

// NextInterval returns the next backoff interval.
func (b *ExponentialBackoff) NextInterval() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.currentInterval
}

// RecordFailure records a failure and increases the backoff interval.
func (b *ExponentialBackoff) RecordFailure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.currentInterval *= 2
	if b.currentInterval > b.maxInterval {
		b.currentInterval = b.maxInterval
	}
}

// RecordSuccess resets the backoff interval to base.
func (b *ExponentialBackoff) RecordSuccess() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.currentInterval = b.baseInterval
}
