# OmniNode — Build Toolchain
# Phase A: Foundation

GO ?= go
PROTOC ?= protoc
PROTOC_GEN_GO ?= protoc-gen-go
PROTOC_GEN_GO_GRPC ?= protoc-gen-go-grpc
CLANG ?= clang
GOFLAGS ?=

# Ensure protoc and Go tooling are in PATH (also works under sudo).
export PATH := $(HOME)/.local/bin:$(PATH)

# Build as user, run as root (for sysctl/runc/cgroup access).
# Run `make all` first to build binaries — this target skips the build step.
sudo-demo:
	@for bin in bin/node-harness bin/rack-qm bin/omnictl bin/demo-workload; do \
		if [ ! -f "$$bin" ]; then \
			echo "Missing $$bin — run 'make all' first"; \
			exit 1; \
		fi; \
	done
	sudo bash demo/run-demo.sh

PROTO_DIR := proto
PROTO_SRCS := $(wildcard $(PROTO_DIR)/*.proto)
PROTO_GOS := $(PROTO_SRCS:$(PROTO_DIR)/%.proto=$(PROTO_DIR)/%pb/%.pb.go)
PROTO_GO_GRPCS := $(PROTO_SRCS:$(PROTO_DIR)/%.proto=$(PROTO_DIR)/%pb/%_grpc.pb.go)
EBPF_SRCS := $(wildcard eBPF/*.c)
EBPF_OBJS := $(EBPF_SRCS:eBPF/%.c=eBPF/%.o)
BIN_DIR := bin
CMDS := $(wildcard cmd/*)
BINS := $(CMDS:cmd/%=$(BIN_DIR)/%)

.PHONY: all proto ebpf bin test vet clean demo-bootstrap


# --- Protocol Buffers ---

proto: $(PROTO_GOS) $(PROTO_GO_GRPCS)

$(PROTO_DIR)/%pb/%.pb.go $(PROTO_DIR)/%pb/%_grpc.pb.go: $(PROTO_DIR)/%.proto
	@mkdir -p $(@D)
	$(PROTOC) \
		--proto_path=$(PROTO_DIR) \
		--go_out=. \
		--go_opt=module=github.com/khalid/omninode \
		--go-grpc_out=. \
		--go-grpc_opt=module=github.com/khalid/omninode \
		$<

# --- eBPF ---

ebpf:
	@if command -v $(CLANG) >/dev/null 2>&1; then \
		$(MAKE) $(EBPF_OBJS); \
	else \
		echo "  WARN  clang not found — skipping eBPF compilation (install clang + libbpf-dev)"; \
	fi

eBPF/%.o: eBPF/%.c
	$(CLANG) -O2 -target bpf -c $< -o $@

# --- Go build ---

$(BIN_DIR)/%: proto
	@mkdir -p $(BIN_DIR)
	$(GO) build $(GOFLAGS) -o $@ ./cmd/$*

bin: $(BINS) $(BIN_DIR)/demo-workload

$(BIN_DIR)/demo-workload: proto
	@mkdir -p $(BIN_DIR)
	$(GO) build $(GOFLAGS) -o $@ ./demo/workload/

# --- Testing ---

test: proto
	$(GO) test $(GOFLAGS) ./pkg/...

# --- Static analysis ---

vet: proto
	$(GO) vet ./...

# --- All-in-one ---

all: proto vet test bin

# --- Demo ---

demo-bootstrap:
	@echo "  Creating runbook directories..."
	@mkdir -p runbooks/go-grpc-xdp-opt runbooks/db-io-tuning runbooks/policy
	@echo "  bootstrap: ok"

demo: bin
	@echo "  Running demo..."
	@cd demo && bash run-demo.sh

# --- Cleaning ---

clean:
	rm -rf $(BIN_DIR) $(PROTO_DIR)/*pb/
	rm -f $(EBPF_OBJS) *.pb.go *_grpc.pb.go
	find . -name '*.test' -delete
