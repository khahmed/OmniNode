package main

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// QMConfig defines the Queue Manager configuration.
type QMConfig struct {
	QM    QMIdentity  `yaml:"qm"`
	Nodes []NodeEntry `yaml:"nodes"`
}

// QMIdentity describes this QM's identity and peers.
type QMIdentity struct {
	ID     string   `yaml:"id"`
	Listen string   `yaml:"listen"`
	Peers  []string `yaml:"peers"` // peer QM addresses
}

// NodeEntry describes a worker node managed by this QM.
type NodeEntry struct {
	ID      string `yaml:"id"`
	Address string `yaml:"address"`
	Pool    string `yaml:"pool"`
}

// DefaultQMConfig returns a config with sensible defaults.
func DefaultQMConfig() *QMConfig {
	return &QMConfig{
		QM: QMIdentity{
			ID:     "qm-unknown",
			Listen: ":9000",
			Peers:  []string{},
		},
		Nodes: []NodeEntry{},
	}
}

// LoadQMConfig reads and parses a YAML config file.
func LoadQMConfig(path string) (*QMConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read qm config %s: %w", path, err)
	}

	cfg := DefaultQMConfig()
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse qm config %s: %w", path, err)
	}

	if cfg.QM.ID == "" {
		return nil, fmt.Errorf("config: qm.id is required")
	}
	if cfg.QM.Listen == "" {
		return nil, fmt.Errorf("config: qm.listen is required")
	}

	// Validate unique node IDs.
	seen := make(map[string]bool)
	for i, n := range cfg.Nodes {
		if n.ID == "" {
			return nil, fmt.Errorf("config: nodes[%d].id is required", i)
		}
		if n.Address == "" {
			return nil, fmt.Errorf("config: nodes[%d].address is required", i)
		}
		if n.Pool == "" {
			return nil, fmt.Errorf("config: nodes[%d].pool is required", i)
		}
		if seen[n.ID] {
			return nil, fmt.Errorf("config: duplicate node id %q", n.ID)
		}
		seen[n.ID] = true
	}

	return cfg, nil
}
