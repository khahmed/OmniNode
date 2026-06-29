## Parent

[Phase A: Foundation](../IMPLEMENTATION_PLAN.md#phase-a-foundation)

## What to build

Scaffold the OmniNode repository with the full directory tree, Go module, and protobuf contracts.

Create the complete directory structure under `omninode/` including:
- `proto/` with `types.proto`, `qm.proto`, `harness.proto` defining the core gRPC contracts
- All `pkg/` and `cmd/` directories as stub packages
- `runbooks/`, `demo/`, `eBPF/` directories

Initialize `go.mod` with core dependencies: `google.golang.org/grpc`, `google.golang.org/protobuf`, `cilium/ebpf`, `github.com/open-policy-agent/opa`, `github.com/mattn/go-sqlite3`.

Write the protobuf definitions:
- `proto/types.proto`: `Workload`, `CapabilityVector`, `BenchmarkResult` messages
- `proto/qm.proto`: `QueueManager` service with `RouteExchange` (bidirectional stream) and `SubmitWorkload` (unary) RPCs; `RouteAnnouncement`, `PlacementResult` messages
- `proto/harness.proto`: `NodeHarness` service with `AssignWorkload` and `NodeStatus` RPCs; `AssignmentAck`, `NodeState` messages

Generate `*.pb.go` from the proto files. Add starter `main()` stubs in each `cmd/` package.
Add a basic `Makefile` with a working `make proto` target.

## Acceptance criteria

- [ ] `make proto` generates `proto/*.pb.go` without errors
- [ ] `make bin` compiles all `cmd/` binaries without errors
- [ ] `go build ./...` passes with no missing dependencies
- [ ] `go vet ./...` passes
- [ ] `make proto` can be run repeatedly (idempotent)
- [ ] Each `cmd/` binary compiles and prints a "not yet implemented" message on run
- [ ] All three `.proto` files compile correctly (no import cycles, no undefined types)

## Blocked by

None — can start immediately.
