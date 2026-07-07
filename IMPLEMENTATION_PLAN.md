# Implementation Plan: OmniNode

> Produced from iterative design review (2026-06-28).
> All phases A–F implemented as of 2026-07-01.
> See `Project_OmniNode-PRD.md` for the full product vision.

## Build Order & Dependencies

The plan is organized into 6 phases, each producing testable artifacts. Phases A–C are build dependencies; D–F can partially overlap.

```
A (Foundation) ─────────► C (Routing)
       │                        │
       ▼                        ▼
B (Harness) ──────────────► E (Integration) ──► F (Safety)
       │                              │
       ▼                              ▼
D (CLI) ────────────────────────► omnictl
```

---

## Phase A: Foundation

**Goal:** Shared types, protos, build tooling — the skeleton everything plugs into.

### A.1: Repository structure

```
omninode/
├── proto/                    # Protobuf definitions
│   ├── qm.proto              #  QM ↔ QM routing protocol
│   ├── harness.proto          #  QM ↔ Node handoff + status
│   └── types.proto            #  Shared types (Workload, Capability, Route)
├── pkg/
│   ├── workload/              # Workload type, labels, validation
│   ├── capability/            # Capability vector type + matching logic
│   ├── oci/                   # OCI bundle generation, runc lifecycle
│   ├── sysctl/                # Apply/revert sysctl parameters
│   ├── cgroup/                # Apply/revert cgroup limits
│   ├── ebpf/                  # XDP program compilation + loading
│   ├── knowledge/             # sqlite-vec query interface
│   ├── policy/                # OPA rego evaluation
│   ├── workspace/             # Code Gen Workspace (scratch dir + git)
│   ├── canary/                # Canary isolation + verification
│   └── benchmark/             # gRPC benchmark runner
├── cmd/
│   ├── rack-qm/               # Queue Manager binary
│   ├── node-harness/          # Node harness binary
│   └── omnictl/               # CLI tool
├── runbooks/                  # Pre-seeded Git Knowledge Base
│   ├── go-grpc-xdp-opt/       # XDP bypass runbook
│   ├── db-io-tuning/          # Database I/O tuning runbook (stub)
│   └── _index.yaml            # Label → runbook mapping
├── demo/                      # Demo scripts and configs
├── eBPF/
│   ├── xdp_sk_bypass.c        # XDP socket bypass program (C)
│   └── Makefile               # clang -target bpf build
├── Makefile                   # Top-level build orchestration
└── go.mod
```

### A.2: Protobuf contracts

**`proto/types.proto`:**
```protobuf
message Workload {
  string id = 1;
  string image_ref = 2;       // OCI image reference
  map<string, string> labels = 3;  // e.g. runtime: go-grpc
  int32 cpu_millicores = 4;
  int64 memory_bytes = 5;
}

message CapabilityVector {
  string node_id = 1;
  repeated string pool_names = 2;  // ["go-grpc-optimized"]
  // Extended in Phase C with path attributes, metrics
}

message BenchmarkResult {
  double p50_latency_ms = 1;
  double p99_latency_ms = 2;
  double throughput_rps = 3;
  int32 sample_count = 4;
}
```

**`proto/qm.proto`** (routing fabric):
```protobuf
service QueueManager {
  // QM-to-QM: stream capability advertisements
  rpc RouteExchange(stream RouteAnnouncement) returns (stream RouteUpdate);
  // Submit workload for placement decision
  rpc SubmitWorkload(Workload) returns (PlacementResult);
}

message RouteAnnouncement {
  string qm_id = 1;
  CapabilityVector capability = 2;
}

message PlacementResult {
  string target_node_id = 1;
  string pool_name = 2;
  BenchmarkResult baseline = 3;  // pre-optimization benchmark
}
```

**`proto/harness.proto`** (QM → Node handoff):
```protobuf
service NodeHarness {
  // QM assigns workload to this node
  rpc AssignWorkload(Workload) returns (AssignmentAck);
  // QM queries node status (pool readiness, health)
  rpc NodeStatus(NodeId) returns (NodeState);
}

message AssignmentAck {
  bool accepted = 1;
  string harness_session_id = 2;
}

message NodeState {
  string node_id = 1;
  string current_pool = 2;
  bool pool_ready = 3;
  int32 running_workloads = 4;
}
```

### A.3: Build tooling

```makefile
# Makefile targets
proto:          # buf generate or protoc + protoc-gen-go
ebpf:           # clang -target bpf -O2 -c eBPF/*.c -o eBPF/*.o
bin: proto ebpf # go build ./cmd/...
test:           # go test ./pkg/...
demo: bin       # bootstrap + run demo scenario
```

### A.4: Shared Go types (package skeletons)

- `pkg/workload/`: `type Workload struct { ID, ImageRef string; Labels map[string]string; CPU int64; Memory int64 }` with `Validate()` and `PoolMatch(labels []string) bool`.
- `pkg/capability/`: `type Vector struct { NodeID string; PoolNames []string; UpdatedAt time.Time }` with `Matches(labels map[string]string) bool` — checks if a workload's labels match the pool's persona.

### A.5: Deliverables

| Artifact | Description |
|---|---|
| `proto/*.pb.go` | Generated gRPC types and service stubs |
| `pkg/workload/workload.go` | Workload type + validation |
| `pkg/capability/capability.go` | Capability vector + matching |
| `Makefile` | Working `make proto`, `make ebpf`, `make bin` |
| `go.mod` | Dependencies pinned |

---

## Phase B: Node Harness

**Goal:** A running node that can register with a QM, apply/remove warm pool configs, retrieve runbooks, compile eBPF, and run containers.

### B.1: OCI Bundle + runc lifecycle (`pkg/oci/`)

```go
type Bundle struct {
    RootFS string      // path to extracted rootfs
    Config oci.Spec    // runtime-spec config.json
}

type Runtime struct {
    StateDir string    // /run/omninode/runc
}

func (r *Runtime) Create(ctx context.Context, id string, bundle *Bundle) error
func (r *Runtime) Start(ctx context.Context, id string) error
func (r *Runtime) Stop(ctx context.Context, id string) error
func (r *Runtime) Delete(ctx context.Context, id string) error
```

- On `Create`, generate `config.json` with:
  - Linux capabilities: `CAP_NET_ADMIN`, `CAP_BPF` (for XDP loading from inside container)
  - Cgroup resources from pool config
  - Network namespace (default isolation)
- Wrap `runc` binary calls via `os/exec` + JSON state polling.

### B.2: Warm pool management (`pkg/sysctl/`, `pkg/cgroup/`)

```go
// pkg/sysctl/sysctl.go
type Param struct{ Key, Value string }
func Apply(params []Param) error         // sysctl -w key=value
type Snapshot map[string]string
func Save() (Snapshot, error)            // read current values
func (s Snapshot) Restore() error        // sysctl -w for each saved pair

// pkg/cgroup/cgroup.go
type Config struct {
    CPUMillicores int64
    MemoryBytes   int64
}
func Apply(path string, cfg Config) error   // write to cgroupfs
func Reset(path string) error               // reset to default
```

Pool definitions live in a Go map at startup:

```go
var PoolConfigs = map[string]struct {
    Sysctl []sysctl.Param
    CGroup cgroup.Config
    EBPF   string  // path to compiled .o file
}{
    "go-grpc-optimized": {
        Sysctl: []sysctl.Param{
            {"net.core.somaxconn", "8192"},
            {"net.ipv4.tcp_tw_reuse", "1"},
        },
        CGroup: cgroup.Config{CPUMillicores: 2000, MemoryBytes: 512 * 1024 * 1024},
        EBPF:   "eBPF/xdp_sk_bypass.o",
    },
    "database-optimized": {
        Sysctl: []sysctl.Param{
            {"vm.dirty_ratio", "40"},
            {"vm.dirty_background_ratio", "10"},
        },
        CGroup: cgroup.Config{CPUMillicores: 4000, MemoryBytes: 2 * 1024 * 1024 * 1024},
    },
}
```

### B.3: eBPF compilation + loading (`pkg/ebpf/`, `eBPF/`)

**`eBPF/xdp_sk_bypass.c`** — a minimal XDP program that redirects UDP to a userspace socket:
```c
#include <linux/bpf.h>
#include <bpf/bpf_helpers.h>

struct {
    __uint(type, BPF_MAP_TYPE_XSKMAP);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, __u32);
} xsks_map SEC(".maps");

SEC("xdp")
int xdp_sock_prog(struct xdp_md *ctx) {
    return bpf_redirect_map(&xsks_map, ctx->rx_queue_index, XDP_PASS);
}
char _license[] SEC("license") = "GPL";
```

**`pkg/ebpf/compiler.go`:**
```go
// Compile takes a C source file path, returns path to compiled .o
func Compile(src string, opts CompileOpts) (string, error)
```

Uses `clang -O2 -target bpf -c src -o out.o`. Runs inside the Code Gen Workspace.

**`pkg/ebpf/loader.go`:**
```go
// Load attaches an XDP program from a compiled .o to the given interface
func LoadXDP(elfPath string, iface string) (func() error, error)
// Returns a cleanup func (detach the program) — used for rollback
```

Uses `cilium/ebpf` to load the ELF and attach via `link.AttachXDP`. Stores the `link.Link` handle in a map for cleanup.

### B.4: Code Generation Workspace (`pkg/workspace/`)

```go
type Workspace struct {
    Root string   // /var/omninode/workspace
}

func (w *Workspace) Init() error                          // git init
func (w *Workspace) CopyRunbookAssets(runbookPath string) error  // copy src to scratch
func (w *Workspace) CompileEBPF(src string) (string, error)     // clang within workspace
func (w *Workspace) Commit(msg string) error                     // git add + git commit
func (w *Workspace) Log() ([]CommitEntry, error)                // git log --oneline
```

The workspace is initialized once at node boot. Each optimization session creates a subdirectory named `<workload-id>-<timestamp>/`.

### B.5: Knowledge Base retrieval (`pkg/knowledge/`)

```go
type KB struct {
    db *sql.DB   // sqlite with sqlite-vec extension
}

func Open(path string) (*KB, error)

// Query finds the best-matching runbook for a workload's labels
func (kb *KB) Query(labels map[string]string) (*Runbook, float64, error)
// Returns (runbook, similarity_score, error)
// If similarity < threshold (0.6), returns nil — no match

type Runbook struct {
    ID          string
    Title       string
    Description string
    Labels      map[string]string
    Path        string           // filesystem path to runbook directory
    EBPFSrc     string           // relative path to eBPF C source
    SysctlPatch []sysctl.Param
    CGroupPatch cgroup.Config
}
```

**Bootstrap script** (`demo/bootstrap-kb.go` or run as `make demo-bootstrap`):
- Reads `runbooks/_index.yaml` to discover runbooks
- Parses each runbook's metadata
- Creates text embeddings of the runbook description + labels (using a simple TF-IDF or hash-based embedding — no ML model needed for the demo)
- Inserts into sqlite-vec
- Copies runbook assets to a node-accessible path

Fallback: if no runbook matches (similarity < threshold), the harness logs the gap and skips optimization. This satisfies the PRD's deterministic escrow requirement in spirit.

### B.6: OPA policy gate (`pkg/policy/`)

```go
type PolicyEngine struct{}

// Evaluate runs rego policy against a workload + proposed action
func (e *PolicyEngine) Evaluate(workload workload.Workload, action string) (bool, string, error)
// Returns (allowed, reason, error)
```

**`runbooks/policy/mutation.rego`:**
```rego
package omninode.mutation

default allow = false

# Only allow XDP bypass for go-grpc workloads
allow {
    input.workload.labels["runtime"] == "go-grpc"
    input.action == "apply-xdp-bypass"
}

# Only allow sysctl tuning for known pools
allow {
    input.workload.labels["pool"] == input.action
}

# Deny with reason
deny[reason] {
    not allow
    reason := sprintf("no mutation policy for workload runtime=%q action=%q", [input.workload.labels["runtime"], input.action])
}
```

OPA is invoked as a library (`github.com/open-policy-agent/opa/rego`) — no sidecar, no HTTP call.

### B.7: Canary verification (`pkg/canary/`)

```go
type Verifier struct{}

// VerifyCreate creates an isolated network namespace, runs the workload,
// attaches the eBPF program, and runs a health check
func (v *Verifier) Verify(workload workload.Workload, ebpfObj string) error

// Steps:
// 1. Create network namespace (netns)
// 2. Create veth pair: host <-> netns
// 3. Move one end to netns
// 4. Run workload in netns (runc in isolated cgroup)
// 5. Attach XDP program to veth host end
// 6. Run health check: send gRPC request, expect response within 100ms
// 7. On pass: return nil (proceed to production apply)
// 8. On fail: clean up, return error (trigger rollback)
```

### B.8: Benchmark runner (`pkg/benchmark/`)

```go
type Runner struct{}

// RunBenchmark executes grpcurl/ghz against the workload's gRPC endpoint
// and returns latency statistics
func (r *Runner) Run(ctx context.Context, target string, duration time.Duration, concurrency int) (*BenchmarkResult, error)
```

Uses `ghz` as a library (`github.com/bojand/ghz`) or wraps the binary, sending unary gRPC requests and collecting p50/p99 latency and throughput.

### B.9: Harness main loop (`cmd/node-harness/main.go`)

The run loop:

```
Boot:
  1. Load node identity + pool assignment from config
  2. Initialize Knowledge Base (sqlite-vec, open DB)
  3. Initialize Workspace (git init if needed)
  4. Apply warm pool config (sysctl + cgroups)
  5. Register with QM (gRPC: NodeStatus + CapabilityVector)
  6. Start gRPC server for AssignWorkload RPC

Per workload assignment (AssignWorkload RPC handler):
  1. Pull OCI image → create OCI bundle
  2. Run baseline benchmark → BaselineResult
  3. Query Knowledge Base for matching runbook
  4. If no match → skip optimization, run workload with baseline config
  5. If match found:
     a. OPA: evaluate mutation policy
     b. If denied → skip, log reason
     c. If allowed → proceed
     d. Workspace: copy runbook assets, compile eBPF
     e. Canary: verify in isolated namespace
     f. If canary fails → rollback, mark runbook suspect
     g. Apply XDP bypass to workload
     h. Commit to workspace Git
  6. Run optimized benchmark → OptimizedResult
  7. Report PlacementResult back to QM (via streaming status)
  8. On workload completion: clean up, remove XDP program, destroy container

On crash/failure mid-optimization:
  1. Catch signal or detect heartbeat loss
  2. Rollback: remove XDP program, restore sysctl snapshot, reset cgroup
  3. Mark runbook as compromised in local KB (PRD §4.2)
```

### B.10: Deliverables

| Artifact | Description |
|---|---|
| `pkg/oci/` | OCI bundle generation + runc lifecycle |
| `pkg/sysctl/` | Sysctl apply/snapshot/restore |
| `pkg/cgroup/` | Cgroup limit apply/reset |
| `eBPF/xdp_sk_bypass.c` + `Makefile` | XDP eBPF source + build |
| `pkg/ebpf/` | Compile + load/cleanup |
| `pkg/workspace/` | Code Gen Workspace (scratchdir + git) |
| `pkg/knowledge/` | sqlite-vec query + bootstrap |
| `pkg/policy/` | OPA rego evaluation |
| `pkg/canary/` | Netns isolation + health check |
| `pkg/benchmark/` | gRPC latency measurement |
| `cmd/node-harness/main.go` | Boot + run loop |
| `cmd/node-harness/config.go` | Node config (pool, QM address, etc.) |

**Test strategy for Phase B:**
- Unit tests for each `pkg/` — mock the OS interface for sysctl/cgroup/runc calls
- Integration test: `make demo-bootstrap` + start harness + verify pool config applied
- eBPF compilation tested in CI (needs `clang` available)

---

## Phase C: Routing Fabric

**Goal:** A Queue Manager that accepts workloads, advertises capabilities, and routes to the right node.

### C.1: QM state machine (`cmd/rack-qm/main.go`)

```
Boot:
  1. Load config (node pool registry, peer QMs, listen address)
  2. Start gRPC server
  3. Connect to peer QMs (if any) via RouteExchange stream
  4. Wait for workload submissions

Per SubmitWorkload:
  1. Parse workload labels
  2. Match against known node capabilities (capability.Matches)
  3. Select best-fit node:
     - Prefer node in pool matching `runtime:` label
     - Fall back to least-loaded node
     - If no match, reject with "no capable node available"
  4. Call NodeHarness.AssignWorkload on selected node
  5. If node accepts → return PlacementResult
  6. If node rejects or times out → failover to next-best node

Per RouteExchange stream (with peer QM):
  1. Send local capability vector periodically (heartbeat every 5s)
  2. Receive peer capability vectors → update local route table
  3. For multi-QM topology: track path vectors for loop prevention
```

### C.2: Lightweight CVRP (`pkg/routing/`)

```go
type RouteTable struct {
    mu    sync.RWMutex
    peers map[string]*PeerState  // qm_id -> peer data
}

type PeerState struct {
    ID         string
    Capability capability.Vector
    LastSeen   time.Time
    Hops       int     // path length (BGP AS_PATH equivalent)
    Routes     []Route // advertised sub-routes
}

func (rt *RouteTable) Update(ann *RouteAnnouncement) {
    // Update peer capability, reset TTL
    // If Hops > MAX_HOPS (16), reject (loop prevention — PRD §4.1)
}

func (rt *RouteTable) SelectNode(labels map[string]string) (string, error) {
    // Label-match against all known nodes' pool capabilities
    // Return best-match node ID
}
```

The routing protocol wire format is simple protobuf messages over a single gRPC bidirectional stream. No BGP state machine — just heartbeat + capability exchange.

### C.3: Topology config

```yaml
# demo/topology.yaml
qm:
  id: "rack-1-qm"
  listen: ":9000"
  peers: []  # single QM for demo

nodes:
  - id: "node-a"
    address: "127.0.0.1:9001"
    pool: "go-grpc-optimized"
    capabilities:
      sysctl: ["net.core.somaxconn", "net.ipv4.tcp_tw_reuse"]
      ebpf: ["xdp"]
  - id: "node-b"
    address: "127.0.0.1:9002"
    pool: "database-optimized"
    capabilities:
      sysctl: ["vm.dirty_ratio", "vm.dirty_background_ratio"]
```

### C.4: Deliverables

| Artifact | Description |
|---|---|
| `pkg/routing/` | Route table, path selection, loop prevention |
| `proto/qm.proto` + generated | Routing protocol + workload submission services |
| `cmd/rack-qm/main.go` | QM boot + run loop |
| `demo/topology.yaml` | Demo topology config |

**Test strategy:**
- Unit test route table with multiple capabilities
- Unit test `SelectNode` with various label sets
- Integration test: start QM + 2 harnesses, submit workload, verify routing decision

---

## Phase D: CLI Tool

**Goal:** `omnictl` — a single binary for submitting workloads and viewing results.

### D.1: Commands

```
omnictl submit <image-ref> [flags]
  --label key=val       # workload labels (repeatable)
  --cpu N               # CPU millicores
  --memory N            # memory bytes
  --qm-addr host:port   # QM gRPC address
  --wait                # block until benchmark results available

omnictl status <workload-id>
  # Show routing decision, assigned node, benchmark results

omnictl nodes
  # List known nodes, their pools, and health status

omnictl benchmark <workload-id>
  # Show detailed benchmark results (p50, p99, throughput)
```

### D.2: Implementation

```go
// cmd/omnictl/main.go — cobra CLI app

var qmAddr string  // --qm-addr flag, default "localhost:9000"

var submitCmd = &cobra.Command{
    Use: "submit",
    RunE: func(cmd *cobra.Command, args []string) error {
        // 1. Parse workload labels from --label flags
        // 2. Build Workload proto
        // 3. Dial QM gRPC, call SubmitWorkload
        // 4. Print PlacementResult (assigned node, pool name)
        // 5. If --wait, poll for benchmark results
        // 6. Print before/after comparison table
    },
}
```

### D.3: Output format

```
$ omnictl submit go-grpc-echo:latest --label runtime=go-grpc --wait

━━━ OmniNode Workload Submission ━━━━━━━━━━━━━━━━━━━━━━━━━━

Workload:      go-grpc-echo:latest
Labels:        runtime=go-grpc
Assigned to:   node-a (go-grpc-optimized ✓)

┌──────────────┬──────────┬──────────┬────────────┐
│ Metric       │ Baseline │ Optimized│ Δ          │
├──────────────┼──────────┼──────────┼────────────┤
│ p50 latency  │ 2.1 ms   │ 0.8 ms   │ -62%       │
│ p99 latency  │ 4.8 ms   │ 1.2 ms   │ -75%       │
│ Throughput   │ 8500 rps │ 22000 rps│ +159%      │
└──────────────┴──────────┴──────────┴────────────┘

Workspace commit: a1b2c3d — "apply xdp bypass for go-grpc-echo"
```

### D.4: Deliverables

| Artifact | Description |
|---|---|
| `cmd/omnictl/main.go` | CLI entry point |
| `cmd/omnictl/submit.go` | Submit command |
| `cmd/omnictl/status.go` | Status command |
| `cmd/omnictl/nodes.go` | Nodes list command |
| `cmd/omnictl/benchmark.go` | Benchmark results command |
| `cmd/omnictl/output.go` | Table/formatted output helpers |

---

## Phase E: Integration & Demo Script

**Goal:** A single `make demo` that boots everything and produces the demo output.

### E.1: Demo bootstrap (`demo/bootstrap.go`)

```go
// demo/bootstrap.go — run as part of `make demo`
// 1. Generate demo topology.yaml
// 2. Build the Go gRPC echo server test image
// 3. Bootstrap Knowledge Base from runbooks/
// 4. Pre-seed warm pools on node-a and node-b
// 5. Start gRPC echo server in baseline mode
// 6. Return "ready" status
```

### E.2: Demo workflow script (`demo/run-demo.sh`)

```bash
#!/usr/bin/env bash
set -euo pipefail

echo "═══ OmniNode Demo ═══"
echo ""

# Step 1: Start infrastructure
echo "▸ Starting Queue Manager..."
./bin/rack-qm --config demo/topology.yaml &
QM_PID=$!

echo "▸ Starting node-a (go-grpc-optimized)..."
./bin/node-harness --config demo/node-a.yaml &
NODE_A_PID=$!

echo "▸ Starting node-b (database-optimized)..."
./bin/node-harness --config demo/node-b.yaml &
NODE_B_PID=$!

sleep 2

# Step 2: Submit go-grpc workload
echo ""
echo "▸ Submitting Go gRPC workload..."
./bin/omnictl submit go-grpc-echo:latest \
    --label runtime=go-grpc \
    --wait

# Step 3: Submit database workload (demonstrates different routing)
echo ""
echo "▸ Submitting database workload..."
./bin/omnictl submit pg-bench:latest \
    --label runtime=postgres \
    --wait

# Step 4: Show node status
echo ""
echo "▸ Node status:"
./bin/omnictl nodes

# Step 5: Show workspace history
echo ""
echo "▸ Workspace commit log (node-a):"
cat /var/omninode/node-a/workspace/.git/log

# Cleanup
kill $QM_PID $NODE_A_PID $NODE_B_PID 2>/dev/null || true
echo ""
echo "═══ Demo complete ═══"
```

### E.3: Demo workload (Go gRPC echo server)

A simple gRPC server in `demo/workload/`:

```protobuf
service Echo {
  rpc UnaryEcho(EchoRequest) returns (EchoResponse);
}
message EchoRequest { string message = 1; }
message EchoResponse { string message = 1; }
```

Containerized with a minimal Dockerfile → OCI bundle via `docker export` or `buildah`. For the demo, the harness builds an OCI bundle from a local rootfs.

### E.4: Deliverables

| Artifact | Description |
|---|---|
| `demo/bootstrap.go` | Pre-seed KB, build images, verify deps |
| `demo/run-demo.sh` | Orchestrated demo script |
| `demo/workload/` | Go gRPC echo server source |
| `demo/topology.yaml` | Cluster topology config |
| `runbooks/` | Pre-seeded Knowledge Base content |
| `Makefile` targets | `make demo-bootstrap`, `make demo` |

---

## Phase F: Safety & Polish

**Goal:** Atomic rollback, error recovery, and robustness.

### F.1: Atomic rollback (`pkg/harness/rollback.go`)

```go
type RollbackManager struct {
    snapshots struct {
        sysctl sysctl.Snapshot
        cgroup map[string]cgroup.Config  // cgroup path -> previous config
    }
    cleanup []func() error  // deferred cleanup stack
}

func (rm *RollbackManager) Snapshot() error      // capture current state
func (rm *RollbackManager) OnFailure() error      // restore all snapshots + run cleanup
func (rm *RollbackManager) OnSuccess()            // discard snapshots (optimization committed)
```

Invoked at each optimization phase boundary:
```
1. Snapshot() at start of optimization
2. If any step fails → OnFailure(), mark runbook compromised
3. If all steps succeed → OnSuccess()
```

### F.2: Runbook compromise marking

When a rollback is triggered from a Knowledge Base entry:

```go
func (kb *KnowledgeBase) MarkCompromised(runbookID string, nodeID string, reason string) error
```

This writes to a `compromised_runbooks` table in sqlite. On subsequent `Query()` calls, compromised entries are excluded or deprioritized for the offending node hardware ID.

### F.3: Graceful degradation

- If the QM is unreachable: harness enters standalone mode, runs workload without optimization.
- If eBPF compilation fails: harness falls back to sysctl/cgroup only.
- If OPA is unavailable: deny all mutations by default (fail-closed).
- If sqlite-vec query fails: treat as "no matching runbook" (skip optimization).

### F.4: Deliverables

| Artifact | Description |
|---|---|
| `pkg/harness/rollback.go` | Atomic rollback |
| `pkg/knowledge/compromised.go` | Compromised runbook tracking |
| `pkg/harness/degradation.go` | Graceful degradation logic |

---

## Phase G: Real OCI Image Support

**Goal:** Replace the stub rootfs in `pkg/oci/` with real OCI image pulling from registries using `go-containerregistry`. No daemon dependencies (no Docker, no containerd).

**Design decisions (see `.issues/400-oci-image-pulling.md` for full rationale):**
- **Library:** `github.com/google/go-containerregistry` — pure Go, no daemon, production-proven (ko, crane)
- **Cache:** OCI Layout at `/var/omninode/images/` — content-addressable, dedup by digest
- **Puller interface:** `Pull()` returns an `ImageInfo` struct consumed by `CreateBundle()` — clean seam between pulling and spec generation
- **Extraction:** Per-layer tar extraction with manual whiteout handling (`.wh.` + `.wh..wh..opq`) — avoids known bugs in `mutate.Extract`
- **Config propagation:** Image entrypoint, CMD, env, workdir, and user propagate from image config into OCI spec
- **Privilege:** Per-workload `UserNamespace bool` flag — eBPF/host-level workloads skip user NS; general workloads keep defense-in-depth
- **Auth:** `authn.DefaultKeychain` (reads Docker config.json + cloud IAM helpers)
- **Pre-pull:** Warm-pool init pre-populates image cache from pool-specific image references
- **GC:** Manual cleanup initially; LRU eviction infrastructure deferred

### G.1: ImageInfo type and enhanced Pull (`pkg/oci/`)

```go
// ImageInfo carries metadata extracted from an OCI image's config.
type ImageInfo struct {
    RootFS      string   // path to extracted root filesystem
    Entrypoint  []string // resolved entrypoint (Entrypoint + Cmd)
    Env         []string // environment variables from image config
    WorkingDir  string   // working directory from image config
    User        string   // user/group from image config
    Digest      string   // content hash of the image manifest
}

// Pull downloads an image reference, extracts layers to dest,
// and returns ImageInfo with metadata from the image config.
// Uses OCI Layout cache under cacheDir for content-addressable storage.
func Pull(ctx context.Context, imageRef string, dest string, cacheDir string) (*ImageInfo, error)

// PullCached pulls from the OCI Layout cache if present, otherwise
// from the registry and then caches it.
func PullCached(ctx context.Context, imageRef string, dest string, cacheDir string) (*ImageInfo, error)
```

### G.2: Enhanced CreateBundle with ImageInfo

```go
// Updated signature — takes ImageInfo instead of bare rootFS path.
func CreateBundle(imgInfo *ImageInfo, cfg BundleConfig) (*Bundle, error)
```

- Reads `ImageInfo.Entrypoint` → `spec.Process.Args`
- Reads `ImageInfo.Env` → `spec.Process.Env` (merged with harness defaults)
- Reads `ImageInfo.WorkingDir` → `spec.Process.Cwd`
- Reads `ImageInfo.User` → `spec.Process.User`
- Conditionally adds `User` namespace based on `cfg.UserNamespace`

### G.3: Layer extraction (`pkg/oci/layer.go`)

```go
// extractLayer extracts a tar stream (from an OCI layer) into dest,
// handling OCI whiteout files:
//   - .wh.<name>  → delete file <name> before extracting
//   - .wh..wh..opq → delete all children of parent directory before extracting
func extractLayer(r io.Reader, dest string) error

// ExtractImage flattens image layers in order into dest, handling whiteouts.
func ExtractImage(img v1.Image, dest string) error
```

### G.4: Pre-pull in warm pool init (`cmd/node-harness/`)

Add an `images` field to `PoolConfig` in the harness config:

```yaml
pool_configs:
  go-grpc-optimized:
    images:
      - "ghcr.io/myorg/go-grpc-echo:latest"
    sysctl:
      - key: net.core.somaxconn
        value: "8192"
```

During warm-pool initialization, the harness pre-pulls these images into the OCI Layout cache. This satisfies the PRD's "instant handshake" requirement — workloads start without any image pull delay.

### G.5: Deliverables

| Artifact | Description |
|---|---|
| `pkg/oci/image.go` | ImageInfo type, Pull, PullCached |
| `pkg/oci/layer.go` | Per-layer extraction with whiteout handling |
| `pkg/oci/bundle.go` | Updated to accept ImageInfo, conditional User namespace |
| `pkg/oci/oci.go` | BundleConfig gains UserNamespace field |
| `cmd/node-harness/config.go` | PoolConfig gains `Images []string` for pre-pull |
| `cmd/node-harness/main.go` | Pre-pull images during warm-pool init |
| `pkg/oci/oci_test.go` | Updated tests for ImageInfo, layer extraction, real-pull integration |
| `go.mod` | New dependency: `github.com/google/go-containerregistry` |

**Test strategy for Phase G:**
- Unit test `extractLayer` with synthetic tars containing whiteout files (both `.wh.` and `.wh..wh..opq`)
- Unit test `CreateBundle` with `ImageInfo` — verify entrypoint, env, cwd, user propagate into config.json
- Unit test `CreateBundle` with `UserNamespace: false` — verify no User namespace or UID/GID mappings
- Integration test: `go-containerregistry` provides `random.Image` for testing pull logic without a real registry. Use `tarball.Image` for testing layer extraction with known fixtures.
- E2E test: Pull a small real image (e.g., `busybox:latest`), verify rootfs is a usable filesystem with `/bin/sh`.

---

## Implementation Order Summary

| Phase | Est. Files | Key Dependencies | Demo-able Midway? |
|---|---|---|---|
| **A** Foundation | 15-20 | Go toolchain, protoc, clang | No |
| **B** Harness | 25-30 | Phase A | **Yes** — node can self-tune in isolation |
| **C** Routing | 10-15 | Phase A, Phase B for E2E | **Yes** — can route workloads |
| **D** CLI | 8-10 | Phase C (needs QM) | Partial — `omnictl status` without QM |
| **E** Integration | 8-12 | Phases B + C + D | **Full E2E demo** |
| **F** Safety | 4-6 | Phase B | No — polish on existing |
| **G** Real OCI Images | 8-12 | Phase B (extends `pkg/oci/`) | **Yes** — node can pull and run real images |

**Mid-demo milestones:**
- End of Phase B: `./bin/node-harness` optimizes a local container on a pre-configured node (single-node demo).
- End of Phase C: `./bin/omnictl submit` routes a workload to the correct node.
- End of Phase E: Full 60-second demo script runs from end to end.
