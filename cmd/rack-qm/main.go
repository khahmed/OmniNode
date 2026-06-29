package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/khalid/omninode/pkg/routing"
	"github.com/khalid/omninode/pkg/workload"
	"github.com/khalid/omninode/proto/harnesspb"
	"github.com/khalid/omninode/proto/qmpb"
	"github.com/khalid/omninode/proto/typespb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/reflection"
)

// QMServer implements the QueueManager gRPC service.
type QMServer struct {
	qmpb.UnimplementedQueueManagerServer

	cfg    *QMConfig
	rt     *routing.RouteTable
	mu     sync.Mutex
	peers  map[string]*peerConn // connected peer QMs
}

type peerConn struct {
	addr   string
	stream qmpb.QueueManager_RouteExchangeClient
	cancel context.CancelFunc
}

func main() {
	configPath := flag.String("config", "", "path to YAML config file (required)")
	flag.Parse()

	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "Usage: rack-qm --config <path>")
		flag.PrintDefaults()
		os.Exit(1)
	}

	cfg, err := LoadQMConfig(*configPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	log.Printf("OmniNode Queue Manager starting — id=%s listen=%s", cfg.QM.ID, cfg.QM.Listen)

	// Initialize route table and register local nodes.
	rt := routing.NewRouteTable()
	for _, n := range cfg.Nodes {
		rt.RegisterNode(n.ID, n.Address, n.Pool)
		log.Printf("  registered node %s (%s) pool=%s", n.ID, n.Address, n.Pool)
	}

	server := &QMServer{
		cfg:   cfg,
		rt:    rt,
		peers: make(map[string]*peerConn),
	}

	// Start gRPC server.
	lis, err := net.Listen("tcp", cfg.QM.Listen)
	if err != nil {
		log.Fatalf("listen %s: %v", cfg.QM.Listen, err)
	}

	grpcSrv := grpc.NewServer()
	qmpb.RegisterQueueManagerServer(grpcSrv, server)
	reflection.Register(grpcSrv)

	// Connect to peer QMs.
	for _, peerAddr := range cfg.QM.Peers {
		go server.connectToPeer(peerAddr)
	}

	// Start stale peer cleanup.
	go server.stalePeerCleanup()

	go func() {
		log.Printf("gRPC server listening on %s", cfg.QM.Listen)
		if err := grpcSrv.Serve(lis); err != nil {
			log.Fatalf("grpc serve: %v", err)
		}
	}()

	// Wait for shutdown.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	log.Printf("received signal %v — shutting down", sig)
	grpcSrv.GracefulStop()
}

// SubmitWorkload routes a workload to the best-fit node.
func (s *QMServer) SubmitWorkload(ctx context.Context, req *qmpb.SubmitWorkloadRequest) (*qmpb.PlacementResult, error) {
	w := req.Workload
	if w == nil {
		return &qmpb.PlacementResult{
			Accepted:    false,
			RejectReason: "no workload provided",
		}, nil
	}

	wl := workload.New(w.Id, w.ImageRef, w.Labels, w.CpuMillicores, w.MemoryBytes)
	log.Printf("[route] workload %s labels=%v", wl.Id, wl.Labels)

	if err := wl.Validate(); err != nil {
		log.Printf("[route] validation failed: %v", err)
		return &qmpb.PlacementResult{
			Accepted:    false,
			RejectReason: fmt.Sprintf("validation: %v", err),
		}, nil
	}

	// Select best-fit node.
	nodeID, addr, err := s.rt.SelectNode(wl.Labels)
	if err != nil {
		log.Printf("[route] no node available for %s: %v", wl.Id, err)
		return &qmpb.PlacementResult{
			Accepted:    false,
			RejectReason: fmt.Sprintf("no matching node: %v", err),
			WorkloadId:  wl.Id,
		}, nil
	}

	// Try to assign the workload to the selected node.
	pool := s.rt.NodePool(nodeID)
	log.Printf("[route] selected node=%s pool=%s for workload=%s", nodeID, pool, wl.Id)

	assigned, err := s.assignToNode(ctx, nodeID, addr, w)
	if err != nil {
		log.Printf("[route] assignment to %s failed: %v — trying fallback", nodeID, err)
		s.rt.MarkUnavailable(nodeID)

		// Try fallback to any other available node.
		fallbackID, fallbackAddr, fbErr := s.rt.SelectNode(wl.Labels)
		if fbErr == nil && fallbackID != nodeID {
			log.Printf("[route] fallback to node=%s", fallbackID)
			assigned, err = s.assignToNode(ctx, fallbackID, fallbackAddr, w)
			if err != nil {
				log.Printf("[route] fallback also failed: %v", err)
				return &qmpb.PlacementResult{
					Accepted:    false,
					RejectReason: fmt.Sprintf("assignment failed: %v", err),
					WorkloadId:  wl.Id,
				}, nil
			}
		} else {
			return &qmpb.PlacementResult{
				Accepted:    false,
				RejectReason: fmt.Sprintf("assignment failed: %v", err),
				WorkloadId:  wl.Id,
			}, nil
		}
	}

	log.Printf("[route] workload %s placed on node=%s pool=%s", wl.Id, nodeID, pool)
	return &qmpb.PlacementResult{
		TargetNodeId: nodeID,
		PoolName:     pool,
		WorkloadId:   wl.Id,
		Accepted:     assigned,
	}, nil
}

// RouteExchange handles bidirectional capability streaming with peer QMs.
func (s *QMServer) RouteExchange(stream qmpb.QueueManager_RouteExchangeServer) error {
	// Receive announcements from the peer.
	for {
		ann, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			log.Printf("[route-exchange] receive error: %v", err)
			return err
		}

		if err := s.rt.Update(ann); err != nil {
			log.Printf("[route-exchange] update rejected: %v", err)
			continue
		}

		log.Printf("[route-exchange] received from %s (hops=%d pools=%v)",
			ann.QmId, ann.Hops, ann.Capability.PoolNames)

		// Acknowledge.
		if err := stream.Send(&qmpb.RouteUpdate{
			FromQmId:  s.cfg.QM.ID,
			Acknowledged: true,
		}); err != nil {
			return err
		}
	}
}

// connectToPeer dials a peer QM and starts the RouteExchange stream.
func (s *QMServer) connectToPeer(peerAddr string) {
	conn, err := grpc.NewClient(peerAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		log.Printf("[peer] connect to %s failed: %v", peerAddr, err)
		return
	}
	defer conn.Close()

	client := qmpb.NewQueueManagerClient(conn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stream, err := client.RouteExchange(ctx)
	if err != nil {
		log.Printf("[peer] route exchange with %s failed: %v", peerAddr, err)
		return
	}

	s.mu.Lock()
	s.peers[peerAddr] = &peerConn{
		addr:   peerAddr,
		stream: stream,
		cancel: cancel,
	}
	s.mu.Unlock()

	log.Printf("[peer] connected to %s", peerAddr)

	// Send periodic capability announcements.
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ann := &qmpb.RouteAnnouncement{
				QmId: s.cfg.QM.ID,
				Capability: &typespb.CapabilityVector{
					NodeId:    s.cfg.QM.ID,
					PoolNames: s.collectLocalPools(),
				},
				Hops: 0,
			}
			if err := stream.Send(ann); err != nil {
				log.Printf("[peer] send to %s failed: %v", peerAddr, err)
				s.rt.RemovePeer(peerAddr)
				return
			}
		}
	}
}

// assignToNode calls NodeHarness.AssignWorkload on the target node.
func (s *QMServer) assignToNode(ctx context.Context, nodeID, addr string, w *typespb.Workload) (bool, error) {
	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithBlock(),
	)
	if err != nil {
		return false, fmt.Errorf("dial %s: %w", addr, err)
	}
	defer conn.Close()

	client := harnesspb.NewNodeHarnessClient(conn)
	ack, err := client.AssignWorkload(ctx, &harnesspb.AssignWorkloadRequest{
		Workload:  w,
		FromQmId: s.cfg.QM.ID,
	})
	if err != nil {
		return false, fmt.Errorf("assign to %s: %w", nodeID, err)
	}
	if !ack.Accepted {
		return false, fmt.Errorf("node %s rejected: %s", nodeID, ack.RejectReason)
	}
	return true, nil
}

// collectLocalPools returns the pool names of all registered nodes.
func (s *QMServer) collectLocalPools() []string {
	pools := make(map[string]bool)
	for _, n := range s.cfg.Nodes {
		if n.Pool != "" {
			pools[n.Pool] = true
		}
	}
	uniq := make([]string, 0, len(pools))
	for p := range pools {
		uniq = append(uniq, p)
	}
	return uniq
}

// stalePeerCleanup periodically removes peers that haven't sent updates.
func (s *QMServer) stalePeerCleanup() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		stale := s.rt.StalePeers()
		for _, peerID := range stale {
			log.Printf("[cleanup] removing stale peer %s", peerID)
			s.rt.RemovePeer(peerID)
		}
	}
}
