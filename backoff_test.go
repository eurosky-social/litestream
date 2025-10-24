package litestream_test

import (
	"testing"
	"time"

	"github.com/benbjohnson/litestream"
)

// Test that backoff starts at base interval
func TestExponentialBackoff_InitialInterval(t *testing.T) {
	backoff := litestream.NewExponentialBackoff(30 * time.Second)

	if got, want := backoff.NextInterval(), 30*time.Second; got != want {
		t.Fatalf("NextInterval()=%v, want %v", got, want)
	}
}

// Test that backoff doubles on consecutive failures
func TestExponentialBackoff_ExponentialIncrease(t *testing.T) {
	backoff := litestream.NewExponentialBackoff(30 * time.Second)

	// First call
	if got, want := backoff.NextInterval(), 30*time.Second; got != want {
		t.Fatalf("First NextInterval()=%v, want %v", got, want)
	}

	// Record failure - should double
	backoff.RecordFailure()
	if got, want := backoff.NextInterval(), 60*time.Second; got != want {
		t.Fatalf("After 1 failure: NextInterval()=%v, want %v", got, want)
	}

	// Another failure - should double again
	backoff.RecordFailure()
	if got, want := backoff.NextInterval(), 120*time.Second; got != want {
		t.Fatalf("After 2 failures: NextInterval()=%v, want %v", got, want)
	}
}

// Test that backoff caps at maximum
func TestExponentialBackoff_CapsAtMax(t *testing.T) {
	backoff := litestream.NewExponentialBackoffWithMax(30*time.Second, 2*time.Minute)

	// Keep failing until we exceed max
	for i := 0; i < 10; i++ {
		backoff.RecordFailure()
	}

	// Should cap at 2 minutes, not continue doubling
	if got, want := backoff.NextInterval(), 2*time.Minute; got != want {
		t.Fatalf("After many failures: NextInterval()=%v, want capped at %v", got, want)
	}
}

// Test that success resets backoff to base interval
func TestExponentialBackoff_ResetsOnSuccess(t *testing.T) {
	backoff := litestream.NewExponentialBackoff(30 * time.Second)

	// Increase backoff
	backoff.RecordFailure()
	backoff.RecordFailure()

	if got, want := backoff.NextInterval(), 120*time.Second; got != want {
		t.Fatalf("After failures: NextInterval()=%v, want %v", got, want)
	}

	// Success should reset to base
	backoff.RecordSuccess()
	if got, want := backoff.NextInterval(), 30*time.Second; got != want {
		t.Fatalf("After success: NextInterval()=%v, want reset to %v", got, want)
	}
}
