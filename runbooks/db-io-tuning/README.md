# Database I/O Tuning

Tuning parameters for database workloads (Postgres, MySQL, etc.).
Applies I/O scheduler and block-layer optimizations.

## Tuning applied
- vm.dirty_ratio: 40
- vm.dirty_background_ratio: 10
- Cgroup: 4 CPU cores, 2GB memory

## Status
Stub — no eBPF program yet.
