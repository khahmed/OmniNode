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

// tarEntry represents a single entry from a tar stream.
type tarEntry struct {
	header *tar.Header
	data   []byte // buffered file content for regular files
}

// extractLayer extracts a single tar stream (from one OCI layer) into dest,
// applying OCI whiteout conventions:
//
//   - File whiteout: a tar entry named ".wh.<filename>" removes the file
//     "<filename>" from the parent directory.
//   - Opaque whiteout: a tar entry named ".wh..wh..opq" removes all children
//     of the parent directory.
//
// Layers are extracted in order (base layer first, then each subsequent layer),
// so whiteouts from later layers correctly override files from earlier layers.
func extractLayer(r io.Reader, dest string) error {
	tr := tar.NewReader(r)

	// First pass: collect regular tar entries and whiteout entries.
	// Whiteouts are processed BEFORE regular entries within the same layer
	// so that deletions happen before potentially-replacing files are written.
	var whiteouts []*tar.Header
	var entries []*tarEntry

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar header: %w", err)
		}

		// Sanitize and protect against path traversal.
		hdr.Name = filepath.Clean(hdr.Name)
		if hdr.Name == "." || hdr.Name == "/" {
			continue
		}
		if strings.HasPrefix(hdr.Name, "..") {
			continue // refuse path traversal
		}

		base := filepath.Base(hdr.Name)
		if strings.HasPrefix(base, whiteoutPrefix) {
			whiteouts = append(whiteouts, hdr)
			continue
		}

		// Buffer file content for two-pass safety.
		te := &tarEntry{header: hdr}
		if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
			data, err := io.ReadAll(tr)
			if err != nil {
				return fmt.Errorf("read file %q: %w", hdr.Name, err)
			}
			te.data = data
		}
		entries = append(entries, te)
	}

	// Phase 2: apply whiteouts (deletions before creations).
	for _, wo := range whiteouts {
		if err := applyWhiteout(dest, wo); err != nil {
			return fmt.Errorf("apply whiteout %q: %w", wo.Name, err)
		}
	}

	// Phase 3: extract regular entries.
	for _, e := range entries {
		if err := extractEntry(dest, e); err != nil {
			return fmt.Errorf("extract %q: %w", e.header.Name, err)
		}
	}

	return nil
}

// applyWhiteout handles a whiteout tar entry.
func applyWhiteout(dest string, hdr *tar.Header) error {
	base := filepath.Base(hdr.Name)
	dir := filepath.Dir(hdr.Name)
	targetDir := filepath.Join(dest, dir)

	if base == opaqueWhiteout {
		// Opaque whiteout: remove ALL children of the parent directory.
		entries, err := os.ReadDir(targetDir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil // directory doesn't exist, nothing to clear
			}
			return err
		}
		var errs []string
		for _, e := range entries {
			if err := os.RemoveAll(filepath.Join(targetDir, e.Name())); err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", e.Name(), err))
			}
		}
		if len(errs) > 0 {
			return fmt.Errorf("opaque whiteout errors: %s", strings.Join(errs, "; "))
		}
		return nil
	}

	// File whiteout: remove the file whose name is the whiteout entry's name
	// without the ".wh." prefix.
	whiteoutedName := strings.TrimPrefix(base, whiteoutPrefix)
	targetPath := filepath.Join(targetDir, whiteoutedName)
	return os.RemoveAll(targetPath)
}

// extractEntry creates a single filesystem entry from a tar entry.
func extractEntry(dest string, e *tarEntry) error {
	hdr := e.header
	path := filepath.Join(dest, hdr.Name)

	// Ensure parent directory exists.
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return fmt.Errorf("mkdir %q: %w", parent, err)
	}

	switch hdr.Typeflag {
	case tar.TypeDir:
		if err := os.MkdirAll(path, os.FileMode(hdr.Mode)&0777|os.ModeDir); err != nil {
			return fmt.Errorf("mkdir %q: %w", path, err)
		}

	case tar.TypeReg, tar.TypeRegA:
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0777)
		if err != nil {
			return fmt.Errorf("create %q: %w", path, err)
		}
		if _, err := f.Write(e.data); err != nil {
			f.Close()
			return fmt.Errorf("write %q: %w", path, err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("close %q: %w", path, err)
		}

	case tar.TypeSymlink:
		// Remove existing file if present to avoid EEXIST.
		os.RemoveAll(path)
		if err := os.Symlink(hdr.Linkname, path); err != nil {
			return fmt.Errorf("symlink %q -> %q: %w", path, hdr.Linkname, err)
		}

	case tar.TypeLink:
		// Hardlink target is relative to the extraction root.
		linkTarget := filepath.Join(dest, hdr.Linkname)
		os.RemoveAll(path)
		if err := os.Link(linkTarget, path); err != nil {
			return fmt.Errorf("hardlink %q -> %q: %w", path, hdr.Linkname, err)
		}

	default:
		// Skip unsupported types (char, block, fifo) silently.
		// These are uncommon in container images and would require
		// privileges to create anyway.
	}

	return nil
}
