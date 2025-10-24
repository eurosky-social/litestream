package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/benbjohnson/litestream"
)

// TestHealthEndpoint tests the /health endpoint for Kubernetes probes.
func TestHealthEndpoint(t *testing.T) {
	t.Run("Returns200WhenHealthy", func(t *testing.T) {
		// Arrange: Create a healthy replicate command
		cmd := NewReplicateCommand()
		cmd.Store = &litestream.Store{}

		// Mock FD provider with healthy state (50% usage)
		fdProvider := &MockFDProvider{
			SoftLimit:    1000,
			HardLimit:    65536,
			CurrentCount: 500, // 50% usage
		}

		// Create health handler
		handler := createHealthHandler(cmd, fdProvider)

		// Act: Make request to /health
		req := httptest.NewRequest("GET", "/health", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		// Assert: Should return 200 OK
		if w.Code != http.StatusOK {
			t.Errorf("Expected status 200 OK, got %d", w.Code)
		}
	})

	t.Run("Returns503WhenStoreClosed", func(t *testing.T) {
		// Arrange: Create command with nil store (closed)
		cmd := NewReplicateCommand()
		cmd.Store = nil

		fdProvider := &MockFDProvider{
			SoftLimit:    1000,
			HardLimit:    65536,
			CurrentCount: 500,
		}

		handler := createHealthHandler(cmd, fdProvider)

		// Act
		req := httptest.NewRequest("GET", "/health", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		// Assert: Should return 503 Service Unavailable
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("Expected status 503 when store is closed, got %d", w.Code)
		}
	})

	t.Run("Returns503WhenFDUsageAbove95Percent", func(t *testing.T) {
		// Arrange: FD usage at 96%
		cmd := NewReplicateCommand()
		cmd.Store = &litestream.Store{}

		fdProvider := &MockFDProvider{
			SoftLimit:    1000,
			HardLimit:    65536,
			CurrentCount: 960, // 96% usage
		}

		handler := createHealthHandler(cmd, fdProvider)

		// Act
		req := httptest.NewRequest("GET", "/health", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		// Assert: Should return 503
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("Expected status 503 when FD usage > 95%%, got %d", w.Code)
		}
	})

	t.Run("Returns200WhenFDUsageAt90Percent", func(t *testing.T) {
		// Arrange: FD usage at 90%
		cmd := NewReplicateCommand()
		cmd.Store = &litestream.Store{}

		fdProvider := &MockFDProvider{
			SoftLimit:    1000,
			HardLimit:    65536,
			CurrentCount: 900, // 90% usage
		}

		handler := createHealthHandler(cmd, fdProvider)

		// Act
		req := httptest.NewRequest("GET", "/health", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		// Assert: Should return 200 (still healthy at 90%)
		if w.Code != http.StatusOK {
			t.Errorf("Expected status 200 at 90%% FD usage, got %d", w.Code)
		}
	})

	t.Run("Returns200WhenFDUsageExactly95Percent", func(t *testing.T) {
		// Arrange: FD usage exactly at threshold
		cmd := NewReplicateCommand()
		cmd.Store = &litestream.Store{}

		fdProvider := &MockFDProvider{
			SoftLimit:    1000,
			HardLimit:    65536,
			CurrentCount: 950, // Exactly 95%
		}

		handler := createHealthHandler(cmd, fdProvider)

		// Act
		req := httptest.NewRequest("GET", "/health", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		// Assert: At exactly 95%, should still be healthy
		if w.Code != http.StatusOK {
			t.Errorf("Expected status 200 at exactly 95%% FD usage, got %d", w.Code)
		}
	})

	t.Run("Returns200WhenFDCheckFails", func(t *testing.T) {
		// Arrange: FD check returns error (e.g., not on Linux)
		cmd := NewReplicateCommand()
		cmd.Store = &litestream.Store{}

		fdProvider := &MockFDProvider{
			SoftLimit:            1000,
			HardLimit:            65536,
			GetCurrentCountError: &FDCountError{msg: "not supported on this platform"},
		}

		handler := createHealthHandler(cmd, fdProvider)

		// Act
		req := httptest.NewRequest("GET", "/health", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		// Assert: Should return 200 (can't verify FD usage, assume healthy)
		if w.Code != http.StatusOK {
			t.Errorf("Expected status 200 when FD check fails, got %d", w.Code)
		}
	})
}

// FDCountError is a custom error type for FD count failures.
type FDCountError struct {
	msg string
}

func (e *FDCountError) Error() string {
	return e.msg
}
