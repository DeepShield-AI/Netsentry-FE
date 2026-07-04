"""
PCAP Replay module — replay .pcap/.pcapng files via tcpreplay.

Supports:
  - Single file replay at original speed or multiplied speed
  - Loop replay (repeat N times)
  - Speed multiplier (e.g. 2x, 10x, topspeed)
  - List available PCAP files in the pcaps/ directory
  - Upload new PCAP files

Requires: tcpreplay (apt install tcpreplay)
"""

import os
import re
import shutil
import subprocess
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Optional


# Default directory for PCAP files
PCAP_DIR = Path(__file__).parent.parent / "pcaps"
PCAP_DIR.mkdir(exist_ok=True)


@dataclass
class ReplayResult:
    """Result of a PCAP replay run."""
    protocol: str = "PCAP-Replay"
    packets_sent: int = 0
    duration_ms: float = 0.0
    details: str = ""
    errors: list = field(default_factory=list)
    filename: str = ""
    file_size: int = 0


def list_pcaps() -> list[dict]:
    """List available PCAP files with metadata."""
    files = []
    for f in sorted(PCAP_DIR.iterdir()):
        if f.suffix.lower() in ('.pcap', '.pcapng', '.cap'):
            info = _pcap_info(f)
            files.append({
                "name": f.name,
                "size": f.stat().st_size,
                "size_human": _human_size(f.stat().st_size),
                "packets": info.get("packets", 0),
                "duration_s": info.get("duration_s", 0),
                "protocols": info.get("protocols", ""),
            })
    return files


def replay_pcap(
    filename: str,
    iface: str = "eth0",
    speed: float = 1.0,
    topspeed: bool = False,
    loop: int = 1,
    limit: int = 0,
) -> ReplayResult:
    """
    Replay a PCAP file using tcpreplay.

    Args:
        filename: Name of file in pcaps/ directory
        iface: Network interface to replay on
        speed: Speed multiplier (e.g. 2.0 = 2x speed)
        topspeed: If True, replay as fast as possible
        loop: Number of times to loop the replay
        limit: Max packets to send (0 = all)
    """
    result = ReplayResult(filename=filename)

    # Validate
    filepath = PCAP_DIR / filename
    if not filepath.exists():
        result.errors.append(f"File not found: {filename}")
        return result
    if not filepath.suffix.lower() in ('.pcap', '.pcapng', '.cap'):
        result.errors.append(f"Not a PCAP file: {filename}")
        return result

    result.file_size = filepath.stat().st_size

    # Check tcpreplay is available
    if not shutil.which("tcpreplay"):
        result.errors.append("tcpreplay not installed (apt install tcpreplay)")
        return result

    # Build command
    cmd = ["tcpreplay", "--intf1=" + iface]

    if topspeed:
        cmd.append("--topspeed")
    elif speed != 1.0:
        cmd.append(f"--multiplier={speed}")

    if loop > 1:
        cmd.append(f"--loop={loop}")

    if limit > 0:
        cmd.append(f"--limit={limit}")

    # Quiet output but we'll parse stats from stderr
    cmd.append("--stats=0")
    cmd.append(str(filepath))

    # Execute
    t0 = time.time()
    try:
        proc = subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            timeout=300,  # 5 min max
        )
        elapsed = (time.time() - t0) * 1000
        result.duration_ms = elapsed

        # Parse output for stats
        output = proc.stdout + "\n" + proc.stderr
        result.details = f"cmd: {' '.join(cmd)}"

        # tcpreplay prints: "Actual: N packets (M bytes) sent in X.XX seconds"
        m = re.search(r'Actual:\s+(\d+)\s+packets.*?sent in\s+([\d.]+)\s+seconds', output)
        if m:
            result.packets_sent = int(m.group(1))
            result.details += f"\n{m.group(0)}"
        else:
            # Try alternative output format
            m2 = re.search(r'(\d+)\s+packets', output)
            if m2:
                result.packets_sent = int(m2.group(1))

        if proc.returncode != 0:
            err_msg = proc.stderr.strip() or proc.stdout.strip()
            result.errors.append(f"tcpreplay exit {proc.returncode}: {err_msg[:200]}")

    except subprocess.TimeoutExpired:
        result.duration_ms = 300000
        result.errors.append("Replay timed out (5 min limit)")
    except Exception as e:
        result.errors.append(str(e))

    return result


def _pcap_info(filepath: Path) -> dict:
    """Get basic PCAP file info using capinfos (if available)."""
    info = {"packets": 0, "duration_s": 0, "protocols": ""}
    capinfos = shutil.which("capinfos")
    if not capinfos:
        return info
    try:
        proc = subprocess.run(
            [capinfos, "-c", "-u", str(filepath)],
            capture_output=True, text=True, timeout=10,
        )
        for line in proc.stdout.splitlines():
            if "Number of packets" in line:
                m = re.search(r'(\d+)', line.split(":")[-1])
                if m:
                    info["packets"] = int(m.group(1))
            if "Capture duration" in line:
                m = re.search(r'([\d.]+)', line.split(":")[-1])
                if m:
                    info["duration_s"] = round(float(m.group(1)), 2)
    except Exception:
        pass
    return info


def _human_size(nbytes: int) -> str:
    """Convert bytes to human-readable string."""
    for unit in ('B', 'KB', 'MB', 'GB'):
        if nbytes < 1024:
            return f"{nbytes:.1f} {unit}" if unit != 'B' else f"{nbytes} B"
        nbytes /= 1024
    return f"{nbytes:.1f} TB"
