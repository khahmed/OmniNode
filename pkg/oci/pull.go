package oci

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// Pull extracts an OCI image to a rootfs directory.
// For the demo, this creates a minimal rootfs with a busybox-like structure.
// In production, this would use containerd/skopeo for real image pulling.
func Pull(ctx context.Context, imageRef string, dest string) error {
	if imageRef == "" {
		return fmt.Errorf("image reference must not be empty")
	}
	if dest == "" {
		return fmt.Errorf("destination path must not be empty")
	}

	// Create the destination directory.
	if err := os.MkdirAll(dest, 0755); err != nil {
		return fmt.Errorf("create rootfs %s: %w", dest, err)
	}

	// Create basic filesystem structure.
	dirs := []string{
		"bin",
		"etc",
		"proc",
		"dev",
		"tmp",
		"usr",
		"usr/local",
		"usr/local/bin",
		"sys",
	}

	for _, d := range dirs {
		path := filepath.Join(dest, d)
		if err := os.MkdirAll(path, 0755); err != nil {
			return fmt.Errorf("create %s: %w", path, err)
		}
	}

	// Create /etc/resolv.conf for DNS resolution.
	resolvConf := []byte("nameserver 8.8.8.8\nnameserver 8.8.4.4\n")
	if err := os.WriteFile(filepath.Join(dest, "etc", "resolv.conf"), resolvConf, 0644); err != nil {
		return fmt.Errorf("write resolv.conf: %w", err)
	}

	// Create /etc/hosts with basic entries.
	hosts := []byte("127.0.0.1 localhost\n::1 localhost ip6-localhost ip6-loopback\n")
	if err := os.WriteFile(filepath.Join(dest, "etc", "hosts"), hosts, 0644); err != nil {
		return fmt.Errorf("write hosts: %w", err)
	}

	// Create a simple echo server script for the demo benchmark.
	echoServer := `#!/bin/sh
# echo_server - simple benchmark echo server for OmniNode
# Listens on port 8080 and echoes back received data.
#
# In production, this would be a compiled binary.
PORT=${PORT:-8080}
while true; do
	nc -l -p $PORT -e /bin/cat 2>/dev/null || \
		/usr/bin/nc -l -p $PORT -e /bin/cat 2>/dev/null || \
		/bin/busybox nc -l -p $PORT -e /bin/cat 2>/dev/null || \
		( echo "echo_server: no netcat found"; sleep 5 )
done
`
	echoServerPath := filepath.Join(dest, "bin", "echo_server")
	if err := os.WriteFile(echoServerPath, []byte(echoServer), 0755); err != nil {
		return fmt.Errorf("write echo_server: %w", err)
	}

	return nil
}
