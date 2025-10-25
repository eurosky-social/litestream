package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mattn/go-shellwords"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/benbjohnson/litestream"
	"github.com/benbjohnson/litestream/abs"
	"github.com/benbjohnson/litestream/file"
	"github.com/benbjohnson/litestream/gs"
	"github.com/benbjohnson/litestream/nats"
	"github.com/benbjohnson/litestream/s3"
	"github.com/benbjohnson/litestream/sftp"
)

// DefaultDirectoryScanInterval is the default interval for scanning directories for new databases.
const DefaultDirectoryScanInterval = 30 * time.Second

// ReplicateCommand represents a command that continuously replicates SQLite databases.
type ReplicateCommand struct {
	cmd    *exec.Cmd  // subcommand
	execCh chan error // subcommand error channel

	Config Config

	// MCP server
	MCP *MCPServer

	// Manages the set of databases & compaction levels.
	Store *litestream.Store

	// Directory watching state
	watchedDirsMu        sync.RWMutex
	watchedDirs          map[string]*DBConfig             // maps directory path to its config
	directoryScanBackoff *litestream.ExponentialBackoff // exponential backoff for directory scan failures

	// File descriptor management
	fdLease *FDLease // manages FD slot reservations for database instances
	fdTokens map[string]string // maps DB path -> FD lease token

	// HTTP metrics server
	httpServer *http.Server // metrics server, closed on shutdown
}

func NewReplicateCommand() *ReplicateCommand {
	return &ReplicateCommand{
		execCh:               make(chan error),
		watchedDirs:          make(map[string]*DBConfig),
		directoryScanBackoff: litestream.NewExponentialBackoff(DefaultDirectoryScanInterval),
		fdLease:              NewFDLeaseWithCleanup(1024, 10*time.Second, 10*time.Second), // placeholder, will be re-initialized in Run()
		fdTokens:             make(map[string]string), // maps DB path to FD lease token
	}
}

// ParseFlags parses the CLI flags and loads the configuration file.
func (c *ReplicateCommand) ParseFlags(_ context.Context, args []string) (err error) {
	fs := flag.NewFlagSet("litestream-replicate", flag.ContinueOnError)
	execFlag := fs.String("exec", "", "execute subcommand")
	configPath, noExpandEnv := registerConfigFlag(fs)
	fs.Usage = c.Usage
	if err := fs.Parse(args); err != nil {
		return err
	}

	// Load configuration or use CLI args to build db/replica.
	switch fs.NArg() {
	case 0:
		// No arguments provided, use config file
		if *configPath == "" {
			*configPath = DefaultConfigPath()
		}
		if c.Config, err = ReadConfigFile(*configPath, !*noExpandEnv); err != nil {
			return err
		}

	case 1:
		// Only database path provided, missing replica URL
		return fmt.Errorf("must specify at least one replica URL for %s", fs.Arg(0))

	default:
		// Database path and replica URLs provided via CLI
		if *configPath != "" {
			return fmt.Errorf("cannot specify a replica URL and the -config flag")
		}

		// Initialize config with defaults when using command-line arguments
		c.Config = DefaultConfig()

		dbConfig := &DBConfig{Path: fs.Arg(0)}
		for _, u := range fs.Args()[1:] {
			syncInterval := litestream.DefaultSyncInterval
			dbConfig.Replicas = append(dbConfig.Replicas, &ReplicaConfig{
				URL:          u,
				SyncInterval: &syncInterval,
			})
		}
		c.Config.DBs = []*DBConfig{dbConfig}
	}

	c.Config.ConfigPath = *configPath

	// Override config exec command, if specified.
	if *execFlag != "" {
		c.Config.Exec = *execFlag
	}

	return nil
}

// Run loads all databases specified in the configuration.
func (c *ReplicateCommand) Run(ctx context.Context) (err error) {
	// Display version information.
	slog.Info("litestream", "version", Version, "level", c.Config.Logging.Level)

	// Start MCP server if enabled
	if c.Config.MCPAddr != "" {
		c.MCP, err = NewMCP(ctx, c.Config.ConfigPath)
		if err != nil {
			return err
		}
		go c.MCP.Start(c.Config.MCPAddr)
	}

	// Setup databases.
	if len(c.Config.DBs) == 0 {
		slog.Error("no databases specified in configuration")
	}

	// Validate max-databases settings before proceeding
	fdProvider := &SystemFDProvider{}
	for _, dbConfig := range c.Config.DBs {
		if dbConfig.MaxDatabases != nil {
			if err := validateMaxDatabases(fdProvider, *dbConfig.MaxDatabases); err != nil {
				return fmt.Errorf("invalid max-databases configuration for directory %q: %w",
					dbConfig.Directory, err)
			}
		}
	}

	var dbs []*litestream.DB
	for _, dbConfig := range c.Config.DBs {
		// Handle directory configuration
		if dbConfig.Directory != "" {
			dirDbs, err := NewDBsFromDirectoryConfig(dbConfig)
			if err != nil {
				return err
			}
			dbs = append(dbs, dirDbs...)
			slog.Info("found databases in directory", "directory", dbConfig.Directory, "count", len(dirDbs))

			// Track this directory for runtime monitoring
			c.watchedDirsMu.Lock()
			c.watchedDirs[dbConfig.Directory] = dbConfig
			c.watchedDirsMu.Unlock()
		} else {
			// Handle single database configuration
			db, err := NewDBFromConfig(dbConfig)
			if err != nil {
				return err
			}
			dbs = append(dbs, db)
		}
	}

	// Calculate expected number of databases including max from watched directories
	expectedDatabases := len(dbs)
	for _, dbConfig := range c.Config.DBs {
		if dbConfig.Directory != "" && dbConfig.MaxDatabases != nil {
			// Count databases currently in this directory
			dirDBCount := 0
			for _, db := range dbs {
				relPath, err := filepath.Rel(dbConfig.Directory, db.Path())
				if err == nil && !strings.HasPrefix(relPath, "..") {
					dirDBCount++
				}
			}
			// Account for potential future databases in this watched directory
			expectedDatabases += *dbConfig.MaxDatabases - dirDBCount
		} else if dbConfig.Directory != "" {
			// If no max set, calculate from FD limits
			fdLimit, err := getFDLimit()
			if err != nil {
				slog.Warn("failed to get FD limit, cannot calculate max databases", "error", err)
			} else {
				maxPossible := calculateMaxDatabasesFromLimit(fdLimit)
				slog.Info("no max-databases set for directory, calculated from FD limit",
					"directory", dbConfig.Directory,
					"calculated_max", maxPossible,
					"fd_limit", fdLimit)
				// Add the FD-based limit, not overwrite total
				expectedDatabases += maxPossible
			}
		}
	}

	// Check and raise FD limits before opening databases
	if err := checkAndRaiseFDLimits(fdProvider, expectedDatabases); err != nil {
		return fmt.Errorf("file descriptor limit check failed: %w", err)
	}

	// Re-initialize FDLease with actual FD limit for token-based reservation
	soft, _, _ := fdProvider.GetLimit()
	c.fdLease.Stop() // Stop placeholder instance
	c.fdLease = NewFDLeaseWithCleanup(int64(soft), 10*time.Second, 10*time.Second)
	defer c.fdLease.Stop()

	levels := c.Config.CompactionLevels()
	c.Store = litestream.NewStore(dbs, levels)
	// Only override default snapshot interval if explicitly set in config
	if c.Config.Snapshot.Interval != nil {
		c.Store.SnapshotInterval = *c.Config.Snapshot.Interval
	}
	// Only override default snapshot retention if explicitly set in config
	if c.Config.Snapshot.Retention != nil {
		c.Store.SnapshotRetention = *c.Config.Snapshot.Retention
	}
	if err := c.Store.Open(ctx); err != nil {
		return fmt.Errorf("cannot open store: %w", err)
	}

	// Update metrics with initial database count
	monitoredDatabasesGauge.Set(float64(len(c.Store.DBs())))

	// Notify user that initialization is done.
	for _, db := range c.Store.DBs() {
		r := db.Replica
		slog.Info("initialized db", "path", db.Path())
		slogWith := slog.With("type", r.Client.Type(), "sync-interval", r.SyncInterval)
		switch client := r.Client.(type) {
		case *file.ReplicaClient:
			slogWith.Info("replicating to", "path", client.Path())
		case *s3.ReplicaClient:
			slogWith.Info("replicating to", "bucket", client.Bucket, "path", client.Path, "region", client.Region, "endpoint", client.Endpoint)
		case *gs.ReplicaClient:
			slogWith.Info("replicating to", "bucket", client.Bucket, "path", client.Path)
		case *abs.ReplicaClient:
			slogWith.Info("replicating to", "bucket", client.Bucket, "path", client.Path, "endpoint", client.Endpoint)
		case *sftp.ReplicaClient:
			slogWith.Info("replicating to", "host", client.Host, "user", client.User, "path", client.Path)
		case *nats.ReplicaClient:
			slogWith.Info("replicating to", "bucket", client.BucketName, "url", client.URL)
		default:
			slogWith.Info("replicating to")
		}
	}

	// Serve metrics over HTTP if enabled.
	if c.Config.Addr != "" {
		hostport := c.Config.Addr
		if host, port, _ := net.SplitHostPort(c.Config.Addr); port == "" {
			return fmt.Errorf("must specify port for bind address: %q", c.Config.Addr)
		} else if host == "" {
			hostport = net.JoinHostPort("localhost", port)
		}

		slog.Info("serving metrics on", "url", fmt.Sprintf("http://%s/metrics", hostport))
		slog.Info("serving health endpoint on", "url", fmt.Sprintf("http://%s/health", hostport))

		// Create HTTP server with graceful shutdown
		mux := http.NewServeMux()
		mux.Handle("/metrics", promhttp.Handler())
		mux.Handle("/health", createHealthHandler(c, fdProvider))

		c.httpServer = &http.Server{
			Addr:    c.Config.Addr,
			Handler: mux,
		}

		go func() {
			if err := c.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				slog.Error("cannot start metrics server", "error", err)
			}
		}()

		// Gracefully shutdown server when context cancels
		go func() {
			<-ctx.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := c.httpServer.Shutdown(shutdownCtx); err != nil {
				slog.Warn("error shutting down metrics server", "error", err)
			}
		}()
	}

	// Parse exec commands args & start subprocess.
	if c.Config.Exec != "" {
		execArgs, err := shellwords.Parse(c.Config.Exec)
		if err != nil {
			return fmt.Errorf("cannot parse exec command: %w", err)
		}

		c.cmd = exec.CommandContext(ctx, execArgs[0], execArgs[1:]...)
		c.cmd.Env = os.Environ()
		c.cmd.Stdout = os.Stdout
		c.cmd.Stderr = os.Stderr
		if err := c.cmd.Start(); err != nil {
			return fmt.Errorf("cannot start exec command: %w", err)
		}
		go func() { c.execCh <- c.cmd.Wait() }()
	}

	// Start directory monitoring for runtime database detection
	// Spawn one goroutine per directory with its own scan interval
	c.watchedDirsMu.RLock()
	for dirPath, dbConfig := range c.watchedDirs {
		scanInterval := DefaultDirectoryScanInterval
		if dbConfig.ScanInterval != nil {
			scanInterval = *dbConfig.ScanInterval
		}
		go c.monitorDirectory(ctx, dirPath, dbConfig, scanInterval)
	}
	c.watchedDirsMu.RUnlock()

	return nil
}

// monitorDirectory polls a single watched directory for new SQLite databases
// and dynamically adds them to replication.
func (c *ReplicateCommand) monitorDirectory(ctx context.Context, dirPath string, dbConfig *DBConfig, scanInterval time.Duration) {
	slog.Info("starting directory monitoring", "directory", dirPath, "scan_interval", scanInterval)

	// Add deterministic jitter using van der Corput sequence to stagger directory scans
	// Use current database count as index for deterministic, evenly-distributed jitter
	dbIndex := len(c.Store.DBs())
	jitter := calculateJitteredDelay(scanInterval, dbIndex)
	time.Sleep(jitter)

	// Use a timer that respects backoff intervals
	timer := time.NewTimer(scanInterval)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			c.checkForNewDatabases(ctx)
			// Use the backoff interval which may be longer after failures
			nextInterval := c.directoryScanBackoff.NextInterval()
			timer.Reset(nextInterval)
		}
	}
}

// checkForNewDatabases scans watched directories for new databases
// and adds them to the Store if found.
func (c *ReplicateCommand) checkForNewDatabases(ctx context.Context) {
	// Copy watchedDirs map to avoid holding lock during I/O operations
	c.watchedDirsMu.RLock()
	dirs := make(map[string]*DBConfig, len(c.watchedDirs))
	for k, v := range c.watchedDirs {
		dirs[k] = v
	}
	c.watchedDirsMu.RUnlock()

	for dirPath, dbConfig := range dirs {
		// Track scan duration
		scanStart := time.Now()

		// Find all databases in directory
		foundPaths, err := FindSQLiteDatabases(dirPath, dbConfig.Pattern, dbConfig.Recursive, dbConfig.FollowSymlinks)
		directoryScanDurationHistogram.Observe(time.Since(scanStart).Seconds())

		if err != nil {
			directoryScanErrorsCounter.Inc()
			c.directoryScanBackoff.RecordFailure()
			slog.Error("failed to scan directory for new databases", "directory", dirPath, "error", err)
			continue
		}
		c.directoryScanBackoff.RecordSuccess()

		// Get currently tracked database paths
		existingPaths := make(map[string]bool)
		existingCount := 0
		for _, db := range c.Store.DBs() {
			dbPath := db.Path()
			existingPaths[dbPath] = true
			// Count databases from this directory
			// Use filepath.Rel to properly check if DB is under watched directory
			// This handles both recursive (nested subdirectories) and non-recursive cases
			if dbConfig.Directory != "" {
				relPath, err := filepath.Rel(dirPath, dbPath)
				if err == nil && !strings.HasPrefix(relPath, "..") {
					existingCount++
				}
			}
		}

		// Check max database limit for this directory
		maxDatabases := 0
		if dbConfig.MaxDatabases != nil {
			maxDatabases = *dbConfig.MaxDatabases
		}
		addedCount := 0

		// Find new databases not yet tracked
		for _, dbPath := range foundPaths {
			if existingPaths[dbPath] {
				continue // Already tracking this database
			}

			// Check if we've hit the maximum database limit
			if maxDatabases > 0 && (existingCount+addedCount) >= maxDatabases {
				databasesSkippedCounter.WithLabelValues("max_limit").Inc()
				slog.Warn("skipping database due to max-databases limit",
					"path", dbPath,
					"directory", dirPath,
					"limit", maxDatabases,
					"current", existingCount+addedCount)
				continue
			}

			// Check if we're approaching FD limits
			currentFDs, err := getCurrentFDCount()
			if err != nil {
				slog.Warn("failed to get current FD count", "error", err)
			} else {
				fdLimit, err := getFDLimit()
				if err != nil {
					slog.Warn("failed to get FD limit", "error", err)
				} else {
					// Check if adding this database would exceed 90% of the limit
					neededFDs := currentFDs + FDsPerDatabase
					if uint64(neededFDs) > (fdLimit * 9 / 10) {
						databasesSkippedCounter.WithLabelValues("fd_limit").Inc()
						slog.Warn("skipping database due to file descriptor limit",
							"path", dbPath,
							"current_fds", currentFDs,
							"fd_limit", fdLimit,
							"usage_percent", (currentFDs*100)/int(fdLimit))
						continue
					}
				}
			}

			// Create config copy with database-specific replica path
			// Pass dirPath to ensure unique paths for nested databases with same filename
			dbConfigCopy := CopyDBConfigWithReplicaPath(dbConfig, dbPath, dirPath)

			// Acquire FD slot reservation token
			token, err := c.fdLease.Acquire()
			if err != nil {
				slog.Warn("failed to acquire FD slot", "path", dbPath, "error", err)
				databasesSkippedCounter.WithLabelValues("fd_limit").Inc()
				continue
			}

			// Create and initialize new DB
			db, err := NewDBFromConfig(dbConfigCopy)
			if err != nil {
				// Token will auto-expire, no manual cleanup needed
				databaseOperationErrorsCounter.WithLabelValues("create").Inc()
				slog.Error("failed to create DB for new database", "path", dbPath, "error", err)
				continue
			}

			// Open the database to start replication
			// Note: Open() starts a monitor goroutine that automatically handles initialization and syncing
			if err := db.Open(); err != nil {
				// Token will auto-expire
				databaseOperationErrorsCounter.WithLabelValues("open").Inc()
				slog.Error("failed to open new database", "path", dbPath, "error", err)
				continue
			}

			// Commit token to mark database as active
			if err := c.fdLease.Commit(token); err != nil {
				slog.Error("failed to commit FD slot", "path", dbPath, "error", err)
				continue
			}

			// Store token for later release when DB is removed
			c.fdTokens[dbPath] = token

			// Add to Store's DB list
			c.Store.AddDB(db)

			// Update counters and metrics
			addedCount++
			databasesAddedCounter.Inc()
			monitoredDatabasesGauge.Set(float64(len(c.Store.DBs())))

			slog.Info("detected and started replicating new database", "path", dbPath)
		}

		// Check for deleted databases
		// Build set of found paths for quick lookup
		foundPathsSet := make(map[string]bool, len(foundPaths))
		for _, p := range foundPaths {
			foundPathsSet[p] = true
		}

		// Check all tracked databases from this directory
		for _, db := range c.Store.DBs() {
			dbPath := db.Path()

			// Skip if not from this directory
			if dbConfig.Directory != "" && filepath.Dir(dbPath) != dirPath {
				continue
			}

			// Skip if database still exists
			if foundPathsSet[dbPath] {
				continue
			}

			// Database was deleted - close and remove it
			slog.Info("detected deleted database, stopping replication", "path", dbPath)

			// Close the database gracefully
			if err := db.Close(ctx); err != nil {
				databaseOperationErrorsCounter.WithLabelValues("close").Inc()
				slog.Error("error closing deleted database", "path", dbPath, "error", err)
			}

			// Remove from store
			if c.Store.RemoveDB(dbPath) {
				// Release the FD lease token that was allocated for this database
				if token, exists := c.fdTokens[dbPath]; exists {
					if err := c.fdLease.Release(token); err != nil {
						slog.Warn("failed to release FD slot for deleted database", "path", dbPath, "error", err)
					}
					delete(c.fdTokens, dbPath)
				}

				// Update metrics
				databasesRemovedCounter.Inc()
				monitoredDatabasesGauge.Set(float64(len(c.Store.DBs())))
				slog.Info("stopped replicating deleted database", "path", dbPath)
			}
		}
	}
}

// Close closes all open databases.
func (c *ReplicateCommand) Close(ctx context.Context) error {
	if err := c.Store.Close(ctx); err != nil {
		slog.Error("failed to close database", "error", err)
	}
	if c.Config.MCPAddr != "" {
		if err := c.MCP.Close(); err != nil {
			slog.Error("error closing MCP server", "error", err)
		}
	}
	return nil
}

// Usage prints the help screen to STDOUT.
func (c *ReplicateCommand) Usage() {
	fmt.Printf(`
The replicate command starts a server to monitor & replicate databases.
You can specify your database & replicas in a configuration file or you can
replicate a single database file by specifying its path and its replicas in the
command line arguments.

Usage:

	litestream replicate [arguments]

	litestream replicate [arguments] DB_PATH REPLICA_URL [REPLICA_URL...]

Arguments:

	-config PATH
	    Specifies the configuration file.
	    Defaults to %s

	-exec CMD
	    Executes a subcommand. Litestream will exit when the child
	    process exits. Useful for simple process management.

	-no-expand-env
	    Disables environment variable expansion in configuration file.

`[1:], DefaultConfigPath())
}

// Directory monitoring metrics.
var (
	monitoredDatabasesGauge = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "litestream_monitored_databases",
		Help: "Current number of databases being replicated",
	})

	databasesAddedCounter = promauto.NewCounter(prometheus.CounterOpts{
		Name: "litestream_databases_added_total",
		Help: "Total number of databases dynamically added at runtime",
	})

	directoryScanErrorsCounter = promauto.NewCounter(prometheus.CounterOpts{
		Name: "litestream_directory_scan_errors_total",
		Help: "Total number of errors encountered while scanning directories",
	})

	directoryScanDurationHistogram = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "litestream_directory_scan_duration_seconds",
		Help:    "Time spent scanning directories for new databases",
		Buckets: prometheus.DefBuckets,
	})

	databasesSkippedCounter = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "litestream_databases_skipped_total",
		Help: "Total number of databases skipped due to limits or errors",
	}, []string{"reason"})

	databasesRemovedCounter = promauto.NewCounter(prometheus.CounterOpts{
		Name: "litestream_databases_removed_total",
		Help: "Total number of databases removed after deletion detection",
	})

	databaseOperationErrorsCounter = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "litestream_database_operation_errors_total",
		Help: "Total number of database operation errors by operation type",
	}, []string{"operation"})
)

// GetDatabaseOperationErrorsCounter returns the database operation errors counter for testing.
func GetDatabaseOperationErrorsCounter() *prometheus.CounterVec {
	return databaseOperationErrorsCounter
}

// binaryJitter generates a deterministic jitter value using van der Corput sequence in base 2.
// Returns a value in [0, 1] that spreads databases evenly across the scan interval.
// Actual sequence: 0.5, 0.25, 0.75, 0.125, 0.625, 0.375, 0.875, 0.0625, ...
// Algorithm: Reverse binary representation of (index+1) and interpret as fractional binary.
// Why index+1? van der Corput sequence starts at n=1, so index 0 maps to n=1.
func binaryJitter(index int) float64 {
	if index < 0 {
		return 0.0 // Defensive: prevent infinite loop
	}

	result := 0.0
	denominator := 2.0
	n := index + 1 // van der Corput is 1-indexed

	// Extract bits from LSB to MSB and place them after decimal point
	// Example: n=5 (101₂) → 0.101₂ = 1/2 + 0/4 + 1/8 = 0.625
	for n > 0 {
		if n&1 == 1 {
			result += 1.0 / denominator
		}
		denominator *= 2.0
		n >>= 1
	}

	return result
}

// calculateJitteredDelay calculates the delay before starting directory scan
// based on database index using binary jitter (van der Corput sequence).
func calculateJitteredDelay(interval time.Duration, dbIndex int) time.Duration {
	jitterPercent := binaryJitter(dbIndex)
	return time.Duration(float64(interval) * jitterPercent)
}
