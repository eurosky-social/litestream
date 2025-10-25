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

// Test that concurrent access to backoff is thread-safe
func TestExponentialBackoff_ConcurrentAccess(t *testing.T) {
	// Arrange
	backoff := litestream.NewExponentialBackoff(30 * time.Second)
	const numGoroutines = 100
	const operationsPerGoroutine = 100
	done := make(chan bool, numGoroutines)

	// Act - Launch concurrent goroutines performing mixed operations
	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			for j := 0; j < operationsPerGoroutine; j++ {
				if j%2 == 0 {
					backoff.RecordFailure()
				} else {
					backoff.RecordSuccess()
				}
				// Also read the interval concurrently
				_ = backoff.NextInterval()
			}
			done <- true
		}(i)
	}

	// Wait for all goroutines to complete
	for i := 0; i < numGoroutines; i++ {
		<-done
	}

	// Assert - Backoff state should be consistent (not corrupted)
	// The final interval should be a valid power-of-2 multiple of base or the base itself
	interval := backoff.NextInterval()
	baseInterval := 30 * time.Second

	// Verify interval is either base or a valid exponential value
	if interval < baseInterval {
		t.Fatalf("Interval %v is less than base interval %v - state corrupted", interval, baseInterval)
	}

	// Check if interval is a power-of-2 multiple of base (or base itself)
	if !isValidBackoffInterval(interval, baseInterval) {
		t.Fatalf("Interval %v is not a valid exponential backoff value from base %v - state corrupted by race condition", interval, baseInterval)
	}
}

// Helper function to verify interval is a valid exponential backoff value
func isValidBackoffInterval(interval, base time.Duration) bool {
	if interval == base {
		return true
	}

	current := base
	for current < interval {
		current *= 2
		if current == interval {
			return true
		}
	}

	return false
}
