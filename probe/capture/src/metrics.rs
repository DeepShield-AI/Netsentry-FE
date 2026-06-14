//! Capture 全局计数器。
//!
//! 仅原子加；snapshot 用于日志和 prometheus export。

use std::sync::atomic::{AtomicU64, Ordering};

#[derive(Default)]
pub struct Metrics {
    pub rx_packets: AtomicU64,
    pub rx_bytes: AtomicU64,
    pub parse_errors: AtomicU64,
    pub ipc_pushed: AtomicU64,
    pub ipc_drops: AtomicU64,
    pub blocks_processed: AtomicU64,
    pub flow_count: AtomicU64,
    /// 全流量存储：已写入 PCAP 的包数 / 字节数 / 写失败数。
    pub pcap_packets: AtomicU64,
    pub pcap_bytes: AtomicU64,
    pub pcap_errors: AtomicU64,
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
        }
    }

    /// 渲染为 prometheus exposition format
    pub fn render_prometheus(&self) -> String {
        let s = self.snapshot();
        format!(
            concat!(
                "# HELP siteguard_capture_rx_packets_total Packets received from kernel\n",
                "# TYPE siteguard_capture_rx_packets_total counter\n",
                "siteguard_capture_rx_packets_total {}\n",
                "# HELP siteguard_capture_rx_bytes_total Bytes received from kernel\n",
                "# TYPE siteguard_capture_rx_bytes_total counter\n",
                "siteguard_capture_rx_bytes_total {}\n",
                "# HELP siteguard_capture_parse_errors_total L2-L4 parse failures\n",
                "# TYPE siteguard_capture_parse_errors_total counter\n",
                "siteguard_capture_parse_errors_total {}\n",
                "# HELP siteguard_capture_ipc_pushed_total Frames pushed to agent\n",
                "# TYPE siteguard_capture_ipc_pushed_total counter\n",
                "siteguard_capture_ipc_pushed_total {}\n",
                "# HELP siteguard_capture_ipc_drops_total Frames dropped (ring full or oversize)\n",
                "# TYPE siteguard_capture_ipc_drops_total counter\n",
                "siteguard_capture_ipc_drops_total {}\n",
                "# HELP siteguard_capture_blocks_processed_total Ring blocks processed\n",
                "# TYPE siteguard_capture_blocks_processed_total counter\n",
                "siteguard_capture_blocks_processed_total {}\n",
                "# HELP siteguard_capture_flow_count Current flow-table size (last snapshot)\n",
                "# TYPE siteguard_capture_flow_count gauge\n",
                "siteguard_capture_flow_count {}\n",
                "# HELP siteguard_capture_pcap_packets_total Packets written to full-traffic PCAP storage\n",
                "# TYPE siteguard_capture_pcap_packets_total counter\n",
                "siteguard_capture_pcap_packets_total {}\n",
                "# HELP siteguard_capture_pcap_bytes_total Bytes written to full-traffic PCAP storage\n",
                "# TYPE siteguard_capture_pcap_bytes_total counter\n",
                "siteguard_capture_pcap_bytes_total {}\n",
                "# HELP siteguard_capture_pcap_errors_total Full-traffic PCAP write errors\n",
                "# TYPE siteguard_capture_pcap_errors_total counter\n",
                "siteguard_capture_pcap_errors_total {}\n",
            ),
            s.rx_packets, s.rx_bytes, s.parse_errors,
            s.ipc_pushed, s.ipc_drops, s.blocks_processed, s.flow_count,
            s.pcap_packets, s.pcap_bytes, s.pcap_errors,
        )
    }
}
