package litestream_test

import (
	"sync"
	"testing"
	"time"

	"github.com/benbjohnson/litestream"
)

// RED: Test that circuit breaker starts in Closed state
func TestCircuitBreaker_InitialState(t *testing.T) {
	cb := litestream.NewCircuitBreaker()

	if cb.IsOpen() {
		t.Fatal("new circuit breaker should be closed, not open")
	}
}

// RED: Test that circuit breaker opens after threshold failures
func TestCircuitBreaker_OpensAfterFailures(t *testing.T) {
	cb := litestream.NewCircuitBreaker()

	// Record 4 failures - should stay closed
	for i := 0; i < 4; i++ {
		cb.RecordFailure()
		if cb.IsOpen() {
			t.Fatalf("circuit should stay closed after %d failures", i+1)
		}
	}

	// 5th failure should open circuit
	cb.RecordFailure()
	if !cb.IsOpen() {
		t.Fatal("circuit should be open after 5 failures")
	}
}

// RED: Test that success resets the circuit
func TestCircuitBreaker_SuccessResetsCircuit(t *testing.T) {
	cb := litestream.NewCircuitBreaker()

	// Record some failures
	cb.RecordFailure()
	cb.RecordFailure()
	cb.RecordFailure()

	// Success should reset
	cb.RecordSuccess()

	// Should stay closed even after more failures (below threshold)
	cb.RecordFailure()
	cb.RecordFailure()
	if cb.IsOpen() {
		t.Fatal("circuit should stay closed after success reset")
	}
}

// RED: Test concurrent access to circuit breaker
func TestCircuitBreaker_ConcurrentAccess(t *testing.T) {
	cb := litestream.NewCircuitBreaker()
	var wg sync.WaitGroup

	// Simulate concurrent failures
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cb.RecordFailure()
			cb.IsOpen()
		}()
	}

	// Simulate concurrent successes
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cb.RecordSuccess()
			cb.IsOpen()
		}()
	}

	wg.Wait()

	// Should not panic (test passes if no race detected)
}

// RED: Test that open circuit stays open for configured duration
func TestCircuitBreaker_StaysOpenForDuration(t *testing.T) {
	cb := litestream.NewCircuitBreakerWithConfig(5, 100*time.Millisecond)

	// Open circuit
	for i := 0; i < 5; i++ {
		cb.RecordFailure()
	}

	if !cb.IsOpen() {
		t.Fatal("circuit should be open")
	}

	// Should still be open after short wait
	time.Sleep(50 * time.Millisecond)
	if !cb.IsOpen() {
		t.Fatal("circuit should still be open")
	}

	// Should close after duration expires
	time.Sleep(60 * time.Millisecond)
	if cb.IsOpen() {
		t.Fatal("circuit should close after duration")
	}
}
