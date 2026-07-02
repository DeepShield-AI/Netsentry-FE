# SiteGuard custom Zeek policy for offline PCAP analysis.
# This script is loaded via `zeek -r <pcap> local.zeek` by the agent's
# batch processor to produce JSON logs consumed by the ingestion pipeline.

@load base/frameworks/logging
@load base/protocols/conn
@load base/protocols/dns
@load base/protocols/http
@load base/protocols/ssl
@load base/files/extract
@load base/frameworks/files

# Output JSON format (agent expects JSON, not TSV).
redef LogAscii::use_json = T;

# Disable rotation — we process each segment once.
redef Log::default_rotation_interval = 0 sec;

# Conn analysis settings.
redef Conn::analyzer_inactivity_timeout = 5 min;

# SSL/TLS — log certificates.
@load protocols/ssl/log-hostcerts-only

# DNS — log all queries (not just answers).
redef DNS::do_active_dns = F;

# File analysis — hash all transferred files.
@load frameworks/files/hash-all-files

# Notice framework (alerts).
@load base/frameworks/notice
