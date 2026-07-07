package oci

import (
	"archive/tar"
	"bytes"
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

// testImageInfo creates a minimal ImageInfo for tests with the given rootFS.
// Options override specific fields.
func testImageInfo(rootFS string, opts ...func(*ImageInfo)) *ImageInfo {
	info := &ImageInfo{
		RootFS:     rootFS,
		Entrypoint: []string{"/bin/echo_server", "-bench"},
		Env:        []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"},
		WorkingDir: "/",
		Digest:     "sha256:0000000000000000000000000000000000000000000000000000000000000000",
	}
	for _, o := range opts {
		o(info)
	}
	return info
}

func withEntrypoint(args ...string) func(*ImageInfo) {
	return func(i *ImageInfo) { i.Entrypoint = args }
}

func withEnv(env ...string) func(*ImageInfo) {
	return func(i *ImageInfo) { i.Env = env }
}

func withWorkingDir(dir string) func(*ImageInfo) {
	return func(i *ImageInfo) { i.WorkingDir = dir }
}

func withUser(user string) func(*ImageInfo) {
	return func(i *ImageInfo) { i.User = user }
}

// TestCreateBundle generates a valid OCI config.json with proper cgroup limits,
// namespace config, and capabilities.
func TestCreateBundle(t *testing.T) {
	// Create a temporary rootfs directory.
	rootFS := t.TempDir()
	bundleDir := filepath.Dir(rootFS)

	cfg := BundleConfig{
		CPUMillicores: 500,                // half a core
		MemoryBytes:   64 * 1024 * 1024,   // 64 MB
		EnableBPF:     true,
		UserNamespace: true,
	}

	imgInfo := testImageInfo(rootFS)
	bundle, err := CreateBundle(imgInfo, cfg)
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

	// Verify namespace config — with UserNamespace=true we expect all 6 namespaces.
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

	// Verify entrypoint propagation from ImageInfo.
	if len(parsed.Process.Args) == 0 {
		t.Fatal("Process.Args is empty")
	}
	if parsed.Process.Args[0] != "/bin/echo_server" {
		t.Errorf("Args[0] = %q, want %q", parsed.Process.Args[0], "/bin/echo_server")
	}
}

// TestCreateBundleWithoutBPF verifies the default capabilities when BPF is disabled.
func TestCreateBundleWithoutBPF(t *testing.T) {
	rootFS := t.TempDir()

	cfg := BundleConfig{
		CPUMillicores: 250,
		MemoryBytes:   32 * 1024 * 1024,
		EnableBPF:     false,
		UserNamespace: true,
	}

	imgInfo := testImageInfo(rootFS)
	bundle, err := CreateBundle(imgInfo, cfg)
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

// TestCreateBundleNilImageInfo verifies that a nil ImageInfo returns an error.
func TestCreateBundleNilImageInfo(t *testing.T) {
	_, err := CreateBundle(nil, BundleConfig{})
	if err == nil {
		t.Fatal("expected error for nil ImageInfo")
	}
}

// TestCreateBundleEmptyRootFS verifies that an empty ImageInfo RootFS returns an error.
func TestCreateBundleEmptyRootFS(t *testing.T) {
	imgInfo := testImageInfo("")
	_, err := CreateBundle(imgInfo, BundleConfig{})
	if err == nil {
		t.Fatal("expected error for empty RootFS")
	}
}

// TestCreateBundleMissingRootFS verifies that a non-existent rootFS returns an error.
func TestCreateBundleMissingRootFS(t *testing.T) {
	imgInfo := testImageInfo("/nonexistent/path")
	_, err := CreateBundle(imgInfo, BundleConfig{})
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

	imgInfo := testImageInfo(tmpFile)
	_, err := CreateBundle(imgInfo, BundleConfig{})
	if err == nil {
		t.Fatal("expected error for file as rootFS")
	}
}

// TestCreateBundleWithImageInfo verifies that ImageInfo fields propagate to the OCI spec.
func TestCreateBundleWithImageInfo(t *testing.T) {
	rootFS := t.TempDir()

	imgInfo := testImageInfo(rootFS,
		withEntrypoint("/docker-entrypoint.sh", "nginx"),
		withEnv("NGINX_VERSION=1.25.0", "FOO=bar"),
		withWorkingDir("/usr/share/nginx"),
		withUser("101:101"),
	)

	bundle, err := CreateBundle(imgInfo, BundleConfig{UserNamespace: false})
	if err != nil {
		t.Fatalf("CreateBundle failed: %v", err)
	}

	proc := bundle.Config.Process
	if proc == nil {
		t.Fatal("Process is nil")
	}

	// Check entrypoint.
	if len(proc.Args) != 2 || proc.Args[0] != "/docker-entrypoint.sh" || proc.Args[1] != "nginx" {
		t.Errorf("Args = %v, want [%q %q]", proc.Args, "/docker-entrypoint.sh", "nginx")
	}

	// Check env.
	if !contains(proc.Env, "NGINX_VERSION=1.25.0") {
		t.Errorf("Env missing NGINX_VERSION, got %v", proc.Env)
	}
	if !contains(proc.Env, "FOO=bar") {
		t.Errorf("Env missing FOO=bar, got %v", proc.Env)
	}

	// Check working dir.
	if proc.Cwd != "/usr/share/nginx" {
		t.Errorf("Cwd = %q, want %q", proc.Cwd, "/usr/share/nginx")
	}

	// Check user.
	if proc.User.UID != 101 {
		t.Errorf("User.UID = %d, want %d", proc.User.UID, 101)
	}
	if proc.User.GID != 101 {
		t.Errorf("User.GID = %d, want %d", proc.User.GID, 101)
	}
}

// TestCreateBundleUserNamespaceFalse verifies that UserNamespace=false omits
// the User namespace and UID/GID mappings.
func TestCreateBundleUserNamespaceFalse(t *testing.T) {
	rootFS := t.TempDir()

	imgInfo := testImageInfo(rootFS)
	bundle, err := CreateBundle(imgInfo, BundleConfig{UserNamespace: false})
	if err != nil {
		t.Fatalf("CreateBundle failed: %v", err)
	}

	linux := bundle.Config.Linux
	if linux == nil {
		t.Fatal("Linux is nil")
	}

	// Should NOT have User namespace.
	for _, ns := range linux.Namespaces {
		if ns.Type == specs.UserNamespace {
			t.Error("UserNamespace should not be present when UserNamespace=false")
		}
	}

	// Should NOT have UID/GID mappings.
	if len(linux.UIDMappings) > 0 {
		t.Errorf("UIDMappings should be empty, got %v", linux.UIDMappings)
	}
	if len(linux.GIDMappings) > 0 {
		t.Errorf("GIDMappings should be empty, got %v", linux.GIDMappings)
	}

	// Should have exactly 5 namespaces (PID, Network, Mount, UTS, IPC).
	if len(linux.Namespaces) != 5 {
		t.Errorf("expected 5 namespaces, got %d", len(linux.Namespaces))
	}
}

// TestCreateBundleUserNamespaceTrue verifies that UserNamespace=true includes
// the User namespace and UID/GID mappings.
func TestCreateBundleUserNamespaceTrue(t *testing.T) {
	rootFS := t.TempDir()

	imgInfo := testImageInfo(rootFS)
	bundle, err := CreateBundle(imgInfo, BundleConfig{UserNamespace: true})
	if err != nil {
		t.Fatalf("CreateBundle failed: %v", err)
	}

	linux := bundle.Config.Linux
	if linux == nil {
		t.Fatal("Linux is nil")
	}

	hasUserNS := false
	for _, ns := range linux.Namespaces {
		if ns.Type == specs.UserNamespace {
			hasUserNS = true
			break
		}
	}
	if !hasUserNS {
		t.Error("UserNamespace should be present when UserNamespace=true")
	}

	// Should have UID/GID mappings (host root 0 → container root 0).
	if len(linux.UIDMappings) != 1 {
		t.Errorf("expected 1 UIDMapping, got %d", len(linux.UIDMappings))
	} else {
		m := linux.UIDMappings[0]
		if m.ContainerID != 0 || m.HostID != 0 || m.Size != 1 {
			t.Errorf("UIDMapping = %+v, expected {ContainerID:0 HostID:0 Size:1}", m)
		}
	}
	if len(linux.GIDMappings) != 1 {
		t.Errorf("expected 1 GIDMapping, got %d", len(linux.GIDMappings))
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

// --- Pull tests ---

// TestPullEmptyRef verifies that empty image ref returns an error.
func TestPullEmptyRef(t *testing.T) {
	_, err := Pull(context.Background(), "", t.TempDir())
	if err == nil {
		t.Fatal("expected error for empty imageRef")
	}
}

// TestPullEmptyDest verifies that empty destination returns an error.
func TestPullEmptyDest(t *testing.T) {
	_, err := Pull(context.Background(), "busybox:latest", "")
	if err == nil {
		t.Fatal("expected error for empty dest")
	}
}

// --- Config roundtrip ---

// TestConfigJSONRoundtrip verifies that the generated config.json can be
// parsed back into an oci.Spec struct.
func TestConfigJSONRoundtrip(t *testing.T) {
	rootFS := t.TempDir()

	cfg := BundleConfig{
		CPUMillicores: 1000,
		MemoryBytes:   128 * 1024 * 1024,
		EnableBPF:     true,
		UserNamespace: true,
	}

	imgInfo := testImageInfo(rootFS)
	bundle, err := CreateBundle(imgInfo, cfg)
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

// --- Zero resources ---

// TestCreateBundleZeroResources verifies that zero resource limits produce
// nil fields (no quota/limit set).
func TestCreateBundleZeroResources(t *testing.T) {
	rootFS := t.TempDir()

	cfg := BundleConfig{
		CPUMillicores: 0,
		MemoryBytes:   0,
		EnableBPF:     false,
	}

	imgInfo := testImageInfo(rootFS)
	bundle, err := CreateBundle(imgInfo, cfg)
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

// ==============================================================
// Layer extraction tests
// ==============================================================

// TestExtractLayerNoWhiteouts extracts a simple tar with files and directories.
func TestExtractLayerNoWhiteouts(t *testing.T) {
	dest := t.TempDir()

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	// Directory.
	writeTarEntry(t, tw, &tar.Header{
		Name:     "usr/local/",
		Typeflag: tar.TypeDir,
		Mode:     0755,
	})

	// File.
	writeTarEntry(t, tw, &tar.Header{
		Name:     "usr/local/hello.txt",
		Typeflag: tar.TypeReg,
		Size:     int64(len("hello world")),
		Mode:     0644,
	}, []byte("hello world"))

	// Symlink.
	writeTarEntry(t, tw, &tar.Header{
		Name:     "link",
		Typeflag: tar.TypeSymlink,
		Linkname: "usr/local/hello.txt",
	})
	tw.Close()

	if err := extractLayer(&buf, dest); err != nil {
		t.Fatalf("extractLayer failed: %v", err)
	}

	// Verify directory exists.
	if _, err := os.Stat(filepath.Join(dest, "usr", "local")); err != nil {
		t.Errorf("stat usr/local: %v", err)
	}

	// Verify file content.
	data, err := os.ReadFile(filepath.Join(dest, "usr", "local", "hello.txt"))
	if err != nil {
		t.Errorf("read hello.txt: %v", err)
	}
	if string(data) != "hello world" {
		t.Errorf("hello.txt = %q, want %q", string(data), "hello world")
	}

	// Verify symlink.
	target, err := os.Readlink(filepath.Join(dest, "link"))
	if err != nil {
		t.Errorf("readlink link: %v", err)
	}
	if target != "usr/local/hello.txt" {
		t.Errorf("link -> %q, want %q", target, "usr/local/hello.txt")
	}
}

// TestExtractLayerFileWhiteout verifies that a .wh. prefix deletes the target file.
func TestExtractLayerFileWhiteout(t *testing.T) {
	dest := t.TempDir()

	// First, create a file that will be whited out.
	os.MkdirAll(filepath.Join(dest, "dir"), 0755)
	if err := os.WriteFile(filepath.Join(dest, "dir", "old.txt"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	// Also create a keeper.
	if err := os.WriteFile(filepath.Join(dest, "dir", "keep.txt"), []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}

	// Layer that whites out old.txt.
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	writeTarEntry(t, tw, &tar.Header{
		Name:     "dir/.wh.old.txt",
		Typeflag: tar.TypeReg,
		Size:     0,
	})
	tw.Close()

	if err := extractLayer(&buf, dest); err != nil {
		t.Fatalf("extractLayer failed: %v", err)
	}

	// old.txt should be gone.
	if _, err := os.Stat(filepath.Join(dest, "dir", "old.txt")); !os.IsNotExist(err) {
		t.Error("old.txt should be deleted by whiteout")
	}

	// keep.txt should still exist.
	if _, err := os.Stat(filepath.Join(dest, "dir", "keep.txt")); err != nil {
		t.Errorf("keep.txt should still exist: %v", err)
	}
}

// TestExtractLayerOpaqueWhiteout verifies that .wh..wh..opq clears a directory.
func TestExtractLayerOpaqueWhiteout(t *testing.T) {
	dest := t.TempDir()

	// Create some files in the directory.
	os.MkdirAll(filepath.Join(dest, "data"), 0755)
	for _, f := range []string{"a.txt", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dest, "data", f), []byte(f), 0644); err != nil {
			t.Fatal(err)
		}
	}

	// Layer with opaque whiteout on data/.
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	writeTarEntry(t, tw, &tar.Header{
		Name:     "data/.wh..wh..opq",
		Typeflag: tar.TypeReg,
		Size:     0,
	})
	tw.Close()

	if err := extractLayer(&buf, dest); err != nil {
		t.Fatalf("extractLayer failed: %v", err)
	}

	// The directory should exist but be empty.
	entries, err := os.ReadDir(filepath.Join(dest, "data"))
	if err != nil {
		t.Fatalf("read dir data: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("data/ should be empty after opaque whiteout, got %d entries", len(entries))
	}
}

// TestExtractLayerWhiteoutNonexistent verifies that whiteouting a non-existent
// file is not an error.
func TestExtractLayerWhiteoutNonexistent(t *testing.T) {
	dest := t.TempDir()

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	writeTarEntry(t, tw, &tar.Header{
		Name:     ".wh.nonexistent",
		Typeflag: tar.TypeReg,
		Size:     0,
	})
	tw.Close()

	if err := extractLayer(&buf, dest); err != nil {
		t.Fatalf("extractLayer failed: %v", err)
	}
}

// TestExtractLayerOpaqueNonexistent verifies opaque whiteout on non-existent dir.
func TestExtractLayerOpaqueNonexistent(t *testing.T) {
	dest := t.TempDir()

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	writeTarEntry(t, tw, &tar.Header{
		Name:     "nonexistent/.wh..wh..opq",
		Typeflag: tar.TypeReg,
		Size:     0,
	})
	tw.Close()

	if err := extractLayer(&buf, dest); err != nil {
		t.Fatalf("extractLayer failed: %v", err)
	}
}

// TestExtractLayerMultipleLayers simulates two layers where the second
// removes a file from the first and adds a new one.
func TestExtractLayerMultipleLayers(t *testing.T) {
	dest := t.TempDir()

	// Layer 1: base with a.txt and b.txt.
	var l1 bytes.Buffer
	tw1 := tar.NewWriter(&l1)
	writeTarEntry(t, tw1, &tar.Header{
		Name:     "base/",
		Typeflag: tar.TypeDir,
		Mode:     0755,
	})
	writeTarEntry(t, tw1, &tar.Header{
		Name:     "base/a.txt",
		Typeflag: tar.TypeReg,
		Size:     int64(len("aaa")),
		Mode:     0644,
	}, []byte("aaa"))
	writeTarEntry(t, tw1, &tar.Header{
		Name:     "base/b.txt",
		Typeflag: tar.TypeReg,
		Size:     int64(len("bbb")),
		Mode:     0644,
	}, []byte("bbb"))
	tw1.Close()

	if err := extractLayer(&l1, dest); err != nil {
		t.Fatalf("layer 1: %v", err)
	}

	// Layer 2: whiteout a.txt, add c.txt.
	var l2 bytes.Buffer
	tw2 := tar.NewWriter(&l2)
	writeTarEntry(t, tw2, &tar.Header{
		Name:     "base/.wh.a.txt",
		Typeflag: tar.TypeReg,
		Size:     0,
	})
	writeTarEntry(t, tw2, &tar.Header{
		Name:     "base/c.txt",
		Typeflag: tar.TypeReg,
		Size:     int64(len("ccc")),
		Mode:     0644,
	}, []byte("ccc"))
	tw2.Close()

	if err := extractLayer(&l2, dest); err != nil {
		t.Fatalf("layer 2: %v", err)
	}

	// a.txt should be gone.
	if _, err := os.Stat(filepath.Join(dest, "base", "a.txt")); !os.IsNotExist(err) {
		t.Error("a.txt should be deleted by layer 2 whiteout")
	}

	// b.txt should still exist.
	if data, _ := os.ReadFile(filepath.Join(dest, "base", "b.txt")); string(data) != "bbb" {
		t.Errorf("b.txt = %q, want %q", string(data), "bbb")
	}

	// c.txt should exist from layer 2.
	if data, _ := os.ReadFile(filepath.Join(dest, "base", "c.txt")); string(data) != "ccc" {
		t.Errorf("c.txt = %q, want %q", string(data), "ccc")
	}
}

// TestExtractLayerHardlink verifies hardlink handling.
func TestExtractLayerHardlink(t *testing.T) {
	dest := t.TempDir()

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	writeTarEntry(t, tw, &tar.Header{
		Name:     "original.txt",
		Typeflag: tar.TypeReg,
		Size:     int64(len("content")),
		Mode:     0644,
	}, []byte("content"))
	writeTarEntry(t, tw, &tar.Header{
		Name:     "link.txt",
		Typeflag: tar.TypeLink,
		Linkname: "original.txt",
	})
	tw.Close()

	if err := extractLayer(&buf, dest); err != nil {
		t.Fatalf("extractLayer failed: %v", err)
	}

	// Both files should be readable with the same content.
	for _, f := range []string{"original.txt", "link.txt"} {
		data, err := os.ReadFile(filepath.Join(dest, f))
		if err != nil {
			t.Errorf("read %s: %v", f, err)
		}
		if string(data) != "content" {
			t.Errorf("%s = %q, want %q", f, string(data), "content")
		}
	}
}

// TestExtractLayerPathTraversal verifies that path traversal in tar entries
// is rejected.
func TestExtractLayerPathTraversal(t *testing.T) {
	dest := t.TempDir()

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	writeTarEntry(t, tw, &tar.Header{
		Name:     "../escape.txt",
		Typeflag: tar.TypeReg,
		Size:     int64(len("evil")),
	}, []byte("evil"))
	tw.Close()

	if err := extractLayer(&buf, dest); err != nil {
		t.Fatalf("extractLayer failed: %v", err)
	}

	// The file should NOT have been written outside dest.
	if _, err := os.Stat(filepath.Join(dest, "..", "escape.txt")); !os.IsNotExist(err) {
		t.Error("path traversal should be blocked")
	}
}

// ==============================================================
// Entrypoint resolution tests
// ==============================================================

func TestResolveEntrypoint(t *testing.T) {
	tests := []struct {
		name       string
		entrypoint []string
		cmd        []string
		want       []string
	}{
		{
			name:       "entrypoint only",
			entrypoint: []string{"/entrypoint.sh"},
			want:       []string{"/entrypoint.sh"},
		},
		{
			name:       "entrypoint plus cmd",
			entrypoint: []string{"/docker-entrypoint.sh"},
			cmd:        []string{"nginx", "-g", "daemon off;"},
			want:       []string{"/docker-entrypoint.sh", "nginx", "-g", "daemon off;"},
		},
		{
			name:       "cmd only",
			cmd:        []string{"sh"},
			want:       []string{"sh"},
		},
		{
			name:       "neither set",
			want:       nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveEntrypoint(tt.entrypoint, tt.cmd)
			if len(got) != len(tt.want) {
				t.Fatalf("len = %d, want %d: got %v", len(got), len(tt.want), got)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("[%d] = %q, want %q: got %v", i, got[i], tt.want[i], got)
				}
			}
		})
	}
}

// ==============================================================
// User parsing tests
// ==============================================================

func TestParseUser(t *testing.T) {
	tests := []struct {
		name     string
		userStr  string
		wantUID  uint32
		wantGID  uint32
		wantUser string
	}{
		{
			name:    "empty",
			wantUID: 0,
			wantGID: 0,
		},
		{
			name:    "numeric uid",
			userStr: "1000",
			wantUID: 1000,
			wantGID: 0,
		},
		{
			name:    "uid:gid",
			userStr: "1000:2000",
			wantUID: 1000,
			wantGID: 2000,
		},
		{
			name:     "username",
			userStr:  "nginx",
			wantUser: "nginx",
		},
		{
			name:     "username:groupname",
			userStr:  "www-data:www-data",
			wantUser: "www-data",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := parseUser(tt.userStr)
			if u.UID != tt.wantUID {
				t.Errorf("UID = %d, want %d", u.UID, tt.wantUID)
			}
			if u.GID != tt.wantGID {
				t.Errorf("GID = %d, want %d", u.GID, tt.wantGID)
			}
			if u.Username != tt.wantUser {
				t.Errorf("Username = %q, want %q", u.Username, tt.wantUser)
			}
		})
	}
}

// ==============================================================
// Env merge tests
// ==============================================================

func TestMergeEnv(t *testing.T) {
	tests := []struct {
		name  string
		input []string
		want  []string
	}{
		{
			name:  "empty",
			input: nil,
			want:  nil,
		},
		{
			name:  "single",
			input: []string{"A=1"},
			want:  []string{"A=1"},
		},
		{
			name:  "no duplicates",
			input: []string{"A=1", "B=2", "C=3"},
			want:  []string{"A=1", "B=2", "C=3"},
		},
		{
			name:  "duplicates first wins",
			input: []string{"A=1", "A=2", "B=3"},
			want:  []string{"A=1", "B=3"},
		},
		{
			name:  "malformed line skipped",
			input: []string{"VALID=1", "NOEQUALS", "OK=2"},
			want:  []string{"VALID=1", "OK=2"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mergeEnv(tt.input)
			if len(got) != len(tt.want) {
				t.Fatalf("len = %d, want %d: got %v", len(got), len(tt.want), got)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("[%d] = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// ==============================================================
// Helpers
// ==============================================================

// writeTarEntry writes a tar entry with optional data to the given writer.
func writeTarEntry(t *testing.T, tw *tar.Writer, hdr *tar.Header, data ...[]byte) {
	t.Helper()
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("WriteHeader(%q): %v", hdr.Name, err)
	}
	if len(data) > 0 {
		if _, err := tw.Write(data[0]); err != nil {
			t.Fatalf("Write(%q): %v", hdr.Name, err)
		}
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
