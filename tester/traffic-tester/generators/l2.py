"""
L2 Link-Layer protocol traffic generators.

Supported:
  - ARP (request, reply, gratuitous, probe)
  - RARP
  - LLDP
  - STP (BPDU)
  - 802.1Q VLAN (single tag, Q-in-Q double tag)
  - EAPOL (802.1X start)
  - Broadcast storm simulation
  - MAC flood simulation
"""

import struct
import time
from dataclasses import dataclass, field
from typing import Optional

from scapy.all import (
    ARP,
    Dot1Q,
    Ether,
    IP,
    Raw,
    UDP,
    get_if_hwaddr,
    get_if_addr,
    sendp,
    conf,
)


@dataclass
class L2Result:
    """Result of an L2 traffic generation run."""
    protocol: str
    packets_sent: int
    duration_ms: float
    details: str = ""
    errors: list = field(default_factory=list)


def get_defaults(iface: str) -> tuple[str, str, str]:
    """Return (mac, ip, gateway_ip) for an interface."""
    mac = get_if_hwaddr(iface)
    ip = get_if_addr(iface)
    gw = conf.route.route("0.0.0.0")[2]
    return mac, ip, gw


# ─── ARP ───────────────────────────────────────────────────────────────────

def gen_arp_request(iface: str, target_ip: Optional[str] = None, count: int = 10) -> L2Result:
    """Generate ARP Who-Has request (broadcast)."""
    mac, ip, gw = get_defaults(iface)
    dst_ip = target_ip or gw
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = Ether(dst="ff:ff:ff:ff:ff:ff", src=mac) / ARP(
                op=1, hwsrc=mac, psrc=ip, pdst=dst_ip
            )
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("ARP-Request", count, dur, f"who-has {dst_ip}", errors)


def gen_arp_reply(iface: str, target_ip: Optional[str] = None, count: int = 10) -> L2Result:
    """Generate ARP Is-At reply (unicast)."""
    mac, ip, gw = get_defaults(iface)
    dst_ip = target_ip or gw
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) / ARP(
                op=2, hwsrc=mac, psrc=ip, hwdst="ee:ff:ff:ff:ff:ff", pdst=dst_ip
            )
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("ARP-Reply", count, dur, f"is-at {ip}", errors)


def gen_arp_gratuitous(iface: str, count: int = 10) -> L2Result:
    """Generate Gratuitous ARP (announce own IP→MAC binding)."""
    mac, ip, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = Ether(dst="ff:ff:ff:ff:ff:ff", src=mac) / ARP(
                op=1, hwsrc=mac, psrc=ip, pdst=ip
            )
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("ARP-Gratuitous", count, dur, f"announce {ip}={mac}", errors)


def gen_arp_probe(iface: str, probe_ip: Optional[str] = None, count: int = 5) -> L2Result:
    """Generate ARP Probe (DAD - Duplicate Address Detection). src_ip=0.0.0.0."""
    mac, ip, gw = get_defaults(iface)
    target = probe_ip or ip
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = Ether(dst="ff:ff:ff:ff:ff:ff", src=mac) / ARP(
                op=1, hwsrc=mac, psrc="0.0.0.0", pdst=target
            )
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("ARP-Probe", count, dur, f"DAD for {target}", errors)


def gen_arp_spoof(iface: str, victim_ip: str, gateway_ip: Optional[str] = None,
                  count: int = 10) -> L2Result:
    """Simulate ARP spoofing (claim to be the gateway). For testing detection."""
    mac, ip, gw = get_defaults(iface)
    gw_ip = gateway_ip or gw
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            # Tell victim that gateway's IP maps to OUR mac
            pkt = Ether(dst="ff:ff:ff:ff:ff:ff", src=mac) / ARP(
                op=2, hwsrc=mac, psrc=gw_ip, pdst=victim_ip
            )
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("ARP-Spoof", count, dur, f"spoof {gw_ip} -> {mac}", errors)


# ─── LLDP ──────────────────────────────────────────────────────────────────

def gen_lldp(iface: str, count: int = 10, system_name: str = "TrafficTester") -> L2Result:
    """Generate LLDP frames (IEEE 802.1AB)."""
    mac, _, _ = get_defaults(iface)
    mac_bytes = bytes.fromhex(mac.replace(":", ""))
    t0 = time.time()
    errors = []

    # Build minimal LLDP TLVs
    # Chassis ID TLV (type=1, subtype=4=MAC)
    chassis_tlv = struct.pack("!HB", (1 << 9) | 7, 4) + mac_bytes
    # Port ID TLV (type=2, subtype=7=local)
    port_id = iface.encode()[:8]
    port_tlv = struct.pack("!HB", (2 << 9) | (1 + len(port_id)), 7) + port_id
    # TTL TLV (type=3, length=2)
    ttl_tlv = struct.pack("!HH", (3 << 9) | 2, 120)
    # System Name TLV (type=5)
    name_bytes = system_name.encode()[:32]
    name_tlv = struct.pack("!H", (5 << 9) | len(name_bytes)) + name_bytes
    # End TLV (type=0, length=0)
    end_tlv = struct.pack("!H", 0)

    lldp_payload = chassis_tlv + port_tlv + ttl_tlv + name_tlv + end_tlv

    for _ in range(count):
        try:
            pkt = Ether(dst="01:80:c2:00:00:0e", src=mac, type=0x88CC) / Raw(lldp_payload)
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("LLDP", count, dur, f"system={system_name}", errors)


# ─── STP ───────────────────────────────────────────────────────────────────

def gen_stp(iface: str, count: int = 10, root_priority: int = 32768,
            bridge_priority: int = 32768) -> L2Result:
    """Generate STP BPDU frames (IEEE 802.1D)."""
    mac, _, _ = get_defaults(iface)
    mac_bytes = bytes.fromhex(mac.replace(":", ""))
    t0 = time.time()
    errors = []

    # STP BPDU: LLC header (DSAP=0x42, SSAP=0x42, CTL=0x03) + BPDU
    llc = b"\x42\x42\x03"
    # Configuration BPDU
    bpdu = struct.pack("!HBB",
                       0x0000,  # Protocol ID
                       0x00,    # Version
                       0x00,    # Type: Config BPDU
                       )
    bpdu += b"\x00"  # Flags
    # Root ID (priority + MAC)
    bpdu += struct.pack("!H", root_priority) + mac_bytes
    # Root Path Cost
    bpdu += struct.pack("!I", 0)
    # Bridge ID
    bpdu += struct.pack("!H", bridge_priority) + mac_bytes
    # Port ID
    bpdu += struct.pack("!H", 0x8001)
    # Message Age, Max Age, Hello Time, Forward Delay (in 1/256 sec)
    bpdu += struct.pack("!HHHH", 0, 20 * 256, 2 * 256, 15 * 256)

    for _ in range(count):
        try:
            # STP multicast: 01:80:c2:00:00:00
            pkt = Ether(dst="01:80:c2:00:00:00", src=mac, type=len(llc + bpdu)) / Raw(llc + bpdu)
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("STP", count, dur, f"bridge_prio={bridge_priority}", errors)


# ─── VLAN ──────────────────────────────────────────────────────────────────

def gen_vlan_tagged(iface: str, vlan_id: int = 100, count: int = 10,
                    inner_dst: Optional[str] = None) -> L2Result:
    """Generate 802.1Q VLAN-tagged frames."""
    mac, ip, gw = get_defaults(iface)
    dst_ip = inner_dst or gw
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) /
                   Dot1Q(vlan=vlan_id) /
                   IP(src=ip, dst=dst_ip) /
                   UDP(sport=12345, dport=80) /
                   Raw(b"VLAN-TEST"))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("VLAN", count, dur, f"vid={vlan_id}", errors)


def gen_qinq(iface: str, outer_vlan: int = 100, inner_vlan: int = 200,
             count: int = 10) -> L2Result:
    """Generate Q-in-Q double-tagged frames (802.1ad)."""
    mac, ip, gw = get_defaults(iface)
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac, type=0x88A8) /
                   Dot1Q(vlan=outer_vlan, type=0x8100) /
                   Dot1Q(vlan=inner_vlan) /
                   IP(src=ip, dst=gw) /
                   UDP(sport=12345, dport=80) /
                   Raw(b"QinQ-TEST"))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("Q-in-Q", count, dur, f"outer={outer_vlan} inner={inner_vlan}", errors)


# ─── EAPOL ─────────────────────────────────────────────────────────────────

def gen_eapol_start(iface: str, count: int = 5) -> L2Result:
    """Generate EAPOL-Start frames (802.1X authentication initiation)."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []

    # EAPOL: version=2, type=1(Start), length=0
    eapol_payload = struct.pack("!BBH", 0x02, 0x01, 0)

    for _ in range(count):
        try:
            pkt = Ether(dst="01:80:c2:00:00:03", src=mac, type=0x888E) / Raw(eapol_payload)
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("EAPOL-Start", count, dur, "802.1X start", errors)


# ─── Broadcast Storm ───────────────────────────────────────────────────────

def gen_broadcast_storm(iface: str, count: int = 100, pps: int = 500) -> L2Result:
    """Generate rapid broadcast frames to simulate a broadcast storm."""
    mac, ip, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    delay = 1.0 / pps if pps > 0 else 0

    for i in range(count):
        try:
            pkt = (Ether(dst="ff:ff:ff:ff:ff:ff", src=mac, type=0x0800) /
                   IP(src=ip, dst="255.255.255.255") /
                   UDP(sport=9999, dport=9999) /
                   Raw(f"STORM-{i}".encode()))
            sendp(pkt, iface=iface, verbose=0)
            if delay > 0:
                time.sleep(delay)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("Broadcast-Storm", count, dur, f"target_pps={pps}", errors)


# ─── MAC Flood ─────────────────────────────────────────────────────────────

def gen_mac_flood(iface: str, count: int = 100) -> L2Result:
    """Generate frames with random source MACs (CAM table overflow simulation)."""
    import random
    mac, ip, gw = get_defaults(iface)
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            # Random unicast MAC (clear multicast bit)
            rand_mac = "%02x:%02x:%02x:%02x:%02x:%02x" % (
                random.randint(0, 254) & 0xFE,  # unicast
                random.randint(0, 255),
                random.randint(0, 255),
                random.randint(0, 255),
                random.randint(0, 255),
                random.randint(0, 255),
            )
            pkt = (Ether(dst="ff:ff:ff:ff:ff:ff", src=rand_mac, type=0x0800) /
                   IP(src=ip, dst=gw) /
                   UDP(sport=12345, dport=80) /
                   Raw(b"MACFLOOD"))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("MAC-Flood", count, dur, f"{count} random MACs", errors)


# ─── RARP ──────────────────────────────────────────────────────────────────

def gen_rarp(iface: str, count: int = 5) -> L2Result:
    """Generate RARP request frames (EtherType 0x8035)."""
    mac, _, _ = get_defaults(iface)
    mac_bytes = bytes.fromhex(mac.replace(":", ""))
    t0 = time.time()
    errors = []

    # RARP request: hardware=Ethernet(1), proto=IPv4(0x0800), hlen=6, plen=4, op=3(RARP-req)
    rarp_payload = struct.pack("!HHBBH", 1, 0x0800, 6, 4, 3)
    rarp_payload += mac_bytes + b"\x00\x00\x00\x00"  # sender hw + sender proto
    rarp_payload += mac_bytes + b"\x00\x00\x00\x00"  # target hw + target proto

    for _ in range(count):
        try:
            pkt = Ether(dst="ff:ff:ff:ff:ff:ff", src=mac, type=0x8035) / Raw(rarp_payload)
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L2Result("RARP", count, dur, f"request for {mac}", errors)
