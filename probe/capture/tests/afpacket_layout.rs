//! Regression test for the AF_PACKET v3 block descriptor layout.
//!
//! Bug history (2026-06): the `TpacketBdHeader` struct was missing the
//! `version` and `offset_to_priv` fields that precede `block_status` in the
//! kernel `struct tpacket_block_desc`. As a result, atomic reads of "status"
//! were actually reading the `version` field (constant value 2), making the
//! `& TP_STATUS_USER (=1)` test always false. Capture worker spun on poll()
//! at 100k/s, processing zero packets, while the kernel logged drops.
//!
//! This test locks down the offset so the bug cannot silently return.

use netsentry_capture::afpacket::{BLOCK_STATUS_OFFSET, _runtime_block_status_offset};

#[test]
fn block_status_offset_const_matches_runtime() {
    assert_eq!(
        BLOCK_STATUS_OFFSET,
        _runtime_block_status_offset(),
        "TpacketBdHeader layout changed — atomic block_status reads will read wrong field"
    );
}

#[test]
fn block_status_offset_matches_kernel_abi() {
    // struct tpacket_block_desc {
    //     u32 version;          // offset 0
    //     u32 offset_to_priv;   // offset 4
    //     struct tpacket_hdr_v1 {
    //         u32 block_status; // offset 8  ← us
    //         ...
    //     };
    // };
    assert_eq!(BLOCK_STATUS_OFFSET, 8);
}
