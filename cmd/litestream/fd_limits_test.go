package main

import (
	"fmt"
	"testing"
)

// MockFDProvider is a test double for FDProvider that allows controlling behavior.
type MockFDProvider struct {
	// Configured values
	SoftLimit    uint64
	HardLimit    uint64
	CurrentCount int

	// Error injection
	GetLimitError      error
	SetLimitError      error
	GetCurrentCountError error

	// Call tracking
	SetLimitCalled     bool
	LastSetLimitValue  uint64
}

func (m *MockFDProvider) GetLimit() (uint64, uint64, error) {
	if m.GetLimitError != nil {
		return 0, 0, m.GetLimitError
	}
	return m.SoftLimit, m.HardLimit, nil
}

func (m *MockFDProvider) SetLimit(soft uint64) error {
	m.SetLimitCalled = true
	m.LastSetLimitValue = soft
	if m.SetLimitError != nil {
		return m.SetLimitError
	}
	// Simulate successful set by updating soft limit
	m.SoftLimit = soft
	return nil
}

func (m *MockFDProvider) GetCurrentCount() (int, error) {
	if m.GetCurrentCountError != nil {
		return 0, m.GetCurrentCountError
	}
	return m.CurrentCount, nil
}

// TestCalculateNeededFDs tests the FD calculation formula.
func TestCalculateNeededFDs(t *testing.T) {
	tests := []struct {
		name         string
		numDatabases int
		expectedFDs  uint64
	}{
		{
			name:         "Zero databases",
			numDatabases: 0,
			expectedFDs:  200, // Just overhead
		},
		{
			name:         "One database",
			numDatabases: 1,
			expectedFDs:  205, // 1*5 + 200
		},
		{
			name:         "100 databases",
			numDatabases: 100,
			expectedFDs:  700, // 100*5 + 200
		},
		{
			name:         "1000 databases",
			numDatabases: 1000,
			expectedFDs:  5200, // 1000*5 + 200
		},
		{
			name:         "10k databases",
			numDatabases: 10000,
			expectedFDs:  50200, // 10000*5 + 200
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := calculateNeededFDs(tt.numDatabases)
			if got != tt.expectedFDs {
				t.Errorf("calculateNeededFDs(%d) = %d, want %d",
					tt.numDatabases, got, tt.expectedFDs)
			}
		})
	}
}

// TestCalculateMaxDatabasesFromLimit tests reverse calculation.
func TestCalculateMaxDatabasesFromLimit(t *testing.T) {
	tests := []struct {
		name     string
		fdLimit  uint64
		expected int
	}{
		{
			name:     "Limit below overhead",
			fdLimit:  100,
			expected: 0,
		},
		{
			name:     "Limit equals overhead",
			fdLimit:  200,
			expected: 0,
		},
		{
			name:     "Just above overhead",
			fdLimit:  205,
			expected: 1, // (205-200)/5 = 1
		},
		{
			name:     "Default soft limit (1024)",
			fdLimit:  1024,
			expected: 164, // (1024-200)/5 = 164
		},
		{
			name:     "Common hard limit (65536)",
			fdLimit:  65536,
			expected: 13067, // (65536-200)/5 = 13067
		},
		{
			name:     "High limit (1M)",
			fdLimit:  1048576,
			expected: 209675, // (1048576-200)/5 = 209675
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := calculateMaxDatabasesFromLimit(tt.fdLimit)
			if got != tt.expected {
				t.Errorf("calculateMaxDatabasesFromLimit(%d) = %d, want %d",
					tt.fdLimit, got, tt.expected)
			}
		})
	}
}

// TestCalculateRoundTrip verifies the formulas are consistent.
func TestCalculateRoundTrip(t *testing.T) {
	testCases := []int{0, 1, 10, 100, 1000, 10000}

	for _, numDBs := range testCases {
		t.Run("RoundTrip", func(t *testing.T) {
			// Calculate needed FDs
			neededFDs := calculateNeededFDs(numDBs)

			// Calculate max DBs from that limit
			maxDBs := calculateMaxDatabasesFromLimit(neededFDs)

			// Should get back at least the original number
			if maxDBs < numDBs {
				t.Errorf("Round trip failed: %d DBs -> %d FDs -> %d DBs",
					numDBs, neededFDs, maxDBs)
			}
		})
	}
}

// TestGetFDLimit tests reading current FD limits.
func TestGetFDLimit(t *testing.T) {
	limit, err := getFDLimit()
	if err != nil {
		t.Fatalf("getFDLimit() failed: %v", err)
	}

	// Sanity check: limit should be reasonable
	if limit < 256 {
		t.Errorf("FD limit suspiciously low: %d", limit)
	}

	if limit > 10000000 {
		t.Errorf("FD limit suspiciously high: %d", limit)
	}

	t.Logf("Current FD soft limit: %d", limit)
}

// TestGetCurrentFDCount tests FD counting (best effort).
func TestGetCurrentFDCount(t *testing.T) {
	count, err := getCurrentFDCount()
	if err != nil {
		// This is expected to fail on non-Linux systems
		t.Skipf("getCurrentFDCount() not supported on this platform: %v", err)
	}

	// Sanity check: should have at least a few FDs open
	if count < 3 {
		t.Errorf("FD count suspiciously low: %d (expected at least 3 for stdin/stdout/stderr)", count)
	}

	// Should be less than 1000 for a simple test process
	if count > 1000 {
		t.Errorf("FD count suspiciously high for test process: %d", count)
	}

	t.Logf("Current FD count: %d", count)
}

// TestCheckAndRaiseFDLimits tests the FD limit raising logic with real system calls.
func TestCheckAndRaiseFDLimits(t *testing.T) {
	provider := &SystemFDProvider{}

	t.Run("SmallNumberOfDatabases", func(t *testing.T) {
		// Should succeed for small number
		err := checkAndRaiseFDLimits(provider, 10)
		if err != nil {
			t.Errorf("checkAndRaiseFDLimits(provider, 10) failed: %v", err)
		}
	})

	t.Run("ReasonableNumberOfDatabases", func(t *testing.T) {
		// Should succeed for reasonable number
		err := checkAndRaiseFDLimits(provider, 1000)
		if err != nil {
			t.Errorf("checkAndRaiseFDLimits(provider, 1000) failed: %v", err)
		}
	})

	t.Run("VeryLargeNumberMayFail", func(t *testing.T) {
		// May fail if hard limit is too low
		err := checkAndRaiseFDLimits(provider, 1000000)
		// Don't fail test if this fails - it's expected on systems with low limits
		if err != nil {
			t.Logf("checkAndRaiseFDLimits(provider, 1000000) failed as expected: %v", err)
		}
	})
}

// TestCheckAndRaiseFDLimits_WithMock tests business logic using mocked FD operations.
func TestCheckAndRaiseFDLimits_WithMock(t *testing.T) {
	t.Run("DoesNotRaiseLimitWhenSufficient", func(t *testing.T) {
		// Arrange: Current limit is already sufficient for 10 databases
		// 10 DBs need (10*5)+200 = 250 FDs
		mock := &MockFDProvider{
			SoftLimit: 1000,
			HardLimit: 65536,
		}

		// Act
		err := checkAndRaiseFDLimits(mock, 10)

		// Assert
		if err != nil {
			t.Errorf("Expected no error, got: %v", err)
		}
		if mock.SetLimitCalled {
			t.Errorf("SetLimit should not be called when current limit is sufficient")
		}
	})

	t.Run("RaisesLimitWhenInsufficient", func(t *testing.T) {
		// Arrange: Current limit is too low
		// 100 DBs need (100*5)+200 = 700 FDs, but we only have 500
		mock := &MockFDProvider{
			SoftLimit: 500,
			HardLimit: 65536,
		}

		// Act
		err := checkAndRaiseFDLimits(mock, 100)

		// Assert
		if err != nil {
			t.Errorf("Expected no error, got: %v", err)
		}
		if !mock.SetLimitCalled {
			t.Errorf("SetLimit should be called when limit is insufficient")
		}
		if mock.LastSetLimitValue != 700 {
			t.Errorf("Expected SetLimit(700), got SetLimit(%d)", mock.LastSetLimitValue)
		}
	})

	t.Run("CapsToHardLimitWhenNeededExceedsHard", func(t *testing.T) {
		// Arrange: Need 5000 FDs but hard limit is only 2000
		// 1000 DBs need (1000*5)+200 = 5200 FDs
		mock := &MockFDProvider{
			SoftLimit: 1000,
			HardLimit: 2000,
		}

		// Act
		err := checkAndRaiseFDLimits(mock, 1000)

		// Assert
		if err == nil {
			t.Errorf("Expected error when hard limit is insufficient")
		}
		if !mock.SetLimitCalled {
			t.Errorf("Should attempt to raise to hard limit")
		}
		if mock.LastSetLimitValue != 2000 {
			t.Errorf("Expected SetLimit(2000) [hard limit], got SetLimit(%d)", mock.LastSetLimitValue)
		}
	})

	t.Run("PropagatesGetLimitError", func(t *testing.T) {
		// Arrange: GetLimit fails
		mock := &MockFDProvider{
			GetLimitError: fmt.Errorf("permission denied"),
		}

		// Act
		err := checkAndRaiseFDLimits(mock, 10)

		// Assert
		if err == nil {
			t.Errorf("Expected error to be propagated")
		}
		if mock.SetLimitCalled {
			t.Errorf("SetLimit should not be called when GetLimit fails")
		}
	})

	t.Run("PropagatesSetLimitError", func(t *testing.T) {
		// Arrange: SetLimit fails
		mock := &MockFDProvider{
			SoftLimit:     500,
			HardLimit:     65536,
			SetLimitError: fmt.Errorf("operation not permitted"),
		}

		// Act
		err := checkAndRaiseFDLimits(mock, 100) // Needs 700

		// Assert
		if err == nil {
			t.Errorf("Expected SetLimit error to be propagated")
		}
	})

	t.Run("CalculatesNeededFDsCorrectly", func(t *testing.T) {
		// Arrange: Test that the formula is applied correctly
		// For 50 DBs: (50*5)+200 = 450 FDs needed
		mock := &MockFDProvider{
			SoftLimit: 400, // Insufficient
			HardLimit: 65536,
		}

		// Act
		err := checkAndRaiseFDLimits(mock, 50)

		// Assert
		if err != nil {
			t.Errorf("Unexpected error: %v", err)
		}
		// Should try to raise to exactly 450 (not 451, not 449)
		if mock.LastSetLimitValue != 450 {
			t.Errorf("Formula miscalculated: expected 450, got %d", mock.LastSetLimitValue)
		}
	})

	t.Run("BoundaryCase_ExactlyAtLimit", func(t *testing.T) {
		// Arrange: Current soft limit is EXACTLY what we need
		// 10 DBs need (10*5)+200 = 250 FDs
		mock := &MockFDProvider{
			SoftLimit: 250,
			HardLimit: 65536,
		}

		// Act
		err := checkAndRaiseFDLimits(mock, 10)

		// Assert
		if err != nil {
			t.Errorf("Expected no error at boundary, got: %v", err)
		}
		if mock.SetLimitCalled {
			t.Errorf("Should not call SetLimit when exactly at limit")
		}
	})

	t.Run("BoundaryCase_OneBelow", func(t *testing.T) {
		// Arrange: Current soft limit is ONE LESS than needed
		// 10 DBs need 250 FDs, we have 249
		mock := &MockFDProvider{
			SoftLimit: 249,
			HardLimit: 65536,
		}

		// Act
		err := checkAndRaiseFDLimits(mock, 10)

		// Assert
		if err != nil {
			t.Errorf("Unexpected error: %v", err)
		}
		if !mock.SetLimitCalled {
			t.Errorf("Must call SetLimit when one below needed (249 < 250)")
		}
		if mock.LastSetLimitValue != 250 {
			t.Errorf("Expected SetLimit(250), got SetLimit(%d)", mock.LastSetLimitValue)
		}
	})

	t.Run("BoundaryCase_OneAbove", func(t *testing.T) {
		// Arrange: Current soft limit is ONE MORE than needed
		// 10 DBs need 250 FDs, we have 251
		mock := &MockFDProvider{
			SoftLimit: 251,
			HardLimit: 65536,
		}

		// Act
		err := checkAndRaiseFDLimits(mock, 10)

		// Assert
		if err != nil {
			t.Errorf("Expected no error, got: %v", err)
		}
		if mock.SetLimitCalled {
			t.Errorf("Should not call SetLimit when above needed (251 > 250)")
		}
	})
}

// TestValidateMaxDatabases tests validation of max-databases config against FD limits.
func TestValidateMaxDatabases(t *testing.T) {
	t.Run("FailsWhenMaxDatabasesExceedsFDCapacity", func(t *testing.T) {
		// Arrange: Config says max 1000 databases, but FD limit only supports 100
		// 1000 DBs need 5200 FDs, but hard limit is only 700
		mock := &MockFDProvider{
			SoftLimit: 500,
			HardLimit: 700, // Can only support (700-200)/5 = 100 databases
		}

		maxDatabases := 1000

		// Act
		err := validateMaxDatabases(mock, maxDatabases)

		// Assert
		if err == nil {
			t.Fatal("Expected error when max-databases exceeds FD capacity")
		}

		expectedMsg := "max-databases 1000 exceeds file descriptor capacity"
		if err.Error() != expectedMsg && !contains(err.Error(), "max-databases") {
			t.Errorf("Expected error about max-databases, got: %v", err)
		}
	})

	t.Run("SucceedsWhenMaxDatabasesWithinCapacity", func(t *testing.T) {
		// Arrange: Config says max 100 databases, FD limit supports 164
		// 100 DBs need 700 FDs, hard limit is 1024 (supports 164 DBs)
		mock := &MockFDProvider{
			SoftLimit: 500,
			HardLimit: 1024,
		}

		maxDatabases := 100

		// Act
		err := validateMaxDatabases(mock, maxDatabases)

		// Assert
		if err != nil {
			t.Errorf("Expected no error, got: %v", err)
		}
	})

	t.Run("SucceedsAtExactCapacity", func(t *testing.T) {
		// Arrange: Config says max 100 databases, FD limit supports exactly 100
		// 100 DBs need 700 FDs
		mock := &MockFDProvider{
			SoftLimit: 500,
			HardLimit: 700, // (700-200)/5 = 100 exactly
		}

		maxDatabases := 100

		// Act
		err := validateMaxDatabases(mock, maxDatabases)

		// Assert
		if err != nil {
			t.Errorf("Expected no error at exact capacity, got: %v", err)
		}
	})

	t.Run("FailsWhenOneDatabaseOverCapacity", func(t *testing.T) {
		// Arrange: Config says max 101 databases, FD limit only supports 100
		mock := &MockFDProvider{
			SoftLimit: 500,
			HardLimit: 700, // Supports 100 databases
		}

		maxDatabases := 101

		// Act
		err := validateMaxDatabases(mock, maxDatabases)

		// Assert
		if err == nil {
			t.Fatal("Expected error when max-databases is one over capacity")
		}
	})
}

// Helper function for string contains check.
func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > len(substr) &&
		(s[:len(substr)] == substr || s[len(s)-len(substr):] == substr ||
		 findSubstring(s, substr)))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
