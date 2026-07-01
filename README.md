# OmniNode

**Decentralized, autonomous infrastructure and workload management.**

OmniNode replaces centralized schedulers and node-level management agents with an autonomous routing fabric (CVRP) for workload placement and a specialized control loop that dynamically configures host hardware for optimal workload execution.

The project explores a thesis: *can a harness that generates cluster management software from scratch, tailored to the workloads at hand, produce something simpler and more cohesive than integrating Kubernetes with storage, networking, GitOps, and observability tooling?*

## Architecture

```
Workload submission → CVRP Routing → Warm Pool Node → KB Retrieval →
OPA Gate → Code Gen Workspace → Canary Verify → Apply → Benchmark
```

Two phases:

1. **Workload Routing & Placement** — A Queue Manager (QM) routes workloads to optimal node pools via a BGP-inspired Capability Vector Routing Protocol (CVRP). Labels like `runtime=go-grpc` determine which pool a workload lands in.
2. **Dynamic Host Optimization** — The node harness retrieves tuning runbooks from a Knowledge Base, verifies them via OPA policy, compiles eBPF programs in a Git-tracked workspace, canary-tests them, and applies optimizations with atomic rollback.

### Components

| Component | Location | Description |
|---|---|---|
| `rack-qm` | `cmd/rack-qm/` | Queue Manager — gRPC server for workload submission and CVRP routing |
| `node-harness` | `cmd/node-harness/` | Node agent — applies optimizations, runs workloads, reports results |
| `omnictl` | `cmd/omnictl/` | CLI — submit workloads, check node status |

### Packages

| Package | Description |
|---|---|
| `pkg/routing/` | CVRP route table — capability matching, path selection, loop prevention |
| `pkg/workload/` | Workload type with label-based pool matching and validation |
| `pkg/capability/` | Capability vector matching (used by both routing and workload) |
| `pkg/sysctl/` | Safe sysctl apply/snapshot/restore |
| `pkg/cgroup/` | Cgroup v2 CPU/memory limit apply/reset |
| `pkg/ebpf/` | eBPF compilation (clang) and XDP loading (cilium/ebpf) |
| `pkg/knowledge/` | SQLite-backed runbook store with label-based query and compromised tracking |
| `pkg/workspace/` | Git-tracked scratchpad for code generation |
| `pkg/policy/` | OPA/Rego verification gate — fail-closed by default |
| `pkg/oci/` | OCI bundle generation and runc lifecycle |
| `pkg/canary/` | Isolated verification of eBPF programs before production apply |
| `pkg/benchmark/` | gRPC latency/throughput benchmark (p50, p99, rps) |
| `pkg/harness/` | Atomic rollback manager for safe mutation |
| `pkg/connect/` | gRPC dial with exponential backoff retry |

## Quick Start

### Prerequisites

- Go 1.25+
- protoc + protoc-gen-go + protoc-gen-go-grpc (for proto codegen)
- clang (for eBPF compilation)
- runc (for container execution)

### Build

```bash
make all       # proto → vet → test → build binaries
```

### Run the Demo

```bash
make demo
```

This starts:
1. A demo gRPC health server (stand-in for a real workload)
2. Node harnesses for `node-a` (go-grpc-optimized) and `node-b` (database-optimized)
3. A Queue Manager routing workloads to the correct pool
4. Submits two workloads and verifies correct routing

### CLI Usage

```bash
# Submit a Go gRPC workload (routes to go-grpc-optimized pool)
omnictl submit --label runtime=go-grpc go-grpc-echo:latest

# Submit a database workload (routes to database-optimized pool)
omnictl submit --label runtime=postgres --label type=database pg-bench:latest

# Check node status
omnictl nodes --qm-addr localhost:9000
```

### Individual Binaries

```bash
# Start Queue Manager
bin/rack-qm --config demo/topology.yaml

# Start node harnesses
bin/node-harness --config demo/node-a.yaml
bin/node-harness --config demo/node-b.yaml

# Submit workloads via CLI
bin/omnictl submit --label runtime=go-grpc go-grpc-echo:latest
```

## Protocol Contracts

Core gRPC services defined in `proto/`:

- **`types.proto`** — shared types: `Workload`, `CapabilityVector`, `BenchmarkResult`
- **`qm.proto`** — `QueueManager` service: `SubmitWorkload`, `RouteExchange` (bidirectional CVRP streaming)
- **`harness.proto`** — `NodeHarness` service: `AssignWorkload`, `NodeStatus`

## Knowledge Base

Optimization runbooks live in `runbooks/` and are indexed by `_index.yaml`. Each runbook specifies:

- Labels for workload matching (e.g., `runtime: go-grpc`)
- Sysctl parameters to apply
- Cgroup resource limits
- Optional eBPF program for kernel-level optimization

Policy rules in `runbooks/policy/mutation.rego` control which mutations are allowed via OPA.

## Project Status

Phases A–F complete. The full pipeline is implemented and integration-tested:

| Phase | What | Status |
|---|---|---|
| A | Proto contracts, Go module, build toolchain | ✅ |
| B | Node harness (sysctl, cgroup, eBPF, KB, OCI, OPA, rollback) | ✅ |
| C | CVRP routing fabric, Queue Manager, integration tests | ✅ |
| D | CLI (`omnictl` submit/nodes/status) | ✅ |
| E | Demo script, runbook assets, workload server | ✅ |
| F | Safety, retry helpers, config validation | ✅ |

## License

See `Project_OmniNode-PRD.md` for the product vision.
