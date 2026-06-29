package oci

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// runcStateJSON mirrors the JSON output of `runc state <id>`.
type runcStateJSON struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	PID      int    `json:"pid"`
	Bundle   string `json:"bundle"`
}

// Create creates a new container using `runc create`.
func (r *Runtime) Create(ctx context.Context, id string, bundle *Bundle) error {
	if err := r.checkRunc(); err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("container id must not be empty")
	}
	if bundle == nil {
		return fmt.Errorf("bundle must not be nil")
	}

	// The bundle directory is the parent of rootfs.
	bundleDir := filepath.Dir(bundle.RootFS)
	if fi, err := os.Stat(bundleDir); err != nil {
		return fmt.Errorf("bundle directory %s: %w", bundleDir, err)
	} else if !fi.IsDir() {
		return fmt.Errorf("bundle path %s is not a directory", bundleDir)
	}

	cmd := r.runcCmd("create", "-b", bundleDir, id)
	if cmd == nil {
		return errRuncNotFound
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("runc create: %w\noutput: %s", err, string(out))
	}
	return nil
}

// Start starts a previously created container using `runc start`.
func (r *Runtime) Start(ctx context.Context, id string) error {
	if err := r.checkRunc(); err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("container id must not be empty")
	}

	cmd := r.runcCmd("start", id)
	if cmd == nil {
		return errRuncNotFound
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("runc start: %w\noutput: %s", err, string(out))
	}
	return nil
}

// Stop stops a running container using `runc stop`.
func (r *Runtime) Stop(ctx context.Context, id string) error {
	if err := r.checkRunc(); err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("container id must not be empty")
	}

	cmd := r.runcCmd("stop", id)
	if cmd == nil {
		return errRuncNotFound
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("runc stop: %w\noutput: %s", err, string(out))
	}
	return nil
}

// Delete removes a container using `runc delete`.
func (r *Runtime) Delete(ctx context.Context, id string) error {
	if err := r.checkRunc(); err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("container id must not be empty")
	}

	cmd := r.runcCmd("delete", id)
	if cmd == nil {
		return errRuncNotFound
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("runc delete: %w\noutput: %s", err, string(out))
	}
	return nil
}

// State queries the state of a container using `runc state` and returns a
// parsed RunState.
func (r *Runtime) State(ctx context.Context, id string) (*RunState, error) {
	if err := r.checkRunc(); err != nil {
		return nil, err
	}
	if id == "" {
		return nil, fmt.Errorf("container id must not be empty")
	}

	cmd := r.runcCmd("state", id)
	if cmd == nil {
		return nil, errRuncNotFound
	}

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("runc state: %w\noutput: %s", err, string(out))
	}

	var s runcStateJSON
	if err := json.Unmarshal(out, &s); err != nil {
		return nil, fmt.Errorf("parse runc state JSON: %w", err)
	}

	return &RunState{
		ID:     s.ID,
		Status: s.Status,
		PID:    s.PID,
		Bundle: s.Bundle,
	}, nil
}
