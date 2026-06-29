## Parent

[Phase B: Node Harness](../IMPLEMENTATION_PLAN.md#phase-b-node-harness)

## What to build

Implement OCI bundle generation and runc lifecycle in `pkg/oci/`.

**`pkg/oci/`:**
- `Runtime` struct wrapping the runc binary
- `Pull(ctx, imageRef string) (string, error)` — extract OCI image to a rootfs directory (use `docker export` or `skopeo` or build a minimal rootfs)
- `CreateBundle(rootfs string) (*Bundle, error)` — generate OCI runtime-spec `config.json` with cgroup limits, namespace config, and Linux capabilities (CAP_BPF, CAP_NET_ADMIN)
- `Runtime.Create(ctx, id string, bundle *Bundle) error` — `runc create`
- `Runtime.Start(ctx, id string) error` — `runc start`
- `Runtime.Stop(ctx, id string) error` — `runc stop`
- `Runtime.Delete(ctx, id string) error` — `runc delete`
- `Runtime.State(ctx, id string) (*RunState, error)` — `runc state`

The OCI bundle's `config.json` should embed cgroup resource limits from the pool config and enable CAP_BPF + CAP_NET_ADMIN for eBPF programs that need to load from inside the container.

## Acceptance criteria

- [ ] `go test ./pkg/oci/...` passes
- [ ] CreateBundle generates a valid OCI `config.json` with proper Linux capabilities and cgroup settings
- [ ] Generated config.json can be validated against the OCI runtime spec schema
- [ ] All runc lifecycle methods handle missing `runc` binary gracefully (clean error, not panic)

## Blocked by

None — can start in parallel with B1, B2, B3, B5.
