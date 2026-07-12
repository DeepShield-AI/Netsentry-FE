package model

import (
	"time"
)

// Packet represents a raw captured packet
// 原始数据包
type Packet struct {
	ID         int64     `json:"id"`
	Timestamp  time.Time `json:"timestamp" ts_type:"string"`
	Length     int       `json:"length"`
	CaptureLen int       `json:"capture_len"`
	SrcIP      string    `json:"src_ip"`
	DstIP      string    `json:"dst_ip"`
	SrcPort    uint16    `json:"src_port"`
	DstPort    uint16    `json:"dst_port"`
	Protocol   string    `json:"protocol"`   // TCP, UDP, ICMP, etc.
	Data       []byte    `json:"-"`          // Raw packet data
	LayerInfo  string    `json:"layer_info"` // Layer summary

	// 进程关联信息 (100%准确方案)
	ProcessPID  int32  `json:"process_pid,omitempty"`
	ProcessName string `json:"process_name,omitempty"`
	ProcessExe  string `json:"process_exe,omitempty"`
}

// FiveTuple represents the 5-tuple for session identification
// 五元组
type FiveTuple struct {
	SrcIP    string `json:"src_ip"`
	DstIP    string `json:"dst_ip"`
	SrcPort  uint16 `json:"src_port"`
	DstPort  uint16 `json:"dst_port"`
	Protocol string `json:"protocol"`
}

// String returns a string representation of the 5-tuple
func (ft FiveTuple) String() string {
	return ft.SrcIP + ":" + ft.DstIP + ":" + ft.Protocol
}

// Session represents a parsed protocol session
// 会话（派生数据）
type Session struct {
	ID          int64     `json:"id"`
	Timestamp   time.Time `json:"timestamp" ts_type:"string"`
	FiveTuple   FiveTuple `json:"five_tuple"`
	Type        string    `json:"type"`                   // DNS, HTTP, ICMP, TLS
	Domain      string    `json:"domain,omitempty"`       // For DNS/HTTP
	QueryType   string    `json:"query_type,omitempty"`   // For DNS
	ResponseIP  string    `json:"response_ip,omitempty"`  // For DNS — first answer (back-compat)
	ResponseIPs []string  `json:"response_ips,omitempty"` // For DNS — all A/AAAA answers

	// DNS correlation fields (populated by ParseDNS; not persisted to CH).
	// Used by the DNS correlator to pair queries with responses on a
	// (5-tuple, txid) key.
	DNSTxID     uint16 `json:"-"`
	DNSIsResp   bool   `json:"-"`
	DNSRcode    int    `json:"-"`
	Method      string `json:"method,omitempty"`       // For HTTP
	Path        string `json:"path,omitempty"`         // For HTTP
	StatusCode  int    `json:"status_code,omitempty"`  // For HTTP
	Host        string `json:"host,omitempty"`         // For HTTP
	UserAgent   string `json:"user_agent,omitempty"`   // For HTTP
	ContentType string `json:"content_type,omitempty"` // For HTTP
	PostData    string `json:"post_data,omitempty"`    // For HTTP POST
	SNI         string `json:"sni,omitempty"`          // For TLS Client Hello
	JA3         string `json:"ja3,omitempty"`          // For TLS Client Hello (MD5)
	CertSHA1    string `json:"cert_sha1,omitempty"`    // For TLS Certificate (server-side)

	// TLS deep params (M2). TLSVersion/ALPN come from whichever handshake
	// message we saw (Client Hello = proposed; Server Hello = negotiated,
	// only visible pre-TLS1.3-encryption). JA3S is the server-hello
	// fingerprint (JA3 client-side counterpart). Cert* fields require the
	// Certificate message's leaf cert DER, parsed via x509.
	TLSVersion     string    `json:"tls_version,omitempty"`  // e.g. "TLS 1.2", "TLS 1.3"
	CipherSuite    string    `json:"cipher_suite,omitempty"` // e.g. "TLS_AES_128_GCM_SHA256", server hello only
	ALPN           string    `json:"alpn,omitempty"`         // comma-joined; client=proposed, server=negotiated
	JA3S           string    `json:"ja3s,omitempty"`         // server hello fingerprint (MD5)
	CertSubject    string    `json:"cert_subject,omitempty"` // leaf cert Subject CN
	CertIssuer     string    `json:"cert_issuer,omitempty"`  // leaf cert Issuer CN
	CertNotBefore  time.Time `json:"cert_not_before,omitempty" ts_type:"string"`
	CertNotAfter   time.Time `json:"cert_not_after,omitempty" ts_type:"string"`
	CertSelfSigned bool      `json:"cert_self_signed,omitempty"`

	// Connection latency waterfall (M2). TCPConnectMs = SYN→SYN-ACK RTT
	// for the underlying TCP connection (0 if agent didn't see the SYN).
	// TLSHandshakeMs = Client Hello → first server-side handshake record
	// (Server Hello or Certificate) — approximates "TLS negotiation
	// latency", NOT full handshake completion (TLS1.3 Finished is
	// encrypted, unobservable from passive capture). Neither of these is
	// browser page-load time; they are network-layer proxies for it.
	TCPConnectMs   float64   `json:"tcp_connect_ms,omitempty"`
	TLSHandshakeMs float64   `json:"tls_handshake_ms,omitempty"`
	PayloadSize    int       `json:"payload_size"`
	TTL            time.Time `json:"ttl" ts_type:"string"` // Expiration time

	// Direction relative to the probe interface: "outbound" (src is
	// local), "inbound" (dst is local), "internal" (both local), or
	// "unknown" (neither, i.e. forwarded / mirrored traffic).
	Direction string `json:"direction,omitempty"`

	// ── SMTP / Mail fields ──────────────────────────────────────────
	SMTPCommand    string `json:"smtp_command,omitempty"`     // EHLO, MAIL FROM, RCPT TO, DATA…
	SMTPArgs       string `json:"smtp_args,omitempty"`        // command arguments
	SMTPStatusCode int    `json:"smtp_status_code,omitempty"` // 220, 250, 354, 550…
	SMTPStatusText string `json:"smtp_status_text,omitempty"` // response text
	MailFrom       string `json:"mail_from,omitempty"`        // envelope sender
	MailTo         string `json:"mail_to,omitempty"`          // envelope recipient(s)
	MailSubject    string `json:"mail_subject,omitempty"`     // Subject header (DATA)

	// ── FTP fields ──────────────────────────────────────────────────
	FTPCommand   string `json:"ftp_command,omitempty"`    // USER, PASS, RETR, STOR, LIST…
	FTPArgs      string `json:"ftp_args,omitempty"`       // command arguments (filename etc)
	FTPReplyCode int    `json:"ftp_reply_code,omitempty"` // 220, 230, 331, 550…
	FTPReplyText string `json:"ftp_reply_text,omitempty"` // reply text
	FTPUser      string `json:"ftp_user,omitempty"`       // login username
	FTPTransType string `json:"ftp_trans_type,omitempty"` // ASCII / BINARY

	// ── Telnet fields ───────────────────────────────────────────────
	TelnetCommand string `json:"telnet_command,omitempty"` // typed command line
	TelnetUser    string `json:"telnet_user,omitempty"`    // login username (from negotiation)
	TelnetOutput  string `json:"telnet_output,omitempty"`  // server output preview

	// ── Database audit fields ───────────────────────────────────────
	DBType  string `json:"db_type,omitempty"`  // MySQL, PostgreSQL, Redis, MongoDB, MSSQL
	DBUser  string `json:"db_user,omitempty"`  // login username
	DBName  string `json:"db_name,omitempty"`  // database name
	DBQuery string `json:"db_query,omitempty"` // query preview
	DBReply string `json:"db_reply,omitempty"` // response preview

	// ── Auth / login fields ─────────────────────────────────────────
	AuthProto  string `json:"auth_proto,omitempty"`  // LDAP, Kerberos, RADIUS, SSH
	AuthUser   string `json:"auth_user,omitempty"`   // username
	AuthResult string `json:"auth_result,omitempty"` // success / fail / unknown
	AuthRealm  string `json:"auth_realm,omitempty"`  // domain / realm

	// ── SSH audit fields ────────────────────────────────────────────
	SSHClientBanner  string `json:"ssh_client_banner,omitempty"`  // SSH-2.0-OpenSSH_8.9p1
	SSHServerBanner  string `json:"ssh_server_banner,omitempty"`  // SSH-2.0-OpenSSH_9.0
	SSHAuthMethod    string `json:"ssh_auth_method,omitempty"`    // password/publickey/keyboard-interactive
	SSHClientVersion string `json:"ssh_client_version,omitempty"` // parsed product version
	SSHServerVersion string `json:"ssh_server_version,omitempty"` // parsed product version

	// 进程关联信息（从Packet继承）
	ProcessPID  int32  `json:"process_pid,omitempty"`
	ProcessName string `json:"process_name,omitempty"`
	ProcessExe  string `json:"process_exe,omitempty"`
}

// Flow is a per-5-tuple aggregated record, produced from capture's
// FlowSnapshot frames. One Flow per snapshot interval per active flow.
// Persisted into ClickHouse session_flows table.
type Flow struct {
	Timestamp time.Time `json:"timestamp" ts_type:"string"`
	FiveTuple FiveTuple `json:"five_tuple"`
	FlowHash  uint64    `json:"flow_hash"`

	PacketCount uint64 `json:"packet_count"`
	BytesCount  uint64 `json:"bytes_count"`
	DurationMs  uint32 `json:"duration_ms"`

	// SessionType is the L7 protocol family ("DNS"/"HTTP"/"TLS"/"ICMP"/"Other"),
	// derived from the nDPI master_proto when available, else port heuristic.
	SessionType string `json:"session_type"`

	// nDPI fields (zero when capture was built without the nDPI feature).
	MasterProto string `json:"master_proto,omitempty"` // "TLS"
	AppProto    string `json:"app_proto,omitempty"`    // "YOUTUBE"
	Category    string `json:"category,omitempty"`     // "MEDIA"
	NdpiRisk    uint64 `json:"ndpi_risk,omitempty"`    // raw bitmap
	NdpiFinal   bool   `json:"ndpi_final,omitempty"`

	// Host is the nDPI-extracted `host_server_name`: DNS query name /
	// HTTP Host / TLS SNI / QUIC SNI — single hostname dimension that
	// works across DNS/HTTP/TLS/QUIC. Empty when nDPI hasn't seen one
	// yet for this flow (e.g. first 1-2 packets of a TLS handshake).
	Host string `json:"host,omitempty"`

	// Direction (see model.Session.Direction).
	Direction string `json:"direction,omitempty"`

	// ── v5 security fields ───────────────────────────────────────
	JA3Hash        string `json:"ja3_hash,omitempty"`         // JA3 client fingerprint (hex)
	JA3SHash       string `json:"ja3s_hash,omitempty"`        // JA3S server fingerprint (hex)
	TLSVersion     uint16 `json:"tls_version,omitempty"`      // 0x0303=TLS1.2, 0x0304=TLS1.3
	TLSCertSHA1    string `json:"tls_cert_sha1,omitempty"`    // first cert SHA1 (hex)
	HTTPMethod     string `json:"http_method,omitempty"`      // GET/POST/...
	HTTPStatus     uint16 `json:"http_status,omitempty"`      // 200/404/...
	DNSAnswers     string `json:"dns_answers,omitempty"`      // comma-separated answer IPs
	DNSAnswerCount uint8  `json:"dns_answer_count,omitempty"` // number of answers

	// ── v6 extended nDPI fields ──────────────────────────────────
	Confidence      uint8  `json:"confidence,omitempty"`        // ndpi_confidence_t
	JA4Client       string `json:"ja4_client,omitempty"`        // JA4 fingerprint
	SSHHasshClient  string `json:"ssh_hassh_client,omitempty"`  // SSH HASSH client
	SSHHasshServer  string `json:"ssh_hassh_server,omitempty"`  // SSH HASSH server
	TLSAlpn         string `json:"tls_alpn,omitempty"`          // negotiated ALPN
	TLSIssuerDN     string `json:"tls_issuer_dn,omitempty"`     // cert issuer DN
	TLSSubjectDN    string `json:"tls_subject_dn,omitempty"`    // cert subject DN
	HTTPUrl         string `json:"http_url,omitempty"`          // HTTP request URL
	HTTPUserAgent   string `json:"http_user_agent,omitempty"`   // HTTP User-Agent
	HTTPContentType string `json:"http_content_type,omitempty"` // HTTP response Content-Type
	HTTPServer      string `json:"http_server,omitempty"`       // HTTP response Server header

	// SegmentIDs lists the PCAP segment IDs this flow spans, populated at
	// write time by looking up the manifest for overlapping time ranges.
	// Enables O(K) PCAP extraction instead of scanning all O(N) segments.
	SegmentIDs []uint32 `json:"segment_ids,omitempty"`

	// L2 link layer fields (v4). Provide visibility into the link layer
	// without needing to parse raw frames on the dashboard.
	// NOTE: do NOT use omitempty for numeric L2 fields — 0 is a valid value
	// (e.g. l2_proto=0 means EthernetII, ether_type=0x0800 is IPv4).
	SrcMAC         string `json:"src_mac"`
	DstMAC         string `json:"dst_mac"`
	EtherType      uint16 `json:"ether_type"`
	InnerEtherType uint16 `json:"inner_ether_type"`
	L2Proto        uint8  `json:"l2_proto"`
	VlanID         uint16 `json:"vlan_id"`
	VlanDepth      uint8  `json:"vlan_depth"`
	IsBroadcast    bool   `json:"is_broadcast"`
	IsMulticast    bool   `json:"is_multicast"`
	HasL3          bool   `json:"has_l3"`

	// Media is the physical link medium the frame was captured on, derived
	// from the capture interface (not the frame bytes): "ethernet" / "wifi"
	// / "cellular" / "loopback" / "other" / "unknown".
	Media string `json:"media"`

	// L3 protocol classification (v4). Parsed upper-layer protocol.
	L3Proto     uint8 `json:"l3_proto"`      // 0=Unknown,1=TCP,2=UDP,3=ICMP,4=ICMPv6,5=IGMP,6=GRE,7=ESP,8=AH,9=OSPF,10=VRRP,11=SCTP,12=IPinIP,13=IPv6Encap
	Icmpv6Type  uint8 `json:"icmpv6_type"`   // 0=Other,1=EchoReq,2=EchoReply,3=RS,4=RA,5=NS,6=NA,7=Redirect
	Ipv6ExtMask uint8 `json:"ipv6_ext_mask"` // bit0=HBH,bit1=Routing,bit2=Fragment,bit3=Dest,bit4=AH,bit5=ESP

	// ARP fields (L2-only frames, l2_proto=Arp/Rarp). Zero/empty for
	// non-ARP frames. ArpSenderIP/ArpTargetIP are decoded from the ARP
	// payload (not the outer IP header, which ARP doesn't have); the
	// sender's claimed MAC is the frame-level SrcMAC above (standard ARP
	// convention — Ethernet src == ARP sender_mac, except in crafted
	// spoofing packets where they may legitimately diverge, which we
	// can't detect without also wiring the inner ARP MACs over IPC).
	ArpOp       uint8  `json:"arp_op,omitempty"`        // 0=unknown,1=request,2=reply,3=rarp_req,4=rarp_reply
	ArpSenderIP string `json:"arp_sender_ip,omitempty"` // who claims this IP
	ArpTargetIP string `json:"arp_target_ip,omitempty"` // who they're asking about

	// TCPConnectMs is the TCP handshake latency (SYN → SYN-ACK) in
	// milliseconds for the connection that produced this flow, when the
	// agent observed the SYN. Zero if unmatched (e.g. agent started
	// mid-connection). Network-layer proxy for "connection setup time" —
	// not a full page-load metric (see TLSHandshakeMs on Session for the
	// TLS-layer counterpart).
	TCPConnectMs float64 `json:"tcp_connect_ms,omitempty"`
}

// DNSTransaction is a paired DNS query+response, produced by the DNS
// correlator. The correlator matches on (client_ip, server_ip, client_port,
// server_port, txid). When the response arrives, latency is computed and
// the pair is emitted; queries that never see a response are emitted with
// `Timeout=true` after a TTL (default 5s).
type DNSTransaction struct {
	QueryTimestamp    time.Time `json:"query_ts" ts_type:"string"`
	ResponseTimestamp time.Time `json:"response_ts,omitempty" ts_type:"string"`
	LatencyMs         float64   `json:"latency_ms,omitempty"` // 0 if Timeout
	ClientIP          string    `json:"client_ip"`
	ClientPort        uint16    `json:"client_port"`
	ServerIP          string    `json:"server_ip"`
	ServerPort        uint16    `json:"server_port"`
	TxID              uint16    `json:"txid"`
	Domain            string    `json:"domain"`
	QueryType         string    `json:"query_type"`
	Rcode             int       `json:"rcode,omitempty"`      // 0=NOERROR, 3=NXDOMAIN, 2=SERVFAIL
	RcodeText         string    `json:"rcode_text,omitempty"` // "NOERROR" / "NXDOMAIN" / ...
	ResponseIPs       []string  `json:"response_ips,omitempty"`
	Timeout           bool      `json:"timeout,omitempty"` // true when no response within TTL
	Direction         string    `json:"direction,omitempty"`
	ProcessPID        int32     `json:"process_pid,omitempty"`
	ProcessName       string    `json:"process_name,omitempty"`
}

// HTTPTransaction is a paired HTTP/1.x request+response on a TCP flow,
// produced by the HTTP correlator. We match by FIFO order within a flow
// since HTTP/1.1 pipelining preserves request order on the wire.
type HTTPTransaction struct {
	RequestTimestamp    time.Time `json:"request_ts" ts_type:"string"`
	ResponseTimestamp   time.Time `json:"response_ts,omitempty" ts_type:"string"`
	LatencyMs           float64   `json:"latency_ms,omitempty"` // 0 if Timeout
	ClientIP            string    `json:"client_ip"`
	ClientPort          uint16    `json:"client_port"`
	ServerIP            string    `json:"server_ip"`
	ServerPort          uint16    `json:"server_port"`
	Method              string    `json:"method"`
	Host                string    `json:"host,omitempty"`
	Path                string    `json:"path,omitempty"`
	UserAgent           string    `json:"user_agent,omitempty"`
	StatusCode          int       `json:"status_code,omitempty"`
	ResponseContentType string    `json:"response_content_type,omitempty"`
	RequestSize         int       `json:"request_size,omitempty"`
	ResponseSize        int       `json:"response_size,omitempty"`
	Timeout             bool      `json:"timeout,omitempty"` // request without response within TTL
	Direction           string    `json:"direction,omitempty"`
	ProcessPID          int32     `json:"process_pid,omitempty"`
	ProcessName         string    `json:"process_name,omitempty"`
}

// Alert is a single detection event emitted by the agent. Persisted into
// ClickHouse alert_logs table.
//
// At M1 the only emitter is the nDPI risk bitmap → rule mapping; the
// schema is designed to accommodate future intel/blacklist hits and
// custom rules without further migration.
type Alert struct {
	Timestamp  time.Time `json:"timestamp" ts_type:"string"`
	RuleID     uint64    `json:"rule_id"`
	RuleName   string    `json:"rule_name"`
	RuleType   string    `json:"rule_type"`   // "ndpi" / "intel" / "custom"
	AlertLevel string    `json:"alert_level"` // info / warning / error / critical

	FiveTuple FiveTuple `json:"five_tuple"`
	FlowHash  uint64    `json:"flow_hash"`

	Domain  string `json:"domain,omitempty"`
	URL     string `json:"url,omitempty"`
	Details string `json:"details,omitempty"`
}

// Metrics represents real-time capture metrics
// 实时指标
type Metrics struct {
	Timestamp           time.Time `json:"timestamp" ts_type:"string"`
	Interface           string    `json:"interface"`
	IsCapturing         bool      `json:"is_capturing"`
	IsPaused            bool      `json:"is_paused"`
	PacketsTotal        int64     `json:"packets_total"`
	PacketsDropped      int64     `json:"packets_dropped"`
	BytesTotal          int64     `json:"bytes_total"`
	PacketsPerSec       float64   `json:"packets_per_sec"`
	BytesPerSec         float64   `json:"bytes_per_sec"`
	SynPacketsPerSec    float64   `json:"syn_packets_per_sec"`
	SynAckPacketsPerSec float64   `json:"synack_packets_per_sec"`
	RawCount            int       `json:"raw_count"`
	DNSCount            int       `json:"dns_count"`
	HTTPCount           int       `json:"http_count"`
	ICMPCount           int       `json:"icmp_count"`
}

// NetworkInterface represents a network interface
// 网络接口
type NetworkInterface struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Addresses   []string `json:"addresses"`
	IsPhysical  bool     `json:"is_physical"`
	IsLoopback  bool     `json:"is_loopback"`
	IsUp        bool     `json:"is_up"`
}

// ExportRequest represents a PCAP export request
// 导出请求
type ExportRequest struct {
	StartTime int64  `json:"start_time"` // Unix timestamp
	EndTime   int64  `json:"end_time"`   // Unix timestamp
	Filter    string `json:"filter"`     // BPF filter
}

// TableType represents different data tables
// 表类型
type TableType string

const (
	TableRaw  TableType = "raw"
	TableDNS  TableType = "dns"
	TableHTTP TableType = "http"
	TableICMP TableType = "icmp"
)

// DashboardStats represents dashboard statistics
// 仪表盘统计数据
type DashboardStats struct {
	// 基础统计
	TotalPackets  int64   `json:"total_packets"`
	TotalBytes    int64   `json:"total_bytes"`
	AvgPacketSize float64 `json:"avg_packet_size"`
	CaptureTime   int64   `json:"capture_time"` // 秒

	// 协议分布
	TCPCount   int64 `json:"tcp_count"`
	UDPCount   int64 `json:"udp_count"`
	ICMPCount  int64 `json:"icmp_count"`
	OtherCount int64 `json:"other_count"`

	// 会话统计（与协议统计相同，前端期望这些字段名）
	SessionFlowsCount int64 `json:"session_flows_count"` // 会话流总数

	// Top 统计
	TopSrcIPs  []IPStat     `json:"top_src_ips"`
	TopDstIPs  []IPStat     `json:"top_dst_ips"`
	TopPorts   []PortStat   `json:"top_ports"`
	TopDomains []DomainStat `json:"top_domains"`

	// 流量趋势（最近60个数据点，每秒一个）
	TrafficTrend []TrafficPoint `json:"traffic_trend"`

	// 存储信息
	StorageSize   int64 `json:"storage_size"`
	PcapFileCount int   `json:"pcap_file_count"`
}

// IPStat IP统计
type IPStat struct {
	IP    string `json:"ip"`
	Count int64  `json:"count"`
	Bytes int64  `json:"bytes"`
}

// PortStat 端口统计
type PortStat struct {
	Port  uint16 `json:"port"`
	Count int64  `json:"count"`
	Bytes int64  `json:"bytes"`
}

// DomainStat 域名统计
type DomainStat struct {
	Domain string `json:"domain"`
	Count  int64  `json:"count"`
}

// TrafficPoint 流量趋势点
type TrafficPoint struct {
	Timestamp int64   `json:"timestamp"` // Unix timestamp
	Packets   int64   `json:"packets"`
	Bytes     int64   `json:"bytes"`
	PPS       float64 `json:"pps"`
	BPS       float64 `json:"bps"`
}

// AlertRule 告警规则
type AlertRule struct {
	ID                int64     `json:"id"`
	Name              string    `json:"name"`
	RuleType          string    `json:"rule_type"` // dst_ip, dns, http, icmp, etc.
	Enabled           bool      `json:"enabled"`
	ConditionField    string    `json:"condition_field"`    // 条件字段
	ConditionOperator string    `json:"condition_operator"` // equals, contains, regex
	ConditionValue    string    `json:"condition_value"`    // 条件值
	AlertLevel        string    `json:"alert_level"`        // info, warning, error, critical
	Description       string    `json:"description"`
	CreatedAt         time.Time `json:"created_at" ts_type:"string"`
	UpdatedAt         time.Time `json:"updated_at" ts_type:"string"`
}

// AlertLog 告警记录
type AlertLog struct {
	ID              int64      `json:"id"`
	RuleID          int64      `json:"rule_id"`
	RuleName        string     `json:"rule_name"`
	RuleType        string     `json:"rule_type"`
	AlertLevel      string     `json:"alert_level"`
	TriggeredAt     time.Time  `json:"triggered_at" ts_type:"string"`      // 首次触发时间
	LastTriggeredAt time.Time  `json:"last_triggered_at" ts_type:"string"` // 最后触发时间
	TriggerCount    int64      `json:"trigger_count"`                      // 触发次数
	SrcIP           string     `json:"src_ip,omitempty"`
	DstIP           string     `json:"dst_ip,omitempty"`
	Protocol        string     `json:"protocol,omitempty"`
	Domain          string     `json:"domain,omitempty"`
	URL             string     `json:"url,omitempty"`
	Details         string     `json:"details"`
	Acknowledged    bool       `json:"acknowledged"`
	AcknowledgedAt  *time.Time `json:"acknowledged_at,omitempty" ts_type:"string"`
	AcknowledgedBy  string     `json:"acknowledged_by,omitempty"`
}

// AlertRuleQuery 告警规则查询参数
type AlertRuleQuery struct {
	RuleType string `json:"rule_type,omitempty"`
	Enabled  *bool  `json:"enabled,omitempty"`
	Limit    int    `json:"limit"`
	Offset   int    `json:"offset"`
}

// MaltrailEvent Maltrail 异常流量事件（由 sensor.py 通过 UDP 上报）
type MaltrailEvent struct {
	ID         int64     `json:"id"`
	Timestamp  time.Time `json:"timestamp" ts_type:"string"`
	SensorName string    `json:"sensor_name"`
	SrcIP      string    `json:"src_ip"`
	SrcPort    string    `json:"src_port"`
	DstIP      string    `json:"dst_ip"`
	DstPort    string    `json:"dst_port"`
	Protocol   string    `json:"protocol"`
	TrailType  string    `json:"trail_type"` // DNS, IP, URL, HTTP, UA, etc.
	Trail      string    `json:"trail"`      // 匹配到的 trail 内容
	Info       string    `json:"info"`       // 分类/描述
	Reference  string    `json:"reference"`  // 来源如 (heuristic), (static)
	CreatedAt  time.Time `json:"created_at" ts_type:"string"`
}

// MaltrailEventQuery 查询参数
type MaltrailEventQuery struct {
	Limit     int    `json:"limit"`
	Offset    int    `json:"offset"`
	SortBy    string `json:"sort_by"`
	SortOrder string `json:"sort_order"`
}

// MaltrailEventList 分页结果
type MaltrailEventList struct {
	Data  []*MaltrailEvent `json:"data"`
	Total int64            `json:"total"`
}

// AlertLogQuery 告警记录查询参数
type AlertLogQuery struct {
	RuleID       *int64     `json:"rule_id,omitempty"`
	RuleType     string     `json:"rule_type,omitempty"`
	AlertLevel   string     `json:"alert_level,omitempty"`
	Acknowledged *bool      `json:"acknowledged,omitempty"`
	StartTime    *time.Time `json:"start_time,omitempty" ts_type:"string"`
	EndTime      *time.Time `json:"end_time,omitempty" ts_type:"string"`
	Limit        int        `json:"limit"`
	Offset       int        `json:"offset"`
	SortBy       string     `json:"sort_by"`
	SortOrder    string     `json:"sort_order"`
}

// PcapSegment represents a sealed PCAP segment registered in the manifest.
// Persisted to ClickHouse pcap_segments table for multi-machine queries.
type PcapSegment struct {
	SegmentID uint32    `json:"segment_id"`
	Name      string    `json:"name"`       // filename
	StoreNode string    `json:"store_node"` // "local" or hostname
	Path      string    `json:"path"`       // full path or URI
	WorkerID  uint8     `json:"worker_id"`
	TsStart   time.Time `json:"ts_start"` // first packet timestamp
	TsEnd     time.Time `json:"ts_end"`   // last packet timestamp
	Bytes     uint64    `json:"bytes"`
	Packets   uint64    `json:"packets"`
	SealedAt  time.Time `json:"sealed_at"`
}
