package vpndetect

import (
	"testing"
	"time"
)

func TestNdpiDetection(t *testing.T) {
	d := New(Config{MaxDetections: 100, EnableBehavioral: true})

	// OpenVPN via nDPI
	det := d.Analyze(&FlowInput{
		Timestamp:   time.Now(),
		FlowHash:    1001,
		SrcIP:       "192.168.1.10",
		DstIP:       "1.2.3.4",
		SrcPort:     54321,
		DstPort:     1194,
		L4Protocol:  "UDP",
		AppProto:    "OPENVPN",
		PacketCount: 50,
		BytesCount:  10000,
		DurationMs:  5000,
	})
	if det == nil {
		t.Fatal("expected detection for OpenVPN")
	}
	if det.ProtoName != "OpenVPN" {
		t.Errorf("expected ProtoName=OpenVPN, got %s", det.ProtoName)
	}
	if det.Type != TypeVPN {
		t.Errorf("expected type=vpn, got %s", det.Type)
	}
	if det.Confidence != ConfHigh {
		t.Errorf("expected confidence=high, got %s", det.Confidence)
	}
}

func TestPortDetection(t *testing.T) {
	d := New(Config{MaxDetections: 100, EnableBehavioral: false})

	det := d.Analyze(&FlowInput{
		Timestamp:   time.Now(),
		FlowHash:    2001,
		SrcIP:       "10.0.0.5",
		DstIP:       "5.6.7.8",
		SrcPort:     12345,
		DstPort:     51820,
		L4Protocol:  "UDP",
		PacketCount: 20,
		BytesCount:  5000,
		DurationMs:  3000,
	})
	if det == nil {
		t.Fatal("expected detection for WireGuard port")
	}
	if det.ProtoName != "WireGuard" {
		t.Errorf("expected ProtoName=WireGuard, got %s", det.ProtoName)
	}
}

func TestHostDetection(t *testing.T) {
	d := New(Config{MaxDetections: 100, EnableBehavioral: false})

	det := d.Analyze(&FlowInput{
		Timestamp:   time.Now(),
		FlowHash:    3001,
		SrcIP:       "192.168.1.10",
		DstIP:       "100.0.0.1",
		SrcPort:     443,
		DstPort:     443,
		L4Protocol:  "TCP",
		MasterProto: "TLS",
		Host:        "api.nordvpn.com",
		PacketCount: 30,
		BytesCount:  8000,
		DurationMs:  2000,
	})
	if det == nil {
		t.Fatal("expected detection for NordVPN host")
	}
	if det.ProtoName != "NordVPN" {
		t.Errorf("expected ProtoName=NordVPN, got %s", det.ProtoName)
	}
}

func TestTorDetection(t *testing.T) {
	d := New(Config{MaxDetections: 100, EnableBehavioral: false})

	det := d.Analyze(&FlowInput{
		Timestamp:   time.Now(),
		FlowHash:    4001,
		SrcIP:       "192.168.1.10",
		DstIP:       "9.8.7.6",
		SrcPort:     55555,
		DstPort:     9001,
		L4Protocol:  "TCP",
		AppProto:    "TOR",
		PacketCount: 100,
		BytesCount:  50000,
		DurationMs:  10000,
	})
	if det == nil {
		t.Fatal("expected detection for Tor")
	}
	if det.Type != TypeAnon {
		t.Errorf("expected type=anon, got %s", det.Type)
	}
	if det.Confidence != ConfHigh {
		t.Errorf("expected confidence=high, got %s", det.Confidence)
	}
}

func TestBehavioralDetection(t *testing.T) {
	d := New(Config{MaxDetections: 100, EnableBehavioral: true})

	// WireGuard-like: long-lived UDP, small packets, steady rate
	det := d.Analyze(&FlowInput{
		Timestamp:   time.Now(),
		FlowHash:    5001,
		SrcIP:       "192.168.1.10",
		DstIP:       "3.4.5.6",
		SrcPort:     45000,
		DstPort:     41641,
		L4Protocol:  "UDP",
		PacketCount: 100,
		BytesCount:  12000,   // avg 120 bytes/pkt
		DurationMs:  60000,   // 60s, pps = 1.67
	})
	if det == nil {
		t.Fatal("expected behavioral detection for UDP keepalive tunnel")
	}
	if det.Confidence == ConfHigh {
		t.Error("behavioral-only should not be high confidence")
	}
}

func TestNoDetection(t *testing.T) {
	d := New(Config{MaxDetections: 100, EnableBehavioral: true})

	// Normal HTTPS traffic → no detection
	det := d.Analyze(&FlowInput{
		Timestamp:   time.Now(),
		FlowHash:    6001,
		SrcIP:       "192.168.1.10",
		DstIP:       "142.250.80.46",
		SrcPort:     54000,
		DstPort:     443,
		L4Protocol:  "TCP",
		MasterProto: "TLS",
		AppProto:    "GOOGLE",
		Host:        "www.google.com",
		PacketCount: 25,
		BytesCount:  15000,
		DurationMs:  2000,
	})
	if det != nil {
		t.Errorf("expected no detection for normal HTTPS, got %+v", det)
	}
}

func TestDedup(t *testing.T) {
	d := New(Config{MaxDetections: 100, EnableBehavioral: false})

	f := &FlowInput{
		Timestamp:   time.Now(),
		FlowHash:    7001,
		SrcIP:       "10.0.0.1",
		DstIP:       "2.2.2.2",
		SrcPort:     12345,
		DstPort:     1194,
		L4Protocol:  "UDP",
		AppProto:    "OPENVPN",
		PacketCount: 50,
		BytesCount:  10000,
		DurationMs:  5000,
	}

	det1 := d.Analyze(f)
	if det1 == nil {
		t.Fatal("first detection should succeed")
	}

	det2 := d.Analyze(f)
	if det2 != nil {
		t.Error("second detection should be deduped")
	}
}

func TestRecent(t *testing.T) {
	d := New(Config{MaxDetections: 5, EnableBehavioral: false})

	for i := uint64(0); i < 8; i++ {
		d.Analyze(&FlowInput{
			Timestamp:   time.Now(),
			FlowHash:    10000 + i,
			SrcIP:       "10.0.0.1",
			DstIP:       "1.1.1.1",
			SrcPort:     uint16(40000 + i),
			DstPort:     1194,
			L4Protocol:  "UDP",
			AppProto:    "OPENVPN",
			PacketCount: 20,
			BytesCount:  5000,
			DurationMs:  3000,
		})
	}

	recent := d.Recent(10) // ask for 10, should get 5 (ring cap)
	if len(recent) != 5 {
		t.Errorf("expected 5 recent, got %d", len(recent))
	}
}
