## Parent

[Phase A: Foundation](../IMPLEMENTATION_PLAN.md#phase-a-foundation)

## What to build

Implement the `CapabilityVector` type in `pkg/capability/` — the data structure nodes use to advertise their capabilities in the CVRP routing fabric.

The `CapabilityVector` wraps the proto-generated message and adds:
- **`Matches(labels map[string]string) bool`** — returns `true` if this node's pool names can handle a workload with the given labels. Matching logic: for each pool name the node belongs to, check if any workload label value is a substring/prefix match of the pool name. For example:
  - Pool `"go-grpc-optimized"` matches `runtime=go-grpc` and `profile=go-grpc-optimized`
  - Pool `"database-optimized"` matches `runtime=postgres` only if postgres appears in the pool name, but should match `type=database`
  - Exact label match (`pool=go-grpc-optimized`) always beats fuzzy

The matching logic should be simple and deterministic — no ML or scoring. This is used by the QM in Phase C for path selection.

Write a test that exercises:
1. Exact label-to-pool-name matching
2. Prefix/substring label-to-pool-name matching
3. Non-matching labels return false
4. Node with multiple pools matches labels for any of them
5. Empty labels returns false (must have at least some signal to match)

## Acceptance criteria

- [ ] `go test ./pkg/capability/...` passes
- [ ] `Matches({"runtime": "go-grpc"})` returns true for vector with `pool_names: ["go-grpc-optimized"]`
- [ ] `Matches({"runtime": "postgres"})` returns false for vector with `pool_names: ["go-grpc-optimized"]`
- [ ] Empty labels map returns false
- [ ] Multiple pool names match against any of them
- [ ] Proto round-trip preserves all fields

## Blocked by

- Issue #1 (proto types must be generated first)
