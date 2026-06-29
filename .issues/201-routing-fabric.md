## Parent

[Phase C: Routing Fabric](../IMPLEMENTATION_PLAN.md#phase-c-routing-fabric)

## What to build

Implement the CVRP (Capability Vector Routing Protocol) routing fabric:
- `pkg/routing/` — route table, capability matching, path selection, loop prevention
- `cmd/rack-qm/` — Queue Manager gRPC server with `SubmitWorkload` and `RouteExchange` RPCs

### pkg/routing/

**`RouteTable`** — thread-safe table of peer QMs and node capabilities:
- `Update(ann *qmpb.RouteAnnouncement)` — add/update a peer, enforce max hop count (16), reject loops
- `SelectNode(labels map[string]string) (string, error)` — find best-fit node by matching workload labels to pool capabilities
- `RegisterNode(nodeID, pool string)` — add a local node to the route table
- `PeerCount() int` — number of known peer QMs
- `KnownNodes() []string` — list all known node IDs

**`PeerState`** — tracks a peer QM's advertisements with TTL and hop count.

### cmd/rack-qm/

**Config** — YAML config with node registry, peer QMs, listen address.

**gRPC server** implementing `QueueManager` service:
- `SubmitWorkload` — match workload labels to capabilities, select node, call `NodeHarness.AssignWorkload`, handle failover
- `RouteExchange` — bidirectional stream: heartbeat capability announcements every 5s, receive peer updates

## Acceptance criteria

- [ ] `go test ./pkg/routing/...` passes
- [ ] `go build ./cmd/rack-qm/...` succeeds
- [ ] Route table rejects announcements with hop count > 16
- [ ] SelectNode returns correct pool-matched node for workload labels
- [ ] SelectNode returns error when no node matches
- [ ] QM binary starts and listens on its gRPC port with `--help` showing usage

## Blocked by

- Phase A (proto types for qm.proto and harness.proto)
- Phase B (NodeHarness gRPC client stub used by QM)
