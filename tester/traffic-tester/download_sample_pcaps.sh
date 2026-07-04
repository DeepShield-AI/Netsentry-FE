#!/bin/bash
# Download sample PCAPs for testing SiteGuard application analysis.
# Sources: Wireshark wiki sample captures (direct .pcap links).
#
# Also generates a synthetic multi-app PCAP via scapy (requires python3+scapy).
#
# Usage: bash download_sample_pcaps.sh

set -e
PCAP_DIR="$(dirname "$0")/pcaps"
mkdir -p "$PCAP_DIR"
cd "$PCAP_DIR"

echo "Downloading sample PCAPs to $PCAP_DIR ..."

# Wireshark wiki direct-download links (verified working)
declare -A URLS=(
  [dns-queries.pcap]="https://wiki.wireshark.org/uploads/__moin_import__/attachments/SampleCaptures/dns.cap"
  [smtp-email.pcap]="https://wiki.wireshark.org/uploads/__moin_import__/attachments/SampleCaptures/smtp.pcap"
  [sip-voip.pcap]="https://wiki.wireshark.org/uploads/__moin_import__/attachments/SampleCaptures/SIP_CALL_RTP_G711"
  [mysql-query.pcap]="https://wiki.wireshark.org/uploads/__moin_import__/attachments/SampleCaptures/mysql_complete.pcap"
  [snmp.pcap]="https://wiki.wireshark.org/uploads/__moin_import__/attachments/SampleCaptures/snmp_usm.pcap"
)

for name in "${!URLS[@]}"; do
  if [ ! -f "$name" ]; then
    echo "  → $name"
    curl -sLo "$name" "${URLS[$name]}" || true
    # Verify it's actually a pcap (not HTML redirect)
    if file "$name" | grep -q "HTML"; then
      echo "    ✗ got HTML instead of pcap, removing"
      rm -f "$name"
    fi
  fi
done

# tcpreplay sample (large mixed traffic, ~4MB)
if [ ! -f http-web.pcap ]; then
  echo "  → http-web.pcap (tcpreplay sample, 4MB mixed traffic)"
  curl -sLo http-web.pcap "https://s3.amazonaws.com/tcpreplay-pcap-files/smallFlows.pcap" 2>/dev/null || true
  if [ -f http-web.pcap ] && file http-web.pcap | grep -q "HTML"; then
    rm -f http-web.pcap
  fi
fi

# Generate synthetic multi-app PCAP (covers 12+ application categories)
SCRIPT_DIR="$(dirname "$PCAP_DIR")"
if [ ! -f multi-app-test.pcap ] && command -v python3 &>/dev/null; then
  echo "  → multi-app-test.pcap (synthetic, scapy-generated)"
  python3 "$SCRIPT_DIR/generate_test_pcap.py" "$PCAP_DIR/multi-app-test.pcap" 2>/dev/null || true
fi

echo ""
echo "Done. Available PCAPs:"
ls -lh "$PCAP_DIR"/*.pcap "$PCAP_DIR"/*.pcapng "$PCAP_DIR"/*.cap 2>/dev/null || echo "  (none downloaded successfully)"
echo ""
echo "Usage examples:"
echo "  # List files:   curl http://localhost:8900/api/pcap/list"
echo "  # Replay:       curl -X POST http://localhost:8900/api/pcap/replay -d '{\"filename\":\"multi-app-test.pcap\",\"topspeed\":true}'"
echo "  # Upload:       curl -F file=@your.pcap http://localhost:8900/api/pcap/upload"
