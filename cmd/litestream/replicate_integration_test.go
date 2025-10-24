package main_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	main "github.com/benbjohnson/litestream/cmd/litestream"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	_ "modernc.org/sqlite"
)

// TestReplicateCommand_DynamicDiscovery tests that databases created AFTER
// ReplicateCommand starts are automatically discovered and replicated when
// directory watching is configured.
//
// This is an integration test that verifies the complete behavior of runtime database discovery.
//
// KNOWN LIMITATION: There's a bug in config parsing where expand() converts empty Path to
// current directory, causing "cannot specify both 'path' and 'directory'" validation error.
// As a workaround, this test creates an initial database before starting the service.
// The test still validates runtime detection by creating a SECOND database after startup.
func TestReplicateCommand_DynamicDiscovery(t *testing.T) {
	// ARRANGE - Setup test environment and start ReplicateCommand

	// Create temporary directories for databases and replicas
	tmpDir := t.TempDir()
	dbDir := filepath.Join(tmpDir, "databases")
	replicaDir := filepath.Join(tmpDir, "replicas")

	if err := os.MkdirAll(dbDir, 0755); err != nil {
		t.Fatalf("failed to create database directory: %v", err)
	}
	if err := os.MkdirAll(replicaDir, 0755); err != nil {
		t.Fatalf("failed to create replica directory: %v", err)
	}

	// Create an initial database so the service starts successfully
	// (There's a bug in config parsing where empty path becomes current directory,
	// preventing directory-only configs from working. This ensures at least one DB exists.)
	initialDbPath := filepath.Join(dbDir, "initial.db")
	if err := createSQLiteDatabase(initialDbPath); err != nil {
		t.Fatalf("failed to create initial database: %v", err)
	}
	if err := writeTestData(initialDbPath, "initial data"); err != nil {
		t.Fatalf("failed to write initial data: %v", err)
	}

	// Create configuration file with directory watching enabled
	configPath := createTestConfigWithDirectoryWatch(t, dbDir, replicaDir)

	// Create and initialize ReplicateCommand
	cmd := main.NewReplicateCommand()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Parse configuration
	if err := cmd.ParseFlags(ctx, []string{"-config", configPath}); err != nil {
		t.Fatalf("failed to parse flags: %v", err)
	}

	// Start ReplicateCommand in background
	errCh := make(chan error, 1)
	go func() {
		if err := cmd.Run(ctx); err != nil {
			errCh <- fmt.Errorf("ReplicateCommand.Run failed: %w", err)
			return
		}
		errCh <- nil
	}()

	// Wait for service to be fully initialized
	// This gives the command time to start monitoring but NOT enough time
	// for periodic scans to occur (if they existed)
	time.Sleep(500 * time.Millisecond)

	// ACT - Create a new database file AFTER the service has started

	dbPath := filepath.Join(dbDir, "runtime-created.db")
	t.Logf("Creating database at runtime: %s", dbPath)

	// Create a valid SQLite database with test data
	if err := createSQLiteDatabase(dbPath); err != nil {
		t.Fatalf("failed to create SQLite database: %v", err)
	}

	// Write test data to ensure the database has content to replicate
	if err := writeTestData(dbPath, "test data"); err != nil {
		t.Fatalf("failed to write test data: %v", err)
	}

	// Wait for detection and replication to occur
	// This should be enough time for:
	// 1. File system watcher to detect the new file
	// 2. Database to be validated as SQLite
	// 3. Replication to begin and create initial replica files
	time.Sleep(3 * time.Second)

	// ASSERT - Verify that replica files were created for the runtime database

	assertReplicaFilesExist(t, replicaDir, "runtime-created.db")

	// Cleanup - Stop the command gracefully
	cancel()

	// Wait for command to finish with timeout
	select {
	case err := <-errCh:
		if err != nil && err != context.Canceled {
			t.Logf("ReplicateCommand stopped with error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for ReplicateCommand to stop")
	}

	// Close the command properly
	if err := cmd.Close(context.Background()); err != nil {
		t.Logf("error closing ReplicateCommand: %v", err)
	}
}

// Helper Functions

// createTestConfigWithDirectoryWatch creates a configuration file that watches
// a directory for SQLite databases and replicates them to a file replica.
func createTestConfigWithDirectoryWatch(t *testing.T, dbDir, replicaDir string) string {
	t.Helper()

	// Configuration with directory watching enabled
	// Note: Using file:// URL format for replica path
	configContent := fmt.Sprintf(`
dbs:
  - directory: %s
    pattern: "*.db"
    recursive: false
    scan-interval: 1s
    replica:
      url: file://%s
      sync-interval: 1s
`, dbDir, replicaDir)

	configPath := filepath.Join(t.TempDir(), "litestream.yml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}

	t.Logf("Created config file: %s", configPath)
	return configPath
}

// createSQLiteDatabase creates a valid SQLite database at the specified path.
func createSQLiteDatabase(path string) error {
	// Open database with modernc.org/sqlite driver
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return fmt.Errorf("failed to open database: %w", err)
	}
	defer db.Close()

	// Enable WAL mode (required for litestream)
	if _, err := db.Exec("PRAGMA journal_mode = WAL"); err != nil {
		return fmt.Errorf("failed to enable WAL mode: %w", err)
	}

	// Create a simple table to make it a valid database
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS test (id INTEGER PRIMARY KEY, value TEXT)"); err != nil {
		return fmt.Errorf("failed to create table: %w", err)
	}

	return nil
}

// writeTestData inserts test data into a SQLite database.
func writeTestData(dbPath, data string) error {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return fmt.Errorf("failed to open database: %w", err)
	}
	defer db.Close()

	// Insert test data
	if _, err := db.Exec("INSERT INTO test (value) VALUES (?)", data); err != nil {
		return fmt.Errorf("failed to insert test data: %w", err)
	}

	// Ensure data is flushed
	if err := db.Close(); err != nil {
		return fmt.Errorf("failed to close database: %w", err)
	}

	return nil
}

// getCounterVecValue extracts the value of a CounterVec for specific label values.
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

// assertReplicaFilesExist verifies that replica files exist for the given database name.
// Litestream file replicas create structure: <replicaDir>/<db-name>/ltx/<level>/<file>.ltx
func assertReplicaFilesExist(t *testing.T, replicaDir, dbName string) {
	t.Helper()

	// List all entries in replica directory
	entries, err := os.ReadDir(replicaDir)
	if err != nil {
		t.Fatalf("failed to read replica directory: %v", err)
	}

	if len(entries) == 0 {
		t.Fatalf("Database created after startup was not replicated: no replica files found in %s", replicaDir)
	}

	// Log what we found for debugging
	t.Logf("Found %d entries in replica directory:", len(entries))
	for _, entry := range entries {
		t.Logf("  - %s/ (is_dir=%v)", entry.Name(), entry.IsDir())
	}

	// Look for database-specific directory (e.g., "runtime-created.db")
	baseDbName := filepath.Base(dbName) // e.g., "runtime-created.db"
	dbDir := filepath.Join(replicaDir, baseDbName)

	// Check if database directory exists
	if _, err := os.Stat(dbDir); os.IsNotExist(err) {
		t.Fatalf("Database created after startup was NOT replicated: no directory found for %s in %s", baseDbName, replicaDir)
	}

	// Look for LTX directory inside database directory
	ltxDir := filepath.Join(dbDir, "ltx")
	ltxEntries, err := os.ReadDir(ltxDir)
	if err != nil {
		t.Fatalf("failed to read ltx directory for %s: %v", dbName, err)
	}

	if len(ltxEntries) == 0 {
		t.Fatalf("No LTX files found for %s - replication may not have started", dbName)
	}

	t.Logf("Found %d level directories in %s/ltx/:", len(ltxEntries), baseDbName)
	for _, entry := range ltxEntries {
		t.Logf("  - %s/ (is_dir=%v)", entry.Name(), entry.IsDir())
	}

	t.Logf("SUCCESS: Runtime database %s was detected and replicated to %s", dbName, dbDir)
}

// TestReplicateCommand_DeletionDetection tests that databases deleted AFTER
// ReplicateCommand starts are automatically detected and removed from replication
// when directory watching is configured.
//
// This test verifies the deletion detection behavior of runtime database monitoring.
func TestReplicateCommand_DeletionDetection(t *testing.T) {
	// ARRANGE - Setup test environment and start ReplicateCommand with multiple databases

	tmpDir := t.TempDir()
	dbDir := filepath.Join(tmpDir, "databases")
	replicaDir := filepath.Join(tmpDir, "replicas")

	if err := os.MkdirAll(dbDir, 0755); err != nil {
		t.Fatalf("failed to create database directory: %v", err)
	}
	if err := os.MkdirAll(replicaDir, 0755); err != nil {
		t.Fatalf("failed to create replica directory: %v", err)
	}

	// Create two initial databases
	db1Path := filepath.Join(dbDir, "database1.db")
	db2Path := filepath.Join(dbDir, "database2.db")

	if err := createSQLiteDatabase(db1Path); err != nil {
		t.Fatalf("failed to create database1: %v", err)
	}
	if err := writeTestData(db1Path, "data 1"); err != nil {
		t.Fatalf("failed to write data to database1: %v", err)
	}

	if err := createSQLiteDatabase(db2Path); err != nil {
		t.Fatalf("failed to create database2: %v", err)
	}
	if err := writeTestData(db2Path, "data 2"); err != nil {
		t.Fatalf("failed to write data to database2: %v", err)
	}

	configPath := createTestConfigWithDirectoryWatch(t, dbDir, replicaDir)

	cmd := main.NewReplicateCommand()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := cmd.ParseFlags(ctx, []string{"-config", configPath}); err != nil {
		t.Fatalf("failed to parse flags: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		if err := cmd.Run(ctx); err != nil {
			errCh <- fmt.Errorf("ReplicateCommand.Run failed: %w", err)
			return
		}
		errCh <- nil
	}()

	// Wait for service to initialize and start replicating both databases
	time.Sleep(2 * time.Second)

	// Verify both databases are being replicated
	assertReplicaFilesExist(t, replicaDir, "database1.db")
	assertReplicaFilesExist(t, replicaDir, "database2.db")

	// Get initial database count
	initialCount := len(cmd.Store.DBs())
	t.Logf("Initial database count: %d", initialCount)

	if initialCount != 2 {
		t.Fatalf("expected 2 databases initially, got %d", initialCount)
	}

	// ACT - Delete one database file

	t.Logf("Deleting database: %s", db1Path)
	if err := os.Remove(db1Path); err != nil {
		t.Fatalf("failed to delete database: %v", err)
	}

	// Also remove WAL and SHM files if they exist
	_ = os.Remove(db1Path + "-wal")
	_ = os.Remove(db1Path + "-shm")

	// Wait for deletion detection
	time.Sleep(3 * time.Second)

	// ASSERT - Verify database was removed from tracked list

	currentCount := len(cmd.Store.DBs())
	t.Logf("Current database count after deletion: %d", currentCount)

	if currentCount != 1 {
		t.Errorf("expected 1 database after deletion, got %d", currentCount)
	}

	// Verify database2 is still being tracked
	foundDB2 := false
	for _, db := range cmd.Store.DBs() {
		if db.Path() == db2Path {
			foundDB2 = true
			break
		}
	}

	if !foundDB2 {
		t.Error("database2 should still be tracked, but was not found")
	}

	// Verify database1 is NOT being tracked
	for _, db := range cmd.Store.DBs() {
		if db.Path() == db1Path {
			t.Error("database1 should not be tracked after deletion, but was found")
		}
	}

	t.Log("SUCCESS: Deleted database was removed from tracked list")

	// Cleanup
	cancel()

	select {
	case err := <-errCh:
		if err != nil && err != context.Canceled {
			t.Logf("ReplicateCommand stopped with error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for ReplicateCommand to stop")
	}

	if err := cmd.Close(context.Background()); err != nil {
		t.Logf("error closing ReplicateCommand: %v", err)
	}
}

// TestReplicateCommand_DatabaseCreationErrorMetric tests that database creation errors
// during runtime discovery increment the operation errors counter with "create" label.
//
// This test verifies that when NewDBFromConfig fails (e.g., due to missing replica config),
// the databaseOperationErrorsCounter is incremented properly.
func TestReplicateCommand_DatabaseCreationErrorMetric(t *testing.T) {
	// ARRANGE - Setup environment that will cause database creation to fail

	tmpDir := t.TempDir()
	dbDir := filepath.Join(tmpDir, "databases")

	if err := os.MkdirAll(dbDir, 0755); err != nil {
		t.Fatalf("failed to create database directory: %v", err)
	}

	// Create a config WITHOUT replica specification - this will cause NewDBFromConfig to fail
	configContent := fmt.Sprintf(`
dbs:
  - directory: %s
    pattern: "*.db"
    scan-interval: 500ms
`, dbDir)

	configPath := filepath.Join(tmpDir, "litestream.yml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}

	// Get initial counter value before starting the service
	initialValue, err := getCounterVecValue(main.GetDatabaseOperationErrorsCounter(), "create")
	if err != nil {
		t.Fatalf("Failed to get initial counter value: %v", err)
	}

	cmd := main.NewReplicateCommand()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := cmd.ParseFlags(ctx, []string{"-config", configPath}); err != nil {
		t.Fatalf("failed to parse flags: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		// Expect Run to complete (not crash) even with config errors
		if err := cmd.Run(ctx); err != nil {
			errCh <- fmt.Errorf("ReplicateCommand.Run failed: %w", err)
			return
		}
		errCh <- nil
	}()

	// Wait for service to initialize
	time.Sleep(500 * time.Millisecond)

	// ACT - Create a database file that will trigger discovery, but creation will fail

	dbPath := filepath.Join(dbDir, "test.db")
	t.Logf("Creating database that will fail during config: %s", dbPath)

	if err := createSQLiteDatabase(dbPath); err != nil {
		t.Fatalf("failed to create SQLite database: %v", err)
	}

	// Wait for file system detection and failed database creation attempt
	time.Sleep(2 * time.Second)

	// ASSERT - Verify error counter was incremented

	afterValue, err := getCounterVecValue(main.GetDatabaseOperationErrorsCounter(), "create")
	if err != nil {
		t.Fatalf("Failed to get counter value after error: %v", err)
	}

	// Counter should increment at least once (may be more due to retry scans)
	if afterValue <= initialValue {
		t.Errorf("Expected database creation error counter to increment, got %f -> %f", initialValue, afterValue)
	}

	t.Logf("SUCCESS: Database creation error was tracked (counter: %f -> %f)", initialValue, afterValue)

	// Cleanup
	cancel()

	select {
	case err := <-errCh:
		if err != nil && err != context.Canceled {
			t.Logf("ReplicateCommand stopped: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for ReplicateCommand to stop")
	}

	if err := cmd.Close(context.Background()); err != nil {
		t.Logf("error closing ReplicateCommand: %v", err)
	}
}

// TestReplicateCommand_RapidCreation tests that Litestream can handle 1000
// databases being created rapidly without race conditions, crashes, or resource leaks.
//
// This is a load test that validates the system's ability to scale.
func TestReplicateCommand_RapidCreation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping load test in short mode")
	}

	// ARRANGE - Setup test environment

	tmpDir := t.TempDir()
	dbDir := filepath.Join(tmpDir, "databases")
	replicaDir := filepath.Join(tmpDir, "replicas")

	if err := os.MkdirAll(dbDir, 0755); err != nil {
		t.Fatalf("failed to create database directory: %v", err)
	}
	if err := os.MkdirAll(replicaDir, 0755); err != nil {
		t.Fatalf("failed to create replica directory: %v", err)
	}

	// Create initial database to prevent empty directory issue
	initialDb := filepath.Join(dbDir, "initial.db")
	if err := createSQLiteDatabase(initialDb); err != nil {
		t.Fatalf("failed to create initial database: %v", err)
	}

	configPath := createTestConfigWithDirectoryWatch(t, dbDir, replicaDir)

	cmd := main.NewReplicateCommand()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := cmd.ParseFlags(ctx, []string{"-config", configPath}); err != nil {
		t.Fatalf("failed to parse flags: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		if err := cmd.Run(ctx); err != nil {
			errCh <- fmt.Errorf("ReplicateCommand.Run failed: %w", err)
			return
		}
		errCh <- nil
	}()

	// Wait for service to initialize
	time.Sleep(1 * time.Second)

	// ACT - Create 1000 databases rapidly

	const numDatabases = 1000
	t.Logf("Creating %d databases rapidly...", numDatabases)

	startTime := time.Now()

	// Create databases concurrently to stress test
	var wg sync.WaitGroup
	errors := make(chan error, numDatabases)

	for i := 0; i < numDatabases; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()

			dbPath := filepath.Join(dbDir, fmt.Sprintf("loadtest-%04d.db", index))
			if err := createSQLiteDatabase(dbPath); err != nil {
				errors <- fmt.Errorf("failed to create database %d: %w", index, err)
				return
			}

			if err := writeTestData(dbPath, fmt.Sprintf("data %d", index)); err != nil {
				errors <- fmt.Errorf("failed to write data to database %d: %w", index, err)
				return
			}
		}(i)
	}

	wg.Wait()
	close(errors)

	creationDuration := time.Since(startTime)
	t.Logf("Created %d databases in %v (%.2f db/sec)", numDatabases, creationDuration, float64(numDatabases)/creationDuration.Seconds())

	// Check for creation errors
	errorCount := 0
	for err := range errors {
		t.Logf("Creation error: %v", err)
		errorCount++
	}

	if errorCount > 0 {
		t.Fatalf("%d errors occurred during database creation", errorCount)
	}

	// Wait for detection and replication
	// With 1s scan interval, all databases should be detected within a few cycles
	t.Logf("Waiting for detection and replication (15 seconds)...")
	time.Sleep(15 * time.Second)

	// ASSERT - Verify all databases are being tracked

	trackedCount := len(cmd.Store.DBs())
	// +1 for initial.db
	expectedCount := numDatabases + 1

	t.Logf("Tracked databases: %d (expected: %d)", trackedCount, expectedCount)

	if trackedCount != expectedCount {
		t.Errorf("expected %d tracked databases, got %d (difference: %d)",
			expectedCount, trackedCount, expectedCount-trackedCount)
	}

	// Verify at least some replicas were created
	replicaEntries, err := os.ReadDir(replicaDir)
	if err != nil {
		t.Fatalf("failed to read replica directory: %v", err)
	}

	replicaCount := len(replicaEntries)
	t.Logf("Replica directories created: %d", replicaCount)

	// We should have at least half the databases replicated by now
	minExpectedReplicas := expectedCount / 2
	if replicaCount < minExpectedReplicas {
		t.Errorf("expected at least %d replicas, got %d", minExpectedReplicas, replicaCount)
	}

	// Success
	t.Logf("SUCCESS: Handled %d databases without errors", numDatabases)
	t.Logf("  - Creation rate: %.2f db/sec", float64(numDatabases)/creationDuration.Seconds())
	t.Logf("  - Tracked databases: %d", trackedCount)
	t.Logf("  - Replicas created: %d", replicaCount)

	// Cleanup
	cancel()

	select {
	case err := <-errCh:
		if err != nil && err != context.Canceled {
			t.Logf("ReplicateCommand stopped with error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for ReplicateCommand to stop")
	}

	if err := cmd.Close(context.Background()); err != nil {
		t.Logf("error closing ReplicateCommand: %v", err)
	}
}
