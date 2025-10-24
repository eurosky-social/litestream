package main

import (
	"log/slog"
	"net/http"
)

// createHealthHandler creates an HTTP handler for Kubernetes health probes.
// Returns 200 OK when healthy, 503 Service Unavailable when unhealthy.
func createHealthHandler(cmd *ReplicateCommand, fdProvider FDProvider) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Check 1: Store must be open
		if cmd.Store == nil {
			slog.Warn("health check failed: store is closed")
			http.Error(w, "store closed", http.StatusServiceUnavailable)
			return
		}

		// Check 2: FD usage must be below 95%
		currentFDs, err := fdProvider.GetCurrentCount()
		if err != nil {
			// If we can't check FD usage (e.g., not on Linux), assume healthy
			slog.Debug("health check: unable to check FD usage", "error", err)
			w.WriteHeader(http.StatusOK)
			return
		}

		softLimit, _, err := fdProvider.GetLimit()
		if err != nil {
			// Can't get limit, assume healthy
			slog.Debug("health check: unable to get FD limit", "error", err)
			w.WriteHeader(http.StatusOK)
			return
		}

		fdUsagePercent := (float64(currentFDs) / float64(softLimit)) * 100

		// Unhealthy if FD usage > 95%
		if fdUsagePercent > 95 {
			slog.Warn("health check failed: FD usage too high",
				"current_fds", currentFDs,
				"limit", softLimit,
				"usage_percent", fdUsagePercent)
			http.Error(w, "file descriptor usage too high", http.StatusServiceUnavailable)
			return
		}

		// All checks passed
		w.WriteHeader(http.StatusOK)
	})
}
