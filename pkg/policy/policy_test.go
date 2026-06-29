package policy

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/khalid/omninode/pkg/workload"
)

func TestNew_NonExistentDir(t *testing.T) {
	_, err := New("/tmp/does-not-exist-12345")
	if err == nil {
		t.Fatal("expected error for non-existent directory")
	}
}

func TestNew_EmptyDir(t *testing.T) {
	dir := t.TempDir()
	_, err := New(dir)
	if err == nil {
		t.Fatal("expected error for empty directory")
	}
}

func TestNew_NoRegoFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "not_rego.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	_, err := New(dir)
	if err == nil {
		t.Fatal("expected error for directory with no .rego files")
	}
}

func TestNew_FileNotDir(t *testing.T) {
	f, err := os.CreateTemp("", "notadir")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())
	f.Close()

	_, err = New(f.Name())
	if err == nil {
		t.Fatal("expected error when a file is passed as policy directory")
	}
}

func TestEvaluate_Allow(t *testing.T) {
	dir := t.TempDir()
	policy := `package omninode.mutation

default allow = false
default deny = false

allow {
    input.workload.labels["runtime"] == "go-grpc"
    input.action == "apply-xdp-bypass"
}
`
	if err := os.WriteFile(filepath.Join(dir, "policy.rego"), []byte(policy), 0644); err != nil {
		t.Fatal(err)
	}

	engine, err := New(dir)
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	w := workload.New("wl-1", "img:latest", map[string]string{"runtime": "go-grpc"}, 100, 1024)
	allowed, reason, err := engine.Evaluate(*w, "apply-xdp-bypass")
	if err != nil {
		t.Fatalf("Evaluate() failed: %v", err)
	}
	if !allowed {
		t.Fatalf("expected allowed=true, got allowed=%v reason=%q", allowed, reason)
	}
}

func TestEvaluate_DenyByDefault(t *testing.T) {
	dir := t.TempDir()
	policy := `package omninode.mutation

default allow = false
default deny = false

allow {
    input.workload.labels["runtime"] == "go-grpc"
    input.action == "apply-xdp-bypass"
}
`
	if err := os.WriteFile(filepath.Join(dir, "policy.rego"), []byte(policy), 0644); err != nil {
		t.Fatal(err)
	}

	engine, err := New(dir)
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	w := workload.New("wl-2", "img:latest", map[string]string{"runtime": "python"}, 100, 1024)
	allowed, _, err := engine.Evaluate(*w, "apply-xdp-bypass")
	if err != nil {
		t.Fatalf("Evaluate() failed: %v", err)
	}
	if allowed {
		t.Fatal("expected allowed=false for non-matching workload")
	}
}

func TestEvaluate_MultipleRegoFiles(t *testing.T) {
	dir := t.TempDir()
	policy1 := `package omninode.mutation

default allow = false
default deny = false
`
	policy2 := `package omninode.mutation

allow {
    input.workload.labels["runtime"] == "rust"
    input.action == "apply-xdp-bypass"
}
`
	if err := os.WriteFile(filepath.Join(dir, "base.rego"), []byte(policy1), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "overrides.rego"), []byte(policy2), 0644); err != nil {
		t.Fatal(err)
	}

	engine, err := New(dir)
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	w := workload.New("wl-3", "img:latest", map[string]string{"runtime": "rust"}, 100, 1024)
	allowed, reason, err := engine.Evaluate(*w, "apply-xdp-bypass")
	if err != nil {
		t.Fatalf("Evaluate() failed: %v", err)
	}
	if !allowed {
		t.Fatalf("expected allowed=true for rust workload, got reason=%q", reason)
	}
}

func TestEvaluate_DenyRule(t *testing.T) {
	dir := t.TempDir()
	policy := `package omninode.mutation

default allow = false
default deny = false

allow { true }

deny {
    input.workload.labels["env"] == "production"
}
`
	if err := os.WriteFile(filepath.Join(dir, "policy.rego"), []byte(policy), 0644); err != nil {
		t.Fatal(err)
	}

	engine, err := New(dir)
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	w := workload.New("wl-4", "img:latest", map[string]string{"env": "production"}, 100, 1024)
	allowed, reason, err := engine.Evaluate(*w, "some-action")
	if err != nil {
		t.Fatalf("Evaluate() failed: %v", err)
	}
	if allowed {
		t.Fatalf("expected allowed=false when deny rule matches, got reason=%q", reason)
	}
}

func TestEvaluate_UninitializedEngine(t *testing.T) {
	var e *Engine
	_, _, err := e.Evaluate(workload.Workload{}, "test")
	if err == nil {
		t.Fatal("expected error for nil engine")
	}
}

func TestNew_InvalidRego(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.rego"), []byte("this is not rego {{"), 0644); err != nil {
		t.Fatal(err)
	}
	_, err := New(dir)
	if err == nil {
		t.Fatal("expected error for invalid rego")
	}
}
