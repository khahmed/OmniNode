## Parent

[Phase B: Node Harness](../IMPLEMENTATION_PLAN.md#phase-b-node-harness)

## What to build

Implement the Code Generation Workspace (`pkg/workspace/`) and eBPF compilation/loading (`pkg/ebpf/`).

**`pkg/workspace/`:**
- `Init() error` — initialize a local git repo in the scratch directory
- `CopyRunbookAssets(runbookPath string) error` — copy runbook files to a session subdirectory
- `CompileEBPF(src string, opts ...) (string, error)` — call `clang -target bpf` within workspace
- `Commit(msg string) error` — `git add && git commit`
- `Log() ([]CommitEntry, error)` — `git log --oneline`

**`pkg/ebpf/`:**
- `Compile(src string) (string, error)` — compile C source to `.o` via clang
- `LoadXDP(elfPath string, iface string) (func() error, error)` — attach XDP program, return detach func

The workspace creates subdirectories per session: `<root>/<workload-id>-<timestamp>/`.

## Acceptance criteria

- [ ] `go test ./pkg/workspace/...` passes
- [ ] `go test ./pkg/ebpf/...` passes
- [ ] Init creates a git repo with an initial commit
- [ ] CopyRunbookAssets copies files into the session directory
- [ ] Commit creates a git commit with the changes
- [ ] Log returns commit history
- [ ] eBPF LoadXDP returns a non-nil detach function even if loading is stubbed

## Blocked by

None — can start in parallel with B1, B2, B4, B5.
