//! Config TOML parsing & validation tests.

use std::io::Write;
use std::path::PathBuf;

use siteguard_capture::config::{Config, WorkersCfg};

const VALID_CFG: &str = r#"
[capture]
iface = "eth0"
fanout_id = 0xC0DE
block_size = 1048576
block_count = 64
frame_size = 2048
block_timeout_ms = 10
snaplen = 1500
workers = "auto"

[flow_table]
size_per_core = 65536
expire_seconds = 60
snapshot_interval_ms = 1000

[ipc]
shm_dir = "/dev/shm/siteguard"
ring_capacity = 4096
ring_slot_size = 2048

[sample]
strategy = "first_n_per_flow"
first_n = 16
periodic_every = 1000

[control]
listen = "/var/run/siteguard/cap.sock"
prometheus_port = 9201
"#;

fn write_cfg(name: &str, body: &str) -> PathBuf {
    let mut p = std::env::temp_dir();
    p.push(format!("sg-cfg-test-{}-{}.toml", name, std::process::id()));
    let _ = std::fs::remove_file(&p);
    let mut f = std::fs::File::create(&p).unwrap();
    f.write_all(body.as_bytes()).unwrap();
    p
}

fn replace(s: &str, from: &str, to: &str) -> String {
    assert!(s.contains(from), "test sentinel `{}` not in cfg", from);
    s.replace(from, to)
}

// ─── Tests ──────────────────────────────────────────────────────────────

#[test]
fn loads_valid_config() {
    let path = write_cfg("valid", VALID_CFG);
    let cfg = Config::load(&path).expect("valid config must load");
    assert_eq!(cfg.capture.iface, "eth0");
    assert_eq!(cfg.capture.fanout_id, 0xC0DE);
    assert_eq!(cfg.capture.block_size, 1048576);
    assert_eq!(cfg.capture.snaplen, 1500);
    assert!(matches!(cfg.capture.workers, WorkersCfg::Auto(ref s) if s == "auto"));
    assert_eq!(cfg.ipc.ring_capacity, 4096);
    assert_eq!(cfg.control.prometheus_port, Some(9201));
    let _ = std::fs::remove_file(&path);
}

#[test]
fn workers_explicit_list_parses() {
    let body = replace(VALID_CFG, "workers = \"auto\"", "workers = [0, 1, 2, 3]");
    let path = write_cfg("explicit", &body);
    let cfg = Config::load(&path).unwrap();
    match cfg.capture.workers {
        WorkersCfg::Explicit(ref v) => assert_eq!(v, &vec![0, 1, 2, 3]),
        _ => panic!("expected Explicit, got {:?}", cfg.capture.workers),
    }
    let _ = std::fs::remove_file(&path);
}

#[test]
fn rejects_non_power_of_two_ring_capacity() {
    let body = replace(VALID_CFG, "ring_capacity = 4096", "ring_capacity = 4000");
    let path = write_cfg("non-pow2", &body);
    let err = Config::load(&path).unwrap_err().to_string();
    assert!(err.contains("ring_capacity"), "{err}");
    let _ = std::fs::remove_file(&path);
}

#[test]
fn rejects_unaligned_block_size() {
    let body = replace(VALID_CFG, "block_size = 1048576", "block_size = 1048575");
    let path = write_cfg("unaligned", &body);
    let err = Config::load(&path).unwrap_err().to_string();
    assert!(err.contains("page-aligned"), "{err}");
    let _ = std::fs::remove_file(&path);
}

#[test]
fn rejects_block_not_multiple_of_frame() {
    // block_size=1048576, set frame_size=3000 → 1048576 % 3000 != 0
    let body = replace(VALID_CFG, "frame_size = 2048", "frame_size = 3000");
    let path = write_cfg("nomultiple", &body);
    let err = Config::load(&path).unwrap_err().to_string();
    assert!(err.contains("multiple of frame_size"), "{err}");
    let _ = std::fs::remove_file(&path);
}

#[test]
fn rejects_unknown_sample_strategy() {
    let body = replace(
        VALID_CFG,
        "strategy = \"first_n_per_flow\"",
        "strategy = \"magic\"",
    );
    let path = write_cfg("badstrat", &body);
    let err = Config::load(&path).unwrap_err().to_string();
    assert!(err.contains("strategy"), "{err}");
    let _ = std::fs::remove_file(&path);
}

#[test]
fn missing_file_returns_io_error() {
    let p = PathBuf::from("/nonexistent/does-not-exist.toml");
    assert!(Config::load(&p).is_err());
}
