"""
Application-layer protocol traffic generators for testing SiteGuard's
L7 application identification capabilities.

Generates realistic protocol handshakes and data on well-known ports so
that nDPI classification, port heuristics, and deep parsers can be tested.

Supported protocols:
  Email:   SMTP, POP3, IMAP
  File:    FTP, FTP-DATA
  Remote:  SSH, Telnet, RDP, VNC
  DB:      MySQL, PostgreSQL, Redis, MongoDB
  Msg:     MQTT, AMQP
  VoIP:    SIP
  Net:     NTP, SNMP, DNS-AXFR
  Stream:  RTSP, HTTP-Video (HLS/MP4 range requests)
"""

import os
import struct
import time
import random
import string
from dataclasses import dataclass, field
from typing import Optional

from scapy.all import (
    Ether, IP, IPv6, TCP, UDP, Raw,
    get_if_hwaddr, get_if_addr, conf, sendp,
)


@dataclass
class AppResult:
    """Result of an application protocol traffic generation run."""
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


def _send_tcp(iface, mac, ip, dst, dport, sport, payload, flags="PA"):
    """Send a single TCP packet with payload."""
    pkt = (
        Ether(src=mac) /
        IP(src=ip, dst=dst) /
        TCP(sport=sport, dport=dport, flags=flags, seq=random.randint(1000, 999999)) /
        Raw(load=payload)
    )
    sendp(pkt, iface=iface, verbose=False)


def _send_tcp_flow(iface, mac, ip, dst, dport, sport, payloads):
    """Send a proper multi-packet TCP flow: SYN → PSH/ACK(data)… → FIN/ACK.

    This ensures the flow has ≥3 packets so it passes the agent's
    flow filter (TCPMinPackets=3) and nDPI can classify it.

    Args:
        payloads: list of byte payloads to send as PSH/ACK segments.
                  If empty, sends SYN + single empty PSH + FIN (3 packets).
    """
    base_seq = random.randint(10000, 999999)
    # 1. SYN
    syn = (
        Ether(src=mac) /
        IP(src=ip, dst=dst) /
        TCP(sport=sport, dport=dport, flags="S", seq=base_seq)
    )
    sendp(syn, iface=iface, verbose=False)

    seq = base_seq + 1
    # 2. PSH/ACK with each payload
    if not payloads:
        payloads = [b""]
    for payload in payloads:
        pkt = (
            Ether(src=mac) /
            IP(src=ip, dst=dst) /
            TCP(sport=sport, dport=dport, flags="PA", seq=seq, ack=1) /
            Raw(load=payload)
        )
        sendp(pkt, iface=iface, verbose=False)
        seq += len(payload)

    # 3. FIN/ACK
    fin = (
        Ether(src=mac) /
        IP(src=ip, dst=dst) /
        TCP(sport=sport, dport=dport, flags="FA", seq=seq, ack=1)
    )
    sendp(fin, iface=iface, verbose=False)


def _send_udp(iface, mac, ip, dst, dport, sport, payload):
    """Send a single UDP packet with payload."""
    pkt = (
        Ether(src=mac) /
        IP(src=ip, dst=dst) /
        UDP(sport=sport, dport=dport) /
        Raw(load=payload)
    )
    sendp(pkt, iface=iface, verbose=False)


# ─── SMTP (port 25) ───────────────────────────────────────────────────────

def gen_smtp(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate SMTP EHLO/MAIL FROM/RCPT TO/DATA/QUIT exchange."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 45000

    for i in range(count):
        sport = base_port + i
        cmds = [
            b"220 smtp.example.com ESMTP Postfix\r\n",
            b"EHLO client.example.com\r\n",
            b"MAIL FROM:<sender@example.com>\r\n",
            b"RCPT TO:<recipient@example.com>\r\n",
            b"DATA\r\n",
            b"Subject: Test Email\r\n\r\nThis is a test email.\r\n.\r\n",
            b"QUIT\r\n",
        ]
        try:
            _send_tcp_flow(iface, mac, ip, dst, 25, sport, cmds)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("SMTP", count * (len(cmds) + 2), ms,
                     "EHLO+MAIL+RCPT+DATA+QUIT on port 25", errors)


# ─── POP3 (port 110) ──────────────────────────────────────────────────────

def gen_pop3(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate POP3 USER/PASS/STAT/LIST/RETR/QUIT exchange."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 45100

    for i in range(count):
        sport = base_port + i
        cmds = [
            b"+OK POP3 ready\r\n",
            b"USER testuser\r\n",
            b"PASS testpass\r\n",
            b"STAT\r\n",
            b"LIST\r\n",
            b"RETR 1\r\n",
            b"QUIT\r\n",
        ]
        try:
            _send_tcp_flow(iface, mac, ip, dst, 110, sport, cmds)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("POP3", count * (len(cmds) + 2), ms,
                     "USER+PASS+STAT+LIST+RETR+QUIT on port 110", errors)


# ─── IMAP (port 143) ──────────────────────────────────────────────────────

def gen_imap(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate IMAP LOGIN/SELECT/SEARCH/FETCH/LOGOUT exchange."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 45200

    for i in range(count):
        sport = base_port + i
        tag = f"A{1000 + i:04d}"
        cmds = [
            b"* OK IMAP4rev1 ready\r\n",
            f"{tag}001 LOGIN testuser testpass\r\n".encode(),
            f"{tag}002 SELECT INBOX\r\n".encode(),
            f"{tag}003 SEARCH ALL\r\n".encode(),
            f"{tag}004 FETCH 1 BODY[]\r\n".encode(),
            f"{tag}005 LOGOUT\r\n".encode(),
        ]
        try:
            _send_tcp_flow(iface, mac, ip, dst, 143, sport, cmds)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("IMAP", count * (len(cmds) + 2), ms,
                     "LOGIN+SELECT+SEARCH+FETCH+LOGOUT on port 143", errors)


# ─── FTP (port 21) ────────────────────────────────────────────────────────

def gen_ftp(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate FTP USER/PASS/PWD/LIST/RETR/QUIT control exchange."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 45300

    for i in range(count):
        sport = base_port + i
        cmds = [
            b"220 FTP server ready\r\n",
            b"USER anonymous\r\n",
            b"PASS anonymous@\r\n",
            b"PWD\r\n",
            b"TYPE I\r\n",
            b"PASV\r\n",
            b"LIST\r\n",
            b"RETR testfile.txt\r\n",
            b"QUIT\r\n",
        ]
        try:
            _send_tcp_flow(iface, mac, ip, dst, 21, sport, cmds)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("FTP", count * (len(cmds) + 2), ms,
                     "USER+PASS+PWD+PASV+LIST+RETR+QUIT on port 21", errors)


# ─── SSH (port 22) ────────────────────────────────────────────────────────

def gen_ssh(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate SSH protocol banner exchange."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 45400

    ssh_banner = b"SSH-2.0-OpenSSH_9.0\r\n"

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 22, sport, [ssh_banner])
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("SSH", count * 3, ms,
                     "SSH-2.0 banner on port 22", errors)


# ─── Telnet (port 23) ─────────────────────────────────────────────────────

def gen_telnet(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate Telnet negotiation + login sequence."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 45500

    # Telnet IAC commands: WILL, DO, WONT, DONT
    IAC = 0xFF
    WILL = 0xFB
    DO = 0xFD
    SB = 0xFA
    SE = 0xF0
    OPT_ECHO = 0x01
    OPT_SGA = 0x03
    OPT_TTYPE = 0x18
    OPT_NAWS = 0x1F

    for i in range(count):
        sport = base_port + i
        cmds = [
            bytes([IAC, WILL, OPT_SGA]),
            bytes([IAC, WILL, OPT_ECHO]),
            bytes([IAC, DO, OPT_TTYPE]),
            bytes([IAC, SB, OPT_NAWS, 0, 80, 0, 24, IAC, SE]),
            b"\r\nlogin: ",
            b"testuser\r\n",
            b"Password: ",
            b"testpass\r\n",
            b"$ ",
        ]
        try:
            _send_tcp_flow(iface, mac, ip, dst, 23, sport, cmds)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("Telnet", count * (len(cmds) + 2), ms,
                     "IAC negotiation + login on port 23", errors)


# ─── RDP (port 3389) ──────────────────────────────────────────────────────

def gen_rdp(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate RDP X.224 Connection Request."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 45600

    # X.224 Connection Request with TPDU type=0xE0 (CR)
    # TPKT header: version=3, reserved=0, length (2 bytes)
    # X.224: length, code=0xE0, dst_ref=0, src_ref=0, flags=0
    # RDP negotiation: cookie + flags
    cookie = b"Cookie: mstshash=test\r\n"
    nego = struct.pack("!BBHBBBB",
                       3, 0, 11 + len(cookie),  # TPKT
                       len(cookie) + 1, 0xE0, 0, 0)  # X.224 CR
    rdp_req = nego + cookie + struct.pack("!BB", 0x01, 0x00)  # RDP nego req

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 3389, sport, [rdp_req])
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("RDP", count * 3, ms,
                     "X.224 Connection Request on port 3389", errors)


# ─── VNC (port 5900) ──────────────────────────────────────────────────────

def gen_vnc(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate VNC RFB protocol handshake."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 45700

    rfb_banner = b"RFB 003.008\n"

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 5900, sport, [rfb_banner])
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("VNC", count * 3, ms,
                     "RFB 003.008 banner on port 5900", errors)


# ─── MySQL (port 3306) ────────────────────────────────────────────────────

def gen_mysql(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate MySQL protocol handshake packet."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 45800

    # MySQL server greeting packet (v10)
    payload = b"\x0a"  # protocol version 10
    payload += b"8.0.35\x00"  # server version
    payload += struct.pack("<I", random.randint(1, 0xFFFFFFFF))  # thread id
    payload += b"abcdefgh\x00"  # auth-plugin-data part 1 (8 bytes + null)
    payload += struct.pack("<H", 0xFFFF)  # capability flags lower
    payload += b"\x21"  # character set (utf8mb4)
    payload += struct.pack("<H", 0x0002)  # status flags
    payload += struct.pack("<H", 0x0FFF)  # capability flags upper
    payload += b"\x15"  # auth-plugin-data length (21)
    payload += b"\x00" * 10  # reserved
    payload += b"ijklmnopqrstuvwx\x00"  # auth-plugin-data part 2 (12 bytes + null)
    payload += b"caching_sha2_password\x00"  # auth plugin name

    # MySQL packet header: 3-byte length + 1-byte sequence id
    header = struct.pack("<I", len(payload))[0:3] + b"\x00"
    mysql_pkt = header + payload

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 3306, sport, [mysql_pkt])
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("MySQL", count * 3, ms,
                     "Server greeting v10 on port 3306", errors)


# ─── PostgreSQL (port 5432) ───────────────────────────────────────────────

def gen_postgresql(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate PostgreSQL startup message."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 45900

    # Startup message: length(4) + protocol(4) + user=...(0) + database=...(0) + 0
    proto = struct.pack("!I", 0x00030000)  # protocol 3.0
    params = b"user\x00testuser\x00database\x00testdb\x00\x00"
    body = proto + params
    msg = struct.pack("!I", 4 + len(body)) + body

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 5432, sport, [msg])
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("PostgreSQL", count * 3, ms,
                     "Startup message protocol 3.0 on port 5432", errors)


# ─── Redis (port 6379) ────────────────────────────────────────────────────

def gen_redis(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate Redis RESP protocol commands."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 46000

    commands = [
        b"*1\r\n$7\r\nCOMMAND\r\n",
        b"*3\r\n$3\r\nSET\r\n$3\r\nkey\r\n$5\r\nvalue\r\n",
        b"*2\r\n$3\r\nGET\r\n$3\r\nkey\r\n",
        b"*2\r\n$4\r\nKEYS\r\n$1\r\n*\r\n",
        b"*3\r\n$5\r\nHSET\r\n$4\r\nhash\r\n$5\r\nfield\r\n$5\r\nvalue\r\n",
        b"*1\r\n$4\r\nPING\r\n",
        b"*1\r\n$4\r\nINFO\r\n",
    ]

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 6379, sport, commands)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("Redis", count * (len(commands) + 2), ms,
                     "RESP SET/GET/HSET/PING/INFO on port 6379", errors)


# ─── MongoDB (port 27017) ─────────────────────────────────────────────────

def gen_mongodb(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate MongoDB wire protocol OP_MSG."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 46100

    # MongoDB OP_MSG (opcode 2013)
    # Header: length(4) + requestID(4) + responseTo(4) + opcode(4)
    # OP_MSG: flagBits(4) + section kind(1) + BSON document
    bson_doc = b"\x16\x00\x00\x00"  # document size (22 bytes)
    bson_doc += b"\x02hello\x00\x01\x00\x00\x00\x05\x00\x00\x00world\x00"
    bson_doc += b"\x00"  # null terminator

    body = struct.pack("<I", 0) + b"\x00" + bson_doc  # flagBits + section kind 0 + doc
    header = struct.pack("<IIII",
                         16 + len(body),  # total length
                         random.randint(1, 0xFFFFFFFF),  # requestID
                         0,  # responseTo
                         2013)  # opcode OP_MSG
    mongo_pkt = header + body

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 27017, sport, [mongo_pkt])
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("MongoDB", count * 3, ms,
                     "OP_MSG with hello command on port 27017", errors)


# ─── MQTT (port 1883) ─────────────────────────────────────────────────────

def gen_mqtt(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate MQTT v3.1.1 CONNECT packet."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 46200

    # MQTT CONNECT
    # Fixed header: type=1 (CONNECT), flags=0, remaining length
    # Variable header: protocol name "MQTT", level=4, connect flags, keep alive
    proto_name = b"\x00\x04MQTT"
    proto_level = b"\x04"
    connect_flags = b"\x02"  # clean session
    keep_alive = struct.pack("!H", 60)

    client_id = b"\x00\x04test"
    payload = client_id

    var_header = proto_name + proto_level + connect_flags + keep_alive
    remaining = var_header + payload

    # Remaining length encoding (simple, < 128)
    remaining_len = bytes([len(remaining)])
    fixed_header = b"\x10" + remaining_len  # type=1 (CONNECT)

    mqtt_pkt = fixed_header + remaining

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 1883, sport, [mqtt_pkt])
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("MQTT", count * 3, ms,
                     "CONNECT v3.1.1 on port 1883", errors)


# ─── AMQP (port 5672) ─────────────────────────────────────────────────────

def gen_amqp(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate AMQP 0-9-1 protocol header."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 46300

    # AMQP 0-9-1 protocol header: "AMQP\0\0\9\1"
    amqp_header = b"AMQP\x00\x00\x09\x01"

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 5672, sport, [amqp_header])
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("AMQP", count * 3, ms,
                     "AMQP 0-9-1 header on port 5672", errors)


# ─── SIP (port 5060) ──────────────────────────────────────────────────────

def gen_sip(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate SIP REGISTER and INVITE messages."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 46400

    call_id = f"test{random.randint(1000,9999)}@example.com"
    branch = f"z9hG4bK{random.randint(100000,999999)}"

    register = (
        f"REGISTER sip:example.com SIP/2.0\r\n"
        f"Via: SIP/2.0/UDP {ip}:{base_port};branch={branch}\r\n"
        f"From: <sip:test@example.com>;tag=test\r\n"
        f"To: <sip:test@example.com>\r\n"
        f"Call-ID: {call_id}\r\n"
        f"CSeq: 1 REGISTER\r\n"
        f"Contact: <sip:test@{ip}:{base_port}>\r\n"
        f"Expires: 3600\r\n"
        f"Content-Length: 0\r\n"
        f"\r\n"
    ).encode()

    invite = (
        f"INVITE sip:bob@example.com SIP/2.0\r\n"
        f"Via: SIP/2.0/UDP {ip}:{base_port};branch={branch}2\r\n"
        f"From: <sip:test@example.com>;tag=test\r\n"
        f"To: <sip:bob@example.com>\r\n"
        f"Call-ID: {call_id}\r\n"
        f"CSeq: 1 INVITE\r\n"
        f"Content-Type: application/sdp\r\n"
        f"Content-Length: 0\r\n"
        f"\r\n"
    ).encode()

    for i in range(count):
        sport = base_port + i
        try:
            _send_udp(iface, mac, ip, dst, 5060, sport, register)
            _send_udp(iface, mac, ip, dst, 5060, sport, invite)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("SIP", count * 2, ms,
                     "REGISTER+INVITE on port 5060", errors)


# ─── NTP (port 123) ───────────────────────────────────────────────────────

def gen_ntp(
    iface: str,
    target: Optional[str] = None,
    count: int = 10,
) -> AppResult:
    """Generate NTP client request packets."""
    mac, ip, gw = get_defaults(iface)
    ntp_srv = target or "pool.ntp.org"
    t0 = time.time()
    errors = []

    # NTPv4 client request: 48 bytes
    # LI=0, VN=4, Mode=3 (client), rest zeros
    ntp_req = struct.pack("!BBBBIQQQQ",
                          0x23,  # LI=0, VN=4, Mode=3
                          0, 0, 0, 0, 0, 0, 0, 0)

    for i in range(count):
        sport = 12300 + i
        try:
            _send_udp(iface, mac, ip, ntp_srv, 123, sport, ntp_req)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("NTP", count, ms,
                     "NTPv4 client request on port 123", errors)


# ─── SNMP (port 161) ──────────────────────────────────────────────────────

def gen_snmp(
    iface: str,
    target: Optional[str] = None,
    count: int = 10,
) -> AppResult:
    """Generate SNMP v2c GetRequest packets."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []

    # SNMP v2c GetRequest for sysDescr.0 (1.3.6.1.2.1.1.1.0)
    # BER encoding
    oid = bytes([
        0x30, 0x26,  # SEQUENCE, length 38
        0x02, 0x01, 0x01,  # INTEGER: version = 1 (v2c)
        0x04, 0x06, 0x70, 0x75, 0x62, 0x6c, 0x69, 0x63,  # OCTET STRING: "public"
        0xA0, 0x19,  # GetRequest PDU, length 25
        0x02, 0x04, 0x12, 0x34, 0x56, 0x78,  # request-id
        0x02, 0x01, 0x00,  # error-status
        0x02, 0x01, 0x00,  # error-index
        0x30, 0x0B,  # varbind list, length 11
        0x30, 0x09,  # varbind, length 9
        0x06, 0x05, 0x2b, 0x06, 0x01, 0x02, 0x01,  # OID: 1.3.6.1.2.1
        0x05, 0x00,  # NULL
    ])

    for i in range(count):
        sport = 16100 + i
        try:
            _send_udp(iface, mac, ip, dst, 161, sport, oid)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("SNMP", count, ms,
                     "v2c GetRequest sysDescr.0 on port 161", errors)


# ─── RTSP (port 554) ──────────────────────────────────────────────────────

def gen_rtsp(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate RTSP DESCRIBE/SETUP/PLAY requests."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 46500

    url = "rtsp://example.com/stream"
    cseq = 1

    for i in range(count):
        sport = base_port + i
        cmds = [
            f"DESCRIBE {url} RTSP/1.0\r\nCSeq: {cseq}\r\nAccept: application/sdp\r\n\r\n".encode(),
            f"SETUP {url}/track1 RTSP/1.0\r\nCSeq: {cseq + 1}\r\nTransport: RTP/AVP;unicast;client_port=8000-8001\r\n\r\n".encode(),
            f"PLAY {url} RTSP/1.0\r\nCSeq: {cseq + 2}\r\nSession: 123456\r\nRange: npt=0-\r\n\r\n".encode(),
        ]
        try:
            _send_tcp_flow(iface, mac, ip, dst, 554, sport, cmds)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("RTSP", count * (len(cmds) + 2), ms,
                     "DESCRIBE+SETUP+PLAY on port 554", errors)


# ─── HTTP Video Streaming (port 80) ────────────────────────────────────────

def gen_http_video(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate HTTP video streaming requests (HLS manifest + MP4 range)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 46600

    requests = [
        # HLS manifest request
        ("GET /stream/master.m3u8 HTTP/1.1\r\n"
         "Host: video.example.com\r\n"
         "User-Agent: SiteGuard-Tester/1.0\r\n"
         "Accept: */*\r\n"
         "Connection: close\r\n\r\n").encode(),
        # HLS sub-playlist
        ("GET /stream/720p.m3u8 HTTP/1.1\r\n"
         "Host: video.example.com\r\n"
         "User-Agent: SiteGuard-Tester/1.0\r\n"
         "Accept: */*\r\n\r\n").encode(),
        # MP4 video segment with Range request
        ("GET /stream/segment_001.mp4 HTTP/1.1\r\n"
         "Host: video.example.com\r\n"
         "User-Agent: SiteGuard-Tester/1.0\r\n"
         "Range: bytes=0-1048575\r\n"
         "Accept: video/mp4, video/*\r\n"
         "Connection: keep-alive\r\n\r\n").encode(),
        # DASH manifest
        ("GET /stream/manifest.mpd HTTP/1.1\r\n"
         "Host: video.example.com\r\n"
         "User-Agent: SiteGuard-Tester/1.0\r\n"
         "Accept: application/dash+xml\r\n\r\n").encode(),
    ]

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 80, sport, requests)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("HTTP-Video", count * (len(requests) + 2), ms,
                     "HLS m3u8 + MP4 Range + DASH mpd on port 80", errors)


# ─── HTTP Response (simulates server-side video response) ─────────────────

def gen_http_video_response(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate HTTP video streaming responses (large content-type video)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 46700

    responses = [
        # HLS manifest response
        ("HTTP/1.1 200 OK\r\n"
         "Content-Type: application/vnd.apple.mpegurl\r\n"
         "Content-Length: 256\r\n"
         "\r\n"
         "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:10\n"
         "#EXTINF:10.0,\nsegment_001.ts\n#EXTINF:10.0,\nsegment_002.ts\n"
         "#EXT-X-ENDLIST\n").encode(),
        # MP4 video segment response
        ("HTTP/1.1 206 Partial Content\r\n"
         "Content-Type: video/mp4\r\n"
         "Content-Range: bytes 0-1048575/10485760\r\n"
         "Content-Length: 1048576\r\n"
         "\r\n").encode() + b"\x00\x00\x00\x20ftypisom\x00\x00\x02\x00isomiso2",
        # DASH manifest response
        ("HTTP/1.1 200 OK\r\n"
         "Content-Type: application/dash+xml\r\n"
         "Content-Length: 512\r\n"
         "\r\n"
         "<?xml version=\"1.0\"?>\n<MPD type=\"static\">\n</MPD>\n").encode(),
    ]

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 80, sport, responses)
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("HTTP-Video-Response", count * (len(responses) + 2), ms,
                     "HLS m3u8 + MP4 206 + DASH mpd responses", errors)


# ─── Kerberos (port 88) ───────────────────────────────────────────────────

def gen_kerberos(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate Kerberos AS-REQ (Authentication Service Request)."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 46800

    # Minimal Kerberos AS-REQ (DER encoded)
    # We build a simplified but valid-looking ASN.1 structure
    # AS-REQ ::= [APPLICATION 10] KDC-REQ
    # KDC-REQ ::= SEQUENCE { pvno[1] INTEGER, msg-type[2] INTEGER, padata[3] SEQUENCE OF, req-body[4] KDC-REQ-BODY }
    asn1 = bytes([
        0x6A, 0x33,  # [APPLICATION 10] (tag=10|0x60=0x6A), length 51
        0x30, 0x31,  # SEQUENCE, length 49
        0xA1, 0x03, 0x02, 0x01, 0x05,  # [1] pvno = 5
        0xA2, 0x03, 0x02, 0x01, 0x0A,  # [2] msg-type = 10 (AS-REQ)
        0xA3, 0x05, 0x30, 0x03, 0xA1, 0x01, 0x00,  # [3] padata (empty)
        0xA4, 0x1E,  # [4] req-body, length 30
        0x30, 0x1C,  # SEQUENCE, length 28
        0xA0, 0x07, 0x03, 0x05, 0x00, 0x40, 0x81, 0x00, 0x10,  # [0] kdc-options
        0xA1, 0x11,  # [1] cname
        0x30, 0x0F,
        0xA0, 0x03, 0x02, 0x01, 0x01,  # [0] name-type = 1 (NT-PRINCIPAL)
        0xA1, 0x08, 0x30, 0x06,
        0x1B, 0x04, 0x74, 0x65, 0x73, 0x74,  # "test"
    ])

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 88, sport, [asn1])
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("Kerberos", count * 3, ms,
                     "AS-REQ for principal 'test' on port 88", errors)


# ─── LDAP (port 389) ──────────────────────────────────────────────────────

def gen_ldap(
    iface: str,
    target: Optional[str] = None,
    count: int = 5,
) -> AppResult:
    """Generate LDAP BindRequest."""
    mac, ip, gw = get_defaults(iface)
    dst = target or gw
    t0 = time.time()
    errors = []
    base_port = 46900

    # LDAP BindRequest (simplified BER)
    # BindRequest ::= [APPLICATION 0] SEQUENCE { version, name, authentication }
    bind_req = bytes([
        0x60, 0x20,  # [APPLICATION 0] (BindRequest), length 32
        0x02, 0x01, 0x03,  # version = 3
        0x04, 0x0D,  # OCTET STRING: DN
        0x63, 0x6E, 0x3D, 0x74, 0x65, 0x73, 0x74, 0x2C,
        0x64, 0x63, 0x3D, 0x65, 0x78,  # "cn=test,dc=ex"
        0x80, 0x08,  # [0] simple auth
        0x70, 0x61, 0x73, 0x73, 0x77, 0x6F, 0x72, 0x64,  # "password"
    ])

    # LDAP message envelope
    msg = bytes([
        0x30, 0x22,  # SEQUENCE, length 34
        0x02, 0x01, 0x01,  # messageID = 1
    ]) + bind_req

    for i in range(count):
        sport = base_port + i
        try:
            _send_tcp_flow(iface, mac, ip, dst, 389, sport, [msg])
        except Exception as e:
            errors.append(str(e))

    ms = (time.time() - t0) * 1000
    return AppResult("LDAP", count * 3, ms,
                     "BindRequest v3 on port 389", errors)
