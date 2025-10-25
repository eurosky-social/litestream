# Litestream Fork Review

## Findings

1. **High – `follow-symlinks` skips databases behind symlinked directories** (`cmd/litestream/main.go`, `FindSQLiteDatabases` around lines 560-585). The walker never recurses into directory symlinks, so `follow-symlinks: true` only works for file links. Any tenants mounted via a symlinked directory are invisible to discovery, which breaks common Kubernetes layout patterns.

2. **High – Replica destinations collide for nested databases** (`cmd/litestream/main.go`, `CopyDBConfigWithReplicaPath` around lines 680-726). The replica path/URL suffix is built from `filepath.Base(dbPath)`. Two tenant DBs that share a filename in different subdirectories (e.g. `tenants/acme/data.db` and `tenants/zen/data.db`) will both replicate into the same remote location, corrupting backups. We need to derive a stable relative path from the watched directory instead of only using the base name.

3. **High – FDLease never releases slots** (`cmd/litestream/replicate.go`, `checkForNewDatabases` around lines 365-445). We acquire and commit a lease token for every dynamically added DB, but we never keep the token or call `fdLease.Release` when the DB is removed. After enough churn the lease sees all slots as consumed and prevents new databases from starting even though FDs are available.

4. **High – `max-databases` ignores recursive children and deletions** (`cmd/litestream/replicate.go`, `checkForNewDatabases` around lines 366-470). The limit/deletion logic compares `filepath.Dir(dbPath)` to the watched directory. For recursive watches this misses databases in subdirectories (so the limit is never enforced) and it also skips removal when a nested DB is deleted, so replication keeps running against a non-existent file.

5. **High – FD capacity calculation is wrong** (`cmd/litestream/replicate.go` around lines 130-150). `expectedDatabases += *dbConfig.MaxDatabases - len(dbs)` subtracts the global DB count instead of the per-directory count, and the `else` branch overwrites the running total entirely. This can drive the estimate negative or wildly low, so `checkAndRaiseFDLimits` runs with bogus numbers and we start hitting FD exhaustion the moment new databases appear.

6. **Medium – Directory scan backoff is never applied** (`cmd/litestream/replicate.go`, `monitorDirectory` & `checkForNewDatabases`). We record failures in `directoryScanBackoff` but the ticker interval never changes, so repeated errors still hammer the filesystem every `scan-interval`. Either wire `NextInterval()` into the ticker or drop the metric; right now the "exponential backoff" is cosmetic.

7. **High – GHCR workflow overwrites `latest` from every branch** (`.github/workflows/build-and-push-ghcr.yaml`). The metadata step always emits a `latest` tag, so any push from a feature branch will publish a `latest` image and manifest that doesn’t match `main`. That clobbers the prod tag on every WIP push. Restrict `latest` to the release branch (or rely on semver tags) before enabling this.

8. **High – Workflow auto-tags the repo on every push** (`.github/workflows/build-and-push-ghcr.yaml`). The merge job creates an annotated tag with the current timestamp and pushes it back to `origin` on **every** push event. That floods the repo with release tags, breaks branch-protection (GITHUB_TOKEN can’t push to protected branches), and diverges history when contributors push from forks. Only run the tagging step on releases, or drop it entirely.

9. **High – ExponentialBackoff isn’t thread-safe** (`backoff.go`). `ReplicateCommand` shares one instance across multiple directory-monitor goroutines, but the struct has no locking. Once the backoff actually gates scans, concurrent `RecordFailure/Success` calls will race and corrupt the timing. Wrap the fields in a mutex (or allocate one backoff per directory).

10. **High – FD limit tests mutate the host** (`cmd/litestream/fd_limits_test.go`). `TestCheckAndRaiseFDLimits` calls the real `SystemFDProvider`, which tries to `setrlimit(RLIMIT_NOFILE)` to thousands of descriptors. On macOS (and most CI boxes) that call fails with `operation not permitted`, so the test suite goes red. Even when it “works” it permanently bumps the developer’s limits. Please replace those cases with the mock provider and keep the real syscall path behind an opt-in integration test.

11. **High – Symlink guard lets escapes through** (`cmd/litestream/main.go`, `FindSQLiteDatabases`). Allowing `follow-symlinks` still uses `strings.HasPrefix(realPath, realDir)` to fence targets. That lets `/var/data/app2/foo.db` through when the watched dir is `/var/data/app`. Attackers can drop a symlink to `/var/data/app2` and leak other tenants’ databases. Use `filepath.Rel` (or compare path components) instead of raw prefix checks.

12. **High – Tests now require CGO + SQLite headers** (`cmd/litestream/main_test.go`). The new helpers import `github.com/mattn/go-sqlite3`, which only builds with CGO. That breaks `go test` on Linux/arm64 in CI (and anyone with `CGO_ENABLED=0`). Please stick to the existing pure-Go `modernc.org/sqlite` driver (already in the tree) or generate the header bytes manually.

13. **High – Integration tests leak a running HTTP server** (`cmd/litestream/replicate_integration_test.go`). `ReplicateCommand.Run` spins up `http.ListenAndServe` on the default metrics port (9090) and the tests never shut it down. After the first case, the port stays bound forever, so every later test (and local `litestream`) fails with “address already in use”. Use an `httptest.Server` or let the command bind to `:0` and close the listener when the context cancels.

14. **High – Jitter tests assume exact floats** (`cmd/litestream/jitter_test.go`). The van-der-Corput helpers use binary fractions; you’re comparing doubles like `0.625` with `==`. On ARM or with Go’s math/big optimizations we’ll see `0.6249999998` and the suite fails. Switch to `math.Abs(a-b) < epsilon`.

15. **High – Integration tests duplicate helpers** (both `cmd/litestream/testutil_integration_test.go` and `cmd/litestream/testutil_test.go`). Two nearly identical `getCounterVecValue` copies race to register Prometheus collectors in separate packages. When tests run in parallel the registry sees duplicate descriptors and panics. Export one helper from a shared test package instead of registering twice.

16. **High – DB shutdown swallows real errors** (`db.go`). The new guard treats *any* “transaction already committed or rolled back” as ignorable. That message comes from Go’s SQL layer when a driver misbehaves; masking it hides data-loss bugs. Handle that specific shutdown path (or check `errors.Is(err, sql.ErrTxDone)`) instead of string matching the entire error.

17. **Medium – Replica backoff never kicks in** (`replica.go`). You record successes/failures on `syncBackoff` but `monitor()` still ticks on the fixed `SyncInterval`. The next loop iteration happens immediately, so the “exponential backoff” is cosmetic. Either sleep for `NextInterval()` after failures or drop the dead code.

18. **Low – Backoff test doesn’t assert anything** (`cmd/litestream/replica_test.go`, `TestReplica_SyncRecordsBackoff/Fault`). The “failure” branch just calls `replica.Sync` and ignores the result, so it would pass even if `RecordFailure()` stopped working. Please make the test check the interval actually grows.

## Questions / Follow-ups

- How do we want to scope replica/meta paths for directory configs so that nested tenants cannot collide? We probably need access to the original directory root when copying the config.

## Suggested Fixes

1. When `follow-symlinks` is set, detect directory links and explicitly walk their target (after the safety checks).
2. Build replica/meta-path suffixes from the path relative to `dbc.Directory` (or require uniqueness enforcement) so each tenant lands in its own bucket prefix.
3. Store the lease token alongside the DB (e.g. via `DB` metadata or a map) and release it on close/removal.
4. For limit/removal bookkeeping, compare against the directory root using `strings.HasPrefix`/`filepath.Rel`, so recursive children are counted and deletions are noticed.
5. Recompute `expectedDatabases` per directory (e.g. `+= max - len(dirDbs)`) and never clobber the aggregate when no max is set—fall back to FD limits on a per-directory basis instead.
6. Feed the backoff interval into the scan ticker (or delay the next iteration) so we actually reduce pressure after repeated failures.
