// SPDX-License-Identifier: GPL-2.0-only
//
// NetSentry eBPF Flow Pre-Filter (Phase 3)
//
// Architecture:
//   NIC → XDP/tc prog → if (flow_key in classified_map) {
//                          map[flow_key].packets++
//                          map[flow_key].bytes += len
//                          return XDP_PASS (let it through but counted)
//                        } else {
//                          pass to userspace for nDPI classification
//                        }
//
// After nDPI classifies a flow in userspace, the 5-tuple is inserted into
// classified_map. Subsequent packets of that flow are counted in-kernel
// without per-packet userspace IPC. Every second, the agent reads the map
// and generates FlowSnapshots from the counters.
//
// Requirements: Linux 5.10+, BPF CO-RE (libbpf)

#include "vmlinux.h"
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_endian.h>

#define ETH_P_IP   0x0800
#define ETH_P_IPV6 0x86DD
#define MAX_FLOWS  1048576  // 1M concurrent flows

// 5-tuple key for flow lookup (13 bytes, padded to 40 for IPv6 support).
struct flow_key {
    __u8  src_ip[16];
    __u8  dst_ip[16];
    __u16 src_port;
    __u16 dst_port;
    __u8  protocol;
    __u8  is_v6;
    __u8  _pad[2];
} __attribute__((packed));

// Per-flow counters maintained in kernel.
struct flow_counter {
    __u64 packets;
    __u64 bytes;
    __u64 first_seen_ns;
    __u64 last_seen_ns;
};

// Map of classified flows. Userspace inserts keys after nDPI classification.
// XDP program looks up and increments counters in-kernel.
struct {
    __uint(type, BPF_MAP_TYPE_PERCPU_HASH);
    __uint(max_entries, MAX_FLOWS);
    __type(key, struct flow_key);
    __type(value, struct flow_counter);
} classified_flows SEC(".maps");

// Stats: packets that bypassed userspace (counted in kernel).
struct {
    __uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, __u64);
} bypass_counter SEC(".maps");

static __always_inline int parse_packet(void *data, void *data_end,
                                         struct flow_key *key, __u32 *pkt_len) {
    struct ethhdr *eth = data;
    if ((void *)(eth + 1) > data_end)
        return -1;

    __u16 eth_type = bpf_ntohs(eth->h_proto);
    void *l3 = (void *)(eth + 1);

    if (eth_type == ETH_P_IP) {
        struct iphdr *ip = l3;
        if ((void *)(ip + 1) > data_end)
            return -1;
        key->is_v6 = 0;
        __builtin_memset(key->src_ip, 0, 16);
        __builtin_memset(key->dst_ip, 0, 16);
        __builtin_memcpy(key->src_ip, &ip->saddr, 4);
        __builtin_memcpy(key->dst_ip, &ip->daddr, 4);
        key->protocol = ip->protocol;
        *pkt_len = bpf_ntohs(ip->tot_len);

        // Extract ports for TCP/UDP.
        if (ip->protocol == 6 || ip->protocol == 17) {
            __u32 ihl = ip->ihl * 4;
            void *l4 = l3 + ihl;
            if (l4 + 4 > data_end)
                return -1;
            key->src_port = *(__u16 *)l4;
            key->dst_port = *((__u16 *)l4 + 1);
        } else {
            key->src_port = 0;
            key->dst_port = 0;
        }
    } else if (eth_type == ETH_P_IPV6) {
        struct ipv6hdr *ip6 = l3;
        if ((void *)(ip6 + 1) > data_end)
            return -1;
        key->is_v6 = 1;
        __builtin_memcpy(key->src_ip, &ip6->saddr, 16);
        __builtin_memcpy(key->dst_ip, &ip6->daddr, 16);
        key->protocol = ip6->nexthdr;
        *pkt_len = bpf_ntohs(ip6->payload_len) + 40;

        if (ip6->nexthdr == 6 || ip6->nexthdr == 17) {
            void *l4 = (void *)(ip6 + 1);
            if (l4 + 4 > data_end)
                return -1;
            key->src_port = *(__u16 *)l4;
            key->dst_port = *((__u16 *)l4 + 1);
        } else {
            key->src_port = 0;
            key->dst_port = 0;
        }
    } else {
        return -1; // Not IP — pass through.
    }

    key->_pad[0] = 0;
    key->_pad[1] = 0;
    return 0;
}

SEC("xdp")
int netsentry_xdp_filter(struct xdp_md *ctx) {
    void *data = (void *)(long)ctx->data;
    void *data_end = (void *)(long)ctx->data_end;

    struct flow_key key = {};
    __u32 pkt_len = 0;

    if (parse_packet(data, data_end, &key, &pkt_len) < 0)
        return XDP_PASS; // Non-IP: pass to userspace.

    // Lookup in classified flows map.
    struct flow_counter *cnt = bpf_map_lookup_elem(&classified_flows, &key);
    if (!cnt) {
        // New/unclassified flow — pass to userspace for nDPI.
        return XDP_PASS;
    }

    // Classified flow: count in-kernel.
    __u64 now = bpf_ktime_get_ns();
    __sync_fetch_and_add(&cnt->packets, 1);
    __sync_fetch_and_add(&cnt->bytes, pkt_len);
    cnt->last_seen_ns = now;
    if (cnt->first_seen_ns == 0)
        cnt->first_seen_ns = now;

    // Increment bypass counter.
    __u32 idx = 0;
    __u64 *bypass = bpf_map_lookup_elem(&bypass_counter, &idx);
    if (bypass)
        __sync_fetch_and_add(bypass, 1);

    // XDP_PASS: packet still reaches AF_PACKET for full inspection of first
    // N packets. Once flow is mature (>10 pkts), we could XDP_DROP to save
    // userspace copies. For now, always pass for safety.
    return XDP_PASS;
}

// TC variant for deployments where XDP isn't supported (e.g. bridge/bond).
SEC("tc")
int netsentry_tc_filter(struct __sk_buff *skb) {
    void *data = (void *)(long)skb->data;
    void *data_end = (void *)(long)skb->data_end;

    struct flow_key key = {};
    __u32 pkt_len = 0;

    if (parse_packet(data, data_end, &key, &pkt_len) < 0)
        return 0; // TC_ACT_OK — pass.

    struct flow_counter *cnt = bpf_map_lookup_elem(&classified_flows, &key);
    if (!cnt)
        return 0; // Unclassified — pass to userspace.

    __u64 now = bpf_ktime_get_ns();
    __sync_fetch_and_add(&cnt->packets, 1);
    __sync_fetch_and_add(&cnt->bytes, pkt_len);
    cnt->last_seen_ns = now;
    if (cnt->first_seen_ns == 0)
        cnt->first_seen_ns = now;

    return 0; // TC_ACT_OK — still pass for now.
}

char _license[] SEC("license") = "GPL";
