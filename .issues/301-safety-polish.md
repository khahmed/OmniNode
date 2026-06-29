## Parent

[Phase F: Safety & Polish](../IMPLEMENTATION_PLAN.md#phase-f-safety--polish)

## What to build

Harden the system with:
- Integration test that starts QM + mock harness, submits workload, verifies routing
- Connection retry/backoff helpers for gRPC dials
- Config validation for both QM and harness configs
- Graceful degradation audit across all subsystems

### Integration test

A Go test in `cmd/rack-qm/main_test.go` that:
1. Creates a RouteTable with a mock node
2. Starts a QM gRPC server
3. Starts a mock NodeHarness server
4. Dials the QM and calls SubmitWorkload
5. Verifies correct routing decision and assignment

### Retry helper

A `pkg/connect/` package with:
- `DialWithRetry(ctx, addr string) (*grpc.ClientConn, error)` — dial with exponential backoff
- 3 retries with 500ms / 1s / 2s backoff

### Config validation

Validate critical fields in both configs:
- QM: `qm.id`, `qm.listen` must be non-empty; `nodes[].id` must be unique
- Harness: `node_id`, `pool`, `listen_address` must be non-empty

## Acceptance criteria

- [ ] Integration test passes: submits workload → routes to correct mock node
- [ ] `go test ./...` passes (all packages)
- [ ] Configs with missing required fields return errors
- [ ] Retry helper handles transient connection failures

## Blocked by

- Phase C (QM gRPC server)
- Phase B (NodeHarness proto)
