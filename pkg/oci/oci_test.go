package oci

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

// hasRunc checks whether the runc binary is available in PATH.
func hasRunc() bool {
	_, err := exec.LookPath("runc")
	return err == nil
}

// TestCreateBundle generates a valid OCI config.json with proper cgroup limits,
// namespace config, and capabilities.
func TestCreateBundle(t *testing.T) {
	// Create a temporary rootfs directory.
	rootFS := t.TempDir()
	// Parent of rootFS is the bundle dir.
	bundleDir := filepath.Dir(rootFS)

	cfg := BundleConfig{
		CPUMillicores: 500,  // half a core
		MemoryBytes:   64 * 1024 * 1024, // 64 MB
		EnableBPF:     true,
	}

	bundle, err := CreateBundle(rootFS, cfg)
	if err != nil {
		t.Fatalf("CreateBundle failed: %v", err)
	}

	if bundle == nil {
		t.Fatal("bundle is nil")
	}

	if bundle.RootFS != rootFS {
		t.Errorf("RootFS = %q, want %q", bundle.RootFS, rootFS)
	}

	// Verify config.json was written.
	configPath := filepath.Join(bundleDir, "config.json")
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		t.Fatalf("config.json not written to %s", configPath)
	}

	// Read and parse the config.json back into a Spec.
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}

	var parsed specs.Spec
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("parse config.json: %v", err)
	}

	// Verify cgroup limits.
	if parsed.Linux == nil || parsed.Linux.Resources == nil {
		t.Fatal("Linux.Resources is nil")
	}

	if parsed.Linux.Resources.CPU == nil {
		t.Fatal("Linux.Resources.CPU is nil")
	}
	if parsed.Linux.Resources.CPU.Quota == nil {
		t.Fatal("CPU.Quota is nil")
	}
	expectedQuota := int64(50000) // (500 * 100000) / 1000
	if *parsed.Linux.Resources.CPU.Quota != expectedQuota {
		t.Errorf("CPU quota = %d, want %d", *parsed.Linux.Resources.CPU.Quota, expectedQuota)
	}

	if parsed.Linux.Resources.Memory == nil {
		t.Fatal("Linux.Resources.Memory is nil")
	}
	if parsed.Linux.Resources.Memory.Limit == nil {
		t.Fatal("Memory.Limit is nil")
	}
	if *parsed.Linux.Resources.Memory.Limit != 64*1024*1024 {
		t.Errorf("Memory limit = %d, want %d", *parsed.Linux.Resources.Memory.Limit, 64*1024*1024)
	}

	// Verify namespace config.
	nsCount := len(parsed.Linux.Namespaces)
	if nsCount != 6 {
		t.Errorf("got %d namespaces, want 6", nsCount)
	}
	hasUserNS := false
	for _, ns := range parsed.Linux.Namespaces {
		if ns.Type == specs.UserNamespace {
			hasUserNS = true
			break
		}
	}
	if !hasUserNS {
		t.Error("expected UserNamespace in namespace list")
	}

	nsTypes := make(map[specs.LinuxNamespaceType]bool)
	for _, ns := range parsed.Linux.Namespaces {
		nsTypes[ns.Type] = true
	}
	for _, nsType := range []specs.LinuxNamespaceType{
		specs.PIDNamespace,
		specs.NetworkNamespace,
		specs.MountNamespace,
		specs.UTSNamespace,
		specs.IPCNamespace,
		specs.UserNamespace,
	} {
		if !nsTypes[nsType] {
			t.Errorf("missing namespace %s", nsType)
		}
	}

	// Verify root path.
	if parsed.Root == nil {
		t.Fatal("Root is nil")
	}
	if parsed.Root.Path != rootFS {
		t.Errorf("Root.Path = %q, want %q", parsed.Root.Path, rootFS)
	}

	// Verify capabilities with EnableBPF=true.
	if parsed.Process == nil {
		t.Fatal("Process is nil")
	}
	if parsed.Process.Capabilities == nil {
		t.Fatal("Capabilities is nil")
	}

	capBounding := parsed.Process.Capabilities.Bounding
	if !contains(capBounding, "CAP_BPF") {
		t.Errorf("Bounding capabilities missing CAP_BPF, got %v", capBounding)
	}
	if !contains(capBounding, "CAP_NET_ADMIN") {
		t.Errorf("Bounding capabilities missing CAP_NET_ADMIN, got %v", capBounding)
	}

	capEffective := parsed.Process.Capabilities.Effective
	if !contains(capEffective, "CAP_BPF") {
		t.Errorf("Effective capabilities missing CAP_BPF, got %v", capEffective)
	}
	if !contains(capEffective, "CAP_NET_ADMIN") {
		t.Errorf("Effective capabilities missing CAP_NET_ADMIN, got %v", capEffective)
	}
}

// TestCreateBundleWithoutBPF verifies the default capabilities when BPF is disabled.
func TestCreateBundleWithoutBPF(t *testing.T) {
	rootFS := t.TempDir()

	cfg := BundleConfig{
		CPUMillicores: 250,
		MemoryBytes:   32 * 1024 * 1024,
		EnableBPF:     false,
	}

	bundle, err := CreateBundle(rootFS, cfg)
	if err != nil {
		t.Fatalf("CreateBundle failed: %v", err)
	}

	if bundle == nil {
		t.Fatal("bundle is nil")
	}

	capabilities := bundle.Config.Process.Capabilities
	if capabilities == nil {
		t.Fatal("Capabilities is nil")
	}

	if contains(capabilities.Bounding, "CAP_BPF") {
		t.Error("Bounding capabilities should not contain CAP_BPF when EnableBPF is false")
	}
	if contains(capabilities.Bounding, "CAP_NET_ADMIN") {
		t.Error("Bounding capabilities should not contain CAP_NET_ADMIN when EnableBPF is false")
	}
}

// TestCreateBundleEmptyRootFS verifies that an empty rootFS returns an error.
func TestCreateBundleEmptyRootFS(t *testing.T) {
	_, err := CreateBundle("", BundleConfig{})
	if err == nil {
		t.Fatal("expected error for empty rootFS")
	}
}

// TestCreateBundleMissingRootFS verifies that a non-existent rootFS returns an error.
func TestCreateBundleMissingRootFS(t *testing.T) {
	_, err := CreateBundle("/nonexistent/path", BundleConfig{})
	if err == nil {
		t.Fatal("expected error for missing rootFS")
	}
}

// TestCreateBundleFileAsRootFS verifies that a file (not directory) as rootFS returns an error.
func TestCreateBundleFileAsRootFS(t *testing.T) {
	tmpFile := filepath.Join(t.TempDir(), "notadir")
	if err := os.WriteFile(tmpFile, []byte("hi"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := CreateBundle(tmpFile, BundleConfig{})
	if err == nil {
		t.Fatal("expected error for file as rootFS")
	}
}

// TestRuntimeNotInstalled verifies that lifecycle methods return a clear error
// when runc is not in PATH.
func TestRuntimeNotInstalled(t *testing.T) {
	if hasRunc() {
		t.Skip("runc is installed; cannot test missing-runc path")
	}
	rt := New()
	if rt == nil {
		t.Fatal("New() returned nil")
	}
	ctx := context.Background()

	err := rt.Create(ctx, "test", &Bundle{RootFS: "/tmp"})
	if err == nil || err.Error() != "runc not found in PATH" {
		t.Fatalf("expected 'runc not found in PATH', got: %v", err)
	}

	err = rt.Start(ctx, "test")
	if err == nil || err.Error() != "runc not found in PATH" {
		t.Fatalf("expected 'runc not found in PATH', got: %v", err)
	}

	err = rt.Stop(ctx, "test")
	if err == nil || err.Error() != "runc not found in PATH" {
		t.Fatalf("expected 'runc not found in PATH', got: %v", err)
	}

	err = rt.Delete(ctx, "test")
	if err == nil || err.Error() != "runc not found in PATH" {
		t.Fatalf("expected 'runc not found in PATH', got: %v", err)
	}

	_, err = rt.State(ctx, "test")
	if err == nil || err.Error() != "runc not found in PATH" {
		t.Fatalf("expected 'runc not found in PATH', got: %v", err)
	}
}

// TestRuntimeEmptyID verifies that empty container IDs are rejected.
func TestRuntimeEmptyID(t *testing.T) {
	rt := New()
	ctx := context.Background()

	err := rt.Create(ctx, "", &Bundle{RootFS: "/tmp"})
	if err == nil {
		t.Fatal("expected error for empty ID")
	}

	err = rt.Start(ctx, "")
	if err == nil {
		t.Fatal("expected error for empty ID")
	}

	err = rt.Stop(ctx, "")
	if err == nil {
		t.Fatal("expected error for empty ID")
	}

	err = rt.Delete(ctx, "")
	if err == nil {
		t.Fatal("expected error for empty ID")
	}

	_, err = rt.State(ctx, "")
	if err == nil {
		t.Fatal("expected error for empty ID")
	}
}

// TestRuntimeNilBundle verifies that a nil bundle is rejected in Create.
func TestRuntimeNilBundle(t *testing.T) {
	rt := New()
	err := rt.Create(context.Background(), "test", nil)
	if err == nil {
		t.Fatal("expected error for nil bundle")
	}
}

// TestPull creates a valid rootfs directory with the expected structure.
func TestPull(t *testing.T) {
	dest := t.TempDir()

	ctx := context.Background()
	if err := Pull(ctx, "busybox:latest", dest); err != nil {
		t.Fatalf("Pull failed: %v", err)
	}

	// Verify basic directory structure exists.
	expectedDirs := []string{"bin", "etc", "proc", "dev", "tmp", "sys", "usr/local/bin"}
	for _, d := range expectedDirs {
		path := filepath.Join(dest, d)
		fi, err := os.Stat(path)
		if err != nil {
			t.Errorf("stat %s: %v", path, err)
			continue
		}
		if !fi.IsDir() {
			t.Errorf("%s is not a directory", path)
		}
	}

	// Verify resolv.conf.
	resolvPath := filepath.Join(dest, "etc", "resolv.conf")
	if _, err := os.Stat(resolvPath); os.IsNotExist(err) {
		t.Error("resolv.conf not found")
	}

	// Verify echo_server exists.
	echoPath := filepath.Join(dest, "bin", "echo_server")
	fi, err := os.Stat(echoPath)
	if err != nil {
		t.Fatalf("echo_server stat: %v", err)
	}
	// Check it's executable.
	if fi.Mode()&0111 == 0 {
		t.Error("echo_server is not executable")
	}

	// Verify hosts file.
	hostsPath := filepath.Join(dest, "etc", "hosts")
	if _, err := os.Stat(hostsPath); os.IsNotExist(err) {
		t.Error("hosts file not found")
	}
}

// TestPullEmptyRef verifies that empty image ref returns an error.
func TestPullEmptyRef(t *testing.T) {
	err := Pull(context.Background(), "", t.TempDir())
	if err == nil {
		t.Fatal("expected error for empty imageRef")
	}
}

// TestPullEmptyDest verifies that empty destination returns an error.
func TestPullEmptyDest(t *testing.T) {
	err := Pull(context.Background(), "busybox:latest", "")
	if err == nil {
		t.Fatal("expected error for empty dest")
	}
}

// TestConfigJSONRoundtrip verifies that the generated config.json can be
// parsed back into an oci.Spec struct.
func TestConfigJSONRoundtrip(t *testing.T) {
	rootFS := t.TempDir()

	cfg := BundleConfig{
		CPUMillicores: 1000,
		MemoryBytes:   128 * 1024 * 1024,
		EnableBPF:     true,
	}

	bundle, err := CreateBundle(rootFS, cfg)
	if err != nil {
		t.Fatalf("CreateBundle failed: %v", err)
	}

	// Read config.json from disk.
	bundleDir := filepath.Dir(rootFS)
	data, err := os.ReadFile(filepath.Join(bundleDir, "config.json"))
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}

	// Parse as oci.Spec.
	var spec specs.Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatalf("unmarshal spec: %v", err)
	}

	// Verify key fields survive the round-trip.
	if spec.Version == "" {
		t.Error("Version is empty")
	}
	if spec.Root == nil {
		t.Fatal("Root is nil after roundtrip")
	}
	if spec.Root.Path != rootFS {
		t.Errorf("Root.Path = %q, want %q", spec.Root.Path, rootFS)
	}
	if spec.Process == nil {
		t.Fatal("Process is nil after roundtrip")
	}
	if len(spec.Process.Args) == 0 {
		t.Error("Process.Args is empty")
	}
	if spec.Hostname != "omninode" {
		t.Errorf("Hostname = %q, want %q", spec.Hostname, "omninode")
	}

	// Compare against the in-memory bundle config.
	if bundle.Config.Version != spec.Version {
		t.Errorf("Version mismatch: bundle=%q parsed=%q", bundle.Config.Version, spec.Version)
	}
}

// TestCreateBundleZeroResources verifies that zero resource limits produce
// nil fields (no quota/limit set).
func TestCreateBundleZeroResources(t *testing.T) {
	rootFS := t.TempDir()

	cfg := BundleConfig{
		CPUMillicores: 0,
		MemoryBytes:   0,
		EnableBPF:     false,
	}

	bundle, err := CreateBundle(rootFS, cfg)
	if err != nil {
		t.Fatalf("CreateBundle failed: %v", err)
	}

	// With zero values, CPU.Quota and Memory.Limit should be nil (not set).
	if bundle.Config.Linux.Resources.CPU.Quota != nil {
		t.Errorf("CPU.Quota should be nil when CPUMillicores=0, got %d", *bundle.Config.Linux.Resources.CPU.Quota)
	}
	if bundle.Config.Linux.Resources.Memory.Limit != nil {
		t.Errorf("Memory.Limit should be nil when MemoryBytes=0, got %d", *bundle.Config.Linux.Resources.Memory.Limit)
	}
}

// contains checks if a string slice contains a given value.
func contains(slice []string, val string) bool {
	for _, s := range slice {
		if s == val {
			return true
		}
	}
	return false
}
