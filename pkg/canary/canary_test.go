package canary

import (
	"context"
	"testing"

	"github.com/khalid/omninode/pkg/workload"
)

func TestVerify_ValidInput(t *testing.T) {
	v := New()
	w := workload.New("wl-test", "img:latest", map[string]string{"runtime": "go-grpc"}, 100, 1024)
	err := v.Verify(context.Background(), *w, "/path/to/xdp.o")
	if err != nil {
		t.Fatalf("Verify() with valid input should succeed, got: %v", err)
	}
}

func TestVerify_EmptyEBPFObject(t *testing.T) {
	v := New()
	w := workload.New("wl-test", "img:latest", nil, 100, 1024)
	err := v.Verify(context.Background(), *w, "")
	if err == nil {
		t.Fatal("expected error for empty ebpf object path")
	}
}

func TestVerify_EmptyWorkloadID(t *testing.T) {
	v := New()
	w := workload.New("", "img:latest", nil, 100, 1024)
	err := v.Verify(context.Background(), *w, "/path/to/xdp.o")
	if err == nil {
		t.Fatal("expected error for empty workload id")
	}
}

func TestVerify_NilContext(t *testing.T) {
	v := New()
	w := workload.New("wl-test", "img:latest", nil, 100, 1024)
	err := v.Verify(nil, *w, "/path/to/xdp.o")
	if err == nil {
		t.Fatal("expected error for nil context")
	}
}

func TestVerify_CancelledContext(t *testing.T) {
	v := New()
	w := workload.New("wl-cancel", "img:latest", nil, 100, 1024)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // immediately cancel
	err := v.Verify(ctx, *w, "/path/to/xdp.o")
	if err == nil {
		t.Fatal("expected error for cancelled context")
	}
}
