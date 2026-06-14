package main

import "testing"

// TestFlowHashCrossLanguage anchors the Go port of the capture-side five-tuple
// hash to the exact value produced by the Rust capture
// (probe/capture/src/parser/mod.rs flow_hash_deterministic). If either side
// changes the algorithm, both must update — otherwise /pcap/session returns an
// empty pcap (no idx records match the recomputed hash).
func TestFlowHashCrossLanguage(t *testing.T) {
	src := [16]byte{1, 2, 3, 4}
	dst := [16]byte{5, 6, 7, 8}
	const want = uint64(9785857884689730630)
	got := flowHash(src, dst, 12345, 80, 6)
	if got != want {
		t.Fatalf("flowHash mismatch with Rust: got %d, want %d", got, want)
	}
}

// TestIPTo16Layout verifies IPv4 lands in the first 4 bytes (not v4-in-v6).
func TestIPTo16Layout(t *testing.T) {
	got, ok := ipTo16("1.2.3.4")
	if !ok {
		t.Fatal("ipTo16 failed to parse 1.2.3.4")
	}
	want := [16]byte{1, 2, 3, 4}
	if got != want {
		t.Fatalf("ipTo16(1.2.3.4) = %v, want %v", got, want)
	}
}
