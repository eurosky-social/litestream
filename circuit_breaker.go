package litestream

import (
	"sync"
	"time"
)

// CircuitBreaker prevents cascading failures by stopping requests when a service is unhealthy.
type CircuitBreaker struct {
	mu               sync.Mutex
	failures         int
	openUntil        time.Time
	failureThreshold int
	openDuration     time.Duration
}

// NewCircuitBreaker creates a new circuit breaker with default settings.
func NewCircuitBreaker() *CircuitBreaker {
	return NewCircuitBreakerWithConfig(5, 1*time.Minute)
}

// NewCircuitBreakerWithConfig creates a circuit breaker with custom configuration.
func NewCircuitBreakerWithConfig(failureThreshold int, openDuration time.Duration) *CircuitBreaker {
	return &CircuitBreaker{
		failureThreshold: failureThreshold,
		openDuration:     openDuration,
	}
}

// IsOpen returns true if the circuit is open (rejecting requests).
func (cb *CircuitBreaker) IsOpen() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	// Check if time-based open period has expired
	if !cb.openUntil.IsZero() && time.Now().After(cb.openUntil) {
		cb.reset()
		return false
	}

	return cb.failures >= cb.failureThreshold
}

// reset clears the circuit state. Caller must hold lock.
func (cb *CircuitBreaker) reset() {
	cb.openUntil = time.Time{}
	cb.failures = 0
}

// RecordFailure records a failed operation.
func (cb *CircuitBreaker) RecordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.failures++

	// Open circuit if threshold reached
	if cb.failures >= cb.failureThreshold && cb.openUntil.IsZero() {
		cb.openUntil = time.Now().Add(cb.openDuration)
	}
}

// RecordSuccess records a successful operation and resets the failure counter.
func (cb *CircuitBreaker) RecordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.reset()
}
