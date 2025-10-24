package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// FDLease manages file descriptor reservations with token-based leasing.
// Prevents race conditions when multiple goroutines try to open databases concurrently.
type FDLease struct {
	mu            sync.Mutex
	limit         int64                 // Total FD limit
	activeDBs     int64                 // Number of committed/active databases
	pendingLeases map[string]time.Time  // token -> expiry time
	activeTokens  map[string]struct{}   // tokens that have been committed
	tokenExpiry   time.Duration         // How long tokens are valid
	cleanupTicker *time.Ticker          // Background cleanup ticker
	stopCh        chan struct{}         // Signal to stop background cleanup
	wg            sync.WaitGroup        // Wait for cleanup goroutine
}

// FDLeaseStats provides statistics about the current lease state.
type FDLeaseStats struct {
	ActiveDBs      int64
	PendingLeases  int
	Limit          int64
	AvailableSlots int64
}

// NewFDLease creates a new FD lease manager with default 10s token expiry.
func NewFDLease(fdLimit int64) *FDLease {
	return NewFDLeaseWithExpiry(fdLimit, 10*time.Second)
}

// NewFDLeaseWithExpiry creates an FD lease manager with custom token expiry.
func NewFDLeaseWithExpiry(fdLimit int64, tokenExpiry time.Duration) *FDLease {
	return &FDLease{
		limit:         fdLimit,
		activeDBs:     0,
		pendingLeases: make(map[string]time.Time),
		activeTokens:  make(map[string]struct{}),
		tokenExpiry:   tokenExpiry,
		stopCh:        make(chan struct{}),
	}
}

// NewFDLeaseWithCleanup creates an FD lease with automatic background cleanup.
func NewFDLeaseWithCleanup(fdLimit int64, tokenExpiry, cleanupInterval time.Duration) *FDLease {
	lease := NewFDLeaseWithExpiry(fdLimit, tokenExpiry)
	lease.cleanupTicker = time.NewTicker(cleanupInterval)

	// Start background cleanup goroutine
	lease.wg.Add(1)
	go lease.runCleanup()

	return lease
}

// runCleanup runs periodic cleanup of expired tokens.
func (f *FDLease) runCleanup() {
	defer f.wg.Done()

	for {
		select {
		case <-f.cleanupTicker.C:
			f.CleanupExpired()
		case <-f.stopCh:
			return
		}
	}
}

// Stop stops the background cleanup goroutine.
func (f *FDLease) Stop() {
	if f.cleanupTicker != nil {
		f.cleanupTicker.Stop()
		close(f.stopCh)
		f.wg.Wait()
	}
}

// Acquire reserves an FD slot and returns a token.
// Returns error if no slots available.
func (f *FDLease) Acquire() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	// Calculate total needed FDs including overhead
	totalDBs := f.activeDBs + int64(len(f.pendingLeases)) + 1
	neededFDs := (totalDBs * FDsPerDatabase) + FDOverhead

	if neededFDs > f.limit {
		return "", fmt.Errorf("file descriptor limit reached: need %d, limit %d", neededFDs, f.limit)
	}

	// Generate unique token
	token := generateToken()

	// Record pending lease with expiry
	f.pendingLeases[token] = time.Now().Add(f.tokenExpiry)

	return token, nil
}

// Commit confirms a token and marks the database as active.
// Returns error if token is invalid or expired.
func (f *FDLease) Commit(token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	// Check if token exists and is not expired
	expiry, exists := f.pendingLeases[token]
	if !exists {
		return fmt.Errorf("invalid token: %s", token)
	}

	if time.Now().After(expiry) {
		// Token expired, clean it up
		delete(f.pendingLeases, token)
		return fmt.Errorf("token expired: %s", token)
	}

	// Move from pending to active
	delete(f.pendingLeases, token)
	f.activeTokens[token] = struct{}{}
	f.activeDBs++

	return nil
}

// Release frees an FD slot for the given token.
// Returns error if token is invalid.
func (f *FDLease) Release(token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	// Check if this is an active token
	if _, exists := f.activeTokens[token]; !exists {
		return fmt.Errorf("invalid or already released token: %s", token)
	}

	delete(f.activeTokens, token)
	f.activeDBs--

	return nil
}

// CleanupExpired removes expired pending leases.
func (f *FDLease) CleanupExpired() {
	f.mu.Lock()
	defer f.mu.Unlock()

	now := time.Now()
	for token, expiry := range f.pendingLeases {
		if now.After(expiry) {
			delete(f.pendingLeases, token)
		}
	}
}

// Stats returns current statistics.
func (f *FDLease) Stats() FDLeaseStats {
	f.mu.Lock()
	defer f.mu.Unlock()

	available := f.limit - (f.activeDBs * FDsPerDatabase) - (int64(len(f.pendingLeases)) * FDsPerDatabase)
	if available < 0 {
		available = 0
	}

	return FDLeaseStats{
		ActiveDBs:      f.activeDBs,
		PendingLeases:  len(f.pendingLeases),
		Limit:          f.limit,
		AvailableSlots: available / FDsPerDatabase,
	}
}

// generateToken creates a random token for tracking leases.
func generateToken() string {
	bytes := make([]byte, 16)
	rand.Read(bytes)
	return hex.EncodeToString(bytes)
}

// FDLeaseManager is a global FD lease instance for the replicate command.
var globalFDLease *FDLease

// InitGlobalFDLease initializes the global FD lease manager.
func InitGlobalFDLease(fdLimit int64) {
	globalFDLease = NewFDLeaseWithCleanup(fdLimit, 10*time.Second, 10*time.Second)
}

// StopGlobalFDLease stops the global FD lease background cleanup.
func StopGlobalFDLease() {
	if globalFDLease != nil {
		globalFDLease.Stop()
	}
}

// AcquireFDSlot is a convenience function using the global lease.
func AcquireFDSlot(ctx context.Context) (string, error) {
	if globalFDLease == nil {
		return "", fmt.Errorf("FD lease not initialized")
	}
	return globalFDLease.Acquire()
}

// CommitFDSlot is a convenience function using the global lease.
func CommitFDSlot(token string) error {
	if globalFDLease == nil {
		return fmt.Errorf("FD lease not initialized")
	}
	return globalFDLease.Commit(token)
}

// ReleaseFDSlot is a convenience function using the global lease.
func ReleaseFDSlot(token string) error {
	if globalFDLease == nil {
		return fmt.Errorf("FD lease not initialized")
	}
	return globalFDLease.Release(token)
}
