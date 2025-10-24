package main

import (
	"testing"
	"time"
)

// TestBinaryJitter tests the van der Corput sequence jitter function.
func TestBinaryJitter(t *testing.T) {
	t.Run("FirstDatabaseAt50Percent", func(t *testing.T) {
		// Index 0 should map to 0.5 (50%)
		result := binaryJitter(0)
		expected := 0.5

		if result != expected {
			t.Errorf("binaryJitter(0) = %f, want %f", result, expected)
		}
	})

	t.Run("SecondDatabaseAt25Percent", func(t *testing.T) {
		// Index 1 should map to 0.25 (van der Corput)
		result := binaryJitter(1)
		expected := 0.25

		if result != expected {
			t.Errorf("binaryJitter(1) = %f, want %f", result, expected)
		}
	})

	t.Run("ThirdDatabaseAt75Percent", func(t *testing.T) {
		// Index 2 should map to 0.75
		result := binaryJitter(2)
		expected := 0.75

		if result != expected {
			t.Errorf("binaryJitter(2) = %f, want %f", result, expected)
		}
	})

	t.Run("FourthDatabaseAt125Percent", func(t *testing.T) {
		// Index 3 should map to 0.125 (1/8)
		result := binaryJitter(3)
		expected := 0.125

		if result != expected {
			t.Errorf("binaryJitter(3) = %f, want %f", result, expected)
		}
	})

	t.Run("VanDerCorputSequence", func(t *testing.T) {
		// Test first 8 values of van der Corput sequence (base 2)
		expected := []float64{
			0.5,     // 0: 1 → 0.1
			0.25,    // 1: 10 → 0.01
			0.75,    // 2: 11 → 0.11
			0.125,   // 3: 100 → 0.001
			0.625,   // 4: 101 → 0.101
			0.375,   // 5: 110 → 0.011
			0.875,   // 6: 111 → 0.111
			0.0625,  // 7: 1000 → 0.0001
		}

		for i, exp := range expected {
			result := binaryJitter(i)
			if result != exp {
				t.Errorf("binaryJitter(%d) = %f, want %f", i, result, exp)
			}
		}
	})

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
