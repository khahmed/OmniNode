package sysctl

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeSysctl creates a temporary /proc/sys-like directory structure.
// The returned cleanup function restores the original procRoot.
func fakeSysctl(t *testing.T, initial map[string]string) (root string, cleanup func()) {
	t.Helper()
	root = t.TempDir()
	for key, value := range initial {
		// Convert "net.core.somaxconn" to "net/core/somaxconn"
		path := filepath.Join(root, keyToPath(key))
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	restore := WithRoot(root)
	return root, func() { restore() }
}

func TestApply(t *testing.T) {
	_, cleanup := fakeSysctl(t, map[string]string{
		"net.core.somaxconn": "128",
	})
	defer cleanup()

	if err := Apply([]Param{{Key: "net.core.somaxconn", Value: "4096"}}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	val, err := readValue("net.core.somaxconn")
	if err != nil {
		t.Fatalf("readValue failed: %v", err)
	}
	if val != "4096" {
		t.Errorf("expected 4096, got %q", val)
	}
}

func TestApplyEmpty(t *testing.T) {
	_, cleanup := fakeSysctl(t, map[string]string{"vm.swappiness": "60"})
	defer cleanup()

	if err := Apply(nil); err != nil {
		t.Errorf("Apply(nil) should not error: %v", err)
	}
	if err := Apply([]Param{}); err != nil {
		t.Errorf("Apply([]) should not error: %v", err)
	}
}

func TestSnapshot(t *testing.T) {
	_, cleanup := fakeSysctl(t, map[string]string{
		"net.core.somaxconn":  "128",
		"net.ipv4.tcp_tw_reuse": "0",
	})
	defer cleanup()

	snap, err := Snapshot([]string{"net.core.somaxconn", "net.ipv4.tcp_tw_reuse"})
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap["net.core.somaxconn"] != "128" {
		t.Errorf("expected 128, got %q", snap["net.core.somaxconn"])
	}
	if snap["net.ipv4.tcp_tw_reuse"] != "0" {
		t.Errorf("expected 0, got %q", snap["net.ipv4.tcp_tw_reuse"])
	}
}

func TestSnapshotMissingKey(t *testing.T) {
	_, cleanup := fakeSysctl(t, map[string]string{})
	defer cleanup()

	_, err := Snapshot([]string{"nonexistent.param"})
	if err == nil {
		t.Error("expected error for missing key")
	}
}

func TestRestore(t *testing.T) {
	_, cleanup := fakeSysctl(t, map[string]string{
		"net.core.somaxconn": "128",
	})
	defer cleanup()

	// Change it
	if err := Apply([]Param{{Key: "net.core.somaxconn", Value: "9999"}}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Restore
	if err := Restore(map[string]string{"net.core.somaxconn": "128"}); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	val, err := readValue("net.core.somaxconn")
	if err != nil {
		t.Fatalf("readValue failed: %v", err)
	}
	if val != "128" {
		t.Errorf("expected 128 after restore, got %q", val)
	}
}

func TestRestoreEmpty(t *testing.T) {
	_, cleanup := fakeSysctl(t, map[string]string{"vm.swappiness": "60"})
	defer cleanup()

	if err := Restore(nil); err != nil {
		t.Errorf("Restore(nil) should not error: %v", err)
	}
	if err := Restore(map[string]string{}); err != nil {
		t.Errorf("Restore({}) should not error: %v", err)
	}
}

func TestApplyRestoreRoundTrip(t *testing.T) {
	_, cleanup := fakeSysctl(t, map[string]string{
		"net.core.somaxconn":    "128",
		"net.ipv4.tcp_tw_reuse": "0",
	})
	defer cleanup()

	initial := map[string]string{
		"net.core.somaxconn":    "128",
		"net.ipv4.tcp_tw_reuse": "0",
	}

	// Apply new values
	newParams := []Param{
		{Key: "net.core.somaxconn", Value: "8192"},
		{Key: "net.ipv4.tcp_tw_reuse", Value: "1"},
	}
	if err := Apply(newParams); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Verify changes applied
	for _, p := range newParams {
		val, _ := readValue(p.Key)
		if val != p.Value {
			t.Errorf("after apply: %s = %q, want %q", p.Key, val, p.Value)
		}
	}

	// Restore
	if err := Restore(initial); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	// Verify restored
	for k, v := range initial {
		val, _ := readValue(k)
		if val != v {
			t.Errorf("after restore: %s = %q, want %q", k, val, v)
		}
	}
}

func TestKeyToPath(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"net.core.somaxconn", "net/core/somaxconn"},
		{"vm.swappiness", "vm/swappiness"},
		{"simple", "simple"},
	}
	for _, tt := range tests {
		got := keyToPath(tt.input)
		if got != tt.want {
			t.Errorf("keyToPath(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestKeys(t *testing.T) {
	params := []Param{
		{Key: "a", Value: "1"},
		{Key: "b", Value: "2"},
	}
	keys := Keys(params)
	if len(keys) != 2 || keys[0] != "a" || keys[1] != "b" {
		t.Errorf("Keys() = %v, want [a b]", keys)
	}
}

func TestKeyNotFoundError(t *testing.T) {
	_, cleanup := fakeSysctl(t, map[string]string{})
	defer cleanup()

	err := Apply([]Param{{Key: "missing.key", Value: "1"}})
	if err == nil {
		t.Error("expected error for missing sysctl key")
	}
}
