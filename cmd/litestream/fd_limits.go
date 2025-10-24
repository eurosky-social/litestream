package main

import (
	"fmt"
	"log/slog"
	"syscall"
	"unsafe"
)

const (
	// FDsPerDatabase is the number of file descriptors used per database.
	// Empirically measured: 3x .db + 1x .wal + 1x .shm = 5 FDs per database
	FDsPerDatabase = 5

	// FDOverhead is the buffer for other file descriptors (Prometheus, logging, etc.)
	FDOverhead = 200
)

// FDProvider abstracts file descriptor operations for testability.
type FDProvider interface {
	// GetLimit returns the current soft and hard FD limits.
	GetLimit() (soft uint64, hard uint64, err error)

	// SetLimit sets the soft FD limit (capped by hard limit).
	SetLimit(soft uint64) error

	// GetCurrentCount returns the number of currently open file descriptors.
	GetCurrentCount() (int, error)
}

// SystemFDProvider implements FDProvider using actual system calls.
type SystemFDProvider struct{}

// GetLimit returns the current soft and hard FD limits from the system.
func (p *SystemFDProvider) GetLimit() (uint64, uint64, error) {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return 0, 0, fmt.Errorf("failed to get file descriptor limits: %w", err)
	}
	return limit.Cur, limit.Max, nil
}

// SetLimit sets the soft FD limit on the system.
func (p *SystemFDProvider) SetLimit(soft uint64) error {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return fmt.Errorf("failed to get current limits: %w", err)
	}

	limit.Cur = soft
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return fmt.Errorf("failed to set file descriptor limit to %d: %w", soft, err)
	}
	return nil
}

// GetCurrentCount returns the current number of open file descriptors.
// This is a Linux-specific implementation using /proc/self/fd.
func (p *SystemFDProvider) GetCurrentCount() (int, error) {
	f, err := syscall.Open("/proc/self/fd", syscall.O_RDONLY, 0)
	if err != nil {
		return 0, fmt.Errorf("failed to open /proc/self/fd: %w", err)
	}
	defer syscall.Close(f)

	var buf [8192]byte
	count := 0
	for {
		n, err := syscall.ReadDirent(f, buf[:])
		if err != nil {
			return 0, fmt.Errorf("failed to read directory: %w", err)
		}
		if n == 0 {
			break
		}

		offset := 0
		for offset < n {
			dirent := (*syscall.Dirent)(unsafe.Pointer(&buf[offset]))
			if dirent.Reclen == 0 {
				break
			}
			count++
			offset += int(dirent.Reclen)
		}
	}

	// Subtract 2 for "." and ".." entries, and 1 for the fd we opened
	if count >= 3 {
		count -= 3
	}

	return count, nil
}

// calculateNeededFDs calculates the number of file descriptors needed for the given number of databases.
func calculateNeededFDs(numDatabases int) uint64 {
	return uint64(numDatabases*FDsPerDatabase + FDOverhead)
}

// calculateMaxDatabasesFromLimit calculates the maximum number of databases that can be supported
// with the given file descriptor limit.
func calculateMaxDatabasesFromLimit(fdLimit uint64) int {
	if fdLimit <= FDOverhead {
		return 0
	}
	return int((fdLimit - FDOverhead) / FDsPerDatabase)
}

// checkAndRaiseFDLimits checks if the current FD limits are sufficient for the expected number of databases
// and attempts to raise them if needed. Accepts an FDProvider for testability.
func checkAndRaiseFDLimits(provider FDProvider, expectedDatabases int) error {
	soft, hard, err := provider.GetLimit()
	if err != nil {
		return err
	}

	neededFDs := calculateNeededFDs(expectedDatabases)

	slog.Info("file descriptor limits check",
		"expected_databases", expectedDatabases,
		"needed_fds", neededFDs,
		"current_soft", soft,
		"current_hard", hard)

	// If current soft limit is sufficient, we're good
	if soft >= neededFDs {
		slog.Info("file descriptor limits are sufficient")
		return nil
	}

	// Try to raise soft limit to needed value (capped at hard limit)
	newSoft := neededFDs
	if newSoft > hard {
		newSoft = hard
	}

	if err := provider.SetLimit(newSoft); err != nil {
		return err
	}

	slog.Info("raised file descriptor limit", "new_soft_limit", newSoft)

	// Check if we still don't have enough after raising
	if newSoft < neededFDs {
		return fmt.Errorf("insufficient file descriptor limit: need %d, have %d (hard limit is %d)\n"+
			"To increase the hard limit, configure /etc/security/limits.conf:\n"+
			"  * soft nofile %d\n"+
			"  * hard nofile %d",
			neededFDs, newSoft, hard, neededFDs, neededFDs)
	}

	return nil
}

// getCurrentFDCount returns the current number of open file descriptors using the default system provider.
// This is a convenience wrapper for backward compatibility.
func getCurrentFDCount() (int, error) {
	provider := &SystemFDProvider{}
	return provider.GetCurrentCount()
}

// getFDLimit returns the current soft limit for file descriptors using the default system provider.
// This is a convenience wrapper for backward compatibility.
func getFDLimit() (uint64, error) {
	provider := &SystemFDProvider{}
	soft, _, err := provider.GetLimit()
	return soft, err
}

// validateMaxDatabases validates that the configured max-databases doesn't exceed system FD capacity.
// Returns error if max-databases requires more FDs than the hard limit allows.
func validateMaxDatabases(provider FDProvider, maxDatabases int) error {
	_, hard, err := provider.GetLimit()
	if err != nil {
		return fmt.Errorf("failed to get FD limits: %w", err)
	}

	maxCapacity := calculateMaxDatabasesFromLimit(hard)
	if maxDatabases > maxCapacity {
		return fmt.Errorf("max-databases %d exceeds file descriptor capacity %d (hard limit: %d)",
			maxDatabases, maxCapacity, hard)
	}

	return nil
}
