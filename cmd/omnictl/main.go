// OmniNode CLI — omnictl
//
// Usage:
//   omnictl submit <image-ref> [--label k=v] [--cpu N] [--memory N] [--qm-addr host:port]
//   omnictl nodes [--qm-addr host:port]
//   omnictl status <workload-id> [--qm-addr host:port]
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/khalid/omninode/proto/harnesspb"
	"github.com/khalid/omninode/proto/qmpb"
	"github.com/khalid/omninode/proto/typespb"
	"github.com/khalid/omninode/pkg/workload"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	subcommand := os.Args[1]
	args := os.Args[2:] // remaining args for the subcommand

	switch subcommand {
	case "submit":
		runSubmit(args)
	case "nodes":
		runNodes(args)
	case "status":
		runStatus(args)
	case "benchmark":
		runBenchmark(args)
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand: %s\n\n", subcommand)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Print(`OmniNode CLI — omnictl

Usage:
  omnictl submit [flags] <image-ref>
    --label key=val     workload labels (repeatable)
    --cpu N             CPU millicores (default 1000)
    --memory N          memory bytes (default 268435456)
    --qm-addr host:port QM gRPC address (default "localhost:9000")
    Flags must be placed before the image-ref argument.

  omnictl nodes [flags]
    --qm-addr host:port QM gRPC address (default "localhost:9000")

  omnictl status <workload-id> [flags]
    --qm-addr host:port QM gRPC address (default "localhost:9000")
`)
}

func qmAddrFromFlags(fs *flag.FlagSet) string {
	addr := fs.Lookup("qm-addr")
	if addr == nil {
		return "localhost:9000"
	}
	return addr.Value.String()
}

// --- submit ---

func runSubmit(args []string) {
	fs := flag.NewFlagSet("submit", flag.ExitOnError)
	labels := fsMultiString(fs, "label", "workload labels (key=val)")
	cpu := fs.Int("cpu", 1000, "CPU millicores")
	mem := fs.Int64("memory", 256<<20, "memory bytes")
	qmAddr := fs.String("qm-addr", "localhost:9000", "QM gRPC address")
	fs.Parse(args)

	imageRef := fs.Arg(0)
	if imageRef == "" {
		fmt.Fprintln(os.Stderr, "error: image-ref is required")
		fmt.Fprintln(os.Stderr, "Usage: omnictl submit <image-ref> [flags]")
		os.Exit(1)
	}

	labelMap := make(map[string]string)
	for _, l := range *labels {
		parts := strings.SplitN(l, "=", 2)
		if len(parts) != 2 {
			fmt.Fprintf(os.Stderr, "error: invalid label format %q (use key=val)\n", l)
			os.Exit(1)
		}
		labelMap[parts[0]] = parts[1]
	}

	wl := workload.New(
		fmt.Sprintf("wl-%d", time.Now().UnixNano()),
		imageRef,
		labelMap,
		int32(*cpu),
		*mem,
	)

	if err := wl.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "error: invalid workload: %v\n", err)
		os.Exit(1)
	}

	// Dial QM and submit.
	conn, err := grpc.NewClient(*qmAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: connect to QM at %s: %v\n", *qmAddr, err)
		os.Exit(1)
	}
	defer conn.Close()

	client := qmpb.NewQueueManagerClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	result, err := client.SubmitWorkload(ctx, &qmpb.SubmitWorkloadRequest{
		Workload: wl.Workload,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: submit failed: %v\n", err)
		os.Exit(1)
	}

	// Print result.
	printPlacement(wl.Id, wl.ImageRef, wl.Labels, result)
}

func printPlacement(id, imageRef string, labels map[string]string, result *qmpb.PlacementResult) {
	fmt.Printf("\n━━━ OmniNode Workload Submission ━━━━━━━━━━━━━━━━━━━━━━━━━\n\n")
	fmt.Printf("  Workload:      %s\n", id)
	fmt.Printf("  Image:         %s\n", imageRef)

	if len(labels) > 0 {
		fmt.Printf("  Labels:        ")
		first := true
		for k, v := range labels {
			if !first {
				fmt.Printf("                 ")
			}
			fmt.Printf("%s=%s\n", k, v)
			first = false
		}
	}

	if result.Accepted {
		fmt.Printf("  Assigned to:   %s (%s)\n", result.TargetNodeId, result.PoolName)
		if result.Baseline != nil {
			fmt.Printf("\n  ┌──────────────┬──────────┐\n")
			fmt.Printf("  │ Metric       │ Baseline │\n")
			fmt.Printf("  ├──────────────┼──────────┤\n")
			fmt.Printf("  │ p50 latency  │ %6.2f ms │\n", result.Baseline.P50LatencyMs)
			fmt.Printf("  │ p99 latency  │ %6.2f ms │\n", result.Baseline.P99LatencyMs)
			fmt.Printf("  │ Throughput   │ %6.0f rps │\n", result.Baseline.ThroughputRps)
			fmt.Printf("  └──────────────┴──────────┘\n")
		}
		fmt.Printf("\n  ✓ Workload accepted\n")
	} else {
		fmt.Printf("  ✗ Rejected:    %s\n", result.RejectReason)
	}
	fmt.Println("")
}

// --- nodes ---

func runNodes(args []string) {
	fs := flag.NewFlagSet("nodes", flag.ExitOnError)
	qmAddr := fs.String("qm-addr", "localhost:9000", "QM gRPC address")
	fs.Parse(args)

	conn, err := grpc.NewClient(*qmAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: connect to QM at %s: %v\n", *qmAddr, err)
		os.Exit(1)
	}
	defer conn.Close()

	// Try to query known nodes via NodeHarness status discovery.
	// For now, show what we can discover.
	fmt.Printf("\n━━━ OmniNode Nodes ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n\n")

	// Query node-a and node-b directly on their default ports.
	nodeAddresses := []struct {
		id  string
		addr string
	}{
		{"node-a", "127.0.0.1:9001"},
		{"node-b", "127.0.0.1:9002"},
	}

	for _, n := range nodeAddresses {
		state, err := queryNodeStatus(n.addr)
		if err != nil {
			fmt.Printf("  %-8s  ✗ unreachable (%v)\n", n.id, err)
		} else {
			pool := "—"
			if state.CurrentPool != "" {
				pool = state.CurrentPool
			}
			status := "healthy"
			if !state.Healthy {
				status = "unhealthy"
			}
			fmt.Printf("  %-8s  %-16s  pool=%-20s  workloads=%d  %s\n",
				n.id, n.addr, pool, state.RunningWorkloads, status)
		}
	}
	fmt.Println("")
}

func queryNodeStatus(addr string) (*harnesspb.NodeState, error) {
	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	client := harnesspb.NewNodeHarnessClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	return client.NodeStatus(ctx, &harnesspb.NodeStatusRequest{NodeId: addr})
}

// --- status ---

func runStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	fs.Parse(args)

	workloadID := fs.Arg(0)
	if workloadID == "" {
		fmt.Fprintln(os.Stderr, "error: workload-id is required")
		fmt.Fprintln(os.Stderr, "Usage: omnictl status <workload-id> [flags]")
		os.Exit(1)
	}

	fmt.Printf("\n━━━ Workload Status ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n\n")
	fmt.Printf("  Workload ID:   %s\n", workloadID)
	fmt.Printf("  Status:        submitted (benchmark results not yet available via CLI)\n")
	fmt.Printf("  Check node logs for detailed results.\n")
	fmt.Println("")
}

// --- benchmark ---

func runBenchmark(args []string) {
	fs := flag.NewFlagSet("benchmark", flag.ExitOnError)
	fs.Parse(args)

	workloadID := fs.Arg(0)
	if workloadID == "" {
		fmt.Fprintln(os.Stderr, "error: workload-id is required")
		fmt.Fprintln(os.Stderr, "Usage: omnictl benchmark <workload-id> [flags]")
		os.Exit(1)
	}

	fmt.Printf("\n━━━ Benchmark Results ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n\n")
	fmt.Printf("  Workload ID:   %s\n", workloadID)
	fmt.Printf("  Status:        benchmark results are logged by the node harness.\n")
	fmt.Printf("  Check node logs or the Knowledge Base workspace for results.\n")
	fmt.Println("")
}

// fsMultiString implements a repeatable string flag (--label k=v --label k2=v2).
func fsMultiString(fs *flag.FlagSet, name, usage string) *[]string {
	var values []string
	fs.Func(name, usage, func(val string) error {
		values = append(values, val)
		return nil
	})
	return &values
}

// Ensure imports are used.
var _ = (*typespb.BenchmarkResult)(nil)
var _ = workload.New
