## Parent

[Phase B: Node Harness](../IMPLEMENTATION_PLAN.md#phase-b-node-harness)

## What to build

Implement the node harness main loop in `cmd/node-harness/main.go`, integrating all subsystems from B1–B5.

The run loop:
1. Load config (pool assignment, QM address, workspace path)
2. Apply warm pool config (sysctl + cgroups)
3. Initialize Knowledge Base (open sqlite-vec DB)
4. Initialize Workspace (git init)
5. Start gRPC server for `AssignWorkload` RPC
6. On workload assignment:
   - Query KB for matching runbook
   - OPA evaluate the mutation
   - If allowed: copy assets to workspace, compile eBPF, canary verify
   - Apply optimization, run baseline + optimized benchmark
   - Commit to workspace git
   - Report results back via gRPC streaming status
7. On failure: rollback sysctl/cgroup/eBPF, mark runbook compromised

Rollback manager coordinates snapshot/restore across sysctl, cgroup, and eBPF subsystems.

Also write `pkg/harness/rollback.go` for the atomic rollback manager.

## Acceptance criteria

- [ ] `make bin && ./bin/node-harness --help` prints usage
- [ ] Harness starts and listens on its gRPC port
- [ ] Config loading from YAML file works
- [ ] All subsystems are wired together (even if sub-operations are stubbed)

## Blocked by

- B1 (warm pool primitives)
- B2 (Knowledge Base)
- B3 (Workspace + eBPF)
- B4 (OCI lifecycle)
- B5 (Safety + measurement)
