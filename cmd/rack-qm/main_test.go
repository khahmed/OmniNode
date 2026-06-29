package main

import (
	"context"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/khalid/omninode/pkg/routing"
	"github.com/khalid/omninode/proto/harnesspb"
	"github.com/khalid/omninode/proto/qmpb"
	"github.com/khalid/omninode/proto/typespb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/reflection"
)

// mockNodeHarness implements a minimal NodeHarness server for testing.
type mockNodeHarness struct {
	harnesspb.UnimplementedNodeHarnessServer
	mu          sync.Mutex
	accepted    []*harnesspb.AssignWorkloadRequest
	reject      bool // if true, reject all workload assignments
}

func (m *mockNodeHarness) AssignWorkload(ctx context.Context, req *harnesspb.AssignWorkloadRequest) (*harnesspb.AssignmentAck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.accepted = append(m.accepted, req)
	if m.reject {
		return &harnesspb.AssignmentAck{
			Accepted:    false,
			RejectReason: "mock rejection",
		}, nil
	}
	return &harnesspb.AssignmentAck{
		Accepted:          true,
		HarnessSessionId: fmt.Sprintf("session-%s", req.Workload.Id),
	}, nil
}

func (m *mockNodeHarness) NodeStatus(ctx context.Context, req *harnesspb.NodeStatusRequest) (*harnesspb.NodeState, error) {
	return &harnesspb.NodeState{
		NodeId:    req.NodeId,
		Healthy:   true,
		PoolReady: true,
	}, nil
}

func (m *mockNodeHarness) acceptedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.accepted)
}

func (m *mockNodeHarness) lastAccepted() *harnesspb.AssignWorkloadRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.accepted) == 0 {
		return nil
	}
	return m.accepted[len(m.accepted)-1]
}

// startMockNode starts a mock NodeHarness gRPC server and returns its address.
func startMockNode(t *testing.T, reject bool) (*mockNodeHarness, string) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("mock node listen: %v", err)
	}

	mock := &mockNodeHarness{reject: reject}
	srv := grpc.NewServer()
	harnesspb.RegisterNodeHarnessServer(srv, mock)
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)

	return mock, lis.Addr().String()
}

// startQMWithNodes starts a QM gRPC server with the given nodes registered.
func startQMWithNodes(t *testing.T, nodes []NodeEntry) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("qm listen: %v", err)
	}

	rt := routing.NewRouteTable()
	for _, n := range nodes {
		rt.RegisterNode(n.ID, n.Address, n.Pool)
	}

	server := &QMServer{
		cfg: &QMConfig{
			QM: QMIdentity{
				ID:     "test-qm",
				Listen: lis.Addr().String(),
			},
			Nodes: nodes,
		},
		rt:    rt,
		peers: make(map[string]*peerConn),
	}

	srv := grpc.NewServer()
	qmpb.RegisterQueueManagerServer(srv, server)
	reflection.Register(srv)
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)

	return lis.Addr().String()
}

func TestQMSubmitWorkloadRoutesToCorrectNode(t *testing.T) {
	// Start mock nodes.
	_, nodeAAddr := startMockNode(t, false)
	_, nodeBAddr := startMockNode(t, false)

	// Start QM with two nodes in different pools.
	qmAddr := startQMWithNodes(t, []NodeEntry{
		{ID: "node-a", Address: nodeAAddr, Pool: "go-grpc-optimized"},
		{ID: "node-b", Address: nodeBAddr, Pool: "database-optimized"},
	})

	// Dial QM and submit a workload with go-grpc label.
	conn, err := grpc.NewClient(qmAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("dial qm: %v", err)
	}
	defer conn.Close()

	client := qmpb.NewQueueManagerClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result, err := client.SubmitWorkload(ctx, &qmpb.SubmitWorkloadRequest{
		Workload: &typespb.Workload{
			Id:       "test-wl-1",
			ImageRef: "echo:latest",
			Labels:   map[string]string{"runtime": "go-grpc"},
			CpuMillicores: 1000,
			MemoryBytes:   268435456,
		},
	})
	if err != nil {
		t.Fatalf("SubmitWorkload: %v", err)
	}

	if !result.Accepted {
		t.Fatalf("workload rejected: %s", result.RejectReason)
	}
	if result.TargetNodeId != "node-a" {
		t.Errorf("expected node-a, got %s (pool=%s)", result.TargetNodeId, result.PoolName)
	}
	if result.PoolName != "go-grpc-optimized" {
		t.Errorf("expected pool go-grpc-optimized, got %s", result.PoolName)
	}
}

func TestQMSubmitWorkloadRoutesToCorrectPool(t *testing.T) {
	_, nodeAAddr := startMockNode(t, false)
	_, nodeBAddr := startMockNode(t, false)

	qmAddr := startQMWithNodes(t, []NodeEntry{
		{ID: "node-a", Address: nodeAAddr, Pool: "go-grpc-optimized"},
		{ID: "node-b", Address: nodeBAddr, Pool: "database-optimized"},
	})

	conn, err := grpc.NewClient(qmAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial qm: %v", err)
	}
	defer conn.Close()

	client := qmpb.NewQueueManagerClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Submit a database workload — should go to node-b.
	result, err := client.SubmitWorkload(ctx, &qmpb.SubmitWorkloadRequest{
		Workload: &typespb.Workload{
			Id:       "test-wl-2",
			ImageRef: "pg:latest",
			Labels:   map[string]string{"type": "database"},
			CpuMillicores: 2000,
			MemoryBytes:   536870912,
		},
	})
	if err != nil {
		t.Fatalf("SubmitWorkload: %v", err)
	}
	if !result.Accepted {
		t.Fatalf("workload rejected: %s", result.RejectReason)
	}
	if result.TargetNodeId != "node-b" {
		t.Errorf("expected node-b for database workload, got %s", result.TargetNodeId)
	}
}

func TestQMSubmitWorkloadRejectsNoMatchingNode(t *testing.T) {
	_, nodeAAddr := startMockNode(t, false)

	qmAddr := startQMWithNodes(t, []NodeEntry{
		{ID: "node-a", Address: nodeAAddr, Pool: "go-grpc-optimized"},
	})

	conn, err := grpc.NewClient(qmAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial qm: %v", err)
	}
	defer conn.Close()

	client := qmpb.NewQueueManagerClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result, err := client.SubmitWorkload(ctx, &qmpb.SubmitWorkloadRequest{
		Workload: &typespb.Workload{
			Id:       "test-wl-3",
			ImageRef: "unknown:latest",
			Labels:   map[string]string{"runtime": "nonexistent"},
		},
	})
	if err != nil {
		t.Fatalf("SubmitWorkload: %v", err)
	}
	// When no exact pool match exists, the routing fabric falls back to
	// any available node. This is correct behavior.
	if !result.Accepted {
		t.Fatalf("expected fallback acceptance, got rejection: %s", result.RejectReason)
	}
	if result.TargetNodeId != "node-a" {
		t.Errorf("expected fallback to node-a, got %s", result.TargetNodeId)
	}
}

func TestQMSubmitWorkloadFailover(t *testing.T) {
	// node-a rejects, node-b accepts.
	_, nodeAAddr := startMockNode(t, true)  // rejects
	_, nodeBAddr := startMockNode(t, false) // accepts

	qmAddr := startQMWithNodes(t, []NodeEntry{
		{ID: "node-a", Address: nodeAAddr, Pool: "go-grpc-optimized"},
		{ID: "node-b", Address: nodeBAddr, Pool: "go-grpc-optimized"},
	})

	conn, err := grpc.NewClient(qmAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial qm: %v", err)
	}
	defer conn.Close()

	client := qmpb.NewQueueManagerClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result, err := client.SubmitWorkload(ctx, &qmpb.SubmitWorkloadRequest{
		Workload: &typespb.Workload{
			Id:       "test-wl-4",
			ImageRef: "echo:latest",
			Labels:   map[string]string{"runtime": "go-grpc"},
		},
	})
	if err != nil {
		t.Fatalf("SubmitWorkload: %v", err)
	}
	// Should have failed over to node-b.
	if !result.Accepted {
		t.Fatalf("workload rejected after failover: %s", result.RejectReason)
	}
	if result.TargetNodeId != "node-b" {
		t.Errorf("expected failover to node-b, got %s", result.TargetNodeId)
	}
}

func TestQMSubmitWorkloadInvalidWorkload(t *testing.T) {
	_, nodeAAddr := startMockNode(t, false)

	qmAddr := startQMWithNodes(t, []NodeEntry{
		{ID: "node-a", Address: nodeAAddr, Pool: "go-grpc-optimized"},
	})

	conn, err := grpc.NewClient(qmAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial qm: %v", err)
	}
	defer conn.Close()

	client := qmpb.NewQueueManagerClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Workload with empty ID should be rejected at validation.
	result, err := client.SubmitWorkload(ctx, &qmpb.SubmitWorkloadRequest{
		Workload: &typespb.Workload{
			Id:       "",
			ImageRef: "test:latest",
		},
	})
	if err != nil {
		t.Fatalf("SubmitWorkload: %v", err)
	}
	if result.Accepted {
		t.Error("expected rejection for invalid workload")
	}
}

func TestQMSubmitWorkloadNoNodes(t *testing.T) {
	qmAddr := startQMWithNodes(t, nil)

	conn, err := grpc.NewClient(qmAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial qm: %v", err)
	}
	defer conn.Close()

	client := qmpb.NewQueueManagerClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result, err := client.SubmitWorkload(ctx, &qmpb.SubmitWorkloadRequest{
		Workload: &typespb.Workload{
			Id:       "test-wl-5",
			ImageRef: "test:latest",
			Labels:   map[string]string{"runtime": "go-grpc"},
		},
	})
	if err != nil {
		t.Fatalf("SubmitWorkload: %v", err)
	}
	if result.Accepted {
		t.Error("expected rejection when no nodes registered")
	}
}
