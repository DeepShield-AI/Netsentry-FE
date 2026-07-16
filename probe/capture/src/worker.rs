//! Worker hot loop。一个 OS 线程对应一个 worker，钉一个 CPU。

use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

use crate::afpacket_source::AfPacketSource;
use crate::config::Config;
use crate::error::Result;
use crate::flow::{FlowSnapshot, FlowTable};
use crate::ipc::{wire, HeartbeatShmWriter, IpcWriter};
use crate::metrics::{Metrics, WorkerWatchdog};
use crate::ndpi::{Classification, Detector};
use crate::parser::{self, ParsedPacket};
use crate::pcap::PcapWriter;
use crate::source::PacketSource;
use crate::tap::TapWriter;
use crate::xdp::XdpSocket;

/// PacketPayload.ndpi_flags bits.
const NDPI_FLAG_FINAL: u16 = 1 << 0;
const NDPI_FLAG_FIRST_PKT: u16 = 1 << 1;

/// 进入 worker 的 hot loop，直到 `stop` 被置位。
///
/// If `source_override` is `Some`, use that as the packet source instead of
/// creating one from config. This is used for the management traffic worker.
pub fn run(
    worker_id: u32,
    cpu: usize,
    cfg: Config,
    stop: Arc<AtomicBool>,
    metrics: Arc<Metrics>,
    watchdog: Arc<WorkerWatchdog>,
    xdp_map_fd: Option<std::os::fd::RawFd>,
    tap_writer: Option<TapWriter>,
    source_override: Option<Box<dyn PacketSource>>,
) -> Result<()> {
    pin_to_cpu(cpu);

    tracing::info!(worker = worker_id, cpu, iface = %cfg.capture.iface, mode = %cfg.capture.mode, "worker starting");

    // ─── 初始化 PacketSource（AF_XDP 或 AF_PACKET 或 pre-built override）─
    let mut src: Box<dyn PacketSource> = if let Some(s) = source_override {
        tracing::info!(worker = worker_id, "using pre-built packet source (mgmt capture)");
        s
    } else if cfg.capture.mode == "af_xdp" {
        match open_xdp_source(&cfg, worker_id) {
            Ok(s) => {
                // Register XSK socket in the XSKMAP so the XDP program
                // redirects packets from this queue to our socket.
                if let Some(map_fd) = xdp_map_fd {
                    let queue_id = s.queue_id();
                    if let Err(e) = register_xsk_in_map(map_fd, queue_id, s.raw_fd()) {
                        tracing::warn!(
                            worker = worker_id,
                            error = %e,
                            "XSKMAP registration failed — XDP redirect may not work"
                        );
                    }
                }
                tracing::info!(worker = worker_id, queue = s.queue_id(), "using AF_XDP source");
                Box::new(s)
            }
            Err(e) => {
                tracing::warn!(
                    worker = worker_id,
                    error = %e,
                    "AF_XDP open failed — falling back to AF_PACKET"
                );
                Box::new(open_af_packet_source(&cfg, worker_id)?)
            }
        }
    } else {
        Box::new(open_af_packet_source(&cfg, worker_id)?)
    };

    let ipc_path = cfg.ipc.shm_dir.join(format!("cap-w{worker_id}.ring"));
    let writer = IpcWriter::create(&ipc_path, cfg.ipc.ring_capacity, cfg.ipc.ring_slot_size)?;
    tracing::info!(worker = worker_id, ?ipc_path, "ipc ring ready");

    let hb_shm = HeartbeatShmWriter::create(&cfg.ipc.shm_dir, worker_id)?;
    tracing::info!(worker = worker_id, path = ?hb_shm.path(), "heartbeat SHM ready");

    // ── 全流量存储（可选）：每 worker 独占写自己的 PCAP 段文件 ──
    let mut pcap: Option<PcapWriter> = if cfg.storage.enabled {
        match PcapWriter::create(
            &cfg.storage.dir,
            worker_id,
            cfg.storage.snaplen,
            cfg.storage.segment_mb,
            cfg.storage.segment_seconds,
            cfg.storage.compress_sealed,
            cfg.storage.compress_level,
        ) {
            Ok(w) => {
                tracing::info!(worker = worker_id, dir = ?cfg.storage.dir,
                    "full-traffic PCAP storage enabled");
                Some(w)
            }
            Err(e) => {
                tracing::error!(worker = worker_id, error = %e,
                    "PCAP storage init failed; continuing without full-traffic store");
                None
            }
        }
    } else {
        None
    };

    let mut flow = FlowTable::new(cfg.flow_table.size_per_core, cfg.flow_table.expire_seconds);

    // Per-worker nDPI detector. One instance per OS thread — libndpi is not
    // re-entrant on the same module across threads.
    let mut detector = Detector::new();
    tracing::info!(
        worker = worker_id,
        ndpi_revision = Detector::revision(),
        flow_ctx_bytes = detector.flow_ctx_size(),
        "nDPI engine initialised"
    );

    // 重用 buffers，避免 hot path 分配
    let mut snap_buf: Vec<FlowSnapshot> = Vec::with_capacity(cfg.flow_table.size_per_core);

    // ─── IPC batch buffer ────────────────────────────────────────────────────
    // Accumulate encoded frames and flush with a single write_idx store.
    const IPC_BATCH_SIZE: usize = 32;
    let mut batch_bufs: Vec<Vec<u8>> = (0..IPC_BATCH_SIZE)
        .map(|_| vec![0u8; cfg.ipc.ring_slot_size])
        .collect();
    let mut batch_lens: [usize; IPC_BATCH_SIZE] = [0; IPC_BATCH_SIZE];
    let mut batch_count: usize = 0;

    let snap_interval = Duration::from_millis(cfg.flow_table.snapshot_interval_ms);
    let hb_interval = Duration::from_secs(1);
    let link_check_interval = Duration::from_secs(cfg.resilience.link_check_interval_seconds);
    let mut last_snap = Instant::now();
    let mut last_hb = Instant::now();
    let mut last_link_check = Instant::now();

    let snaplen = cfg.capture.snaplen;

    // ─── Robustness state ──────────────────────────────────────────────────
    let mut ipc_consecutive_drops: u64 = 0;
    let mut backpressure_active = false;
    // Adaptive sampling: check ring occupancy every N packets to decide
    // whether to throttle. Avoids binary oscillation between all/none.
    let mut adaptive_skip_mask: u64 = 0; // 0 = push all, 1 = skip 50%, 3 = skip 75%, 7 = skip 87.5%
    let mut adaptive_check_counter: u64 = 0;
    const ADAPTIVE_CHECK_INTERVAL: u64 = 64; // re-check occupancy every 64 packets
    let mut pcap_paused = false;
    let mut inner_frame_count: u64 = 0;
    const HEARTBEAT_EVERY: u64 = 8192;
    let mut last_disk_check = Instant::now();
    let disk_check_interval = Duration::from_secs(5);
    let pcap_disk_min_free = cfg.resilience.pcap_disk_min_free_mb * 1024 * 1024;

    // ─── Hot loop ─────────────────────────────────────────────────────────
    while !stop.load(Ordering::Relaxed) {
        // Watchdog heartbeat: 控制面据此判断 worker 是否存活。
        watchdog.heartbeat(worker_id, now_ns());

        // poll 阻塞 100ms：让 stop / timer 检查也能在低流量时发生
        let has_data = src.poll(100)?;

        if has_data {
            while let Some(frame) = src.next_frame() {
                // Periodic heartbeat inside inner loop to prevent false watchdog stalls
                // on high-traffic interfaces where the inner loop runs for many seconds.
                inner_frame_count += 1;
                if inner_frame_count % HEARTBEAT_EVERY == 0 {
                    watchdog.heartbeat(worker_id, now_ns());
                }

                let ts_ns = frame.ts_ns;
                let orig_len = frame.orig_len;
                let frame_data = frame.data;
                metrics.blocks_processed.fetch_add(1, Ordering::Relaxed);
                metrics.rx_packets.fetch_add(1, Ordering::Relaxed);
                metrics.rx_bytes.fetch_add(orig_len as u64, Ordering::Relaxed);

                // ── TAP 镜像：写入 TAP fd 供 Suricata 检测 ──
                if let Some(ref tap) = tap_writer {
                    tap.write_frame(frame_data);
                }

                // ── 全流量存储：磁盘满保护 ──
                let mut pcap_loc: Option<crate::pcap::FrameLocation> = None;
                if let Some(w) = pcap.as_mut() {
                    if pcap_paused {
                        metrics.pcap_skipped.fetch_add(1, Ordering::Relaxed);
                    } else {
                        match w.write_frame(frame_data, orig_len, ts_ns) {
                            Ok(loc) => {
                                metrics.pcap_packets.fetch_add(1, Ordering::Relaxed);
                                metrics.pcap_bytes.fetch_add(frame_data.len() as u64, Ordering::Relaxed);
                                pcap_loc = Some(loc);
                            }
                            Err(_) => { metrics.pcap_errors.fetch_add(1, Ordering::Relaxed); }
                        }
                    }
                }

                let Some(parsed) = parser::parse(frame_data, ts_ns, orig_len) else {
                    metrics.parse_errors.fetch_add(1, Ordering::Relaxed);
                    if let (Some(w), Some(loc)) = (pcap.as_mut(), pcap_loc) {
                        w.write_index(0, loc);
                    }
                    continue;
                };

                if let (Some(w), Some(loc)) = (pcap.as_mut(), pcap_loc) {
                    if parsed.has_l3 {
                        let is_v4 = !parsed.five_tuple.is_v6;
                        let ip_len = if is_v4 { 4 } else { 16 };
                        w.write_index_with_ip(
                            parsed.five_tuple.flow_hash(),
                            loc,
                            &parsed.five_tuple.src_ip[..ip_len],
                            &parsed.five_tuple.dst_ip[..ip_len],
                            is_v4,
                        );
                    } else {
                        w.write_index(parsed.five_tuple.flow_hash(), loc);
                    }
                }

                // ── L2-only 帧（ARP/LLDP/STP等）：跳过流表和 nDPI，攒入 batch ──
                if !parsed.has_l3 {
                    let n = encode_packet_frame(
                        &mut batch_bufs[batch_count], &parsed, snaplen,
                        &Classification::default(), NDPI_FLAG_FIRST_PKT,
                    );
                    if n > 0 {
                        batch_lens[batch_count] = n;
                        batch_count += 1;
                        if batch_count >= IPC_BATCH_SIZE {
                            flush_batch(&writer, &batch_bufs, &batch_lens, batch_count,
                                        &metrics, &mut ipc_consecutive_drops, &mut backpressure_active, worker_id);
                            batch_count = 0;
                        }
                    }
                    continue;
                }

                let is_new = flow.upsert(parsed.five_tuple, orig_len, ts_ns);
                if is_new {
                    flow.set_l2_info(&parsed.five_tuple, parsed.l2,
                                     parsed.l3_proto, parsed.icmpv6_type, parsed.ipv6_ext_mask);
                    if flow.len() >= cfg.flow_table.size_per_core {
                        metrics.flow_evictions.fetch_add(1, Ordering::Relaxed);
                    }
                }

                // ── nDPI classification ─────────────────────────────
                let mut ndpi_flags: u16 = if is_new { NDPI_FLAG_FIRST_PKT } else { 0 };
                let mut extract_security = false;
                let cls: Classification = if let Some(st) = flow.ndpi_state_mut(&parsed.five_tuple) {
                    if st.finalised {
                        st.cls
                    } else {
                        let ip_slice = &parsed.bytes[parsed.ip_offset..];
                        let c = detector.process(&mut st.ctx, ip_slice, ts_ns / 1_000_000);
                        st.cls = c;
                        if let Some(ctx) = st.ctx.as_ref() {
                            if let Some(h) = detector.flow_host(ctx) {
                                let bytes = h.as_bytes();
                                let n = bytes.len().min(st.host.len() - 1);
                                st.host[..n].copy_from_slice(&bytes[..n]);
                                if n < st.host.len() {
                                    st.host[n] = 0;
                                }
                            }
                        }
                        if c.is_final {
                            st.finalised = true;
                            ndpi_flags |= NDPI_FLAG_FINAL;
                            extract_security = true;
                            // NOTE: ctx is NOT dropped here yet — we extract
                            // security fields below after the borrow of `st`
                            // ends, then set ctx = None.
                        }
                        c
                    }
                } else {
                    Classification::default()
                };
                // Extract security/metadata fields from the nDPI flow
                // context into FlowStats. Must happen after the
                // ndpi_state_mut borrow ends but BEFORE ctx is dropped.
                if extract_security {
                    if let Some(fs) = flow.flow_stats_mut(&parsed.five_tuple) {
                        // Take the ctx out of the Option so we own it (no
                        // aliasing borrow on fs). Extract fields, then drop.
                        if let Some(ctx) = fs.ndpi.ctx.take() {
                            // Protocol-agnostic field
                            fs.confidence = cls.confidence;

                            // nDPI's `protos` is a C union — reading fields
                            // for the wrong protocol yields garbage pointers
                            // that crash in strlen/memcpy.  Gate extraction
                            // on master_proto.
                            const PROTO_DNS:  u16 = 5;
                            const PROTO_HTTP: u16 = 7;
                            const PROTO_TLS:  u16 = 91;
                            const PROTO_SSH:  u16 = 92;
                            const PROTO_QUIC: u16 = 188;

                            match cls.master_proto {
                                PROTO_TLS | PROTO_QUIC => {
                                    fs.ja3_hash = detector.flow_ja3_client(&ctx);
                                    fs.ja3s_hash = detector.flow_ja3_server(&ctx);
                                    fs.tls_version = detector.flow_tls_version(&ctx);
                                    fs.tls_cert_sha1 = detector.flow_tls_cert_sha1(&ctx);
                                    fs.ja4_client = detector.flow_ja4_client(&ctx);
                                    fs.tls_alpn = detector.flow_tls_alpn(&ctx);
                                    fs.tls_issuer_dn = detector.flow_tls_issuer_dn(&ctx);
                                    fs.tls_subject_dn = detector.flow_tls_subject_dn(&ctx);
                                }
                                PROTO_SSH => {
                                    fs.ssh_hassh_client = detector.flow_ssh_hassh_client(&ctx);
                                    fs.ssh_hassh_server = detector.flow_ssh_hassh_server(&ctx);
                                }
                                PROTO_HTTP => {
                                    fs.http_method = detector.flow_http_method(&ctx);
                                    fs.http_status = detector.flow_http_status(&ctx);
                                    fs.http_url = detector.flow_http_url(&ctx);
                                    fs.http_user_agent = detector.flow_http_user_agent(&ctx);
                                    fs.http_content_type = detector.flow_http_content_type(&ctx);
                                    fs.http_server = detector.flow_http_server(&ctx);
                                }
                                PROTO_DNS => {
                                    let (dns_buf, dns_cnt) = detector.flow_dns_answers(&ctx);
                                    fs.dns_answers = dns_buf;
                                    fs.dns_answer_count = dns_cnt;
                                }
                                _ => {} // other protocols: no union fields to extract
                            }
                            // ctx is dropped here → ndpi_free_flow_data runs
                        }
                    }
                }

                // ── Adaptive IPC sampling based on ring occupancy ──
                // Every ADAPTIVE_CHECK_INTERVAL packets, read ring occupancy
                // and adjust skip_mask to prevent ring from filling up.
                adaptive_check_counter += 1;
                if adaptive_check_counter >= ADAPTIVE_CHECK_INTERVAL {
                    adaptive_check_counter = 0;
                    let occ = writer.occupancy_frac256(); // 0..256
                    let old_mask = adaptive_skip_mask;
                    adaptive_skip_mask = if occ < 64 {
                        0   // <25% full: push all
                    } else if occ < 128 {
                        1   // 25-50%: push 50% (skip odd)
                    } else if occ < 192 {
                        3   // 50-75%: push 25%
                    } else if occ < 224 {
                        7   // 75-87.5%: push 12.5%
                    } else {
                        15  // >87.5%: push 6.25% (near-full, first-packet-like)
                    };
                    if adaptive_skip_mask != old_mask {
                        if adaptive_skip_mask > 0 && old_mask == 0 {
                            metrics.ipc_backpressure_events.fetch_add(1, Ordering::Relaxed);
                        }
                        backpressure_active = adaptive_skip_mask > 0;
                    }
                }

                let (flow_pkts, flow_ipc_sent) = flow.flow_counters(&parsed.five_tuple);
                // Always push new flows and nDPI-final frames.
                // For other packets, apply adaptive sampling via skip_mask.
                let should_push = if is_new || cls.is_final {
                    true
                } else if adaptive_skip_mask == 0 {
                    decide_sample(&cfg, is_new, flow_ipc_sent, flow_pkts, cls.is_final)
                } else {
                    // Use flow_pkts as a cheap counter to distribute skips.
                    (flow_pkts & adaptive_skip_mask) == 0
                };

                if should_push {
                    let n = encode_packet_frame(&mut batch_bufs[batch_count], &parsed, snaplen, &cls, ndpi_flags);
                    if n > 0 {
                        batch_lens[batch_count] = n;
                        batch_count += 1;
                        flow.inc_ipc_sent(&parsed.five_tuple);
                        if batch_count >= IPC_BATCH_SIZE {
                            flush_batch(&writer, &batch_bufs, &batch_lens, batch_count,
                                        &metrics, &mut ipc_consecutive_drops, &mut backpressure_active, worker_id);
                            batch_count = 0;
                        }
                    }
                }
            }

            // Flush remaining batch (partial) at end of poll cycle to bound latency.
            if batch_count > 0 {
                flush_batch(&writer, &batch_bufs, &batch_lens, batch_count,
                            &metrics, &mut ipc_consecutive_drops, &mut backpressure_active, worker_id);
                batch_count = 0;
            }
        }

        // ─── 定时任务 ─────────────────────────────────────────────────────
        let now = Instant::now();

        if now.duration_since(last_snap) >= snap_interval {
            push_flow_snapshots(&writer, &mut flow, &mut snap_buf, &metrics, now_ns());
            metrics.flow_count.store(flow.len() as u64, Ordering::Relaxed);
            last_snap = now;
        }

        if now.duration_since(last_hb) >= hb_interval {
            // Heartbeats go out-of-band via dedicated SHM — never blocked by
            // ring backpressure. The old ring-based push is kept as a fallback
            // for agents that haven't been upgraded yet.
            hb_shm.update(
                metrics.rx_packets.load(Ordering::Relaxed),
                metrics.rx_bytes.load(Ordering::Relaxed),
                metrics.ipc_pushed.load(Ordering::Relaxed),
                metrics.ipc_drops.load(Ordering::Relaxed),
                flow.len() as u64,
            );
            push_heartbeat(&writer, worker_id, &metrics);
            if let Ok(stats) = src.read_stats() {
                if stats.drops > 0 {
                    tracing::warn!(
                        worker = worker_id,
                        kernel_drops = stats.drops,
                        kernel_pkts = stats.packets,
                        "kernel reports drops since last poll"
                    );
                }
            }
            last_hb = now;
        }

        // ─── 网卡 link-down 检测 ──────────────────────────────────────────
        if now.duration_since(last_link_check) >= link_check_interval {
            if !check_iface_link(&cfg.capture.iface) {
                metrics.iface_down_seconds.fetch_add(
                    cfg.resilience.link_check_interval_seconds, Ordering::Relaxed);
                tracing::warn!(worker = worker_id, iface = %cfg.capture.iface, "interface link DOWN");
            }
            last_link_check = now;
        }

        // ─── 磁盘剩余空间检测（PCAP 暂停/恢复）──────────────────────────
        if cfg.storage.enabled && now.duration_since(last_disk_check) >= disk_check_interval {
            let free = disk_free_bytes(&cfg.storage.dir);
            if free < pcap_disk_min_free {
                if !pcap_paused {
                    pcap_paused = true;
                    tracing::warn!(
                        worker = worker_id,
                        free_mb = free / (1024 * 1024),
                        min_mb = cfg.resilience.pcap_disk_min_free_mb,
                        "PCAP storage PAUSED — disk space low"
                    );
                }
            } else if pcap_paused {
                pcap_paused = false;
                tracing::info!(worker = worker_id, "PCAP storage RESUMED — disk space recovered");
            }
            last_disk_check = now;
        }
    }

    tracing::info!(worker = worker_id, "worker stopping");
    Ok(())
}

// ───────────────────────────────────────────────────────────────────────────
// Sampling decision
// ───────────────────────────────────────────────────────────────────────────

fn decide_sample(cfg: &Config, is_new: bool, flow_ipc_sent: u32, flow_packets: u64, ndpi_final: bool) -> bool {
    match cfg.sample.strategy.as_str() {
        "all" => true,
        "first_n_per_flow" => {
            // Once nDPI has classified the flow, no need to keep pushing packets.
            // Most protocols are identified in 1-3 packets.
            if ndpi_final && flow_ipc_sent >= 1 {
                // Still honour periodic sampling for long-lived flows.
                if cfg.sample.periodic_every > 0 {
                    return (flow_packets % cfg.sample.periodic_every as u64) == 0;
                }
                return false;
            }
            // Push first N packets for nDPI classification.
            if flow_ipc_sent < cfg.sample.first_n {
                return true;
            }
            // After first_n, periodically sample.
            if cfg.sample.periodic_every > 0 {
                return (flow_packets % cfg.sample.periodic_every as u64) == 0;
            }
            false
        }
        _ => is_new,
    }
}

// ───────────────────────────────────────────────────────────────────────────
// Frame encoding into IPC wire format
// ───────────────────────────────────────────────────────────────────────────

fn encode_packet_frame(
    buf: &mut [u8],
    parsed: &ParsedPacket,
    snaplen: usize,
    cls: &Classification,
    ndpi_flags: u16,
) -> usize {
    let cap_len = parsed.bytes.len().min(snaplen);
    let payload_size = wire::PACKET_PAYLOAD_HEADER_SIZE + cap_len;
    let total = wire::FRAME_HEADER_SIZE + payload_size;
    if total > buf.len() {
        return 0;
    }

    let hdr = wire::FrameHeader {
        magic: wire::MAGIC,
        version: wire::VERSION,
        frame_type: wire::FrameType::Packet as u16,
        flags: 0,
        ts_ns: parsed.ts_ns,
        payload_len: payload_size as u32,
        flow_hash: parsed.five_tuple.flow_hash(),
    };
    // SAFETY: bounds checked above; buf has at least `total` bytes.
    unsafe {
        std::ptr::write_unaligned(buf.as_mut_ptr() as *mut wire::FrameHeader, hdr);
    }

    let l2f: u8 = (parsed.l2.is_broadcast as u8)
        | ((parsed.l2.is_multicast as u8) << 1)
        | ((parsed.has_l3 as u8) << 2);

    let pp = wire::PacketPayload {
        src_ip: parsed.five_tuple.src_ip,
        dst_ip: parsed.five_tuple.dst_ip,
        src_port: parsed.five_tuple.src_port,
        dst_port: parsed.five_tuple.dst_port,
        protocol: parsed.five_tuple.protocol,
        is_v6: parsed.five_tuple.is_v6 as u8,
        _pad: [0; 2],
        orig_len: parsed.orig_len,
        cap_len: cap_len as u32,
        master_proto: cls.master_proto,
        app_proto: cls.app_proto,
        category: cls.category,
        ndpi_flags,
        ndpi_risk: cls.risk,
        // v4 L2 fields
        src_mac: parsed.l2.src_mac,
        dst_mac: parsed.l2.dst_mac,
        ether_type: parsed.l2.ether_type,
        inner_ether_type: parsed.l2.inner_ether_type,
        l2_proto: parsed.l2.l2_proto as u8,
        vlan_depth: parsed.l2.vlan_depth,
        vlan_id: parsed.l2.vlan_id,
        l2_flags: l2f,
        arp_op: parsed.l2.arp_op as u8,
        l3_proto: parsed.l3_proto as u8,
        icmpv6_type: parsed.icmpv6_type as u8,
        arp_sender_ip: parsed.l2.arp_sender_ip,
        arp_target_ip: parsed.l2.arp_target_ip,
        ipv6_ext_mask: parsed.ipv6_ext_mask,
        _pad3: [0; 3],
    };
    // SAFETY: bounds checked; correct offset.
    unsafe {
        std::ptr::write_unaligned(
            buf.as_mut_ptr().add(wire::FRAME_HEADER_SIZE) as *mut wire::PacketPayload,
            pp,
        );
    }

    let bytes_off = wire::FRAME_HEADER_SIZE + wire::PACKET_PAYLOAD_HEADER_SIZE;
    buf[bytes_off..bytes_off + cap_len].copy_from_slice(&parsed.bytes[..cap_len]);
    total
}

// ───────────────────────────────────────────────────────────────────────────
// Batch flush — amortises write_idx store across multiple frames
// ───────────────────────────────────────────────────────────────────────────

/// Flush accumulated IPC batch via `try_push_batch`. One atomic `write_idx`
/// store for up to `count` frames instead of one per frame.
#[inline]
fn flush_batch(
    writer: &IpcWriter,
    bufs: &[Vec<u8>],
    lens: &[usize],
    count: usize,
    metrics: &crate::metrics::Metrics,
    consecutive_drops: &mut u64,
    backpressure_active: &mut bool,
    worker_id: u32,
) {
    // Build slice-of-slices referencing the pre-encoded buffers.
    let refs: Vec<&[u8]> = (0..count)
        .map(|i| &bufs[i][..lens[i]])
        .collect();

    let pushed = writer.try_push_batch(&refs);
    let dropped = count - pushed;

    if pushed > 0 {
        metrics.ipc_pushed.fetch_add(pushed as u64, Ordering::Relaxed);
    }
    if dropped > 0 {
        metrics.ipc_drops.fetch_add(dropped as u64, Ordering::Relaxed);
        *consecutive_drops += dropped as u64;
    } else {
        // Only reset consecutive drops when an ENTIRE batch succeeds
        // (zero drops). This prevents hysteresis oscillation where a
        // single partial push releases backpressure prematurely.
        *consecutive_drops = 0;
        if *backpressure_active {
            *backpressure_active = false;
            tracing::info!(worker = worker_id, "IPC backpressure released (ring drained)");
        }
    }
}

// ───────────────────────────────────────────────────────────────────────────
// Flow snapshot + heartbeat push
// ───────────────────────────────────────────────────────────────────────────

/// Maximum flow snapshot frames to push per cycle. This prevents a large
/// flow table from generating a burst that saturates the ring and stalls
/// the hot loop. Remaining flows will be sent in subsequent cycles.
const MAX_SNAPSHOT_PUSH_PER_CYCLE: usize = 512;

fn push_flow_snapshots(
    writer: &IpcWriter,
    flow: &mut FlowTable,
    out: &mut Vec<FlowSnapshot>,
    metrics: &Metrics,
    now_ns: u64,
) {
    flow.drain_into(out, now_ns);
    if out.is_empty() {
        return;
    }

    let entry_size = wire::FLOW_SNAPSHOT_ENTRY_SIZE;
    let frame_size = wire::FRAME_HEADER_SIZE + entry_size;
    let mut buf = vec![0u8; frame_size];
    let limit = out.len().min(MAX_SNAPSHOT_PUSH_PER_CYCLE);

    let mut push_failures: u32 = 0;
    for s in out[..limit].iter() {
        // Bail early if ring is congested — avoid blocking the hot loop.
        if push_failures >= 8 {
            break;
        }

        let hdr = wire::FrameHeader {
            magic: wire::MAGIC,
            version: wire::VERSION,
            frame_type: wire::FrameType::FlowSnapshot as u16,
            flags: 0,
            ts_ns: now_ns,
            payload_len: entry_size as u32,
            flow_hash: s.key.flow_hash(),
        };
        // SAFETY: buf is sized exactly `frame_size`.
        unsafe {
            std::ptr::write_unaligned(buf.as_mut_ptr() as *mut wire::FrameHeader, hdr);
        }

        let entry = wire::FlowSnapshotEntry {
            src_ip: s.key.src_ip,
            dst_ip: s.key.dst_ip,
            src_port: s.key.src_port,
            dst_port: s.key.dst_port,
            protocol: s.key.protocol,
            is_v6: s.key.is_v6 as u8,
            _pad: [0; 4],
            packets: s.packets,
            bytes: s.bytes,
            first_seen_ns: s.first_seen_ns,
            last_seen_ns: s.last_seen_ns,
            master_proto: s.cls.master_proto,
            app_proto: s.cls.app_proto,
            category: s.cls.category,
            ndpi_flags: if s.cls.is_final { NDPI_FLAG_FINAL } else { 0 },
            ndpi_risk: s.cls.risk,
            host: s.host,
            // v4 L2 fields from cached first-packet info
            src_mac: s.l2.src_mac,
            dst_mac: s.l2.dst_mac,
            ether_type: s.l2.ether_type,
            inner_ether_type: s.l2.inner_ether_type,
            l2_proto: s.l2.l2_proto as u8,
            vlan_depth: s.l2.vlan_depth,
            vlan_id: s.l2.vlan_id,
            l2_flags: (s.l2.is_broadcast as u8)
                | ((s.l2.is_multicast as u8) << 1)
                | (1u8 << 2), // has_l3 always true for flow table entries
            l3_proto: s.l3_proto as u8,
            icmpv6_type: s.icmpv6_type as u8,
            ipv6_ext_mask: s.ipv6_ext_mask,
            // v5 security fields
            ja3_hash: s.ja3_hash,
            ja3s_hash: s.ja3s_hash,
            dns_answers: s.dns_answers,
            dns_answer_count: s.dns_answer_count,
            http_method: s.http_method,
            http_status: s.http_status,
            tls_cert_sha1: s.tls_cert_sha1,
            tls_version: s.tls_version,
            _pad_v5: [0; 2],
            // v6 extended nDPI fields
            confidence: s.confidence,
            _pad_v6: [0; 3],
            ja4_client: s.ja4_client,
            _pad_v6b: [0; 3],
            ssh_hassh_client: s.ssh_hassh_client,
            ssh_hassh_server: s.ssh_hassh_server,
            tls_alpn: s.tls_alpn,
            tls_issuer_dn: s.tls_issuer_dn,
            tls_subject_dn: s.tls_subject_dn,
            http_url: s.http_url,
            http_user_agent: s.http_user_agent,
            http_content_type: s.http_content_type,
            http_server: s.http_server,
        };
        // SAFETY: offset within buf.
        unsafe {
            std::ptr::write_unaligned(
                buf.as_mut_ptr().add(wire::FRAME_HEADER_SIZE) as *mut wire::FlowSnapshotEntry,
                entry,
            );
        }

        if writer.try_push_priority(&buf).is_err() {
            metrics.ipc_drops.fetch_add(1, Ordering::Relaxed);
            push_failures += 1;
        } else {
            push_failures = 0;
        }
    }
}

fn push_heartbeat(writer: &IpcWriter, worker_id: u32, metrics: &Metrics) {
    let payload_size = wire::HEARTBEAT_PAYLOAD_SIZE;
    let total = wire::FRAME_HEADER_SIZE + payload_size;
    let mut buf = vec![0u8; total];

    let snap = metrics.snapshot();
    let hdr = wire::FrameHeader {
        magic: wire::MAGIC,
        version: wire::VERSION,
        frame_type: wire::FrameType::Heartbeat as u16,
        flags: 0,
        ts_ns: now_ns(),
        payload_len: payload_size as u32,
        flow_hash: 0,
    };
    // SAFETY: bounds checked.
    unsafe {
        std::ptr::write_unaligned(buf.as_mut_ptr() as *mut wire::FrameHeader, hdr);
    }

    let hb = wire::HeartbeatPayload {
        worker_id,
        _pad: 0,
        rx_packets: snap.rx_packets,
        rx_bytes: snap.rx_bytes,
        ipc_pushed: snap.ipc_pushed,
        ipc_drops: snap.ipc_drops,
        flow_count: snap.flow_count,
    };
    // SAFETY: offset within buf.
    unsafe {
        std::ptr::write_unaligned(
            buf.as_mut_ptr().add(wire::FRAME_HEADER_SIZE) as *mut wire::HeartbeatPayload,
            hb,
        );
    }

    // Heartbeats use priority push: the ring reserves 12.5% capacity for
    // control frames, so heartbeats are only dropped when truly 100% full.
    if writer.try_push_priority(&buf).is_err() {
        tracing::warn!(worker_id, "heartbeat IPC push failed — ring 100% full");
        metrics.ipc_drops.fetch_add(1, Ordering::Relaxed);
    }
}

// ───────────────────────────────────────────────────────────────────────────
// Utilities
// ───────────────────────────────────────────────────────────────────────────

fn pin_to_cpu(cpu: usize) {
    if let Some(cores) = core_affinity::get_core_ids() {
        if let Some(c) = cores.into_iter().find(|c| c.id == cpu) {
            if !core_affinity::set_for_current(c) {
                tracing::warn!(cpu, "failed to pin worker to CPU");
            }
        } else {
            tracing::warn!(cpu, "CPU id not available, worker will float");
        }
    }
}

fn now_ns() -> u64 {
    use std::time::SystemTime;
    SystemTime::now()
        .duration_since(SystemTime::UNIX_EPOCH)
        .map(|d| d.as_nanos() as u64)
        .unwrap_or(0)
}

/// 检查网卡 operstate 是否为 "up"。读取 /sys/class/net/<iface>/operstate。
fn check_iface_link(iface: &str) -> bool {
    let path = format!("/sys/class/net/{iface}/operstate");
    match std::fs::read_to_string(&path) {
        Ok(s) => s.trim() == "up",
        Err(_) => true, // 读不到则假设正常，避免误报
    }
}

/// 获取指定路径所在文件系统的可用字节数。
fn disk_free_bytes(path: &std::path::Path) -> u64 {
    let c_path = match std::ffi::CString::new(path.to_string_lossy().as_bytes().to_vec()) {
        Ok(p) => p,
        Err(_) => return u64::MAX,
    };
    unsafe {
        let mut stat: libc::statvfs = std::mem::zeroed();
        if libc::statvfs(c_path.as_ptr(), &mut stat) == 0 {
            stat.f_bavail as u64 * stat.f_bsize as u64
        } else {
            u64::MAX // 查询失败不暂停写入
        }
    }
}

// ───────────────────────────────────────────────────────────────────────────
// PacketSource construction helpers
// ───────────────────────────────────────────────────────────────────────────

/// Open an AF_PACKET source using the existing ring configuration.
fn open_af_packet_source(cfg: &Config, _worker_id: u32) -> Result<AfPacketSource> {
    AfPacketSource::open(
        &cfg.capture.iface,
        cfg.capture.block_size,
        cfg.capture.block_count,
        cfg.capture.frame_size,
        cfg.capture.block_timeout_ms,
        cfg.capture.fanout_id,
    )
}

/// Open an AF_XDP source. Each worker binds to a specific RX queue.
fn open_xdp_source(cfg: &Config, worker_id: u32) -> Result<XdpSocket> {
    let queue_id = match &cfg.capture.xdp_queue_ids {
        Some(ids) => {
            let idx = worker_id as usize % ids.len();
            ids[idx]
        }
        None => worker_id, // default: worker_id % num_queues
    };
    XdpSocket::open(&cfg.capture.iface, queue_id, cfg.capture.xdp_zero_copy)
}

/// Register an XSK socket fd in the XSKMAP via bpf() syscall.
fn register_xsk_in_map(map_fd: std::os::fd::RawFd, queue_id: u32, xsk_fd: std::os::fd::RawFd) -> Result<()> {
    #[repr(C)]
    struct BpfMapUpdateAttr {
        map_fd: u32,
        key: u64,
        value: u64,
        flags: u64,
    }

    let key = queue_id.to_ne_bytes();
    let val = xsk_fd.to_ne_bytes();

    let attr = BpfMapUpdateAttr {
        map_fd: map_fd as u32,
        key: key.as_ptr() as u64,
        value: val.as_ptr() as u64,
        flags: 0,
    };

    let r = unsafe {
        libc::syscall(
            321i64, // SYS_bpf on x86_64
            2i64,   // BPF_MAP_UPDATE_ELEM
            &attr as *const _ as i64,
            std::mem::size_of::<BpfMapUpdateAttr>() as i64,
        )
    };
    if r < 0 {
        return Err(crate::error::Error::Io(std::io::Error::last_os_error()));
    }
    Ok(())
}
