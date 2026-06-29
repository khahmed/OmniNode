## Parent

[Phase B: Node Harness](../IMPLEMENTATION_PLAN.md#phase-b-node-harness)

## What to build

Implement warm pool primitives: sysctl apply/snapshot/restore (`pkg/sysctl/`) and cgroup apply/reset (`pkg/cgroup/`).

**`pkg/sysctl/`:**
- `Apply(params []Param) error` — write key=value pairs via `sysctl -w` (or writing to `/proc/sys/...` directly)
- `Snapshot() (map[string]string, error)` — capture current values for rollback
- `Restore(snapshot) error` — restore from a prior snapshot

**`pkg/cgroup/`:**
- `Apply(path string, cfg Config) error` — write cpu.max, memory.max to cgroupfs v2
- `Reset(path string) error` — reset to default (no limits)

Keep the implementations simple: write directly to cgroupfs v2 (`/sys/fs/cgroup/`) and `/proc/sys/`. Test by reading/writing files rather than requiring real kernel changes.

## Acceptance criteria

- [ ] `go test ./pkg/sysctl/...` passes
- [ ] `go test ./pkg/cgroup/...` passes
- [ ] Apply followed by restore returns the system to prior state
- [ ] Empty param list or nil snapshot is a no-op (not an error)
- [ ] Cgroup apply writes correct values to the expected cgroupfs paths

## Blocked by

None — can start immediately (no proto dependency).
