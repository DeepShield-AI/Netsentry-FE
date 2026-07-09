//! Capture 全局计数器。
//!
//! 仅原子加；snapshot 用于日志和 prometheus export。
//!
//! 每个计数器独占一条 cache line (64 bytes)，消除多 worker 并发
//! fetch_add 时的 false sharing。

use std::sync::atomic::{AtomicU64, Ordering};

/// 64-byte aligned atomic counter — one per cache line.
/// Prevents false sharing when multiple workers update different counters.
#[repr(C, align(64))]
pub struct CacheLine(pub AtomicU64);

impl Default for CacheLine {
    #[inline]
    fn default() -> Self {
        Self(AtomicU64::new(0))
    }
}

impl CacheLine {
    #[inline(always)]
    pub fn fetch_add(&self, val: u64, order: Ordering) -> u64 {
        self.0.fetch_add(val, order)
    }
    #[inline(always)]
    pub fn load(&self, order: Ordering) -> u64 {
        self.0.load(order)
    }
    #[inline(always)]
    pub fn store(&self, val: u64, order: Ordering) {
        self.0.store(val, order)
    }
}

#[derive(Default)]
pub struct Metrics {
    pub rx_packets: CacheLine,
    pub rx_bytes: CacheLine,
    pub parse_errors: CacheLine,
    pub ipc_pushed: CacheLine,
    pub ipc_drops: CacheLine,
    pub blocks_processed: CacheLine,
    pub flow_count: CacheLine,
    /// 全流量存储：已写入 PCAP 的包数 / 字节数 / 写失败数。
    pub pcap_packets: CacheLine,
    pub pcap_bytes: CacheLine,
    pub pcap_errors: CacheLine,
    // ─── Robustness metrics ─────────────────────────────────────────────────
    /// Worker 崩溃后被重新启动的次数。
    pub worker_restarts: CacheLine,
    /// 网卡 link down 累计秒数。
    pub iface_down_seconds: CacheLine,
    /// 流表因容量满被驱逐的流数。
    pub flow_evictions: CacheLine,
    /// PCAP 存储暂停（磁盘满）期间跳过的包数。
    pub pcap_skipped: CacheLine,
    /// Worker watchdog 检测到的卡死次数。
    pub worker_stalls: CacheLine,
    /// IPC 连续丢帧触发降级（切采样）的次数。
    pub ipc_backpressure_events: CacheLine,
}

/// Per-worker watchdog 时间戳（纳秒 epoch），由 worker 每次循环更新。
/// 控制面周期检测，若差值超过阈值则判定卡死。
///
/// 每个 timestamp 独占一条 cache line，避免相邻 worker 互相 invalidate。
pub struct WorkerWatchdog {
    timestamps: Vec<CacheLine>,
}

impl WorkerWatchdog {
    pub fn new(worker_count: usize) -> Self {
        let mut timestamps = Vec::with_capacity(worker_count);
        for _ in 0..worker_count {
            timestamps.push(CacheLine::default());
        }
        Self { timestamps }
    }

    /// Worker 调用：更新自己的活性时间戳。
    #[inline]
    pub fn heartbeat(&self, worker_id: u32, ts_ns: u64) {
        if let Some(t) = self.timestamps.get(worker_id as usize) {
            t.store(ts_ns, Ordering::Relaxed);
        }
    }

    /// 控制面调用：返回超过 `stall_threshold_ns` 未更新的 worker id 列表。
    pub fn stalled_workers(&self, now_ns: u64, stall_threshold_ns: u64) -> Vec<u32> {
        let mut stalled = Vec::new();
        for (i, t) in self.timestamps.iter().enumerate() {
            let last = t.load(Ordering::Relaxed);
            if last > 0 && now_ns.saturating_sub(last) > stall_threshold_ns {
                stalled.push(i as u32);
            }
        }
        stalled
    }
}

#[derive(Debug, Clone, Copy)]
#[allow(dead_code)]
pub struct Snapshot {
    pub rx_packets: u64,
    pub rx_bytes: u64,
    pub parse_errors: u64,
    pub ipc_pushed: u64,
    pub ipc_drops: u64,
    pub blocks_processed: u64,
    pub flow_count: u64,
    pub pcap_packets: u64,
    pub pcap_bytes: u64,
    pub pcap_errors: u64,
    pub worker_restarts: u64,
    pub iface_down_seconds: u64,
    pub flow_evictions: u64,
    pub pcap_skipped: u64,
    pub worker_stalls: u64,
    pub ipc_backpressure_events: u64,
}

impl Metrics {
    pub fn snapshot(&self) -> Snapshot {
        Snapshot {
            rx_packets: self.rx_packets.load(Ordering::Relaxed),
            rx_bytes: self.rx_bytes.load(Ordering::Relaxed),
            parse_errors: self.parse_errors.load(Ordering::Relaxed),
            ipc_pushed: self.ipc_pushed.load(Ordering::Relaxed),
            ipc_drops: self.ipc_drops.load(Ordering::Relaxed),
            blocks_processed: self.blocks_processed.load(Ordering::Relaxed),
            flow_count: self.flow_count.load(Ordering::Relaxed),
            pcap_packets: self.pcap_packets.load(Ordering::Relaxed),
            pcap_bytes: self.pcap_bytes.load(Ordering::Relaxed),
            pcap_errors: self.pcap_errors.load(Ordering::Relaxed),
            worker_restarts: self.worker_restarts.load(Ordering::Relaxed),
            iface_down_seconds: self.iface_down_seconds.load(Ordering::Relaxed),
            flow_evictions: self.flow_evictions.load(Ordering::Relaxed),
            pcap_skipped: self.pcap_skipped.load(Ordering::Relaxed),
            worker_stalls: self.worker_stalls.load(Ordering::Relaxed),
            ipc_backpressure_events: self.ipc_backpressure_events.load(Ordering::Relaxed),
        }
    }

    /// 渲染为 prometheus exposition format
    pub fn render_prometheus(&self) -> String {
        let s = self.snapshot();
        format!(
            concat!(
                "# HELP netsentry_capture_rx_packets_total Packets received from kernel\n",
                "# TYPE netsentry_capture_rx_packets_total counter\n",
                "netsentry_capture_rx_packets_total {}\n",
                "# HELP netsentry_capture_rx_bytes_total Bytes received from kernel\n",
                "# TYPE netsentry_capture_rx_bytes_total counter\n",
                "netsentry_capture_rx_bytes_total {}\n",
                "# HELP netsentry_capture_parse_errors_total L2-L4 parse failures\n",
                "# TYPE netsentry_capture_parse_errors_total counter\n",
                "netsentry_capture_parse_errors_total {}\n",
                "# HELP netsentry_capture_ipc_pushed_total Frames pushed to agent\n",
                "# TYPE netsentry_capture_ipc_pushed_total counter\n",
                "netsentry_capture_ipc_pushed_total {}\n",
                "# HELP netsentry_capture_ipc_drops_total Frames dropped (ring full or oversize)\n",
                "# TYPE netsentry_capture_ipc_drops_total counter\n",
                "netsentry_capture_ipc_drops_total {}\n",
                "# HELP netsentry_capture_blocks_processed_total Ring blocks processed\n",
                "# TYPE netsentry_capture_blocks_processed_total counter\n",
                "netsentry_capture_blocks_processed_total {}\n",
                "# HELP netsentry_capture_flow_count Current flow-table size (last snapshot)\n",
                "# TYPE netsentry_capture_flow_count gauge\n",
                "netsentry_capture_flow_count {}\n",
                "# HELP netsentry_capture_pcap_packets_total Packets written to full-traffic PCAP storage\n",
                "# TYPE netsentry_capture_pcap_packets_total counter\n",
                "netsentry_capture_pcap_packets_total {}\n",
                "# HELP netsentry_capture_pcap_bytes_total Bytes written to full-traffic PCAP storage\n",
                "# TYPE netsentry_capture_pcap_bytes_total counter\n",
                "netsentry_capture_pcap_bytes_total {}\n",
                "# HELP netsentry_capture_pcap_errors_total Full-traffic PCAP write errors\n",
                "# TYPE netsentry_capture_pcap_errors_total counter\n",
                "netsentry_capture_pcap_errors_total {}\n",
                "# HELP netsentry_capture_worker_restarts_total Worker crash restarts\n",
                "# TYPE netsentry_capture_worker_restarts_total counter\n",
                "netsentry_capture_worker_restarts_total {}\n",
                "# HELP netsentry_capture_iface_down_seconds_total Seconds interface was down\n",
                "# TYPE netsentry_capture_iface_down_seconds_total counter\n",
                "netsentry_capture_iface_down_seconds_total {}\n",
                "# HELP netsentry_capture_flow_evictions_total Flow table evictions\n",
                "# TYPE netsentry_capture_flow_evictions_total counter\n",
                "netsentry_capture_flow_evictions_total {}\n",
                "# HELP netsentry_capture_pcap_skipped_total Packets skipped due to disk full\n",
                "# TYPE netsentry_capture_pcap_skipped_total counter\n",
                "netsentry_capture_pcap_skipped_total {}\n",
                "# HELP netsentry_capture_worker_stalls_total Watchdog-detected worker stalls\n",
                "# TYPE netsentry_capture_worker_stalls_total counter\n",
                "netsentry_capture_worker_stalls_total {}\n",
                "# HELP netsentry_capture_ipc_backpressure_total IPC backpressure degradation events\n",
                "# TYPE netsentry_capture_ipc_backpressure_total counter\n",
                "netsentry_capture_ipc_backpressure_total {}\n",
            ),
            s.rx_packets, s.rx_bytes, s.parse_errors,
            s.ipc_pushed, s.ipc_drops, s.blocks_processed, s.flow_count,
            s.pcap_packets, s.pcap_bytes, s.pcap_errors,
            s.worker_restarts, s.iface_down_seconds, s.flow_evictions,
            s.pcap_skipped, s.worker_stalls, s.ipc_backpressure_events,
        )
    }
}
