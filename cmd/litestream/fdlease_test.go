package main

import (
	"testing"
	"time"
)

// TestFDLease tests the file descriptor lease/reservation system.
func TestFDLease(t *testing.T) {
	t.Run("AcquireReturnsToken", func(t *testing.T) {
		// Arrange
		lease := NewFDLease(1000) // Support 1000 FDs

		// Act
		token, err := lease.Acquire()

		// Assert
		if err != nil {
			t.Fatalf("Acquire() failed: %v", err)
		}
		if token == "" {
			t.Error("Acquire() returned empty token")
		}
	})

	t.Run("CommitIncreasesActiveCount", func(t *testing.T) {
		// Arrange
		lease := NewFDLease(1000)
		token, _ := lease.Acquire()

		// Act
		err := lease.Commit(token)

		// Assert
		if err != nil {
			t.Fatalf("Commit() failed: %v", err)
		}

		stats := lease.Stats()
		if stats.ActiveDBs != 1 {
			t.Errorf("Expected 1 active DB after commit, got %d", stats.ActiveDBs)
		}
		if stats.PendingLeases != 0 {
			t.Errorf("Expected 0 pending leases after commit, got %d", stats.PendingLeases)
		}
	})

	t.Run("ReleaseDecreasesActiveCount", func(t *testing.T) {
		// Arrange
		lease := NewFDLease(1000)
		token, _ := lease.Acquire()
		lease.Commit(token)

		// Act
		lease.Release(token)

		// Assert
		stats := lease.Stats()
		if stats.ActiveDBs != 0 {
			t.Errorf("Expected 0 active DBs after release, got %d", stats.ActiveDBs)
		}
	})

	t.Run("AcquireFailsWhenLimitReached", func(t *testing.T) {
		// Arrange: Limit allows exactly 2 databases (10 FDs + 200 overhead = 210)
		lease := NewFDLease(210)

		// Acquire and commit 2 databases
		token1, _ := lease.Acquire()
		lease.Commit(token1)
		token2, _ := lease.Acquire()
		lease.Commit(token2)

		// Act: Try to acquire a 3rd
		token3, err := lease.Acquire()

		// Assert
		if err == nil {
			t.Fatal("Expected Acquire() to fail when limit reached")
		}
		if token3 != "" {
			t.Error("Expected empty token when limit reached")
		}
	})

	t.Run("PendingLeasesCountTowardLimit", func(t *testing.T) {
		// Arrange: Limit allows 2 databases
		lease := NewFDLease(210)

		// Acquire 2 tokens but don't commit
		token1, _ := lease.Acquire()
		token2, _ := lease.Acquire()

		// Act: Try to acquire 3rd
		_, err := lease.Acquire()

		// Assert: Should fail because pending leases count toward limit
		if err == nil {
			t.Fatal("Expected Acquire() to fail when pending leases reach limit")
		}

		// Cleanup
		lease.Commit(token1)
		lease.Commit(token2)
	})

	t.Run("CommitFailsForExpiredToken", func(t *testing.T) {
		// Arrange: Lease with 100ms expiry
		lease := NewFDLeaseWithExpiry(1000, 100*time.Millisecond)
		token, _ := lease.Acquire()

		// Wait for expiration
		time.Sleep(150 * time.Millisecond)

		// Force cleanup
		lease.CleanupExpired()

		// Act
		err := lease.Commit(token)

		// Assert
		if err == nil {
			t.Fatal("Expected Commit() to fail for expired token")
		}
	})

	t.Run("CommitFailsForInvalidToken", func(t *testing.T) {
		// Arrange
		lease := NewFDLease(1000)

		// Act: Try to commit token that was never acquired
		err := lease.Commit("fake-token-12345")

		// Assert
		if err == nil {
			t.Fatal("Expected Commit() to fail for invalid token")
		}
	})

	t.Run("ReleaseFailsForInvalidToken", func(t *testing.T) {
		// Arrange
		lease := NewFDLease(1000)

		// Act
		err := lease.Release("fake-token-12345")

		// Assert
		if err == nil {
			t.Fatal("Expected Release() to fail for invalid token")
		}
	})

	t.Run("ConcurrentAcquireStaysBelowLimit", func(t *testing.T) {
		// Arrange: Limit allows 10 databases
		lease := NewFDLease(250) // (10*5)+200 = 250

		// Act: Spawn 20 goroutines trying to acquire
		successCount := make(chan bool, 20)
		for i := 0; i < 20; i++ {
			go func() {
				token, err := lease.Acquire()
				if err == nil {
					lease.Commit(token)
					successCount <- true
				} else {
					successCount <- false
				}
			}()
		}

		// Wait for all goroutines
		succeeded := 0
		for i := 0; i < 20; i++ {
			if <-successCount {
				succeeded++
			}
		}

		// Assert: Should succeed exactly 10 times
		if succeeded != 10 {
			t.Errorf("Expected exactly 10 successful acquires, got %d", succeeded)
		}

		stats := lease.Stats()
		if stats.ActiveDBs != 10 {
			t.Errorf("Expected 10 active DBs, got %d", stats.ActiveDBs)
		}
	})

	t.Run("ExpiredLeasesGetCleanedUp", func(t *testing.T) {
		// Arrange: Lease with 50ms expiry
		lease := NewFDLeaseWithExpiry(1000, 50*time.Millisecond)

		// Acquire but don't commit
		lease.Acquire()
		lease.Acquire()

		stats := lease.Stats()
		if stats.PendingLeases != 2 {
			t.Fatalf("Expected 2 pending leases, got %d", stats.PendingLeases)
		}

		// Wait for expiration
		time.Sleep(100 * time.Millisecond)

		// Act: Cleanup
		lease.CleanupExpired()

		// Assert
		stats = lease.Stats()
		if stats.PendingLeases != 0 {
			t.Errorf("Expected 0 pending leases after cleanup, got %d", stats.PendingLeases)
		}
	})
}

// TestFDLeaseBackgroundCleanup tests automatic cleanup goroutine.
func TestFDLeaseBackgroundCleanup(t *testing.T) {
	t.Run("BackgroundCleanupRemovesExpiredLeases", func(t *testing.T) {
		// Arrange: Lease with 50ms expiry, 100ms cleanup interval
		lease := NewFDLeaseWithCleanup(1000, 50*time.Millisecond, 100*time.Millisecond)
		defer lease.Stop()

		// Acquire 3 tokens without committing
		lease.Acquire()
		lease.Acquire()
		lease.Acquire()

		stats := lease.Stats()
		if stats.PendingLeases != 3 {
			t.Fatalf("Expected 3 pending leases, got %d", stats.PendingLeases)
		}

		// Wait for expiration + cleanup cycle
		time.Sleep(200 * time.Millisecond)

		// Assert: Background cleanup should have removed them
		stats = lease.Stats()
		if stats.PendingLeases != 0 {
			t.Errorf("Expected background cleanup to remove expired leases, got %d pending", stats.PendingLeases)
		}
	})
}
