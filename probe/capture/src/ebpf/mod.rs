//! eBPF 程序加载与控制
//!
//! 路线图（M2）：
//! - 用 `aya` crate 加载内核态 BPF 程序：
//!   - XDP redirect 把包送进 AF_XDP socket（按队列 RSS）
//!   - BPF map 共享：blacklist_ips, sample_rate
//! - 用户态读 map 推送给 Go agent
//!
//! 参考：
//! - https://aya-rs.dev/
//! - https://github.com/aya-rs/aya
//!
//! BPF C 源码会放在 `bpf/` 子目录（仿 aya-template）：
//!   bpf/redirect.bpf.c

#![allow(dead_code)]

/// 占位：M2 阶段实现 BPF 程序加载器。
pub struct BpfLoader;

impl BpfLoader {
    pub fn load_redirect_program(_iface: &str) -> Result<(), Box<dyn std::error::Error>> {
        unimplemented!("BPF redirect program loader - M2")
    }
}
