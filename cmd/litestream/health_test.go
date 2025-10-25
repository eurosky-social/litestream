package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/benbjohnson/litestream"
)

// TestHealthEndpoint tests the /health endpoint for Kubernetes probes.
func TestHealthEndpoint(t *testing.T) {
	tests := []struct {
		name               string
		storeOpen          bool
		fdCurrentCount     int
		fdCountError       error
		expectedStatusCode int
	}{
		{
			name:               "Healthy_50PercentFDUsage",
			storeOpen:          true,
			fdCurrentCount:     500, // 50% of 1000
			expectedStatusCode: http.StatusOK,
		},
		{
			name:               "Unhealthy_StoreClosed",
			storeOpen:          false,
			fdCurrentCount:     500,
			expectedStatusCode: http.StatusServiceUnavailable,
		},
		{
			name:               "Unhealthy_96PercentFDUsage",
			storeOpen:          true,
			fdCurrentCount:     960, // 96% of 1000
			expectedStatusCode: http.StatusServiceUnavailable,
		},
		{
			name:               "Healthy_90PercentFDUsage",
			storeOpen:          true,
			fdCurrentCount:     900, // 90% of 1000
			expectedStatusCode: http.StatusOK,
		},
		{
			name:               "Healthy_Exactly95PercentFDUsage",
			storeOpen:          true,
			fdCurrentCount:     950, // Exactly 95%
			expectedStatusCode: http.StatusOK,
		},
		{
			name:               "Healthy_FDCheckFails",
			storeOpen:          true,
			fdCountError:       fmt.Errorf("not supported on this platform"),
			expectedStatusCode: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := NewReplicateCommand()
			if tt.storeOpen {
				cmd.Store = &litestream.Store{}
			}

			fdProvider := &MockFDProvider{
				SoftLimit:            1000,
				HardLimit:            65536,
				CurrentCount:         tt.fdCurrentCount,
				GetCurrentCountError: tt.fdCountError,
			}

			handler := createHealthHandler(cmd, fdProvider)
			req := httptest.NewRequest("GET", "/health", nil)
			w := httptest.NewRecorder()

			handler.ServeHTTP(w, req)

			if w.Code != tt.expectedStatusCode {
				t.Errorf("Expected status %d, got %d", tt.expectedStatusCode, w.Code)
			}
		})
	}
}
