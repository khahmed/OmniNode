package harness

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/khalid/omninode/pkg/cgroup"
	"github.com/khalid/omninode/pkg/sysctl"
)

func TestRollbackManagerNew(t *testing.T) {
	rm := NewRollbackManager()
	if rm == nil {
		t.Fatal("expected non-nil manager")
	}
}

func TestRollbackSnapshotSysctl(t *testing.T) {
	root := t.TempDir()
	restore := sysctl.WithRoot(root)
	defer restore()

	// Create a fake sysctl file
	dir := filepath.Join(root, "net", "core")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "somaxconn"), []byte("128\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rm := NewRollbackManager()
	if err := rm.SnapshotSysctl([]string{"net.core.somaxconn"}); err != nil {
		t.Fatalf("SnapshotSysctl failed: %v", err)
	}
	if rm.sysctlSnapshot["net.core.somaxconn"] != "128" {
		t.Errorf("expected 128, got %q", rm.sysctlSnapshot["net.core.somaxconn"])
	}
}

func TestRollbackSnapshotCgroup(t *testing.T) {
	root := t.TempDir()
	restore := cgroup.WithRoot(root)
	defer restore()

	path := "test-wl"
	dir := filepath.Join(root, path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cpu.max"), []byte("max 100000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "memory.max"), []byte("max\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rm := NewRollbackManager()
	if err := rm.SnapshotCgroup(path); err != nil {
		t.Fatalf("SnapshotCgroup failed: %v", err)
	}
	if rm.cgroupPath != path {
		t.Errorf("expected path %q, got %q", path, rm.cgroupPath)
	}
}

func TestRollbackAndRecover(t *testing.T) {
	root := t.TempDir()
	defer sysctl.WithRoot(root)()
	defer cgroup.WithRoot(root)()

	// Set up fake sysctl
	os.MkdirAll(filepath.Join(root, "net", "core"), 0o755)
	os.WriteFile(filepath.Join(root, "net", "core", "somaxconn"), []byte("128\n"), 0o644)

	// Set up fake cgroup
	os.MkdirAll(filepath.Join(root, "test-wl"), 0o755)
	os.WriteFile(filepath.Join(root, "test-wl", "cpu.max"), []byte("max 100000\n"), 0o644)
	os.WriteFile(filepath.Join(root, "test-wl", "memory.max"), []byte("max\n"), 0o644)

	rm := NewRollbackManager()
	rm.SnapshotSysctl([]string{"net.core.somaxconn"})
	rm.SnapshotCgroup("test-wl")

	// Apply changes
	sysctl.Apply([]sysctl.Param{{Key: "net.core.somaxconn", Value: "9999"}})
	cgroup.Apply("test-wl", cgroup.Config{CPUMillicores: 2000, MemoryBytes: 512 << 20})

	// Rollback
	if err := rm.Rollback(); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}

	// Verify sysctl restored
	snap, _ := sysctl.Snapshot([]string{"net.core.somaxconn"})
	if snap["net.core.somaxconn"] != "128" {
		t.Errorf("sysctl not restored: got %q, want 128", snap["net.core.somaxconn"])
	}

	// Verify cgroup restored
	cfg, _ := cgroup.Current("test-wl")
	if cfg.CPUMillicores != 0 {
		t.Errorf("cgroup CPU not restored: got %d, want 0", cfg.CPUMillicores)
	}
}

func TestRollbackCommit(t *testing.T) {
	rm := NewRollbackManager()
	rm.sysctlSnapshot = map[string]string{"a": "1"}
	rm.cleanup = append(rm.cleanup, func() error { return nil })

	rm.Commit()

	if rm.sysctlSnapshot != nil {
		t.Error("expected nil snapshot after commit")
	}
	if rm.cleanup != nil {
		t.Error("expected nil cleanup after commit")
	}
}

func TestRollbackCleanup(t *testing.T) {
	called := false
	rm := NewRollbackManager()
	rm.AddCleanup(func() error {
		called = true
		return nil
	})

	rm.Rollback()

	if !called {
		t.Error("expected cleanup function to be called")
	}
}

func TestRollbackCleanupError(t *testing.T) {
	rm := NewRollbackManager()
	rm.AddCleanup(func() error {
		return errors.New("cleanup error")
	})

	err := rm.Rollback()
	if err == nil {
		t.Fatal("expected error from cleanup failure")
	}
}

func TestRollbackEmpty(t *testing.T) {
	rm := NewRollbackManager()
	if err := rm.Rollback(); err != nil {
		t.Fatalf("rollback from empty state should not error: %v", err)
	}
}
