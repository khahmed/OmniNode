## Parent

[Phase G: Real OCI Image Support](../IMPLEMENTATION_PLAN.md#phase-g-real-oci-image-support)

## What to build

Replace the stub rootfs in `pkg/oci/` with real OCI image pulling from registries using `go-containerregistry`. The node-harness will be able to download, cache, extract, and launch real container images (e.g., `alpine:latest`, `nginx:1.25`, `ghcr.io/myorg/app:v2`) without any external daemon (no Docker, no containerd).

The existing `pkg/oci/Pull()` creates a fake busybox-like rootfs with a shell echo server. The existing `CreateBundle()` hardcodes `/bin/echo_server -bench` as the entrypoint, sets rootless UID/GID mappings, and does not read any image metadata. This issue replaces both with a real pipeline.

## Design Decisions

All decisions were made in a design review with the project lead. Rationale is recorded here for future reference.

### Library: go-containerregistry over containerd

| Criterion | go-containerregistry | containerd Go client |
|---|---|---|
| Daemon required | No | Yes (containerd daemon via /run/containerd/containerd.sock) |
| Pure Go | Yes | Yes |
| Image pulling | Remote, tarball, layout, daemon sources | Via containerd daemon's image service |
| Layer access | Direct (io.ReadCloser per layer) | Via daemon API |
| Auth | Docker config.json, cloud keychains, k8s secrets | Inherits from containerd config |
| Production use | ko, crane, k8s.kon | k8s, Docker |
| Import size | Lightweight | Heavy (whole containerd) |

**Decision:** go-containerregistry. The no-daemon requirement is non-negotiable.

### Image caching: OCI Layout on disk

OCI Layout (`/var/omninode/images/`) is the standard content-addressable format:

```
/var/omninode/images/
├── index.json          # top-level image index (manifests)
├── oci-layout          # version file ("{"imageLayoutVersion": "1.0.0"}")
└── blobs/
    └── sha256/
        ├── ab12...     # manifest (JSON)
        ├── cd34...     # config (JSON)
        └── ef56...     # layer (gzipped tar)
```

- Content-addressable: blobs stored by digest, automatic dedup when images share layers
- `go-containerregistry`'s `layout` package has native read/write support
- Single source of truth; easy to inspect, debug, GC

### ImageInfo seam between Pull and CreateBundle

```go
type ImageInfo struct {
    RootFS      string   // path to extracted root filesystem
    Entrypoint  []string // resolved entrypoint (Entrypoint + Cmd)
    Env         []string // environment variables from image config
    WorkingDir  string   // working directory from image config
    User        string   // user/group from image config
    Digest      string   // content hash of the image manifest
}
```

- `Pull()` downloads and extracts → returns `ImageInfo`
- `CreateBundle(imgInfo, cfg)` generates `config.json` → delegates to runc
- Clean separation: Pull knows registries and layers, Bundle knows OCI runtime spec

### Per-layer extraction with whiteout handling

OCI layers use two whiteout conventions:
- **File whiteout:** `.wh.<filename>` in a tar entry — remove the file `<filename>` before extracting remaining files
- **Opaque whiteout:** `.wh..wh..opq` in a tar entry — remove all children of the parent directory before extracting

`go-containerregistry`'s built-in `mutate.Extract` flattens layers but has known bugs:
- Opaque whiteout handling: directories deleted by `.wh..wh..opq` can reappear if recreated in later layers ([#1897](https://github.com/google/go-containerregistry/issues/1897))
- Hardlink + removal chains: create in layer 1, remove in layer 2 can fail ([#977](https://github.com/google/go-containerregistry/issues/977))

Custom extraction processes layers in order (oldest → newest), applying whiteouts deterministically. ~150 lines, fully testable with synthetic tar fixtures.

### Config propagation

The image config typically has (from OCI image spec):

```json
{
  "config": {
    "Entrypoint": ["/docker-entrypoint.sh"],
    "Cmd": ["nginx", "-g", "daemon off;"],
    "Env": ["PATH=/usr/local/sbin:...", "NGINX_VERSION=1.25.0"],
    "WorkingDir": "/usr/share/nginx",
    "User": "www-data"
  }
}
```

**Resolved entrypoint:** Docker convention: `Entrypoint + Cmd` if Entrypoint set, else `Cmd` alone. We follow the same convention.

### Privilege model: per-workload UserNamespace flag

If running as root (the intended deployment mode), we don't need user namespaces for all containers. But defense-in-depth is valuable.

```go
type BundleConfig struct {
    CPUMillicores  int64
    MemoryBytes    int64
    EnableBPF      bool
    UserNamespace  bool // NEW: controls User namespace + UID/GID mapping
}
```

- `UserNamespace: true` (default for general workloads): User namespace + UID/GID mapping added. Container root is mapped to host root but gets the kernel's user-namespace isolation benefits.
- `UserNamespace: false` (for eBPF / performance-sensitive workloads): No User namespace. Container root is real host root. Required for loading eBPF programs that pin to the host namespace.

The harness can set this per-workload based on workload labels or pool configuration.

### Registry authentication

`authn.DefaultKeychain` from go-containerregistry provides:
- Reads `~/.docker/config.json` (standard Docker auth, credential helpers)
- Supports `$DOCKER_CONFIG` override
- Cloud metadata: GCR/ECR/ACR credential helpers work automatically when running in cloud instances with IAM roles

No additional config needed for common cases. Custom registries with non-standard auth can be added later through `authn.Keychain` interface.

### Image pull timing: pre-pull in warm pool

The warm-pool initialization phase (which already applies sysctl and cgroup settings) also pre-populates the image cache. Pool config gains an `images` field:

```yaml
pool_configs:
  go-grpc-optimized:
    images:
      - "ghcr.io/myorg/go-grpc-echo:latest"
    sysctl:
      - key: net.core.somaxconn
        value: "8192"
```

This satisfies the PRD's "instant handshake" requirement — when a workload is assigned, its image is already cached, so `runWorkload` only does rootfs extraction + bundle creation + runc start. No registry pull on the critical path.

### GC: deferred

No automated GC initially. The OCI Layout cache grows unbounded but is trivially GC-able later:
- `layout.ImageIndexFromPath()` → enumerate all referenced manifests
- `layout.Image()` → enumerate all referenced blob digests
- Everything else in `blobs/sha256/` is unreachable → delete
- LRU eviction: wrap with access timestamps, evict oldest-N when over threshold

## Implementation steps

### Step 1: Add go-containerregistry dependency

```bash
go get github.com/google/go-containerregistry@latest
```

Verify the import compiles: `go build ./...`

### Step 2: Create `pkg/oci/image.go` — ImageInfo type and Pull

```go
package oci

import (
    "context"
    "fmt"
    "os"
    "path/filepath"

    "github.com/google/go-containerregistry/pkg/authn"
    "github.com/google/go-containerregistry/pkg/name"
    "github.com/google/go-containerregistry/pkg/v1/layout"
    "github.com/google/go-containerregistry/pkg/v1/remote"
    "github.com/google/go-containerregistry/pkg/v1/stream"
)

// ImageInfo carries metadata extracted from an OCI image's config.
type ImageInfo struct {
    RootFS      string
    Entrypoint  []string
    Env         []string
    WorkingDir  string
    User        string   // format: "uid" or "uid:gid"
    Digest      string   // manifest digest
}

// CacheDir is the default OCI Layout cache location.
const CacheDir = "/var/omninode/images"

// Pull downloads an image from a registry, extracts layers to dest,
// and returns ImageInfo. Does not use local cache.
func Pull(ctx context.Context, imageRef string, dest string) (*ImageInfo, error) {
    // 1. Parse image reference
    ref, err := name.ParseReference(imageRef)
    if err != nil {
        return nil, fmt.Errorf("parse image ref %q: %w", imageRef, err)
    }

    // 2. Fetch image descriptor
    desc, err := remote.Get(ref, remote.WithAuthFromKeychain(authn.DefaultKeychain))
    if err != nil {
        return nil, fmt.Errorf("fetch %q: %w", imageRef, err)
    }

    // 3. Resolve to v1.Image
    img, err := desc.Image()
    if err != nil {
        return nil, fmt.Errorf("resolve image %q: %w", imageRef, err)
    }

    return extractAndInspect(img, dest)
}

// PullCached pulls from the OCI Layout cache if present, otherwise
// from the registry. After a successful registry pull, caches the image.
func PullCached(ctx context.Context, imageRef string, dest string, cacheDir string) (*ImageInfo, error) {
    ref, err := name.ParseReference(imageRef)
    if err != nil {
        return nil, fmt.Errorf("parse image ref %q: %w", imageRef, err)
    }

    // Resolve to a canonical reference (tag → digest) for cache lookup
    desc, err := remote.Get(ref, remote.WithAuthFromKeychain(authn.DefaultKeychain))
    if err != nil {
        return nil, fmt.Errorf("fetch %q: %w", imageRef, err)
    }

    manifestDigest := desc.Digest.String()

    // Try cache
    if cacheDir != "" {
        if img, err := cachedImage(cacheDir, manifestDigest); err == nil && img != nil {
            return extractAndInspect(img, dest)
        }
    }

    // Pull fresh
    img, err := desc.Image()
    if err != nil {
        return nil, fmt.Errorf("resolve image %q: %w", imageRef, err)
    }

    // Cache it
    if cacheDir != "" {
        if err := cacheImage(cacheDir, manifestDigest, img); err != nil {
            // Log but don't fail — cache is best-effort
            fmt.Fprintf(os.Stderr, "cache image: %v\n", err)
        }
    }

    return extractAndInspect(img, dest)
}

// Helper: extract layers + read config
func extractAndInspect(img v1.Image, dest string) (*ImageInfo, error) {
    // a. Get image config
    configFile, err := img.ConfigFile()
    if err != nil {
        return nil, fmt.Errorf("get image config: %w", err)
    }
    cfg := configFile.Config

    // b. Extract layers into dest
    layers, err := img.Layers()
    if err != nil {
        return nil, fmt.Errorf("get layers: %w", err)
    }
    for _, layer := range layers {
        rc, err := layer.Uncompressed()
        if err != nil {
            return nil, fmt.Errorf("get uncompressed layer: %w", err)
        }
        if err := extractLayer(rc, dest); err != nil {
            rc.Close()
            return nil, fmt.Errorf("extract layer: %w", err)
        }
        rc.Close()
    }

    // c. Resolve entrypoint
    args := resolveEntrypoint(cfg.Entrypoint, cfg.Cmd)

    return &ImageInfo{
        RootFS:     dest,
        Entrypoint: args,
        Env:        cfg.Env,
        WorkingDir: cfg.WorkingDir,
        User:       cfg.User,
        Digest:     manifestDigest,
    }, nil
}

// resolveEntrypoint follows Docker convention:
// - If Entrypoint is set: result = Entrypoint + Cmd
// - If only Cmd is set: result = Cmd
func resolveEntrypoint(entrypoint, cmd []string) []string {
    if len(entrypoint) > 0 {
        return append(entrypoint, cmd...)
    }
    return cmd
}
```

**Cache helpers use go-containerregistry's layout package:**

```go
func cachedImage(cacheDir, digest string) (v1.Image, error) {
    // Open OCI Layout, look up by manifest digest
    l, err := layout.ImageIndexFromPath(cacheDir)
    if err != nil {
        return nil, err
    }
    h, err := name.NewDigest(digest)
    if err != nil {
        return nil, err
    }
    return l.Image(h)
}

func cacheImage(cacheDir, digest string, img v1.Image) error {
    // Write image to OCI Layout (appends to index.json, writes blobs)
    return layout.Write(cacheDir, layout.ImageIndex{
        // ... construct index and append
    })
}
```

### Step 3: Create `pkg/oci/layer.go` — whiteout-aware layer extraction

```go
package oci

import (
    "archive/tar"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "strings"
)

const (
    whiteoutPrefix = ".wh."
    opaqueWhiteout = ".wh..wh..opq"
)

// extractLayer extracts a tar stream to dest, handling OCI whiteouts.
// Whiteouts are processed BEFORE regular entries so deletions happen
// before the replacing files are written in the same layer.
func extractLayer(r io.Reader, dest string) error {
    tr := tar.NewReader(r)

    // Phase 1: collect whiteout records and regular entries
    type tarEntry struct {
        header *tar.Header
        data   io.Reader
    }
    var whiteouts []tarEntry
    var entries []tarEntry

    for {
        hdr, err := tr.Next()
        if err == io.EOF {
            break
        }
        if err != nil {
            return fmt.Errorf("read tar header: %w", err)
        }

        // Sanitize path
        hdr.Name = filepath.Clean(hdr.Name)
        if hdr.Name == "." || hdr.Name == "/" {
            continue
        }

        te := tarEntry{header: hdr}
        if isWhiteout(hdr.Name) {
            whiteouts = append(whiteouts, te)
        } else {
            // For symlinks and hardlinks, we need the link target
            entries = append(entries, te)
        }
    }

    // Phase 2: process whiteouts (deletions)
    for _, wo := range whiteouts {
        if err := applyWhiteout(dest, wo.header); err != nil {
            return fmt.Errorf("apply whiteout %q: %w", wo.header.Name, err)
        }
    }

    // Phase 3: extract regular entries
    // Re-read since tar is sequential — we need a seekable source for two-pass.
    // Alternative: buffer the tar in memory for the two-pass approach.
    // For the initial implementation, we do a single-pass approach that
    // interleaves whiteout processing.
    // (Simplified for clarity — see comments in code for edge cases.)

    return extractTarEntries(entries, dest)
}

func isWhiteout(name string) bool {
    base := filepath.Base(name)
    return strings.HasPrefix(base, whiteoutPrefix)
}

func applyWhiteout(dest string, hdr *tar.Header) error {
    base := filepath.Base(hdr.Name)
    dir := filepath.Dir(hdr.Name)
    target := filepath.Join(dest, dir)

    if base == opaqueWhiteout {
        // Delete all children of the parent directory
        entries, err := os.ReadDir(target)
        if err != nil {
            if os.IsNotExist(err) {
                return nil
            }
            return err
        }
        for _, e := range entries {
            if err := os.RemoveAll(filepath.Join(target, e.Name())); err != nil {
                return err
            }
        }
        return nil
    }

    // File whiteout: remove the file named <base without .wh. prefix>
    whiteoutedName := strings.TrimPrefix(base, whiteoutPrefix)
    return os.RemoveAll(filepath.Join(dest, dir, whiteoutedName))
}

func extractTarEntries(dest string, entries []tarEntry) error {
    for _, e := range entries {
        hdr := e.header
        path := filepath.Join(dest, hdr.Name)

        // Ensure parent directory
        parent := filepath.Dir(path)
        if err := os.MkdirAll(parent, 0755); err != nil {
            return fmt.Errorf("mkdir %q: %w", parent, err)
        }

        switch hdr.Typeflag {
        case tar.TypeDir:
            if err := os.MkdirAll(path, os.FileMode(hdr.Mode)); err != nil {
                return fmt.Errorf("mkdir %q: %w", path, err)
            }

        case tar.TypeReg, tar.TypeRegA:
            f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode))
            if err != nil {
                return fmt.Errorf("create %q: %w", path, err)
            }
            if _, err := io.Copy(f, e.data); err != nil {
                f.Close()
                return fmt.Errorf("write %q: %w", path, err)
            }
            f.Close()

        case tar.TypeSymlink:
            if err := os.Symlink(hdr.Linkname, path); err != nil {
                return fmt.Errorf("symlink %q -> %q: %w", path, hdr.Linkname, err)
            }

        case tar.TypeLink:
            // Hardlink target is relative to dest
            linkTarget := filepath.Join(dest, hdr.Linkname)
            if err := os.Link(linkTarget, path); err != nil {
                return fmt.Errorf("hardlink %q -> %q: %w", path, hdr.Linkname, err)
            }

        default:
            // Skip unsupported types (char, block, fifo) silently
            // Rather than fail, just skip — the container will still work
            continue
        }

        // Set file times and permissions
        // (omitted for brevity — os.Chtimes, etc.)
    }
    return nil
}
```

**Design note:** The two-pass approach (Phase 1: record, Phase 2: apply whiteouts, Phase 3: extract) requires either buffering the tar or making two reads. For large layers this could be expensive. An alternative single-pass approach: extract entries in order, but check each entry against a whiteout set built incrementally. The initial implementation should buffer small layers and stream large ones. A practical threshold: layers under 64MB are buffered for safe two-pass processing; larger layers use on-disk temp files.

### Step 4: Update `pkg/oci/bundle.go` — accept ImageInfo, conditional User namespace

Changes to `generateSpec`:

```go
func generateSpec(imgInfo *ImageInfo, cfg BundleConfig) specs.Spec {
    // Root is still imgInfo.RootFS

    // Process args from image
    args := imgInfo.Entrypoint
    if len(args) == 0 {
        args = []string{"/bin/sh"} // fallback — should not happen with valid images
    }

    // Merge env: image defaults → harness overrides
    env := append([]string{}, imgInfo.Env...)
    // Add/reset PATH to safe default
    env = append(env, "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")

    // User from image config
    user := specs.User{}
    if imgInfo.User != "" {
        // Parse "uid" or "uid:gid"
        // ... set user.UID, user.GID
    }

    // Capabilities (unchanged)

    // Namespaces — conditionally exclude User namespace
    namespaces := []specs.LinuxNamespace{
        {Type: specs.PIDNamespace},
        {Type: specs.NetworkNamespace},
        {Type: specs.MountNamespace},
        {Type: specs.UTSNamespace},
        {Type: specs.IPCNamespace},
    }
    var uidMappings, gidMappings []specs.LinuxIDMapping
    if cfg.UserNamespace {
        namespaces = append(namespaces, specs.LinuxNamespace{Type: specs.UserNamespace})
        // Add UID/GID mappings for running as root inside namespace
        uidMappings = []specs.LinuxIDMapping{
            {ContainerID: 0, HostID: 0, Size: 1},
        }
        gidMappings = []specs.LinuxIDMapping{
            {ContainerID: 0, HostID: 0, Size: 1},
        }
    }

    // Assemble spec with new namespaces, args, env, cwd, user
    // ...
}
```

`CreateBundle` signature changes from:

```go
func CreateBundle(rootFS string, cfg BundleConfig) (*Bundle, error)
```

To:

```go
func CreateBundle(imgInfo *ImageInfo, cfg BundleConfig) (*Bundle, error)
```

### Step 5: Update `pkg/oci/oci.go` — add UserNamespace to BundleConfig

```go
type BundleConfig struct {
    CPUMillicores int64
    MemoryBytes   int64
    EnableBPF     bool          // adds CAP_BPF and CAP_NET_ADMIN
    UserNamespace bool          // enable User namespace (defense-in-depth)
}
```

### Step 6: Update `cmd/node-harness/config.go` — add Images to PoolConfig

```go
type PoolConfig struct {
    Sysctl []SysctlParam `yaml:"sysctl"`
    CGroup CGroupConfig  `yaml:"cgroup"`
    EBPF   string         `yaml:"ebpf_program"`
    Images []string       `yaml:"images"` // NEW: images to pre-pull during warm pool init
}
```

### Step 7: Update `cmd/node-harness/main.go` — pre-pull images during warm pool init

In the `main()` boot sequence, after applying sysctl and cgroup:

```go
// Pre-pool images for the warm pool
if poolCfg, ok := cfg.PoolConfigs[cfg.Pool]; ok {
    for _, imgRef := range poolCfg.Images {
        log.Printf("Pre-pulling image %s", imgRef)
        cacheDir := "/var/omninode/images"
        // Non-blocking pre-pull: run in background goroutine
        go func(ref string) {
            if _, err := oci.PullCached(context.Background(), ref, "", cacheDir); err != nil {
                log.Printf("WARN: pre-pull image %s: %v", ref, err)
            }
        }(imgRef)
    }
}
```

**Design note:** Pre-pulls are non-blocking — the harness starts serving workloads even if images are still downloading. Workloads that reference not-yet-cached images will trigger a synchronous pull on `runWorkload`. This is correct: first workload pays the pull latency, subsequent ones get the cache hit.

In `runWorkload`, change from:

```go
// Old: stub pull
if err := oci.Pull(ctx, wl.ImageRef, rootFSPath); err != nil {
    return fmt.Errorf("pull image: %w", err)
}
bundle, err := oci.CreateBundle(rootFSPath, bundleCfg)
```

To:

```go
// New: real pull with caching
imgInfo, err := oci.PullCached(ctx, wl.ImageRef, rootFSPath, "/var/omninode/images")
if err != nil {
    return fmt.Errorf("pull image %q: %w", wl.ImageRef, err)
}
bundle, err := oci.CreateBundle(imgInfo, bundleCfg)
```

### Step 8: Update existing tests and add new tests

**Updated existing tests:**
- `TestCreateBundle`: Update to use `ImageInfo` instead of bare rootFS path
- `TestCreateBundleEmptyRootFS`: Update test expectations
- `TestConfigJSONRoundtrip`: Update to work with new `CreateBundle` signature

**New tests:**
- `TestExtractLayerNoWhiteouts`: Extract a simple tar, verify files land correctly
- `TestExtractLayerFileWhiteout`: Layer with `.wh.targetfile`, verify target is removed
- `TestExtractLayerOpaqueWhiteout`: Layer with `.wh..wh..opq`, verify directory contents are cleared
- `TestExtractLayerMultipleLayers`: Two layers, second one deleting and replacing files from first
- `TestExtractLayerHardlink`: Layer with hardlinks, verify they resolve correctly
- `TestCreateBundleWithImageInfo`: Verify entrypoint, env, cwd, user propagate from ImageInfo
- `TestCreateBundleUserNamespaceFalse`: Verify no User namespace when `UserNamespace: false`
- `TestPullRandomImage`: Use `random.Image` to test the pull/extract pipeline without a registry
- `TestPullTarballImage`: Use `tarball.Image` to test with a known fixture
- `TestResolveEntrypoint`: Table-driven test for entrypoint resolution rules

## Files changed

| File | Change |
|---|---|
| `pkg/oci/oci.go` | Add `UserNamespace` to `BundleConfig` |
| `pkg/oci/image.go` | **New** — `ImageInfo`, `Pull`, `PullCached`, cache helpers |
| `pkg/oci/layer.go` | **New** — `extractLayer`, whiteout handling |
| `pkg/oci/bundle.go` | `CreateBundle` accepts `*ImageInfo`; conditional User NS |
| `pkg/oci/pull.go` | Remove stub code (or keep as fallback for `HARBOR_MOCK=1`) |
| `pkg/oci/oci_test.go` | Update existing tests; add new tests for layers, ImageInfo, entrypoint |
| `cmd/node-harness/config.go` | Add `Images []string` to `PoolConfig` |
| `cmd/node-harness/main.go` | Pre-pull in warm pool; update `runWorkload` |
| `go.mod` / `go.sum` | Add `github.com/google/go-containerregistry` |

## Dockerfile update needed

The demo workload (`demo/workload/`) currently builds a Go gRPC echo server and relies on the stub rootfs. With real OCI image pulling, the demo should:

1. Build the echo server into a real container image (either with `go-containerregistry`'s `mutate.AppendLayers` programmatically, or with a simple Dockerfile + ko)
2. Push it to a registry (or use a local tarball)
3. Have the harness pull and run it

The integration test can use `tarball.Image` (tarball from local file) to avoid needing a running registry during CI.

## Open questions (deferred)

- **Multi-arch images**: go-containerregistry supports `remote.Index` for multi-arch images. The initial implementation selects the image matching the host platform (`runtime.GOOS`/`runtime.GOARCH`). Configurable platform selection can be added later.
- **Image pull progress**: For large images, a pull progress bar or streaming status is desirable. go-containerregistry supports `remote.WithProgress` for this. Deferring to a follow-up.
- **Private registry TLS**: go-containerregistry respects the host system's CA bundle. For registries with custom CAs, we'd need `remote.WithTransport` and a custom `http.Transport`. Not needed initially.
- **Lazy pulling / estargz**: For faster container startup, images can be converted to estargz (seekable gzip) or zstd:chunked. go-containerregistry doesn't natively support this. Could be added via a proxy layer. Deferred.

## Acceptance criteria

- [ ] `go test ./pkg/oci/...` passes with no regressions in existing tests
- [ ] New tests for whiteout handling cover file whiteouts, opaque whiteouts, and multi-layer extraction
- [ ] `make demo` pulls and runs a real container image (e.g., `busybox:latest` run with `sleep 3600`) — verify with `runc state`
- [ ] Image cache in `/var/omninode/images/` contains blobs after first pull
- [ ] Second workload with same image reference uses cached blobs (no registry round trip)
- [ ] `UserNamespace: false` produces a config.json with no `userNS` namespace stanza
- [ ] `UserNamespace: true` produces a config.json with User namespace and UID/GID mappings
- [ ] Pre-pull runs during warm pool init (verify via logs: "Pre-pulling image ...")
- [ ] Entrypoint + Cmd from image config propagate to `process.args` in config.json
- [ ] Environment variables from image config propagate to `process.env` in config.json
- [ ] WorkingDir from image config propagates to `process.cwd` in config.json

## Blocked by

None — extends existing packages.
