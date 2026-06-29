// Package capability defines the capability vector used in the CVRP
// (Capability Vector Routing Protocol) for advertising and matching
// node capabilities during workload placement.
package capability

import (
	"strings"

	"github.com/khalid/omninode/proto/typespb"
)

// Vector wraps a protobuf CapabilityVector with domain logic.
// A node's capability vector describes which warm pools it belongs to,
// used by Queue Managers to make routing decisions.
type Vector struct {
	*typespb.CapabilityVector
}

// New creates a new capability vector for a node.
func New(nodeID string, poolNames []string) *Vector {
	if poolNames == nil {
		poolNames = []string{}
	}
	return &Vector{
		CapabilityVector: &typespb.CapabilityVector{
			NodeId:     nodeID,
			PoolNames:  poolNames,
		},
	}
}

// Matches returns true if any of this node's pool names can handle
// a workload with the given labels.
//
// A pool name matches a label if:
//   - The label value exactly equals the pool name, OR
//   - The label value is a hyphen-separated prefix of the pool name, OR
//   - The label value equals a hyphen-separated component of the pool name.
//
// This is the routing-side complement of workload.PoolMatch.
func (v *Vector) Matches(labels map[string]string) bool {
	if v == nil || v.CapabilityVector == nil || len(v.PoolNames) == 0 || len(labels) == 0 {
		return false
	}

	for _, poolName := range v.PoolNames {
		poolParts := strings.Split(poolName, "-")
		for _, val := range labels {
			if val == "" {
				continue
			}
			if matchLabelToPool(val, poolName, poolParts) {
				return true
			}
		}
	}
	return false
}

// matchLabelToPool checks if a single label value matches a pool name.
func matchLabelToPool(labelVal, poolName string, poolParts []string) bool {
	// Exact match against full pool name
	if labelVal == poolName {
		return true
	}
	// Prefix match: label value is a prefix of pool name
	if strings.HasPrefix(poolName, labelVal) {
		return true
	}
	// Component match: label value equals a pool name component
	for _, part := range poolParts {
		if labelVal == part {
			return true
		}
	}
	return false
}
