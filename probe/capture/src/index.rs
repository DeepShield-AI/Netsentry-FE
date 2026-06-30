//! Multi-level per-segment indexes for fast PCAP retrieval.
//!
//! Level 1 — Bloom filter (.bf): quickly test if a flow_hash exists in a
//!   segment without scanning the .idx file. False positives are OK (just
//!   means an unnecessary .idx scan); false negatives are impossible.
//!
//! Level 2 — IP trie (.ipt): a simple binary trie on src/dst IP addresses
//!   to support CIDR range queries. Each leaf stores a bitmap of packet
//!   indices that match that IP. For memory efficiency, we use a compact
//!   prefix trie that only stores observed IPs (PATRICIA-style).
//!
//! Both indexes are built in the capture hot path (alongside .idx writes)
//! and sealed to disk when the segment is sealed.

use std::fs::{File, OpenOptions};
use std::io::{BufWriter, Write};
use std::path::PathBuf;

// ─── Level 1: Bloom Filter ───────────────────────────────────────────────

/// Bloom filter for flow_hash membership testing.
///
/// Uses 2 hash functions (k=2) with a bit array of size m.
/// For ~1M packets per segment with FPR=1%, m ≈ 9.6M bits ≈ 1.2MB.
/// We use m = 1 << 23 (8M bits = 1MB) as a good default.
const BF_BITS: usize = 1 << 23; // 8M bits = 1MB
const BF_BYTES: usize = BF_BITS / 8;
const BF_K: usize = 2; // number of hash functions

/// Magic header for .bf files.
const BF_MAGIC: u32 = 0xBF01_0001;

pub struct BloomFilter {
    bits: Vec<u8>,
}

impl BloomFilter {
    pub fn new() -> Self {
        BloomFilter {
            bits: vec![0u8; BF_BYTES],
        }
    }

    /// Insert a flow_hash into the bloom filter.
    #[inline]
    pub fn insert(&mut self, flow_hash: u64) {
        let h1 = (flow_hash % BF_BITS as u64) as usize;
        let h2 = ((flow_hash.wrapping_mul(0x9E37_79B9_7F4A_7C15)) % BF_BITS as u64) as usize;

        self.bits[h1 >> 3] |= 1 << (h1 & 7);
        self.bits[h2 >> 3] |= 1 << (h2 & 7);
    }

    /// Test if a flow_hash *might* be in the set (false positive possible).
    #[inline]
    pub fn contains(&self, flow_hash: u64) -> bool {
        let h1 = (flow_hash % BF_BITS as u64) as usize;
        let h2 = ((flow_hash.wrapping_mul(0x9E37_79B9_7F4A_7C15)) % BF_BITS as u64) as usize;

        (self.bits[h1 >> 3] & (1 << (h1 & 7))) != 0
            && (self.bits[h2 >> 3] & (1 << (h2 & 7))) != 0
    }

    /// Serialize the bloom filter to a .bf file.
    pub fn save_to(&self, path: &std::path::Path) -> std::io::Result<()> {
        let f = OpenOptions::new()
            .write(true)
            .create(true)
            .truncate(true)
            .open(path)?;
        let mut w = BufWriter::with_capacity(1 << 20, f);
        // Header: magic + version + bits + k
        w.write_all(&BF_MAGIC.to_le_bytes())?;
        w.write_all(&(BF_BITS as u32).to_le_bytes())?;
        w.write_all(&(BF_K as u32).to_le_bytes())?;
        // Bit array
        w.write_all(&self.bits)?;
        w.flush()?;
        Ok(())
    }

    /// Deserialize a bloom filter from a .bf file.
    pub fn load_from(path: &std::path::Path) -> std::io::Result<Self> {
        use std::io::Read;
        let mut f = File::open(path)?;
        let mut hdr = [0u8; 12];
        f.read_exact(&mut hdr)?;
        let magic = u32::from_le_bytes(hdr[0..4].try_into().unwrap());
        if magic != BF_MAGIC {
            return Err(std::io::Error::new(
                std::io::ErrorKind::InvalidData,
                "bad bloom filter magic",
            ));
        }
        let bits = u32::from_le_bytes(hdr[4..8].try_into().unwrap()) as usize;
        let _k = u32::from_le_bytes(hdr[8..12].try_into().unwrap());
        let mut data = vec![0u8; bits / 8];
        f.read_exact(&mut data)?;
        Ok(BloomFilter { bits: data })
    }
}

// ─── Level 2: IP Trie ────────────────────────────────────────────────────

/// Magic header for .ipt files.
const IPT_MAGIC: u32 = 0x1A07_0001;

/// A compact IP trie that records which packet indices match each IP.
/// Supports both IPv4 (32-bit) and IPv6 (128-bit) addresses.
///
/// For memory efficiency in the hot path, we use a simple approach:
/// - Collect (ip, pkt_index) pairs during capture
/// - At seal time, sort by IP and write a sorted run-list file
/// - Query loads the file and binary-searches for IP ranges
///
/// This avoids the complexity of a full PATRICIA trie in the hot path
/// while still supporting O(log n) IP range queries.
pub struct IpIndex {
    /// Collected (ip_bytes, pkt_index) pairs, unsorted during capture.
    entries: Vec<IpEntry>,
}

#[repr(C)]
#[derive(Clone, Copy)]
struct IpEntry {
    /// IP address as 16 bytes (IPv4 padded to IPv6).
    ip: [u8; 16],
    /// Is this an IPv4 address (stored in first 4 bytes)?
    is_v4: bool,
    /// Packet index in the .idx file (0-based).
    pkt_index: u32,
}

impl IpIndex {
    pub fn new() -> Self {
        IpIndex {
            entries: Vec::with_capacity(4096),
        }
    }

    /// Record an IP address for a given packet index.
    /// Called from the hot path for both src and dst IPs.
    #[inline]
    pub fn insert(&mut self, ip: &[u8], is_v4: bool, pkt_index: u32) {
        if self.entries.len() >= self.entries.capacity() {
            // Soft limit: stop inserting if we've collected too many.
            // The bloom filter + .idx scan is the fallback.
            return;
        }
        let mut ip16 = [0u8; 16];
        let n = if is_v4 { 4 } else { 16 };
        if ip.len() < n {
            return; // malformed packet — skip silently
        }
        ip16[..n].copy_from_slice(&ip[..n]);
        self.entries.push(IpEntry {
            ip: ip16,
            is_v4,
            pkt_index,
        });
    }

    /// Seal the IP index: sort entries by IP and write to disk.
    pub fn save_to(&mut self, path: &std::path::Path) -> std::io::Result<()> {
        // Sort by (is_v4, ip) so IPv4 entries come first, then IPv6.
        self.entries.sort_by(|a, b| {
            (a.is_v4, &a.ip).cmp(&(b.is_v4, &b.ip))
        });

        let f = OpenOptions::new()
            .write(true)
            .create(true)
            .truncate(true)
            .open(path)?;
        let mut w = BufWriter::with_capacity(1 << 20, f);

        // Header: magic + count
        w.write_all(&IPT_MAGIC.to_le_bytes())?;
        w.write_all(&(self.entries.len() as u32).to_le_bytes())?;

        // Entries: fixed 21 bytes each (16 ip + 1 is_v4 + 4 pkt_index)
        for e in &self.entries {
            w.write_all(&e.ip)?;
            w.write_all(&[if e.is_v4 { 1 } else { 0 }])?;
            w.write_all(&e.pkt_index.to_le_bytes())?;
        }

        w.flush()?;
        Ok(())
    }
}

// ─── Combined Segment Index ──────────────────────────────────────────────

/// Manages Level 1 (bloom filter) and Level 2 (IP trie) indexes
/// for a single PCAP segment. Attached to PcapWriter.
pub struct SegmentIndex {
    bloom: BloomFilter,
    ip_index: IpIndex,
    pkt_count: u32,
    /// Paths for the index files (derived from segment name).
    bf_path: Option<PathBuf>,
    ipt_path: Option<PathBuf>,
}

impl SegmentIndex {
    pub fn new() -> Self {
        SegmentIndex {
            bloom: BloomFilter::new(),
            ip_index: IpIndex::new(),
            pkt_count: 0,
            bf_path: None,
            ipt_path: None,
        }
    }

    /// Set the output paths based on the segment file path.
    pub fn set_paths(&mut self, seg_path: &std::path::Path) {
        let s = seg_path.to_string_lossy();
        let base = s.strip_suffix(".active").unwrap_or(&s);
        let base = base.strip_suffix(".pcap").unwrap_or(base);
        self.bf_path = Some(PathBuf::from(format!("{base}.bf")));
        self.ipt_path = Some(PathBuf::from(format!("{base}.ipt")));
    }

    /// Record a packet: insert flow_hash into bloom filter and IPs into trie.
    #[inline]
    pub fn record_packet(
        &mut self,
        flow_hash: u64,
        src_ip: &[u8],
        dst_ip: &[u8],
        is_v4: bool,
    ) {
        self.bloom.insert(flow_hash);
        let idx = self.pkt_count;
        self.ip_index.insert(src_ip, is_v4, idx);
        self.ip_index.insert(dst_ip, is_v4, idx);
        self.pkt_count += 1;
    }

    /// Seal indexes to disk. Called when the segment is sealed.
    pub fn seal(&mut self) {
        if let Some(p) = &self.bf_path {
            if let Err(e) = self.bloom.save_to(p) {
                tracing::warn!(error = %e, path = ?p, "failed to save bloom filter");
            }
        }
        if let Some(p) = &self.ipt_path {
            if let Err(e) = self.ip_index.save_to(p) {
                tracing::warn!(error = %e, path = ?p, "failed to save IP index");
            }
        }
        // Clear state for reuse if set_paths is called again.
        self.bloom = BloomFilter::new();
        self.ip_index = IpIndex::new();
        self.pkt_count = 0;
        self.bf_path = None;
        self.ipt_path = None;
    }
}
