package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNew_EmptyRoot(t *testing.T) {
	_, err := New("")
	if err == nil {
		t.Fatal("expected error for empty root")
	}
}

func TestInit_CreatesGitRepo(t *testing.T) {
	root := t.TempDir()
	w, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	if err := w.Init(); err != nil {
		t.Fatal(err)
	}

	gitDir := filepath.Join(root, ".git")
	if _, err := os.Stat(gitDir); os.IsNotExist(err) {
		t.Fatalf(".git directory not found at %s", gitDir)
	}
}

func TestInit_Idempotent(t *testing.T) {
	root := t.TempDir()
	w, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	if err := w.Init(); err != nil {
		t.Fatal(err)
	}

	// git init is idempotent — second call should succeed.
	if err := w.Init(); err != nil {
		t.Fatalf("second init should be idempotent: %v", err)
	}
}

func TestCommitAndLog(t *testing.T) {
	root := t.TempDir()
	w, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Init(); err != nil {
		t.Fatal(err)
	}

	// Create a file so we have something to commit.
	if err := os.WriteFile(filepath.Join(root, "test.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit("first real change"); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "test2.txt"), []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit("second real change"); err != nil {
		t.Fatal(err)
	}

	entries, err := w.Log()
	if err != nil {
		t.Fatal(err)
	}

	// git log returns in reverse chronological order (most recent first).
	if len(entries) < 3 {
		t.Fatalf("expected at least 3 commits, got %d", len(entries))
	}

	// Most recent first: "second real change", "first real change", "init"
	if entries[0].Message != "second real change" {
		t.Errorf("first (most recent) entry message = %q, want %q", entries[0].Message, "second real change")
	}
	if entries[0].Hash == "" {
		t.Error("first entry hash is empty")
	}

	if entries[2].Message != "init" {
		t.Errorf("last (oldest) entry message = %q, want %q", entries[2].Message, "init")
	}
}

func TestLog_EmptyRepo(t *testing.T) {
	root := t.TempDir()
	w, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Init(); err != nil {
		t.Fatal(err)
	}

	entries, err := w.Log()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 commit (init), got %d", len(entries))
	}
	if entries[0].Message != "init" {
		t.Errorf("message = %q, want %q", entries[0].Message, "init")
	}
}

func TestLog_NotInitialised(t *testing.T) {
	root := t.TempDir()
	w, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	_, err = w.Log()
	if err == nil {
		t.Fatal("expected error when not a git repo")
	}
}

func TestCopyRunbookAssets(t *testing.T) {
	root := t.TempDir()
	w, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	// Create a source directory with test files.
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "runbook.md"), []byte("# Test Runbook"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "config.yaml"), []byte("key: value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Also create a subdirectory that should be skipped.
	if err := os.MkdirAll(filepath.Join(srcDir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	sessionDir, err := w.CopyRunbookAssets(srcDir, "test-workload")
	if err != nil {
		t.Fatal(err)
	}

	// Verify the session directory was created inside the workspace.
	if filepath.Dir(sessionDir) != root {
		t.Errorf("session dir %s not under workspace root %s", sessionDir, root)
	}

	// Verify files were copied.
	data, err := os.ReadFile(filepath.Join(sessionDir, "runbook.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "# Test Runbook" {
		t.Errorf("runbook.md content = %q, want %q", string(data), "# Test Runbook")
	}

	data, err = os.ReadFile(filepath.Join(sessionDir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "key: value\n" {
		t.Errorf("config.yaml content = %q, want %q", string(data), "key: value\n")
	}

	// Verify subdirectory was NOT copied.
	if _, err := os.Stat(filepath.Join(sessionDir, "subdir")); !os.IsNotExist(err) {
		t.Error("subdirectory should not have been copied")
	}
}

func TestCopyRunbookAssets_EmptyWorkloadID(t *testing.T) {
	root := t.TempDir()
	w, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	_, err = w.CopyRunbookAssets(t.TempDir(), "")
	if err == nil {
		t.Fatal("expected error for empty workloadID")
	}
}

func TestCopyRunbookAssets_SrcDirNotExist(t *testing.T) {
	root := t.TempDir()
	w, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	_, err = w.CopyRunbookAssets("/nonexistent/path", "wl-1")
	if err == nil {
		t.Fatal("expected error for nonexistent source directory")
	}
}

func TestCompileEBPF_NoClang(t *testing.T) {
	root := t.TempDir()
	w, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	// CompileEBPF should fail gracefully when clang is not available.
	_, err = w.CompileEBPF(filepath.Join(root, "test.c"))
	if err == nil {
		// If clang happens to be installed, skip the assertion.
		t.Skip("clang is installed; cannot test missing-clang path")
	}
}

func TestCompileEBPF_OutsideWorkspace(t *testing.T) {
	root := t.TempDir()
	w, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	_, err = w.CompileEBPF("/tmp/somefile.c")
	if err == nil {
		t.Fatal("expected error for file outside workspace")
	}
}
