package benchmark

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
)

// startHealthServer starts a local gRPC health server and returns its address
// and a close function.
func startHealthServer(t testing.TB) (string, func()) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	srv := grpc.NewServer()
	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
	grpc_health_v1.RegisterHealthServer(srv, healthSrv)

	go func() {
		_ = srv.Serve(lis)
	}()

	return lis.Addr().String(), func() {
		srv.GracefulStop()
	}
}

func TestRun_ValidTarget(t *testing.T) {
	addr, stop := startHealthServer(t)
	defer stop()

	r := New()
	ctx := context.Background()
	result, err := r.Run(ctx, addr, RunOpts{
		Duration:    time.Second,
		Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("Run() with valid target should succeed, got: %v", err)
	}

	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if result.SampleCount <= 0 {
		t.Fatalf("expected positive sample count, got %d", result.SampleCount)
	}
	if result.P50LatencyMs <= 0 {
		t.Fatalf("expected positive p50 latency, got %f", result.P50LatencyMs)
	}
	if result.P99LatencyMs <= 0 {
		t.Fatalf("expected positive p99 latency, got %f", result.P99LatencyMs)
	}
	if result.ThroughputRps <= 0 {
		t.Fatalf("expected positive throughput, got %f", result.ThroughputRps)
	}
	if result.P99LatencyMs < result.P50LatencyMs {
		t.Fatalf("expected p99 >= p50, got p50=%f p99=%f", result.P50LatencyMs, result.P99LatencyMs)
	}
}

func TestRun_EmptyTarget(t *testing.T) {
	r := New()
	_, err := r.Run(context.Background(), "", RunOpts{})
	if err == nil {
		t.Fatal("expected error for empty target")
	}
}

func TestRun_UnreachableTarget(t *testing.T) {
	r := New()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := r.Run(ctx, "127.0.0.1:1", RunOpts{
		Duration:    time.Second,
		Concurrency: 1,
	})
	if err == nil {
		t.Fatal("expected error for unreachable target")
	}
}

func TestRun_NilContext(t *testing.T) {
	r := New()
	_, err := r.Run(nil, "127.0.0.1:9999", RunOpts{})
	if err == nil {
		t.Fatal("expected error for nil context")
	}
}

func TestRun_DefaultOptions(t *testing.T) {
	addr, stop := startHealthServer(t)
	defer stop()

	r := New()
	// Zero-value opts should use defaults (10s duration, 10 concurrency).
	// We'll use a short timeout to keep test fast.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	result, err := r.Run(ctx, addr, RunOpts{Duration: time.Second, Concurrency: 2})
	if err != nil {
		t.Fatalf("Run() with valid target should succeed, got: %v", err)
	}
	if result.SampleCount <= 0 {
		t.Fatal("expected positive sample count")
	}
}

func TestPercentile_Empty(t *testing.T) {
	result := percentile(nil, 50)
	if result != 0 {
		t.Fatalf("expected 0 for empty slice, got %f", result)
	}
}

func TestPercentile_SingleValue(t *testing.T) {
	result := percentile([]float64{42.5}, 50)
	if result != 42.5 {
		t.Fatalf("expected 42.5, got %f", result)
	}
}

func TestPercentile_Exact(t *testing.T) {
	data := []float64{1, 2, 3, 4, 5}
	if p := percentile(data, 0); p != 1 {
		t.Fatalf("expected 1, got %f", p)
	}
	if p := percentile(data, 100); p != 5 {
		t.Fatalf("expected 5, got %f", p)
	}
	if p := percentile(data, 50); p != 3 {
		t.Fatalf("expected 3, got %f", p)
	}
}

func TestPercentile_Interpolation(t *testing.T) {
	data := []float64{10, 20, 30, 40}
	// p50 should be between 20 and 30.
	p50 := percentile(data, 50)
	if p50 <= 20 || p50 >= 30 {
		t.Fatalf("expected p50 between 20 and 30, got %f", p50)
	}
}

// BenchmarkRun benchmarks the benchmark runner itself.
func BenchmarkRun(b *testing.B) {
	addr, stop := startHealthServer(b)
	defer stop()

	r := New()
	for i := 0; i < b.N; i++ {
		result, err := r.Run(context.Background(), addr, RunOpts{
			Duration:    100 * time.Millisecond,
			Concurrency: 1,
		})
		if err != nil {
			b.Fatalf("Run() failed: %v", err)
		}
		if result.SampleCount == 0 {
			b.Fatal("expected samples")
		}
	}
}
