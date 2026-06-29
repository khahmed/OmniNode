package cgroup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupFakeCgroup(t *testing.T) (cgroupPath string, cleanup func()) {
	t.Helper()
	root := t.TempDir()
	restore := WithRoot(root)

	// Create a minimal cgroup directory with default "no limit" files
	path := "test-workload"
	dir := filepath.Join(root, path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cpu.max"), []byte("max 100000\n"), 0o644); err != nil {
		t.Fatalf("write cpu.max: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "memory.max"), []byte("max\n"), 0o644); err != nil {
		t.Fatalf("write memory.max: %v", err)
	}

	return path, func() { restore() }
}

func readControl(t *testing.T, path, control string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(cgroupRoot, path, control))
	if err != nil {
		t.Fatalf("read %s/%s: %v", path, control, err)
	}
	return strings.TrimRight(string(data), "\n")
}

func TestApplyCPUMemory(t *testing.T) {
	path, cleanup := setupFakeCgroup(t)
	defer cleanup()

	cfg := Config{CPUMillicores: 2000, MemoryBytes: 512 * 1024 * 1024}
	if err := Apply(path, cfg); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	cpu := readControl(t, path, "cpu.max")
	wantCPU := "200000 100000"
	if cpu != wantCPU {
		t.Errorf("cpu.max: got %q, want %q", cpu, wantCPU)
	}

	mem := readControl(t, path, "memory.max")
	wantMem := "536870912"
	if mem != wantMem {
		t.Errorf("memory.max: got %q, want %q", mem, wantMem)
	}
}

func TestApplyNoMemoryLimit(t *testing.T) {
	path, cleanup := setupFakeCgroup(t)
	defer cleanup()

	cfg := Config{CPUMillicores: 1000} // no memory limit
	if err := Apply(path, cfg); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	mem := readControl(t, path, "memory.max")
	if mem != "max" {
		t.Errorf("expected max, got %q", mem)
	}
}

func TestApplyNoCPULimit(t *testing.T) {
	path, cleanup := setupFakeCgroup(t)
	defer cleanup()

	cfg := Config{MemoryBytes: 256 << 20} // no CPU limit
	if err := Apply(path, cfg); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	cpu := readControl(t, path, "cpu.max")
	if !strings.HasPrefix(cpu, "max ") {
		t.Errorf("cpu.max: got %q, want prefix max", cpu)
	}
}

func TestReset(t *testing.T) {
	path, cleanup := setupFakeCgroup(t)
	defer cleanup()

	// Apply limits
	if err := Apply(path, Config{CPUMillicores: 2000, MemoryBytes: 512 << 20}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Verify limits applied
	cpu := readControl(t, path, "cpu.max")
	if !strings.Contains(cpu, "200000") {
		t.Errorf("expected cpu.max to contain 200000, got %q", cpu)
	}

	// Reset
	if err := Reset(path); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}

	cpu = readControl(t, path, "cpu.max")
	if !strings.HasPrefix(cpu, "max ") {
		t.Errorf("after reset cpu.max: got %q, want max", cpu)
	}

	mem := readControl(t, path, "memory.max")
	if mem != "max" {
		t.Errorf("after reset memory.max: got %q, want max", mem)
	}
}

func TestApplyIdempotent(t *testing.T) {
	path, cleanup := setupFakeCgroup(t)
	defer cleanup()

	cfg := Config{CPUMillicores: 1000, MemoryBytes: 256 << 20}
	for i := 0; i < 3; i++ {
		if err := Apply(path, cfg); err != nil {
			t.Fatalf("Apply iteration %d failed: %v", i, err)
		}
	}

	cpu := readControl(t, path, "cpu.max")
	// 1000 millicores with 100000 period = quota 100000
	if cpu != "100000 100000" {
		t.Errorf("cpu.max: got %q, want 100000 100000", cpu)
	}
}

func TestCurrent(t *testing.T) {
	path, cleanup := setupFakeCgroup(t)
	defer cleanup()

	// Initially (unlimited)
	cfg, err := Current(path)
	if err != nil {
		t.Fatalf("Current() failed: %v", err)
	}
	if cfg.CPUMillicores != 0 {
		t.Errorf("expected CPU 0 (unlimited), got %d", cfg.CPUMillicores)
	}

	// Apply and check
	applyCfg := Config{CPUMillicores: 2000, MemoryBytes: 512 << 20}
	if err := Apply(path, applyCfg); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	cfg, err = Current(path)
	if err != nil {
		t.Fatalf("Current() after apply failed: %v", err)
	}
	if cfg.CPUMillicores != 2000 {
		t.Errorf("CPU: got %d, want 2000", cfg.CPUMillicores)
	}
	if cfg.MemoryBytes != 512<<20 {
		t.Errorf("Memory: got %d, want %d", cfg.MemoryBytes, 512<<20)
	}
}

func TestApplyCreatesPath(t *testing.T) {
	root := t.TempDir()
	restore := WithRoot(root)
	defer restore()

	cfg := Config{CPUMillicores: 1000, MemoryBytes: 128 << 20}
	if err := Apply("new-cgroup-dir/test", cfg); err != nil {
		t.Fatalf("Apply to new path failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(root, "new-cgroup-dir/test", "cpu.max")); os.IsNotExist(err) {
		t.Error("cgroup directory was not created")
	}
}
