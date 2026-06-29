// Package benchmark provides workload performance measurement utilities,
// measuring gRPC latency and throughput for targets.
package benchmark

import (
	"context"
	"fmt"
	"log"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/khalid/omninode/proto/typespb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
)

// RunOpts configures a benchmark run.
type RunOpts struct {
	Duration    time.Duration
	Concurrency int
}

// Runner executes gRPC benchmarks against targets.
type Runner struct{}

// New creates a new benchmark Runner.
func New() *Runner {
	return &Runner{}
}

// Run executes a gRPC benchmark against the target address.
// It measures round-trip latency and calculates p50, p99, and throughput.
func (r *Runner) Run(ctx context.Context, target string, opts RunOpts) (*typespb.BenchmarkResult, error) {
	if ctx == nil {
		return nil, fmt.Errorf("benchmark: context must not be nil")
	}
	if target == "" {
		return nil, fmt.Errorf("benchmark: target must not be empty")
	}

	duration := opts.Duration
	if duration <= 0 {
		duration = 10 * time.Second
	}
	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = 10
	}

	log.Printf("[benchmark] starting benchmark against %s (duration=%v, concurrency=%d)", target, duration, concurrency)

	conn, err := grpc.NewClient(target,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, fmt.Errorf("benchmark: failed to dial %q: %w", target, err)
	}
	defer conn.Close()

	var (
		mu        sync.Mutex
		latencies []float64
		errors    int32
		wg        sync.WaitGroup
		startTime = time.Now()
	)

	benchCtx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()

	healthClient := grpc_health_v1.NewHealthClient(conn)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(50 * time.Millisecond)
			defer ticker.Stop()

			for {
				select {
				case <-benchCtx.Done():
					return
				case <-ticker.C:
					start := time.Now()
					_, err := healthClient.Check(benchCtx, &grpc_health_v1.HealthCheckRequest{})
					elapsed := time.Since(start).Seconds() * 1000

					mu.Lock()
					if err != nil {
						errors++
					} else {
						latencies = append(latencies, elapsed)
					}
					mu.Unlock()
				}
			}
		}()
	}

	wg.Wait()
	actualDuration := time.Since(startTime)

	mu.Lock()
	defer mu.Unlock()

	if len(latencies) == 0 {
		return nil, fmt.Errorf("benchmark: no successful requests against %q (errors=%d)", target, errors)
	}

	sort.Float64s(latencies)

	p50 := percentile(latencies, 50)
	p99 := percentile(latencies, 99)

	throughput := float64(len(latencies)) / actualDuration.Seconds()

	result := &typespb.BenchmarkResult{
		P50LatencyMs:  p50,
		P99LatencyMs:  p99,
		ThroughputRps: throughput,
		SampleCount:   int32(len(latencies)),
	}

	log.Printf("[benchmark] completed: p50=%.2fms p99=%.2fms throughput=%.1f rps samples=%d errors=%d",
		p50, p99, throughput, len(latencies), errors)

	return result, nil
}

// percentile returns the value at the given percentile (0-100) from sorted data.
func percentile(sorted []float64, pct float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if pct <= 0 {
		return sorted[0]
	}
	if pct >= 100 {
		return sorted[len(sorted)-1]
	}

	idx := pct / 100.0 * float64(len(sorted)-1)
	lower := int(math.Floor(idx))
	upper := int(math.Ceil(idx))
	if lower == upper {
		return sorted[lower]
	}
	fraction := idx - float64(lower)
	return sorted[lower] + fraction*(sorted[upper]-sorted[lower])
}
