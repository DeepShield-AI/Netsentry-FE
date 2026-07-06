"""
L7 Application-Layer protocol traffic generators.

Supported:
  - TLS ClientHello (triggers JA3/JA4 fingerprinting + JA3 threat intel)
  - TLS ClientHello with known-bad JA3 (triggers JA3 threat alert)
  - HTTP/2 connection preface + SETTINGS frame
  - QUIC Initial packet (long header, version 1)
  - DNS query (UDP, triggers causal chain DNS→TCP)
  - HTTP GET/POST requests (triggers HTTP parsing + correlator)
"""

import os
import struct
import time
import hashlib
from dataclasses import dataclass, field
from typing import Optional

from scapy.all import (
    Ether, IP, IPv6, TCP, UDP, DNS, DNSQR, Raw,
    get_if_hwaddr, get_if_addr, conf, sendp,
)


@dataclass
class L7Result:
    """Result of an L7 traffic generation run."""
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


# ─── TLS ClientHello ──────────────────────────────────────────────────────

def _build_tls_client_hello(
    sni: str = "example.com",
    cipher_suites: list[int] | None = None,
    extensions_extra: bytes = b"",
) -> bytes:
    """Build a raw TLS 1.2 ClientHello handshake record."""
    if cipher_suites is None:
        # Default cipher suites (common browser set)
        cipher_suites = [
            0xc02c, 0xc02b, 0xc030, 0xc02f,  # ECDHE-ECDSA/RSA-AES-GCM
            0x009e, 0x009c, 0x00ff,            # DHE-RSA-AES, RENEGOTIATION_INFO
        ]

    # ClientHello body
    client_version = struct.pack("!H", 0x0303)  # TLS 1.2
    client_random = os.urandom(32)
    session_id = b"\x00"  # no session ID
    ciphers = struct.pack("!H", len(cipher_suites) * 2)
    for c in cipher_suites:
        ciphers += struct.pack("!H", c)
    compression = b"\x01\x00"  # null compression

    # Extensions: SNI
    sni_bytes = sni.encode()
    sni_ext = struct.pack("!HH", 0x0000, len(sni_bytes) + 5)  # type=SNI, length
    sni_ext += struct.pack("!H", len(sni_bytes) + 3)  # server_name_list length
    sni_ext += struct.pack("!BH", 0, len(sni_bytes))  # host_name type + length
    sni_ext += sni_bytes

    # Extension: supported_groups (elliptic_curves)
    curves = [0x0017, 0x0018, 0x0019]  # x25519, secp256r1, secp384r1
    curves_ext = struct.pack("!HH", 0x000a, len(curves) * 2 + 2)
    curves_ext += struct.pack("!H", len(curves) * 2)
    for c in curves:
        curves_ext += struct.pack("!H", c)

    # Extension: ec_point_formats
    ecpf_ext = struct.pack("!HH", 0x000b, 2)
    ecpf_ext += struct.pack("!BB", 1, 0)  # uncompressed

    extensions = sni_ext + curves_ext + ecpf_ext + extensions_extra
    ext_total = struct.pack("!H", len(extensions))

    ch_body = client_version + client_random + session_id + ciphers + compression + ext_total + extensions
    # Handshake header: type=ClientHello(1), length
    hs = struct.pack("!B", 1) + struct.pack("!I", len(ch_body))[1:] + ch_body
    # TLS record: ContentType=Handshake(22), version=TLS1.0(0x0301), length
    record = struct.pack("!BHH", 22, 0x0301, len(hs)) + hs
    return record


def gen_tls_client_hello(
    iface: str,
    target: Optional[str] = None,
    count: int = 10,
    sni: str = "example.com",
    dst_port: int = 443,
) -> L7Result:
    """Generate TLS ClientHello packets (triggers JA3/JA4 fingerprinting)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    ch = _build_tls_client_hello(sni=sni)

    for i in range(count):
        try:
            pkt = (
                Ether(src=mac) /
                IP(src=ip, dst=dst) /
                TCP(sport=40000 + i, dport=dst_port, flags="PA", seq=1000) /
                Raw(load=ch)
            )
            sendp(pkt, iface=iface, verbose=False)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return L7Result("TLS-ClientHello", count, ms,
                    f"SNI={sni} dst_port={dst_port}", errors)


def gen_tls_malicious_ja3(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> L7Result:
    """Generate TLS ClientHello matching known-bad JA3 hashes.

    Uses the SoftEther VPN cipher suite set to trigger the JA3 threat alert.
    JA3 hash: 6734f37431670b3ab4292b8f60f29984
    """
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []

    # SoftEther VPN cipher suites (produces the known-bad JA3 hash)
    softether_ciphers = [
        0xc014, 0xc00a, 0xc022, 0xc021, 0x0039, 0x0038, 0x0088, 0x0087,
        0xc00f, 0xc005, 0x0035, 0x0084, 0xc012, 0xc008, 0xc01c, 0xc01b,
        0x0016, 0x0013, 0xc00d, 0xc003, 0x000a, 0xc013, 0xc009, 0xc01f,
        0xc01e, 0x0033, 0x0032, 0x009a, 0x0099, 0x0045, 0x0044, 0xc00e,
        0xc004, 0x002f, 0x0096, 0x0041, 0xc011, 0xc007, 0xc00c, 0xc002,
        0x0005, 0x0004, 0x0015, 0x0012, 0x0009, 0x0014, 0x0011, 0x0008,
        0x0006, 0x0003, 0x00ff,
    ]
    ch = _build_tls_client_hello(sni="evil.example.com", cipher_suites=softether_ciphers)

    for i in range(count):
        try:
            pkt = (
                Ether(src=mac) /
                IP(src=ip, dst=dst) /
                TCP(sport=50000 + i, dport=443, flags="PA", seq=1000) /
                Raw(load=ch)
            )
            sendp(pkt, iface=iface, verbose=False)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return L7Result("TLS-MaliciousJA3", count, ms,
                    "SoftEther VPN JA3 hash", errors)


# ─── HTTP/2 ──────────────────────────────────────────────────────────────

_HTTP2_PREFACE = b"PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"


def _build_h2_settings_frame(ack: bool = False) -> bytes:
    """Build an HTTP/2 SETTINGS frame."""
    flags = 0x01 if ack else 0x00
    # Empty SETTINGS (just the 9-byte header)
    return struct.pack("!I", 0)[1:] + struct.pack("!BB", 0x04, flags) + struct.pack("!I", 0)


def gen_http2_preface(
    iface: str,
    target: Optional[str] = None,
    count: int = 10,
    dst_port: int = 80,
) -> L7Result:
    """Generate HTTP/2 connection preface + SETTINGS frame."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    payload = _HTTP2_PREFACE + _build_h2_settings_frame()

    for i in range(count):
        try:
            pkt = (
                Ether(src=mac) /
                IP(src=ip, dst=dst) /
                TCP(sport=41000 + i, dport=dst_port, flags="PA", seq=1000) /
                Raw(load=payload)
            )
            sendp(pkt, iface=iface, verbose=False)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return L7Result("HTTP2-Preface", count, ms,
                    f"dst_port={dst_port}", errors)


# ─── QUIC ─────────────────────────────────────────────────────────────────

def _build_quic_initial(dcid: bytes = b"\x01\x02\x03\x04") -> bytes:
    """Build a minimal QUIC v1 Initial long-header packet."""
    # First byte: long header (0x80) | Initial type (0x00) | PN length 0 (0x00)
    first = 0xC0  # long header + Initial
    version = struct.pack("!I", 0x00000001)  # QUIC v1
    dcid_len = struct.pack("!B", len(dcid))
    scid = b"\xAA\xBB\xCC\xDD"
    scid_len = struct.pack("!B", len(scid))
    # Token length = 0
    token_len = b"\x00"
    # Payload: random padding (simulating encrypted payload)
    payload = os.urandom(200)
    # Packet length (varint, 2 bytes for simplicity)
    pkt_len = len(payload) + 1  # +1 for packet number
    pkt_len_bytes = struct.pack("!H", pkt_len | 0x4000)  # 2-byte varint
    pkt_number = b"\x00"  # packet number 0

    return (struct.pack("!B", first) + version + dcid_len + dcid +
            scid_len + scid + token_len + pkt_len_bytes + pkt_number + payload)


def gen_quic_initial(
    iface: str,
    target: Optional[str] = None,
    count: int = 10,
) -> L7Result:
    """Generate QUIC v1 Initial packets (UDP/443)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    quic_pkt = _build_quic_initial()

    for i in range(count):
        try:
            pkt = (
                Ether(src=mac) /
                IP(src=ip, dst=dst) /
                UDP(sport=42000 + i, dport=443) /
                Raw(load=quic_pkt)
            )
            sendp(pkt, iface=iface, verbose=False)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return L7Result("QUIC-Initial", count, ms,
                    "QUIC v1 Initial", errors)


# ─── DNS ──────────────────────────────────────────────────────────────────

def gen_dns_query(
    iface: str,
    target: Optional[str] = None,
    count: int = 10,
    qname: str = "example.com",
) -> L7Result:
    """Generate DNS A queries (triggers DNS parser + causal chain R1)."""
    mac, ip, gw = get_defaults(iface)
    dns_srv = target or "8.8.8.8"
    t0 = time.time()
    errors = []

    for i in range(count):
        try:
            pkt = (
                Ether(src=mac) /
                IP(src=ip, dst=dns_srv) /
                UDP(sport=10000 + i, dport=53) /
                DNS(rd=1, qd=DNSQR(qname=qname, qtype="A"))
            )
            sendp(pkt, iface=iface, verbose=False)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return L7Result("DNS-Query", count, ms,
                    f"qname={qname}", errors)


# ─── HTTP ─────────────────────────────────────────────────────────────────

def gen_http_get(
    iface: str,
    target: Optional[str] = None,
    count: int = 10,
    host: str = "example.com",
    path: str = "/index.html",
) -> L7Result:
    """Generate HTTP GET requests (triggers HTTP parser + correlator)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    http_req = f"GET {path} HTTP/1.1\r\nHost: {host}\r\nUser-Agent: NetSentry-Tester/1.0\r\n\r\n"

    for i in range(count):
        try:
            pkt = (
                Ether(src=mac) /
                IP(src=ip, dst=dst) /
                TCP(sport=43000 + i, dport=80, flags="PA", seq=1000) /
                Raw(load=http_req.encode())
            )
            sendp(pkt, iface=iface, verbose=False)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return L7Result("HTTP-GET", count, ms,
                    f"Host={host} Path={path}", errors)


def gen_http_post(
    iface: str,
    target: Optional[str] = None,
    count: int = 10,
    host: str = "example.com",
    path: str = "/api/data",
    body: str = '{"key":"value"}',
) -> L7Result:
    """Generate HTTP POST requests with JSON body."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    http_req = (
        f"POST {path} HTTP/1.1\r\n"
        f"Host: {host}\r\n"
        f"Content-Type: application/json\r\n"
        f"Content-Length: {len(body)}\r\n"
        f"User-Agent: NetSentry-Tester/1.0\r\n"
        f"\r\n{body}"
    )

    for i in range(count):
        try:
            pkt = (
                Ether(src=mac) /
                IP(src=ip, dst=dst) /
                TCP(sport=44000 + i, dport=80, flags="PA", seq=1000) /
                Raw(load=http_req.encode())
            )
            sendp(pkt, iface=iface, verbose=False)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return L7Result("HTTP-POST", count, ms,
                    f"Host={host} Path={path} BodyLen={len(body)}", errors)
