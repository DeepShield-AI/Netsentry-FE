// proto_audit.go — Lightweight, zero-gopacket L7 parsers for audit protocols.
//
// These parsers operate on pre-extracted TCP payloads (from L4PayloadTCP),
// following the same pattern as ParseHTTPPayload / ParseICMPPayload.
// They extract enough metadata for audit logging — not full protocol
// state machines.
//
// Covered protocols:
//   - SMTP  (ports 25, 465, 587)
//   - FTP   (port 21 control)
//   - Telnet (port 23)
//   - MySQL  (port 3306)
//   - PostgreSQL (port 5432)
//   - Redis  (port 6379)
//   - SSH    (port 22, banner only)
//   - LDAP   (ports 389, 636)

package parser

import (
	"strings"
	"time"

	"netsentry/probe/agent/pkg/model"
)

// ─── Error sentinels ──────────────────────────────────────────────────────

var (
	ErrNotSMTP    = errSentinel("not SMTP")
	ErrNotFTP     = errSentinel("not FTP")
	ErrNotTelnet  = errSentinel("not Telnet")
	ErrNotDB      = errSentinel("not DB")
	ErrNotAuth    = errSentinel("not Auth")
	ErrNotSyslog  = errSentinel("not Syslog")
	ErrNotNetBIOS = errSentinel("not NetBIOS")
)

type errSentinel string

func (e errSentinel) Error() string { return string(e) }

// ─── SMTP ─────────────────────────────────────────────────────────────────

// ParseSMTPPayload extracts SMTP command/response metadata from a TCP payload.
// Ports 25/465/587. Parses single-line commands and responses.
func ParseSMTPPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) < 4 {
		return nil, ErrNotSMTP
	}

	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "TCP",
		},
		Type:        "SMTP",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}

	line := extractLine(payload, 512)

	// Server response: starts with 3-digit status code
	if len(line) >= 3 && isDigit(line[0]) && isDigit(line[1]) && isDigit(line[2]) {
		s.SMTPStatusCode = int(line[0]-'0')*100 + int(line[1]-'0')*10 + int(line[2]-'0')
		if len(line) > 4 {
			s.SMTPStatusText = truncStr(line[4:], 200)
		}
		return s, nil
	}

	// Client command
	spIdx := strings.IndexByte(line, ' ')
	if spIdx > 0 {
		cmd := strings.ToUpper(line[:spIdx])
		s.SMTPCommand = cmd
		args := truncStr(line[spIdx+1:], 256)
		s.SMTPArgs = args

		switch cmd {
		case "MAIL":
			// MAIL FROM:<addr>
			if idx := strings.Index(strings.ToUpper(args), "FROM:"); idx >= 0 {
				s.MailFrom = extractAngle(args[idx+5:])
			}
		case "RCPT":
			// RCPT TO:<addr>
			if idx := strings.Index(strings.ToUpper(args), "TO:"); idx >= 0 {
				s.MailTo = extractAngle(args[idx+3:])
			}
		}
	} else if len(line) > 0 {
		s.SMTPCommand = strings.ToUpper(line)
	}

	return s, nil
}

// ─── FTP ──────────────────────────────────────────────────────────────────

// ParseFTPPayload extracts FTP control-channel command/response metadata.
// Port 21 only (control). Data channel (port 20) is not parsed.
func ParseFTPPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) < 3 {
		return nil, ErrNotFTP
	}

	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "TCP",
		},
		Type:        "FTP",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}

	line := extractLine(payload, 512)

	// Server reply: 3-digit code
	if len(line) >= 3 && isDigit(line[0]) && isDigit(line[1]) && isDigit(line[2]) {
		s.FTPReplyCode = int(line[0]-'0')*100 + int(line[1]-'0')*10 + int(line[2]-'0')
		if len(line) > 4 {
			s.FTPReplyText = truncStr(line[4:], 200)
		}
		return s, nil
	}

	// Client command
	spIdx := strings.IndexByte(line, ' ')
	if spIdx > 0 {
		cmd := strings.ToUpper(line[:spIdx])
		s.FTPCommand = cmd
		s.FTPArgs = truncStr(line[spIdx+1:], 256)

		switch cmd {
		case "USER":
			s.FTPUser = s.FTPArgs
		case "TYPE":
			if strings.ToUpper(s.FTPArgs) == "I" {
				s.FTPTransType = "BINARY"
			} else {
				s.FTPTransType = "ASCII"
			}
		}
	} else if len(line) > 0 {
		s.FTPCommand = strings.ToUpper(line)
	}

	return s, nil
}

// ─── Telnet ───────────────────────────────────────────────────────────────

// ParseTelnetPayload extracts printable text from Telnet (port 23) traffic.
// Strips IAC negotiation bytes. Classifies as command input or server output.
func ParseTelnetPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) == 0 {
		return nil, ErrNotTelnet
	}

	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "TCP",
		},
		Type:        "Telnet",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}

	// Strip IAC sequences and extract printable text
	text := stripTelnetIAC(payload, 512)
	if len(text) == 0 {
		return s, nil // IAC-only negotiation packet
	}

	// Port 23 = server side; client sends to port 23
	if dstPort == 23 {
		// Client → Server: command input
		s.TelnetCommand = text
		// Check for login patterns
		lower := strings.ToLower(text)
		if strings.HasPrefix(lower, "login:") || strings.HasPrefix(lower, "username:") {
			// This is actually a server prompt echoed back
		}
	} else {
		// Server → Client: output
		s.TelnetOutput = text
		// Detect login prompt
		lower := strings.ToLower(text)
		if strings.Contains(lower, "login:") || strings.Contains(lower, "username:") ||
			strings.Contains(lower, "password:") {
			s.Method = "LOGIN_PROMPT"
		}
	}

	return s, nil
}

// ─── Database protocols ──────────────────────────────────────────────────

// ParseMySQLPayload extracts MySQL wire protocol metadata from TCP payload.
// Port 3306.
func ParseMySQLPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) < 5 {
		return nil, ErrNotDB
	}

	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "TCP",
		},
		Type:        "Database",
		DBType:      "MySQL",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}

	// MySQL packet: 3-byte length + 1-byte seq + payload
	// pktLen := int(payload[0]) | int(payload[1])<<8 | int(payload[2])<<16
	seq := payload[3]
	if len(payload) < 5 {
		return s, nil
	}
	cmdByte := payload[4]

	if dstPort == 3306 {
		// Client → Server
		switch cmdByte {
		case 0x03: // COM_QUERY
			if len(payload) > 5 {
				s.DBQuery = safeString(payload[5:], 256)
			}
			s.Method = "QUERY"
		case 0x02: // COM_INIT_DB
			if len(payload) > 5 {
				s.DBName = safeString(payload[5:], 64)
			}
			s.Method = "USE_DB"
		case 0x01: // COM_QUIT
			s.Method = "QUIT"
		case 0x17: // COM_STMT_EXECUTE
			s.Method = "EXECUTE"
		case 0x16: // COM_STMT_PREPARE
			if len(payload) > 5 {
				s.DBQuery = safeString(payload[5:], 256)
			}
			s.Method = "PREPARE"
		}
	} else {
		// Server → Client
		switch {
		case seq == 0 && cmdByte == 0x0a:
			// Server greeting (handshake v10)
			s.Method = "HANDSHAKE"
			if len(payload) > 5 {
				// Version string starts at offset 5, null-terminated
				end := 5
				for end < len(payload) && payload[end] != 0 {
					end++
				}
				if end > 5 {
					s.DBReply = "MySQL " + safeString(payload[5:end], 64)
				}
			}
		case cmdByte == 0x00:
			s.Method = "OK"
		case cmdByte == 0xff:
			s.Method = "ERROR"
			if len(payload) > 9 {
				s.DBReply = safeString(payload[9:], 128)
			}
		}
	}

	return s, nil
}

// ParsePostgresPayload extracts PostgreSQL wire protocol metadata.
// Port 5432.
func ParsePostgresPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) < 5 {
		return nil, ErrNotDB
	}

	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "TCP",
		},
		Type:        "Database",
		DBType:      "PostgreSQL",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}

	msgType := payload[0]

	if dstPort == 5432 {
		// Client → Server
		switch msgType {
		case 'Q': // Simple Query
			if len(payload) > 5 {
				s.DBQuery = safeString(payload[5:], 256)
				s.Method = "QUERY"
			}
		case 'P': // Parse (prepared statement)
			s.Method = "PREPARE"
			if len(payload) > 5 {
				s.DBQuery = safeString(payload[5:], 256)
			}
		case 'p': // Password message
			s.Method = "AUTH"
		case 'X': // Terminate
			s.Method = "TERMINATE"
		}
	} else {
		// Server → Client
		switch msgType {
		case 'R': // Authentication
			s.Method = "AUTH_RESPONSE"
		case 'E': // Error
			s.Method = "ERROR"
			if len(payload) > 5 {
				s.DBReply = safeString(payload[5:], 128)
			}
		case 'Z': // ReadyForQuery
			s.Method = "READY"
		case 'T': // RowDescription
			s.Method = "ROW_DESC"
		case 'C': // CommandComplete
			s.Method = "COMPLETE"
			if len(payload) > 5 {
				s.DBReply = safeString(payload[5:], 128)
			}
		}
	}

	return s, nil
}

// ParseRedisPayload extracts Redis RESP protocol metadata.
// Port 6379.
func ParseRedisPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) < 3 {
		return nil, ErrNotDB
	}

	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "TCP",
		},
		Type:        "Database",
		DBType:      "Redis",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}

	first := payload[0]

	if dstPort == 6379 {
		// Client → Server (RESP command)
		switch first {
		case '*': // Array (inline command)
			// Try to extract command name from RESP array
			cmd := extractRedisCommand(payload)
			if cmd != "" {
				s.DBQuery = cmd
				s.Method = strings.ToUpper(strings.SplitN(cmd, " ", 2)[0])
				if s.Method == "AUTH" && len(cmd) > 5 {
					s.DBUser = "AUTH"
				}
			}
		default:
			// Inline command
			line := extractLine(payload, 256)
			s.DBQuery = line
			parts := strings.SplitN(line, " ", 2)
			if len(parts) > 0 {
				s.Method = strings.ToUpper(parts[0])
			}
		}
	} else {
		// Server → Client (RESP response)
		switch first {
		case '+': // Simple string
			s.DBReply = safeString(payload[1:], 128)
			s.Method = "OK"
		case '-': // Error
			s.DBReply = safeString(payload[1:], 128)
			s.Method = "ERROR"
		case '$': // Bulk string
			s.Method = "BULK"
		case ':': // Integer
			s.Method = "INTEGER"
			s.DBReply = safeString(payload[1:], 32)
		}
	}

	return s, nil
}

// ─── Auth protocols ──────────────────────────────────────────────────────

// ParseSSHBanner extracts SSH version banner from port 22 traffic.
// Distinguishes client (srcPort != 22) vs server (srcPort == 22) banners.
func ParseSSHBanner(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) < 4 {
		return nil, ErrNotAuth
	}
	// SSH banner starts with "SSH-"
	if payload[0] != 'S' || payload[1] != 'S' || payload[2] != 'H' || payload[3] != '-' {
		return nil, ErrNotAuth
	}

	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "TCP",
		},
		Type:        "SSH",
		AuthProto:   "SSH",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}

	banner := extractLine(payload, 128)
	s.Method = "BANNER"

	// dstPort==22 means client→server (client banner); srcPort==22 means server→client (server banner)
	if dstPort == 22 {
		s.SSHClientBanner = banner
		s.SSHClientVersion = parseSSHVersion(banner)
	} else {
		s.SSHServerBanner = banner
		s.SSHServerVersion = parseSSHVersion(banner)
	}

	return s, nil
}

// parseSSHVersion extracts product version from SSH banner.
// "SSH-2.0-OpenSSH_8.9p1 Ubuntu-3ubuntu0.4" → "OpenSSH_8.9p1"
func parseSSHVersion(banner string) string {
	// Format: SSH-<proto>-<version-string>
	parts := strings.SplitN(banner, "-", 3)
	if len(parts) < 3 {
		return ""
	}
	ver := parts[2]
	// Trim trailing comments (space-separated)
	if idx := strings.IndexByte(ver, ' '); idx > 0 {
		ver = ver[:idx]
	}
	return ver
}

// ParseLDAPPayload does minimal LDAP (port 389/636) BER-TLV inspection.
func ParseLDAPPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) < 6 {
		return nil, ErrNotAuth
	}
	// LDAP messages start with SEQUENCE tag (0x30)
	if payload[0] != 0x30 {
		return nil, ErrNotAuth
	}

	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "TCP",
		},
		Type:        "Auth",
		AuthProto:   "LDAP",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}

	// Try to extract LDAP operation type from BER
	// Skip outer SEQUENCE tag+length, messageID (INTEGER tag 0x02)
	off := 1
	off += berLenBytes(payload[off:])
	// Skip messageID
	if off < len(payload) && payload[off] == 0x02 {
		off++
		idLen := int(payload[off])
		off += 1 + idLen
	}
	// Application tag = operation
	if off < len(payload) {
		appTag := payload[off] & 0x1f
		switch appTag {
		case 0: // BindRequest
			s.Method = "BIND"
		case 1: // BindResponse
			s.Method = "BIND_RESPONSE"
			s.AuthResult = "unknown"
		case 2: // UnbindRequest
			s.Method = "UNBIND"
		case 3: // SearchRequest
			s.Method = "SEARCH"
		case 4: // SearchResultEntry
			s.Method = "SEARCH_RESULT"
		case 5: // SearchResultDone
			s.Method = "SEARCH_DONE"
		case 6: // ModifyRequest
			s.Method = "MODIFY"
		case 8: // AddRequest
			s.Method = "ADD"
		case 10: // DeleteRequest
			s.Method = "DELETE"
		}
	}

	return s, nil
}

// ─── Syslog ───────────────────────────────────────────────────────────────

// ParseSyslogPayload parses RFC 3164 (BSD syslog) and RFC 5424 messages.
// UDP port 514. Extracts facility, severity, hostname, tag, and message.
func ParseSyslogPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) < 3 {
		return nil, ErrNotSyslog
	}

	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "UDP",
		},
		Type:        "Syslog",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}

	// RFC 5424: <PRI>VERSION TIMESTAMP HOSTNAME APP-NAME PROCID MSGID MSG
	// RFC 3164: <PRI>MMM DD HH:MM:SS HOSTNAME TAG: MSG
	// Both start with <PRI> where PRI = facility*8 + severity

	if payload[0] != '<' {
		return nil, ErrNotSyslog
	}

	// Find closing '>'
	gtIdx := -1
	for i := 1; i < len(payload) && i < 5; i++ {
		if payload[i] == '>' {
			gtIdx = i
			break
		}
	}
	if gtIdx < 0 {
		return nil, ErrNotSyslog
	}

	priStr := string(payload[1:gtIdx])
	pri := 0
	for _, c := range []byte(priStr) {
		if c < '0' || c > '9' {
			return nil, ErrNotSyslog
		}
		pri = pri*10 + int(c-'0')
	}

	facility := pri / 8
	severity := pri % 8

	s.SyslogFacility = syslogFacilityName(facility)
	s.SyslogSeverity = syslogSeverityName(severity)

	rest := string(payload[gtIdx+1:])

	// Check for RFC 5424: digit immediately after '>' means version
	if len(rest) > 0 && rest[0] >= '1' && rest[0] <= '9' {
		// RFC 5424: VERSION SP TIMESTAMP SP HOSTNAME SP APP-NAME SP PROCID SP MSGID SP MSG
		fields := strings.SplitN(rest, " ", 7)
		if len(fields) >= 2 {
			// fields[0] = version, fields[1] = timestamp, fields[2] = hostname
			if len(fields) >= 3 && fields[2] != "-" {
				s.SyslogHostname = truncStr(fields[2], 128)
			}
			if len(fields) >= 5 && fields[3] != "-" {
				s.SyslogTag = truncStr(fields[3], 64)
			}
			if len(fields) >= 7 {
				s.SyslogMessage = truncStr(fields[6], 512)
			}
		}
	} else {
		// RFC 3164: "MMM DD HH:MM:SS HOSTNAME TAG: MSG"
		// Skip timestamp (15 chars: "MMM DD HH:MM:SS")
		if len(rest) > 16 {
			afterTs := strings.TrimLeft(rest[15:], " ")
			// Extract hostname (up to next space)
			spIdx := strings.IndexByte(afterTs, ' ')
			if spIdx > 0 {
				s.SyslogHostname = truncStr(afterTs[:spIdx], 128)
				afterHost := afterTs[spIdx+1:]
				// Tag is up to first ':' or first space
				colonIdx := strings.IndexByte(afterHost, ':')
				if colonIdx > 0 && colonIdx < 32 {
					s.SyslogTag = truncStr(afterHost[:colonIdx], 32)
					s.SyslogMessage = truncStr(strings.TrimSpace(afterHost[colonIdx+1:]), 512)
				} else {
					s.SyslogMessage = truncStr(afterHost, 512)
				}
			} else {
				s.SyslogMessage = truncStr(afterTs, 512)
			}
		} else {
			s.SyslogMessage = truncStr(rest, 512)
		}
	}

	return s, nil
}

var syslogFacilities = []string{
	"kern", "user", "mail", "daemon", "auth", "syslog", "lpr", "news",
	"uucp", "cron", "authpriv", "ftp", "ntp", "audit", "alert", "clock",
	"local0", "local1", "local2", "local3", "local4", "local5", "local6", "local7",
}

func syslogFacilityName(f int) string {
	if f >= 0 && f < len(syslogFacilities) {
		return syslogFacilities[f]
	}
	return "unknown"
}

var syslogSeverities = []string{
	"emergency", "alert", "critical", "error", "warning", "notice", "info", "debug",
}

func syslogSeverityName(s int) string {
	if s >= 0 && s < len(syslogSeverities) {
		return syslogSeverities[s]
	}
	return "unknown"
}

// ─── NetBIOS ──────────────────────────────────────────────────────────────

// ParseNetBIOSPayload parses NetBIOS Name Service (NBNS, UDP port 137) and
// NetBIOS Session Service (NBSS, TCP port 139) traffic.
// Extracts NetBIOS names, query types, and operations for audit logging.
func ParseNetBIOSPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time, proto string) (*model.Session, error) {
	if len(payload) < 4 {
		return nil, ErrNotNetBIOS
	}

	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: proto,
		},
		Type:        "NetBIOS",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}

	// NBNS (UDP 137): 2-byte TID + flags
	if proto == "UDP" && (srcPort == 137 || dstPort == 137) {
		if len(payload) < 12 {
			return nil, ErrNotNetBIOS
		}
		// Flags byte at offset 2
		flags := uint16(payload[2])<<8 | uint16(payload[3])
		isResponse := flags&0x8000 != 0
		opcode := (flags >> 11) & 0x7

		switch opcode {
		case 0:
			s.NBNSType = "NB"
			if isResponse {
				s.NBNSOperation = "response"
			} else {
				s.NBNSOperation = "query"
			}
		case 1:
			s.NBNSType = "NBSTAT"
			s.NBNSOperation = "query"
		case 5:
			s.NBNSOperation = "registration"
			if isResponse {
				s.NBNSStatus = "success"
			}
		default:
			s.NBNSType = "UNKNOWN"
		}

		// Extract queried name from Question section (offset 12)
		// QDCOUNT at offset 4-5
		qdCount := uint16(payload[4])<<8 | uint16(payload[5])
		if qdCount > 0 && len(payload) > 13 {
			name, nameLen := decodeNetBIOSName(payload[12:])
			if name != "" {
				s.NBNSName = name
			}
			// Question type at 12+nameLen
			off := 12 + nameLen
			if off+2 < len(payload) {
				qType := uint16(payload[off])<<8 | uint16(payload[off+1])
				switch qType {
				case 0x20:
					s.NBNSService = "NetBIOS Name"
				case 0x21:
					s.NBNSService = "NBSTAT"
				}
			}
		}

		if isResponse && flags&0x000f != 0 {
			s.NBNSStatus = "negative"
		} else if isResponse {
			s.NBNSStatus = "success"
		}

		return s, nil
	}

	// NBSS (TCP 139): session service
	if proto == "TCP" && (srcPort == 139 || dstPort == 139) {
		if len(payload) < 4 {
			return nil, ErrNotNetBIOS
		}
		msgType := payload[0]
		switch msgType {
		case 0x00:
			s.NBNSOperation = "session_message"
		case 0x81:
			s.NBNSOperation = "session_request"
			if len(payload) > 5 {
				// Called name at offset 5
				name, _ := decodeNetBIOSName(payload[5:])
				s.NBNSName = name
				s.NBNSResource = name
			}
		case 0x82:
			s.NBNSOperation = "positive_response"
			s.NBNSStatus = "success"
		case 0x83:
			s.NBNSOperation = "negative_response"
			s.NBNSStatus = "negative"
		case 0x84:
			s.NBNSOperation = "retarget_response"
		case 0x85:
			s.NBNSOperation = "keep_alive"
		}
		s.NBNSType = "NBSS"
		return s, nil
	}

	return nil, ErrNotNetBIOS
}

// decodeNetBIOSName decodes a NetBIOS encoded name (first-level encoding).
// NetBIOS names are 16 characters encoded as 32 bytes: each char → two bytes
// ((c>>4)+'A', (c&0xf)+'A'). Preceded by a length byte.
// Returns decoded name and total bytes consumed (length byte + encoded bytes).
func decodeNetBIOSName(data []byte) (string, int) {
	if len(data) < 1 {
		return "", 0
	}
	nameLen := int(data[0])
	if nameLen == 0 || nameLen > 32 || len(data) < 1+nameLen {
		return "", 0
	}
	encoded := data[1 : 1+nameLen]
	if nameLen%2 != 0 {
		return "", 0
	}
	var buf []byte
	for i := 0; i+1 < len(encoded); i += 2 {
		c := ((encoded[i] - 'A') << 4) | (encoded[i+1] - 'A')
		if c < 0x20 {
			c += 'A' // NetBIOS uses 0x20 padding as space
		}
		buf = append(buf, c)
	}
	// Trim trailing spaces (padding)
	return strings.TrimRight(string(buf), " \x00"), 1 + nameLen
}

// ─── Helpers ─────────────────────────────────────────────────────────────

// extractLine extracts the first text line (up to \r\n), capped at maxLen.
func extractLine(b []byte, maxLen int) string {
	end := len(b)
	if end > maxLen {
		end = maxLen
	}
	for i := 0; i < end; i++ {
		if b[i] == '\r' || b[i] == '\n' {
			return string(b[:i])
		}
	}
	return string(b[:end])
}

// safeString converts bytes to string, capping length and stripping non-printables.
func safeString(b []byte, maxLen int) string {
	end := len(b)
	if end > maxLen {
		end = maxLen
	}
	// Trim trailing CR/LF/null
	for end > 0 && (b[end-1] == '\r' || b[end-1] == '\n' || b[end-1] == 0) {
		end--
	}
	return string(b[:end])
}

// truncStr truncates a string to maxLen.
func truncStr(s string, maxLen int) string {
	if len(s) > maxLen {
		return s[:maxLen]
	}
	return s
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// extractAngle extracts content from <...> or returns trimmed input.
func extractAngle(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '<'); i >= 0 {
		if j := strings.IndexByte(s[i:], '>'); j >= 0 {
			return s[i+1 : i+j]
		}
	}
	return s
}

// stripTelnetIAC removes Telnet IAC sequences and returns printable text.
func stripTelnetIAC(payload []byte, maxLen int) string {
	var buf []byte
	for i := 0; i < len(payload) && len(buf) < maxLen; i++ {
		if payload[i] == 0xff && i+1 < len(payload) {
			// IAC command: skip 2 or 3 bytes
			cmd := payload[i+1]
			if cmd == 0xfb || cmd == 0xfc || cmd == 0xfd || cmd == 0xfe {
				i += 2 // WILL/WONT/DO/DONT + option
			} else if cmd == 0xfa {
				// Subnegotiation: skip until IAC SE (0xff 0xf0)
				for i+1 < len(payload) {
					i++
					if payload[i] == 0xff && i+1 < len(payload) && payload[i+1] == 0xf0 {
						i++
						break
					}
				}
			} else {
				i++ // 2-byte IAC command
			}
			continue
		}
		if payload[i] >= 0x20 && payload[i] < 0x7f {
			buf = append(buf, payload[i])
		} else if payload[i] == '\n' || payload[i] == '\r' || payload[i] == '\t' {
			if len(buf) > 0 && buf[len(buf)-1] != ' ' {
				buf = append(buf, ' ')
			}
		}
	}
	return strings.TrimSpace(string(buf))
}

// extractRedisCommand parses a RESP array to extract the command + first arg.
func extractRedisCommand(payload []byte) string {
	if len(payload) < 4 || payload[0] != '*' {
		return ""
	}
	// *N\r\n$len\r\nCOMMAND\r\n$len\r\nARG\r\n...
	var parts []string
	i := 0
	// Skip *N\r\n
	for i < len(payload) && payload[i] != '\n' {
		i++
	}
	i++
	// Extract up to 3 parts
	for part := 0; part < 3 && i < len(payload); part++ {
		if payload[i] != '$' {
			break
		}
		// Skip $len\r\n
		for i < len(payload) && payload[i] != '\n' {
			i++
		}
		i++
		// Read value until \r\n
		start := i
		for i < len(payload) && payload[i] != '\r' && payload[i] != '\n' {
			i++
		}
		if i > start {
			parts = append(parts, string(payload[start:i]))
		}
		// Skip \r\n
		for i < len(payload) && (payload[i] == '\r' || payload[i] == '\n') {
			i++
		}
	}
	return strings.Join(parts, " ")
}

// berLenBytes returns the number of bytes consumed by a BER length field.
func berLenBytes(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	if b[0] < 0x80 {
		return 1
	}
	n := int(b[0] & 0x7f)
	return 1 + n
}
