// XDP socket bypass program for OmniNode.
// Redirects packets matching the configured queue to an AF_XDP socket,
// bypassing the kernel network stack for low-latency data paths.
//
// This is the eBPF component loaded by the node harness during warm-pool
// optimization for workloads labeled runtime=go-grpc.

#include <linux/bpf.h>
#include <bpf/bpf_helpers.h>

char __license[] SEC("license") = "GPL";

struct {
    __uint(type, BPF_MAP_TYPE_XSKMAP);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, __u32);
} xsks_map SEC(".maps");

SEC("xdp")
int xdp_sock_prog(struct xdp_md *ctx)
{
    return bpf_redirect_map(&xsks_map, ctx->rx_queue_index, XDP_PASS);
}
