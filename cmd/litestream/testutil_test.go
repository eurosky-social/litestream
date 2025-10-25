package main

import (
	"github.com/prometheus/client_golang/prometheus"
)

// getCounterVecValue is a test helper that delegates to the shared GetCounterVecValue function.
// This wrapper maintains backward compatibility with existing test code.
func getCounterVecValue(counterVec *prometheus.CounterVec, labelValues ...string) (float64, error) {
	return GetCounterVecValue(counterVec, labelValues...)
}
