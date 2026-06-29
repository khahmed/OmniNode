// Package workload defines the core OmniNode workload abstraction.
// A Workload represents a unit of work submitted to the cluster,
// wrapping OCI image references, routing labels, and resource requirements.
package workload

import (
	"fmt"
	"strings"

	"github.com/khalid/omninode/proto/typespb"
)

// Workload wraps a protobuf Workload with domain methods.
type Workload struct {
	*typespb.Workload
}

// New creates a new Workload with the given parameters.
func New(id, imageRef string, labels map[string]string, cpuMillicores int32, memoryBytes int64) *Workload {
	if labels == nil {
		labels = make(map[string]string)
	}
	return &Workload{
		Workload: &typespb.Workload{
			Id:           id,
			ImageRef:     imageRef,
			Labels:       labels,
			CpuMillicores: cpuMillicores,
			MemoryBytes:   memoryBytes,
		},
	}
}

// Validate checks that required fields are populated and resource
// quantities are non-negative. Returns nil on success.
func (w *Workload) Validate() error {
	if w == nil || w.Workload == nil {
		return fmt.Errorf("workload: cannot be nil")
	}
	if w.Id == "" {
		return fmt.Errorf("workload: id is required")
	}
	if w.ImageRef == "" {
		return fmt.Errorf("workload: image_ref is required")
	}
	if w.CpuMillicores < 0 {
		return fmt.Errorf("workload: cpu_millicores must be non-negative, got %d", w.CpuMillicores)
	}
	if w.MemoryBytes < 0 {
		return fmt.Errorf("workload: memory_bytes must be non-negative, got %d", w.MemoryBytes)
	}
	return nil
}

// PoolMatch returns true if this workload's labels match any of the
// given pool names. A label value matches a pool name if:
//   - The label value equals a hyphen-separated component of the pool name, OR
//   - The label value (with hyphens replaced by spaces) is a prefix of the
//     pool name's components joined by hyphens.
//
// Examples:
//
//	PoolMatch(["go-grpc-optimized"]) matches labels {runtime: "go-grpc"}
//	PoolMatch(["database-optimized"]) does NOT match labels {runtime: "go-grpc"}
//	PoolMatch(["go-grpc-optimized"]) matches labels {pool: "go-grpc-optimized"}
func (w *Workload) PoolMatch(poolNames []string) bool {
	if w == nil || w.Workload == nil || len(poolNames) == 0 {
		return false
	}

	for _, poolName := range poolNames {
		poolParts := strings.Split(poolName, "-")
		for _, val := range w.Labels {
			if val == "" {
				continue
			}
			// Exact match against full pool name
			if val == poolName {
				return true
			}
			// Prefix match: label value is a prefix of pool name
			if strings.HasPrefix(poolName, val) {
				return true
			}
			// Component match: label value equals a pool name component
			for _, part := range poolParts {
				if val == part {
					return true
				}
			}
		}
	}
	return false
}
