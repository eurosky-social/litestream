package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/benbjohnson/litestream"
)

// Helper function to create a test SQLite database.
func createTestDB(t *testing.T, path string) {
	t.Helper()
	
	// Create parent directory if needed
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("Failed to create directory %s: %v", dir, err)
	}
	
	// Write SQLite header magic bytes
	sqliteHeader := []byte("SQLite format 3\x00")
	// Pad to minimum SQLite file size (100 bytes is safe)
	data := make([]byte, 100)
	copy(data, sqliteHeader)
	
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatalf("Failed to create test database %s: %v", path, err)
	}
}

// Test that directory monitoring uses exponential backoff on scan failures
func TestReplicateCommand_DirectoryMonitoringBackoff(t *testing.T) {
	// This test verifies that when directory scans fail repeatedly,
	// the monitoring loop uses exponential backoff to reduce load

	cmd := &ReplicateCommand{
		directoryScanBackoff: litestream.NewExponentialBackoff(30 * time.Second),
	}

	// Initial interval should be base (30s)
	if got, want := cmd.directoryScanBackoff.NextInterval(), 30*time.Second; got != want {
		t.Fatalf("Initial backoff interval=%v, want %v", got, want)
	}

	// Simulate scan failure - should increase backoff
	cmd.directoryScanBackoff.RecordFailure()
	if got, want := cmd.directoryScanBackoff.NextInterval(), 60*time.Second; got != want {
		t.Fatalf("After failure: backoff interval=%v, want %v", got, want)
	}

	// Simulate success - should reset to base
	cmd.directoryScanBackoff.RecordSuccess()
	if got, want := cmd.directoryScanBackoff.NextInterval(), 30*time.Second; got != want {
		t.Fatalf("After success: backoff interval=%v, want reset to %v", got, want)
	}
}

// Test that ReplicateCommand has its own FDLease instance instead of using global
func TestReplicateCommand_HasFDLeaseInstance(t *testing.T) {
	cmd := NewReplicateCommand()

	// ReplicateCommand should have its own fdLease field
	if cmd.fdLease == nil {
		t.Fatal("ReplicateCommand should have fdLease instance, got nil")
	}
}

// Test that ReplicateCommand methods use instance fdLease not global
func TestReplicateCommand_UsesInstanceFDLease(t *testing.T) {
	cmd := NewReplicateCommand()

	// Test acquiring through the command's instance
	token, err := cmd.fdLease.Acquire()
	if err != nil {
		t.Fatalf("Failed to acquire FD slot from instance: %v", err)
	}

	// Commit the token
	if err := cmd.fdLease.Commit(token); err != nil {
		t.Fatalf("Failed to commit FD slot: %v", err)
	}

	// Should be able to release using same instance
	if err := cmd.fdLease.Release(token); err != nil {
		t.Fatalf("Failed to release FD slot: %v", err)
	}
}

// RED: Test that checkForNewDatabases records failures in backoff
func TestReplicateCommand_CheckForNewDatabases_RecordsFailures(t *testing.T) {
	cmd := NewReplicateCommand()
	dbConfig := &DBConfig{
		Directory: "/nonexistent/invalid/path",
		Pattern:   "*.db",
	}
	cmd.watchedDirs = map[string]*DBConfig{
		"/nonexistent/invalid/path": dbConfig,
	}

	// Initial backoff should be at base interval
	initialInterval := cmd.directoryScanBackoff.NextInterval()

	// Call checkForNewDatabases - should fail and increase backoff
	cmd.checkForNewDatabases(context.Background())

	// Backoff should have increased after failure
	newInterval := cmd.directoryScanBackoff.NextInterval()
	if newInterval <= initialInterval {
		t.Fatalf("Backoff interval should increase after scan failure: got %v, want > %v", newInterval, initialInterval)
	}
}

// TestFindSQLiteDatabases_Symlinks tests symlink handling.
func TestFindSQLiteDatabases_Symlinks(t *testing.T) {
	t.Run("SkipSymlinks", func(t *testing.T) {
		tmpDir := t.TempDir()
		
		// Create a real database
		realDB := filepath.Join(tmpDir, "real.db")
		createTestDB(t, realDB)
		
		// Create a symlink to a database outside tmpDir
		externalDir := t.TempDir()
		externalDB := filepath.Join(externalDir, "external.db")
		createTestDB(t, externalDB)
		
		symlinkDB := filepath.Join(tmpDir, "symlink.db")
		if err := os.Symlink(externalDB, symlinkDB); err != nil {
			t.Fatalf("Failed to create symlink: %v", err)
		}
		
		// Find databases WITHOUT following symlinks
		dbs, err := FindSQLiteDatabases(tmpDir, "*.db", false, false)
		if err != nil {
			t.Fatalf("FindSQLiteDatabases failed: %v", err)
		}
		
		// Should only find the real database
		if len(dbs) != 1 {
			t.Errorf("Expected 1 database, found %d: %v", len(dbs), dbs)
		}
		
		if len(dbs) > 0 && dbs[0] != realDB {
			t.Errorf("Expected %s, got %s", realDB, dbs[0])
		}
		
		t.Logf("Found databases (skip symlinks): %v", dbs)
	})

	t.Run("FollowSymlinks", func(t *testing.T) {
		tmpDir := t.TempDir()
		
		// Create a real database
		realDB := filepath.Join(tmpDir, "real.db")
		createTestDB(t, realDB)
		
		// Create a symlink to another database INSIDE tmpDir
		subDir := filepath.Join(tmpDir, "subdir")
		if err := os.MkdirAll(subDir, 0755); err != nil {
			t.Fatalf("Failed to create subdir: %v", err)
		}
		
		targetDB := filepath.Join(subDir, "target.db")
		createTestDB(t, targetDB)
		
		symlinkDB := filepath.Join(tmpDir, "symlink.db")
		if err := os.Symlink(targetDB, symlinkDB); err != nil {
			t.Fatalf("Failed to create symlink: %v", err)
		}
		
		// Find databases WITH following symlinks
		dbs, err := FindSQLiteDatabases(tmpDir, "*.db", false, true)
		if err != nil {
			t.Fatalf("FindSQLiteDatabases failed: %v", err)
		}
		
		// Should find both real.db and the symlink target
		if len(dbs) < 1 {
			t.Errorf("Expected at least 1 database, found %d: %v", len(dbs), dbs)
		}
		
		t.Logf("Found databases (follow symlinks): %v", dbs)
	})

	t.Run("BlockSymlinksOutsideDirectory", func(t *testing.T) {
		tmpDir := t.TempDir()
		
		// Create a real database inside tmpDir
		realDB := filepath.Join(tmpDir, "real.db")
		createTestDB(t, realDB)
		
		// Create a database OUTSIDE tmpDir
		externalDir := t.TempDir()
		externalDB := filepath.Join(externalDir, "external.db")
		createTestDB(t, externalDB)
		
		// Create a symlink inside tmpDir pointing outside
		symlinkDB := filepath.Join(tmpDir, "escape.db")
		if err := os.Symlink(externalDB, symlinkDB); err != nil {
			t.Fatalf("Failed to create symlink: %v", err)
		}
		
		// Find databases WITH following symlinks
		dbs, err := FindSQLiteDatabases(tmpDir, "*.db", false, true)
		if err != nil {
			t.Fatalf("FindSQLiteDatabases failed: %v", err)
		}
		
		// Should only find real.db, not the external one
		if len(dbs) != 1 {
			t.Errorf("Expected 1 database (symlink outside should be blocked), found %d: %v", len(dbs), dbs)
		}
		
		if len(dbs) > 0 && dbs[0] != realDB {
			t.Errorf("Expected %s, got %s", realDB, dbs[0])
		}
		
		t.Logf("Found databases (symlink outside blocked): %v", dbs)
	})

	t.Run("BrokenSymlinks", func(t *testing.T) {
		tmpDir := t.TempDir()
		
		// Create a real database
		realDB := filepath.Join(tmpDir, "real.db")
		createTestDB(t, realDB)
		
		// Create a broken symlink
		brokenSymlink := filepath.Join(tmpDir, "broken.db")
		if err := os.Symlink("/nonexistent/path/to/db.db", brokenSymlink); err != nil {
			t.Fatalf("Failed to create broken symlink: %v", err)
		}
		
		// Find databases - should handle broken symlink gracefully
		dbs, err := FindSQLiteDatabases(tmpDir, "*.db", false, true)
		if err != nil {
			t.Fatalf("FindSQLiteDatabases failed: %v", err)
		}
		
		// Should find only the real database, skip broken symlink
		if len(dbs) != 1 {
			t.Errorf("Expected 1 database (broken symlink should be skipped), found %d: %v", len(dbs), dbs)
		}
		
		if len(dbs) > 0 && dbs[0] != realDB {
			t.Errorf("Expected %s, got %s", realDB, dbs[0])
		}
		
		t.Logf("Found databases (broken symlink skipped): %v", dbs)
	})
}
