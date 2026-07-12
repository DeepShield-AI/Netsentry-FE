// SPDX-License-Identifier: GPL-2.0-only
//
// NetSentry AF_XDP Redirect Program
//
// Minimal XDP program that redirects all packets into AF_XDP sockets
// via the XSKMAP. Each RX queue maps to a worker's XSK socket.
//
// If the target XSK entry doesn't exist for the queue, the packet
// falls back to XDP_PASS (normal network stack / AF_PACKET).
//
// Build:
//   clang -O2 -g -target bpf -c xsk_redirect.bpf.c -o xsk_redirect.bpf.o

#include <linux/bpf.h>
#include <bpf/bpf_helpers.h>

// XSKMAP: maps RX queue index → AF_XDP socket fd.
// Userspace populates this after creating XDP sockets.
struct {
    __uint(type, BPF_MAP_TYPE_XSKMAP);
    __uint(max_entries, 64); // up to 64 RX queues
    __uint(key_size, sizeof(__u32));
    __uint(value_size, sizeof(__u32));
} xsks_map SEC(".maps");

SEC("xdp")
int xsk_redirect(struct xdp_md *ctx) {
    __u32 queue_id = ctx->rx_queue_index;

    // Redirect to the XSK socket bound to this queue.
    // If no socket exists for this queue, bpf_redirect_map returns
    // the fallback action (XDP_PASS → normal stack).
    return bpf_redirect_map(&xsks_map, queue_id, XDP_PASS);
}

char _license[] SEC("license") = "GPL";
