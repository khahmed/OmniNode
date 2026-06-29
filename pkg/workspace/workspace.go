// Package workspace provides the Code Generation & Evolution Workspace —
// an isolated scratchpad directory with local Git tracking where the
// harness compiles eBPF programs and commits generated code.
package workspace

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Workspace is an isolated scratchpad directory with local Git tracking.
type Workspace struct {
	Root string // path to workspace root
}

// CommitEntry represents a single commit in the workspace's Git log.
type CommitEntry struct {
	Hash    string
	Message string
}

// New creates a new Workspace rooted at the given path.
func New(root string) (*Workspace, error) {
	if root == "" {
		return nil, fmt.Errorf("workspace root cannot be empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolving workspace root: %w", err)
	}
	return &Workspace{Root: abs}, nil
}

// Init creates the workspace directory and initialises a Git repository
// with an initial empty commit.
func (w *Workspace) Init() error {
	if err := os.MkdirAll(w.Root, 0o755); err != nil {
		return fmt.Errorf("creating workspace directory: %w", err)
	}

	cmd := exec.Command("git", "init")
	cmd.Dir = w.Root
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git init: %w\n%s", err, out)
	}

	// Configure local identity so commits work in any environment.
	for _, kv := range []struct{ k, v string }{
		{"user.name", "OmniNode Workspace"},
		{"user.email", "workspace@omninode.local"},
	} {
		cfg := exec.Command("git", "config", kv.k, kv.v)
		cfg.Dir = w.Root
		if out, err := cfg.CombinedOutput(); err != nil {
			return fmt.Errorf("git config %s: %w\n%s", kv.k, err, out)
		}
	}

	cmd = exec.Command("git", "commit", "--allow-empty", "-m", "init")
	cmd.Dir = w.Root
	out, err = cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git commit (init): %w\n%s", err, out)
	}

	return nil
}

// CopyRunbookAssets copies files from srcDir into a session subdirectory
// named <workloadID>-<timestamp> under the workspace root.
// It returns the path to the created session directory.
func (w *Workspace) CopyRunbookAssets(srcDir string, workloadID string) (string, error) {
	if workloadID == "" {
		return "", fmt.Errorf("workloadID cannot be empty")
	}

	sessionDir := filepath.Join(w.Root, fmt.Sprintf("%s-%d", workloadID, time.Now().UnixNano()))

	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return "", fmt.Errorf("creating session directory: %w", err)
	}

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return "", fmt.Errorf("reading source directory %s: %w", srcDir, err)
	}

	for _, entry := range entries {
		srcPath := filepath.Join(srcDir, entry.Name())
		dstPath := filepath.Join(sessionDir, entry.Name())

		// Only copy regular files; skip subdirectories for simplicity.
		if entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(srcPath)
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", srcPath, err)
		}
		if err := os.WriteFile(dstPath, data, 0o644); err != nil {
			return "", fmt.Errorf("writing %s: %w", dstPath, err)
		}
	}

	return sessionDir, nil
}

// CompileEBPF compiles a C source file to a BPF ELF object file using clang.
// The output is written alongside the source with a .o extension.
// Returns the path to the compiled object file.
func (w *Workspace) CompileEBPF(src string) (string, error) {
	if _, err := exec.LookPath("clang"); err != nil {
		return "", fmt.Errorf("clang not found: install clang (e.g. apt install clang) to compile eBPF programs: %w", err)
	}

	srcAbs := src
	if !filepath.IsAbs(src) {
		srcAbs = filepath.Join(w.Root, src)
	}

	// Only allow files inside the workspace.
	rel, err := filepath.Rel(w.Root, srcAbs)
	if err != nil || rel == "" || rel[0] == '.' {
		return "", fmt.Errorf("source file must be inside the workspace: %s", src)
	}

	out := srcAbs + ".o"
	cmd := exec.Command("clang", "-O2", "-target", "bpf", "-c", srcAbs, "-o", out)
	cmd.Dir = w.Root
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("clang compilation failed: %w\n%s", err, output)
	}

	return out, nil
}

// Commit stages all changes and creates a commit with the given message.
func (w *Workspace) Commit(msg string) error {
	cmd := exec.Command("git", "add", "-A")
	cmd.Dir = w.Root
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git add: %w\n%s", err, out)
	}

	cmd = exec.Command("git", "commit", "-m", msg)
	cmd.Dir = w.Root
	out, err = cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git commit: %w\n%s", err, out)
	}

	return nil
}

// Log returns the commit history as a slice of CommitEntry values.
func (w *Workspace) Log() ([]CommitEntry, error) {
	cmd := exec.Command("git", "log", "--oneline", "--no-color")
	cmd.Dir = w.Root
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git log: %w\n%s", err, out)
	}

	lines := splitLines(string(out))
	entries := make([]CommitEntry, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		// --oneline format: "<hash> <message>"
		// Hash is the first 7+ characters up to the first space.
		spaceIdx := indexOf(line, ' ')
		if spaceIdx < 0 {
			continue
		}
		entries = append(entries, CommitEntry{
			Hash:    line[:spaceIdx],
			Message: line[spaceIdx+1:],
		})
	}

	return entries, nil
}

func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

func indexOf(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}
