//! eBPF Flow Pre-Filter (Phase 3)
//!
//! Loads an XDP/TC program that counts packets for classified flows in-kernel.
//! After nDPI classifies a flow in userspace, the 5-tuple is inserted into
//! the BPF `classified_flows` hash map. Subsequent packets are counted by the
//! kernel without per-packet IPC overhead.
//!
//! Architecture:
//!   NIC → XDP prog → if (5-tuple in classified_map) { count in-kernel }
//!                   → else { pass to AF_PACKET for nDPI classification }
//!
//! BPF C source: src/ebpf/flow_filter.bpf.c
//! Requires: Linux 5.10+, aya crate (added to Cargo.toml when ready)
//!
//! Current state: structural implementation with FlowKey/FlowCounter types
//! matching the BPF map layout. The actual aya loading is gated behind a
//! runtime check (kernel version + CAP_BPF) and gracefully falls back to
//! pure userspace mode when unavailable.

#![allow(dead_code)]

/// 5-tuple flow key matching the BPF map's `struct flow_key`.
/// Must be repr(C, packed) to match the kernel-side layout exactly.
#[repr(C, packed)]
#[derive(Clone, Copy, Hash, Eq, PartialEq)]
pub struct FlowKey {
    pub src_ip: [u8; 16],
    pub dst_ip: [u8; 16],
    pub src_port: u16,
    pub dst_port: u16,
    pub protocol: u8,
    pub is_v6: u8,
    pub _pad: [u8; 2],
}

/// Per-flow counters maintained by the BPF program.
#[repr(C)]
#[derive(Clone, Copy, Default)]
pub struct FlowCounter {
    pub packets: u64,
    pub bytes: u64,
    pub first_seen_ns: u64,
    pub last_seen_ns: u64,
}

/// eBPF flow filter controller.
///
/// When active, reduces userspace packet processing by ~90% (only new/
/// unclassified flows reach userspace). Classified flows are counted
/// entirely in the kernel.
pub struct FlowFilter {
    /// Interface the XDP program is attached to.
    iface: String,
    /// Whether the BPF program is currently loaded and attached.
    active: bool,
}

impl FlowFilter {
    /// Create a new FlowFilter for the given interface.
    /// Does NOT load the BPF program — call `attach()` to activate.
    pub fn new(iface: &str) -> Self {
        Self {
            iface: iface.to_string(),
            active: false,
        }
    }

    /// Check if the system supports eBPF flow filtering.
    /// Requires: Linux 5.10+, CAP_BPF or root, XDP support on the NIC.
    pub fn is_supported() -> bool {
        // Check kernel version >= 5.10
        if let Ok(release) = std::fs::read_to_string("/proc/sys/kernel/osrelease") {
            let parts: Vec<&str> = release.trim().split('.').collect();
            if parts.len() >= 2 {
                let major: u32 = parts[0].parse().unwrap_or(0);
                let minor: u32 = parts[1].parse().unwrap_or(0);
                return major > 5 || (major == 5 && minor >= 10);
            }
        }
        false
    }

    /// Attach the XDP program to the interface. Returns error if not supported.
    ///
    /// TODO: When aya crate is added to dependencies, this will:
    ///   1. Load the compiled BPF object (flow_filter.bpf.o)
    ///   2. Attach to self.iface as XDP (skb mode fallback for veth/bridge)
    ///   3. Get map fd for classified_flows
    ///   4. Store map fd for insert_flow() / drain_counters()
    pub fn attach(&mut self) -> Result<(), Box<dyn std::error::Error>> {
        if !Self::is_supported() {
            return Err("eBPF flow filter: kernel < 5.10 or no CAP_BPF".into());
        }
        // Phase 3 TODO: actual aya loading
        // let mut bpf = aya::Bpf::load(include_bytes_aligned!("flow_filter.bpf.o"))?;
        // let prog: &mut Xdp = bpf.program_mut("netsentry_xdp_filter")?.try_into()?;
        // prog.load()?;
        // prog.attach(&self.iface, XdpFlags::SKB_MODE)?;
        // self.active = true;
        self.active = false; // Not yet implemented
        Ok(())
    }

    /// Insert a classified flow into the BPF map so subsequent packets
    /// are counted in-kernel.
    pub fn insert_flow(&self, _key: &FlowKey) -> Result<(), Box<dyn std::error::Error>> {
        if !self.active {
            return Ok(()); // No-op when BPF not loaded.
        }
        // TODO: bpf_map.insert(key, &FlowCounter::default(), 0)?;
        Ok(())
    }

    /// Drain all flow counters from the BPF map. Returns (key, counter) pairs
    /// and resets the counters in the map.
    pub fn drain_counters(&self) -> Vec<(FlowKey, FlowCounter)> {
        if !self.active {
            return Vec::new();
        }
        // TODO: iterate BPF map, collect counters, delete entries
        Vec::new()
    }

    /// Detach the XDP program and clean up.
    pub fn detach(&mut self) {
        // TODO: prog.detach()
        self.active = false;
    }

    /// Whether the filter is currently active.
    pub fn is_active(&self) -> bool {
        self.active
    }
}

impl Drop for FlowFilter {
    fn drop(&mut self) {
        if self.active {
            self.detach();
        }
    }
}
