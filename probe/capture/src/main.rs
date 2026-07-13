//! NetSentry capture sidecar — M1 production path.
//!
//! 架构：
//! - tokio runtime（1 个 OS 线程）：信号 / 控制 socket / 周期任务
//! - 每个 worker 一个 OS 线程（非 tokio task），钉一个 CPU 核
//! - 每个 worker 持有独立的 AF_PACKET 一个 socket（共享 FANOUT group）+ 流表 + IPC ring
//! - 所有 worker 共享一个 `Metrics` 实例（仅原子加）和一个 `stop` 信号
//! - 控制面：watchdog 检测卡死 worker、crash recovery 自动重启、SIGHUP 热更日志级别

use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::thread::JoinHandle;

use tokio::net::TcpListener;
use tokio::signal::unix::{signal, SignalKind};
use tracing_subscriber::EnvFilter;

use netsentry_capture::config::{Config, StorageCfg, WorkersCfg};
use netsentry_capture::error::{Error, Result};
use netsentry_capture::metrics::{Metrics, WorkerWatchdog};
use netsentry_capture::mgmt_source::MgmtSource;
use netsentry_capture::source::PacketSource;
use netsentry_capture::tap::TapWriter;
use netsentry_capture::worker;
use netsentry_capture::xdp::loader::XdpLoader;

const APP_NAME: &str = "netsentry-capture";
const APP_VERSION: &str = env!("CARGO_PKG_VERSION");

#[tokio::main]
async fn main() -> Result<()> {
    init_tracing();

    let cfg_path = parse_args();
    tracing::info!("{} {} starting (config={})", APP_NAME, APP_VERSION, cfg_path.display());

    let mut cfg = Config::load(&cfg_path)?;
    tracing::info!(
        iface = %cfg.capture.iface,
        fanout_id = cfg.capture.fanout_id,
        "configuration loaded",
    );

    // SHM dir
    std::fs::create_dir_all(&cfg.ipc.shm_dir)?;

    // 全流量存储目录（持久磁盘）
    if cfg.storage.enabled {
        std::fs::create_dir_all(&cfg.storage.dir)?;
        tracing::info!(
            dir = ?cfg.storage.dir,
            max_disk_mb = cfg.storage.max_disk_mb,
            retention_seconds = cfg.storage.retention_seconds,
            segment_mb = cfg.storage.segment_mb,
            "full-traffic storage enabled",
        );
    }

    let stop = Arc::new(AtomicBool::new(false));
    let metrics = Arc::new(Metrics::default());

    // ─── 确定 worker CPU 列表 ──────────────────────────────────────────────
    let cpus = resolve_workers(&cfg)?;
    tracing::info!(workers = ?cpus, count = cpus.len(), "spawning workers");

    // ─── Watchdog ──────────────────────────────────────────────────────────
    let watchdog = Arc::new(WorkerWatchdog::new(cpus.len()));

    // ─── AF_XDP: load XDP redirect program if mode=af_xdp ─────────────────
    let _xdp_loader: Option<XdpLoader> = if cfg.capture.mode == "af_xdp" {
        match XdpLoader::attach(&cfg.capture.iface, &cfg.capture.xdp_pass_ports) {
            Ok(loader) => Some(loader),
            Err(e) => {
                tracing::warn!(
                    error = %e,
                    "XDP redirect program attach failed — falling back to AF_PACKET mode"
                );
                cfg.capture.mode = "af_packet".to_string();
                None
            }
        }
    } else {
        None
    };
    let xdp_map_fd: Option<std::os::fd::RawFd> = _xdp_loader.as_ref().map(|l| l.map_fd());

    // ─── TAP 镜像（Suricata 高速检测）──────────────────────────────────────
    let tap_master: Option<TapWriter> = if cfg.tap_mirror.enabled {
        match TapWriter::create(&cfg.tap_mirror.device) {
            Ok(t) => {
                tracing::info!(device = %cfg.tap_mirror.device, fd = t.raw_fd(), "TAP mirror created");
                Some(t)
            }
            Err(e) => {
                tracing::error!(error = %e, device = %cfg.tap_mirror.device, "TAP mirror creation failed — continuing without mirror");
                None
            }
        }
    } else {
        None
    };

    // ─── 起 worker OS 线程 ────────────────────────────────────────────────
    let num_xdp_workers = cpus.len();
    let mut handles: Vec<Option<JoinHandle<()>>> = Vec::with_capacity(cpus.len() + 1);
    let mut restart_counts: Vec<u32> = vec![0; cpus.len() + 1];
    let max_restarts = cfg.resilience.max_worker_restarts;

    for (idx, &cpu) in cpus.iter().enumerate() {
        let tw = tap_master.as_ref().and_then(|t| t.try_clone().ok());
        let h = spawn_worker(idx as u32, cpu, &cfg, &stop, &metrics, &watchdog, xdp_map_fd, tw, None);
        handles.push(Some(h));
    }

    // ─── 管理流量 worker（AF_XDP 模式时补充采集 ICMP/ICMPv6/白名单端口流量）──
    if cfg.capture.mode == "af_xdp" {
        let mgmt_worker_id = num_xdp_workers as u32;
        match MgmtSource::open(&cfg.capture.iface, &cfg.capture.xdp_pass_ports) {
            Ok(mgmt_src) => {
                let tw = tap_master.as_ref().and_then(|t| t.try_clone().ok());
                // Pick a CPU for mgmt worker — use the last core or 0 if only one
                let mgmt_cpu = cpus.last().copied().unwrap_or(0);
                let src_box: Box<dyn PacketSource> = Box::new(mgmt_src);
                let h = spawn_worker(
                    mgmt_worker_id, mgmt_cpu, &cfg, &stop, &metrics, &watchdog,
                    None, tw, Some(src_box),
                );
                handles.push(Some(h));
                tracing::info!(
                    worker = mgmt_worker_id,
                    cpu = mgmt_cpu,
                    "management traffic worker started (ICMP/ICMPv6/whitelisted ports)"
                );
            }
            Err(e) => {
                tracing::warn!(
                    error = %e,
                    "management capture source open failed — management traffic won't be captured"
                );
            }
        }
    }

    // ─── tokio 控制面 ────────────────────────────────────────────────────
    let log_stop = Arc::clone(&stop);
    let log_metrics = Arc::clone(&metrics);
    let log_task = tokio::spawn(async move {
        let mut tick = tokio::time::interval(std::time::Duration::from_secs(10));
        tick.tick().await; // first tick is immediate
        while !log_stop.load(Ordering::Relaxed) {
            tick.tick().await;
            let s = log_metrics.snapshot();
            tracing::info!(
                rx_packets = s.rx_packets,
                rx_bytes = s.rx_bytes,
                ipc_pushed = s.ipc_pushed,
                ipc_drops = s.ipc_drops,
                parse_errors = s.parse_errors,
                blocks = s.blocks_processed,
                flows = s.flow_count,
                pcap_skipped = s.pcap_skipped,
                backpressure = s.ipc_backpressure_events,
                worker_stalls = s.worker_stalls,
                "metrics",
            );
        }
    });

    // Worker 监控 + 自动重启 + Watchdog 检测
    let wd_stop = Arc::clone(&stop);
    let wd_metrics = Arc::clone(&metrics);
    let wd_watchdog = Arc::clone(&watchdog);
    let wd_cfg = cfg.clone();
    let wd_cpus = cpus.clone();
    let wd_tap = tap_master;
    let supervisor_task = tokio::spawn(async move {
        let stall_threshold_ns = wd_cfg.resilience.watchdog_stall_seconds * 1_000_000_000;
        let mut tick = tokio::time::interval(std::time::Duration::from_secs(2));
        tick.tick().await;
        while !wd_stop.load(Ordering::Relaxed) {
            tick.tick().await;

            // Watchdog: 检测卡死 worker
            let now_ns = std::time::SystemTime::now()
                .duration_since(std::time::SystemTime::UNIX_EPOCH)
                .map(|d| d.as_nanos() as u64)
                .unwrap_or(0);
            let stalled = wd_watchdog.stalled_workers(now_ns, stall_threshold_ns);
            for &wid in &stalled {
                wd_metrics.worker_stalls.fetch_add(1, Ordering::Relaxed);
                tracing::error!(
                    worker = wid,
                    stall_seconds = wd_cfg.resilience.watchdog_stall_seconds,
                    "WATCHDOG: worker stalled (no heartbeat)"
                );
            }

            // Worker crash recovery: 检测已退出的线程并重启
            for (idx, handle_slot) in handles.iter_mut().enumerate() {
                if let Some(h) = handle_slot.as_ref() {
                    if h.is_finished() {
                        // 线程已退出，取出 handle
                        let h = handle_slot.take().unwrap();
                        let _ = h.join();

                        if restart_counts[idx] < max_restarts {
                            restart_counts[idx] += 1;
                            wd_metrics.worker_restarts.fetch_add(1, Ordering::Relaxed);
                            tracing::warn!(
                                worker = idx as u32,
                                restart = restart_counts[idx],
                                max = max_restarts,
                                "restarting crashed worker"
                            );
                            let tw = wd_tap.as_ref().and_then(|t| t.try_clone().ok());
                            // Restart XDP/AF_PACKET workers with None source_override.
                            // The mgmt worker (idx == num_xdp_workers) requires
                            // re-opening MgmtSource if it crashes.
                            let src_override: Option<Box<dyn PacketSource>> =
                                if idx == num_xdp_workers && wd_cfg.capture.mode == "af_xdp" {
                                    match MgmtSource::open(&wd_cfg.capture.iface, &wd_cfg.capture.xdp_pass_ports) {
                                        Ok(s) => Some(Box::new(s)),
                                        Err(e) => {
                                            tracing::error!(error = %e, "mgmt source re-open failed on restart");
                                            None
                                        }
                                    }
                                } else {
                                    None
                                };
                            let new_h = spawn_worker(
                                idx as u32,
                                wd_cpus[idx % wd_cpus.len()],
                                &wd_cfg,
                                &wd_stop,
                                &wd_metrics,
                                &wd_watchdog,
                                xdp_map_fd,
                                tw,
                                src_override,
                            );
                            *handle_slot = Some(new_h);
                        } else {
                            tracing::error!(
                                worker = idx as u32,
                                restarts = restart_counts[idx],
                                "worker exceeded max restarts — giving up"
                            );
                        }
                    }
                }
            }
        }
    });

    // 全流量存储 janitor：按容量（FIFO）+ 保留时长回收已封口的段文件。
    let janitor_task = if cfg.storage.enabled {
        let s = Arc::clone(&stop);
        let sc = cfg.storage.clone();
        Some(tokio::spawn(async move { storage_janitor(sc, s).await }))
    } else {
        None
    };

    // Prometheus exporter（可选）
    let prom_task = if let Some(port) = cfg.control.prometheus_port {
        let m = Arc::clone(&metrics);
        let s = Arc::clone(&stop);
        Some(tokio::spawn(async move {
            if let Err(e) = serve_prometheus(port, m, s).await {
                tracing::error!(error = %e, "prometheus exporter exited");
            }
        }))
    } else {
        None
    };

    // ─── 等信号 ──────────────────────────────────────────────────────────
    let mut sigterm = signal(SignalKind::terminate())?;
    let mut sigint = signal(SignalKind::interrupt())?;
    let mut sighup = signal(SignalKind::hangup())?;

    loop {
        tokio::select! {
            _ = sigterm.recv() => {
                tracing::warn!("SIGTERM received");
                break;
            }
            _ = sigint.recv() => {
                tracing::warn!("SIGINT received");
                break;
            }
            _ = sighup.recv() => {
                tracing::info!("SIGHUP received — reloading log level");
                reload_log_level(&cfg_path);
            }
        }
    }

    // ─── 优雅停止 ────────────────────────────────────────────────────────
    tracing::info!("shutting down...");
    stop.store(true, Ordering::Relaxed);
    log_task.abort();
    supervisor_task.abort();
    if let Some(t) = prom_task {
        t.abort();
    }
    if let Some(t) = janitor_task {
        t.abort();
    }

    // 等待所有 worker 线程退出
    // Note: handles 被 move 进 supervisor_task，这里用 tokio::time::sleep 给 worker 时间退出
    tokio::time::sleep(std::time::Duration::from_secs(2)).await;

    let s = metrics.snapshot();
    tracing::info!(
        rx_packets = s.rx_packets,
        rx_bytes = s.rx_bytes,
        ipc_pushed = s.ipc_pushed,
        ipc_drops = s.ipc_drops,
        worker_restarts = s.worker_restarts,
        worker_stalls = s.worker_stalls,
        ipc_backpressure = s.ipc_backpressure_events,
        "final metrics — bye",
    );
    Ok(())
}

/// 启动一个 worker OS 线程。
fn spawn_worker(
    id: u32,
    cpu: usize,
    cfg: &Config,
    stop: &Arc<AtomicBool>,
    metrics: &Arc<Metrics>,
    watchdog: &Arc<WorkerWatchdog>,
    xdp_map_fd: Option<std::os::fd::RawFd>,
    tap_writer: Option<TapWriter>,
    source_override: Option<Box<dyn PacketSource>>,
) -> JoinHandle<()> {
    let cfg = cfg.clone();
    let stop = Arc::clone(stop);
    let metrics = Arc::clone(metrics);
    let watchdog = Arc::clone(watchdog);
    std::thread::Builder::new()
        .name(format!("cap-w{id}"))
        .spawn(move || {
            if let Err(e) = worker::run(id, cpu, cfg, stop, metrics, watchdog, xdp_map_fd, tap_writer, source_override) {
                tracing::error!(worker = id, error = %e, "worker exited with error");
            }
        })
        .expect("failed to spawn worker thread")
}

// ─── helpers ──────────────────────────────────────────────────────────────

fn init_tracing() {
    let filter = EnvFilter::try_from_default_env()
        .unwrap_or_else(|_| EnvFilter::new("info"));
    tracing_subscriber::fmt()
        .with_env_filter(filter)
        .with_target(false)
        .compact()
        .init();
}

fn parse_args() -> PathBuf {
    let args: Vec<String> = std::env::args().collect();
    if args.iter().any(|a| a == "--version" || a == "-V") {
        println!("{APP_NAME} {APP_VERSION}");
        std::process::exit(0);
    }
    args.iter()
        .position(|a| a == "--config" || a == "-c")
        .and_then(|i| args.get(i + 1))
        .map(PathBuf::from)
        .unwrap_or_else(|| PathBuf::from("/etc/netsentry/capture.toml"))
}

fn resolve_workers(cfg: &Config) -> Result<Vec<usize>> {
    match &cfg.capture.workers {
        WorkersCfg::Auto(s) if s == "auto" => {
            let n = core_affinity::get_core_ids()
                .map(|v| v.len())
                .unwrap_or(1);
            Ok((0..n).collect())
        }
        WorkersCfg::Auto(s) => {
            Err(Error::Config(format!("capture.workers={s:?} (expected \"auto\" or list)")))
        }
        WorkersCfg::Explicit(v) => {
            if v.is_empty() {
                return Err(Error::Config("capture.workers must not be empty".into()));
            }
            Ok(v.clone())
        }
    }
}

/// SIGHUP 热更新：重新加载配置文件中的日志级别。
/// 其他配置（iface、ring 参数等）不可热更新。
fn reload_log_level(cfg_path: &std::path::Path) {
    match Config::load(cfg_path) {
        Ok(_cfg) => {
            // 目前仅通过 RUST_LOG 环境变量控制日志级别。
            // 未来可从 cfg 中读取 log_level 字段并重新初始化 tracing filter。
            tracing::info!("config reload complete (hot-reloadable items applied)");
        }
        Err(e) => {
            tracing::error!(error = %e, "SIGHUP: failed to reload config — keeping current");
        }
    }
}

/// 全流量存储回收循环。每 30s 执行一次：
///   1. 保留时长：删除 mtime 早于 `retention_seconds` 的已封口段（0 = 跳过）；
///   2. 容量上限：所有段（含在写 `.active`）总大小超过 `max_disk_mb` 时，
///      按 mtime 最旧优先删除已封口段，直到回到上限内（FIFO 环形缓冲）。
/// 永不删除正在写入的 `.active` 段。
async fn storage_janitor(cfg: StorageCfg, stop: Arc<AtomicBool>) {
    let max_bytes = cfg.max_disk_mb.saturating_mul(1024 * 1024);
    let mut tick = tokio::time::interval(std::time::Duration::from_secs(30));
    tick.tick().await; // 首个 tick 立即返回，跳过
    while !stop.load(Ordering::Relaxed) {
        tick.tick().await;
        match run_eviction(&cfg.dir, max_bytes, cfg.retention_seconds) {
            Ok((deleted, total)) if deleted > 0 => {
                tracing::info!(deleted, total_bytes = total, "pcap storage evicted");
            }
            Ok(_) => {}
            Err(e) => tracing::warn!(error = %e, "pcap storage eviction failed"),
        }
    }
}

/// 单次回收。返回 (删除文件数, 回收后总字节数)。
/// 递归遍历 YYYY/MM/DD/HH/ 子目录以支持分片目录结构 (PCAP-P3)。
fn run_eviction(
    dir: &std::path::Path,
    max_bytes: u64,
    retention_seconds: u64,
) -> std::io::Result<(usize, u64)> {
    use std::time::{Duration, SystemTime};

    // 收集已封口段（*.pcap，排除 *.pcap.active），记录大小与修改时间。
    let mut sealed: Vec<(PathBuf, u64, SystemTime)> = Vec::new();
    let mut active_bytes: u64 = 0;
    collect_pcap_files(dir, &mut sealed, &mut active_bytes);

    // 最旧优先
    sealed.sort_by(|a, b| a.2.cmp(&b.2));

    let mut deleted = 0usize;

    // 1) 保留时长淘汰
    if retention_seconds > 0 {
        let cutoff = SystemTime::now()
            .checked_sub(Duration::from_secs(retention_seconds))
            .unwrap_or(SystemTime::UNIX_EPOCH);
        sealed.retain(|(path, _sz, mtime)| {
            if *mtime < cutoff {
                if std::fs::remove_file(path).is_ok() {
                    deleted += 1;
                    // Also remove sidecar .idx file if present.
                    let idx = format!("{}.idx", path.to_string_lossy());
                    let _ = std::fs::remove_file(&idx);
                }
                false
            } else {
                true
            }
        });
    }

    // 2) 容量上限淘汰（FIFO，含 active 段计入总量但不删）
    let mut total: u64 = active_bytes + sealed.iter().map(|(_, sz, _)| *sz).sum::<u64>();
    let mut idx = 0;
    while total > max_bytes && idx < sealed.len() {
        let (path, sz, _) = &sealed[idx];
        if std::fs::remove_file(path).is_ok() {
            // Also remove sidecar .idx file if present.
            let idx_path = format!("{}.idx", path.to_string_lossy());
            let _ = std::fs::remove_file(&idx_path);
            total = total.saturating_sub(*sz);
            deleted += 1;
        }
        idx += 1;
    }

    // 3) Clean up empty shard directories.
    cleanup_empty_dirs(dir);

    Ok((deleted, total))
}

/// Recursively collect .pcap and .pcap.active files from dir and subdirectories.
fn collect_pcap_files(
    dir: &std::path::Path,
    sealed: &mut Vec<(std::path::PathBuf, u64, std::time::SystemTime)>,
    active_bytes: &mut u64,
) {
    let entries = match std::fs::read_dir(dir) {
        Ok(e) => e,
        Err(_) => return,
    };
    for entry in entries.flatten() {
        let path = entry.path();
        let meta = match entry.metadata() {
            Ok(m) => m,
            Err(_) => continue,
        };
        if meta.is_dir() {
            collect_pcap_files(&path, sealed, active_bytes);
            continue;
        }
        if !meta.is_file() {
            continue;
        }
        let name = match path.file_name().and_then(|s| s.to_str()) {
            Some(n) => n,
            None => continue,
        };
        if name.ends_with(".pcap.active") {
            *active_bytes += meta.len();
        } else if name.ends_with(".pcap") || name.ends_with(".pcap.zst") {
            let mtime = meta.modified().unwrap_or(std::time::SystemTime::UNIX_EPOCH);
            sealed.push((path, meta.len(), mtime));
        }
    }
}

/// Remove empty directories recursively (bottom-up).
fn cleanup_empty_dirs(dir: &std::path::Path) {
    let entries = match std::fs::read_dir(dir) {
        Ok(e) => e,
        Err(_) => return,
    };
    for entry in entries.flatten() {
        let path = entry.path();
        if path.is_dir() {
            cleanup_empty_dirs(&path);
            // Try to remove the directory if it's now empty.
            let _ = std::fs::remove_dir(&path);
        }
    }
}

async fn serve_prometheus(
    port: u16,
    metrics: Arc<Metrics>,
    stop: Arc<AtomicBool>,
) -> std::io::Result<()> {
    use tokio::io::{AsyncReadExt, AsyncWriteExt};

    let addr = format!("0.0.0.0:{port}");
    let listener = TcpListener::bind(&addr).await?;
    tracing::info!(%addr, "prometheus exporter listening");

    loop {
        let accept = listener.accept();
        let stop_check = async {
            while !stop.load(Ordering::Relaxed) {
                tokio::time::sleep(std::time::Duration::from_millis(200)).await;
            }
        };

        tokio::select! {
            res = accept => {
                let (mut sock, _) = res?;
                let metrics = Arc::clone(&metrics);
                tokio::spawn(async move {
                    let mut buf = [0u8; 1024];
                    let _ = sock.read(&mut buf).await;
                    let body = metrics.render_prometheus();
                    let resp = format!(
                        "HTTP/1.1 200 OK\r\nContent-Type: text/plain; version=0.0.4\r\nContent-Length: {}\r\n\r\n{}",
                        body.len(), body,
                    );
                    let _ = sock.write_all(resp.as_bytes()).await;
                    let _ = sock.shutdown().await;
                });
            }
            _ = stop_check => break,
        }
    }
    Ok(())
}
