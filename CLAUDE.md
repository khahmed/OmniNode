# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

OmniNode is a decentralized, autonomous infrastructure and workload management platform. It replaces centralized schedulers and node-level management agents with an **autonomous routing fabric** for workload placement and a **localized SLM control loop** for dynamic host configuration.

The platform has two phases:
1. **Workload Routing & Placement** — A decentralized network of dynamically elected Queue Managers routes workloads to optimal node pools using a BGP-inspired capability-aware routing protocol (CVRP).
2. **Dynamic Host Evolution & Optimization** — Local node harnesses ingest workloads, query a GitOps-curated Knowledge Base, and dynamically mutate kernel/storage/networking layers (via eBPF, cgroups, etc.) to optimize execution.

## Architecture (6 Modules)

### 1. System Abstraction Layer (SAL)
Exposes typed gRPC/Local Unix Socket APIs for system primitives (Workload, Network, Storage). The agent does not run raw bash commands directly on the host — all mutations go through this layer.

### 2. Code Generation & Evolution Workspace
An isolated scratchpad directory where the agent generates, tests, and version-controls its own system management modules (Go or Python) in a local Git repository.

### 3. Verification & Guardrail Engine
A deterministic gatekeeper using Static Analysis, Open Policy Agent (OPA) validation, and Canary Execution to inspect proposed actions before altering host state.

### 4. Hierarchical Topology & Consensus Engine
A localized peer-to-peer coordination mesh (Raft-based) that dynamically elects a **Rack Leader** among homogeneous nodes, consolidating code evolution and minimizing redundancy.

### 5. Decentralized Queue Management & Routing Fabric
Replaces centralized scheduling with a hierarchical topology of dynamically elected **Queue Managers (QMs)** at Regional → Datacenter → Room → Rack boundaries.
- **CVRP (Capability Vector Routing Protocol):** BGP-inspired; QMs advertise path vectors and aggregate capabilities.
- **Workload Path Selection:** Workloads route downward through the hierarchy to a target rack's QM.

### 6. GitOps-Driven Autonomic Knowledge Base (AKE)
A hierarchical, decentralized Vector Knowledge Base (Distributed RAG) across L1 (Local), L2 (Rack), L3 (Datacenter) tiers. Humans manage it via GitOps — markdown runbooks and declarative configs are converted to vector embeddings and distributed to node caches. Novel fixes from Dev agents go through PR review before propagating.

### Cross-Cutting: Environment & Promotion Gateway
The harness behaves differently based on environment profile:
- **Development** — High autonomy, full live patching, weekly operational digest.
- **Staging** — Medium autonomy, pre-validated fixes only, GitOps draft PRs.
- **Production** — Low/passive autonomy, read-only tuning, strict GitOps pipeline requiring human approval.

### Cross-Cutting: Warm Node-Pool Allocator
Maintains pre-configured server pools (e.g., "Go-Backend Optimized", "Distributed Database Optimized") to eliminate warm-up latency. Rack Leaders analyze historical trends and pre-groom idle nodes.

## Non-Functional Constraints

- **Route convergence** across 10,000 nodes must occur in under 3 seconds.
- **Safe-state rollback:** If a Knowledge Base entry triggers a kernel panic or network loss, the node must atomically roll back to baseline and mark the entry as compromised.
- **Resource budget** for the agent/SLM: ≤5% CPU and ≤2GB RAM.
- **Deterministic escrow:** Production agents must not invent new code when no matching runbook exists — they enter passive telemetry-gathering mode and alert.

## Current State

This is a greenfield project defined by `Project_OmniNode-PRD.md`. No code has been written yet. The PRD is the single source of truth for the architectural vision.

## Development Commands

*To be populated as the project evolves.* Potential toolchain candidates:
- Go build (SAL, Routing Fabric)
- Python (SLM harness, Knowledge Base pipelines)
- OPA/rego policy validation
- eBPF (libbpf, bpf2go) for kernel-level modules
- Raft consensus library integration
