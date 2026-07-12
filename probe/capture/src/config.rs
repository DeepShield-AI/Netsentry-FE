//! Capture 进程配置（toml 加载）。

use serde::Deserialize;
use std::path::{Path, PathBuf};

use crate::error::{Error, Result};

#[derive(Debug, Deserialize, Clone)]
pub struct Config {
    pub capture: CaptureCfg,
    pub flow_table: FlowCfg,
    pub ipc: IpcCfg,
    pub sample: SampleCfg,
    pub control: ControlCfg,
    /// 全流量存储（完整数据包落盘 PCAP）。缺省整段时默认关闭。
    #[serde(default)]
    pub storage: StorageCfg,
    /// 鲁棒性与可靠性参数。
    #[serde(default)]
    pub resilience: ResilienceCfg,
    /// TAP 镜像（将收到的包写入 TAP 设备供 Suricata 检测）。
    #[serde(default)]
    pub tap_mirror: TapMirrorCfg,
}

#[derive(Debug, Deserialize, Clone)]
pub struct CaptureCfg {
    /// 抓包网卡，如 "eth0"
    pub iface: String,
    /// PACKET_FANOUT group id（多 worker 共享，内核按此 id 做 RSS 分流）
    pub fanout_id: u16,
    /// 每个 ring block 字节数（必须页对齐，建议 1MB）
    pub block_size: usize,
    /// 每 worker ring 的 block 数（block_size * block_count = 单 worker 内存）
    pub block_count: usize,
    /// 每个 frame 槽位字节数（≥ MTU+开销，建议 2048）
    pub frame_size: usize,
    /// kernel 回收 block 给用户态的最大延迟 ms
    pub block_timeout_ms: u32,
    /// payload 截断长度（snaplen），写 IPC 时只送前 N 字节
    pub snaplen: usize,
    /// worker CPU 列表，"auto" = 全核 / 或显式 [0, 1, 2, 3]
    pub workers: WorkersCfg,
    /// 抓包模式："af_packet" (default) 或 "af_xdp" (zero-copy, M2)
    #[serde(default = "default_capture_mode")]
    pub mode: String,
    /// AF_XDP: 是否请求零拷贝模式（需要网卡驱动支持）
    #[serde(default = "default_xdp_zero_copy")]
    pub xdp_zero_copy: bool,
    /// AF_XDP: 每个 worker 绑定的 RX 队列 ID（None = worker_id % num_queues）
    #[serde(default)]
    pub xdp_queue_ids: Option<Vec<u32>>,
    /// AF_XDP: 白名单端口 — 这些端口的流量走 XDP_PASS (保持内核协议栈可达)，
    /// 其余流量重定向到 AF_XDP socket。防止管理流量 (SSH 等) 被劫持导致断网。
    #[serde(default = "default_xdp_pass_ports")]
    pub xdp_pass_ports: Vec<u16>,
}

#[derive(Debug, Deserialize, Clone)]
#[serde(untagged)]
pub enum WorkersCfg {
    Auto(String),
    Explicit(Vec<usize>),
}

#[derive(Debug, Deserialize, Clone)]
pub struct FlowCfg {
    pub size_per_core: usize,
    pub expire_seconds: u64,
    pub snapshot_interval_ms: u64,
}

#[derive(Debug, Deserialize, Clone)]
pub struct IpcCfg {
    pub shm_dir: PathBuf,
    pub ring_capacity: usize,
    pub ring_slot_size: usize,
}

#[derive(Debug, Deserialize, Clone)]
pub struct SampleCfg {
    /// "all" | "first_n_per_flow"
    pub strategy: String,
    pub first_n: u32,
    pub periodic_every: u32,
}

#[derive(Debug, Deserialize, Clone)]
pub struct ControlCfg {
    pub listen: PathBuf,
    pub prometheus_port: Option<u16>,
}

/// 全流量存储配置（完整数据包写 PCAP 段文件到磁盘）。
///
/// 写入路径：每个 worker 写 `dir/cap-w{id}-{epoch_ms}.pcap.active`，按
/// `segment_mb` / `segment_seconds` 轮转，轮转时改名去掉 `.active`。
/// janitor 周期回收：总大小超过 `max_disk_mb` 时按时间最旧优先删除已关闭段；
/// 同时删除 mtime 早于 `retention_seconds` 的段（0 = 不按时间清）。
#[derive(Debug, Deserialize, Clone)]
pub struct StorageCfg {
    /// 是否开启全流量落盘。
    #[serde(default)]
    pub enabled: bool,
    /// PCAP 段文件目录（应为持久磁盘，不要用 tmpfs）。
    #[serde(default = "default_storage_dir")]
    pub dir: PathBuf,
    /// 磁盘缓冲区上限（MB）。所有段文件总和超过即按最旧优先删除。
    #[serde(default = "default_max_disk_mb")]
    pub max_disk_mb: u64,
    /// 保留时长（秒）。早于此年龄的段被清除；0 = 不按时间清，仅靠容量。
    #[serde(default)]
    pub retention_seconds: u64,
    /// 单段最大字节（MB）触发轮转。
    #[serde(default = "default_segment_mb")]
    pub segment_mb: u64,
    /// 单段最大时长（秒）触发轮转（即使未到 segment_mb）。
    #[serde(default = "default_segment_seconds")]
    pub segment_seconds: u64,
    /// 写入 PCAP 全局头的 snaplen（实际落盘字节仍受 capture.frame_size 限制）。
    #[serde(default = "default_storage_snaplen")]
    pub snaplen: u32,
    /// 封口后是否 zstd 压缩归档 (PCAP-P5)。
    #[serde(default)]
    pub compress_sealed: bool,
    /// zstd 压缩级别 (1-19, 默认 3)。
    #[serde(default = "default_compress_level")]
    pub compress_level: i32,
}

fn default_compress_level() -> i32 { 3 }

fn default_storage_dir() -> PathBuf { PathBuf::from("/var/lib/netsentry/pcap") }
fn default_max_disk_mb() -> u64 { 4096 }
fn default_segment_mb() -> u64 { 256 }
fn default_segment_seconds() -> u64 { 300 }
fn default_storage_snaplen() -> u32 { 65535 }
fn default_capture_mode() -> String { "af_packet".to_string() }
fn default_xdp_zero_copy() -> bool { true }
fn default_xdp_pass_ports() -> Vec<u16> { vec![22, 53, 68, 443, 7080, 7090] }

impl Default for StorageCfg {
    fn default() -> Self {
        StorageCfg {
            enabled: false,
            dir: default_storage_dir(),
            max_disk_mb: default_max_disk_mb(),
            retention_seconds: 0,
            segment_mb: default_segment_mb(),
            segment_seconds: default_segment_seconds(),
            snaplen: default_storage_snaplen(),
            compress_sealed: false,
            compress_level: default_compress_level(),
        }
    }
}

/// 鲁棒性与可靠性配置。
#[derive(Debug, Deserialize, Clone)]
pub struct ResilienceCfg {
    /// Worker 崩溃后最大自动重启次数（超过则放弃该 worker）。
    #[serde(default = "default_max_worker_restarts")]
    pub max_worker_restarts: u32,
    /// Watchdog 卡死判定阈值（秒）：worker 超过此时间未更新心跳则视为卡死。
    #[serde(default = "default_watchdog_stall_seconds")]
    pub watchdog_stall_seconds: u64,
    /// 磁盘剩余空间低于此 MB 值时暂停 PCAP 写入。
    #[serde(default = "default_pcap_disk_min_free_mb")]
    pub pcap_disk_min_free_mb: u64,
    /// IPC 连续丢帧超过此数量时触发背压降级（切到采样模式）。
    #[serde(default = "default_ipc_backpressure_threshold")]
    pub ipc_backpressure_threshold: u64,
    /// 网卡 link-down 检测间隔（秒）。
    #[serde(default = "default_link_check_interval_seconds")]
    pub link_check_interval_seconds: u64,
}

impl Default for ResilienceCfg {
    fn default() -> Self {
        Self {
            max_worker_restarts: default_max_worker_restarts(),
            watchdog_stall_seconds: default_watchdog_stall_seconds(),
            pcap_disk_min_free_mb: default_pcap_disk_min_free_mb(),
            ipc_backpressure_threshold: default_ipc_backpressure_threshold(),
            link_check_interval_seconds: default_link_check_interval_seconds(),
        }
    }
}

/// TAP 镜像配置：将抓到的包镜像到 TAP 虚拟网卡供 Suricata IDS 检测。
///
/// 数据路径：NIC → AF_XDP → capture worker → write(TAP fd) → Suricata AF_PACKET workers
/// 优势：Suricata 以多线程 AF_PACKET workers 模式运行，吞吐可达 5-8 Gbps。
#[derive(Debug, Deserialize, Clone)]
pub struct TapMirrorCfg {
    /// 是否启用 TAP 镜像。
    #[serde(default)]
    pub enabled: bool,
    /// TAP 设备名称（如 "nstap0"）。
    #[serde(default = "default_tap_name")]
    pub device: String,
}

impl Default for TapMirrorCfg {
    fn default() -> Self {
        Self {
            enabled: false,
            device: default_tap_name(),
        }
    }
}

fn default_tap_name() -> String { "nstap0".to_string() }

fn default_max_worker_restarts() -> u32 { 3 }
fn default_watchdog_stall_seconds() -> u64 { 5 }
fn default_pcap_disk_min_free_mb() -> u64 { 512 }
fn default_ipc_backpressure_threshold() -> u64 { 10000 }
fn default_link_check_interval_seconds() -> u64 { 2 }

impl Config {
    pub fn load(path: &Path) -> Result<Self> {
        let raw = std::fs::read_to_string(path)?;
        let cfg: Config = toml::from_str(&raw)?;
        cfg.validate()?;
        Ok(cfg)
    }

    fn validate(&self) -> Result<()> {
        if !self.ipc.ring_capacity.is_power_of_two() {
            return Err(Error::Config("ipc.ring_capacity must be power of two".into()));
        }
        if self.capture.block_size % 4096 != 0 {
            return Err(Error::Config("capture.block_size must be page-aligned (multiple of 4096)".into()));
        }
        if self.capture.block_size % self.capture.frame_size != 0 {
            return Err(Error::Config("capture.block_size must be multiple of frame_size".into()));
        }
        if !matches!(self.sample.strategy.as_str(), "all" | "first_n_per_flow") {
            return Err(Error::Config(format!("sample.strategy {:?} unknown", self.sample.strategy)));
        }
        if !matches!(self.capture.mode.as_str(), "af_packet" | "af_xdp") {
            return Err(Error::Config(format!("capture.mode {:?} unknown (expected \"af_packet\" or \"af_xdp\")", self.capture.mode)));
        }
        if self.storage.enabled {
            if self.storage.max_disk_mb == 0 {
                return Err(Error::Config("storage.max_disk_mb must be > 0 when enabled".into()));
            }
            if self.storage.segment_mb == 0 {
                return Err(Error::Config("storage.segment_mb must be > 0 when enabled".into()));
            }
            if self.storage.segment_seconds == 0 {
                return Err(Error::Config("storage.segment_seconds must be > 0 when enabled".into()));
            }
            // 单段不能超过总缓冲区，否则一个段就撑爆，janitor 永远删不动。
            if self.storage.segment_mb > self.storage.max_disk_mb {
                return Err(Error::Config("storage.segment_mb must not exceed storage.max_disk_mb".into()));
            }
        }
        Ok(())
    }
}
