package main

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// PoolConfig defines the tuning parameters for a warm pool.
type PoolConfig struct {
	Sysctl []SysctlParam      `yaml:"sysctl"`
	CGroup CGroupConfig       `yaml:"cgroup"`
	EBPF   string             `yaml:"ebpf_program"` // path to compiled .o file, optional
	Images []string           `yaml:"images"`       // OCI image references to pre-pull during warm pool init
}

// SysctlParam is a single sysctl key-value pair.
type SysctlParam struct {
	Key   string `yaml:"key"`
	Value string `yaml:"value"`
}

// CGroupConfig specifies cgroup resource limits.
type CGroupConfig struct {
	CPUMillicores int64 `yaml:"cpu_millicores"`
	MemoryBytes   int64 `yaml:"memory_bytes"`
}

// HarnessConfig describes the node configuration.
type HarnessConfig struct {
	NodeID         string                 `yaml:"node_id"`
	ListenAddress  string                 `yaml:"listen_address"`
	QMAddress      string                 `yaml:"qm_address"`
	Pool           string                 `yaml:"pool"`
	WorkspaceRoot  string                 `yaml:"workspace_root"`
	KnowledgeDB    string                 `yaml:"knowledge_db"`
	RunbooksDir    string                 `yaml:"runbooks_dir"`
	PolicyDir      string                 `yaml:"policy_dir"`
	ImageCacheDir  string                 `yaml:"image_cache_dir"` // OCI Layout cache, defaults to <workspace_root>/images
	PoolConfigs    map[string]PoolConfig  `yaml:"pool_configs"`
}

// DefaultConfig returns a configuration with sensible defaults.
func DefaultConfig() *HarnessConfig {
	return &HarnessConfig{
		NodeID:         "node-unknown",
		ListenAddress:  ":9000",
		QMAddress:      "localhost:9000",
		Pool:           "default",
		WorkspaceRoot:  "/var/omninode/workspace",
		KnowledgeDB:    "/var/omninode/knowledge.db",
		RunbooksDir:    "runbooks",
		PolicyDir:      "runbooks/policy",
		ImageCacheDir:  "/var/omninode/images",
	}
}

// imageCacheDir returns the effective image cache directory, falling back
// to a workspace-relative path if not explicitly configured.
func (c *HarnessConfig) imageCacheDir() string {
	if c.ImageCacheDir != "" {
		return c.ImageCacheDir
	}
	return c.WorkspaceRoot + "/images"
}

// LoadConfig reads and parses a YAML config file.
func LoadConfig(path string) (*HarnessConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}

	cfg := DefaultConfig()
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}

	if cfg.NodeID == "" {
		return nil, fmt.Errorf("config: node_id is required")
	}
	if cfg.ListenAddress == "" {
		return nil, fmt.Errorf("config: listen_address is required")
	}
	if cfg.Pool == "" {
		return nil, fmt.Errorf("config: pool is required")
	}
	if cfg.WorkspaceRoot == "" {
		return nil, fmt.Errorf("config: workspace_root is required")
	}
	if cfg.KnowledgeDB == "" {
		return nil, fmt.Errorf("config: knowledge_db is required")
	}

	return cfg, nil
}
