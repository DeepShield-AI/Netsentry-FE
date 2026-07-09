//go:build linux

package procattr

import (
	"net"
	"os"
	"testing"
	"time"
)

func TestEBPF_CapturesRealConnection(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("requires root for eBPF")
	}

	ea, err := NewEBPF()
	if err != nil {
		t.Fatalf("NewEBPF: %v", err)
	}
	defer ea.Close()

	// Start a TCP listener on a random port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	t.Logf("listening on port %d", port)

	// Accept in background.
	go func() {
		c, err := ln.Accept()
		if err == nil {
			c.Close()
		}
	}()

	// Connect to the listener (this triggers inet_sock_set_state → ESTABLISHED).
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Give the BPF program a moment to fire.
	time.Sleep(50 * time.Millisecond)

	// The client's local port should now be in the BPF map.
	clientPort := conn.LocalAddr().(*net.TCPAddr).Port
	entry, found := ea.Lookup(uint16(clientPort))
	if !found {
		t.Fatalf("eBPF did not capture client port %d", clientPort)
	}

	myPID := int32(os.Getpid())
	if entry.PID != myPID {
		t.Errorf("expected PID %d, got %d", myPID, entry.PID)
	}
	t.Logf("captured: port=%d pid=%d comm=%q", clientPort, entry.PID, entry.Name)

	// Also check the server port (bind should have caught it).
	serverEntry, found := ea.Lookup(uint16(port))
	if found {
		t.Logf("server port captured: port=%d pid=%d comm=%q", port, serverEntry.PID, serverEntry.Name)
	} else {
		t.Logf("server port %d not in map (bind hook may not have fired for Go net.Listen)", port)
	}
}

func TestEBPF_CapturesUDP(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("requires root for eBPF")
	}

	ea, err := NewEBPF()
	if err != nil {
		t.Fatalf("NewEBPF: %v", err)
	}
	defer ea.Close()

	// Send a UDP packet to trigger udp_sendmsg.
	conn, err := net.Dial("udp", "127.0.0.1:9999")
	if err != nil {
		t.Fatalf("dial udp: %v", err)
	}
	conn.Write([]byte("test"))
	time.Sleep(50 * time.Millisecond)

	localPort := conn.LocalAddr().(*net.UDPAddr).Port
	conn.Close()

	entry, found := ea.Lookup(uint16(localPort))
	if !found {
		t.Fatalf("eBPF did not capture UDP port %d", localPort)
	}
	t.Logf("UDP captured: port=%d pid=%d comm=%q", localPort, entry.PID, entry.Name)
}
