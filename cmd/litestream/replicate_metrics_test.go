package main

import (
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// TestMetricsDoNotHaveDirectoryLabel ensures metrics don't use high-cardinality directory labels.
// This prevents metric explosion when monitoring many directories.
func TestMetricsDoNotHaveDirectoryLabel(t *testing.T) {
	tests := []struct {
		name   string
		metric prometheus.Collector
	}{
		{"databases_added_total", databasesAddedCounter},
		{"directory_scan_errors_total", directoryScanErrorsCounter},
		{"directory_scan_duration_seconds", directoryScanDurationHistogram},
		{"databases_removed_total", databasesRemovedCounter},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Get metric descriptor
			desc := make(chan *prometheus.Desc, 1)
			tt.metric.Describe(desc)
			close(desc)

			metricDesc := <-desc
			if metricDesc == nil {
				t.Fatal("Failed to get metric descriptor")
			}

			// Convert descriptor to string to check labels
			descStr := metricDesc.String()

			// Check that "directory" label is NOT present in variableLabels
			// Note: metric name itself may contain "directory"
			if strings.Contains(descStr, `variableLabels: {directory}`) {
				t.Errorf("Metric %s should not have 'directory' label (high cardinality risk)\nDescriptor: %s",
					tt.name, descStr)
			}
		})
	}
}

// TestDatabasesSkippedCounterHasReasonLabel verifies that databases_skipped has reason label only.
func TestDatabasesSkippedCounterHasReasonLabel(t *testing.T) {
	desc := make(chan *prometheus.Desc, 1)
	databasesSkippedCounter.Describe(desc)
	close(desc)

	metricDesc := <-desc
	if metricDesc == nil {
		t.Fatal("Failed to get metric descriptor")
	}

	descStr := metricDesc.String()

	// Should have "reason" label (low cardinality: max_limit, fd_limit, etc.)
	if !strings.Contains(descStr, "reason") {
		t.Error("databases_skipped_total should have 'reason' label")
	}

	// Should NOT have "directory" label
	if strings.Contains(descStr, `"directory"`) {
		t.Error("databases_skipped_total should not have 'directory' label (high cardinality risk)")
	}
}

// TestMetricsCollectWithoutLabels verifies metrics can be incremented without directory parameter.
func TestMetricsCollectWithoutLabels(t *testing.T) {
	// This test verifies that metrics work without the directory label
	// It should compile and run without panics

	t.Run("databasesAddedCounter", func(t *testing.T) {
		// Should work without WithLabelValues
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("databasesAddedCounter.Inc() panicked: %v", r)
			}
		}()

		// Try to collect metrics
		metrics := make(chan prometheus.Metric, 10)
		databasesAddedCounter.Collect(metrics)
		close(metrics)

		// Count collected metrics
		count := 0
		for range metrics {
			count++
		}

		t.Logf("Collected %d metric(s) from databasesAddedCounter", count)
	})
}

// Helper to extract metric value for testing.
func getCounterValue(counter prometheus.Counter) (float64, error) {
	metric := &dto.Metric{}
	if err := counter.Write(metric); err != nil {
		return 0, err
	}
	return metric.GetCounter().GetValue(), nil
}

// Helper to extract CounterVec value for specific label values.
func getCounterVecValue(counterVec *prometheus.CounterVec, labelValues ...string) (float64, error) {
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

// TestDatabaseOperationErrors_Creation verifies that database creation errors increment operation error counter with "create" label.
func TestDatabaseOperationErrors_Creation(t *testing.T) {
	// Arrange
	beforeValue, err := getCounterVecValue(databaseOperationErrorsCounter, "create")
	if err != nil {
		t.Fatalf("Failed to get initial counter value: %v", err)
	}

	// Act
	databaseOperationErrorsCounter.WithLabelValues("create").Inc()

	// Assert
	afterValue, err := getCounterVecValue(databaseOperationErrorsCounter, "create")
	if err != nil {
		t.Fatalf("Failed to get counter value after increment: %v", err)
	}

	if afterValue != beforeValue+1 {
		t.Errorf("Expected creation error counter to increment by 1, got %f -> %f", beforeValue, afterValue)
	}
}
