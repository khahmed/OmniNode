## Parent

[Phase B: Node Harness](../IMPLEMENTATION_PLAN.md#phase-b-node-harness)

## What to build

Implement three safety and measurement subsystems:

**`pkg/policy/` — OPA verification gate:**
- `PolicyEngine` struct wrapping OPA rego evaluation
- `Evaluate(workload workload.Workload, action string) (bool, string, error)` — return (allowed, reason, error)
- Loads rego policies from a file path (e.g., `runbooks/policy/mutation.rego`)

**`pkg/canary/` — Isolated verification:**
- `Verifier` struct
- `Verify(workload workload.Workload, ebpfObj string) error` — create isolated netns, run workload, attach eBPF, health check, cleanup
- For the initial implementation, stub the netns creation but verify the orchestration flow

**`pkg/benchmark/` — gRPC benchmark runner:**
- `Runner` struct
- `Run(ctx, target string, duration time.Duration, concurrency int) (*typespb.BenchmarkResult, error)` — run benchmark via ghz library, collect p50/p99/throughput
- Store results as `BenchmarkResult` proto

## Acceptance criteria

- [ ] `go test ./pkg/policy/...` passes
- [ ] `go test ./pkg/canary/...` passes
- [ ] `go test ./pkg/benchmark/...` passes
- [ ] OPA policy evaluation allows/denies based on rego rules
- [ ] Benchmark runner produces a valid BenchmarkResult proto

## Blocked by

None — can start in parallel with B1, B2, B3, B4.
