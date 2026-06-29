package capability

import (
	"testing"

	"github.com/khalid/omninode/proto/typespb"
	"google.golang.org/protobuf/proto"
)

func TestNew(t *testing.T) {
	v := New("node-a", []string{"go-grpc-optimized"})

	if v.NodeId != "node-a" {
		t.Errorf("expected node_id node-a, got %s", v.NodeId)
	}
	if len(v.PoolNames) != 1 || v.PoolNames[0] != "go-grpc-optimized" {
		t.Errorf("expected [go-grpc-optimized], got %v", v.PoolNames)
	}
}

func TestNewNilPools(t *testing.T) {
	v := New("node-a", nil)
	if v.PoolNames == nil {
		t.Fatal("expected non-nil PoolNames")
	}
	if len(v.PoolNames) != 0 {
		t.Errorf("expected empty PoolNames, got %v", v.PoolNames)
	}
}

func TestMatches(t *testing.T) {
	tests := []struct {
		name   string
		v      *Vector
		labels map[string]string
		want   bool
	}{
		{
			name:   "nil vector",
			v:      nil,
			labels: map[string]string{"runtime": "go-grpc"},
			want:   false,
		},
		{
			name:   "no pool names",
			v:      New("node-a", nil),
			labels: map[string]string{"runtime": "go-grpc"},
			want:   false,
		},
		{
			name:   "empty labels",
			v:      New("node-a", []string{"go-grpc-optimized"}),
			labels: map[string]string{},
			want:   false,
		},
		{
			name:   "exact pool name match via runtime label",
			v:      New("node-a", []string{"go-grpc-optimized"}),
			labels: map[string]string{"runtime": "go-grpc-optimized"},
			want:   true,
		},
		{
			name:   "prefix match via runtime label",
			v:      New("node-a", []string{"go-grpc-optimized"}),
			labels: map[string]string{"runtime": "go-grpc"},
			want:   true,
		},
		{
			name:   "component match via runtime label",
			v:      New("node-a", []string{"go-grpc-optimized"}),
			labels: map[string]string{"runtime": "grpc"},
			want:   true,
		},
		{
			name:   "non-matching label rejected",
			v:      New("node-a", []string{"go-grpc-optimized"}),
			labels: map[string]string{"runtime": "postgres"},
			want:   false,
		},
		{
			name:   "matches any pool in multi-pool node",
			v:      New("node-a", []string{"go-grpc-optimized", "database-optimized"}),
			labels: map[string]string{"runtime": "database"},
			want:   true, // "database" is a component of "database-optimized"
		},
		{
			name:   "second pool matches none",
			v:      New("node-a", []string{"go-grpc-optimized", "ml-training-optimized"}),
			labels: map[string]string{"runtime": "postgres"},
			want:   false,
		},
		{
			name:   "any label key can match",
			v:      New("node-a", []string{"go-grpc-optimized"}),
			labels: map[string]string{"pool": "go-grpc"},
			want:   true,
		},
		{
			name:   "multiple labels one matches",
			v:      New("node-a", []string{"go-grpc-optimized"}),
			labels: map[string]string{"type": "inference", "runtime": "go-grpc"},
			want:   true,
		},
		{
			name:   "empty label value skipped",
			v:      New("node-a", []string{"go-grpc-optimized"}),
			labels: map[string]string{"runtime": ""},
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.v.Matches(tt.labels)
			if got != tt.want {
				t.Errorf("Matches(%v) = %v, want %v", tt.labels, got, tt.want)
			}
		})
	}
}

func TestProtoRoundTrip(t *testing.T) {
	orig := New("node-b", []string{"database-optimized", "ml-training-optimized"})

	data, err := proto.Marshal(orig.CapabilityVector)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}

	parsed := &typespb.CapabilityVector{}
	if err := proto.Unmarshal(data, parsed); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	round := &Vector{CapabilityVector: parsed}

	if round.NodeId != orig.NodeId {
		t.Errorf("node_id: got %q, want %q", round.NodeId, orig.NodeId)
	}
	if len(round.PoolNames) != len(orig.PoolNames) {
		t.Fatalf("pool count: got %d, want %d", len(round.PoolNames), len(orig.PoolNames))
	}
	for i := range orig.PoolNames {
		if round.PoolNames[i] != orig.PoolNames[i] {
			t.Errorf("pool[%d]: got %q, want %q", i, round.PoolNames[i], orig.PoolNames[i])
		}
	}
}
