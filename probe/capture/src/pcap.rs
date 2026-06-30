//! 全流量存储：把完整数据包写入磁盘 PCAP 段文件。
//!
//! 每个 worker 持有一个 `PcapWriter`，独占写自己的段文件，避免热路径上的
//! 跨线程锁。文件采用标准 libpcap 格式（LINKTYPE_ETHERNET，微秒时间戳），
//! 任何工具（Wireshark/tcpdump/tshark）以及 Go agent 的 gopacket 都能读。
//!
//! 段轮转：当前段达到 `segment_bytes` 或存活超过 `segment_seconds` 即开新段。
//! 正在写的段命名为 `cap-w{id}-{epoch_ms}.pcap.active`，轮转/关闭时去掉
//! `.active` 后缀 —— 这样 janitor 与 agent 能区分"已封口"段与"在写"段。
//!
//! 五元组索引（Arkime 风格）：每个段旁挂一个 `cap-w{id}-{epoch_ms}.pcap.idx`
//! 文件，每写一个包就追加一条**定长 32 字节**记录，记录该包在 `.pcap` 中的
//! 字节偏移。这样 agent 能按五元组（flow_hash）只 seek 命中的包，而无需线性
//! 扫描整段。索引与段同生命周期：随段轮转开新文件，随段被 janitor 回收一起删。
//!
//! idx 记录布局（小端，固定 32 字节）：
//!   flow_hash : u64  五元组 FNV-1a 哈希（方向敏感，与 IPC/flow 快照一致）
//!   offset    : u64  该包 16 字节 pcap 记录头在 .pcap 文件中的绝对字节偏移
//!   ts_ns     : u64  内核时间戳（纳秒）
//!   caplen    : u32  截断后写入长度（incl_len）
//!   _pad      : u32  对齐保留

use std::fs::{File, OpenOptions};
use std::io::{BufWriter, Write};
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use chrono::{Datelike, Timelike};

use crate::index::SegmentIndex;

/// libpcap 全局头 magic（微秒精度，小端写入按本机字节序）。
const PCAP_MAGIC_MICROS: u32 = 0xa1b2_c3d4;
const PCAP_VERSION_MAJOR: u16 = 2;
const PCAP_VERSION_MINOR: u16 = 4;
const LINKTYPE_ETHERNET: u32 = 1;

/// 单 worker 的滚动 PCAP 写入器。
pub struct PcapWriter {
    dir: PathBuf,
    worker_id: u32,
    snaplen: u32,
    segment_bytes: u64,
    segment_dur: Duration,
    flush_every: Duration,
    compress_sealed: bool,
    compress_level: i32,

    inner: Option<BufWriter<File>>,
    active_path: PathBuf,
    seg_bytes: u64,
    seg_started: Instant,
    last_flush: Instant,

    // 五元组偏移索引（与当前段同生命周期）。idx 文件名固定为最终段名 + ".idx"
    // （不带 .active 后缀），写入期间即用该名字。
    idx_inner: Option<BufWriter<File>>,
    idx_path: PathBuf,

    // 多级索引：Level 1 (bloom filter) + Level 2 (IP trie)
    seg_index: SegmentIndex,
}

/// idx 记录定长字节数（小端打包）。
const IDX_RECORD_LEN: usize = 32;

impl PcapWriter {
    /// 创建写入器并打开第一个段。`segment_mb`/`segment_seconds` 控制轮转；
    /// `snaplen` 写入全局头。
    pub fn create(
        dir: &Path,
        worker_id: u32,
        snaplen: u32,
        segment_mb: u64,
        segment_seconds: u64,
        compress_sealed: bool,
        compress_level: i32,
    ) -> std::io::Result<Self> {
        std::fs::create_dir_all(dir)?;
        let mut w = PcapWriter {
            dir: dir.to_path_buf(),
            worker_id,
            snaplen,
            segment_bytes: segment_mb.saturating_mul(1024 * 1024),
            segment_dur: Duration::from_secs(segment_seconds.max(1)),
            flush_every: Duration::from_millis(500),
            compress_sealed,
            compress_level,
            inner: None,
            active_path: PathBuf::new(),
            seg_bytes: 0,
            seg_started: Instant::now(),
            last_flush: Instant::now(),
            idx_inner: None,
            idx_path: PathBuf::new(),
            seg_index: SegmentIndex::new(),
        };
        w.open_segment()?;
        Ok(w)
    }

    fn open_segment(&mut self) -> std::io::Result<()> {
        let now = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap_or_default();
        let ms = now.as_millis();

        // Sharded directory: YYYY/MM/DD/HH/ to keep readdir fast (PCAP-P3).
        let secs = now.as_secs();
        let dt = chrono::DateTime::from_timestamp(secs as i64, 0).unwrap_or_default();
        let shard = format!("{}/{:02}/{:02}/{:02}", dt.format("%Y"), dt.month(), dt.day(), dt.hour());
        let seg_dir = self.dir.join(&shard);
        std::fs::create_dir_all(&seg_dir)?;

        let name = format!("cap-w{}-{}.pcap.active", self.worker_id, ms);
        let path = seg_dir.join(name);
        let file = OpenOptions::new()
            .write(true)
            .create(true)
            .truncate(true)
            .open(&path)?;
        let mut buf = BufWriter::with_capacity(1 << 20, file);
        write_global_header(&mut buf, self.snaplen)?;
        self.inner = Some(buf);
        self.active_path = path.clone();
        self.seg_bytes = GLOBAL_HEADER_LEN as u64;
        self.seg_started = Instant::now();
        self.last_flush = Instant::now();

        // 旁挂索引文件：<最终段名>.idx（段名去掉 .active 后缀再加 .idx）。
        let idx_path = {
            let s = path.to_string_lossy();
            let base = s.strip_suffix(".active").unwrap_or(&s);
            PathBuf::from(format!("{base}.idx"))
        };
        match OpenOptions::new().write(true).create(true).truncate(true).open(&idx_path) {
            Ok(f) => {
                self.idx_inner = Some(BufWriter::with_capacity(1 << 16, f));
                self.idx_path = idx_path;
            }
            Err(_) => {
                // 索引打开失败不影响主存储；后续 write_index 静默跳过。
                self.idx_inner = None;
                self.idx_path = PathBuf::new();
            }
        }

        // 初始化多级索引（bloom filter + IP trie）的输出路径。
        self.seg_index = SegmentIndex::new();
        self.seg_index.set_paths(&path);
        Ok(())
    }

    /// 封口当前段：flush + 去掉 `.active` 后缀，让其变为可回收/可读的成品。
    fn seal_segment(&mut self) {
        if let Some(mut buf) = self.inner.take() {
            let _ = buf.flush();
        }
        if let Some(mut idx) = self.idx_inner.take() {
            let _ = idx.flush();
        }
        self.idx_path = PathBuf::new();
        // Seal multi-level indexes (bloom filter + IP trie) to disk.
        self.seg_index.seal();
        if self.active_path.as_os_str().is_empty() {
            return;
        }
        if let Some(s) = self.active_path.to_str() {
            if let Some(final_path) = s.strip_suffix(".active") {
                let _ = std::fs::rename(&self.active_path, final_path);
                // zstd compression after seal (PCAP-P5).
                if self.compress_sealed {
                    let zst_path = format!("{final_path}.zst");
                    match std::fs::File::open(final_path) {
                        Ok(input) => {
                            match std::fs::File::create(&zst_path) {
                                Ok(output) => {
                                    let encoder = zstd::stream::Encoder::new(output, self.compress_level).unwrap();
                                    let mut encoder = encoder;
                                    let _ = std::io::copy(&mut std::io::BufReader::new(input), &mut encoder);
                                    let _ = encoder.finish();
                                    // Remove the uncompressed file after successful compression.
                                    let _ = std::fs::remove_file(final_path);
                                }
                                Err(_) => {}
                            }
                        }
                        Err(_) => {}
                    }
                }
            }
        }
        self.active_path = PathBuf::new();
    }

    /// 写一个完整帧。`data` 为链路层原始字节（含以太网头），`orig_len` 为
    /// 线缆原始长度，`ts_ns` 为内核时间戳（纳秒）。失败仅返回 Err，调用方
    /// 自行决定是否计数（热路径不 panic）。
    ///
    /// 返回该包的 [`FrameLocation`]（所在段的字节偏移 + 写入长度），调用方拿到后
    /// 在确定 `flow_hash` 时再调用 [`write_index`](Self::write_index) 写索引。
    #[inline]
    pub fn write_frame(
        &mut self,
        data: &[u8],
        orig_len: u32,
        ts_ns: u64,
    ) -> std::io::Result<FrameLocation> {
        // 容量或时间到达 → 轮转
        if self.seg_bytes >= self.segment_bytes
            || self.seg_started.elapsed() >= self.segment_dur
        {
            self.seal_segment();
            self.open_segment()?;
        }
        let incl_len = data.len().min(self.snaplen as usize);
        let ts_sec = (ts_ns / 1_000_000_000) as u32;
        let ts_usec = ((ts_ns % 1_000_000_000) / 1_000) as u32;

        // 该包记录头将写在当前段的这个绝对偏移处。
        let offset = self.seg_bytes;

        if let Some(buf) = self.inner.as_mut() {
            let mut rec = [0u8; RECORD_HEADER_LEN];
            rec[0..4].copy_from_slice(&ts_sec.to_ne_bytes());
            rec[4..8].copy_from_slice(&ts_usec.to_ne_bytes());
            rec[8..12].copy_from_slice(&(incl_len as u32).to_ne_bytes());
            rec[12..16].copy_from_slice(&orig_len.to_ne_bytes());
            buf.write_all(&rec)?;
            buf.write_all(&data[..incl_len])?;
            self.seg_bytes += (RECORD_HEADER_LEN + incl_len) as u64;

            if self.last_flush.elapsed() >= self.flush_every {
                buf.flush()?;
                if let Some(idx) = self.idx_inner.as_mut() {
                    let _ = idx.flush();
                }
                self.last_flush = Instant::now();
            }
        }
        Ok(FrameLocation { offset, caplen: incl_len as u32, ts_ns })
    }

    /// 为刚写入的包追加一条索引记录。`loc` 来自上一次 [`write_frame`](Self::write_frame)
    /// 的返回值；`flow_hash` 为该包五元组哈希（解析失败/非 IP 帧可传 0）。
    /// 写失败仅静默忽略（不影响主存储与抓包热路径）。
    ///
    /// `src_ip`/`dst_ip` 为该包的源/目的 IP 地址字节（IPv4 为 4 字节，IPv6 为 16 字节）。
    /// `is_v4` 标识是否为 IPv4 地址。传入空切片则跳过 IP 索引。
    #[inline]
    pub fn write_index(&mut self, flow_hash: u64, loc: FrameLocation) {
        self.write_index_with_ip(flow_hash, loc, &[], &[], false);
    }

    /// 为刚写入的包追加索引记录，同时记录 IP 地址到多级索引。
    #[inline]
    pub fn write_index_with_ip(
        &mut self,
        flow_hash: u64,
        loc: FrameLocation,
        src_ip: &[u8],
        dst_ip: &[u8],
        is_v4: bool,
    ) {
        if let Some(idx) = self.idx_inner.as_mut() {
            let mut rec = [0u8; IDX_RECORD_LEN];
            rec[0..8].copy_from_slice(&flow_hash.to_le_bytes());
            rec[8..16].copy_from_slice(&loc.offset.to_le_bytes());
            rec[16..24].copy_from_slice(&loc.ts_ns.to_le_bytes());
            rec[24..28].copy_from_slice(&loc.caplen.to_le_bytes());
            // rec[28..32] 保留为 0
            let _ = idx.write_all(&rec);
        }
        // Record into bloom filter + IP trie (Level 1/2 indexes).
        if !src_ip.is_empty() || !dst_ip.is_empty() {
            self.seg_index.record_packet(flow_hash, src_ip, dst_ip, is_v4);
        } else {
            // Still insert flow_hash into bloom filter for non-IP frames.
            self.seg_index.record_packet(flow_hash, &[], &[], false);
        }
    }
}

/// [`PcapWriter::write_frame`] 的返回值：刚写入包在段文件中的位置信息。
#[derive(Clone, Copy)]
pub struct FrameLocation {
    /// 该包 16 字节记录头在 .pcap 文件中的绝对字节偏移。
    pub offset: u64,
    /// 截断后写入长度（incl_len）。
    pub caplen: u32,
    /// 内核时间戳（纳秒）。
    pub ts_ns: u64,
}

impl Drop for PcapWriter {
    fn drop(&mut self) {
        // 退出时封口当前段，避免悬挂的 .active 文件。
        self.seal_segment();
    }
}

const GLOBAL_HEADER_LEN: usize = 24;
const RECORD_HEADER_LEN: usize = 16;

fn write_global_header<W: Write>(w: &mut W, snaplen: u32) -> std::io::Result<()> {
    let mut h = [0u8; GLOBAL_HEADER_LEN];
    h[0..4].copy_from_slice(&PCAP_MAGIC_MICROS.to_ne_bytes());
    h[4..6].copy_from_slice(&PCAP_VERSION_MAJOR.to_ne_bytes());
    h[6..8].copy_from_slice(&PCAP_VERSION_MINOR.to_ne_bytes());
    // thiszone(i32)=0, sigfigs(u32)=0 已是 0
    h[16..20].copy_from_slice(&snaplen.to_ne_bytes());
    h[20..24].copy_from_slice(&LINKTYPE_ETHERNET.to_ne_bytes());
    w.write_all(&h)
}
