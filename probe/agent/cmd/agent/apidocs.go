package main

import (
	"fmt"
	"net/http"
)

// apiDocsHandler serves a self-contained API reference page.
func apiDocsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, apiDocsHTML)
	}
}

const apiDocsHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>NetSentry API Reference</title>
<style>
*{margin:0;padding:0;box-sizing:border-box}
body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;background:#f5f7fa;color:#303133;line-height:1.6}
.container{max-width:1200px;margin:0 auto;padding:24px 20px}
h1{font-size:28px;font-weight:700;margin-bottom:8px;color:#1d2129}
.subtitle{color:#606266;margin-bottom:32px;font-size:15px}
.section{margin-bottom:36px}
.section-title{font-size:18px;font-weight:700;color:#1d2129;margin-bottom:16px;padding-bottom:8px;border-bottom:2px solid #e8e8e8}
.endpoint{background:#fff;border:1px solid #e8e8e8;border-radius:8px;margin-bottom:12px;overflow:hidden;box-shadow:0 1px 3px rgba(0,0,0,.04)}
.ep-header{display:flex;align-items:center;gap:12px;padding:14px 20px;cursor:pointer;user-select:none}
.ep-header:hover{background:#fafafa}
.ep-method{display:inline-block;padding:3px 10px;border-radius:4px;font-size:12px;font-weight:700;color:#fff;min-width:50px;text-align:center}
.ep-method.get{background:#52c41a}
.ep-method.post{background:#1890ff}
.ep-path{font-family:"SF Mono",Menlo,monospace;font-size:14px;font-weight:600;color:#303133}
.ep-desc{color:#606266;font-size:13px;margin-left:auto}
.ep-body{padding:0 20px 16px;border-top:1px solid #f0f0f0;display:none}
.ep-body.open{display:block}
.ep-section-label{font-size:12px;font-weight:700;color:#909399;text-transform:uppercase;margin:14px 0 6px;letter-spacing:.5px}
.ep-params{width:100%;border-collapse:collapse;font-size:13px;margin-bottom:8px}
.ep-params th{text-align:left;padding:6px 10px;background:#fafafa;color:#606266;font-weight:600;border-bottom:1px solid #ebeef5}
.ep-params td{padding:6px 10px;border-bottom:1px solid #f5f5f5;color:#303133}
.ep-params td:first-child{font-family:monospace;font-weight:600;color:#1890ff}
pre.example{background:#1d2129;color:#e6e6e6;border-radius:6px;padding:14px 18px;font-size:13px;line-height:1.5;overflow-x:auto;margin:6px 0}
pre.example .k{color:#7ec699}
pre.example .n{color:#f9c859}
pre.example .s{color:#cc99cd}
.try-btn{display:inline-block;padding:4px 12px;border:1px solid #1890ff;color:#1890ff;border-radius:4px;font-size:12px;cursor:pointer;background:none;margin:8px 0}
.try-btn:hover{background:#1890ff;color:#fff}
.tag{display:inline-block;padding:1px 6px;border-radius:3px;font-size:11px;font-weight:600;margin-left:6px}
.tag-live{background:#f6ffed;color:#52c41a;border:1px solid #b7eb8f}
.tag-ch{background:#fff7e6;color:#fa8c16;border:1px solid #ffd591}
#output{background:#1d2129;color:#e6e6e6;border-radius:6px;padding:14px 18px;font-size:13px;line-height:1.5;overflow-x:auto;max-height:400px;display:none;margin-top:12px;white-space:pre-wrap}
</style>
</head>
<body>
<div class="container">
<h1>NetSentry API Reference</h1>
<p class="subtitle">All endpoints return JSON. Base URL: <code>http://&lt;agent-host&gt;:7080</code></p>

<div class="section">
<div class="section-title">System</div>

<div class="endpoint" data-url="/health">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/health</span>
<span class="ep-desc">Health check</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Response</div>
<pre class="example">{ <span class="k">"status"</span>: <span class="s">"ok"</span> }</pre>
<button class="try-btn" onclick="tryAPI('/health')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/version">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/version</span>
<span class="ep-desc">Agent version</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Response</div>
<pre class="example">{ <span class="k">"version"</span>: <span class="s">"v1.5.0"</span>, <span class="k">"build"</span>: <span class="s">"..."</span> }</pre>
<button class="try-btn" onclick="tryAPI('/version')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/system-info">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/system-info</span>
<span class="ep-desc">System information (hostname, OS, CPU, memory, network interfaces)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Response fields</div>
<table class="ep-params">
<tr><th>Field</th><th>Type</th><th>Description</th></tr>
<tr><td>hostname</td><td>string</td><td>Machine hostname</td></tr>
<tr><td>os</td><td>string</td><td>OS description</td></tr>
<tr><td>cpu_model</td><td>string</td><td>CPU model name</td></tr>
<tr><td>cpu_cores</td><td>number</td><td>Number of CPU cores</td></tr>
<tr><td>memory_total</td><td>number</td><td>Total memory (bytes)</td></tr>
<tr><td>memory_used</td><td>number</td><td>Used memory (bytes)</td></tr>
<tr><td>interfaces</td><td>array</td><td>Network interfaces with name, ip, mac, speed</td></tr>
<tr><td>version</td><td>string</td><td>Software version</td></tr>
</table>
<button class="try-btn" onclick="tryAPI('/system-info')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/stats">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/stats</span>
<span class="ep-desc">Runtime statistics (packets, flows, protocol counters, latency, loss)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Key response fields</div>
<table class="ep-params">
<tr><th>Field</th><th>Type</th><th>Description</th></tr>
<tr><td>packets</td><td>uint64</td><td>Total packets processed</td></tr>
<tr><td>bytes</td><td>uint64</td><td>Total bytes processed</td></tr>
<tr><td>flows</td><td>uint64</td><td>Total flows created</td></tr>
<tr><td>capture_flow_count</td><td>uint64</td><td>Current active flow count</td></tr>
<tr><td>tcp_packets</td><td>uint64</td><td>TCP packets seen</td></tr>
<tr><td>udp_packets</td><td>uint64</td><td>UDP packets seen</td></tr>
<tr><td>icmp_packets</td><td>uint64</td><td>ICMP packets seen</td></tr>
<tr><td>avg_latency</td><td>float64</td><td>Rolling avg TCP connect latency (ms)</td></tr>
<tr><td>loss_rate</td><td>float64</td><td>IPC drop rate (0..1)</td></tr>
<tr><td>syn_count</td><td>uint64</td><td>TCP SYN packets</td></tr>
<tr><td>synack_count</td><td>uint64</td><td>TCP SYN-ACK packets</td></tr>
<tr><td>dns_parsed</td><td>uint64</td><td>DNS sessions parsed</td></tr>
<tr><td>http_parsed</td><td>uint64</td><td>HTTP sessions parsed</td></tr>
<tr><td>tls_parsed</td><td>uint64</td><td>TLS sessions parsed</td></tr>
<tr><td>ipc_drop_rate</td><td>float64</td><td>IPC ring buffer drop rate</td></tr>
</table>
<button class="try-btn" onclick="tryAPI('/stats')">Try it</button>
</div>
</div>
</div>

<div class="section">
<div class="section-title">Traffic Statistics</div>

<div class="endpoint" data-url="/traffic/bandwidth?seconds=60">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/traffic/bandwidth</span>
<span class="ep-desc">Per-second bandwidth samples (bytes_in, bytes_out, pkts_in, pkts_out)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Query parameters</div>
<table class="ep-params">
<tr><th>Param</th><th>Type</th><th>Default</th><th>Description</th></tr>
<tr><td>seconds</td><td>int</td><td>60</td><td>Number of seconds of history to return (max 300)</td></tr>
</table>
<div class="ep-section-label">Response (array)</div>
<pre class="example">[
  { <span class="k">"ts"</span>: <span class="s">"2026-07-08T08:15:10+08:00"</span>,
    <span class="k">"bytes_in"</span>: <span class="n">1234567</span>,
    <span class="k">"bytes_out"</span>: <span class="n">456789</span>,
    <span class="k">"pkts_in"</span>: <span class="n">1200</span>,
    <span class="k">"pkts_out"</span>: <span class="n">800</span> }
]</pre>
<button class="try-btn" onclick="tryAPI('/traffic/bandwidth?seconds=10')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/traffic/bandwidth-by-category?seconds=60">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/traffic/bandwidth-by-category</span>
<span class="ep-desc">Per-category bandwidth time series (nDPI protocol groups)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Query parameters</div>
<table class="ep-params">
<tr><th>Param</th><th>Type</th><th>Default</th><th>Description</th></tr>
<tr><td>seconds</td><td>int</td><td>60</td><td>Number of seconds of history (max 300)</td></tr>
</table>
<div class="ep-section-label">Response</div>
<pre class="example">{
  <span class="k">"categories"</span>: [{ <span class="k">"key"</span>: <span class="s">"Web"</span>, <span class="k">"label"</span>: <span class="s">"Web"</span>, <span class="k">"color"</span>: <span class="s">"#5470c6"</span> }],
  <span class="k">"series"</span>: { <span class="s">"Web"</span>: [{ <span class="k">"ts"</span>: <span class="s">"..."</span>, <span class="k">"value"</span>: <span class="n">1234</span> }] },
  <span class="k">"pkt_series"</span>: { ... },
  <span class="k">"conn_series"</span>: { ... }
}</pre>
<button class="try-btn" onclick="tryAPI('/traffic/bandwidth-by-category?seconds=10')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/traffic/key-protocols?proto=TCP&seconds=60">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/traffic/key-protocols</span>
<span class="ep-desc">Per-protocol latency, PPS, distribution, and quality analysis</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Parameters</div>
<table class="ep-params">
<tr><th>Param</th><th>Type</th><th>Default</th><th>Description</th></tr>
<tr><td>proto</td><td>string</td><td>TCP</td><td>Protocol: TCP, DNS, HTTP, HTTPS</td></tr>
<tr><td>seconds</td><td>int</td><td>300</td><td>Number of seconds of history (max 300)</td></tr>
</table>
<div class="ep-section-label">Response</div>
<table class="ep-params">
<tr><th>Field</th><th>Type</th><th>Description</th></tr>
<tr><td>protocol</td><td>string</td><td>Protocol name</td></tr>
<tr><td>samples</td><td>array</td><td>Per-second data: ts, client_latency_ms, server_latency_ms, avg_latency_ms, pps</td></tr>
<tr><td>client_latency_dist</td><td>object</td><td>Client latency distribution buckets (e.g. "≤1ms": 42, "1-10ms": 156)</td></tr>
<tr><td>server_latency_dist</td><td>object</td><td>Server latency distribution buckets</td></tr>
<tr><td>poor_sources</td><td>array</td><td>Top 10 high-latency sources: ip, requests, failures, avg_latency_ms</td></tr>
<tr><td>poor_destinations</td><td>array</td><td>Top 10 high-latency destinations: ip, requests, failures, avg_latency_ms</td></tr>
</table>
<pre class="example">{
  <span class="k">"protocol"</span>: "TCP",
  <span class="k">"samples"</span>: [{"ts":"...","client_latency_ms":2.3,"server_latency_ms":0,"avg_latency_ms":2.3,"pps":1024}],
  <span class="k">"client_latency_dist"</span>: {"≤1ms":12,"1-10ms":89,"10-50ms":34},
  <span class="k">"server_latency_dist"</span>: {},
  <span class="k">"poor_sources"</span>: [{"ip":"10.0.0.5","requests":50,"failures":3,"avg_latency_ms":145.2}],
  <span class="k">"poor_destinations"</span>: [{"ip":"203.0.113.1","requests":30,"failures":0,"avg_latency_ms":220.5}]
}</pre>
<button class="try-btn" onclick="tryAPI('/traffic/key-protocols?proto=TCP&seconds=60')">Try TCP</button>
<button class="try-btn" onclick="tryAPI('/traffic/key-protocols?proto=DNS&seconds=60')">Try DNS</button>
<button class="try-btn" onclick="tryAPI('/traffic/key-protocols?proto=HTTP&seconds=60')">Try HTTP</button>
</div>
</div>

<div class="endpoint" data-url="/traffic/online-users">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/traffic/online-users</span>
<span class="ep-desc">Currently active users (unique IPs with recent traffic)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Response (array)</div>
<table class="ep-params">
<tr><th>Field</th><th>Type</th><th>Description</th></tr>
<tr><td>ip</td><td>string</td><td>User IP address</td></tr>
<tr><td>mac</td><td>string</td><td>MAC address</td></tr>
<tr><td>bytes</td><td>uint64</td><td>Total bytes transferred</td></tr>
<tr><td>packets</td><td>uint64</td><td>Total packets</td></tr>
<tr><td>sessions</td><td>uint64</td><td>Number of sessions</td></tr>
<tr><td>first_seen</td><td>string</td><td>First seen timestamp (RFC3339)</td></tr>
<tr><td>last_seen</td><td>string</td><td>Last activity timestamp (RFC3339)</td></tr>
</table>
<button class="try-btn" onclick="tryAPI('/traffic/online-users')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/traffic/top-apps?n=20">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/traffic/top-apps</span>
<span class="ep-desc">Top applications by traffic volume (nDPI classified)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Query parameters</div>
<table class="ep-params">
<tr><th>Param</th><th>Type</th><th>Default</th><th>Description</th></tr>
<tr><td>n</td><td>int</td><td>20</td><td>Number of top entries to return</td></tr>
</table>
<div class="ep-section-label">Response (array)</div>
<pre class="example">[
  { <span class="k">"key"</span>: <span class="s">"TLS"</span>,
    <span class="k">"bytes"</span>: <span class="n">663880339758</span>,
    <span class="k">"packets"</span>: <span class="n">1122910815</span>,
    <span class="k">"sessions"</span>: <span class="n">745962</span>,
    <span class="k">"last_seen"</span>: <span class="s">"2026-07-08T08:18:59+08:00"</span> }
]</pre>
<button class="try-btn" onclick="tryAPI('/traffic/top-apps?n=5')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/traffic/top-connections?n=20">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/traffic/top-connections</span>
<span class="ep-desc">Top connections by traffic volume</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Query parameters</div>
<table class="ep-params">
<tr><th>Param</th><th>Type</th><th>Default</th><th>Description</th></tr>
<tr><td>n</td><td>int</td><td>20</td><td>Number of top entries to return</td></tr>
</table>
<div class="ep-section-label">Response (array)</div>
<pre class="example">[
  { <span class="k">"key"</span>: <span class="s">"172.19.108.186:22&#x2192;59.66.113.232:57702"</span>,
    <span class="k">"bytes"</span>: <span class="n">2300002214472</span>,
    <span class="k">"packets"</span>: <span class="n">1948427964</span>,
    <span class="k">"sessions"</span>: <span class="n">1773</span>,
    <span class="k">"last_seen"</span>: <span class="s">"2026-07-08T08:18:59+08:00"</span> }
]</pre>
<button class="try-btn" onclick="tryAPI('/traffic/top-connections?n=5')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/traffic/top-domains?n=20">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/traffic/top-domains</span>
<span class="ep-desc">Top domains by session count</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Query parameters</div>
<table class="ep-params">
<tr><th>Param</th><th>Type</th><th>Default</th><th>Description</th></tr>
<tr><td>n</td><td>int</td><td>20</td><td>Number of top entries to return</td></tr>
</table>
<div class="ep-section-label">Response (array)</div>
<pre class="example">[
  { <span class="k">"key"</span>: <span class="s">"openssl.nodesni.com"</span>,
    <span class="k">"bytes"</span>: <span class="n">2004992821</span>,
    <span class="k">"packets"</span>: <span class="n">23358198</span>,
    <span class="k">"sessions"</span>: <span class="n">63557</span>,
    <span class="k">"last_seen"</span>: <span class="s">"2026-07-08T08:19:18+08:00"</span> }
]</pre>
<button class="try-btn" onclick="tryAPI('/traffic/top-domains?n=5')">Try it</button>
</div>
</div>
</div>

<div class="section">
<div class="section-title">Protocol Analysis</div>

<div class="endpoint" data-url="/ndpi/named">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/ndpi/named</span>
<span class="ep-desc">nDPI protocol classification (with human-readable names)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Response</div>
<pre class="example">{
  <span class="k">"protocols"</span>: [
    { <span class="k">"master"</span>: <span class="n">0</span>, <span class="k">"app"</span>: <span class="n">91</span>,
      <span class="k">"master_name"</span>: <span class="s">""</span>, <span class="k">"app_name"</span>: <span class="s">"TLS"</span>,
      <span class="k">"count"</span>: <span class="n">14571</span> }
  ]
}</pre>
<button class="try-btn" onclick="tryAPI('/ndpi/named')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/ndpi">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/ndpi</span>
<span class="ep-desc">Raw nDPI protocol histogram (numeric IDs)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/ndpi')">Try it</button>
</div>
</div>
</div>

<div class="section">
<div class="section-title">Session Data</div>

<div class="endpoint" data-url="/recent/flows?limit=10">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/recent/flows</span>
<span class="ep-desc">Recent IP flows (in-memory ring buffer)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Query parameters</div>
<table class="ep-params">
<tr><th>Param</th><th>Type</th><th>Default</th><th>Description</th></tr>
<tr><td>limit</td><td>int</td><td>100</td><td>Max entries to return</td></tr>
</table>
<button class="try-btn" onclick="tryAPI('/recent/flows?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/recent/dns?limit=10">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/recent/dns</span>
<span class="ep-desc">Recent DNS sessions</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/recent/dns?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/recent/http?limit=10">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/recent/http</span>
<span class="ep-desc">Recent HTTP sessions</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/recent/http?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/recent/tls?limit=10">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/recent/tls</span>
<span class="ep-desc">Recent TLS sessions (with JA3, SNI, certificate info)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/recent/tls?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/recent/icmp?limit=10">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/recent/icmp</span>
<span class="ep-desc">Recent ICMP sessions</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/recent/icmp?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/recent/alerts?limit=10">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/recent/alerts</span>
<span class="ep-desc">Recent alerts</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/recent/alerts?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/recent/l2events?limit=10">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/recent/l2events</span>
<span class="ep-desc">Recent L2 events (ARP, LLDP, STP etc.)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/recent/l2events?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/recent/dns_transactions?limit=10">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/recent/dns_transactions</span>
<span class="ep-desc">Recent DNS transactions (query + response paired)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/recent/dns_transactions?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/recent/http_transactions?limit=10">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/recent/http_transactions</span>
<span class="ep-desc">Recent HTTP transactions (request + response paired)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/recent/http_transactions?limit=3')">Try it</button>
</div>
</div>
</div>

<div class="section">
<div class="section-title">Security &amp; Intelligence</div>

<div class="endpoint" data-url="/alert/limiter">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/alert/limiter</span>
<span class="ep-desc">Alert rate limiter stats (admitted, suppressed, swept, live)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/alert/limiter')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/api/vpn/detections">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/api/vpn/detections</span>
<span class="ep-desc">VPN/Proxy/Anonymizer detections</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/api/vpn/detections')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/api/vpn/stats">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/api/vpn/stats</span>
<span class="ep-desc">VPN detection engine stats</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/api/vpn/stats')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/intel/hits">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/intel/hits</span>
<span class="ep-desc">Threat intelligence lookup hits</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/intel/hits')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/api/ip/lookup?ip=8.8.8.8">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/api/ip/lookup</span>
<span class="ep-desc">IP address geolocation &amp; ASN lookup</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Query parameters</div>
<table class="ep-params">
<tr><th>Param</th><th>Type</th><th>Description</th></tr>
<tr><td>ip</td><td>string</td><td>IP address to look up</td></tr>
</table>
<button class="try-btn" onclick="tryAPI('/api/ip/lookup?ip=8.8.8.8')">Try it</button>
</div>
</div>
</div>

<div class="section">
<div class="section-title">PCAP &amp; Forensics</div>

<div class="endpoint" data-url="/pcap/stats">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/pcap/stats</span>
<span class="ep-desc">PCAP storage statistics</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/pcap/stats')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/pcap/files">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/pcap/files</span>
<span class="ep-desc">List stored PCAP segment files</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/pcap/files')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/store/stats">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/store/stats</span>
<span class="ep-desc">Persistence layer counters (pushed, dropped, inserted)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/store/stats')">Try it</button>
</div>
</div>
</div>

<div class="section">
<div class="section-title">History (ClickHouse-backed)</div>

<div class="endpoint" data-url="/history/flows">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/history/flows</span>
<span class="ep-desc">Historical flows (requires ClickHouse)</span>
<span class="tag tag-ch">ClickHouse</span>
</div>
<div class="ep-body">
<div class="ep-section-label">Query parameters</div>
<table class="ep-params">
<tr><th>Param</th><th>Type</th><th>Description</th></tr>
<tr><td>since</td><td>string</td><td>Start time (RFC3339)</td></tr>
<tr><td>until</td><td>string</td><td>End time (RFC3339)</td></tr>
<tr><td>q</td><td>string</td><td>Free-text filter</td></tr>
<tr><td>limit</td><td>int</td><td>Max rows</td></tr>
<tr><td>offset</td><td>int</td><td>Pagination offset</td></tr>
</table>
<button class="try-btn" onclick="tryAPI('/history/flows?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/history/dns_transactions">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/history/dns_transactions</span>
<span class="ep-desc">Historical DNS transactions</span>
<span class="tag tag-ch">ClickHouse</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/history/dns_transactions?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/history/http_transactions">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/history/http_transactions</span>
<span class="ep-desc">Historical HTTP transactions</span>
<span class="tag tag-ch">ClickHouse</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/history/http_transactions?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/history/alerts">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/history/alerts</span>
<span class="ep-desc">Historical alerts</span>
<span class="tag tag-ch">ClickHouse</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/history/alerts?limit=3')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/history/hunt">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/history/hunt</span>
<span class="ep-desc">Forensic Hunt: field-filtered session_flows search</span>
<span class="tag tag-ch">ClickHouse</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/history/hunt?limit=3')">Try it</button>
</div>
</div>
</div>

<div class="section">
<div class="section-title">Configuration</div>

<div class="endpoint" data-url="/api/config">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/api/config</span>
<span class="ep-desc">Get current agent configuration (JSON)</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/api/config')">Try it</button>
</div>
</div>

<div class="endpoint" data-url="/api/config/yaml">
<div class="ep-header" onclick="toggle(this)">
<span class="ep-method get">GET</span>
<span class="ep-path">/api/config/yaml</span>
<span class="ep-desc">Get raw YAML configuration file</span>
<span class="tag tag-live">Live</span>
</div>
<div class="ep-body">
<button class="try-btn" onclick="tryAPI('/api/config/yaml')">Try it</button>
</div>
</div>
</div>

<div id="output"></div>
</div>

<script>
function toggle(header) {
  const body = header.nextElementSibling
  body.classList.toggle('open')
}
async function tryAPI(url) {
  const out = document.getElementById('output')
  out.style.display = 'block'
  out.textContent = 'Loading...'
  try {
    const resp = await fetch(url)
    const ct = resp.headers.get('content-type') || ''
    if (ct.includes('json')) {
      const data = await resp.json()
      out.textContent = JSON.stringify(data, null, 2)
    } else {
      out.textContent = await resp.text()
    }
  } catch (e) {
    out.textContent = 'Error: ' + e.message
  }
  out.scrollIntoView({ behavior: 'smooth' })
}
</script>
</body>
</html>`
