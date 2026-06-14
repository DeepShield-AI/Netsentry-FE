package main

// media.go — link-layer MEDIA classification.
//
// The physical medium a frame travelled over (Ethernet / Wi-Fi / Cellular /
// Loopback) is NOT recoverable from the captured bytes themselves:
//   - In managed mode the kernel hands Wi-Fi traffic to AF_PACKET already
//     translated into Ethernet frames, so it is byte-identical to wired.
//   - Cellular (4G/5G/6G) modems present only raw IP packets via a wwan*/
//     rmnet* interface — there is no L2 frame on the host at all, and the
//     radio access technology is only knowable from the modem control plane.
//
// Therefore media is a property of the CAPTURE INTERFACE, derived once at
// startup from /sys/class/net/<iface>. It is then stamped onto every frame.

import (
	"os"
	"strconv"
	"strings"
)

// Canonical media labels stamped onto Flow.Media and stored in l2_frames.
const (
	MediaEthernet = "ethernet"
	MediaWiFi     = "wifi"
	MediaCellular = "cellular"
	MediaLoopback = "loopback"
	MediaOther    = "other"
	MediaUnknown  = "unknown"
)

// Linux ARPHRD_* hardware types we care about (see <linux/if_arp.h>).
const (
	arphrdEther          = 1
	arphrdLoopback       = 772
	arphrdPPP            = 512
	arphrdRawIP          = 519   // cellular rmnet (raw IP) on newer kernels
	arphrdNone           = 65534 // tun / cellular (no link layer)
	arphrd80211          = 801
	arphrd80211Prism     = 802
	arphrd80211Radiotap  = 803
)

// classifyMedia maps a capture interface name to one of the Media* labels by
// inspecting /sys/class/net/<iface>. It never errors — unknown interfaces or
// unreadable sysfs fall back to MediaUnknown / heuristics on the name.
func classifyMedia(iface string) string {
	iface = strings.TrimSpace(iface)
	if iface == "" {
		return MediaUnknown
	}
	base := "/sys/class/net/" + iface

	// Wi-Fi: a wireless device exposes a `wireless/` dir or a `phy80211`
	// symlink — even in managed mode where frames look like Ethernet.
	if isDir(base+"/wireless") || pathExists(base+"/phy80211") {
		return MediaWiFi
	}

	// Cellular by interface naming convention (wwan0, rmnet_data0, ...).
	if isCellularName(iface) {
		return MediaCellular
	}

	switch readSysInt(base + "/type") {
	case arphrdLoopback:
		return MediaLoopback
	case arphrd80211, arphrd80211Prism, arphrd80211Radiotap:
		return MediaWiFi
	case arphrdPPP, arphrdRawIP, arphrdNone:
		return MediaCellular
	case arphrdEther:
		return MediaEthernet
	default:
		return MediaOther
	}
}

// isCellularName matches common mobile-broadband interface name prefixes.
func isCellularName(iface string) bool {
	for _, p := range []string{"wwan", "wwp", "rmnet", "qmimux", "ppp", "cdc-wdm", "mhi", "uwbr"} {
		if strings.HasPrefix(iface, p) {
			return true
		}
	}
	return false
}

func pathExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// readSysInt reads a single integer from a sysfs file; -1 on any error.
func readSysInt(p string) int {
	b, err := os.ReadFile(p)
	if err != nil {
		return -1
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return -1
	}
	return n
}
