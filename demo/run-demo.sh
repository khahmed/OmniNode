#!/usr/bin/env bash
# OmniNode Demo — End-to-End Workload Routing & Optimization
set -euo pipefail

BIN_DIR="$(cd "$(dirname "$0")/.." && pwd)/bin"
DEMO_DIR="$(cd "$(dirname "$0")" && pwd)"
WORKLOAD_LOG="/tmp/omninode-demo-workload.log"
QM_LOG="/tmp/omninode-demo-qm.log"
NODE_A_LOG="/tmp/omninode-demo-node-a.log"
NODE_B_LOG="/tmp/omninode-demo-node-b.log"
WORKLOAD_PID=""
QM_PID=""
NODE_A_PID=""
NODE_B_PID=""

cleanup() {
    echo ""
    echo "═══ Cleaning up ═══"
    [ -n "$WORKLOAD_PID" ] && kill "$WORKLOAD_PID" 2>/dev/null && echo "  stopped demo workload"
    [ -n "$QM_PID" ] && kill "$QM_PID" 2>/dev/null && echo "  stopped Queue Manager"
    [ -n "$NODE_A_PID" ] && kill "$NODE_A_PID" 2>/dev/null && echo "  stopped node-a"
    [ -n "$NODE_B_PID" ] && kill "$NODE_B_PID" 2>/dev/null && echo "  stopped node-b"
    rm -rf /tmp/omninode/
    echo "  cleaned up temp files"
    wait 2>/dev/null || true
}
trap cleanup EXIT INT TERM

echo ""
echo "═══════════════════════════════════════════════════════════"
echo "          OmniNode — End-to-End Demo"
echo "═══════════════════════════════════════════════════════════"
echo ""

# Binaries should be pre-built via `make all` or `make bin`.
echo "▸ Using pre-built binaries from $BIN_DIR"
echo ""

# Step 2: Start demo workload (gRPC health server)
lsof -ti :50051 2>/dev/null | xargs -r kill 2>/dev/null || true
sleep 0.5
echo "▸ Starting demo workload (gRPC health server on :50051)..."
"$BIN_DIR/demo-workload" > "$WORKLOAD_LOG" 2>&1 &
WORKLOAD_PID=$!
sleep 1
echo "  ✓ workload running (pid $WORKLOAD_PID)"
echo ""

# Step 3: Start node harnesses
echo "▸ Starting node-a (go-grpc-optimized)..."
"$BIN_DIR/node-harness" --config "$DEMO_DIR/node-a.yaml" > "$NODE_A_LOG" 2>&1 &
NODE_A_PID=$!
echo "  ✓ node-a started (pid $NODE_A_PID)"

echo "▸ Starting node-b (database-optimized)..."
"$BIN_DIR/node-harness" --config "$DEMO_DIR/node-b.yaml" > "$NODE_B_LOG" 2>&1 &
NODE_B_PID=$!
echo "  ✓ node-b started (pid $NODE_B_PID)"
sleep 2
echo ""

# Step 4: Start Queue Manager
echo "▸ Starting Queue Manager..."
"$BIN_DIR/rack-qm" --config "$DEMO_DIR/topology.yaml" > "$QM_LOG" 2>&1 &
QM_PID=$!
sleep 1
echo "  ✓ QM started (pid $QM_PID)"
echo ""

# Step 5: Submit a Go gRPC workload
echo "═══════════════════════════════════════════════════════════"
echo "  Submitting Go gRPC workload..."
echo "═══════════════════════════════════════════════════════════"
"$BIN_DIR/omnictl" submit \
    --label runtime=go-grpc \
    --qm-addr localhost:9000 \
    --cpu 1000 --memory 268435456 \
    alpine:latest || true
echo ""
sleep 2

# Step 6: Submit a database workload
echo "═══════════════════════════════════════════════════════════"
echo "  Submitting database workload..."
echo "═══════════════════════════════════════════════════════════"
"$BIN_DIR/omnictl" submit \
    --label runtime=postgres \
    --label type=database \
    --qm-addr localhost:9000 \
    --cpu 2000 --memory 536870912 \
    alpine:latest || true
echo ""
sleep 2

# Step 7: Show node status
echo "═══════════════════════════════════════════════════════════"
echo "  Node status"
echo "═══════════════════════════════════════════════════════════"
"$BIN_DIR/omnictl" nodes --qm-addr localhost:9000 || true
echo ""

# Step 8: Show logs
echo "═══════════════════════════════════════════════════════════"
echo "  Queue Manager log (last 15 lines)"
echo "═══════════════════════════════════════════════════════════"
tail -15 "$QM_LOG" 2>/dev/null || echo "  (no log)"
echo ""

echo "═══════════════════════════════════════════════════════════"
echo "  Node-a log (last 10 lines)"
echo "═══════════════════════════════════════════════════════════"
tail -10 "$NODE_A_LOG" 2>/dev/null || echo "  (no log)"
echo ""

echo "═══════════════════════════════════════════════════════════"
echo "  Demo complete!"
echo "═══════════════════════════════════════════════════════════"
echo ""
echo "Log files:"
echo "  QM:     $QM_LOG"
echo "  Node A: $NODE_A_LOG"
echo "  Node B: $NODE_B_LOG"
echo "  Workload: $WORKLOAD_LOG"
echo ""
