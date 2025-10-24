package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestAddJitter tests the jitter function.
func TestAddJitter(t *testing.T) {
	t.Run("ZeroJitter", func(t *testing.T) {
		interval := 30 * time.Second
		result := addJitter(interval, 0)
		if result != interval {
			t.Errorf("addJitter(%v, 0) = %v, want %v", interval, result, interval)
		}
	})

	t.Run("NegativeJitter", func(t *testing.T) {
		interval := 30 * time.Second
		result := addJitter(interval, -0.5)
		if result != interval {
			t.Errorf("addJitter(%v, -0.5) = %v, want %v", interval, result, interval)
		}
	})

	t.Run("HalfJitter", func(t *testing.T) {
		interval := 30 * time.Second
		jitterFactor := 0.5
		
		// Run multiple times to check distribution
		for i := 0; i < 100; i++ {
			result := addJitter(interval, jitterFactor)
			
			// Should be within ±50% of original
			minExpected := time.Duration(float64(interval) * 0.5)
			maxExpected := time.Duration(float64(interval) * 1.5)
			
			if result < minExpected || result > maxExpected {
				t.Errorf("addJitter(%v, %v) = %v, want between %v and %v",
					interval, jitterFactor, result, minExpected, maxExpected)
			}
			
			// Should never be negative
			if result < 0 {
				t.Errorf("addJitter(%v, %v) = %v (negative!)", interval, jitterFactor, result)
			}
		}
	})

	t.Run("FullJitter", func(t *testing.T) {
		interval := 30 * time.Second
		jitterFactor := 1.0
		
		// Run multiple times to check distribution
		for i := 0; i < 100; i++ {
			result := addJitter(interval, jitterFactor)
			
			// Should be within ±100% of original (0 to 2x)
			maxExpected := time.Duration(float64(interval) * 2.0)
			
			if result < 0 || result > maxExpected {
				t.Errorf("addJitter(%v, %v) = %v, want between 0 and %v",
					interval, jitterFactor, result, maxExpected)
			}
		}
	})

	t.Run("DistributionAverages", func(t *testing.T) {
		interval := 30 * time.Second
		jitterFactor := 0.5
		samples := 1000
		
		sum := int64(0)
		for i := 0; i < samples; i++ {
			result := addJitter(interval, jitterFactor)
			sum += int64(result)
		}
		
		average := time.Duration(sum / int64(samples))
		
		// Average should be close to original interval (within 10%)
		minExpected := time.Duration(float64(interval) * 0.9)
		maxExpected := time.Duration(float64(interval) * 1.1)
		
		if average < minExpected || average > maxExpected {
			t.Errorf("Average jittered interval = %v, want between %v and %v (original: %v)",
				average, minExpected, maxExpected, interval)
		}
		
		t.Logf("Average jittered interval over %d samples: %v (original: %v)",
			samples, average, interval)
	})
}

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
