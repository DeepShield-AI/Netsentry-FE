//! SiteGuard capture sidecar — M1 production path.
//!
//! 架构：
//! - tokio runtime（1 个 OS 线程）：信号 / 控制 socket / 周期任务
//! - 每个 worker 一个 OS 线程（非 tokio task），钉一个 CPU 核
//! - 每个 worker 持有独立的 AF_PACKET 一个 socket（共享 FANOUT group）+ 流表 + IPC ring
//! - 所有 worker 共享一个 `Metrics` 实例（仅原子加）和一个 `stop` 信号

use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;

use tokio::net::TcpListener;
use tokio::signal::unix::{signal, SignalKind};
use tracing_subscriber::EnvFilter;

use siteguard_capture::config::{Config, StorageCfg, WorkersCfg};
use siteguard_capture::error::{Error, Result};
use siteguard_capture::metrics::Metrics;
use siteguard_capture::worker;

const APP_NAME: &str = "siteguard-capture";
const APP_VERSION: &str = env!("CARGO_PKG_VERSION");

#[tokio::main]
async fn main() -> Result<()> {
    init_tracing();

    let cfg_path = parse_args();
    tracing::info!("{} {} starting (config={})", APP_NAME, APP_VERSION, cfg_path.display());

    let cfg = Config::load(&cfg_path)?;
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

    // ─── 起 worker OS 线程 ────────────────────────────────────────────────
    let mut handles = Vec::with_capacity(cpus.len());
    for (idx, &cpu) in cpus.iter().enumerate() {
        let cfg = cfg.clone();
        let stop = Arc::clone(&stop);
        let metrics = Arc::clone(&metrics);
        let id = idx as u32;
        let h = std::thread::Builder::new()
            .name(format!("cap-w{id}"))
            .spawn(move || {
                if let Err(e) = worker::run(id, cpu, cfg, stop, metrics) {
                    tracing::error!(worker = id, error = %e, "worker exited with error");
                }
            })?;
        handles.push(h);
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
                "metrics",
            );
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
    tokio::select! {
        _ = sigterm.recv() => tracing::warn!("SIGTERM received"),
        _ = sigint.recv() => tracing::warn!("SIGINT received"),
    }

    // ─── 优雅停止 ────────────────────────────────────────────────────────
    tracing::info!("shutting down...");
    stop.store(true, Ordering::Relaxed);
    log_task.abort();
    if let Some(t) = prom_task {
        t.abort();
    }
    if let Some(t) = janitor_task {
        t.abort();
    }
    for h in handles {
        let _ = h.join();
    }

    let s = metrics.snapshot();
    tracing::info!(
        rx_packets = s.rx_packets,
        rx_bytes = s.rx_bytes,
        ipc_pushed = s.ipc_pushed,
        ipc_drops = s.ipc_drops,
        "final metrics — bye",
    );
    Ok(())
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
        .unwrap_or_else(|| PathBuf::from("/etc/siteguard/capture.toml"))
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
fn run_eviction(
    dir: &std::path::Path,
    max_bytes: u64,
    retention_seconds: u64,
) -> std::io::Result<(usize, u64)> {
    use std::time::{Duration, SystemTime};

    // 收集已封口段（*.pcap，排除 *.pcap.active），记录大小与修改时间。
    let mut sealed: Vec<(PathBuf, u64, SystemTime)> = Vec::new();
    let mut active_bytes: u64 = 0;
    for entry in std::fs::read_dir(dir)? {
        let entry = entry?;
        let path = entry.path();
        let name = match path.file_name().and_then(|s| s.to_str()) {
            Some(n) => n,
            None => continue,
        };
        let meta = match entry.metadata() {
            Ok(m) if m.is_file() => m,
            _ => continue,
        };
        if name.ends_with(".pcap.active") {
            active_bytes += meta.len();
        } else if name.ends_with(".pcap") {
            let mtime = meta.modified().unwrap_or(SystemTime::UNIX_EPOCH);
            sealed.push((path, meta.len(), mtime));
        }
    }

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
                }
                false // 已删除，移出列表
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
            total = total.saturating_sub(*sz);
            deleted += 1;
        }
        idx += 1;
    }

    Ok((deleted, total))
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
