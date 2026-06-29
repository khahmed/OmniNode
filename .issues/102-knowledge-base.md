## Parent

[Phase B: Node Harness](../IMPLEMENTATION_PLAN.md#phase-b-node-harness)

## What to build

Implement the Knowledge Base in `pkg/knowledge/` — a sqlite-vec-backed vector store of optimization runbooks.

Components:
- **`kb.Open(path string) (*KB, error)`** — open or create the sqlite-vec database
- **`kb.Bootstrap(manifestPath string) error`** — read `runbooks/_index.yaml`, parse runbook metadata, generate embeddings (TF-IDF or hash-based), insert into sqlite-vec
- **`kb.Query(labels map[string]string) (*Runbook, float64, error)`** — find best-matching runbook by similarity, return nil if below threshold
- **`kb.MarkCompromised(runbookID string, nodeID string, reason string) error`** — mark a runbook as compromised for a specific node

The `Runbook` type:
```go
type Runbook struct {
    ID          string
    Title       string
    Description string
    Labels      map[string]string
    EBPFSrc     string
    SysctlPatch []sysctl.Param
    CGroupPatch cgroup.Config
}
```

Embeddings can be simple token-frequency vectors of the description + labels. No ML model needed.

## Acceptance criteria

- [ ] `go test ./pkg/knowledge/...` passes
- [ ] Bootstrap reads runbooks from a fixture directory and populates the DB
- [ ] Query with matching labels returns the correct runbook and a score > 0.6
- [ ] Query with non-matching labels returns nil
- [ ] MarkCompromised excludes or deprioritizes the entry
- [ ] Database operations work without a real sqlite-vec extension (SQLite with in-process vector comparison is fine)

## Blocked by

None — can start in parallel with B1, B3, B4, B5.
