// Package harness provides the OmniNode node harness control loop and
// rollback manager for safe optimization execution.
package harness

import (
	"fmt"
	"log"
	"sync"

	"github.com/khalid/omninode/pkg/cgroup"
	"github.com/khalid/omninode/pkg/sysctl"
)

// RollbackManager captures system state before mutations and provides
// atomic rollback on failure. Operations are ordered: sysctl, then
// cgroup, then eBPF. Rollback runs in reverse order.
type RollbackManager struct {
	mu sync.Mutex

	sysctlSnapshot map[string]string // key → value before mutation
	cgroupPath     string
	cgroupConfig   cgroup.Config // original config before mutation

	cleanup []func() error // deferred cleanup stack (eBPF detach, etc.)
}

// NewRollbackManager creates an empty rollback manager.
func NewRollbackManager() *RollbackManager {
	return &RollbackManager{
		cleanup: make([]func() error, 0),
	}
}

// SnapshotSysctl captures the current values of the given sysctl keys.
func (rm *RollbackManager) SnapshotSysctl(keys []string) error {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	snap, err := sysctl.Snapshot(keys)
	if err != nil {
		return fmt.Errorf("rollback snapshot sysctl: %w", err)
	}
	rm.sysctlSnapshot = snap
	log.Printf("[rollback] captured sysctl snapshot for %d keys", len(snap))
	return nil
}

// SnapshotCgroup captures the current cgroup config at the given path.
func (rm *RollbackManager) SnapshotCgroup(path string) error {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	cfg, err := cgroup.Current(path)
	if err != nil {
		return fmt.Errorf("rollback snapshot cgroup: %w", err)
	}
	rm.cgroupPath = path
	rm.cgroupConfig = cfg
	log.Printf("[rollback] captured cgroup snapshot at %s: cpu=%d mem=%d", path, cfg.CPUMillicores, cfg.MemoryBytes)
	return nil
}

// AddCleanup registers a cleanup function (called in LIFO order during rollback).
// Used for eBPF detach functions and other deferred teardown.
func (rm *RollbackManager) AddCleanup(fn func() error) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	rm.cleanup = append(rm.cleanup, fn)
}

// Rollback restores all snapshots in reverse order:
// 1. eBPF cleanup functions (LIFO)
// 2. cgroup reset to snapshot
// 3. sysctl restore to snapshot
func (rm *RollbackManager) Rollback() error {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	var errs []error

	// Run cleanup functions in reverse order.
	for i := len(rm.cleanup) - 1; i >= 0; i-- {
		if err := rm.cleanup[i](); err != nil {
			errs = append(errs, fmt.Errorf("rollback cleanup: %w", err))
		}
	}

	// Restore cgroup.
	if rm.cgroupPath != "" {
		if err := cgroup.Apply(rm.cgroupPath, rm.cgroupConfig); err != nil {
			errs = append(errs, fmt.Errorf("rollback cgroup: %w", err))
		}
		log.Printf("[rollback] restored cgroup at %s", rm.cgroupPath)
	}

	// Restore sysctl.
	if len(rm.sysctlSnapshot) > 0 {
		if err := sysctl.Restore(rm.sysctlSnapshot); err != nil {
			errs = append(errs, fmt.Errorf("rollback sysctl: %w", err))
		}
		log.Printf("[rollback] restored %d sysctl values", len(rm.sysctlSnapshot))
	}

	if len(errs) > 0 {
		return fmt.Errorf("rollback completed with %d errors: %v", len(errs), errs)
	}
	return nil
}

// Commit discards all snapshots and cleanup functions, marking the
// optimization as successfully applied.
func (rm *RollbackManager) Commit() {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	rm.sysctlSnapshot = nil
	rm.cgroupPath = ""
	rm.cgroupConfig = cgroup.Config{}
	rm.cleanup = nil
	log.Printf("[rollback] committed — snapshots discarded")
}
