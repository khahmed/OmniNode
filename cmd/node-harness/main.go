package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/khalid/omninode/pkg/benchmark"
	"github.com/khalid/omninode/pkg/canary"
	"github.com/khalid/omninode/pkg/cgroup"
	"github.com/khalid/omninode/pkg/ebpf"
	"github.com/khalid/omninode/pkg/harness"
	"github.com/khalid/omninode/pkg/knowledge"
	"github.com/khalid/omninode/pkg/oci"
	"github.com/khalid/omninode/pkg/policy"
	"github.com/khalid/omninode/pkg/sysctl"
	"github.com/khalid/omninode/pkg/workload"
	"github.com/khalid/omninode/pkg/workspace"
	"github.com/khalid/omninode/proto/harnesspb"
	"github.com/khalid/omninode/proto/typespb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

// NodeHarnessServer implements the gRPC NodeHarness service.
type NodeHarnessServer struct {
	harnesspb.UnimplementedNodeHarnessServer

	cfg      *HarnessConfig
	kb       *knowledge.KB
	ws       *workspace.Workspace
	policy   *policy.Engine
	verifier *canary.Verifier
	bmRunner *benchmark.Runner
	runtime  *oci.Runtime
	rollback *harness.RollbackManager

	poolConfig PoolConfig // the pool config assigned to this node
}

func main() {
	configPath := flag.String("config", "", "path to YAML config file (required)")
	flag.Parse()

	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "Usage: node-harness --config <path>")
		fmt.Fprintln(os.Stderr, "  --demo    enable demo mode")
		flag.PrintDefaults()
		os.Exit(1)
	}

	cfg, err := LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	log.Printf("OmniNode Harness starting — node=%s pool=%s listen=%s", cfg.NodeID, cfg.Pool, cfg.ListenAddress)

	// --- Initialize subsystems ---

	// 1. Workspace
	ws, err := workspace.New(cfg.WorkspaceRoot)
	if err != nil {
		log.Fatalf("workspace: %v", err)
	}
	if err := ws.Init(); err != nil {
		log.Printf("workspace init (non-fatal): %v", err)
	}
	log.Printf("workspace ready at %s", cfg.WorkspaceRoot)

	// 2. Knowledge Base
	kb, err := knowledge.Open(cfg.KnowledgeDB)
	if err != nil {
		log.Fatalf("knowledge: %v", err)
	}
	defer kb.Close()

	// Bootstrap KB from runbooks directory.
	if err := kb.Bootstrap(cfg.RunbooksDir + "/_index.yaml"); err != nil {
		log.Printf("knowledge bootstrap (non-fatal): %v", err)
	}
	log.Printf("knowledge base ready at %s", cfg.KnowledgeDB)

	// 3. Policy engine
	pol, err := policy.New(cfg.PolicyDir)
	if err != nil {
		log.Printf("policy engine (non-fatal): %v — running without policy checks", err)
		pol = nil
	} else {
		log.Printf("policy engine ready with %d rules", len(cfg.PolicyDir))
	}

	// 4. Warm pool: apply sysctl + cgroup
	poolCfg := cfg.PoolConfigs[cfg.Pool]
	cacheDir := cfg.imageCacheDir()

	if len(poolCfg.Sysctl) > 0 {
		params := make([]sysctl.Param, len(poolCfg.Sysctl))
		for i, p := range poolCfg.Sysctl {
			params[i] = sysctl.Param{Key: p.Key, Value: p.Value}
		}
		if err := sysctl.Apply(params); err != nil {
			log.Printf("sysctl apply (non-fatal): %v", err)
		} else {
			log.Printf("sysctl: applied %d parameters for pool %q", len(params), cfg.Pool)
		}
	}

	cgPath := fmt.Sprintf("omninode/%s", cfg.NodeID)
	if poolCfg.CGroup.CPUMillicores > 0 || poolCfg.CGroup.MemoryBytes > 0 {
		if err := cgroup.Apply(cgPath, cgroup.Config{
			CPUMillicores: poolCfg.CGroup.CPUMillicores,
			MemoryBytes:   poolCfg.CGroup.MemoryBytes,
		}); err != nil {
			log.Printf("cgroup apply (non-fatal): %v", err)
		} else {
			log.Printf("cgroup: applied limits at %s", cgPath)
		}
	}

	// 5. Pre-pool images for the warm pool (non-blocking).
	if len(poolCfg.Images) > 0 {
		go oci.PrePullImages(context.Background(), cacheDir, poolCfg.Images)
	}

	// 6. Create remaining subsystems
	verifier := canary.New()
	bmRunner := benchmark.New()
	runt := oci.New()
	rm := harness.NewRollbackManager()

	// 7. Start gRPC server
	lis, err := net.Listen("tcp", cfg.ListenAddress)
	if err != nil {
		log.Fatalf("listen %s: %v", cfg.ListenAddress, err)
	}

	srv := grpc.NewServer()
	harnessSrv := &NodeHarnessServer{
		cfg:        cfg,
		kb:         kb,
		ws:         ws,
		policy:     pol,
		verifier:   verifier,
		bmRunner:   bmRunner,
		runtime:    runt,
		rollback:   rm,
		poolConfig: poolCfg,
	}
	harnesspb.RegisterNodeHarnessServer(srv, harnessSrv)
	reflection.Register(srv)

	go func() {
		log.Printf("gRPC server listening on %s", cfg.ListenAddress)
		if err := srv.Serve(lis); err != nil {
			log.Fatalf("grpc serve: %v", err)
		}
	}()

	// 8. Wait for shutdown signal
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	log.Printf("received signal %v — shutting down", sig)
	srv.GracefulStop()
}

// AssignWorkload handles a workload assignment from the Queue Manager.
func (s *NodeHarnessServer) AssignWorkload(ctx context.Context, req *harnesspb.AssignWorkloadRequest) (*harnesspb.AssignmentAck, error) {
	wl := workload.New(
		req.Workload.Id,
		req.Workload.ImageRef,
		req.Workload.Labels,
		req.Workload.CpuMillicores,
		req.Workload.MemoryBytes,
	)

	log.Printf("[assign] workload %s (%s) labels=%v", wl.Id, wl.ImageRef, wl.Labels)

	if err := wl.Validate(); err != nil {
		log.Printf("[assign] validation failed: %v", err)
		return &harnesspb.AssignmentAck{
			Accepted:    false,
			RejectReason: fmt.Sprintf("validation: %v", err),
		}, nil
	}

	// Run the optimization flow in a goroutine so we return the ACK quickly.
	go s.optimizeAndRun(ctx, wl)

	return &harnesspb.AssignmentAck{
		Accepted:          true,
		HarnessSessionId: fmt.Sprintf("%s-%d", wl.Id, time.Now().Unix()),
	}, nil
}

// NodeStatus returns the current state of this node.
func (s *NodeHarnessServer) NodeStatus(ctx context.Context, req *harnesspb.NodeStatusRequest) (*harnesspb.NodeState, error) {
	return &harnesspb.NodeState{
		NodeId:        s.cfg.NodeID,
		CurrentPool:   s.cfg.Pool,
		PoolReady:     true,
		RunningWorkloads: 0, // simplified
		Healthy:       true,
	}, nil
}

// optimizeAndRun implements the full optimization flow for a workload.
func (s *NodeHarnessServer) optimizeAndRun(ctx context.Context, wl *workload.Workload) {
	log.Printf("[run] starting optimization for %s", wl.Id)

	// 1. Query Knowledge Base for a matching runbook.
	runbook := s.kb.Query(wl.Labels, s.cfg.NodeID)
	if runbook == nil {
		log.Printf("[run] no matching runbook for %s — running without optimization", wl.Id)
		s.runWorkload(ctx, wl, nil)
		return
	}
	log.Printf("[run] found runbook %q (score: labels match)", runbook.ID)

	// 2. OPA policy check (if engine is available).
	if s.policy != nil {
		action := fmt.Sprintf("apply-%s", runbook.ID)
		allowed, reason, err := s.policy.Evaluate(*wl, action)
		if err != nil {
			log.Printf("[run] policy error: %v — denying by default", err)
			s.runWorkload(ctx, wl, nil)
			return
		}
		if !allowed {
			log.Printf("[run] policy denied: %s — running without optimization", reason)
			s.runWorkload(ctx, wl, nil)
			return
		}
		log.Printf("[run] policy allowed: %s", runbook.ID)
	}

	// 3. Snapshot current state for rollback.
	rm := harness.NewRollbackManager()

	// Snapshot sysctl keys that will be changed.
	sysctlKeys := make([]string, len(runbook.SysctlPatch))
	for i, p := range runbook.SysctlPatch {
		sysctlKeys[i] = p.Key
	}
	if err := rm.SnapshotSysctl(sysctlKeys); err != nil {
		log.Printf("[run] snapshot sysctl warning: %v", err)
	}
	cgPath := fmt.Sprintf("omninode/%s", s.cfg.NodeID)
	if err := rm.SnapshotCgroup(cgPath); err != nil {
		log.Printf("[run] snapshot cgroup warning: %v", err)
	}

	// 4. Apply runbook patches.
	if err := sysctl.Apply(runbook.SysctlPatch); err != nil {
		log.Printf("[run] sysctl apply failed: %v — rolling back", err)
		rm.Rollback()
		s.runWorkload(ctx, wl, nil)
		return
	}
	log.Printf("[run] applied %d sysctl patches", len(runbook.SysctlPatch))

	if runbook.CGroupPatch.CPUMillicores > 0 || runbook.CGroupPatch.MemoryBytes > 0 {
		if err := cgroup.Apply(cgPath, runbook.CGroupPatch); err != nil {
			log.Printf("[run] cgroup apply failed: %v — rolling back", err)
			rm.Rollback()
			s.runWorkload(ctx, wl, nil)
			return
		}
		log.Printf("[run] applied cgroup: cpu=%d mem=%d", runbook.CGroupPatch.CPUMillicores, runbook.CGroupPatch.MemoryBytes)
	}

	// 5. Compile and load eBPF if the runbook specifies one.
	var ebpfDetach func() error
	if runbook.EBPFSrc != "" {
		// Copy runbook assets to workspace.
		sessionDir, err := s.ws.CopyRunbookAssets(runbook.EBPFSrc, wl.Id)
		if err != nil {
			log.Printf("[run] copy assets: %v — continuing without eBPF", err)
		} else {
			// Try to compile.
			objPath, err := s.ws.CompileEBPF(sessionDir + "/xdp_sk_bypass.c")
			if err != nil {
				log.Printf("[run] eBPF compile: %v — continuing without eBPF", err)
			} else {
				// Verify with canary.
				if err := s.verifier.Verify(ctx, *wl, objPath); err != nil {
					log.Printf("[run] canary failed: %v — rolling back", err)
					rm.Rollback()
					s.kb.MarkCompromised(runbook.ID, s.cfg.NodeID)
					s.runWorkload(ctx, wl, nil)
					return
				}
				log.Printf("[run] canary passed for %s", objPath)

				// Load XDP.
				detach, err := ebpf.LoadXDP(objPath, "lo")
				if err != nil {
					log.Printf("[run] XDP load: %v — continuing without eBPF", err)
				} else {
					ebpfDetach = detach
					rm.AddCleanup(detach)
					log.Printf("[run] XDP eBPF loaded from %s", objPath)

					// Commit to workspace.
					if err := s.ws.Commit(fmt.Sprintf("apply %s for %s", runbook.ID, wl.Id)); err != nil {
						log.Printf("[run] workspace commit: %v", err)
					} else {
						log.Printf("[run] committed to workspace")
					}
				}
			}
		}
	}

	// 6. Commit rollpoint — optimization succeeded.
	rm.Commit()

	// 7. Run the workload.
	s.runWorkload(ctx, wl, runbook)

	// 8. Run a benchmark.
	bmCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	benchResult, err := s.bmRunner.Run(bmCtx, "localhost:50051", benchmark.RunOpts{
		Duration:    10 * time.Second,
		Concurrency: 10,
	})
	if err != nil {
		log.Printf("[run] benchmark: %v", err)
	} else {
		log.Printf("[run] benchmark results — p50=%.2fms p99=%.2fms throughput=%.1f rps (samples=%d)",
			benchResult.P50LatencyMs, benchResult.P99LatencyMs, benchResult.ThroughputRps, benchResult.SampleCount)
	}

	// 9. Clean up eBPF if loaded.
	if ebpfDetach != nil {
		if err := ebpfDetach(); err != nil {
			log.Printf("[run] eBPF detach: %v", err)
		}
	}

	log.Printf("[run] completed for %s", wl.Id)
}

// runWorkload runs the workload container with the given runbook (or baseline if nil).
func (s *NodeHarnessServer) runWorkload(ctx context.Context, wl *workload.Workload, runbook *knowledge.Runbook) {
	log.Printf("[run] running workload %s — image=%s", wl.Id, wl.ImageRef)

	// Pull image with local OCI Layout cache.
	rootFS := fmt.Sprintf("/tmp/omninode/rootfs/%s", wl.Id)
	imgInfo, err := oci.PullCached(ctx, wl.ImageRef, rootFS, s.cfg.imageCacheDir())
	if err != nil {
		log.Printf("[run] pull %s: %v", wl.ImageRef, err)
		return
	}

	// Create OCI bundle with pool cgroup settings.
	bundleCfg := oci.BundleConfig{
		CPUMillicores: s.poolConfig.CGroup.CPUMillicores,
		MemoryBytes:   s.poolConfig.CGroup.MemoryBytes,
		EnableBPF:     true,
		UserNamespace: true, // enable defense-in-depth by default
	}
	if runbook != nil {
		bundleCfg.CPUMillicores = runbook.CGroupPatch.CPUMillicores
		bundleCfg.MemoryBytes = runbook.CGroupPatch.MemoryBytes
	}

	bundle, err := oci.CreateBundle(imgInfo, bundleCfg)
	if err != nil {
		log.Printf("[run] bundle creation: %v", err)
		return
	}

	// Try to run the container via runc.
	if err := s.runtime.Create(ctx, wl.Id, bundle); err != nil {
		log.Printf("[run] runc create: %v — workload lifecycle simulated", err)
		return
	}
	if err := s.runtime.Start(ctx, wl.Id); err != nil {
		log.Printf("[run] runc start: %v", err)
		return
	}
	log.Printf("[run] container %s running (entrypoint=%v)", wl.Id, imgInfo.Entrypoint)
}

// Ensure typespb.BenchmarkResult is used.
var _ = (*typespb.BenchmarkResult)(nil)
