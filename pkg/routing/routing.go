// Package routing implements the lightweight CVRP (Capability Vector Routing
// Protocol) — a BGP-inspired route table and path selection engine used by
// Queue Managers to route workloads to optimal nodes.
package routing

import (
	"fmt"
	"sync"
	"time"

	"github.com/khalid/omninode/proto/qmpb"
)

const (
	// MaxHops is the maximum allowed path length for loop prevention (PRD §4.1).
	MaxHops = 16

	// PeerTTL is how long a peer's advertisement is valid without refresh.
	PeerTTL = 30 * time.Second
)

// PeerState tracks a peer QM's route advertisements.
type PeerState struct {
	ID          string
	NodeID      string // the node reachable via this peer (or empty for QM-to-QM)
	Pool        string
	Capability  *qmpb.RouteAnnouncement
	LastSeen    time.Time
	Hops        int
	IsConnected bool
}

// RouteTable is a thread-safe table of reachable nodes and peer QMs.
type RouteTable struct {
	mu    sync.RWMutex
	peers map[string]*PeerState // qm_id → peer state
	nodes map[string]*NodeInfo  // node_id → node info (local nodes)
}

// NodeInfo describes a worker node registered with this QM.
type NodeInfo struct {
	ID          string
	Address     string // gRPC address for NodeHarness service
	Pool        string
	IsAvailable bool
}

// NewRouteTable creates an empty route table.
func NewRouteTable() *RouteTable {
	return &RouteTable{
		peers: make(map[string]*PeerState),
		nodes: make(map[string]*NodeInfo),
	}
}

// RegisterNode adds a local worker node to the route table.
func (rt *RouteTable) RegisterNode(nodeID, address, pool string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.nodes[nodeID] = &NodeInfo{
		ID:          nodeID,
		Address:     address,
		Pool:        pool,
		IsAvailable: true,
	}
}

// Update processes a RouteAnnouncement from a peer QM.
// Returns an error if the announcement exceeds MaxHops (loop prevention).
func (rt *RouteTable) Update(ann *qmpb.RouteAnnouncement) error {
	if ann.Hops > MaxHops {
		return fmt.Errorf("routing: route from %s has %d hops (max %d) — loop detected",
			ann.QmId, ann.Hops, MaxHops)
	}

	rt.mu.Lock()
	defer rt.mu.Unlock()

	pool := ""
	if ann.Capability != nil && len(ann.Capability.PoolNames) > 0 {
		pool = ann.Capability.PoolNames[0]
	}

	rt.peers[ann.QmId] = &PeerState{
		ID:          ann.QmId,
		Pool:        pool,
		Capability:  ann,
		LastSeen:    time.Now(),
		Hops:        int(ann.Hops),
		IsConnected: true,
	}

	return nil
}

// RemovePeer marks a peer as disconnected.
func (rt *RouteTable) RemovePeer(qmID string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if p, ok := rt.peers[qmID]; ok {
		p.IsConnected = false
	}
}

// PeerCount returns the number of connected peer QMs.
func (rt *RouteTable) PeerCount() int {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	count := 0
	for _, p := range rt.peers {
		if p.IsConnected {
			count++
		}
	}
	return count
}

// NodePool returns the pool name for a given node, or empty string if unknown.
func (rt *RouteTable) NodePool(nodeID string) string {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	if n, ok := rt.nodes[nodeID]; ok {
		return n.Pool
	}
	return ""
}

// StalePeers returns IDs of peers that haven't been heard from within TTL.
func (rt *RouteTable) StalePeers() []string {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	var stale []string
	now := time.Now()
	for id, p := range rt.peers {
		if p.IsConnected && now.Sub(p.LastSeen) > PeerTTL {
			stale = append(stale, id)
		}
	}
	return stale
}

// SelectNode finds the best-fit node for a workload with the given labels.
// Returns the node ID and its address, or an error if no node matches.
//
// Selection priority:
// 1. Local nodes with pool matching workload labels
// 2. Nodes reachable via peers (if multi-QM)
// 3. Any available node if no pool match
func (rt *RouteTable) SelectNode(labels map[string]string) (nodeID string, address string, err error) {
	rt.mu.RLock()
	defer rt.mu.RUnlock()

	if len(rt.nodes) == 0 {
		return "", "", fmt.Errorf("routing: no nodes registered")
	}

	// Build a list of candidates: first try pool match, then fallback.
	type candidate struct {
		id      string
		address string
		pool    string
	}

	var exact []candidate
	var any []candidate

	for id, n := range rt.nodes {
		if !n.IsAvailable {
			continue
		}
		c := candidate{id: id, address: n.Address, pool: n.Pool}
		any = append(any, c)

		// Check if this node's pool matches any label value.
		if matchesPool(n.Pool, labels) {
			exact = append(exact, c)
		}
	}

	// Prefer exact pool match.
	if len(exact) > 0 {
		// Round-robin would go here; for now return the first match.
		best := exact[0]
		return best.id, best.address, nil
	}

	// Fallback to any available node.
	if len(any) > 0 {
		best := any[0]
		return best.id, best.address, nil
	}

	return "", "", fmt.Errorf("routing: no available node matching labels %v", labels)
}

// matchesPool checks if a node's pool name matches any workload label value.
// Uses the same logic as workload.PoolMatch and capability.Matches.
func matchesPool(pool string, labels map[string]string) bool {
	if pool == "" || len(labels) == 0 {
		return false
	}
	for _, val := range labels {
		if val == "" {
			continue
		}
		if val == pool {
			return true
		}
		// Prefix match: label value is a prefix of pool name
		if len(val) < len(pool) && pool[:len(val)] == val {
			return true
		}
		// Component match: check if any hyphen-separated component matches
		for _, part := range splitOnHyphen(pool) {
			if val == part {
				return true
			}
		}
	}
	return false
}

func splitOnHyphen(s string) []string {
	var parts []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '-' {
			if i > start {
				parts = append(parts, s[start:i])
			}
			start = i + 1
		}
	}
	if start < len(s) {
		parts = append(parts, s[start:])
	}
	return parts
}

// KnownNodes returns the IDs of all registered nodes.
func (rt *RouteTable) KnownNodes() []string {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	ids := make([]string, 0, len(rt.nodes))
	for id := range rt.nodes {
		ids = append(ids, id)
	}
	return ids
}

// MarkUnavailable marks a node as unavailable (e.g., after failed assignment).
func (rt *RouteTable) MarkUnavailable(nodeID string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if n, ok := rt.nodes[nodeID]; ok {
		n.IsAvailable = false
	}
}

// MarkAvailable marks a node as available again.
func (rt *RouteTable) MarkAvailable(nodeID string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if n, ok := rt.nodes[nodeID]; ok {
		n.IsAvailable = true
	}
}

// IsAvailable returns whether a node is marked available.
func (rt *RouteTable) IsAvailable(nodeID string) bool {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	if n, ok := rt.nodes[nodeID]; ok {
		return n.IsAvailable
	}
	return false
}
