// Package cgroup provides apply/reset of cgroup v2 resource limits (CPU, memory).
// Used by the warm-pool system to constrain workloads to allocated resources.
//
// All operations target /sys/fs/cgroup/ by default. The root path can be
// overridden for testing via WithRoot.
package cgroup

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

const defaultCgroupRoot = "/sys/fs/cgroup"

var cgroupRoot = defaultCgroupRoot

// WithRoot sets the cgroup root directory (for testing).
func WithRoot(root string) func() {
	old := cgroupRoot
	cgroupRoot = root
	return func() { cgroupRoot = old }
}

// Config specifies the resource limits for a cgroup.
type Config struct {
	CPUMillicores int64 `yaml:"cpu_millicores" json:"cpu_millicores"` // CPU limit in millicores (1000 = 1 core)
	MemoryBytes   int64 `yaml:"memory_bytes" json:"memory_bytes"`     // Memory limit in bytes
}

// EnsurePath ensures a cgroup directory exists at the given path within cgroupRoot.
func EnsurePath(path string) error {
	dir := filepath.Join(cgroupRoot, path)
	return os.MkdirAll(dir, 0o755)
}

// cgroupFilePath returns the full path to a cgroup control file.
func cgroupFilePath(path, control string) string {
	return filepath.Join(cgroupRoot, path, control)
}

// readString reads a cgroup control file as a string.
func readString(path, control string) (string, error) {
	data, err := os.ReadFile(cgroupFilePath(path, control))
	if err != nil {
		return "", fmt.Errorf("cgroup read %s/%s: %w", path, control, err)
	}
	return string(data), nil
}

// writeString writes a value to a cgroup control file.
func writeString(path, control, value string) error {
	if err := os.WriteFile(cgroupFilePath(path, control), []byte(value), 0o644); err != nil {
		return fmt.Errorf("cgroup write %s/%s: %w", path, control, err)
	}
	return nil
}

// Apply sets CPU and memory limits on the given cgroup path.
// Zero-valued fields are treated as "no limit" (reset to max).
func Apply(path string, cfg Config) error {
	if err := EnsurePath(path); err != nil {
		return fmt.Errorf("cgroup ensure %s: %w", path, err)
	}

	// CPU: write "quota period" to cpu.max
	// 100000us is the default period. quota = CPU_millicores * 100000 / 1000
	period := int64(100000)
	var cpuVal string
	if cfg.CPUMillicores <= 0 {
		cpuVal = fmt.Sprintf("max %d", period)
	} else {
		quota := (cfg.CPUMillicores * period) / 1000
		cpuVal = fmt.Sprintf("%d %d", quota, period)
	}
	if err := writeString(path, "cpu.max", cpuVal); err != nil {
		return err
	}

	// Memory: write to memory.max
	memVal := "max"
	if cfg.MemoryBytes > 0 {
		memVal = strconv.FormatInt(cfg.MemoryBytes, 10)
	}
	if err := writeString(path, "memory.max", memVal); err != nil {
		return err
	}

	return nil
}

// Reset clears resource limits on the given cgroup path, setting
// cpu.max to "max 100000" and memory.max to "max".
func Reset(path string) error {
	if err := EnsurePath(path); err != nil {
		return err
	}
	if err := writeString(path, "cpu.max", "max 100000"); err != nil {
		return err
	}
	if err := writeString(path, "memory.max", "max"); err != nil {
		return err
	}
	return nil
}

// Current returns the current resource configuration for a cgroup path.
func Current(path string) (Config, error) {
	var cfg Config

	// Read cpu.max
	cpuData, err := readString(path, "cpu.max")
	if err != nil {
		return cfg, err
	}

	// Parse "quota period" or "max period"
	parts := split2(cpuData)
	quotaStr := parts[0]
	if quotaStr != "max" {
		quota, err := strconv.ParseInt(string(quotaStr), 10, 64)
		if err == nil && quota > 0 {
			periodStr := parts[1]
			period, _ := strconv.ParseInt(string(periodStr), 10, 64)
			if period > 0 {
				cfg.CPUMillicores = (quota * 1000) / period
			}
		}
	}

	// Read memory.max
	memData, err := readString(path, "memory.max")
	if err != nil {
		return cfg, err
	}
	memStr := string(memData)
	if memStr != "max\n" && memStr != "max" {
		val, err := strconv.ParseInt(memStr, 10, 64)
		if err == nil {
			cfg.MemoryBytes = val
		}
	}

	return cfg, nil
}

// split2 splits a string on whitespace and returns up to 2 fields.
func split2(s string) []string {
	f := make([]string, 0, 2)
	start := 0
	for i := 0; i < len(s) && len(f) < 2; i++ {
		if s[i] == ' ' || s[i] == '\t' || s[i] == '\n' {
			if i > start {
				f = append(f, s[start:i])
			}
			start = i + 1
		}
	}
	if start < len(s) && len(f) < 2 {
		f = append(f, s[start:])
	}
	// Remove trailing newlines
	for i := range f {
		f[i] = trimNewline(f[i])
	}
	return f
}

func trimNewline(s string) string {
	if len(s) > 0 && s[len(s)-1] == '\n' {
		return s[:len(s)-1]
	}
	return s
}
