#!/usr/bin/env python3
"""
Generate a synthetic multi-application PCAP for testing SiteGuard application analysis.

Generates flows that exercise various nDPI categories:
  - Web (HTTP, HTTPS/TLS)
  - Streaming (YouTube, Bilibili, Netflix TLS SNI)
  - Social (WeChat, Telegram, Discord TLS SNI)
  - Email (SMTP, IMAP, POP3)
  - File transfer (FTP, SMB)
  - Cloud (AWS, Azure endpoints)
  - Gaming (Steam, LOL)
  - VoIP (SIP, RTP)
  - Remote (SSH, RDP)
  - DevOps (MySQL, Redis, Git)

Usage: python3 generate_test_pcap.py [output.pcap]
"""

import sys
from scapy.all import (
    Ether, IP, TCP, UDP, DNS, DNSQR, Raw, RandMAC,
    wrpcap,
)


def make_tls_client_hello(sni: str) -> bytes:
    """Minimal TLS ClientHello with SNI extension."""
    sni_bytes = sni.encode()
    # SNI extension
    sni_ext = (
        b'\x00\x00'  # extension type: server_name
        + len(sni_bytes + b'\x00\x00\x00\x00\x00').to_bytes(2, 'big')
        + (len(sni_bytes + b'\x00\x00\x00').to_bytes(2, 'big'))
        + b'\x00'  # host_name type
        + len(sni_bytes).to_bytes(2, 'big')
        + sni_bytes
    )
    # Extensions
    extensions = sni_ext
    extensions_len = len(extensions).to_bytes(2, 'big')
    # ClientHello body
    random = b'\x00' * 32
    session_id = b'\x00'
    cipher_suites = b'\x00\x02\xc0\x2f'  # TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256
    compression = b'\x01\x00'
    hello_body = (
        b'\x03\x03'  # TLS 1.2
        + random
        + session_id
        + cipher_suites
        + compression
        + extensions_len
        + extensions
    )
    # Handshake header
    handshake = b'\x01' + len(hello_body).to_bytes(3, 'big') + hello_body
    # TLS record
    record = b'\x16\x03\x01' + len(handshake).to_bytes(2, 'big') + handshake
    return record


def gen_packets():
    """Generate a list of packets covering various applications."""
    pkts = []
    src_mac = str(RandMAC())
    dst_mac = str(RandMAC())

    # Helper
    def eth_ip(src_ip, dst_ip, sport=None, dport=None, proto='tcp'):
        e = Ether(src=src_mac, dst=dst_mac)
        i = IP(src=src_ip, dst=dst_ip)
        if proto == 'tcp':
            t = TCP(sport=sport or 12345, dport=dport or 80, flags='PA')
            return e / i / t
        else:
            t = UDP(sport=sport or 12345, dport=dport or 53)
            return e / i / t

    # ── Web (HTTP) ──
    for host in ['www.google.com', 'www.baidu.com', 'www.amazon.com']:
        pkt = eth_ip('192.168.1.10', '93.184.216.34', dport=80)
        pkt = pkt / Raw(load=f"GET / HTTP/1.1\r\nHost: {host}\r\n\r\n".encode())
        pkts.append(pkt)

    # ── Web (HTTPS/TLS with SNI) ──
    for sni in ['www.google.com', 'www.taobao.com', 'www.jd.com']:
        pkt = eth_ip('192.168.1.10', '142.250.80.46', dport=443)
        pkt = pkt / Raw(load=make_tls_client_hello(sni))
        pkts.append(pkt)

    # ── Streaming (TLS SNI) ──
    for sni in ['www.youtube.com', 'www.bilibili.com', 'www.netflix.com',
                'www.iqiyi.com', 'www.douyu.com', 'www.twitch.tv']:
        pkt = eth_ip('192.168.1.10', '172.217.14.110', dport=443)
        pkt = pkt / Raw(load=make_tls_client_hello(sni))
        pkts.append(pkt)

    # ── Social (TLS SNI) ──
    for sni in ['wx.qq.com', 'web.telegram.org', 'discord.com',
                'www.facebook.com', 'twitter.com', 'weibo.com']:
        pkt = eth_ip('192.168.1.10', '31.13.72.36', dport=443)
        pkt = pkt / Raw(load=make_tls_client_hello(sni))
        pkts.append(pkt)

    # ── Email (SMTP) ──
    for i in range(3):
        pkt = eth_ip('192.168.1.10', '10.0.0.25', dport=25)
        pkt = pkt / Raw(load=b"EHLO mail.example.com\r\n")
        pkts.append(pkt)

    # ── Email (IMAP) ──
    pkt = eth_ip('192.168.1.10', '10.0.0.25', dport=143)
    pkt = pkt / Raw(load=b"A001 LOGIN user pass\r\n")
    pkts.append(pkt)

    # ── File Transfer (FTP) ──
    pkt = eth_ip('192.168.1.10', '10.0.0.21', dport=21)
    pkt = pkt / Raw(load=b"USER anonymous\r\n")
    pkts.append(pkt)
    pkt = eth_ip('192.168.1.10', '10.0.0.21', dport=21)
    pkt = pkt / Raw(load=b"RETR large_file.zip\r\n")
    pkts.append(pkt)

    # ── Cloud (TLS SNI) ──
    for sni in ['console.aws.amazon.com', 'portal.azure.com',
                'console.cloud.google.com', 'ecs.console.aliyun.com']:
        pkt = eth_ip('192.168.1.10', '52.94.236.248', dport=443)
        pkt = pkt / Raw(load=make_tls_client_hello(sni))
        pkts.append(pkt)

    # ── Gaming (TLS SNI) ──
    for sni in ['store.steampowered.com', 'lol.qq.com', 'www.roblox.com']:
        pkt = eth_ip('192.168.1.10', '23.32.56.80', dport=443)
        pkt = pkt / Raw(load=make_tls_client_hello(sni))
        pkts.append(pkt)

    # ── VoIP (SIP) ──
    pkt = eth_ip('192.168.1.10', '10.0.0.100', sport=5060, dport=5060, proto='udp')
    pkt = pkt / Raw(load=b"INVITE sip:bob@example.com SIP/2.0\r\n\r\n")
    pkts.append(pkt)

    # ── VoIP (RTP) ──
    for i in range(5):
        pkt = eth_ip('192.168.1.10', '10.0.0.100', sport=16384, dport=16384, proto='udp')
        # RTP header (V=2, PT=0, seq, ts, ssrc)
        rtp = b'\x80\x00' + i.to_bytes(2, 'big') + b'\x00\x00\x00\x00' + b'\x12\x34\x56\x78'
        pkt = pkt / Raw(load=rtp + b'\x00' * 160)
        pkts.append(pkt)

    # ── Remote (SSH) ──
    pkt = eth_ip('192.168.1.10', '10.0.0.5', dport=22)
    pkt = pkt / Raw(load=b"SSH-2.0-OpenSSH_8.9p1\r\n")
    pkts.append(pkt)

    # ── Remote (RDP) ──
    pkt = eth_ip('192.168.1.10', '10.0.0.6', dport=3389)
    pkt = pkt / Raw(load=b'\x03\x00\x00\x13\x0e\xe0\x00\x00\x00\x00\x00\x01\x00\x08\x00\x03\x00\x00\x00')
    pkts.append(pkt)

    # ── DevOps (MySQL) ──
    pkt = eth_ip('192.168.1.10', '10.0.0.50', dport=3306)
    pkt = pkt / Raw(load=b'\x00\x00\x01\x85\xa6\x3f\x20\x00\x00\x00\x00\x01')
    pkts.append(pkt)

    # ── DevOps (Redis) ──
    pkt = eth_ip('192.168.1.10', '10.0.0.51', dport=6379)
    pkt = pkt / Raw(load=b"*1\r\n$4\r\nPING\r\n")
    pkts.append(pkt)

    # ── DevOps (Git/GitHub TLS) ──
    pkt = eth_ip('192.168.1.10', '140.82.121.4', dport=443)
    pkt = pkt / Raw(load=make_tls_client_hello('github.com'))
    pkts.append(pkt)

    # ── DNS queries ──
    for domain in ['youtube.com', 'bilibili.com', 'steam.com', 'github.com', 'discord.com']:
        pkt = eth_ip('192.168.1.10', '8.8.8.8', sport=32768, dport=53, proto='udp')
        pkt = pkt / DNS(rd=1, qd=DNSQR(qname=domain))
        pkts.append(pkt)

    # ── IoT (MQTT) ──
    pkt = eth_ip('192.168.1.200', '10.0.0.80', dport=1883)
    # MQTT CONNECT
    pkt = pkt / Raw(load=b'\x10\x1a\x00\x04MQTT\x04\x02\x00\x3c\x00\x0esensor-device1')
    pkts.append(pkt)

    # ── Finance (TLS SNI) ──
    for sni in ['www.alipay.com', 'pay.weixin.qq.com', 'www.paypal.com']:
        pkt = eth_ip('192.168.1.10', '110.75.142.15', dport=443)
        pkt = pkt / Raw(load=make_tls_client_hello(sni))
        pkts.append(pkt)

    return pkts


if __name__ == '__main__':
    output = sys.argv[1] if len(sys.argv) > 1 else 'pcaps/multi-app-test.pcap'
    packets = gen_packets()
    wrpcap(output, packets)
    print(f"Generated {len(packets)} packets → {output}")
    print("Categories covered: web, streaming, social, email, file_transfer, cloud, game, voip, remote, devops, iot, finance")
