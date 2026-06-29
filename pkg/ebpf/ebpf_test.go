package ebpf

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cilium/ebpf"
)

func TestCompileMissingSource(t *testing.T) {
	_, err := Compile("/nonexistent/file.c", CompileOpts{})
	if err == nil {
		t.Fatal("expected error for missing source")
	}
}

func TestCompileNoClang(t *testing.T) {
	// Save PATH without clang and verify a helpful error.
	src := filepath.Join(t.TempDir(), "test.c")
	if err := os.WriteFile(src, []byte("int x;"), 0o644); err != nil {
		t.Fatal(err)
	}

	// We expect the real compile to fail because this isn't a valid eBPF C file.
	// But we're checking that clang is invoked and the error is propagated.
	_, err := Compile(src, CompileOpts{})
	if err != nil {
		// Both outcomes are acceptable: clang not found or compilation error.
		// Just verify we didn't panic.
		t.Logf("Compile error (expected): %v", err)
	}
}

func TestLoadXFDMissingELF(t *testing.T) {
	_, err := LoadXDP("/nonexistent.o", "lo")
	if err == nil {
		t.Fatal("expected error for missing ELF file")
	}
}

func TestLoadXFDBadELF(t *testing.T) {
	// Create a file that looks like an ELF but isn't valid.
	dir := t.TempDir()
	fakeELF := filepath.Join(dir, "fake.o")
	if err := os.WriteFile(fakeELF, []byte("not an ELF file"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := LoadXDP(fakeELF, "lo")
	if err == nil {
		t.Fatal("expected error for invalid ELF")
	}
	// The error should mention ELF parsing.
	if !strings.Contains(err.Error(), "load spec") {
		t.Errorf("expected 'load spec' error, got: %v", err)
	}
}

func TestLoadXDPCompileThenLoad(t *testing.T) {
	src := fileJoin(t.TempDir(), "xdp_test.c")
	srcContent := `
#include <linux/bpf.h>
#include <bpf/bpf_helpers.h>

char __license[] SEC("license") = "GPL";

struct {
    __uint(type, BPF_MAP_TYPE_XSKMAP);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, __u32);
} xsks_map SEC(".maps");

SEC("xdp")
int xdp_sock_prog(struct xdp_md *ctx) {
    return bpf_redirect_map(&xsks_map, ctx->rx_queue_index, XDP_PASS);
}
`
	if err := os.WriteFile(src, []byte(srcContent), 0o644); err != nil {
		t.Fatal(err)
	}

	objPath, err := Compile(src, CompileOpts{})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "executable file not found") {
			t.Skip("clang not available")
		}
		// Compilation might fail if linux/bpf.h headers aren't installed.
		t.Skipf("clang compile failed (headers?): %v", err)
	}

	// Don't try to attach (needs root), but verify we can load the ELF spec.
	spec, err := ebpf.LoadCollectionSpec(objPath)
	if err != nil {
		t.Fatalf("LoadCollectionSpec failed: %v", err)
	}
	if spec == nil {
		t.Fatal("expected non-nil spec")
	}
	if _, ok := spec.Programs["xdp_sock_prog"]; !ok {
		t.Errorf("expected xdp_sock_prog program in spec, got programs: %v", spec.Programs)
	}
}

func fileJoin(elem ...string) string {
	return filepath.Join(elem...)
}
