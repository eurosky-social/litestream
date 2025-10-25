package main

import (
	"math"
	"testing"
	"time"
)

// TestBinaryJitter tests the van der Corput sequence jitter function.
func TestBinaryJitter(t *testing.T) {
	tests := []struct {
		index    int
		expected float64
	}{
		{0, 0.5},     // 1 → 0.1
		{1, 0.25},    // 10 → 0.01
		{2, 0.75},    // 11 → 0.11
		{3, 0.125},   // 100 → 0.001
		{4, 0.625},   // 101 → 0.101
		{5, 0.375},   // 110 → 0.011
		{6, 0.875},   // 111 → 0.111
		{7, 0.0625},  // 1000 → 0.0001
	}

	for _, tt := range tests {
		result := binaryJitter(tt.index)
		// Use epsilon comparison for floating-point values
		// Floating-point arithmetic can produce values like 0.6249999998 instead of 0.625
		epsilon := 1e-9
		if math.Abs(result-tt.expected) > epsilon {
			t.Errorf("binaryJitter(%d) = %f, want %f (diff: %e)", tt.index, result, tt.expected, math.Abs(result-tt.expected))
		}
	}

	t.Run("AllValuesInRange", func(t *testing.T) {
		// Test that all values are in [0, 1] range
		for i := 0; i < 100; i++ {
			result := binaryJitter(i)
			if result < 0 || result > 1 {
				t.Errorf("binaryJitter(%d) = %f, expected value in [0, 1]", i, result)
			}
		}
	})

	t.Run("ValuesAreUnique", func(t *testing.T) {
		// For first 16 values, all should be unique
		seen := make(map[float64]bool)
		for i := 0; i < 16; i++ {
			result := binaryJitter(i)
			if seen[result] {
				t.Errorf("binaryJitter(%d) = %f, duplicate value", i, result)
			}
			seen[result] = true
		}

		if len(seen) != 16 {
			t.Errorf("Expected 16 unique values, got %d", len(seen))
		}
	})
}

// TestCalculateJitteredDelay tests delay calculation from jitter percentage.
func TestCalculateJitteredDelay(t *testing.T) {
	t.Run("FirstDatabaseHalfInterval", func(t *testing.T) {
		interval := 30 * time.Second
		index := 0

		delay := calculateJitteredDelay(interval, index)
		expected := 15 * time.Second // 50% of 30s

		if delay != expected {
			t.Errorf("calculateJitteredDelay(30s, 0) = %v, want %v", delay, expected)
		}
	})

	t.Run("SecondDatabaseQuarterInterval", func(t *testing.T) {
		interval := 40 * time.Second
		index := 1

		delay := calculateJitteredDelay(interval, index)
		expected := 10 * time.Second // 25% of 40s

		if delay != expected {
			t.Errorf("calculateJitteredDelay(40s, 1) = %v, want %v", delay, expected)
		}
	})

	t.Run("ThirdDatabaseThreeQuartersInterval", func(t *testing.T) {
		interval := 20 * time.Second
		index := 2

		delay := calculateJitteredDelay(interval, index)
		expected := 15 * time.Second // 75% of 20s

		if delay != expected {
			t.Errorf("calculateJitteredDelay(20s, 2) = %v, want %v", delay, expected)
		}
	})

	t.Run("DelaysSpreadEvenly", func(t *testing.T) {
		interval := 30 * time.Second

		// Get delays for first 4 databases
		delays := make([]time.Duration, 4)
		for i := 0; i < 4; i++ {
			delays[i] = calculateJitteredDelay(interval, i)
		}

		// Delays should be: 15s, 22.5s, 7.5s, 26.25s
		// All should be different
		seen := make(map[time.Duration]bool)
		for i, d := range delays {
			if seen[d] {
				t.Errorf("Duplicate delay at index %d: %v", i, d)
			}
			seen[d] = true

			// All delays should be within interval
			if d < 0 || d > interval {
				t.Errorf("Delay at index %d (%v) outside interval [0, %v]", i, d, interval)
			}
		}
	})
}
