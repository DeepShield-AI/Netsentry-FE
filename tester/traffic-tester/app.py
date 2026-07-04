#!/usr/bin/env python3
"""
SiteGuard Traffic Tester — Web UI + API for generating test network traffic.

Supports L2 (ARP, LLDP, STP, VLAN, EAPOL, broadcast storm, MAC flood)
and L3 (ICMP, ICMPv6, IGMP, IP fragmentation, TTL sweep, DHCP) protocols.

Run:
    sudo python3 app.py [--port 8900] [--iface eth0]
"""

import argparse
import json
import os
import shutil
import socket
import time
from datetime import datetime
from threading import Lock

from flask import Flask, jsonify, render_template, request
from flask_cors import CORS

from generators import l2, l3, l7, app as appgen, agent_verify, pcap_replay

app = Flask(__name__)
CORS(app)

# Global state
DEFAULT_IFACE = "eth0"
HISTORY: list[dict] = []
HISTORY_LOCK = Lock()
MAX_HISTORY = 500


def add_history(result, layer: str):
    """Record a generation result."""
    entry = {
        "timestamp": datetime.now().isoformat(),
        "layer": layer,
        "protocol": result.protocol,
        "packets_sent": result.packets_sent,
        "duration_ms": round(result.duration_ms, 2),
        "details": result.details,
        "errors": result.errors[:5],
    }
    with HISTORY_LOCK:
        HISTORY.append(entry)
        if len(HISTORY) > MAX_HISTORY:
            HISTORY[:] = HISTORY[-MAX_HISTORY:]
    return entry


# ─── API Routes ────────────────────────────────────────────────────────────

@app.route("/")
def index():
    return render_template("index.html")


@app.route("/api/info")
def api_info():
    """Return system info."""
    hostname = socket.gethostname()
    ifaces = os.listdir("/sys/class/net/") if os.path.isdir("/sys/class/net/") else []
    return jsonify({
        "hostname": hostname,
        "interfaces": sorted(ifaces),
        "default_iface": DEFAULT_IFACE,
        "l2_protocols": [
            "ARP-Request", "ARP-Reply", "ARP-Gratuitous", "ARP-Probe", "ARP-Spoof",
            "LLDP", "STP", "RARP", "VLAN", "Q-in-Q", "EAPOL-Start",
            "Broadcast-Storm", "MAC-Flood",
        ],
        "l3_protocols": [
            "ICMP-Echo", "ICMP-Unreachable", "ICMP-Redirect", "ICMP-Timestamp",
            "ICMPv6-Echo", "ICMPv6-NS", "ICMPv6-NA", "ICMPv6-RA", "ICMPv6-RS",
            "IPv6-Traffic", "IPv6-TCP-SYN", "IPv6-DAD",
            "IPv6-Fragment", "IPv6-ExtRouting", "IPv6-ExtHopByHop", "IPv6-ExtDest", "IPv6-ExtChain",
            "IPv6-HopLimit-Sweep",
            "IGMP-Query", "IGMP-Report", "IGMP-Leave",
            "IP-Fragment", "IP-Overlap-Frag", "TTL-Sweep",
            "DHCP-Discover", "IP-SourceRoute",
            "GRE-Tunnel", "IP-in-IP", "IPsec-ESP", "IPsec-AH",
            "OSPF-Hello", "VRRP",
        ],
        "l7_protocols": [
            "TLS-ClientHello", "TLS-MaliciousJA3",
            "HTTP2-Preface", "QUIC-Initial",
            "DNS-Query", "HTTP-GET", "HTTP-POST",
        ],
        "app_protocols": [
            "SMTP", "POP3", "IMAP",
            "FTP", "SSH", "Telnet", "RDP", "VNC",
            "MySQL", "PostgreSQL", "Redis", "MongoDB",
            "MQTT", "AMQP", "SIP",
            "NTP", "SNMP", "RTSP",
            "HTTP-Video", "HTTP-Video-Response",
            "Kerberos", "LDAP",
        ],
        "pcap_replay": {
            "available": bool(shutil.which("tcpreplay")),
            "pcap_dir": str(pcap_replay.PCAP_DIR),
            "files_count": len(pcap_replay.list_pcaps()),
        },
    })


@app.route("/api/history")
def api_history():
    """Return generation history."""
    n = request.args.get("n", 100, type=int)
    with HISTORY_LOCK:
        return jsonify({"items": HISTORY[-n:], "total": len(HISTORY)})


@app.route("/api/generate", methods=["POST"])
def api_generate():
    """Generate traffic. Body: {protocol, iface?, count?, ...params}."""
    data = request.get_json(force=True)
    proto = data.get("protocol", "").strip()
    iface = data.get("iface", DEFAULT_IFACE)
    count = min(data.get("count", 10), 1000)  # cap at 1000

    if not proto:
        return jsonify({"error": "protocol required"}), 400

    try:
        result = dispatch_generate(proto, iface, count, data)
    except Exception as e:
        return jsonify({"error": str(e)}), 500

    layer = ("L2" if proto in L2_PROTOS else
             "L7" if proto in L7_PROTOS else
             "APP" if proto in APP_PROTOS else "L3")
    entry = add_history(result, layer)
    return jsonify({"ok": True, "result": entry})


@app.route("/api/batch", methods=["POST"])
def api_batch():
    """Run a batch of protocol tests. Body: {tests: [{protocol, count, ...}]}."""
    data = request.get_json(force=True)
    tests = data.get("tests", [])
    iface = data.get("iface", DEFAULT_IFACE)
    results = []

    for t in tests[:20]:  # max 20 in one batch
        proto = t.get("protocol", "")
        count = min(t.get("count", 10), 500)
        try:
            result = dispatch_generate(proto, iface, count, t)
            layer = ("L2" if proto in L2_PROTOS else
                     "L7" if proto in L7_PROTOS else
                     "APP" if proto in APP_PROTOS else "L3")
            entry = add_history(result, layer)
            results.append(entry)
        except Exception as e:
            results.append({"protocol": proto, "error": str(e)})
        time.sleep(0.1)  # small gap between tests

    return jsonify({"ok": True, "results": results, "count": len(results)})


@app.route("/api/suite/l2", methods=["POST"])
def api_suite_l2():
    """Run complete L2 test suite."""
    data = request.get_json(force=True) if request.data else {}
    iface = data.get("iface", DEFAULT_IFACE)
    count = min(data.get("count", 10), 200)
    results = []

    suite = [
        ("ARP-Request", {}),
        ("ARP-Reply", {}),
        ("ARP-Gratuitous", {}),
        ("ARP-Probe", {}),
        ("RARP", {}),
        ("LLDP", {}),
        ("STP", {}),
        ("VLAN", {"vlan_id": 100}),
        ("Q-in-Q", {"outer_vlan": 100, "inner_vlan": 200}),
        ("EAPOL-Start", {}),
        ("Broadcast-Storm", {"count": min(count, 50), "pps": 100}),
    ]

    for proto, params in suite:
        try:
            p = {**params, "count": params.get("count", count)}
            result = dispatch_generate(proto, iface, p["count"], p)
            entry = add_history(result, "L2")
            results.append(entry)
        except Exception as e:
            results.append({"protocol": proto, "error": str(e)})
        time.sleep(0.05)

    return jsonify({"ok": True, "suite": "L2", "results": results})


@app.route("/api/suite/l3", methods=["POST"])
def api_suite_l3():
    """Run complete L3 test suite."""
    data = request.get_json(force=True) if request.data else {}
    iface = data.get("iface", DEFAULT_IFACE)
    count = min(data.get("count", 10), 200)
    results = []

    suite = [
        # IPv4 ICMP
        ("ICMP-Echo", {}),
        ("ICMP-Unreachable", {"code": 3}),
        ("ICMP-Redirect", {}),
        ("ICMP-Timestamp", {}),
        # IPv6 basics
        ("IPv6-Traffic", {}),
        ("IPv6-TCP-SYN", {}),
        # ICMPv6 / NDP
        ("ICMPv6-Echo", {}),
        ("ICMPv6-NS", {}),
        ("ICMPv6-NA", {}),
        ("ICMPv6-RA", {}),
        ("ICMPv6-RS", {}),
        ("IPv6-DAD", {}),
        # IPv6 Extension Headers
        ("IPv6-Fragment", {}),
        ("IPv6-ExtRouting", {}),
        ("IPv6-ExtHopByHop", {}),
        ("IPv6-ExtDest", {}),
        ("IPv6-ExtChain", {}),
        ("IPv6-HopLimit-Sweep", {"max_hlim": 10}),
        # Multicast
        ("IGMP-Query", {}),
        ("IGMP-Report", {"group": "239.1.1.1"}),
        ("IGMP-Leave", {"group": "239.1.1.1"}),
        # IP tricks
        ("IP-Fragment", {"frag_size": 8}),
        ("IP-Overlap-Frag", {}),
        ("TTL-Sweep", {"max_ttl": 10}),
        ("DHCP-Discover", {}),
        ("IP-SourceRoute", {}),
        # Tunneling
        ("GRE-Tunnel", {}),
        ("IP-in-IP", {}),
        ("IPsec-ESP", {}),
        ("IPsec-AH", {}),
        # Routing protocols
        ("OSPF-Hello", {}),
        ("VRRP", {}),
    ]

    for proto, params in suite:
        try:
            p = {**params, "count": params.get("count", count)}
            result = dispatch_generate(proto, iface, p["count"], p)
            entry = add_history(result, "L3")
            results.append(entry)
        except Exception as e:
            results.append({"protocol": proto, "error": str(e)})
        time.sleep(0.05)

    return jsonify({"ok": True, "suite": "L3", "results": results})


@app.route("/api/suite/l7", methods=["POST"])
def api_suite_l7():
    """Run complete L7 test suite (TLS, HTTP/2, QUIC, DNS, HTTP)."""
    data = request.get_json(force=True) if request.data else {}
    iface = data.get("iface", DEFAULT_IFACE)
    count = min(data.get("count", 5), 100)
    results = []

    suite = [
        ("DNS-Query", {"qname": "test-l7.example.com"}),
        ("HTTP-GET", {"host": "test-l7.example.com", "path": "/health"}),
        ("HTTP-POST", {"host": "test-l7.example.com", "path": "/api/test",
                       "body": '{"suite":"l7"}'}),
        ("TLS-ClientHello", {"sni": "test-l7.example.com"}),
        ("TLS-MaliciousJA3", {}),
        ("HTTP2-Preface", {}),
        ("QUIC-Initial", {}),
    ]

    for proto, params in suite:
        try:
            p = {**params, "count": params.get("count", count)}
            result = dispatch_generate(proto, iface, p["count"], p)
            entry = add_history(result, "L7")
            results.append(entry)
        except Exception as e:
            results.append({"protocol": proto, "error": str(e)})
        time.sleep(0.05)

    return jsonify({"ok": True, "suite": "L7", "results": results})


@app.route("/api/suite/app", methods=["POST"])
def api_suite_app():
    """Run complete application protocol test suite.

    Generates traffic for email, file transfer, remote access, databases,
    messaging, VoIP, network management, and video streaming protocols.
    Tests nDPI classification and port-based heuristic identification.
    """
    data = request.get_json(force=True) if request.data else {}
    iface = data.get("iface", DEFAULT_IFACE)
    count = min(data.get("count", 3), 50)
    results = []

    suite = [
        # Email
        ("SMTP", {}),
        ("POP3", {}),
        ("IMAP", {}),
        # File transfer
        ("FTP", {}),
        # Remote access
        ("SSH", {}),
        ("Telnet", {}),
        ("RDP", {}),
        ("VNC", {}),
        # Databases
        ("MySQL", {}),
        ("PostgreSQL", {}),
        ("Redis", {}),
        ("MongoDB", {}),
        # Messaging
        ("MQTT", {}),
        ("AMQP", {}),
        # VoIP
        ("SIP", {}),
        # Network management
        ("NTP", {"count": min(count, 5)}),
        ("SNMP", {"count": min(count, 5)}),
        # Streaming
        ("RTSP", {}),
        ("HTTP-Video", {}),
        ("HTTP-Video-Response", {}),
        # Authentication
        ("Kerberos", {}),
        ("LDAP", {}),
    ]

    for proto, params in suite:
        try:
            p = {**params, "count": params.get("count", count)}
            result = dispatch_generate(proto, iface, p["count"], p)
            entry = add_history(result, "APP")
            results.append(entry)
        except Exception as e:
            results.append({"protocol": proto, "error": str(e)})
        time.sleep(0.05)

    return jsonify({"ok": True, "suite": "APP", "results": results})


@app.route("/api/suite/verify", methods=["POST"])
def api_suite_verify():
    """Run agent verification suite — checks all 22 implemented features."""
    data = request.get_json(force=True) if request.data else {}
    agent_url = data.get("agent_url", "http://127.0.0.1:7080")

    results = agent_verify.run_all(agent_url)
    passed = sum(1 for r in results if r.passed)
    total = len(results)

    items = []
    for r in results:
        items.append({
            "task_id": r.task_id,
            "task_name": r.task_name,
            "passed": r.passed,
            "message": r.message,
            "duration_ms": round(r.duration_ms, 2),
            "details": r.details,
        })

    return jsonify({
        "ok": True,
        "suite": "verify",
        "passed": passed,
        "total": total,
        "results": items,
        "report": agent_verify.format_report(results),
    })


@app.route("/api/suite/full", methods=["POST"])
def api_suite_full():
    """Run ALL suites: L2 + L3 + L7 + APP traffic generation then agent verification."""
    data = request.get_json(force=True) if request.data else {}
    iface = data.get("iface", DEFAULT_IFACE)
    count = min(data.get("count", 3), 50)
    agent_url = data.get("agent_url", "http://127.0.0.1:7080")
    all_results = {}

    # Phase 1: Generate traffic
    for suite_name, suite_fn in [("l2", api_suite_l2), ("l3", api_suite_l3),
                                  ("l7", api_suite_l7), ("app", api_suite_app)]:
        with app.test_request_context(
            "/api/suite/" + suite_name,
            method="POST",
            json={"iface": iface, "count": count},
        ):
            resp = suite_fn()
            all_results[suite_name] = json.loads(resp.get_data(as_text=True))

    # Phase 2: Wait for agent to process
    time.sleep(2)

    # Phase 3: Verify agent state
    verify_results = agent_verify.run_all(agent_url)
    passed = sum(1 for r in verify_results if r.passed)
    total = len(verify_results)

    all_results["verify"] = {
        "passed": passed,
        "total": total,
        "results": [
            {
                "task_id": r.task_id,
                "task_name": r.task_name,
                "passed": r.passed,
                "message": r.message,
                "duration_ms": round(r.duration_ms, 2),
            }
            for r in verify_results
        ],
        "report": agent_verify.format_report(verify_results),
    }

    return jsonify({"ok": True, "suite": "full", **all_results})


# ─── Dispatcher ────────────────────────────────────────────────────────────

L2_PROTOS = {
    "ARP-Request", "ARP-Reply", "ARP-Gratuitous", "ARP-Probe", "ARP-Spoof",
    "LLDP", "STP", "RARP", "VLAN", "Q-in-Q", "EAPOL-Start",
    "Broadcast-Storm", "MAC-Flood",
}

L7_PROTOS = {
    "TLS-ClientHello", "TLS-MaliciousJA3",
    "HTTP2-Preface", "QUIC-Initial",
    "DNS-Query", "HTTP-GET", "HTTP-POST",
}

APP_PROTOS = {
    "SMTP", "POP3", "IMAP",
    "FTP", "SSH", "Telnet", "RDP", "VNC",
    "MySQL", "PostgreSQL", "Redis", "MongoDB",
    "MQTT", "AMQP", "SIP",
    "NTP", "SNMP", "RTSP",
    "HTTP-Video", "HTTP-Video-Response",
    "Kerberos", "LDAP",
}


def dispatch_generate(proto: str, iface: str, count: int, params: dict):
    """Route protocol name to the appropriate generator function."""
    # L7
    if proto == "TLS-ClientHello":
        return l7.gen_tls_client_hello(iface, params.get("target"), count,
                                       params.get("sni", "example.com"),
                                       params.get("dst_port", 443))
    elif proto == "TLS-MaliciousJA3":
        return l7.gen_tls_malicious_ja3(iface, params.get("target"), count)
    elif proto == "HTTP2-Preface":
        return l7.gen_http2_preface(iface, params.get("target"), count,
                                    params.get("dst_port", 80))
    elif proto == "QUIC-Initial":
        return l7.gen_quic_initial(iface, params.get("target"), count)
    elif proto == "DNS-Query":
        return l7.gen_dns_query(iface, params.get("target"), count,
                                params.get("qname", "example.com"))
    elif proto == "HTTP-GET":
        return l7.gen_http_get(iface, params.get("target"), count,
                               params.get("host", "example.com"),
                               params.get("path", "/index.html"))
    elif proto == "HTTP-POST":
        return l7.gen_http_post(iface, params.get("target"), count,
                                params.get("host", "example.com"),
                                params.get("path", "/api/data"),
                                params.get("body", '{"key":"value"}'))
    # Application protocols
    elif proto == "SMTP":
        return appgen.gen_smtp(iface, params.get("target"), count)
    elif proto == "POP3":
        return appgen.gen_pop3(iface, params.get("target"), count)
    elif proto == "IMAP":
        return appgen.gen_imap(iface, params.get("target"), count)
    elif proto == "FTP":
        return appgen.gen_ftp(iface, params.get("target"), count)
    elif proto == "SSH":
        return appgen.gen_ssh(iface, params.get("target"), count)
    elif proto == "Telnet":
        return appgen.gen_telnet(iface, params.get("target"), count)
    elif proto == "RDP":
        return appgen.gen_rdp(iface, params.get("target"), count)
    elif proto == "VNC":
        return appgen.gen_vnc(iface, params.get("target"), count)
    elif proto == "MySQL":
        return appgen.gen_mysql(iface, params.get("target"), count)
    elif proto == "PostgreSQL":
        return appgen.gen_postgresql(iface, params.get("target"), count)
    elif proto == "Redis":
        return appgen.gen_redis(iface, params.get("target"), count)
    elif proto == "MongoDB":
        return appgen.gen_mongodb(iface, params.get("target"), count)
    elif proto == "MQTT":
        return appgen.gen_mqtt(iface, params.get("target"), count)
    elif proto == "AMQP":
        return appgen.gen_amqp(iface, params.get("target"), count)
    elif proto == "SIP":
        return appgen.gen_sip(iface, params.get("target"), count)
    elif proto == "NTP":
        return appgen.gen_ntp(iface, params.get("target"), count)
    elif proto == "SNMP":
        return appgen.gen_snmp(iface, params.get("target"), count)
    elif proto == "RTSP":
        return appgen.gen_rtsp(iface, params.get("target"), count)
    elif proto == "HTTP-Video":
        return appgen.gen_http_video(iface, params.get("target"), count)
    elif proto == "HTTP-Video-Response":
        return appgen.gen_http_video_response(iface, params.get("target"), count)
    elif proto == "Kerberos":
        return appgen.gen_kerberos(iface, params.get("target"), count)
    elif proto == "LDAP":
        return appgen.gen_ldap(iface, params.get("target"), count)
    # L2
    if proto == "ARP-Request":
        return l2.gen_arp_request(iface, params.get("target_ip"), count)
    elif proto == "ARP-Reply":
        return l2.gen_arp_reply(iface, params.get("target_ip"), count)
    elif proto == "ARP-Gratuitous":
        return l2.gen_arp_gratuitous(iface, count)
    elif proto == "ARP-Probe":
        return l2.gen_arp_probe(iface, params.get("probe_ip"), count)
    elif proto == "ARP-Spoof":
        victim = params.get("victim_ip", "192.168.1.100")
        return l2.gen_arp_spoof(iface, victim, params.get("gateway_ip"), count)
    elif proto == "LLDP":
        return l2.gen_lldp(iface, count, params.get("system_name", "TrafficTester"))
    elif proto == "STP":
        return l2.gen_stp(iface, count, params.get("root_priority", 32768),
                          params.get("bridge_priority", 32768))
    elif proto == "RARP":
        return l2.gen_rarp(iface, count)
    elif proto == "VLAN":
        return l2.gen_vlan_tagged(iface, params.get("vlan_id", 100), count)
    elif proto == "Q-in-Q":
        return l2.gen_qinq(iface, params.get("outer_vlan", 100),
                           params.get("inner_vlan", 200), count)
    elif proto == "EAPOL-Start":
        return l2.gen_eapol_start(iface, count)
    elif proto == "Broadcast-Storm":
        return l2.gen_broadcast_storm(iface, count, params.get("pps", 500))
    elif proto == "MAC-Flood":
        return l2.gen_mac_flood(iface, count)
    # L3
    elif proto == "ICMP-Echo":
        return l3.gen_icmp_echo(iface, params.get("target"), count,
                                params.get("size", 64))
    elif proto == "ICMP-Unreachable":
        return l3.gen_icmp_unreachable(iface, params.get("target"), count,
                                       params.get("code", 3))
    elif proto == "ICMP-Redirect":
        return l3.gen_icmp_redirect(iface, params.get("target"),
                                    params.get("redirect_to"), count)
    elif proto == "ICMP-Timestamp":
        return l3.gen_icmp_timestamp(iface, params.get("target"), count)
    elif proto == "ICMPv6-Echo":
        return l3.gen_icmpv6_echo(iface, params.get("target", "::1"), count)
    elif proto == "ICMPv6-NS":
        return l3.gen_icmpv6_ns(iface, params.get("target_ip", "fe80::1"), count)
    elif proto == "IGMP-Query":
        return l3.gen_igmp_query(iface, count)
    elif proto == "IGMP-Report":
        return l3.gen_igmp_report(iface, params.get("group", "239.1.1.1"), count)
    elif proto == "IGMP-Leave":
        return l3.gen_igmp_leave(iface, params.get("group", "239.1.1.1"), count)
    elif proto == "IP-Fragment":
        return l3.gen_ip_fragments(iface, params.get("target"), count,
                                   params.get("frag_size", 8))
    elif proto == "IP-Overlap-Frag":
        return l3.gen_ip_overlapping_fragments(iface, params.get("target"), count)
    elif proto == "TTL-Sweep":
        return l3.gen_ttl_sweep(iface, params.get("target"),
                                params.get("max_ttl", 10))
    elif proto == "DHCP-Discover":
        return l3.gen_dhcp_discover(iface, count)
    elif proto == "IP-SourceRoute":
        return l3.gen_ip_source_route(iface, params.get("target"), count)
    # IPv6
    elif proto == "IPv6-Traffic":
        return l3.gen_ipv6_traffic(iface, params.get("target", "ff02::1"), count)
    elif proto == "IPv6-TCP-SYN":
        return l3.gen_ipv6_tcp(iface, params.get("target", "ff02::1"), count)
    elif proto == "ICMPv6-RA":
        return l3.gen_icmpv6_ra(iface, params.get("prefix", "2001:db8:dead::"), count)
    elif proto == "ICMPv6-RS":
        return l3.gen_icmpv6_rs(iface, count)
    elif proto == "ICMPv6-NA":
        return l3.gen_icmpv6_na(iface, params.get("target_ip", "fe80::1"), count)
    elif proto == "IPv6-DAD":
        return l3.gen_ipv6_dad(iface, params.get("target_ip", "fe80::dead:beef"), count)
    elif proto == "IPv6-Fragment":
        return l3.gen_ipv6_ext_fragment(iface, params.get("target", "ff02::1"), count)
    elif proto == "IPv6-ExtRouting":
        return l3.gen_ipv6_ext_routing(iface, params.get("target", "ff02::1"), count)
    elif proto == "IPv6-ExtHopByHop":
        return l3.gen_ipv6_ext_hopbyhop(iface, params.get("target", "ff02::1"), count)
    elif proto == "IPv6-ExtDest":
        return l3.gen_ipv6_ext_destination(iface, params.get("target", "ff02::1"), count)
    elif proto == "IPv6-ExtChain":
        return l3.gen_ipv6_ext_chain(iface, params.get("target", "ff02::1"), count)
    elif proto == "IPv6-HopLimit-Sweep":
        return l3.gen_ipv6_hlim_sweep(iface, params.get("target", "2001:4860:4860::8888"),
                                      params.get("max_hlim", 10))
    # Tunneling
    elif proto == "GRE-Tunnel":
        return l3.gen_gre_tunnel(iface, params.get("target"), count)
    elif proto == "IP-in-IP":
        return l3.gen_ipip_tunnel(iface, params.get("target"), count)
    elif proto == "IPsec-ESP":
        return l3.gen_ipsec_esp(iface, params.get("target"), count)
    elif proto == "IPsec-AH":
        return l3.gen_ipsec_ah(iface, params.get("target"), count)
    # Routing
    elif proto == "OSPF-Hello":
        return l3.gen_ospf_hello(iface, count)
    elif proto == "VRRP":
        return l3.gen_vrrp(iface, params.get("vrid", 1), params.get("priority", 100), count)
    else:
        raise ValueError(f"Unknown protocol: {proto}")


# ─── PCAP Replay ──────────────────────────────────────────────────────────


@app.route("/api/pcap/list")
def api_pcap_list():
    """List available PCAP files in the pcaps/ directory."""
    return jsonify({"files": pcap_replay.list_pcaps(), "pcap_dir": str(pcap_replay.PCAP_DIR)})


@app.route("/api/pcap/upload", methods=["POST"])
def api_pcap_upload():
    """Upload a PCAP file. Multipart form: file=<pcap>."""
    if "file" not in request.files:
        return jsonify({"error": "no file field in request"}), 400
    f = request.files["file"]
    if not f.filename:
        return jsonify({"error": "empty filename"}), 400
    # Sanitize filename
    safe_name = "".join(c for c in f.filename if c.isalnum() or c in ".-_ ").strip()
    if not safe_name.lower().endswith(('.pcap', '.pcapng', '.cap')):
        safe_name += '.pcap'
    dest = pcap_replay.PCAP_DIR / safe_name
    f.save(str(dest))
    return jsonify({"ok": True, "filename": safe_name, "size": dest.stat().st_size})


@app.route("/api/pcap/replay", methods=["POST"])
def api_pcap_replay():
    """
    Replay a PCAP file.
    Body: {filename, iface?, speed?, topspeed?, loop?, limit?}
    """
    data = request.get_json(force=True)
    filename = data.get("filename", "")
    if not filename:
        return jsonify({"error": "filename required"}), 400

    iface = data.get("iface", DEFAULT_IFACE)
    speed = float(data.get("speed", 1.0))
    topspeed = bool(data.get("topspeed", False))
    loop = int(data.get("loop", 1))
    limit = int(data.get("limit", 0))

    result = pcap_replay.replay_pcap(
        filename=filename,
        iface=iface,
        speed=speed,
        topspeed=topspeed,
        loop=loop,
        limit=limit,
    )

    entry = add_history(result, "PCAP")
    entry["filename"] = result.filename
    entry["file_size"] = result.file_size

    if result.errors:
        return jsonify({"ok": False, "result": entry, "errors": result.errors}), 500
    return jsonify({"ok": True, "result": entry})


@app.route("/api/pcap/delete", methods=["POST"])
def api_pcap_delete():
    """Delete a PCAP file. Body: {filename}."""
    data = request.get_json(force=True)
    filename = data.get("filename", "")
    if not filename:
        return jsonify({"error": "filename required"}), 400
    filepath = pcap_replay.PCAP_DIR / filename
    if not filepath.exists():
        return jsonify({"error": "file not found"}), 404
    filepath.unlink()
    return jsonify({"ok": True, "deleted": filename})


# ─── Main ──────────────────────────────────────────────────────────────────

if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="SiteGuard Traffic Tester")
    parser.add_argument("--port", type=int, default=8900, help="HTTP port")
    parser.add_argument("--host", default="0.0.0.0", help="Bind address")
    parser.add_argument("--iface", default="eth0", help="Default network interface")
    args = parser.parse_args()

    DEFAULT_IFACE = args.iface
    print(f"Traffic Tester starting on http://{args.host}:{args.port}")
    print(f"   Default interface: {DEFAULT_IFACE}")
    print(f"   L2 protocols: {len(L2_PROTOS)}")
    print(f"   L3 protocols: 30")
    print(f"   L7 protocols: {len(L7_PROTOS)}")
    print(f"   APP protocols: {len(APP_PROTOS)}")
    print(f"   PCAP directory: {pcap_replay.PCAP_DIR}")
    app.run(host=args.host, port=args.port, debug=False)
