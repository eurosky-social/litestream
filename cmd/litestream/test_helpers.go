package main

import (
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// GetCounterVecValue extracts the value of a CounterVec for specific label values.
// This is a shared test utility used across both main and main_test packages.
func GetCounterVecValue(counterVec *prometheus.CounterVec, labelValues ...string) (float64, error) {
	counter, err := counterVec.GetMetricWithLabelValues(labelValues...)
	if err != nil {
		return 0, err
	}
	metric := &dto.Metric{}
	if err := counter.Write(metric); err != nil {
		return 0, err
	}
	return metric.GetCounter().GetValue(), nil
}
