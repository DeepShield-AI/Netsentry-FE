"""
L3 Network-Layer protocol traffic generators.

Supported:
  - ICMP (echo, unreachable, redirect, timestamp, address mask)
  - ICMPv6 (echo, neighbor solicitation/advertisement, router advertisement/solicitation)
  - IPv6 (basic traffic, extension headers, fragmentation, DAD)
  - IGMP (membership query/report/leave)
  - IP fragmentation (overlapping, tiny fragments)
  - IP options (record route, source route)
  - TTL manipulation (traceroute-style)
  - DHCP (discover, request)
  - GRE tunnel
  - IPsec (AH/ESP)
  - IP-in-IP encapsulation
  - OSPF hello
  - VRRP advertisement
"""

import struct
import time
from dataclasses import dataclass, field
from typing import Optional

from scapy.all import (
    Ether,
    IP,
    IPv6,
    ICMP,
    ICMPv6EchoRequest,
    ICMPv6ND_NS,
    ICMPv6ND_NA,
    ICMPv6ND_RA,
    ICMPv6ND_RS,
    ICMPv6NDOptSrcLLAddr,
    ICMPv6NDOptPrefixInfo,
    ICMPv6NDOptMTU,
    IPv6ExtHdrFragment,
    IPv6ExtHdrRouting,
    IPv6ExtHdrHopByHop,
    IPv6ExtHdrDestOpt,
    TCP,
    UDP,
    GRE,
    Raw,
    fragment,
    get_if_hwaddr,
    get_if_addr,
    sendp,
    send,
    conf,
)


@dataclass
class L3Result:
    """Result of an L3 traffic generation run."""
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


# ─── ICMP ──────────────────────────────────────────────────────────────────

def gen_icmp_echo(iface: str, target: Optional[str] = None, count: int = 10,
                  size: int = 64) -> L3Result:
    """Generate ICMP Echo Request (ping)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    payload = b"X" * max(0, size - 28)  # IP(20) + ICMP(8) = 28 overhead
    for i in range(count):
        try:
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) /
                   IP(src=ip, dst=dst) /
                   ICMP(type=8, code=0, id=0x1234, seq=i) /
                   Raw(payload))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("ICMP-Echo", count, dur, f"dst={dst} size={size}", errors)


def gen_icmp_unreachable(iface: str, target: Optional[str] = None,
                         count: int = 5, code: int = 3) -> L3Result:
    """Generate ICMP Destination Unreachable.
    Codes: 0=net, 1=host, 3=port, 4=frag-needed, 13=admin-prohibited.
    """
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    # Embedded "original" packet header
    inner = IP(src=dst, dst=ip) / UDP(sport=12345, dport=80)
    for _ in range(count):
        try:
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) /
                   IP(src=ip, dst=dst) /
                   ICMP(type=3, code=code) /
                   inner)
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    code_names = {0: "net", 1: "host", 3: "port", 4: "frag-needed", 13: "admin"}
    return L3Result("ICMP-Unreachable", count, dur,
                    f"code={code}({code_names.get(code, '?')})", errors)


def gen_icmp_redirect(iface: str, target: Optional[str] = None,
                      redirect_to: Optional[str] = None, count: int = 5) -> L3Result:
    """Generate ICMP Redirect (type=5). Used to test redirect attack detection."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    new_gw = redirect_to or ip
    t0 = time.time()
    errors = []
    inner = IP(src=dst, dst="8.8.8.8") / UDP(sport=12345, dport=53)
    for _ in range(count):
        try:
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) /
                   IP(src=ip, dst=dst) /
                   ICMP(type=5, code=1, gw=new_gw) /
                   inner)
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("ICMP-Redirect", count, dur, f"redirect to {new_gw}", errors)


def gen_icmp_timestamp(iface: str, target: Optional[str] = None,
                       count: int = 5) -> L3Result:
    """Generate ICMP Timestamp Request (type=13)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    ts = int(time.time() * 1000) & 0xFFFFFFFF
    for i in range(count):
        try:
            payload = struct.pack("!HH", 0x1234, i) + struct.pack("!III", ts, 0, 0)
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) /
                   IP(src=ip, dst=dst) /
                   ICMP(type=13, code=0) /
                   Raw(payload))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("ICMP-Timestamp", count, dur, f"dst={dst}", errors)


# ─── ICMPv6 ───────────────────────────────────────────────────────────────

def gen_icmpv6_echo(iface: str, target: str = "::1", count: int = 10) -> L3Result:
    """Generate ICMPv6 Echo Request."""
    t0 = time.time()
    errors = []
    for i in range(count):
        try:
            pkt = IPv6(dst=target) / ICMPv6EchoRequest(id=0x5678, seq=i)
            send(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("ICMPv6-Echo", count, dur, f"dst={target}", errors)


def gen_icmpv6_ns(iface: str, target_ip: str = "fe80::1", count: int = 5) -> L3Result:
    """Generate ICMPv6 Neighbor Solicitation."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = (IPv6(dst="ff02::1:ff00:1") /
                   ICMPv6ND_NS(tgt=target_ip) /
                   ICMPv6NDOptSrcLLAddr(lladdr=mac))
            send(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("ICMPv6-NS", count, dur, f"target={target_ip}", errors)


# ─── IGMP ──────────────────────────────────────────────────────────────────

def gen_igmp_query(iface: str, count: int = 5) -> L3Result:
    """Generate IGMPv2 Membership Query (general query)."""
    mac, ip, _ = get_defaults(iface)
    t0 = time.time()
    errors = []

    # IGMPv2: type=0x11(query), max_resp=100(10s), checksum, group=0.0.0.0
    for _ in range(count):
        try:
            igmp = struct.pack("!BBH4s", 0x11, 100, 0, b"\x00\x00\x00\x00")
            # Compute checksum
            s = sum(struct.unpack("!HH", igmp))
            s = (s >> 16) + (s & 0xFFFF)
            cksum = ~s & 0xFFFF
            igmp = struct.pack("!BBH4s", 0x11, 100, cksum, b"\x00\x00\x00\x00")

            pkt = (Ether(dst="01:00:5e:00:00:01", src=mac) /
                   IP(src=ip, dst="224.0.0.1", ttl=1, proto=2) /
                   Raw(igmp))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IGMP-Query", count, dur, "general query 224.0.0.1", errors)


def gen_igmp_report(iface: str, group: str = "239.1.1.1", count: int = 5) -> L3Result:
    """Generate IGMPv2 Membership Report."""
    mac, ip, _ = get_defaults(iface)
    import socket
    group_bytes = socket.inet_aton(group)
    t0 = time.time()
    errors = []

    for _ in range(count):
        try:
            igmp = struct.pack("!BBH4s", 0x16, 0, 0, group_bytes)
            s = sum(struct.unpack("!HH", igmp))
            s = (s >> 16) + (s & 0xFFFF)
            cksum = ~s & 0xFFFF
            igmp = struct.pack("!BBH4s", 0x16, 0, cksum, group_bytes)

            # Derive multicast MAC from group IP
            g = struct.unpack("!I", group_bytes)[0]
            mc_mac = "01:00:5e:%02x:%02x:%02x" % ((g >> 16) & 0x7F, (g >> 8) & 0xFF, g & 0xFF)

            pkt = (Ether(dst=mc_mac, src=mac) /
                   IP(src=ip, dst=group, ttl=1, proto=2) /
                   Raw(igmp))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IGMP-Report", count, dur, f"group={group}", errors)


def gen_igmp_leave(iface: str, group: str = "239.1.1.1", count: int = 5) -> L3Result:
    """Generate IGMPv2 Leave Group."""
    mac, ip, _ = get_defaults(iface)
    import socket
    group_bytes = socket.inet_aton(group)
    t0 = time.time()
    errors = []

    for _ in range(count):
        try:
            igmp = struct.pack("!BBH4s", 0x17, 0, 0, group_bytes)
            s = sum(struct.unpack("!HH", igmp))
            s = (s >> 16) + (s & 0xFFFF)
            cksum = ~s & 0xFFFF
            igmp = struct.pack("!BBH4s", 0x17, 0, cksum, group_bytes)

            pkt = (Ether(dst="01:00:5e:00:00:02", src=mac) /
                   IP(src=ip, dst="224.0.0.2", ttl=1, proto=2) /
                   Raw(igmp))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IGMP-Leave", count, dur, f"group={group}", errors)


# ─── IP Fragmentation ──────────────────────────────────────────────────────

def gen_ip_fragments(iface: str, target: Optional[str] = None, count: int = 5,
                     frag_size: int = 8) -> L3Result:
    """Generate fragmented IP packets (small fragment attack simulation)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    total_sent = 0

    for _ in range(count):
        try:
            # Create a large UDP packet that will be fragmented
            big_pkt = IP(src=ip, dst=dst, flags=0) / UDP(sport=12345, dport=80) / Raw(b"A" * 1400)
            frags = fragment(big_pkt, fragsize=frag_size * 8)  # fragsize in bytes
            for f in frags:
                pkt = Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) / f
                sendp(pkt, iface=iface, verbose=0)
                total_sent += 1
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IP-Fragment", total_sent, dur,
                    f"frag_size={frag_size}B, {count} streams", errors)


def gen_ip_overlapping_fragments(iface: str, target: Optional[str] = None,
                                 count: int = 3) -> L3Result:
    """Generate overlapping IP fragments (evasion technique)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    total_sent = 0

    for _ in range(count):
        try:
            # Fragment 1: offset=0, MF=1, data[0:16]
            f1 = (IP(src=ip, dst=dst, flags="MF", frag=0, id=0xBEEF, proto=17) /
                  Raw(b"\x30\x39\x00\x50\x00\x40\x00\x00" + b"A" * 8))
            # Fragment 2: offset=1 (overlapping!), MF=0, data[8:24]
            f2 = (IP(src=ip, dst=dst, flags=0, frag=1, id=0xBEEF, proto=17) /
                  Raw(b"B" * 24))

            sendp(Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) / f1, iface=iface, verbose=0)
            sendp(Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) / f2, iface=iface, verbose=0)
            total_sent += 2
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IP-Overlap-Frag", total_sent, dur,
                    f"{count} overlapping pairs", errors)


# ─── TTL Manipulation ──────────────────────────────────────────────────────

def gen_ttl_sweep(iface: str, target: Optional[str] = None, max_ttl: int = 10) -> L3Result:
    """Generate ICMP echo with increasing TTL (traceroute-like)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or "8.8.8.8"
    t0 = time.time()
    errors = []
    for ttl in range(1, max_ttl + 1):
        try:
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) /
                   IP(src=ip, dst=dst, ttl=ttl) /
                   ICMP(type=8, id=0xAAAA, seq=ttl) /
                   Raw(b"TTL-SWEEP"))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("TTL-Sweep", max_ttl, dur, f"dst={dst} ttl=1..{max_ttl}", errors)


# ─── DHCP ──────────────────────────────────────────────────────────────────

def gen_dhcp_discover(iface: str, count: int = 5) -> L3Result:
    """Generate DHCP Discover packets."""
    mac, _, _ = get_defaults(iface)
    mac_bytes = bytes.fromhex(mac.replace(":", ""))
    t0 = time.time()
    errors = []

    for i in range(count):
        try:
            # Minimal BOOTP/DHCP Discover
            xid = struct.pack("!I", 0xDEAD0000 + i)
            bootp = (
                b"\x01"        # op: BOOTREQUEST
                b"\x01"        # htype: Ethernet
                b"\x06"        # hlen: 6
                b"\x00"        # hops
                + xid +        # xid
                b"\x00\x00"   # secs
                b"\x00\x00"   # flags
                + b"\x00" * 4  # ciaddr
                + b"\x00" * 4  # yiaddr
                + b"\x00" * 4  # siaddr
                + b"\x00" * 4  # giaddr
                + mac_bytes + b"\x00" * 10  # chaddr (16 bytes)
                + b"\x00" * 64  # sname
                + b"\x00" * 128  # file
                + b"\x63\x82\x53\x63"  # DHCP magic cookie
                + b"\x35\x01\x01"      # Option 53: DHCP Discover
                + b"\xff"              # End
            )
            pkt = (Ether(dst="ff:ff:ff:ff:ff:ff", src=mac, type=0x0800) /
                   IP(src="0.0.0.0", dst="255.255.255.255") /
                   UDP(sport=68, dport=67) /
                   Raw(bootp))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("DHCP-Discover", count, dur, f"xid=0xDEAD00xx", errors)


def gen_ip_source_route(iface: str, target: Optional[str] = None,
                        count: int = 5) -> L3Result:
    """Generate IP packets with Loose Source Route option (often blocked)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            # IP option: LSRR (type=131, len=7, pointer=4, route=ip)
            import socket
            ip_bytes = socket.inet_aton(ip)
            option = b"\x83\x07\x04" + ip_bytes
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) /
                   IP(src=ip, dst=dst, options=Raw(option)) /
                   ICMP(type=8))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IP-SourceRoute", count, dur, f"LSRR to {dst}", errors)


# ═══════════════════════════════════════════════════════════════════════════
# IPv6 Protocol Suite
# ═══════════════════════════════════════════════════════════════════════════


def gen_ipv6_traffic(iface: str, target: str = "ff02::1", count: int = 10) -> L3Result:
    """Generate basic IPv6 UDP traffic."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for i in range(count):
        try:
            pkt = (Ether(dst="33:33:00:00:00:01", src=mac, type=0x86DD) /
                   IPv6(src="fe80::1", dst=target, hlim=64) /
                   UDP(sport=54321, dport=9999) /
                   Raw(f"IPv6-TEST-{i}".encode()))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IPv6-Traffic", count, dur, f"dst={target}", errors)


def gen_ipv6_tcp(iface: str, target: str = "ff02::1", count: int = 10) -> L3Result:
    """Generate IPv6 TCP SYN packets."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for i in range(count):
        try:
            pkt = (Ether(dst="33:33:00:00:00:01", src=mac, type=0x86DD) /
                   IPv6(src="fe80::1", dst=target) /
                   TCP(sport=40000 + i, dport=80, flags="S", seq=1000 + i))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IPv6-TCP-SYN", count, dur, f"dst={target}:80", errors)


# ─── ICMPv6 Router Advertisement (SLAAC attack simulation) ─────────────────

def gen_icmpv6_ra(iface: str, prefix: str = "2001:db8:dead::",
                  count: int = 5) -> L3Result:
    """Generate ICMPv6 Router Advertisement.
    Used to test rogue RA detection — a major IPv6 security threat.
    Attacker can inject default route via fake RA."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = (Ether(dst="33:33:00:00:00:01", src=mac, type=0x86DD) /
                   IPv6(src="fe80::bad:1", dst="ff02::1", hlim=255) /
                   ICMPv6ND_RA(routerlifetime=1800, M=0, O=0) /
                   ICMPv6NDOptPrefixInfo(prefix=prefix, prefixlen=64,
                                        validlifetime=7200, preferredlifetime=3600,
                                        L=1, A=1) /
                   ICMPv6NDOptMTU(mtu=1500) /
                   ICMPv6NDOptSrcLLAddr(lladdr=mac))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("ICMPv6-RA", count, dur, f"prefix={prefix}/64 (rogue RA)", errors)


def gen_icmpv6_rs(iface: str, count: int = 5) -> L3Result:
    """Generate ICMPv6 Router Solicitation."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = (Ether(dst="33:33:00:00:00:02", src=mac, type=0x86DD) /
                   IPv6(src="fe80::1", dst="ff02::2", hlim=255) /
                   ICMPv6ND_RS() /
                   ICMPv6NDOptSrcLLAddr(lladdr=mac))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("ICMPv6-RS", count, dur, "router solicitation", errors)


def gen_icmpv6_na(iface: str, target_ip: str = "fe80::1", count: int = 5) -> L3Result:
    """Generate ICMPv6 Neighbor Advertisement (can be used for NDP spoofing)."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = (Ether(dst="33:33:00:00:00:01", src=mac, type=0x86DD) /
                   IPv6(src=target_ip, dst="ff02::1", hlim=255) /
                   ICMPv6ND_NA(tgt=target_ip, R=0, S=0, O=1) /
                   ICMPv6NDOptSrcLLAddr(lladdr=mac))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("ICMPv6-NA", count, dur, f"announce {target_ip} (NDP spoof)", errors)


def gen_ipv6_dad(iface: str, target_ip: str = "fe80::dead:beef",
                 count: int = 5) -> L3Result:
    """Generate IPv6 Duplicate Address Detection (DAD) NS from ::.
    Attacker can DoS new hosts by always responding to DAD."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    # Solicited-node multicast for target
    # Last 24 bits of target address
    sol_node = "ff02::1:ff" + target_ip.split("::")[-1][-7:] if "::" in target_ip else "ff02::1:ffef:beef"
    for _ in range(count):
        try:
            pkt = (Ether(dst="33:33:ff:ad:be:ef", src=mac, type=0x86DD) /
                   IPv6(src="::", dst=sol_node, hlim=255) /
                   ICMPv6ND_NS(tgt=target_ip))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IPv6-DAD", count, dur, f"DAD for {target_ip}", errors)


# ─── IPv6 Extension Headers ────────────────────────────────────────────────

def gen_ipv6_ext_fragment(iface: str, target: str = "ff02::1",
                          count: int = 5) -> L3Result:
    """Generate IPv6 with Fragment extension header."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for i in range(count):
        try:
            # First fragment (MF=1)
            pkt = (Ether(dst="33:33:00:00:00:01", src=mac, type=0x86DD) /
                   IPv6(src="fe80::1", dst=target) /
                   IPv6ExtHdrFragment(id=0xBEEF + i, offset=0, m=1, nh=17) /
                   Raw(b"\x30\x39\x00\x50\x00\x20\x00\x00" + b"A" * 24))
            sendp(pkt, iface=iface, verbose=0)
            # Last fragment (MF=0)
            pkt2 = (Ether(dst="33:33:00:00:00:01", src=mac, type=0x86DD) /
                    IPv6(src="fe80::1", dst=target) /
                    IPv6ExtHdrFragment(id=0xBEEF + i, offset=4, m=0, nh=17) /
                    Raw(b"B" * 24))
            sendp(pkt2, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IPv6-Fragment", count * 2, dur, f"fragmented to {target}", errors)


def gen_ipv6_ext_routing(iface: str, target: str = "ff02::1",
                         count: int = 5) -> L3Result:
    """Generate IPv6 with Routing extension header (Type 0 — deprecated, used in attacks)."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = (Ether(dst="33:33:00:00:00:01", src=mac, type=0x86DD) /
                   IPv6(src="fe80::1", dst=target) /
                   IPv6ExtHdrRouting(type=0, segleft=1, addresses=["fe80::2"]) /
                   UDP(sport=12345, dport=80) /
                   Raw(b"RH0-TEST"))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IPv6-ExtRouting", count, dur, "Type 0 routing header (deprecated)", errors)


def gen_ipv6_ext_hopbyhop(iface: str, target: str = "ff02::1",
                          count: int = 5) -> L3Result:
    """Generate IPv6 with Hop-by-Hop extension header (Router Alert)."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            # Router Alert option (type=5, len=2, value=0=MLD)
            pkt = (Ether(dst="33:33:00:00:00:01", src=mac, type=0x86DD) /
                   IPv6(src="fe80::1", dst=target, hlim=1) /
                   IPv6ExtHdrHopByHop(options=[Raw(b"\x05\x02\x00\x00")]) /
                   UDP(sport=12345, dport=80) /
                   Raw(b"HBH-TEST"))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IPv6-ExtHopByHop", count, dur, "hop-by-hop router alert", errors)


def gen_ipv6_ext_destination(iface: str, target: str = "ff02::1",
                             count: int = 5) -> L3Result:
    """Generate IPv6 with Destination Options extension header."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = (Ether(dst="33:33:00:00:00:01", src=mac, type=0x86DD) /
                   IPv6(src="fe80::1", dst=target) /
                   IPv6ExtHdrDestOpt(options=[Raw(b"\x01\x04\x00\x00\x00\x00")]) /
                   UDP(sport=12345, dport=80) /
                   Raw(b"DSTOPT-TEST"))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IPv6-ExtDest", count, dur, "destination options", errors)


def gen_ipv6_ext_chain(iface: str, target: str = "ff02::1",
                       count: int = 5) -> L3Result:
    """Generate IPv6 with chained extension headers (evasion technique)."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for _ in range(count):
        try:
            pkt = (Ether(dst="33:33:00:00:00:01", src=mac, type=0x86DD) /
                   IPv6(src="fe80::1", dst=target) /
                   IPv6ExtHdrHopByHop(options=[Raw(b"\x01\x00")]) /
                   IPv6ExtHdrDestOpt(options=[Raw(b"\x01\x04\x00\x00\x00\x00")]) /
                   IPv6ExtHdrFragment(id=0x1234, offset=0, m=0, nh=17) /
                   UDP(sport=12345, dport=80) /
                   Raw(b"EXT-CHAIN"))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IPv6-ExtChain", count, dur, "HBH+Dest+Frag chained", errors)


# ═══════════════════════════════════════════════════════════════════════════
# Tunneling & Encapsulation Protocols
# ═══════════════════════════════════════════════════════════════════════════


def gen_gre_tunnel(iface: str, target: Optional[str] = None,
                   count: int = 10) -> L3Result:
    """Generate GRE-encapsulated packets (tunnel detection)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    for i in range(count):
        try:
            # GRE wrapping an inner IP packet
            inner = IP(src="10.0.0.1", dst="10.0.0.2") / ICMP(type=8, seq=i)
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) /
                   IP(src=ip, dst=dst, proto=47) /  # proto 47 = GRE
                   GRE() / inner)
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("GRE-Tunnel", count, dur, f"outer={ip}->{dst} inner=10.0.0.1->10.0.0.2", errors)


def gen_ipip_tunnel(iface: str, target: Optional[str] = None,
                    count: int = 10) -> L3Result:
    """Generate IP-in-IP encapsulated packets (proto 4)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    for i in range(count):
        try:
            inner = IP(src="192.168.1.1", dst="192.168.1.2") / UDP(sport=5000, dport=5000) / Raw(b"IPIP")
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) /
                   IP(src=ip, dst=dst, proto=4) /  # proto 4 = IP-in-IP
                   inner)
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IP-in-IP", count, dur, f"encap {ip}->{dst}", errors)


def gen_ipsec_esp(iface: str, target: Optional[str] = None,
                  count: int = 10) -> L3Result:
    """Generate IPsec ESP packets (proto 50). Simulated — not real encrypted payload."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    for i in range(count):
        try:
            # ESP header: SPI(4) + SeqNum(4) + payload + padding + pad_len + next_hdr
            spi = struct.pack("!I", 0x12345678)
            seq = struct.pack("!I", i + 1)
            # Fake encrypted payload
            payload = b"\x00" * 48
            esp = spi + seq + payload
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) /
                   IP(src=ip, dst=dst, proto=50) /  # proto 50 = ESP
                   Raw(esp))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IPsec-ESP", count, dur, f"SPI=0x12345678 to {dst}", errors)


def gen_ipsec_ah(iface: str, target: Optional[str] = None,
                 count: int = 10) -> L3Result:
    """Generate IPsec AH packets (proto 51). Simulated authentication header."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    for i in range(count):
        try:
            # AH header: next_hdr(1) + payload_len(1) + reserved(2) + SPI(4) + SeqNum(4) + ICV(12)
            ah = struct.pack("!BBH", 4, 4, 0)  # next=IP, len=4 (32-bit words - 2)
            ah += struct.pack("!I", 0xABCD0001)  # SPI
            ah += struct.pack("!I", i + 1)  # Sequence
            ah += b"\x00" * 12  # ICV (fake)
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac) /
                   IP(src=ip, dst=dst, proto=51) /  # proto 51 = AH
                   Raw(ah + b"\x00" * 20))  # Fake inner IP
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IPsec-AH", count, dur, f"SPI=0xABCD0001 to {dst}", errors)


# ═══════════════════════════════════════════════════════════════════════════
# Routing & Redundancy Protocols
# ═══════════════════════════════════════════════════════════════════════════


def gen_ospf_hello(iface: str, count: int = 5) -> L3Result:
    """Generate OSPF Hello packets (proto 89). For routing injection detection."""
    mac, ip, _ = get_defaults(iface)
    import socket
    t0 = time.time()
    errors = []

    for _ in range(count):
        try:
            # OSPF header: ver=2, type=1(Hello), pkt_len, router_id, area_id, checksum, auth_type, auth
            router_id = socket.inet_aton(ip)
            area_id = b"\x00\x00\x00\x00"  # area 0
            # Minimal OSPF Hello
            ospf_hdr = struct.pack("!BBH", 2, 1, 44)  # ver=2, type=Hello, len=44
            ospf_hdr += router_id  # Router ID
            ospf_hdr += area_id  # Area ID
            ospf_hdr += struct.pack("!HBB", 0, 0, 0)  # checksum=0, auth_type=0, padding
            ospf_hdr += b"\x00" * 8  # auth data
            # Hello body: netmask + hello_interval + options + priority + dead_interval
            hello = struct.pack("!4sHBBI",
                                b"\xff\xff\xff\x00",  # network mask
                                10,  # hello interval
                                0x02,  # options (E bit)
                                1,  # priority
                                40)  # dead interval

            pkt = (Ether(dst="01:00:5e:00:00:05", src=mac) /
                   IP(src=ip, dst="224.0.0.5", ttl=1, proto=89) /
                   Raw(ospf_hdr + hello))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("OSPF-Hello", count, dur, f"router_id={ip} area=0", errors)


def gen_vrrp(iface: str, vrid: int = 1, priority: int = 100,
             count: int = 5) -> L3Result:
    """Generate VRRPv2 Advertisement (proto 112). For VRRP hijack detection."""
    mac, ip, _ = get_defaults(iface)
    import socket
    t0 = time.time()
    errors = []

    # VRRP virtual MAC: 00:00:5e:00:01:{vrid}
    vrrp_mac = f"00:00:5e:00:01:{vrid:02x}"
    virtual_ip = socket.inet_aton(ip)

    for _ in range(count):
        try:
            # VRRPv2: version=2, type=1(advert), vrid, priority, count_ip, auth_type, adv_int, checksum, ips
            vrrp = struct.pack("!BBBBBBH",
                               0x21,  # ver=2, type=1
                               vrid,  # VRID
                               priority,  # Priority
                               1,  # Count IP
                               0,  # Auth Type (none)
                               1,  # Advert Interval (1s)
                               0)  # Checksum (0 for now)
            vrrp += virtual_ip

            pkt = (Ether(dst="01:00:5e:00:00:12", src=vrrp_mac) /
                   IP(src=ip, dst="224.0.0.18", ttl=255, proto=112) /
                   Raw(vrrp))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("VRRP", count, dur, f"vrid={vrid} prio={priority}", errors)


# ─── IPv6 Hop Limit sweep (IPv6 traceroute) ───────────────────────────────

def gen_ipv6_hlim_sweep(iface: str, target: str = "2001:4860:4860::8888",
                        max_hlim: int = 10) -> L3Result:
    """Generate ICMPv6 echo with increasing Hop Limit (IPv6 traceroute)."""
    mac, _, _ = get_defaults(iface)
    t0 = time.time()
    errors = []
    for hlim in range(1, max_hlim + 1):
        try:
            pkt = (Ether(dst="ee:ff:ff:ff:ff:ff", src=mac, type=0x86DD) /
                   IPv6(src="fe80::1", dst=target, hlim=hlim) /
                   ICMPv6EchoRequest(id=0xBBBB, seq=hlim))
            sendp(pkt, iface=iface, verbose=0)
        except Exception as e:
            errors.append(str(e))
    dur = (time.time() - t0) * 1000
    return L3Result("IPv6-HopLimit-Sweep", max_hlim, dur, f"dst={target} hlim=1..{max_hlim}", errors)
