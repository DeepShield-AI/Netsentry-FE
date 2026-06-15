package zeek

import "time"

// ConnRecord maps Zeek conn.log JSON fields.
type ConnRecord struct {
	TenantID     string  `json:"-"`
	ProbeID      string  `json:"-"`
	PcapSegment  string  `json:"-"`
	TS           float64 `json:"ts"`
	UID          string  `json:"uid"`
	SrcIP        string  `json:"id.orig_h"`
	SrcPort      int     `json:"id.orig_p"`
	DstIP        string  `json:"id.resp_h"`
	DstPort      int     `json:"id.resp_p"`
	Proto        string  `json:"proto"`
	Service      string  `json:"service"`
	Duration     float64 `json:"duration"`
	OrigBytes    int64   `json:"orig_bytes"`
	RespBytes    int64   `json:"resp_bytes"`
	OrigPkts     uint64  `json:"orig_pkts"`
	RespPkts     uint64  `json:"resp_pkts"`
	ConnState    string  `json:"conn_state"`
	MissedBytes  int64   `json:"missed_bytes"`
	History      string  `json:"history"`
	TunnelParent string  `json:"tunnel_parents"`
}

// Timestamp converts the Zeek epoch timestamp to Go time.
func (r ConnRecord) Timestamp() time.Time {
	sec := int64(r.TS)
	nsec := int64((r.TS - float64(sec)) * 1e9)
	return time.Unix(sec, nsec)
}

// DurationMs converts Zeek duration (seconds float) to milliseconds.
func (r ConnRecord) DurationMs() float64 {
	return r.Duration * 1000
}

// DNSRecord maps Zeek dns.log JSON fields.
type DNSRecord struct {
	TenantID    string  `json:"-"`
	ProbeID     string  `json:"-"`
	PcapSegment string  `json:"-"`
	TS          float64 `json:"ts"`
	UID         string  `json:"uid"`
	SrcIP       string  `json:"id.orig_h"`
	SrcPort     int     `json:"id.orig_p"`
	DstIP       string  `json:"id.resp_h"`
	DstPort     int     `json:"id.resp_p"`
	Proto       string  `json:"proto"`
	TransID     uint16  `json:"trans_id"`
	Query       string  `json:"query"`
	QClass      uint16  `json:"qclass"`
	QClassName  string  `json:"qclass_name"`
	QType       uint16  `json:"qtype"`
	QTypeName   string  `json:"qtype_name"`
	RCode       uint16  `json:"rcode"`
	RCodeName   string  `json:"rcode_name"`
	AA          bool    `json:"AA"`
	TC          bool    `json:"TC"`
	RD          bool    `json:"RD"`
	RA          bool    `json:"RA"`
	Z           uint8   `json:"Z"`
	Answers     any     `json:"answers"`
	TTLs        any     `json:"TTLs"`
	Rejected    bool    `json:"rejected"`
}

func (r DNSRecord) Timestamp() time.Time {
	sec := int64(r.TS)
	nsec := int64((r.TS - float64(sec)) * 1e9)
	return time.Unix(sec, nsec)
}

// HTTPRecord maps Zeek http.log JSON fields.
type HTTPRecord struct {
	TenantID        string  `json:"-"`
	ProbeID         string  `json:"-"`
	PcapSegment     string  `json:"-"`
	TS              float64 `json:"ts"`
	UID             string  `json:"uid"`
	SrcIP           string  `json:"id.orig_h"`
	SrcPort         int     `json:"id.orig_p"`
	DstIP           string  `json:"id.resp_h"`
	DstPort         int     `json:"id.resp_p"`
	TransDepth      uint16  `json:"trans_depth"`
	Method          string  `json:"method"`
	Host            string  `json:"host"`
	URI             string  `json:"uri"`
	Referrer        string  `json:"referrer"`
	Version         string  `json:"version"`
	UserAgent       string  `json:"user_agent"`
	Origin          string  `json:"origin"`
	RequestBodyLen  int64   `json:"request_body_len"`
	ResponseBodyLen int64   `json:"response_body_len"`
	StatusCode      uint16  `json:"status_code"`
	StatusMsg       string  `json:"status_msg"`
	InfoCode        uint16  `json:"info_code"`
	InfoMsg         string  `json:"info_msg"`
	Tags            any     `json:"tags"`
	RespFuids       any     `json:"resp_fuids"`
	RespMimeTypes   any     `json:"resp_mime_types"`
}

func (r HTTPRecord) Timestamp() time.Time {
	sec := int64(r.TS)
	nsec := int64((r.TS - float64(sec)) * 1e9)
	return time.Unix(sec, nsec)
}

// SSLRecord maps Zeek ssl.log JSON fields.
type SSLRecord struct {
	TenantID            string  `json:"-"`
	ProbeID             string  `json:"-"`
	PcapSegment         string  `json:"-"`
	TS                  float64 `json:"ts"`
	UID                 string  `json:"uid"`
	SrcIP               string  `json:"id.orig_h"`
	SrcPort             int     `json:"id.orig_p"`
	DstIP               string  `json:"id.resp_h"`
	DstPort             int     `json:"id.resp_p"`
	Version             string  `json:"version"`
	Cipher              string  `json:"cipher"`
	Curve               string  `json:"curve"`
	ServerName          string  `json:"server_name"`
	Resumed             bool    `json:"resumed"`
	Established         bool    `json:"established"`
	SSLHistory          string  `json:"ssl_history"`
	CertChainFps        any     `json:"cert_chain_fuids"`
	ClientCertChainFps  any     `json:"client_cert_chain_fuids"`
	Subject             string  `json:"subject"`
	Issuer              string  `json:"issuer"`
	ValidationStatus    string  `json:"validation_status"`
	JA3                 string  `json:"ja3"`
	JA3S                string  `json:"ja3s"`
}

func (r SSLRecord) Timestamp() time.Time {
	sec := int64(r.TS)
	nsec := int64((r.TS - float64(sec)) * 1e9)
	return time.Unix(sec, nsec)
}

// FileRecord maps Zeek files.log JSON fields.
type FileRecord struct {
	TenantID      string  `json:"-"`
	ProbeID       string  `json:"-"`
	PcapSegment   string  `json:"-"`
	TS            float64 `json:"ts"`
	FUID          string  `json:"fuid"`
	UID           string  `json:"uid"`
	SrcIP         string  `json:"id.orig_h"`
	DstIP         string  `json:"id.resp_h"`
	ConnUIDs      any     `json:"conn_uids"`
	Source        string  `json:"source"`
	Depth         uint16  `json:"depth"`
	Analyzers     any     `json:"analyzers"`
	MimeType      string  `json:"mime_type"`
	Filename      string  `json:"filename"`
	Duration      float64 `json:"duration"`
	IsOrig        bool    `json:"is_orig"`
	SeenBytes     int64   `json:"seen_bytes"`
	TotalBytes    int64   `json:"total_bytes"`
	MissingBytes  int64   `json:"missing_bytes"`
	OverflowBytes int64   `json:"overflow_bytes"`
	TimedOut      bool    `json:"timedout"`
	MD5           string  `json:"md5"`
	SHA1          string  `json:"sha1"`
	SHA256        string  `json:"sha256"`
}

func (r FileRecord) Timestamp() time.Time {
	sec := int64(r.TS)
	nsec := int64((r.TS - float64(sec)) * 1e9)
	return time.Unix(sec, nsec)
}
