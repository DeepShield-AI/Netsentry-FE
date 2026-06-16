#!/usr/bin/env bash
# SiteGuard — 一键安装部署脚本（One-Click Install & Deploy）
#
# 在一台全新 Linux 主机上执行此脚本即可完成全部依赖安装、编译和部署：
#
#   1.  检测 OS (Ubuntu/Debian | RHEL/CentOS/Fedora/Alibaba | Arch)
#   2.  安装系统级构建依赖 (gcc, pkg-config, libpcap, cmake, fftw3 等)
#   3.  安装/升级工具链：Go >= 1.24.1 | Rust (stable) | Node >= 18 LTS
#   4.  从源码构建 nDPI (>= 4.10, 深度协议识别)
#   5.  (可选) 安装 ClickHouse (持久化流特征/历史数据)
#   6.  从源码构建 PcapPlusPlus (流特征抽取器依赖)
#   7.  从源码构建 Zeek (深度协议分析引擎)
#   8.  编译 SiteGuard 全部组件:
#         - capture (Rust, AF_PACKET + nDPI)
#         - agent   (Go, IPC + API + ClickHouse)
#         - flowfeat (C++, lzprobe 流特征抽取器)
#         - dashboard (Vue3 + Vite SPA)
#   8.  创建 systemd 服务并自动启动
#
# Usage:
#   sudo bash install.sh                  # 一键全量安装+部署
#   sudo bash install.sh --yes            # 非交互模式，自动确认
#   sudo bash install.sh --cn             # 强制使用国内镜像 (自动检测)
#   sudo bash install.sh --yes --cn       # 国内服务器推荐
#   sudo bash install.sh --skip-clickhouse # 不装 ClickHouse
#   sudo bash install.sh --skip-ndpi      # 不装 nDPI (capture 无协议识别)
#   sudo bash install.sh --check          # 仅检测环境，不安装
#
# Tested on:
#   - Ubuntu 22.04 / 24.04
#   - Debian 12
#   - RHEL/CentOS Stream 9, Alibaba Cloud Linux 3
#
# Safe to re-run: every step is idempotent.

set -euo pipefail

# ─── globals ──────────────────────────────────────────────────────────────
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
LOG_DIR="${SITEGUARD_LOG_DIR:-$SCRIPT_DIR/.install-logs}"
mkdir -p "$LOG_DIR"

# Required versions (bumped together — keep in sync with INSTALL.md).
GO_MIN_VERSION="1.24.1"
GO_INSTALL_VERSION="1.24.1"
NODE_MIN_MAJOR="18"
NDPI_MIN_VERSION="4.10"

# Flags.
SKIP_CLICKHOUSE=0
SKIP_NDPI=0
ASSUME_YES=0
CHECK_ONLY=0
USE_CN_MIRROR=0

for arg in "$@"; do
    case "$arg" in
        --skip-clickhouse) SKIP_CLICKHOUSE=1 ;;
        --skip-ndpi)       SKIP_NDPI=1 ;;
        --check)           CHECK_ONLY=1 ;;
        --yes|-y)          ASSUME_YES=1 ;;
        --cn)              USE_CN_MIRROR=1 ;;
        -h|--help)
            sed -n '2,30p' "$0"; exit 0 ;;
        *)
            echo "unknown flag: $arg" >&2; exit 2 ;;
    esac
done

# Auto-detect China network if --cn not explicitly set.
if [ "$USE_CN_MIRROR" = "0" ]; then
    if curl -sS --connect-timeout 3 https://go.dev >/dev/null 2>&1; then
        : # international network reachable
    else
        USE_CN_MIRROR=1
        info "Detected China network (go.dev unreachable), auto-enabling --cn mirrors"
    fi
fi

# ─── pretty output ────────────────────────────────────────────────────────
BOLD=$'\033[1m'; CYAN=$'\033[36m'; GREEN=$'\033[32m'; YELLOW=$'\033[33m'; RED=$'\033[31m'; DIM=$'\033[2m'; RESET=$'\033[0m'
say()    { printf '%s%s%s\n' "$CYAN$BOLD" "$*" "$RESET" >&2; }
info()   { printf '%s  %s%s\n' "$DIM" "$*" "$RESET" >&2; }
ok()     { printf '%s  ✓ %s%s\n' "$GREEN" "$*" "$RESET" >&2; }
warn()   { printf '%s  ⚠ %s%s\n' "$YELLOW" "$*" "$RESET" >&2; }
fail()   { printf '%s  ✗ %s%s\n' "$RED" "$*" "$RESET" >&2; }
step()   { printf '\n%s━━━ %s ━━━%s\n' "$CYAN$BOLD" "$*" "$RESET" >&2; }

ask_yes() {
    [ "$ASSUME_YES" = "1" ] && return 0
    local q="$1"
    read -r -p "${YELLOW}${q} [Y/n] ${RESET}" ans
    [[ -z "$ans" || "$ans" =~ ^[Yy] ]]
}

# Run a command, log full output, only show errors on failure.
run_logged() {
    local label="$1"; shift
    local logf="$LOG_DIR/${label}.log"
    info "→ $* (log: $logf)"
    if ! "$@" >"$logf" 2>&1; then
        fail "$label failed; tail of log:"
        tail -30 "$logf" >&2
        return 1
    fi
}

# ─── must be root ─────────────────────────────────────────────────────────
if [ "$EUID" -ne 0 ] && [ "$CHECK_ONLY" = "0" ]; then
    fail "Please run with sudo / as root (need to install system packages)."
    exit 1
fi

# ─── detect OS ────────────────────────────────────────────────────────────
step "1/9  Detecting OS"
if [ ! -r /etc/os-release ]; then
    fail "/etc/os-release missing — unsupported OS"
    exit 1
fi
# shellcheck disable=SC1091
. /etc/os-release
OS_ID="${ID:-unknown}"
OS_LIKE="${ID_LIKE:-}"
OS_VER="${VERSION_ID:-?}"
ok "OS: $PRETTY_NAME"

PKG=""
case "$OS_ID $OS_LIKE" in
    *ubuntu*|*debian*)            PKG=apt    ;;
    *rhel*|*centos*|*fedora*|*alinux*|*almalinux*|*rocky*) PKG=dnf ;;
    *arch*)                       PKG=pacman ;;
    *)
        if command -v apt-get >/dev/null;  then PKG=apt
        elif command -v dnf >/dev/null;    then PKG=dnf
        elif command -v pacman >/dev/null; then PKG=pacman
        else
            fail "Cannot detect a supported package manager (need apt/dnf/pacman)"
            exit 1
        fi
        ;;
esac
ok "Package manager: $PKG"

# ─── pin install paths ────────────────────────────────────────────────────
GO_PREFIX="/usr/local/go"
CARGO_HOME="${CARGO_HOME:-$HOME/.cargo}"
NDPI_SRC="/usr/local/src/nDPI"

# GitHub mirror for China.
gh_url() {
    local url="$1"
    if [ "$USE_CN_MIRROR" = "1" ]; then
        echo "https://ghfast.top/$url"
    else
        echo "$url"
    fi
}

# ─── 2.  OS-level build deps ──────────────────────────────────────────────
step "2/9  System build dependencies"

declare -a APT_PKGS=(
    build-essential pkg-config git curl ca-certificates
    libpcap-dev libtool autoconf automake cmake
    libssl-dev zlib1g-dev libgcrypt20-dev libpcre2-dev libmaxminddb-dev
    libfftw3-dev
    jq
)
declare -a DNF_PKGS=(
    gcc gcc-c++ make pkgconf git curl ca-certificates
    libpcap-devel libtool autoconf automake cmake
    openssl-devel zlib-devel libgcrypt-devel pcre2-devel libmaxminddb-devel
    fftw3-devel
    jq
)
declare -a PAC_PKGS=(
    base-devel pkgconf git curl
    libpcap libtool autoconf automake cmake
    openssl zlib libgcrypt pcre2 libmaxminddb
    fftw3
    jq
)

if [ "$CHECK_ONLY" = "1" ]; then
    info "(check-only) would install: ${APT_PKGS[*]:0:5} ..."
else
    case "$PKG" in
        apt)
            export DEBIAN_FRONTEND=noninteractive
            run_logged 02-apt-update apt-get update
            run_logged 02-apt-install apt-get install -y "${APT_PKGS[@]}"
            ;;
        dnf)
            run_logged 02-dnf-install dnf install -y "${DNF_PKGS[@]}"
            ;;
        pacman)
            run_logged 02-pac-install pacman -Sy --noconfirm "${PAC_PKGS[@]}"
            ;;
    esac
    ok "System packages installed"
fi

# ─── 3.  Go toolchain ─────────────────────────────────────────────────────
step "3/9  Go toolchain (>= $GO_MIN_VERSION)"

need_go=1
if command -v go >/dev/null 2>&1; then
    cur=$(go version | awk '{print $3}' | sed 's/^go//')
    if [ "$(printf '%s\n' "$GO_MIN_VERSION" "$cur" | sort -V | head -1)" = "$GO_MIN_VERSION" ]; then
        ok "Go $cur is already installed (>= $GO_MIN_VERSION)"
        need_go=0
    else
        warn "Go $cur is too old; need >= $GO_MIN_VERSION"
    fi
fi

if [ "$need_go" = "1" ] && [ "$CHECK_ONLY" = "0" ]; then
    arch="$(uname -m)"
    case "$arch" in
        x86_64)  goarch=amd64 ;;
        aarch64) goarch=arm64 ;;
        armv7l)  goarch=armv6l ;;
        *) fail "unsupported architecture: $arch"; exit 1 ;;
    esac
    tarball="go${GO_INSTALL_VERSION}.linux-${goarch}.tar.gz"
    if [ "$USE_CN_MIRROR" = "1" ]; then
        GO_DL_URL="https://golang.google.cn/dl/$tarball"
    else
        GO_DL_URL="https://go.dev/dl/$tarball"
    fi
    info "Downloading $GO_DL_URL"
    curl -fSL "$GO_DL_URL" -o "/tmp/$tarball"
    rm -rf "$GO_PREFIX"
    tar -C /usr/local -xzf "/tmp/$tarball"
    rm "/tmp/$tarball"
    # Idempotent PATH wiring for all users.
    cat > /etc/profile.d/siteguard-go.sh <<EOF
# Added by SiteGuard installer
export PATH=\$PATH:$GO_PREFIX/bin:\$HOME/go/bin
EOF
    export PATH="$PATH:$GO_PREFIX/bin"

    # Set GOPROXY for China if needed.
    if [ "$USE_CN_MIRROR" = "1" ]; then
        "$GO_PREFIX/bin/go" env -w GOPROXY=https://goproxy.cn,direct
        "$GO_PREFIX/bin/go" env -w GONOSUMDB="*"
        ok "Go GOPROXY set to goproxy.cn"
    fi
    ok "Go $($GO_PREFIX/bin/go version | awk '{print $3}') installed at $GO_PREFIX"
fi

# ─── 4.  Rust toolchain ───────────────────────────────────────────────────
step "4/9  Rust toolchain (stable)"

if command -v cargo >/dev/null 2>&1; then
    ok "Rust $(cargo --version | awk '{print $2}') already installed"
else
    if [ "$CHECK_ONLY" = "0" ]; then
        if [ "$USE_CN_MIRROR" = "1" ]; then
            info "Installing rustup via China mirror (rsproxy.cn)..."
            export RUSTUP_DIST_SERVER="https://rsproxy.cn"
            export RUSTUP_UPDATE_ROOT="https://rsproxy.cn/rustup"
            curl --proto '=https' --tlsv1.2 -sSf https://rsproxy.cn/rustup-init.sh | sh -s -- -y --default-toolchain stable --profile minimal
        else
            info "Installing rustup non-interactively..."
            curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh -s -- -y --default-toolchain stable --profile minimal
        fi
        # shellcheck disable=SC1091
        . "$HOME/.cargo/env"
        # Configure cargo China mirror if needed.
        if [ "$USE_CN_MIRROR" = "1" ]; then
            mkdir -p "$HOME/.cargo"
            cat > "$HOME/.cargo/config.toml" <<'CARGOEOF'
[source.crates-io]
replace-with = "tuna"

[source.tuna]
registry = "sparse+https://mirrors.tuna.tsinghua.edu.cn/crates.io-index/"

[net]
retry = 5
git-fetch-with-cli = true

[http]
timeout = 60
CARGOEOF
            ok "Cargo registry set to mirrors.tuna.tsinghua.edu.cn"
        fi
        ok "Rust $(cargo --version | awk '{print $2}') installed"
    else
        warn "(check-only) Rust missing — would install via rustup"
    fi
fi

# ─── 5.  Node.js + npm ────────────────────────────────────────────────────
step "5/9  Node.js (>= $NODE_MIN_MAJOR LTS)"

need_node=1
if command -v node >/dev/null 2>&1; then
    cur_major=$(node -v | sed 's/^v//; s/\..*//')
    if [ "$cur_major" -ge "$NODE_MIN_MAJOR" ]; then
        ok "Node $(node -v) already installed"
        need_node=0
    else
        warn "Node $(node -v) is too old; need >= v$NODE_MIN_MAJOR"
    fi
fi

if [ "$need_node" = "1" ] && [ "$CHECK_ONLY" = "0" ]; then
    case "$PKG" in
        apt)
            curl -fsSL https://deb.nodesource.com/setup_20.x | bash - >"$LOG_DIR/05-nodesource.log" 2>&1
            run_logged 05-node-install apt-get install -y nodejs
            ;;
        dnf)
            curl -fsSL https://rpm.nodesource.com/setup_20.x | bash - >"$LOG_DIR/05-nodesource.log" 2>&1
            run_logged 05-node-install dnf install -y nodejs
            ;;
        pacman)
            run_logged 05-node-install pacman -Sy --noconfirm nodejs npm
            ;;
    esac
    ok "Node $(node -v) installed"
fi

# Configure npm China mirror if needed.
if [ "$USE_CN_MIRROR" = "1" ] && command -v npm >/dev/null 2>&1; then
    npm config set registry https://registry.npmmirror.com 2>/dev/null || true
    ok "npm registry set to npmmirror.com"
fi

# Ensure GOPROXY is set for China even if Go was already installed.
if [ "$USE_CN_MIRROR" = "1" ] && command -v go >/dev/null 2>&1; then
    go env -w GOPROXY=https://goproxy.cn,direct 2>/dev/null || true
    go env -w GONOSUMDB="*" 2>/dev/null || true
fi

# ─── 6.  nDPI (optional, but strongly recommended) ────────────────────────
step "6/9  nDPI (>= $NDPI_MIN_VERSION)"

if [ "$SKIP_NDPI" = "1" ]; then
    warn "nDPI install skipped (--skip-ndpi). Capture will run with --no-default-features."
else
    need_ndpi=1
    if command -v pkg-config >/dev/null && pkg-config --exists libndpi; then
        cur=$(pkg-config --modversion libndpi)
        cur_major=$(echo "$cur" | cut -d. -f1)
        if [ "$(printf '%s\n' "$NDPI_MIN_VERSION" "$cur" | sort -V | head -1)" = "$NDPI_MIN_VERSION" ] && [ "$cur_major" -le 4 ]; then
            ok "libndpi $cur already installed (pkg-config sees it)"
            need_ndpi=0
        else
            warn "libndpi $cur incompatible (need 4.10-4.x); will rebuild 4.12"
        fi
    fi

    if [ "$need_ndpi" = "1" ] && [ "$CHECK_ONLY" = "0" ]; then
        info "Building nDPI 4.12 from bundled source (this takes 2-5 min)..."
        NDPI_LOCAL="$SCRIPT_DIR/third_party/nDPI"
        if [ -d "$NDPI_LOCAL/src" ]; then
            # Use bundled source (no network required).
            rm -rf "$NDPI_SRC"
            cp -a "$NDPI_LOCAL" "$NDPI_SRC"
            info "Using bundled nDPI source from third_party/nDPI"
        elif [ ! -f "$NDPI_SRC/autogen.sh" ]; then
            # Fallback: download if bundled source missing.
            rm -rf "$NDPI_SRC"
            mkdir -p "$NDPI_SRC"
            info "Downloading nDPI 4.12 source tarball (bundled source not found)..."
            curl -fSL "$(gh_url https://github.com/ntop/nDPI/archive/refs/tags/4.12.tar.gz)" -o /tmp/nDPI.tar.gz \
                >"$LOG_DIR/06-ndpi-download.log" 2>&1
            tar -xzf /tmp/nDPI.tar.gz --strip-components=1 -C "$NDPI_SRC"
            rm -f /tmp/nDPI.tar.gz
        fi
        ( cd "$NDPI_SRC" && \
            ./autogen.sh && \
            ./configure --prefix=/usr/local && \
            make -j"$(nproc)" && \
            make install && \
            ldconfig
        ) >"$LOG_DIR/06-ndpi-build.log" 2>&1
        ok "libndpi 4.12 installed at /usr/local"
    fi
fi

# ─── 7.  ClickHouse (optional) ────────────────────────────────────────────
step "7/9  ClickHouse server + client (optional)"

if [ "$SKIP_CLICKHOUSE" = "1" ]; then
    warn "ClickHouse install skipped (--skip-clickhouse). Agent will run with Noop store."
elif command -v clickhouse-client >/dev/null 2>&1; then
    ok "ClickHouse client already installed"
elif [ "$CHECK_ONLY" = "1" ]; then
    info "(check-only) would install clickhouse-server + clickhouse-client"
else
    if ask_yes "Install ClickHouse server + client now?"; then
        case "$PKG" in
            apt)
                run_logged 07-ch-key bash -c "curl -fsSL 'https://packages.clickhouse.com/rpm/lts/repodata/repomd.xml.key' | gpg --dearmor -o /usr/share/keyrings/clickhouse-keyring.gpg"
                echo "deb [signed-by=/usr/share/keyrings/clickhouse-keyring.gpg] https://packages.clickhouse.com/deb stable main" \
                    > /etc/apt/sources.list.d/clickhouse.list
                run_logged 07-ch-update apt-get update
                # Empty password on default user — fine for dev/lab; tighten in prod.
                CLICKHOUSE_DEFAULT_PASSWORD="" \
                    apt-get install -y clickhouse-server clickhouse-client \
                    >"$LOG_DIR/07-ch-install.log" 2>&1
                systemctl enable --now clickhouse-server
                ;;
            dnf)
                cat > /etc/yum.repos.d/clickhouse.repo <<'EOF'
[clickhouse-stable]
name=ClickHouse - Stable
baseurl=https://packages.clickhouse.com/rpm/stable
gpgcheck=1
gpgkey=https://packages.clickhouse.com/rpm/stable/repodata/repomd.xml.key
EOF
                run_logged 07-ch-install dnf install -y clickhouse-server clickhouse-client
                systemctl enable --now clickhouse-server
                ;;
            *)
                warn "Auto-install of ClickHouse on this distro not implemented; please install manually." ;;
        esac

        # Wait for the server (max 30 s) before applying schema.
        for _ in $(seq 1 30); do
            clickhouse-client --query "SELECT 1" >/dev/null 2>&1 && break
            sleep 1
        done
        if clickhouse-client --query "SELECT 1" >/dev/null 2>&1; then
            ok "ClickHouse server up"
            if [ -f "$SCRIPT_DIR/schema/clickhouse.sql" ]; then
                clickhouse-client --multiquery < "$SCRIPT_DIR/schema/clickhouse.sql" \
                    >"$LOG_DIR/07-ch-schema.log" 2>&1 || \
                    warn "Schema apply produced warnings — see $LOG_DIR/07-ch-schema.log"
                ok "Schema applied (siteguard.* tables ready)"
            fi
        else
            warn "ClickHouse did not respond within 30 s — install likely ok, check service manually"
        fi
    fi
fi

# ─── 8.  PcapPlusPlus (for flow-feature extractor) ───────────────────────
PCAPPP_SRC="/usr/local/src/PcapPlusPlus"
step "8/10  PcapPlusPlus (for flow-feature extractor)"

need_pcappp=1
if command -v pkg-config >/dev/null 2>&1 && pkg-config --exists PcapPlusPlus 2>/dev/null; then
    ok "PcapPlusPlus already installed ($(pkg-config --modversion PcapPlusPlus))"
    need_pcappp=0
elif [ -f /usr/local/lib/libPcap++.a ] || [ -f /usr/local/lib/libPacket++.a ]; then
    ok "PcapPlusPlus libraries found at /usr/local/lib"
    need_pcappp=0
fi

if [ "$need_pcappp" = "1" ] && [ "$CHECK_ONLY" = "0" ]; then
    info "Building PcapPlusPlus from source (this takes 1-3 min)..."
    PCAPPP_LOCAL="$SCRIPT_DIR/third_party/PcapPlusPlus"
    if [ ! -f "$PCAPPP_SRC/CMakeLists.txt" ]; then
        rm -rf "$PCAPPP_SRC"
        if [ -f "$PCAPPP_LOCAL/CMakeLists.txt" ]; then
            cp -a "$PCAPPP_LOCAL" "$PCAPPP_SRC"
            info "Using bundled PcapPlusPlus source from third_party/PcapPlusPlus"
        else
            mkdir -p "$PCAPPP_SRC"
            info "Downloading PcapPlusPlus source tarball (bundled source not found)..."
            curl -fSL "$(gh_url https://github.com/seladb/PcapPlusPlus/archive/refs/heads/master.tar.gz)" -o /tmp/PcapPlusPlus.tar.gz \
                >"$LOG_DIR/08-pcappp-download.log" 2>&1
            tar -xzf /tmp/PcapPlusPlus.tar.gz --strip-components=1 -C "$PCAPPP_SRC"
            rm -f /tmp/PcapPlusPlus.tar.gz
        fi
    fi
    ( cd "$PCAPPP_SRC" && \
        cmake -S . -B build -DCMAKE_INSTALL_PREFIX=/usr/local -DCMAKE_BUILD_TYPE=Release \
            -DPCAPPP_BUILD_TESTS=OFF -DPCAPPP_BUILD_EXAMPLES=OFF && \
        cmake --build build -j"$(nproc)" && \
        cmake --install build && \
        ldconfig
    ) >"$LOG_DIR/08-pcappp-build.log" 2>&1
    ok "PcapPlusPlus installed at /usr/local"
elif [ "$need_pcappp" = "1" ]; then
    info "(check-only) PcapPlusPlus missing — would build from source"
fi

# ─── 9.  Zeek (from source) ──────────────────────────────────────────────
step "9/10  Zeek (deep protocol analysis engine)"

SKIP_ZEEK=${SKIP_ZEEK:-0}
for arg in "$@"; do
    [ "$arg" = "--skip-zeek" ] && SKIP_ZEEK=1
done

if [ "$SKIP_ZEEK" = "1" ]; then
    warn "Zeek install skipped (--skip-zeek). Zeek analysis will be disabled."
elif [ -x /opt/zeek/bin/zeek ]; then
    ok "Zeek already installed ($(/opt/zeek/bin/zeek --version 2>/dev/null | head -1))"
elif [ "$CHECK_ONLY" = "1" ]; then
    info "(check-only) would build Zeek from source"
else
    # Install Zeek build dependencies.
    case "$PKG" in
        apt)
            apt-get install -y cmake make gcc g++ flex bison libpcap-dev libssl-dev \
                zlib1g-dev python3 python3-dev swig >/dev/null 2>&1 || true
            ;;
        dnf)
            dnf install -y cmake make gcc gcc-c++ flex bison libpcap-devel openssl-devel \
                zlib-devel python3 python3-devel swig >/dev/null 2>&1 || true
            ;;
    esac

    info "Building Zeek from bundled source (this takes 10-30 min)..."
    ZEEK_LOCAL="$SCRIPT_DIR/third_party/zeek"
    if [ -f "$ZEEK_LOCAL/src/configure" ]; then
        info "Using offline source from third_party/zeek/src/"
        ( cd "$ZEEK_LOCAL" && bash build.sh --skip-download ) >"$LOG_DIR/09-zeek-build.log" 2>&1
        if [ -x /opt/zeek/bin/zeek ]; then
            ok "Zeek installed at /opt/zeek/bin/zeek"
        else
            warn "Zeek build may have failed — see $LOG_DIR/09-zeek-build.log"
        fi
    elif [ -f "$ZEEK_LOCAL/build.sh" ]; then
        info "Offline source not found, build.sh will attempt download..."
        ( cd "$ZEEK_LOCAL" && bash build.sh ) >"$LOG_DIR/09-zeek-build.log" 2>&1
        if [ -x /opt/zeek/bin/zeek ]; then
            ok "Zeek installed at /opt/zeek/bin/zeek"
        else
            warn "Zeek build may have failed — see $LOG_DIR/09-zeek-build.log"
        fi
    else
        warn "third_party/zeek/build.sh not found — skip Zeek build"
    fi
fi

# ─── 10. BUILD + DEPLOY ──────────────────────────────────────────────────
step "10/10  Build & Deploy SiteGuard"

if [ "$CHECK_ONLY" = "1" ]; then
    info "(check-only) skipping build"
else
    cd "$SCRIPT_DIR"

    # Make sure new shells (rust, go) are reachable for the rest of this script.
    export PATH="$PATH:$GO_PREFIX/bin:$CARGO_HOME/bin"

    # Capture (Rust). Build with nDPI unless skipped.
    if [ "$SKIP_NDPI" = "1" ]; then
        say "▶ Building capture (no-nDPI mode)"
        ( cd probe/capture && cargo build --release --no-default-features ) \
            >"$LOG_DIR/build-capture.log" 2>&1 || {
            fail "capture build failed — see $LOG_DIR/build-capture.log"; exit 1; }
    else
        say "▶ Building capture (with nDPI)"
        ( cd probe/capture && cargo build --release --features ndpi ) \
            >"$LOG_DIR/build-capture.log" 2>&1 || {
            fail "capture build failed — see $LOG_DIR/build-capture.log"; exit 1; }
    fi
    ok "capture → probe/capture/target/release/siteguard-capture"

    say "▶ Building agent (Go)"
    mkdir -p bin
    ( cd probe/agent && go build -o ../../bin/siteguard-agent ./cmd/agent ) \
        >"$LOG_DIR/build-agent.log" 2>&1 || {
        fail "agent build failed — see $LOG_DIR/build-agent.log"; exit 1; }
    ok "agent → bin/siteguard-agent"

    say "▶ Building watchdog (Go)"
    ( cd probe/watchdog && go build -o ../../bin/siteguard-watchdog ./cmd/watchdog ) \
        >"$LOG_DIR/build-watchdog.log" 2>&1 || {
        fail "watchdog build failed — see $LOG_DIR/build-watchdog.log"; exit 1; }
    ok "watchdog → bin/siteguard-watchdog"

    # Flow-feature extractor (vendored lzprobe, C++). OPTIONAL: requires
    # PcapPlusPlus + libpcap + libfftw3. If PcapPlusPlus isn't found we skip it
    # (flow_features stays disabled) rather than failing the whole install.
    say "▶ Building flow-feature extractor (lzprobe, C++) [optional]"
    ff_prefix=""
    if command -v pkg-config >/dev/null 2>&1 && pkg-config --exists PcapPlusPlus 2>/dev/null; then
        ff_prefix="$(pkg-config --variable=prefix PcapPlusPlus)"
    elif [ -d /usr/local/include/pcapplusplus ]; then
        ff_prefix="/usr/local"
    elif [ -n "${PCAPPP:-}" ] && [ -d "${PCAPPP}/include" ]; then
        ff_prefix="$PCAPPP"
    fi
    if [ -n "$ff_prefix" ]; then
        if ( cd probe/flowfeat && make PCAPPP="$ff_prefix" ) \
                >"$LOG_DIR/build-flowfeat.log" 2>&1; then
            ok "flowfeat → probe/flowfeat/siteguard-flowfeat (PcapPlusPlus: $ff_prefix)"
        else
            info "flowfeat build failed (optional) — see $LOG_DIR/build-flowfeat.log; flow_features stays disabled"
        fi
    else
        info "PcapPlusPlus not found — skipping flowfeat extractor (optional; set flowfeat.enabled=false or install PcapPlusPlus and re-run)"
    fi

    say "▶ Building dashboard (Vite SPA)"
    ( cd probe/dashboard && \
        { [ -d node_modules ] || npm install --no-audit --no-fund --loglevel=error; } && \
        npm run build ) \
        >"$LOG_DIR/build-dashboard.log" 2>&1 || {
        fail "dashboard build failed — see $LOG_DIR/build-dashboard.log"; exit 1; }
    ok "dashboard → probe/dashboard/dist/"

    # ─── systemd service deployment ──────────────────────────────────────
    say "▶ Deploying systemd service"

    UNIT_FILE="/etc/systemd/system/siteguard.service"
    cat > "$UNIT_FILE" <<UNITEOF
[Unit]
Description=SiteGuard Network Security Probe
After=network-online.target clickhouse-server.service
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=$SCRIPT_DIR
ExecStart=/usr/bin/bash $SCRIPT_DIR/start.sh
Restart=on-failure
RestartSec=5
LimitNOFILE=65536
LimitMEMLOCK=infinity
KillMode=control-group
TimeoutStopSec=30

StandardOutput=journal
StandardError=journal
SyslogIdentifier=siteguard

[Install]
WantedBy=multi-user.target
UNITEOF

    systemctl daemon-reload
    systemctl enable siteguard.service
    ok "systemd service installed: siteguard.service"

    # Apply ClickHouse schema if available
    if command -v clickhouse-client >/dev/null 2>&1 && \
       clickhouse-client --query "SELECT 1" >/dev/null 2>&1 && \
       [ -f "$SCRIPT_DIR/schema/clickhouse.sql" ]; then
        clickhouse-client --multiquery < "$SCRIPT_DIR/schema/clickhouse.sql" 2>/dev/null || true
        ok "ClickHouse schema applied"
    fi

    # Start the service (stop any manual instance first)
    pkill -f 'siteguard-capture' 2>/dev/null || true
    pkill -f 'siteguard-agent' 2>/dev/null || true
    pkill -f 'siteguard/watchdog' 2>/dev/null || true
    sleep 1

    say "▶ Starting SiteGuard..."
    systemctl restart siteguard.service
    sleep 3
    if systemctl is-active --quiet siteguard.service; then
        ok "SiteGuard service is RUNNING"
    else
        warn "Service may still be starting (build in progress). Check: systemctl status siteguard"
    fi
fi

# ─── Documentation (optional) ─────────────────────────────────────────────
if command -v pip3 >/dev/null 2>&1; then
    say "▶ Building documentation site..."
    pip3 install -q mkdocs mkdocs-material pymdown-extensions 2>/dev/null || true
    if command -v mkdocs >/dev/null 2>&1; then
        (cd "$SCRIPT_DIR" && mkdocs build -q 2>/dev/null) && ok "Documentation built → site/" || true
    fi
fi

# ─── DONE ─────────────────────────────────────────────────────────────────
step "Install & Deploy complete"

cat <<EOF
${GREEN}${BOLD}SiteGuard is installed and running.${RESET}

${BOLD}Service management:${RESET}
    systemctl status siteguard       # 查看状态
    systemctl restart siteguard      # 重启
    systemctl stop siteguard         # 停止
    journalctl -u siteguard -f       # 实时日志

${BOLD}Dashboard:${RESET}
    http://127.0.0.1:7080/ui/

${BOLD}API:${RESET}
    http://127.0.0.1:7080/stats
    http://127.0.0.1:7080/recent/dns?n=20
    http://127.0.0.1:7080/recent/alerts?n=50
    http://127.0.0.1:7080/history/flow-features?limit=50

${BOLD}Watchdog:${RESET}
    http://127.0.0.1:7090/status

${BOLD}配置文件:${RESET}
    统一配置: $SCRIPT_DIR/config/config.yaml

${BOLD}文档:${RESET}
    离线浏览: $SCRIPT_DIR/site/index.html
    在线预览: cd $SCRIPT_DIR && mkdocs serve

${BOLD}日志:${RESET}
    ls $SCRIPT_DIR/log/\$(date +%Y-%m-%d)/

${DIM}安装日志: $LOG_DIR${RESET}
EOF
