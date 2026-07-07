package oci

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

// baseNamespaces is the set of Linux namespaces every container gets.
var baseNamespaces = []specs.LinuxNamespace{
	{Type: specs.PIDNamespace},
	{Type: specs.NetworkNamespace},
	{Type: specs.MountNamespace},
	{Type: specs.UTSNamespace},
	{Type: specs.IPCNamespace},
}

// CreateBundle generates an OCI bundle directory with config.json
// and sets up the rootfs for the given image.
func CreateBundle(imgInfo *ImageInfo, cfg BundleConfig) (*Bundle, error) {
	if imgInfo == nil {
		return nil, fmt.Errorf("imgInfo must not be nil")
	}
	if imgInfo.RootFS == "" {
		return nil, fmt.Errorf("imgInfo.RootFS must not be empty")
	}

	// Verify the rootfs directory exists.
	rootFI, err := os.Stat(imgInfo.RootFS)
	if err != nil {
		return nil, fmt.Errorf("rootfs %s: %w", imgInfo.RootFS, err)
	}
	if !rootFI.IsDir() {
		return nil, fmt.Errorf("rootfs %s is not a directory", imgInfo.RootFS)
	}

	spec := generateSpec(imgInfo, cfg)

	bundle := &Bundle{
		RootFS: imgInfo.RootFS,
		Config: spec,
	}

	// Write config.json into rootFS parent directory (the bundle dir).
	bundleDir := filepath.Dir(imgInfo.RootFS)
	configPath := filepath.Join(bundleDir, "config.json")

	if err := writeConfig(configPath, spec); err != nil {
		return nil, fmt.Errorf("write config.json: %w", err)
	}

	return bundle, nil
}

// generateSpec builds the OCI spec from image info and bundle config.
func generateSpec(imgInfo *ImageInfo, cfg BundleConfig) specs.Spec {
	root := specs.Root{
		Path:     imgInfo.RootFS,
		Readonly: false,
	}

	// CPU quota: CPUMillicores / 1000 cores -> quota * period (100000 us)
	var cpuQuota *int64
	if cfg.CPUMillicores > 0 {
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

	// --- Process ---

	// Args: from image entrypoint + cmd, fallback to /bin/sh.
	args := imgInfo.Entrypoint
	if len(args) == 0 {
		args = []string{"/bin/sh"}
	}

	// Env: image defaults, overlay harness defaults.
	env := mergeEnv(imgInfo.Env)
	env = append(env, "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")

	// Working directory from image config, default to "/".
	cwd := imgInfo.WorkingDir
	if cwd == "" {
		cwd = "/"
	}

	// User from image config.
	procUser := parseUser(imgInfo.User)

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

	// --- Namespaces ---

	namespaces := make([]specs.LinuxNamespace, len(baseNamespaces))
	copy(namespaces, baseNamespaces)

	var uidMappings, gidMappings []specs.LinuxIDMapping

	if cfg.UserNamespace {
		namespaces = append(namespaces, specs.LinuxNamespace{Type: specs.UserNamespace})
		// When running as root, map host root (0) to container root (0) inside
		// the user namespace for defense-in-depth.
		uidMappings = []specs.LinuxIDMapping{
			{ContainerID: 0, HostID: 0, Size: 1},
		}
		gidMappings = []specs.LinuxIDMapping{
			{ContainerID: 0, HostID: 0, Size: 1},
		}
	}

	return specs.Spec{
		Version: specs.Version,
		Root:    &root,
		Process: &specs.Process{
			Terminal:     false,
			ConsoleSize:  nil,
			User:         procUser,
			Args:         args,
			Env:          env,
			Cwd:          cwd,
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
			Resources:     resources,
			Namespaces:    namespaces,
			UIDMappings:   uidMappings,
			GIDMappings:   gidMappings,
			MaskedPaths:   []string{"/proc/kcore", "/proc/latency_stats", "/proc/timer_list", "/proc/timer_stats", "/proc/sched_debug", "/sys/firmware"},
			ReadonlyPaths: []string{"/proc/asound", "/proc/bus", "/proc/fs", "/proc/irq", "/proc/sys", "/proc/sysrq-trigger"},
			CgroupsPath:   "",
		},
	}
}

// mergeEnv merges image env vars, avoiding duplicates (first wins).
func mergeEnv(imageEnv []string) []string {
	seen := make(map[string]int) // key -> index in result
	var result []string

	for _, e := range imageEnv {
		key, _, ok := strings.Cut(e, "=")
		if !ok {
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = len(result)
		result = append(result, e)
	}

	return result
}

// parseUser parses an OCI image config user string and returns a specs.User.
// Format: "uid", "uid:gid", "username", or "username:groupname".
func parseUser(userStr string) specs.User {
	if userStr == "" {
		return specs.User{}
	}

	parts := strings.SplitN(userStr, ":", 2)
	uid, err := strconv.Atoi(parts[0])
	if err != nil {
		// Username format, not numeric. runc handles username resolution.
		u := specs.User{Username: parts[0]}
		if len(parts) > 1 {
			if g, err := strconv.Atoi(parts[1]); err == nil {
				u.GID = uint32(g)
			}
		}
		return u
	}

	u := specs.User{UID: uint32(uid)}
	if len(parts) > 1 {
		gid, err := strconv.Atoi(parts[1])
		if err == nil {
			u.GID = uint32(gid)
		}
	}
	return u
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
