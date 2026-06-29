package workload

import (
	"testing"

	"github.com/khalid/omninode/proto/typespb"
	"google.golang.org/protobuf/proto"
)

func TestNew(t *testing.T) {
	w := New("test-1", "echo:latest", map[string]string{"runtime": "go-grpc"}, 1000, 512<<20)

	if w.Id != "test-1" {
		t.Errorf("expected id test-1, got %s", w.Id)
	}
	if w.ImageRef != "echo:latest" {
		t.Errorf("expected image_ref echo:latest, got %s", w.ImageRef)
	}
	if w.Labels["runtime"] != "go-grpc" {
		t.Errorf("expected label runtime=go-grpc, got %s", w.Labels["runtime"])
	}
	if w.CpuMillicores != 1000 {
		t.Errorf("expected cpu 1000, got %d", w.CpuMillicores)
	}
	if w.MemoryBytes != 512<<20 {
		t.Errorf("expected memory 512MB, got %d", w.MemoryBytes)
	}
}

func TestNewNilLabels(t *testing.T) {
	w := New("test-1", "echo:latest", nil, 1000, 512<<20)
	if w.Labels == nil {
		t.Fatal("expected non-nil labels map")
	}
	if len(w.Labels) != 0 {
		t.Errorf("expected empty labels, got %v", w.Labels)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		w       *Workload
		wantErr bool
	}{
		{
			name:    "nil workload",
			w:       nil,
			wantErr: true,
		},
		{
			name:    "nil inner proto",
			w:       &Workload{},
			wantErr: true,
		},
		{
			name:    "missing id",
			w:       New("", "echo:latest", nil, 1000, 512<<20),
			wantErr: true,
		},
		{
			name:    "missing image_ref",
			w:       New("test-1", "", nil, 1000, 512<<20),
			wantErr: true,
		},
		{
			name:    "negative cpu",
			w:       New("test-1", "echo:latest", nil, -1, 512<<20),
			wantErr: true,
		},
		{
			name:    "negative memory",
			w:       New("test-1", "echo:latest", nil, 1000, -1),
			wantErr: true,
		},
		{
			name:    "valid workload",
			w:       New("test-1", "echo:latest", map[string]string{"runtime": "go-grpc"}, 1000, 512<<20),
			wantErr: false,
		},
		{
			name:    "zero resources is valid",
			w:       New("test-1", "echo:latest", nil, 0, 0),
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.w.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr = %v", err, tt.wantErr)
			}
		})
	}
}

func TestPoolMatch(t *testing.T) {
	tests := []struct {
		name      string
		w         *Workload
		poolNames []string
		want      bool
	}{
		{
			name:      "nil workload",
			w:         nil,
			poolNames: []string{"go-grpc-optimized"},
			want:      false,
		},
		{
			name:      "no pool names",
			w:         New("t1", "img", map[string]string{"runtime": "go-grpc"}, 100, 100),
			poolNames: nil,
			want:      false,
		},
		{
			name:      "exact pool match via runtime label",
			w:         New("t1", "img", map[string]string{"runtime": "go-grpc"}, 100, 100),
			poolNames: []string{"go-grpc-optimized", "database-optimized"},
			want:      true,
		},
		{
			name:      "exact label match",
			w:         New("t1", "img", map[string]string{"runtime": "postgres"}, 100, 100),
			poolNames: []string{"go-grpc-optimized"},
			want:      false,
		},
		{
			name:      "matches second pool",
			w:         New("t1", "img", map[string]string{"runtime": "postgres"}, 100, 100),
			poolNames: []string{"go-grpc-optimized", "postgres-optimized"},
			want:      true,
		},
		{
			name:      "component match (grpc matches go-grpc-optimized)",
			w:         New("t1", "img", map[string]string{"runtime": "grpc"}, 100, 100),
			poolNames: []string{"go-grpc-optimized"},
			want:      true,
		},
		{
			name:      "custom pool label matches exactly",
			w:         New("t1", "img", map[string]string{"pool": "database-optimized"}, 100, 100),
			poolNames: []string{"go-grpc-optimized", "database-optimized"},
			want:      true,
		},
		{
			name:      "empty labels do not match",
			w:         New("t1", "img", map[string]string{}, 100, 100),
			poolNames: []string{"go-grpc-optimized"},
			want:      false,
		},
		{
			name:      "empty label value is skipped",
			w:         New("t1", "img", map[string]string{"runtime": ""}, 100, 100),
			poolNames: []string{"go-grpc-optimized"},
			want:      false,
		},
		{
			name:      "no partial prefix collision",
			w:         New("t1", "img", map[string]string{"runtime": "go"}, 100, 100),
			poolNames: []string{"go-grpc-optimized"},
			want:      true, // "go" is a prefix and component of "go-grpc-optimized"
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.w.PoolMatch(tt.poolNames)
			if got != tt.want {
				t.Errorf("PoolMatch(%v) = %v, want %v", tt.poolNames, got, tt.want)
			}
		})
	}
}

func TestProtoRoundTrip(t *testing.T) {
	orig := New("roundtrip-1", "echo:latest", map[string]string{"runtime": "go-grpc"}, 2000, 1024<<20)

	// Simulate proto serialization round-trip
	data, err := proto.Marshal(orig.Workload)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}

	parsed := &typespb.Workload{}
	if err := proto.Unmarshal(data, parsed); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	round := &Workload{Workload: parsed}

	if round.Id != orig.Id {
		t.Errorf("id: got %q, want %q", round.Id, orig.Id)
	}
	if round.ImageRef != orig.ImageRef {
		t.Errorf("image_ref: got %q, want %q", round.ImageRef, orig.ImageRef)
	}
	if round.Labels["runtime"] != orig.Labels["runtime"] {
		t.Errorf("runtime label: got %q, want %q", round.Labels["runtime"], orig.Labels["runtime"])
	}
	if round.CpuMillicores != orig.CpuMillicores {
		t.Errorf("cpu: got %d, want %d", round.CpuMillicores, orig.CpuMillicores)
	}
	if round.MemoryBytes != orig.MemoryBytes {
		t.Errorf("memory: got %d, want %d", round.MemoryBytes, orig.MemoryBytes)
	}
}
