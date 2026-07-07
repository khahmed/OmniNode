package oci

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/layout"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

// ImageInfo carries metadata extracted from an OCI image's config.
type ImageInfo struct {
	RootFS     string   // path to extracted root filesystem
	Entrypoint []string // resolved entrypoint (Entrypoint + Cmd)
	Env        []string // environment variables from image config
	WorkingDir string   // working directory from image config
	User       string   // user/group from image config ("uid" or "uid:gid")
	Digest     string   // content hash of the image manifest
}

// DefaultCacheDir is the default OCI Layout cache location.
const DefaultCacheDir = "/var/omninode/images"

// Pull downloads an image from a registry, extracts layers to dest,
// and returns ImageInfo. Does not use local cache.
func Pull(ctx context.Context, imageRef string, dest string) (*ImageInfo, error) {
	if imageRef == "" {
		return nil, fmt.Errorf("imageRef must not be empty")
	}
	if dest == "" {
		return nil, fmt.Errorf("dest must not be empty")
	}

	ref, err := name.ParseReference(imageRef)
	if err != nil {
		return nil, fmt.Errorf("parse image ref %q: %w", imageRef, err)
	}

	desc, err := remote.Get(ref, remote.WithAuthFromKeychain(authn.DefaultKeychain))
	if err != nil {
		return nil, fmt.Errorf("fetch %q: %w", imageRef, err)
	}

	img, err := desc.Image()
	if err != nil {
		return nil, fmt.Errorf("resolve image %q: %w", imageRef, err)
	}

	return extractAndInspect(img, dest)
}

// PullCached pulls from the OCI Layout cache if present, otherwise
// from the registry. After a successful registry pull, caches the image.
func PullCached(ctx context.Context, imageRef string, dest string, cacheDir string) (*ImageInfo, error) {
	if imageRef == "" {
		return nil, fmt.Errorf("imageRef must not be empty")
	}
	if dest == "" {
		return nil, fmt.Errorf("dest must not be empty")
	}

	ref, err := name.ParseReference(imageRef)
	if err != nil {
		return nil, fmt.Errorf("parse image ref %q: %w", imageRef, err)
	}

	// Resolve to a canonical manifest digest for cache lookup.
	desc, err := remote.Get(ref, remote.WithAuthFromKeychain(authn.DefaultKeychain))
	if err != nil {
		return nil, fmt.Errorf("fetch %q: %w", imageRef, err)
	}
	manifestDigest := desc.Digest.String()

	// Try local cache first.
	if cacheDir != "" {
		if cached, err := cachedImage(cacheDir, manifestDigest); err == nil && cached != nil {
			return extractAndInspect(cached, dest)
		}
	}

	// Pull fresh from registry.
	img, err := desc.Image()
	if err != nil {
		return nil, fmt.Errorf("resolve image %q: %w", imageRef, err)
	}

	// Write to cache so subsequent pulls are local.
	if cacheDir != "" {
		if err := cacheImage(cacheDir, img); err != nil {
			log.Printf("WARN: cache image %s: %v", manifestDigest, err)
		}
	}

	return extractAndInspect(img, dest)
}

// PrePullImages pre-populates the OCI Layout cache with the given image
// references. Used during warm-pool initialization. Runs best-effort —
// failures are logged but not returned.
func PrePullImages(ctx context.Context, cacheDir string, imageRefs []string) {
	for _, ref := range imageRefs {
		log.Printf("Pre-pulling image %s", ref)
		prePullOne(ctx, cacheDir, ref)
	}
}

func prePullOne(ctx context.Context, cacheDir string, imageRef string) {
	r, err := name.ParseReference(imageRef)
	if err != nil {
		log.Printf("WARN: pre-pull parse %s: %v", imageRef, err)
		return
	}

	desc, err := remote.Get(r, remote.WithAuthFromKeychain(authn.DefaultKeychain))
	if err != nil {
		log.Printf("WARN: pre-pull fetch %s: %v", imageRef, err)
		return
	}

	// Already cached?
	manifestDigest := desc.Digest.String()
	if cacheDir != "" {
		if cached, err := cachedImage(cacheDir, manifestDigest); err == nil && cached != nil {
			return // already cached
		}
	}

	img, err := desc.Image()
	if err != nil {
		log.Printf("WARN: pre-pull resolve %s: %v", imageRef, err)
		return
	}

	if cacheDir != "" {
		if err := cacheImage(cacheDir, img); err != nil {
			log.Printf("WARN: pre-pull cache %s: %v", imageRef, err)
		}
	}
	log.Printf("Pre-pulled image %s (%s)", imageRef, manifestDigest)
}

// extractAndInspect extracts all layers from an image into dest and
// returns ImageInfo with metadata from the image config.
func extractAndInspect(img v1.Image, dest string) (*ImageInfo, error) {
	cf, err := img.ConfigFile()
	if err != nil {
		return nil, fmt.Errorf("get image config: %w", err)
	}
	cfg := cf.Config

	manifestDigest, err := img.Digest()
	if err != nil {
		return nil, fmt.Errorf("get image digest: %w", err)
	}

	// Extract layers in order (oldest to newest) into dest.
	layers, err := img.Layers()
	if err != nil {
		return nil, fmt.Errorf("get layers: %w", err)
	}
	for i, layer := range layers {
		rc, err := layer.Uncompressed()
		if err != nil {
			return nil, fmt.Errorf("get uncompressed layer %d: %w", i, err)
		}
		if err := extractLayer(rc, dest); err != nil {
			rc.Close()
			return nil, fmt.Errorf("extract layer %d: %w", i, err)
		}
		rc.Close()
	}

	// Resolve entrypoint following Docker convention:
	// If Entrypoint is set: result = Entrypoint + Cmd
	// If only Cmd is set: result = Cmd
	args := resolveEntrypoint(cfg.Entrypoint, cfg.Cmd)

	return &ImageInfo{
		RootFS:     dest,
		Entrypoint: args,
		Env:        cfg.Env,
		WorkingDir: cfg.WorkingDir,
		User:       cfg.User,
		Digest:     manifestDigest.String(),
	}, nil
}

// resolveEntrypoint follows Docker convention for combining Entrypoint and Cmd.
func resolveEntrypoint(entrypoint, cmd []string) []string {
	if len(entrypoint) > 0 {
		return append(entrypoint, cmd...)
	}
	return cmd
}

// --- OCI Layout cache helpers ---

// cachedImage looks up an image by its manifest digest in the OCI Layout cache.
func cachedImage(cacheDir, digest string) (v1.Image, error) {
	if _, err := os.Stat(filepath.Join(cacheDir, "oci-layout")); err != nil {
		return nil, fmt.Errorf("cache not found: %w", err)
	}
	lp, err := layout.FromPath(cacheDir)
	if err != nil {
		return nil, err
	}
	h, err := v1.NewHash(digest)
	if err != nil {
		return nil, err
	}
	return lp.Image(h)
}

// cacheImage writes an image into the OCI Layout cache.
// The image's manifest, config, and all layer blobs are stored
// content-addressably under blobs/sha256/.
func cacheImage(cacheDir string, img v1.Image) error {
	if err := ensureLayout(cacheDir); err != nil {
		return err
	}
	lp, err := layout.FromPath(cacheDir)
	if err != nil {
		return err
	}
	return lp.AppendImage(img)
}

// ensureLayout creates an empty OCI Layout at cacheDir if one doesn't exist.
func ensureLayout(cacheDir string) error {
	if _, err := os.Stat(filepath.Join(cacheDir, "oci-layout")); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}

	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		return err
	}
	ociLayout := []byte(`{"imageLayoutVersion": "1.0.0"}`)
	if err := os.WriteFile(filepath.Join(cacheDir, "oci-layout"), ociLayout, 0644); err != nil {
		return err
	}
	emptyIndex := []byte(`{"schemaVersion":2,"manifests":[]}`)
	return os.WriteFile(filepath.Join(cacheDir, "index.json"), emptyIndex, 0644)
}

// Ensure unused import suppression in tests.
var _ io.Reader
