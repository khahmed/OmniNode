// Package sysctl provides safe apply/snapshot/restore of kernel parameters.
// Used by the warm-pool system to tune nodes for specific workload personas.
//
// All operations target /proc/sys/ by default. The root path can be overridden
// for testing via WithRoot.
package sysctl

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Param represents a single sysctl key-value pair.
type Param struct {
	Key   string `yaml:"key" json:"key"`     // dotted notation (e.g. "net.core.somaxconn")
	Value string `yaml:"value" json:"value"` // value to write
}

const defaultProcRoot = "/proc/sys"

var procRoot = defaultProcRoot

// WithRoot sets the sysctl root directory (for testing).
func WithRoot(root string) func() {
	old := procRoot
	procRoot = root
	return func() { procRoot = old }
}

// keyToPath converts "net.core.somaxconn" to "net/core/somaxconn".
func keyToPath(key string) string {
	return strings.ReplaceAll(key, ".", "/")
}

// readValue reads a sysctl value from /proc/sys/<path>.
func readValue(key string) (string, error) {
	path := filepath.Join(procRoot, keyToPath(key))
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("sysctl read %s: %w", key, err)
	}
	return strings.TrimRight(string(data), "\n"), nil
}

// writeValue writes a sysctl value to /proc/sys/<path>.
func writeValue(key, value string) error {
	path := filepath.Join(procRoot, keyToPath(key))
	if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
		return fmt.Errorf("sysctl write %s: %w", key, err)
	}
	return nil
}

// Apply sets the given sysctl parameters.
// An empty or nil params list is a no-op.
func Apply(params []Param) error {
	if len(params) == 0 {
		return nil
	}
	for _, p := range params {
		if err := writeValue(p.Key, p.Value); err != nil {
			return err
		}
	}
	return nil
}

// Snapshot captures the current values of the given sysctl keys.
// Returns a map from key to current value that can be passed to Restore.
func Snapshot(keys []string) (map[string]string, error) {
	snap := make(map[string]string, len(keys))
	for _, key := range keys {
		val, err := readValue(key)
		if err != nil {
			return nil, fmt.Errorf("sysctl snapshot %s: %w", key, err)
		}
		snap[key] = val
	}
	return snap, nil
}

// Restore applies a previously captured snapshot of sysctl values.
// A nil or empty snapshot is a no-op.
func Restore(snapshot map[string]string) error {
	if len(snapshot) == 0 {
		return nil
	}
	var params []Param
	for k, v := range snapshot {
		params = append(params, Param{Key: k, Value: v})
	}
	return Apply(params)
}

// ParamSlice is a helper to build the keys slice needed by Snapshot.
func ParamSlice(ps ...Param) []Param { return ps }

// Keys extracts the Key field from a slice of Params.
func Keys(params []Param) []string {
	keys := make([]string, len(params))
	for i, p := range params {
		keys[i] = p.Key
	}
	return keys
}
