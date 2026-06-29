## Parent

[Phase A: Foundation](../IMPLEMENTATION_PLAN.md#phase-a-foundation)

## What to build

Implement the `Workload` type in `pkg/workload/` — the core abstraction representing a unit of work submitted to the OmniNode cluster.

The `Workload` type wraps the proto-generated `Workload` message and adds:
- **`Validate()`** — checks required fields are present (non-empty `ID`, non-empty `ImageRef`, non-negative resource quantities). Returns a descriptive error on failure.
- **`PoolMatch(poolNames []string) bool`** — returns `true` if the workload's labels match any of the given pool names. Uses the `runtime` label as the primary match key against pool name prefixes (e.g., `runtime=go-grpc` matches pool `go-grpc-optimized`). Exact label key/value pairs also match.

Write a test that exercises:
1. Creating a Workload with labels, serializing via proto round-trip, deserializing — the result matches the original
2. `Validate()` accepts valid workloads and rejects invalid ones
3. `PoolMatch()` correctly matches and rejects against various pool name lists
4. Edge cases: empty labels, missing runtime, pool name substring collisions

## Acceptance criteria

- [ ] `go test ./pkg/workload/...` passes
- [ ] `PoolMatch("go-grpc-optimized")` returns true for workload with `runtime=go-grpc`
- [ ] `PoolMatch("database-optimized")` returns false for workload with `runtime=go-grpc`
- [ ] `Validate()` rejects workload with empty `ID`
- [ ] `Validate()` accepts valid workload
- [ ] Proto round-trip preserves all fields

## Blocked by

- Issue #1 (proto types must be generated first)
