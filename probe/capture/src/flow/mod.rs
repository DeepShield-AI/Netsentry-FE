//! 流表（per-core，五元组 → 统计）。
//!
//! 由 PACKET_FANOUT_CPU 保证同一五元组永远落同一 worker，
//! 因此本表无锁、无原子操作、单线程独享。

use hashbrown::HashMap;

use crate::ndpi::{Classification, FlowCtx};
use crate::parser::{FiveTuple, Icmpv6Type, L2Info, L3Proto};

/// Per-flow nDPI state. Held alongside FlowStats so we get one hashmap
/// lookup per packet (not two). When the `ndpi` feature is disabled,
/// `FlowCtx` is a zero-sized stub and this struct degenerates to ~0 bytes
/// beyond the Option discriminant + Classification (small POD).
pub struct NdpiState {
    /// Lazily allocated per-flow context (~1.5 KB). None until first
    /// packet of the flow.
    pub ctx: Option<Box<FlowCtx>>,
    /// Last classification from nDPI (cached on the flow so we don't have
    /// to re-extract every packet).
    pub cls: Classification,
    /// True once nDPI committed to a final classification; the worker
    /// stops feeding subsequent packets to nDPI for this flow.
    pub finalised: bool,
    /// Cached `ndpi_flow.host_server_name` after the first DPI pass.
    /// NUL-padded; empty (`host[0] == 0`) when nDPI hasn't seen a hostname
    /// yet (e.g. early in the handshake or for protocols without one).
    pub host: [u8; 96],
}

impl Default for NdpiState {
    fn default() -> Self {
        Self {
            ctx: None,
            cls: Classification::default(),
            finalised: false,
            host: [0u8; 96],
        }
    }
}

pub struct FlowStats {
    pub packets: u64,
    pub bytes: u64,
    pub first_seen_ns: u64,
    pub last_seen_ns: u64,
    /// Number of packets pushed to IPC for this flow (used by first_n sampling).
    pub ipc_sent: u32,
    pub ndpi: NdpiState,
    /// L2 info from the first packet of this flow (cached once on creation).
    pub l2: L2Info,
    /// L3 protocol classification (cached from first packet).
    pub l3_proto: L3Proto,
    /// ICMPv6 message type (cached from first packet).
    pub icmpv6_type: Icmpv6Type,
    /// IPv6 extension header bitmask.
    pub ipv6_ext_mask: u8,
    // ─── v5 security fields (populated once per flow) ───────────────
    pub ja3_hash: [u8; 16],
    pub ja3s_hash: [u8; 16],
    pub dns_answers: [u8; 64],
    pub dns_answer_count: u8,
    pub http_method: u8,
    pub http_status: u16,
    pub tls_cert_sha1: [u8; 20],
    pub tls_version: u16,
    // ─── v6 extended nDPI fields ─────────────────────────────────────
    pub confidence: u8,
    pub ja4_client: [u8; 37],
    pub ssh_hassh_client: [u8; 32],
    pub ssh_hassh_server: [u8; 32],
    pub tls_alpn: [u8; 16],
    pub tls_issuer_dn: [u8; 64],
    pub tls_subject_dn: [u8; 64],
    pub http_url: [u8; 64],
    pub http_user_agent: [u8; 64],
    pub http_content_type: [u8; 32],
    pub http_server: [u8; 32],
}

impl Default for FlowStats {
    fn default() -> Self {
        Self {
            packets: 0,
            bytes: 0,
            first_seen_ns: 0,
            last_seen_ns: 0,
            ipc_sent: 0,
            ndpi: NdpiState::default(),
            l2: L2Info::default(),
            l3_proto: L3Proto::default(),
            icmpv6_type: Icmpv6Type::default(),
            ipv6_ext_mask: 0,
            ja3_hash: [0; 16],
            ja3s_hash: [0; 16],
            dns_answers: [0; 64],
            dns_answer_count: 0,
            http_method: 0,
            http_status: 0,
            tls_cert_sha1: [0; 20],
            tls_version: 0,
            confidence: 0,
            ja4_client: [0; 37],
            ssh_hassh_client: [0; 32],
            ssh_hassh_server: [0; 32],
            tls_alpn: [0; 16],
            tls_issuer_dn: [0; 64],
            tls_subject_dn: [0; 64],
            http_url: [0; 64],
            http_user_agent: [0; 64],
            http_content_type: [0; 32],
            http_server: [0; 32],
        }
    }
}

#[derive(Clone, Copy)]
pub struct FlowSnapshot {
    pub key: FiveTuple,
    pub packets: u64,
    pub bytes: u64,
    pub first_seen_ns: u64,
    pub last_seen_ns: u64,
    /// Last nDPI classification observed for the flow (may be UNKNOWN if
    /// nDPI hadn't decided yet by the time of the snapshot).
    pub cls: Classification,
    /// Cached `host_server_name` extracted by nDPI. NUL-padded.
    pub host: [u8; 96],
    /// L2 info from the first packet of this flow.
    pub l2: L2Info,
    /// L3 protocol classification.
    pub l3_proto: L3Proto,
    /// ICMPv6 message type.
    pub icmpv6_type: Icmpv6Type,
    /// IPv6 extension header bitmask.
    pub ipv6_ext_mask: u8,
    // ─── v5 security fields ─────────────────────────────────────────
    pub ja3_hash: [u8; 16],
    pub ja3s_hash: [u8; 16],
    pub dns_answers: [u8; 64],
    pub dns_answer_count: u8,
    pub http_method: u8,
    pub http_status: u16,
    pub tls_cert_sha1: [u8; 20],
    pub tls_version: u16,
    // ─── v6 extended nDPI fields ─────────────────────────────────────
    pub confidence: u8,
    pub ja4_client: [u8; 37],
    pub ssh_hassh_client: [u8; 32],
    pub ssh_hassh_server: [u8; 32],
    pub tls_alpn: [u8; 16],
    pub tls_issuer_dn: [u8; 64],
    pub tls_subject_dn: [u8; 64],
    pub http_url: [u8; 64],
    pub http_user_agent: [u8; 64],
    pub http_content_type: [u8; 32],
    pub http_server: [u8; 32],
}

pub struct FlowTable {
    map: HashMap<FiveTuple, FlowStats>,
    capacity: usize,
    expire_ns: u64,
    /// 上次惰性清理的扫描位置（下次从这里继续），避免每次都从头扫
    evict_cursor: usize,
}

impl FlowTable {
    pub fn new(capacity: usize, expire_seconds: u64) -> Self {
        Self {
            map: HashMap::with_capacity(capacity),
            capacity,
            expire_ns: expire_seconds.saturating_mul(1_000_000_000),
            evict_cursor: 0,
        }
    }

    /// 插入或更新。返回 true 表示新流。
    pub fn upsert(&mut self, key: FiveTuple, bytes: u32, ts_ns: u64) -> bool {
        if let Some(s) = self.map.get_mut(&key) {
            s.packets += 1;
            s.bytes += bytes as u64;
            s.last_seen_ns = ts_ns;
            return false;
        }
        if self.map.len() >= self.capacity {
            self.evict_one(ts_ns);
        }
        let mut fs = FlowStats::default();
        fs.packets = 1;
        fs.bytes = bytes as u64;
        fs.first_seen_ns = ts_ns;
        fs.last_seen_ns = ts_ns;
        self.map.insert(key, fs);
        true
    }

    /// 缓存首包的 L2 和 L3 解析信息到流记录（仅在新流时调用一次）。
    pub fn set_l2_info(&mut self, key: &FiveTuple, l2: L2Info,
                       l3_proto: L3Proto, icmpv6_type: Icmpv6Type, ipv6_ext_mask: u8) {
        if let Some(s) = self.map.get_mut(key) {
            s.l2 = l2;
            s.l3_proto = l3_proto;
            s.icmpv6_type = icmpv6_type;
            s.ipv6_ext_mask = ipv6_ext_mask;
        }
    }

    /// 取一个流的可变 nDPI 状态。Worker 在 upsert 之后调一次。
    /// 假设 key 之前已 upsert 过；返回 None 仅在被 evict 的并发场景下出现。
    #[inline]
    pub fn ndpi_state_mut(&mut self, key: &FiveTuple) -> Option<&mut NdpiState> {
        self.map.get_mut(key).map(|s| &mut s.ndpi)
    }

    /// Returns (packets, ipc_sent) for the given flow. Used by sampling logic.
    #[inline]
    pub fn flow_counters(&self, key: &FiveTuple) -> (u64, u32) {
        self.map.get(key).map(|s| (s.packets, s.ipc_sent)).unwrap_or((1, 0))
    }

    /// Mutable access to a flow's stats (for writing security fields etc.).
    #[inline]
    pub fn flow_stats_mut(&mut self, key: &FiveTuple) -> Option<&mut FlowStats> {
        self.map.get_mut(key)
    }

    /// Increment the IPC sent counter for the given flow.
    #[inline]
    pub fn inc_ipc_sent(&mut self, key: &FiveTuple) {
        if let Some(s) = self.map.get_mut(key) {
            s.ipc_sent = s.ipc_sent.saturating_add(1);
        }
    }

    /// 删一个过期项；若无过期项则强删 cursor 处的一项（避免 OOM）。
    fn evict_one(&mut self, now_ns: u64) {
        let cutoff = now_ns.saturating_sub(self.expire_ns);
        let mut victim: Option<FiveTuple> = None;
        let mut scanned = 0usize;
        const SCAN_LIMIT: usize = 64;
        for (k, v) in self.map.iter().skip(self.evict_cursor) {
            scanned += 1;
            if v.last_seen_ns < cutoff {
                victim = Some(*k);
                break;
            }
            if scanned >= SCAN_LIMIT {
                victim = Some(*k); // 强删
                break;
            }
        }
        self.evict_cursor = (self.evict_cursor + scanned) % self.capacity.max(1);
        if let Some(k) = victim {
            self.map.remove(&k);
        } else if let Some((&k, _)) = self.map.iter().next() {
            self.map.remove(&k); // fallback
        }
    }

    /// 把当前所有流写进 `out`，同时清理过期流。
    pub fn drain_into(&mut self, out: &mut Vec<FlowSnapshot>, now_ns: u64) {
        let cutoff = now_ns.saturating_sub(self.expire_ns);
        out.clear();
        out.reserve(self.map.len());
        let mut to_remove: Vec<FiveTuple> = Vec::new();
        for (k, v) in self.map.iter() {
            out.push(FlowSnapshot {
                key: *k,
                packets: v.packets,
                bytes: v.bytes,
                first_seen_ns: v.first_seen_ns,
                last_seen_ns: v.last_seen_ns,
                cls: v.ndpi.cls,
                host: v.ndpi.host,
                l2: v.l2,
                l3_proto: v.l3_proto,
                icmpv6_type: v.icmpv6_type,
                ipv6_ext_mask: v.ipv6_ext_mask,
                ja3_hash: v.ja3_hash,
                ja3s_hash: v.ja3s_hash,
                dns_answers: v.dns_answers,
                dns_answer_count: v.dns_answer_count,
                http_method: v.http_method,
                http_status: v.http_status,
                tls_cert_sha1: v.tls_cert_sha1,
                tls_version: v.tls_version,
                confidence: v.confidence,
                ja4_client: v.ja4_client,
                ssh_hassh_client: v.ssh_hassh_client,
                ssh_hassh_server: v.ssh_hassh_server,
                tls_alpn: v.tls_alpn,
                tls_issuer_dn: v.tls_issuer_dn,
                tls_subject_dn: v.tls_subject_dn,
                http_url: v.http_url,
                http_user_agent: v.http_user_agent,
                http_content_type: v.http_content_type,
                http_server: v.http_server,
            });
            if v.last_seen_ns < cutoff {
                to_remove.push(*k);
            }
        }
        for k in to_remove {
            self.map.remove(&k);
        }
    }

    pub fn len(&self) -> usize {
        self.map.len()
    }

    pub fn is_empty(&self) -> bool {
        self.map.is_empty()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn ft(port: u16) -> FiveTuple {
        FiveTuple {
            src_ip: [1, 2, 3, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
            dst_ip: [5, 6, 7, 8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
            src_port: port,
            dst_port: 80,
            protocol: 6,
            is_v6: false,
        }
    }

    #[test]
    fn upsert_aggregates() {
        let mut t = FlowTable::new(100, 60);
        assert!(t.upsert(ft(1), 100, 1_000));
        assert!(!t.upsert(ft(1), 200, 2_000));
        assert_eq!(t.len(), 1);
    }

    #[test]
    fn drain_removes_expired() {
        let mut t = FlowTable::new(100, 1);
        t.upsert(ft(1), 100, 1_000_000_000);
        t.upsert(ft(2), 100, 5_000_000_000);
        let mut out = Vec::new();
        t.drain_into(&mut out, 10_000_000_000);
        assert_eq!(out.len(), 2);
        // After drain at t=10s, both are expired (>1s old) → removed
        assert_eq!(t.len(), 0);
    }
}
