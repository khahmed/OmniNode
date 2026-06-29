package oci

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

// defaultNamespaces is the set of Linux namespaces every container gets.
var defaultNamespaces = []specs.LinuxNamespace{
	{Type: specs.PIDNamespace},
	{Type: specs.NetworkNamespace},
	{Type: specs.MountNamespace},
	{Type: specs.UTSNamespace},
	{Type: specs.IPCNamespace},
}

// CreateBundle generates an OCI bundle directory with config.json
// and sets up the rootfs for the given image.
func CreateBundle(rootFS string, cfg BundleConfig) (*Bundle, error) {
	if rootFS == "" {
		return nil, fmt.Errorf("rootFS must not be empty")
	}

	// Verify the rootfs directory exists.
	rootFI, err := os.Stat(rootFS)
	if err != nil {
		return nil, fmt.Errorf("rootfs %s: %w", rootFS, err)
	}
	if !rootFI.IsDir() {
		return nil, fmt.Errorf("rootfs %s is not a directory", rootFS)
	}

	spec := generateSpec(rootFS, cfg)

	bundle := &Bundle{
		RootFS: rootFS,
		Config: spec,
	}

	// Write config.json into rootFS parent directory (the bundle dir).
	// Bundle directory is the parent of rootfs.
	bundleDir := filepath.Dir(rootFS)
	configPath := filepath.Join(bundleDir, "config.json")

	if err := writeConfig(configPath, spec); err != nil {
		return nil, fmt.Errorf("write config.json: %w", err)
	}

	return bundle, nil
}

// generateSpec builds the OCI spec from bundle config.
func generateSpec(rootFS string, cfg BundleConfig) specs.Spec {
	root := specs.Root{
		Path: rootFS,
		Readonly: false,
	}

	// CPU quota: CPUMillicores / 1000 cores -> quota * period (100000 us)
	var cpuQuota *int64
	if cfg.CPUMillicores > 0 {
		// Use a 100ms (100000 us) period; quota = (millicores * period) / 1000
		period := int64(100000)
		quota := (cfg.CPUMillicores * period) / 1000
		cpuQuota = &quota
	}

	var memLimit *int64
	if cfg.MemoryBytes > 0 {
		memLimit = &cfg.MemoryBytes
	}

	resources := &specs.LinuxResources{
		CPU: &specs.LinuxCPU{
			Quota:  cpuQuota,
			Period: nil, // let runc use default
		},
		Memory: &specs.LinuxMemory{
			Limit: memLimit,
		},
	}

	capabilities := &specs.LinuxCapabilities{
		Bounding:    []string{"CAP_NET_RAW", "CAP_NET_BIND_SERVICE", "CAP_SYS_ADMIN", "CAP_SYS_PTRACE", "CAP_DAC_OVERRIDE"},
		Effective:   []string{"CAP_NET_RAW", "CAP_NET_BIND_SERVICE", "CAP_SYS_ADMIN", "CAP_SYS_PTRACE"},
		Permitted:   []string{"CAP_NET_RAW", "CAP_NET_BIND_SERVICE", "CAP_SYS_ADMIN", "CAP_SYS_PTRACE", "CAP_DAC_OVERRIDE"},
		Ambient:     []string{"CAP_NET_BIND_SERVICE"},
		Inheritable: []string{"CAP_NET_RAW", "CAP_NET_BIND_SERVICE", "CAP_SYS_ADMIN", "CAP_SYS_PTRACE", "CAP_DAC_OVERRIDE"},
	}

	if cfg.EnableBPF {
		capabilities.Bounding = append(capabilities.Bounding, "CAP_BPF", "CAP_NET_ADMIN")
		capabilities.Effective = append(capabilities.Effective, "CAP_BPF", "CAP_NET_ADMIN")
		capabilities.Permitted = append(capabilities.Permitted, "CAP_BPF", "CAP_NET_ADMIN")
		capabilities.Inheritable = append(capabilities.Inheritable, "CAP_BPF", "CAP_NET_ADMIN")
	}

	// Ensure SO_RCVBUFFORCE / SO_SNDBUFFORCE for benchmark traffic.
	// CAP_NET_ADMIN also covers these.
	// We keep a minimal base set and add the ones needed.

	return specs.Spec{
		Version: specs.Version,
		Root:    &root,
		Process: &specs.Process{
			Terminal:     false,
			ConsoleSize:  nil,
			User:         specs.User{},
			Args:         []string{"/bin/echo_server", "-bench"},
			Env:          []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"},
			Cwd:          "/",
			Capabilities: capabilities,
			Rlimits: []specs.POSIXRlimit{
				{Type: "RLIMIT_NOFILE", Hard: 1048576, Soft: 1048576},
			},
		},
		Hostname: "omninode",
		Mounts: []specs.Mount{
			{Destination: "/proc", Type: "proc", Source: "proc", Options: []string{"nosuid", "noexec", "nodev"}},
			{Destination: "/dev", Type: "tmpfs", Source: "tmpfs", Options: []string{"nosuid", "strictatime", "mode=755", "size=65536k"}},
			{Destination: "/dev/pts", Type: "devpts", Source: "devpts", Options: []string{"nosuid", "noexec", "newinstance", "ptmxmode=0666", "mode=0620"}},
			{Destination: "/dev/shm", Type: "tmpfs", Source: "shm", Options: []string{"nosuid", "noexec", "nodev", "mode=1777", "size=65536k"}},
			{Destination: "/dev/mqueue", Type: "mqueue", Source: "mqueue", Options: []string{"nosuid", "noexec", "nodev"}},
			{Destination: "/sys", Type: "sysfs", Source: "sysfs", Options: []string{"nosuid", "noexec", "nodev", "ro"}},
			{Destination: "/sys/fs/cgroup", Type: "cgroup", Source: "cgroup", Options: []string{"nosuid", "noexec", "nodev", "relatime", "rw"}},
		},
		Linux: &specs.Linux{
			Resources:       resources,
			Namespaces:      defaultNamespaces,
			MaskedPaths:     []string{"/proc/kcore", "/proc/latency_stats", "/proc/timer_list", "/proc/timer_stats", "/proc/sched_debug", "/sys/firmware"},
			ReadonlyPaths:   []string{"/proc/asound", "/proc/bus", "/proc/fs", "/proc/irq", "/proc/sys", "/proc/sysrq-trigger"},
			CgroupsPath:     filepath.Join("/omninode", filepath.Base(rootFS)),
		},
	}
}

// writeConfig writes the OCI spec as JSON to the given path.
func writeConfig(path string, spec specs.Spec) error {
	data, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal spec: %w", err)
	}

	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return nil
}

