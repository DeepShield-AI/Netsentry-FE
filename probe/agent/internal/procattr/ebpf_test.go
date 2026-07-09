//go:build linux

package procattr

import (
	"os"
	"testing"
)

func TestNewEBPF(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("requires root for eBPF")
	}

	ea, err := NewEBPF()
	if err != nil {
		t.Fatalf("NewEBPF failed: %v", err)
	}
	defer ea.Close()

	// Verify the map is accessible (may be empty, that's fine).
	stats := ea.Stats()
	t.Logf("sock_pid_map entries: %d", stats)

	// Lookup a port that likely doesn't exist.
	_, found := ea.Lookup(12345)
	t.Logf("lookup port 12345: found=%v", found)
}

func TestNewProvider(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("requires root for eBPF")
	}

	provider, cleanup := NewProvider(0)
	defer cleanup()

	// Should return some provider (either eBPF or /proc fallback).
	if provider == nil {
		t.Fatal("NewProvider returned nil")
	}

	// Test basic lookup (shouldn't panic even with no data).
	_, _ = provider.Lookup(80)
	_, _ = provider.Lookup6(443)
}
