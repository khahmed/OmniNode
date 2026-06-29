// Package ebpf provides eBPF program compilation (via clang) and loading
// (via cilium/ebpf). Used to attach XDP programs for network optimization.
package ebpf

import (
	"fmt"
	"net"
	"os"
	"os/exec"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
)

// CompileOpts controls eBPF compilation behaviour.
type CompileOpts struct {
	OutputPath string // if empty, derived from src (src.o)
	Debug      bool   // enable debug output from clang
}

// Compile compiles a C source file to a BPF ELF object file using clang.
// Returns the path to the compiled object file.
func Compile(src string, opts CompileOpts) (string, error) {
	if _, err := os.Stat(src); err != nil {
		return "", fmt.Errorf("ebpf compile: source %s: %w", src, err)
	}

	out := opts.OutputPath
	if out == "" {
		out = src + ".o"
	}

	args := []string{"-O2", "-target", "bpf", "-c", src, "-o", out}
	if opts.Debug {
		args = append([]string{"-g"}, args...)
	}
	cmd := exec.Command("clang", args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("ebpf compile clang: %w\n%s", err, output)
	}

	return out, nil
}

// LoadXDP loads an XDP program from a compiled ELF file and attaches it to
// the given network interface name (e.g. "eth0"). Returns a detach function
// that removes the program.
func LoadXDP(elfPath string, iface string) (func() error, error) {
	spec, err := ebpf.LoadCollectionSpec(elfPath)
	if err != nil {
		return nil, fmt.Errorf("ebpf load spec %s: %w", elfPath, err)
	}

	coll, err := ebpf.NewCollection(spec)
	if err != nil {
		return nil, fmt.Errorf("ebpf new collection: %w", err)
	}

	prog, ok := coll.Programs["xdp_sock_prog"]
	if !ok {
		coll.Close()
		return nil, fmt.Errorf("ebpf: no program named xdp_sock_prog in %s", elfPath)
	}

	// Resolve interface name to index.
	ifaceIndex, err := net.InterfaceByName(iface)
	if err != nil {
		coll.Close()
		return nil, fmt.Errorf("ebpf: interface %q: %w", iface, err)
	}

	lnk, err := link.AttachXDP(link.XDPOptions{
		Program:   prog,
		Interface: ifaceIndex.Index,
	})
	if err != nil {
		coll.Close()
		return nil, fmt.Errorf("ebpf attach xdp: %w", err)
	}

	detach := func() error {
		if err := lnk.Close(); err != nil {
			return fmt.Errorf("ebpf detach xdp: %w", err)
		}
		coll.Close()
		return nil
	}

	return detach, nil
}
