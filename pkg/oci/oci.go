// Package oci provides helpers for OCI bundle generation and runc lifecycle
// management. Used by the node harness to run workloads in containers.
package oci

import (
	"fmt"
	"os/exec"

	specs "github.com/opencontainers/runtime-spec/specs-go"
)

// BundleConfig specifies resource limits and capabilities for a container.
type BundleConfig struct {
	CPUMillicores int64
	MemoryBytes   int64
	EnableBPF     bool // adds CAP_BPF and CAP_NET_ADMIN
	UserNamespace bool // enable User namespace for defense-in-depth isolation
}

// Bundle represents a prepared OCI bundle directory.
type Bundle struct {
	RootFS string    // path to root filesystem
	Config specs.Spec // OCI runtime-spec configuration
}

// RunState represents the state of a runc container.
type RunState struct {
	ID     string
	Status string // "created", "running", "stopped"
	PID    int
	Bundle string
}

const runcRoot = "/tmp/omninode/runc"

// runcNotFoundError is returned when the runc binary cannot be found.
var errRuncNotFound = fmt.Errorf("runc not found in PATH")

// Runtime manages runc container lifecycle.
type Runtime struct {
	runcPath string // path to runc binary
}

// New creates a new Runtime. It looks for the runc binary in PATH.
// If runc is not found, all lifecycle operations will return an error.
func New() *Runtime {
	r := &Runtime{}
	path, err := exec.LookPath("runc")
	if err == nil {
		r.runcPath = path
	}
	return r
}

// runcCmd creates an exec.Cmd for the runc binary with the given arguments.
// If the runc binary was not found at initialization, this returns nil.
func (r *Runtime) runcCmd(args ...string) *exec.Cmd {
	if r.runcPath == "" {
		return nil
	}
	allArgs := append([]string{"--root", runcRoot}, args...)
	return exec.Command(r.runcPath, allArgs...)
}

// checkRunc returns an error if the runc binary is not configured.
func (r *Runtime) checkRunc() error {
	if r.runcPath == "" {
		return errRuncNotFound
	}
	return nil
}
