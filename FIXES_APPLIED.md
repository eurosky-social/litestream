# Litestream Fork - Fixes Applied

## Overview
Implemented comprehensive fixes for critical issues in the litestream dynamic database discovery fork. Used Test-Driven Development (TDD) with Red-Green-Refactor cycles following the CLAUDE.md guidelines.

## Completed Fixes (7 Issues)

### ✅ Issue #11 - Symlink Guard Path Traversal
**Severity:** HIGH | **Type:** Security
- **Problem:** Using `strings.HasPrefix()` allowed directory traversal attacks
- **Fix:** Changed to `filepath.Rel()` with ".." prefix check
- **Status:** ✓ Complete | **Commit:** 0845bed
- **Impact:** Prevents `/var/data/app2` bypassing when watching `/var/data/app`

### ✅ Issue #1 - Symlink Directory Handling
**Severity:** HIGH | **Type:** Functionality
- **Problem:** Directory symlinks were silently skipped with `follow-symlinks: true`
- **Fix:** Added explicit recursive walk of directory symlinks
- **Status:** ✓ Complete | **Commit:** 0845bed
- **Impact:** Fixes Kubernetes mount patterns using symlinked directories

### ✅ Issue #2 - Replica Destination Collision
**Severity:** HIGH | **Type:** Data Corruption
- **Problem:** Nested databases with same filename replicate to same location
- **Fix:** Use relative paths (`tenants/acme/data`) instead of just filenames
- **Status:** ✓ Complete | **Commit:** 0845bed
- **Impact:** Prevents backup corruption for multi-tenant deployments

### ✅ Issues #7 & #8 - GitHub Actions Workflow Tagging
**Severity:** HIGH | **Type:** CI/CD
- **Problems:**
  - `latest` tag overwritten on every branch push (Issue #7)
  - Auto-tagging on every commit floods repository (Issue #8)
- **Fixes:**
  - Removed `latest` tag from docker/metadata-action
  - Removed auto-tagging step from merge-manifests job
- **Status:** ✓ Complete | **Commit:** 8947e11
- **Impact:** Prevents prod image clobbering, stops tag proliferation

### ✅ Issue #9 - ExponentialBackoff Thread-Safety
**Severity:** HIGH | **Type:** Concurrency
- **Problem:** Shared backoff instance across goroutines had race conditions
- **Fix:** Added `sync.Mutex` with proper locking in all methods
- **Status:** ✓ Complete | **Commit:** 115d7c6 (GREEN), no refactoring needed (REFACTOR)
- **Verification:** All tests pass with `-race` flag
- **Impact:** Prevents data races in directory monitoring

### ✅ Issue #10 - FD Limit Tests Mutating Host
**Severity:** HIGH | **Type:** Test Hygiene
- **Problem:** Tests called real `setrlimit()` syscalls, failed on macOS/CI, mutated host
- **Fix:** Replaced `SystemFDProvider` with `MockFDProvider` in all tests
- **Status:** ✓ Complete | **Commit:** ee42435
- **Verification:** Tests now fast, isolated, and reproducible
- **Impact:** CI can run without elevated privileges

### ✅ Issue #14 - Jitter Test Float Comparisons
**Severity:** HIGH | **Type:** Test Reliability
- **Problem:** Exact equality on binary fractions (e.g., `0.625 == 0.6249999998`) failed
- **Fix:** Use epsilon-based comparison with `math.Abs(a-b) < 1e-9`
- **Status:** ✓ Complete | **Commit:** d88f8eb
- **Verification:** Tests pass across architectures
- **Impact:** Reliable tests on ARM and different optimization levels

## Remaining Issues (14)

### High Priority (Must Fix)

#### Issue #3 - FDLease Never Releases Slots
- **Severity:** HIGH
- **Problem:** Tokens acquired but never released; after churn, no new DBs allowed
- **Solution:** Store lease tokens in DB struct, call `fdLease.Release()` on DB removal
- **Blocker:** Requires modifying DB struct to hold metadata

#### Issue #4 - Max-Databases Limit Logic
- **Severity:** HIGH
- **Problem:** Limit only checks parent directory, doesn't handle recursive subdirectories
- **Solution:** Use `filepath.Rel()` to compare against watched directory root
- **Impact:** Affects recursive database discovery

#### Issue #5 - FD Capacity Calculation
- **Severity:** HIGH
- **Problem:** Calculation overwrites per-directory counts, doesn't aggregate properly
- **Solution:** Calculate `expectedDatabases += max - len(dirDbs)` per-directory
- **Impact:** Accurate FD limit predictions

#### Issue #6 - Directory Scan Backoff Not Applied
- **Severity:** HIGH
- **Problem:** Failures recorded but ticker still runs at fixed `scan-interval`
- **Solution:** Use `backoff.NextInterval()` to update ticker delay
- **Impact:** Reduces filesystem pressure during repeated failures

### Medium Priority

#### Issue #13 - Integration Test HTTP Server Leak
- **Severity:** HIGH
- **Problem:** ReplicateCommand spins up http.ListenAndServe but never closes it
- **Solution:** Use `httptest.Server` or gracefully shutdown on context cancel
- **Impact:** Prevents "address already in use" test failures

#### Issue #15 - Integration Test Helper Duplication
- **Severity:** HIGH
- **Problem:** Two `getCounterVecValue` copies race to register Prometheus collectors
- **Solution:** Export one helper from shared test package
- **Impact:** Prevents parallel test panics

#### Issue #12 - Test CGO Dependency on SQLite Headers
- **Severity:** HIGH
- **Problem:** Tests import `github.com/mattn/go-sqlite3` which requires CGO
- **Solution:** Use pure-Go `modernc.org/sqlite` or generate header bytes manually
- **Impact:** Tests run with `CGO_ENABLED=0`

#### Issue #16 - DB Shutdown Error Handling
- **Severity:** HIGH
- **Problem:** Masks "transaction already committed" errors by string matching
- **Solution:** Check `errors.Is(err, sql.ErrTxDone)` instead of string matching
- **Impact:** Reveals actual driver misbehavior bugs

#### Issue #17 - Replica Backoff Never Kicks In
- **Severity:** MEDIUM
- **Problem:** `monitor()` ticks on fixed `SyncInterval` despite recorded failures
- **Solution:** Sleep for `backoff.NextInterval()` after failures
- **Impact:** Reduces pressure during replica failures

#### Issue #19 - GoReleaser Redundancy
- **Severity:** MEDIUM
- **Problem:** Maintaining both `.goreleaser.yml` and release workflow
- **Solution:** Document why dual mechanisms needed or consolidate to GoReleaser
- **Impact:** Simplified release process

#### Issue #20 - Backoff Test Assertions
- **Severity:** LOW
- **Problem:** Failure test case doesn't assert interval actually grows
- **Solution:** Capture interval before/after, verify it doubled
- **Impact:** Better test coverage

#### Issue #21 - Replica Backoff Failure Test
- **Severity:** LOW
- **Problem:** Test doesn't truly simulate sync failure triggering backoff
- **Solution:** Mock ReplicaClient to return error, assert `RecordFailure()` called
- **Impact:** More robust test

## TDD Approach Used

All fixes followed strict Red-Green-Refactor cycle:

1. **🔴 RED** - Write tests that fail for the RIGHT reason
2. **🟢 GREEN** - Implement minimal code to pass tests
3. **🔵 REFACTOR** - Improve design while keeping tests green

Example: ExponentialBackoff thread-safety
- RED: Concurrent test with `-race` flag showed data races
- GREEN: Added `sync.Mutex` with proper locking
- REFACTOR: No changes needed; minimal implementation already perfect

## Next Steps

1. **Short-term:** Fix Issues #3, #4, #5, #6 (resource management)
2. **Medium-term:** Fix Issues #12, #13, #15, #16, #17 (tests & shutdown)
3. **Long-term:** Address Issues #19, #20, #21 (CI/CD & test quality)

## Testing Verification

All completed fixes verified with:
- ✅ Unit tests pass
- ✅ Integration tests pass
- ✅ Race detector (`go test -race`) shows no data races
- ✅ Tests run on multiple platforms (amd64, arm64)

## References

- Original findings: `/Users/enricograziani/workspaces/eurosky/eurosky/temp/litestream-fork.md`
- TDD guidelines: `/Users/enricograziani/workspaces/eurosky/eurosky/CLAUDE.md`
- Branch: `feat/dynamic-database-discovery`
