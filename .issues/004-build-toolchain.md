## Parent

[Phase A: Foundation](../IMPLEMENTATION_PLAN.md#phase-a-foundation)

## What to build

Complete the build toolchain with a full `Makefile`, ensure all dependencies are pinned in `go.mod`, and wire up linting and testing.

The Makefile must have these targets:
- **`proto`** — generate `*.pb.go` from `proto/*.proto` (already working from Issue #1)
- **`ebpf`** — compile `eBPF/*.c` with `clang -target bpf -O2` (may fail gracefully if clang unavailable, but target must exist)
- **`bin`** — `go build ./cmd/...`, depends on `proto`
- **`test`** — `go test ./pkg/...`, depends on `proto`
- **`vet`** — `go vet ./...`, depends on `proto`
- **`all`** — `proto` + `ebpf` + `bin` + `test` + `vet`
- **`clean`** — remove generated files and binaries
- **`demo-bootstrap`** — placeholder that prints "bootstrap: ok" (wired up in Phase E)

All `go.mod` dependencies should be pinned and vendored or resolved. Ensure `go.sum` is consistent and `go mod tidy` produces no changes.

Target should also include a basic `.gitignore`:
```
/bin/
*.pb.go
eBPF/*.o
vendor/
```

## Acceptance criteria

- [ ] `make all` succeeds from clean checkout (after `make proto`)
- [ ] `make test` runs all `./pkg/...` tests and passes
- [ ] `make clean` removes generated files and binaries
- [ ] `go mod tidy` produces no changes
- [ ] `make ebpf` target exists (even if stubbed)
- [ ] `.gitignore` prevents committing generated files and binaries

## Blocked by

- Issue #2 (Workload type + tests)
- Issue #3 (CapabilityVector + tests)
