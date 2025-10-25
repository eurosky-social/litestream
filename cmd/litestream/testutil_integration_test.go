package main_test

import (
	"github.com/prometheus/client_golang/prometheus"

	main "github.com/benbjohnson/litestream/cmd/litestream"
)

// getCounterVecValue is a test helper that delegates to the shared GetCounterVecValue function from main package.
// This wrapper maintains backward compatibility with existing test code.
func getCounterVecValue(counterVec *prometheus.CounterVec, labelValues ...string) (float64, error) {
	return main.GetCounterVecValue(counterVec, labelValues...)
}
