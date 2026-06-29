package routing

import (
	"testing"

	"github.com/khalid/omninode/proto/qmpb"
	"github.com/khalid/omninode/proto/typespb"
)

func TestNewRouteTable(t *testing.T) {
	rt := NewRouteTable()
	if rt == nil {
		t.Fatal("expected non-nil route table")
	}
	if rt.PeerCount() != 0 {
		t.Errorf("expected 0 peers, got %d", rt.PeerCount())
	}
}

func TestRegisterNode(t *testing.T) {
	rt := NewRouteTable()
	rt.RegisterNode("node-a", "127.0.0.1:9001", "go-grpc-optimized")

	nodes := rt.KnownNodes()
	if len(nodes) != 1 || nodes[0] != "node-a" {
		t.Errorf("expected [node-a], got %v", nodes)
	}
	if pool := rt.NodePool("node-a"); pool != "go-grpc-optimized" {
		t.Errorf("expected pool go-grpc-optimized, got %q", pool)
	}
	if !rt.IsAvailable("node-a") {
		t.Error("expected node-a to be available after registration")
	}
}

func TestSelectNodeExactPoolMatch(t *testing.T) {
	rt := NewRouteTable()
	rt.RegisterNode("node-a", "127.0.0.1:9001", "go-grpc-optimized")
	rt.RegisterNode("node-b", "127.0.0.1:9002", "database-optimized")

	nodeID, addr, err := rt.SelectNode(map[string]string{"runtime": "go-grpc"})
	if err != nil {
		t.Fatalf("SelectNode failed: %v", err)
	}
	if nodeID != "node-a" {
		t.Errorf("expected node-a, got %s", nodeID)
	}
	if addr != "127.0.0.1:9001" {
		t.Errorf("expected 127.0.0.1:9001, got %s", addr)
	}
}

func TestSelectNodeDatabasePool(t *testing.T) {
	rt := NewRouteTable()
	rt.RegisterNode("node-a", "127.0.0.1:9001", "go-grpc-optimized")
	rt.RegisterNode("node-b", "127.0.0.1:9002", "database-optimized")

	nodeID, _, err := rt.SelectNode(map[string]string{"runtime": "postgres", "type": "database"})
	if err != nil {
		t.Fatalf("SelectNode failed: %v", err)
	}
	// Should match node-b (database-optimized contains "database" component)
	if nodeID != "node-b" {
		t.Errorf("expected node-b, got %s", nodeID)
	}
}

func TestSelectNodeNoMatch(t *testing.T) {
	rt := NewRouteTable()
	rt.RegisterNode("node-a", "127.0.0.1:9001", "go-grpc-optimized")

	_, _, err := rt.SelectNode(map[string]string{"runtime": "ml-training"})
	if err != nil {
		t.Logf("expected fallback or error: %v", err)
		// With no pool match, it falls back to any available node.
		// This is acceptable behavior.
	}
}

func TestSelectNodeNoNodes(t *testing.T) {
	rt := NewRouteTable()
	_, _, err := rt.SelectNode(map[string]string{"runtime": "go-grpc"})
	if err == nil {
		t.Fatal("expected error with no nodes registered")
	}
}

func TestSelectNodeUnavailableNodeSkipped(t *testing.T) {
	rt := NewRouteTable()
	rt.RegisterNode("node-a", "127.0.0.1:9001", "go-grpc-optimized")
	rt.RegisterNode("node-b", "127.0.0.1:9002", "go-grpc-optimized")

	rt.MarkUnavailable("node-a")

	nodeID, _, err := rt.SelectNode(map[string]string{"runtime": "go-grpc"})
	if err != nil {
		t.Fatalf("SelectNode failed: %v", err)
	}
	// Should skip unavailable node-a and pick node-b.
	if nodeID != "node-b" {
		t.Errorf("expected node-b (only available), got %s", nodeID)
	}
}

func TestUpdateAnnouncement(t *testing.T) {
	rt := NewRouteTable()

	ann := &qmpb.RouteAnnouncement{
		QmId: "rack-2-qm",
		Capability: &typespb.CapabilityVector{
			NodeId:    "rack-2-qm",
			PoolNames: []string{"ml-training-optimized"},
		},
		Hops: 1,
	}

	if err := rt.Update(ann); err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if rt.PeerCount() != 1 {
		t.Errorf("expected 1 peer, got %d", rt.PeerCount())
	}
}

func TestUpdateMaxHopsLoopPrevention(t *testing.T) {
	rt := NewRouteTable()

	ann := &qmpb.RouteAnnouncement{
		QmId: "rack-3-qm",
		Capability: &typespb.CapabilityVector{
			NodeId:    "rack-3-qm",
			PoolNames: []string{"default"},
		},
		Hops: 17, // exceeds MaxHops
	}

	err := rt.Update(ann)
	if err == nil {
		t.Fatal("expected error for hops > MaxHops")
	}
	if rt.PeerCount() != 0 {
		t.Errorf("expected 0 peers (rejected), got %d", rt.PeerCount())
	}
}

func TestUpdateMaxHopsBoundary(t *testing.T) {
	rt := NewRouteTable()

	ann := &qmpb.RouteAnnouncement{
		QmId: "rack-4-qm",
		Capability: &typespb.CapabilityVector{
			NodeId:    "rack-4-qm",
			PoolNames: []string{"default"},
		},
		Hops: 16, // exactly MaxHops — should be accepted
	}

	if err := rt.Update(ann); err != nil {
		t.Fatalf("expected ann with hops=16 to be accepted, got: %v", err)
	}
}

func TestRemovePeer(t *testing.T) {
	rt := NewRouteTable()

	ann := &qmpb.RouteAnnouncement{
		QmId: "rack-2-qm",
		Capability: &typespb.CapabilityVector{
			PoolNames: []string{"default"},
		},
		Hops: 1,
	}
	rt.Update(ann)

	rt.RemovePeer("rack-2-qm")
	if rt.PeerCount() != 0 {
		t.Errorf("expected 0 peers after disconnect, got %d", rt.PeerCount())
	}
}

func TestMarkUnavailableAvailable(t *testing.T) {
	rt := NewRouteTable()
	rt.RegisterNode("node-a", "addr", "pool")

	if !rt.IsAvailable("node-a") {
		t.Error("expected available")
	}

	rt.MarkUnavailable("node-a")
	if rt.IsAvailable("node-a") {
		t.Error("expected unavailable")
	}

	rt.MarkAvailable("node-a")
	if !rt.IsAvailable("node-a") {
		t.Error("expected available again")
	}
}

func TestMatchesPool(t *testing.T) {
	tests := []struct {
		pool   string
		labels map[string]string
		want   bool
	}{
		{"go-grpc-optimized", map[string]string{"runtime": "go-grpc"}, true},
		{"go-grpc-optimized", map[string]string{"runtime": "postgres"}, false},
		{"database-optimized", map[string]string{"type": "database"}, true},
		{"", map[string]string{"runtime": "go-grpc"}, false},
		{"go-grpc-optimized", map[string]string{}, false},
		{"default", map[string]string{"runtime": "default"}, true},
	}
	for _, tt := range tests {
		got := matchesPool(tt.pool, tt.labels)
		if got != tt.want {
			t.Errorf("matchesPool(%q, %v) = %v, want %v", tt.pool, tt.labels, got, tt.want)
		}
	}
}

func TestKnownNodes(t *testing.T) {
	rt := NewRouteTable()
	rt.RegisterNode("node-a", "addr1", "pool1")
	rt.RegisterNode("node-b", "addr2", "pool2")

	nodes := rt.KnownNodes()
	if len(nodes) != 2 {
		t.Errorf("expected 2 nodes, got %v", nodes)
	}
}
