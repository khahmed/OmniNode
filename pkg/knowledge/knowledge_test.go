package knowledge

import (
	"os"
	"path/filepath"
	"testing"
)

// testManifest is a minimal YAML manifest used by the tests.
const testManifest = `runbooks:
  - id: go-grpc-xdp-opt
    title: "Go gRPC XDP Bypass"
    description: "XDP socket bypass for low-latency gRPC"
    labels:
      runtime: go-grpc
    ebpf_src: "go-grpc-xdp-opt/xdp_sk_bypass.c"
    sysctl:
      - key: "net.core.somaxconn"
        value: "8192"
    cgroup:
      cpu_millicores: 2000
      memory_bytes: 536870912

  - id: db-io-tuning
    title: "Database I/O Tuning"
    description: "I/O scheduler and block-layer tuning for database workloads"
    labels:
      runtime: db
      engine: postgres
    ebpf_src: "db-io-tuning/io_sched.c"
    sysctl:
      - key: "vm.dirty_ratio"
        value: "20"
      - key: "vm.dirty_background_ratio"
        value: "5"
    cgroup:
      cpu_millicores: 4000
      memory_bytes: 1073741824
`

func TestOpenClose(t *testing.T) {
	kb := openTestDB(t)
	kb.Close()
}

func TestBootstrap(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "_index.yaml")
	if err := os.WriteFile(manifestPath, []byte(testManifest), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(dir, "test.db")
	kb, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer kb.Close()

	if err := kb.Bootstrap(manifestPath); err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}

	// Verify the database has the right number of runbooks.
	var count int
	if err := kb.db.QueryRow("SELECT COUNT(*) FROM runbooks").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 runbooks, got %d", count)
	}
}

func TestQueryMatchingLabels(t *testing.T) {
	kb := bootstrapTestDB(t)

	rb := kb.Query(map[string]string{"runtime": "go-grpc"}, "node-1")
	if rb == nil {
		t.Fatal("expected non-nil runbook for matching labels")
	}
	if rb.ID != "go-grpc-xdp-opt" {
		t.Fatalf("expected runbook 'go-grpc-xdp-opt', got '%s'", rb.ID)
	}
	if rb.Title != "Go gRPC XDP Bypass" {
		t.Fatalf("expected title 'Go gRPC XDP Bypass', got '%s'", rb.Title)
	}
	if rb.Description != "XDP socket bypass for low-latency gRPC" {
		t.Fatalf("unexpected description")
	}
	if len(rb.SysctlPatch) != 1 || rb.SysctlPatch[0].Key != "net.core.somaxconn" || rb.SysctlPatch[0].Value != "8192" {
		t.Fatalf("unexpected sysctl patch: %+v", rb.SysctlPatch)
	}
	if rb.CGroupPatch.CPUMillicores != 2000 || rb.CGroupPatch.MemoryBytes != 536870912 {
		t.Fatalf("unexpected cgroup config: %+v", rb.CGroupPatch)
	}
}

func TestQueryMultiLabelMatch(t *testing.T) {
	kb := bootstrapTestDB(t)

	rb := kb.Query(map[string]string{"runtime": "db", "engine": "postgres"}, "node-1")
	if rb == nil {
		t.Fatal("expected non-nil runbook for multi-label match")
	}
	if rb.ID != "db-io-tuning" {
		t.Fatalf("expected runbook 'db-io-tuning', got '%s'", rb.ID)
	}
}

func TestQueryPartialMatchWithSufficientScore(t *testing.T) {
	kb := bootstrapTestDB(t)

	// Query with 2 labels, 1 matches => score 0.5 < 0.6, expect nil.
	rb := kb.Query(map[string]string{"runtime": "db", "engine": "mysql"}, "node-1")
	if rb != nil {
		t.Fatalf("expected nil for score < 0.6, got runbook %s", rb.ID)
	}
}

func TestQueryNoMatch(t *testing.T) {
	kb := bootstrapTestDB(t)

	rb := kb.Query(map[string]string{"runtime": "python"}, "node-1")
	if rb != nil {
		t.Fatalf("expected nil for non-matching labels, got runbook %s", rb.ID)
	}
}

func TestQueryEmptyLabels(t *testing.T) {
	kb := bootstrapTestDB(t)

	rb := kb.Query(map[string]string{}, "node-1")
	if rb != nil {
		t.Fatalf("expected nil for empty query labels")
	}
}

func TestMarkCompromisedExcludesRunbook(t *testing.T) {
	kb := bootstrapTestDB(t)

	// Before marking compromised, the query should succeed.
	rb := kb.Query(map[string]string{"runtime": "go-grpc"}, "node-42")
	if rb == nil || rb.ID != "go-grpc-xdp-opt" {
		t.Fatal("expected runbook before marking compromised")
	}

	// Mark compromised for node-42.
	if err := kb.MarkCompromised("go-grpc-xdp-opt", "node-42"); err != nil {
		t.Fatalf("MarkCompromised: %v", err)
	}

	// Query again for node-42 — should return nil.
	rb = kb.Query(map[string]string{"runtime": "go-grpc"}, "node-42")
	if rb != nil {
		t.Fatalf("expected nil for compromised runbook, got %s", rb.ID)
	}

	// Other nodes should still see the runbook.
	rb = kb.Query(map[string]string{"runtime": "go-grpc"}, "node-other")
	if rb == nil || rb.ID != "go-grpc-xdp-opt" {
		t.Fatal("expected other nodes to still see the runbook")
	}
}

func TestMarkCompromisedTwiceIsIdempotent(t *testing.T) {
	kb := bootstrapTestDB(t)

	if err := kb.MarkCompromised("go-grpc-xdp-opt", "node-1"); err != nil {
		t.Fatalf("first MarkCompromised: %v", err)
	}
	if err := kb.MarkCompromised("go-grpc-xdp-opt", "node-1"); err != nil {
		t.Fatalf("second MarkCompromised: %v", err)
	}

	rb := kb.Query(map[string]string{"runtime": "go-grpc"}, "node-1")
	if rb != nil {
		t.Fatalf("expected nil after double mark")
	}
}

// ---------------------------------------------------------------------------
// Test helpers
// ---------------------------------------------------------------------------

func openTestDB(t *testing.T) *KB {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	kb, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return kb
}

func bootstrapTestDB(t *testing.T) *KB {
	t.Helper()
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "_index.yaml")
	if err := os.WriteFile(manifestPath, []byte(testManifest), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(dir, "test.db")
	kb, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	if err := kb.Bootstrap(manifestPath); err != nil {
		kb.Close()
		t.Fatalf("Bootstrap: %v", err)
	}

	return kb
}
