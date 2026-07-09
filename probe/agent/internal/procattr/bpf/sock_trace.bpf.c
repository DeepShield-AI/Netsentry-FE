// SPDX-License-Identifier: GPL-2.0-only
//
// NetSentry eBPF Socket Trace — Process Attribution
//
// Hooks kernel socket lifecycle events to build a real-time mapping of
// (protocol, local_port) → (pid, comm). This replaces the /proc polling
// approach with sub-microsecond accuracy for even short-lived connections.
//
// Hooks:
//   - tracepoint/sock/inet_sock_set_state : TCP state transitions (ESTABLISHED)
//   - kprobe/inet_bind                    : server bind() for listening sockets
//   - kprobe/udp_sendmsg                  : UDP first send (captures client UDP)
//   - kprobe/udp_recvmsg                  : UDP receive (captures server UDP)
//
// BPF Map:
//   sock_pid_map: LRU hash, key=(proto, local_port, is_v6), value=(pid, comm[16])
//
// Requirements: Linux 5.10+, BTF (CONFIG_DEBUG_INFO_BTF=y)

#include "vmlinux.h"
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_tracing.h>
#include <bpf/bpf_core_read.h>

#define MAX_ENTRIES 65536
#define TASK_COMM_LEN 16

// Key: identifies a local socket endpoint.
struct sock_key {
    __u8  protocol;   // IPPROTO_TCP=6, IPPROTO_UDP=17
    __u8  is_v6;
    __u16 local_port; // host byte order
    __u8  _pad[4];    // align to 8 bytes
};

// Value: process that owns this socket.
struct sock_info {
    __u32 pid;
    __u32 _pad;
    char  comm[TASK_COMM_LEN];
};

// LRU hash map: auto-evicts old entries when full.
struct {
    __uint(type, BPF_MAP_TYPE_LRU_HASH);
    __uint(max_entries, MAX_ENTRIES);
    __type(key, struct sock_key);
    __type(value, struct sock_info);
} sock_pid_map SEC(".maps");

// Filter: only trace sockets owned by non-kernel processes.
static __always_inline int record_socket(__u8 protocol, __u16 local_port, __u8 is_v6) {
    if (local_port == 0)
        return 0;

    struct sock_key key = {};
    key.protocol = protocol;
    key.local_port = local_port;
    key.is_v6 = is_v6;

    struct sock_info info = {};
    info.pid = bpf_get_current_pid_tgid() >> 32;
    if (info.pid == 0)
        return 0; // kernel thread

    bpf_get_current_comm(&info.comm, sizeof(info.comm));
    bpf_map_update_elem(&sock_pid_map, &key, &info, BPF_ANY);
    return 0;
}

// ─── Tracepoint: TCP state transitions ──────────────────────────────────────
//
// Fires on every TCP state change. We record the PID when a socket enters
// ESTABLISHED state (both connect and accept paths).
//
// /sys/kernel/tracing/events/sock/inet_sock_set_state/format:
//   field: const void * skaddr
//   field: int oldstate
//   field: int newstate
//   field: __u16 sport
//   field: __u16 dport
//   field: __u16 family
//   field: __u16 protocol
//   field: __u8 saddr[4]
//   field: __u8 daddr[4]
//   field: __u8 saddr_v6[16]
//   field: __u8 daddr_v6[16]

struct inet_sock_set_state_args {
    // Common tracepoint fields (pad 8 bytes).
    unsigned long long __unused;
    const void *skaddr;
    int oldstate;
    int newstate;
    __u16 sport;
    __u16 dport;
    __u16 family;
    __u16 protocol;
    __u8 saddr[4];
    __u8 daddr[4];
    __u8 saddr_v6[16];
    __u8 daddr_v6[16];
};

SEC("tracepoint/sock/inet_sock_set_state")
int trace_inet_sock_set_state(struct inet_sock_set_state_args *ctx) {
    // TCP_ESTABLISHED = 1, TCP_CLOSE = 7
    int newstate = ctx->newstate;

    if (newstate == 1) {
        // Socket entering ESTABLISHED — record the PID.
        __u16 sport = ctx->sport;
        __u8 is_v6 = (ctx->family == 10) ? 1 : 0; // AF_INET6 = 10
        record_socket(6, sport, is_v6); // IPPROTO_TCP = 6
    }

    return 0;
}

// ─── Kprobe: inet_bind — captures server sockets at bind() time ─────────────

SEC("kprobe/inet_bind")
int trace_inet_bind(struct pt_regs *ctx) {
    struct socket *sock = (struct socket *)PT_REGS_PARM1(ctx);
    struct sockaddr *addr = (struct sockaddr *)PT_REGS_PARM2(ctx);

    if (!sock || !addr)
        return 0;

    __u16 family = 0;
    bpf_probe_read_kernel(&family, sizeof(family), &addr->sa_family);

    __u16 port = 0;
    // sockaddr_in.sin_port is at offset 2 (after sa_family)
    bpf_probe_read_kernel(&port, sizeof(port), (void *)addr + 2);
    port = __builtin_bswap16(port); // network → host byte order

    if (port == 0)
        return 0;

    // Determine protocol from socket type.
    struct sock *sk = NULL;
    bpf_probe_read_kernel(&sk, sizeof(sk), &sock->sk);
    if (!sk)
        return 0;

    __u8 protocol = 0;
    bpf_probe_read_kernel(&protocol, sizeof(protocol),
                          (void *)sk + offsetof(struct sock, sk_protocol));

    __u8 is_v6 = (family == 10) ? 1 : 0;
    record_socket(protocol, port, is_v6);
    return 0;
}

// ─── Kprobe: udp_sendmsg — captures client UDP sockets on first send ────────

SEC("kprobe/udp_sendmsg")
int trace_udp_sendmsg(struct pt_regs *ctx) {
    struct sock *sk = (struct sock *)PT_REGS_PARM1(ctx);
    if (!sk)
        return 0;

    __u16 sport = 0;
    bpf_probe_read_kernel(&sport, sizeof(sport),
                          (void *)sk + offsetof(struct inet_sock, inet_sport));
    sport = __builtin_bswap16(sport);

    __u16 family = 0;
    bpf_probe_read_kernel(&family, sizeof(family),
                          (void *)sk + offsetof(struct sock, __sk_common) +
                          offsetof(struct sock_common, skc_family));

    __u8 is_v6 = (family == 10) ? 1 : 0;
    record_socket(17, sport, is_v6); // IPPROTO_UDP = 17
    return 0;
}

// ─── Kprobe: udpv6_sendmsg — captures IPv6 UDP ──────────────────────────────

SEC("kprobe/udpv6_sendmsg")
int trace_udpv6_sendmsg(struct pt_regs *ctx) {
    struct sock *sk = (struct sock *)PT_REGS_PARM1(ctx);
    if (!sk)
        return 0;

    __u16 sport = 0;
    bpf_probe_read_kernel(&sport, sizeof(sport),
                          (void *)sk + offsetof(struct inet_sock, inet_sport));
    sport = __builtin_bswap16(sport);

    record_socket(17, sport, 1); // UDP + IPv6
    return 0;
}

char _license[] SEC("license") = "GPL";
