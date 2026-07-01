# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

OmniNode is a decentralized, autonomous infrastructure and workload management platform. It replaces centralized schedulers with an **autonomous routing fabric** (CVRP) for workload placement and a **specialized control loop** for dynamic host configuration.

The platform operates in two phases:
1. **Workload Routing & Placement** — Queue Managers (QMs) route workloads to optimal node pools using a capability-aware protocol.
2. **Dynamic Host Optimization** — Node harnesses retrieve tuning runbooks from a Knowledge Base, verify via OPA, compile eBPF in a Git workspace, canary-test, and apply with atomic rollback.

## Current Implementation

The project has completed Phases A–F. All code is in Go.

### Binaries

- **`cmd/rack-qm/`** — Queue Manager gRPC server. Handles `SubmitWorkload` (label-matching → pool selection → node assignment → failover) and `RouteExchange` (bidirectional CVRP streaming with heartbeats).
- **`cmd/node-harness/`** — Node agent. Applies warm pool config (sysctl + cgroups), runs the optimization pipeline (KB query → OPA gate → workspace compile → canary verify → apply → benchmark), and manages runc container lifecycle.
- **`cmd/omnictl/`** — CLI for submitting workloads and checking nodes.

### Core Packages

| Package | File | Purpose |
|---|---|---|
| `pkg/routing/` | `routing.go` | CVRP route table: `SelectNode` by label matching, `Update` peer announcements, loop prevention (max 16 hops), availability tracking |
| `pkg/workload/` | `workload.go` | Workload struct with `Validate()` and `PoolMatch()` for label-based pool selection |
| `pkg/capability/` | `capability.go` | CapabilityVector `Matches()` — routing-side complement of PoolMatch |
| `pkg/sysctl/` | `sysctl.go` | Apply/snapshot/restore kernel params via `/proc/sys` (testable with temp dirs) |
| `pkg/cgroup/` | `cgroup.go` | Apply/reset cgroup v2 CPU and memory limits |
| `pkg/ebpf/` | `ebpf.go` | `Compile()` via clang, `LoadXDP()` via cilium/ebpf |
| `pkg/knowledge/` | `knowledge.go` | SQLite-backed runbook store: `Bootstrap` from YAML manifest, `Query` by label match, `MarkCompromised` for rollback tracking |
| `pkg/workspace/` | `workspace.go` | Git-tracked scratchpad: `Init`, `CopyRunbookAssets`, `CompileEBPF`, `Commit`, `Log` |
| `pkg/policy/` | `policy.go` | OPA/rego evaluation: loads `.rego` files, evaluates allow/deny rules, fail-closed |
| `pkg/oci/` | `bundle.go`, `runtime.go`, `pull.go` | OCI bundle generation with cgroup limits + BPF caps, runc lifecycle (create/start/stop/delete/state) |
| `pkg/canary/` | `canary.go` | Isolated verification stub — validates parameters, logs verification steps |
| `pkg/benchmark/` | `benchmark.go` | gRPC health-check benchmark, measures p50/p99 latency and throughput |
| `pkg/harness/` | `rollback.go` | Atomic rollback: snapshot sysctl + cgroup, register cleanup hooks, rollback in reverse order |
| `pkg/connect/` | `retry.go` | gRPC dial with exponential backoff (500ms/1s/2s) |

### Proto Contracts (`proto/`)

- **`types.proto`** — Workload, CapabilityVector, BenchmarkResult
- **`qm.proto`** — QueueManager service: SubmitWorkload (unary), RouteExchange (bidirectional stream)
- **`harness.proto`** — NodeHarness service: AssignWorkload, NodeStatus

### Integration Tests

`cmd/rack-qm/main_test.go` — 6 tests that start in-process QM + mock harness servers, submit workloads, and verify correct routing decisions including failover.

## Build & Test

```bash
make proto       # generate Go code from protos
make ebpf        # compile eBPF C sources (requires clang)
make bin         # build all 3 binaries
make test        # run all package tests
make vet         # static analysis
make all         # proto → vet → test → bin
make clean       # remove generated files
make demo        # build + run end-to-end demo
```

All 14 packages have tests. Run with:
```bash
go test ./... -count=1 -timeout 120s
```

## Demo

```bash
make demo
```

Starts QM + 2 harnesses + workload server, submits two workloads, and verifies:
- `runtime=go-grpc` → node-a (go-grpc-optimized pool)
- `runtime=postgres type=database` → node-b (database-optimized pool)

## Key Design Decisions

1. **Custom light protocol over BGP** — CVRP uses simple gRPC bidirectional streams with capability announcements, not full BGP. Keeps the routing fabric small (~500 loc).
2. **Label-based matching over embeddings** — KB queries use exact label matching, not vector embeddings. Simpler and deterministic; embeddings can be added later.
3. **YAML runbooks over a DSL** — Tuning configs are YAML with sysctl/cgroup/ebpf fields. Readable, versionable, human-editable via GitOps.
4. **Atomic rollback** — sysctl snapshots + cgroup state + cleanup hooks. Applied in reverse order on failure.
5. **OPA as a library, not a sidecar** — The rego engine is embedded via `github.com/open-policy-agent/opa/rego`. No sidecar needed.
6. **Fail-closed by default** — If OPA is unavailable, all mutations are denied. If KB query fails, optimization is skipped.

## Not Yet Implemented

- Hierarchical multi-QM topology with Raft consensus (Module 4 from PRD)
- Live GitOps pipeline (webhook → re-embed → distribute)
- Real SLM/LLM agent for novel code generation
- Environment profiles (Dev/Staging/Production)
- True OCI image pulling (uses stub rootfs)
- Dashboard/UI
