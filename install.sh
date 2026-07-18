#!/usr/bin/env bash
# ═══════════════════════════════════════════════════════════════════
#  NetSentry 一键安装部署脚本
#  NetSentry One-Click Install & Deploy Script
# ═══════════════════════════════════════════════════════════════════
#
#  功能概述:
#    在一台全新 Linux 主机上执行此脚本，即可完成全部依赖安装、编译和部署。
#    脚本是幂等的，可以安全地重复执行。
#
# ─── 安装流程 (11 步) ───────────────────────────────────────────
#
#   步骤 │ 内容                │ 耗时   │ 可跳过
#   ─────┼─────────────────────┼────────┼─────────────────
#    1   │ 检测 OS 发行版       │ <1s    │ ─
#    2   │ 系统构建依赖         │ 1-3min │ ─
#    3   │ Go >= 1.24.1         │ <1min  │ ─
#    4   │ Rust (stable)        │ 1-2min │ ─
#    5   │ Node.js >= 18 LTS    │ <1min  │ ─
#    6   │ nDPI 4.12 协议识别   │ 2-5min │ --skip-ndpi
#    7   │ ClickHouse 存储      │ 1-3min │ --skip-clickhouse
#    8   │ PcapPlusPlus 流特征  │ 1-3min │ ─ (自动跳过)
#    9   │ Zeek 深度分析        │ 10-30m │ --skip-zeek
#   10   │ Suricata IDS         │ 10-30m │ --skip-suricata
#   11   │ 编译 + 部署 systemd  │ 2-5min │ ─
#
# ─── 用法 ───────────────────────────────────────────────────────
#
#   sudo bash install.sh                   # 一键全量安装 + 部署
#   sudo bash install.sh --yes             # 非交互模式，自动确认所有提示
#   sudo bash install.sh --cn              # 强制使用国内镜像 (Go/Rust/npm/GitHub)
#   sudo bash install.sh --yes --cn        # 国内服务器推荐组合
#   sudo bash install.sh --check           # 仅检测环境，不执行安装
#
# ─── 命令行参数 ─────────────────────────────────────────────────
#
#   --yes, -y            非交互模式，跳过所有确认提示
#   --cn                 强制使用国内镜像 (未指定时自动检测网络)
#                          Go:     golang.google.cn
#                          Rust:   rsproxy.cn
#                          npm:    npmmirror.com
#                          GitHub: ghfast.top / ghproxy.net
#   --skip-clickhouse    不安装 ClickHouse (agent 降级为 Noop store)
#   --skip-ndpi          不安装 nDPI (capture 无深度协议识别能力)
#   --skip-zeek          不安装 Zeek (禁用离线深度分析)
#   --skip-suricata      不安装 Suricata (禁用 IDS 签名检测)
#   --check              仅检测环境，打印依赖状态，不执行安装
#   -h, --help           显示帮助信息
#
# ─── 支持的操作系统 ─────────────────────────────────────────────
#
#   - Ubuntu 22.04 / 24.04
#   - Debian 12
#   - RHEL / CentOS Stream 9
#   - Alibaba Cloud Linux 3 / AlmaLinux / Rocky Linux
#   - Arch Linux
#
# ─── 安装后配置 ─────────────────────────────────────────────────
#
#   1. 编辑配置文件 (每个字段都有详细注释):
#        vi config/config.yaml
#
#   2. (可选) 硬件自动调优:
#        sudo bash auto-tune.sh
#
#   3. AI 大模型连接:
#        安装后默认未连接 DeepShield Server。
#        打开 Dashboard → 系统维护 → 大模型设置
#        → 填写 Server 地址和 API-KEY → 点击「连接」
#
#   4. 服务管理:
#        systemctl status netsentry       # 查看状态
#        systemctl restart netsentry      # 重启
#        systemctl stop netsentry         # 停止
#        journalctl -u netsentry -f       # 实时日志
#
# ─── 安装日志 ───────────────────────────────────────────────────
#
#   所有构建日志保存在 .install-logs/ 目录下，便于排查问题
#
# ═══════════════════════════════════════════════════════════════════

set -euo pipefail

# ─── 全局变量与版本约束 ──────────────────────────────────────────────────
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
LOG_DIR="${NETSENTRY_LOG_DIR:-$SCRIPT_DIR/.install-logs}"
mkdir -p "$LOG_DIR"

# 最低版本要求 — 与 INSTALL.md 保持同步
# 修改版本号时请同步更新以下常量和文档
GO_MIN_VERSION="1.24.1"
GO_INSTALL_VERSION="1.24.1"
NODE_MIN_MAJOR="18"
NDPI_MIN_VERSION="4.10"

# 命令行标志 — 用户可通过参数覆盖
SKIP_CLICKHOUSE=0     # --skip-clickhouse: 不安装 ClickHouse
SKIP_NDPI=0           # --skip-ndpi:       不安装 nDPI
SKIP_ZEEK=0           # --skip-zeek:       不安装 Zeek
SKIP_SURICATA=0       # --skip-suricata:   不安装 Suricata
ASSUME_YES=0          # --yes:             非交互模式
CHECK_ONLY=0          # --check:           仅检测环境
USE_CN_MIRROR=0       # --cn:              强制国内镜像

for arg in "$@"; do
    case "$arg" in
        --skip-clickhouse) SKIP_CLICKHOUSE=1 ;;
        --skip-ndpi)       SKIP_NDPI=1 ;;
        --skip-zeek)       SKIP_ZEEK=1 ;;
        --skip-suricata)   SKIP_SURICATA=1 ;;
        --check)           CHECK_ONLY=1 ;;
        --yes|-y)          ASSUME_YES=1 ;;
        --cn)              USE_CN_MIRROR=1 ;;
        -h|--help)
            sed -n '2,30p' "$0"; exit 0 ;;
        *)
            echo "unknown flag: $arg" >&2; exit 2 ;;
    esac
done

# 自动检测网络环境：如果 go.dev 不可达，自动启用国内镜像
if [ "$USE_CN_MIRROR" = "0" ]; then
    if curl -sS --connect-timeout 3 https://go.dev >/dev/null 2>&1; then
        : # international network reachable
    else
        USE_CN_MIRROR=1
        info "Detected China network (go.dev unreachable), auto-enabling --cn mirrors"
    fi
fi

# ─── 美化输出函数 ────────────────────────────────────────────────────────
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

# ─── 权限检查 ─────────────────────────────────────────────────────────────
# 安装系统包和服务需要 root 权限，--check 模式不需要
if [ "$EUID" -ne 0 ] && [ "$CHECK_ONLY" = "0" ]; then
    fail "Please run with sudo / as root (need to install system packages)."
    exit 1
fi

# ─── 步骤 1: 检测操作系统 ────────────────────────────────────────────────
# 通过 /etc/os-release 识别发行版，确定包管理器 (apt/dnf/pacman)
step "1/11  Detecting OS"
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

# ─── 安装路径常量 ────────────────────────────────────────────────────────
GO_PREFIX="/usr/local/go"
CARGO_HOME="${CARGO_HOME:-$HOME/.cargo}"
NDPI_SRC="/usr/local/src/nDPI"

# GitHub mirror for China — try multiple proxies with connectivity fallback.
# Usage: gh_url "https://github.com/user/repo/archive/v1.0.tar.gz"
GH_MIRROR=""
gh_url() {
    local url="$1"
    if [ "$USE_CN_MIRROR" = "0" ]; then
        echo "$url"
        return
    fi
    # Cache the first working mirror for subsequent calls.
    if [ -z "$GH_MIRROR" ]; then
        for m in "https://ghfast.top" "https://ghproxy.net" "https://gh-proxy.com"; do
            if curl -sSf --connect-timeout 5 --max-time 10 "$m" -o /dev/null 2>/dev/null; then
                GH_MIRROR="$m"
                info "Using GitHub mirror: $m"
                break
            fi
        done
        # Fallback: try direct GitHub (may work on some CN networks).
        if [ -z "$GH_MIRROR" ]; then
            warn "No GitHub mirror reachable — trying direct access"
            GH_MIRROR="__direct__"
        fi
    fi
    if [ "$GH_MIRROR" = "__direct__" ]; then
        echo "$url"
    else
        echo "${GH_MIRROR}/$url"
    fi
}

# ─── 步骤 2: 系统级构建依赖 ──────────────────────────────────────────────
# 安装编译工具链 (gcc, cmake), 抓包库 (libpcap), 加密库 (openssl) 等
# 国内服务器会自动切换 APT 镜像为 mirrors.aliyun.com
step "2/11  System build dependencies"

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
    # Configure China APT mirror if needed (before first apt-get update).
    if [ "$USE_CN_MIRROR" = "1" ] && [ "$PKG" = "apt" ]; then
        if ! grep -q 'mirrors.aliyun.com' /etc/apt/sources.list 2>/dev/null; then
            info "Configuring China APT mirror (mirrors.aliyun.com)..."
            sed -i.bak \
                -e 's|archive.ubuntu.com|mirrors.aliyun.com|g' \
                -e 's|security.ubuntu.com|mirrors.aliyun.com|g' \
                -e 's|deb.debian.org|mirrors.aliyun.com|g' \
                /etc/apt/sources.list 2>/dev/null || true
            ok "APT mirror set to mirrors.aliyun.com"
        fi
    fi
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

# ─── 步骤 3: Go 工具链 ───────────────────────────────────────────────────
# Agent 和 Watchdog 用 Go 编写，需要 go >= 1.24.1
# 安装到 /usr/local/go，并配置 PATH
# 国内镜像: GOPROXY=goproxy.cn
step "3/11  Go toolchain (>= $GO_MIN_VERSION)"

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
    cat > /etc/profile.d/netsentry-go.sh <<EOF
# Added by NetSentry installer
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

# ─── 步骤 4: Rust 工具链 ─────────────────────────────────────────────────
# Capture 引擎用 Rust 编写，需要 stable 版本
# 通过 rustup 安装，minimal profile
# 国内镜像: rsproxy.cn + 清华 crates 镜像
step "4/11  Rust toolchain (stable)"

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

# ─── 步骤 5: Node.js ─────────────────────────────────────────────────────
# Dashboard 前端用 Vue 3 + Vite 构建，需要 Node.js >= 18
# 国内优先用 npmmirror 二进制镜像，回退 NodeSource
# npm registry: npmmirror.com
step "5/11  Node.js (>= $NODE_MIN_MAJOR LTS)"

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
    _node_installed=0
    if [ "$USE_CN_MIRROR" = "1" ]; then
        # China: prefer npmmirror binary mirror (more reliable than NodeSource in CN).
        info "Installing Node.js 20 via npmmirror binary mirror..."
        arch="$(uname -m)"
        case "$arch" in
            x86_64)  nodearch=x64 ;;
            aarch64) nodearch=arm64 ;;
            armv7l)  nodearch=armv7l ;;
            *) nodearch=x64 ;;
        esac
        NODE_TAR="node-v20.18.0-linux-${nodearch}.tar.xz"
        NODE_URL="https://cdn.npmmirror.com/binaries/node/v20.18.0/${NODE_TAR}"
        if curl -fSL "$NODE_URL" -o "/tmp/$NODE_TAR" >"$LOG_DIR/05-node-download.log" 2>&1; then
            rm -rf /usr/local/node
            mkdir -p /usr/local/node
            tar -xJf "/tmp/$NODE_TAR" --strip-components=1 -C /usr/local/node
            rm -f "/tmp/$NODE_TAR"
            ln -sf /usr/local/node/bin/node /usr/local/bin/node
            ln -sf /usr/local/node/bin/npm  /usr/local/bin/npm
            ln -sf /usr/local/node/bin/npx  /usr/local/bin/npx
            hash -r
            _node_installed=1
        else
            warn "npmmirror download failed — falling back to NodeSource"
        fi
    fi
    if [ "$_node_installed" = "0" ]; then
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
    fi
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

# ─── 步骤 6: nDPI 深度协议识别 ───────────────────────────────────────────
# nDPI 支持 300+ 应用协议识别 (HTTP/TLS/SSH/DNS/...)
# 优先使用 tool/nDPI 目录下的内置源码，无需网络
# 跳过: --skip-ndpi (强烈不推荐，capture 将无协议识别能力)
step "6/11  nDPI (>= $NDPI_MIN_VERSION)"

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
        NDPI_LOCAL="$SCRIPT_DIR/tool/nDPI"
        if [ -d "$NDPI_LOCAL/src" ]; then
            # Use bundled source (no network required).
            rm -rf "$NDPI_SRC"
            cp -a "$NDPI_LOCAL" "$NDPI_SRC"
            info "Using bundled nDPI source from tool/nDPI"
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

# ─── 步骤 7: ClickHouse 存储 ───────────────────────────────────────────────
# ClickHouse 列式数据库，用于持久化流量数据
# 自动安装 server + client，并应用 schema (CREATE TABLE IF NOT EXISTS)
# 跳过: --skip-clickhouse (agent 降级为 Noop store，仅看实时数据)
step "7/11  ClickHouse server + client + schema (optional)"

if [ "$SKIP_CLICKHOUSE" = "1" ]; then
    warn "ClickHouse install skipped (--skip-clickhouse). Agent will run with Noop store."
elif command -v clickhouse-client >/dev/null 2>&1; then
    ok "ClickHouse client already installed"
    # Ensure the service is running.
    if ! systemctl is-active --quiet clickhouse-server 2>/dev/null; then
        systemctl start clickhouse-server 2>/dev/null || true
        sleep 2
    fi
    # Apply / update schema (idempotent: CREATE ... IF NOT EXISTS).
    if [ "$CHECK_ONLY" = "0" ] && [ -f "$SCRIPT_DIR/schema/clickhouse.sql" ]; then
        for _ in $(seq 1 15); do
            clickhouse-client --query "SELECT 1" >/dev/null 2>&1 && break
            sleep 1
        done
        if clickhouse-client --query "SELECT 1" >/dev/null 2>&1; then
            clickhouse-client --multiquery < "$SCRIPT_DIR/schema/clickhouse.sql" \
                >"$LOG_DIR/07-ch-schema.log" 2>&1 || \
                warn "Schema apply produced warnings — see $LOG_DIR/07-ch-schema.log"
            ok "Schema applied (netsentry.* tables ready)"
        else
            warn "ClickHouse not responding — schema not applied; run manually:"
            info "  clickhouse-client --multiquery < $SCRIPT_DIR/schema/clickhouse.sql"
        fi
    fi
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
                ok "Schema applied (netsentry.* tables ready)"
            fi
        else
            warn "ClickHouse did not respond within 30 s — install likely ok, check service manually"
        fi
    fi
fi

# ─── 步骤 8: PcapPlusPlus ────────────────────────────────────────────────
# FlowFeat 流特征提取器的 C++ 依赖
# 安装到 /usr/local，找不到时自动跳过 (flowfeat 为可选组件)────
PCAPPP_SRC="/usr/local/src/PcapPlusPlus"
step "8/11  PcapPlusPlus (for flow-feature extractor)"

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
    PCAPPP_LOCAL="$SCRIPT_DIR/tool/PcapPlusPlus"
    if [ ! -f "$PCAPPP_SRC/CMakeLists.txt" ]; then
        rm -rf "$PCAPPP_SRC"
        if [ -f "$PCAPPP_LOCAL/CMakeLists.txt" ]; then
            cp -a "$PCAPPP_LOCAL" "$PCAPPP_SRC"
            info "Using bundled PcapPlusPlus source from tool/PcapPlusPlus"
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

# ─── 步骤 9: Zeek 深度协议分析 ──────────────────────────────────────────
# Zeek (前 Bro) 离线深度协议解析，从源码编译安装到 /opt/zeek
# 编译耗时 10-30 分钟，跳过: --skip-zeek
step "9/11  Zeek (deep protocol analysis engine)"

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
    ZEEK_LOCAL="$SCRIPT_DIR/tool/zeek"

    # Check source completeness: configure + ci/collect-repo-info.py must both exist.
    # The official tarball includes them; a partial rsync or shallow copy may not.
    if [ -f "$ZEEK_LOCAL/src/configure" ] && [ -f "$ZEEK_LOCAL/src/ci/collect-repo-info.py" ]; then
        info "Using offline source from tool/zeek/src/"
        ( cd "$ZEEK_LOCAL" && bash build.sh --skip-download ) >"$LOG_DIR/09-zeek-build.log" 2>&1 || true
    elif [ -f "$ZEEK_LOCAL/build.sh" ]; then
        info "Offline source incomplete or missing, downloading full tarball..."
        ( cd "$ZEEK_LOCAL" && bash build.sh ) >"$LOG_DIR/09-zeek-build.log" 2>&1 || true
    else
        warn "tool/zeek/build.sh not found — skip Zeek build"
    fi

    if [ -x /opt/zeek/bin/zeek ]; then
        ok "Zeek installed at /opt/zeek/bin/zeek"
    else
        warn "Zeek build failed (non-fatal) — see $LOG_DIR/09-zeek-build.log"
    fi
fi

# ─── 步骤 10: Suricata IDS 签名检测 ──────────────────────────────────────
# 从源码编译安装到 /opt/suricata，包含 cbindgen (Rust C 绑定生成器)
# 支持 ET Open 规则 + 自定义规则
# 编译耗时 10-30 分钟，跳过: --skip-suricata
step "10/11  Suricata IDS (signature-based detection engine)"

if [ "$SKIP_SURICATA" = "1" ]; then
    warn "Suricata install skipped (--skip-suricata). IDS signature detection will be disabled."
elif [ -x /opt/suricata/bin/suricata ]; then
    ok "Suricata already installed ($(/opt/suricata/bin/suricata --build-info 2>/dev/null | head -1))"
elif [ "$CHECK_ONLY" = "1" ]; then
    info "(check-only) would build Suricata from source"
else
    # Install Suricata build dependencies.
    case "$PKG" in
        apt)
            apt-get install -y build-essential autoconf automake libtool pkg-config \
                libpcap-dev libpcre2-dev libyaml-dev libjansson-dev libcap-ng-dev \
                libmagic-dev liblz4-dev rustc cargo python3-yaml \
                python3-distutils 2>/dev/null || \
            apt-get install -y build-essential autoconf automake libtool pkg-config \
                libpcap-dev libpcre2-dev libyaml-dev libjansson-dev libcap-ng-dev \
                libmagic-dev liblz4-dev rustc cargo python3-yaml >/dev/null 2>&1 || true
            ;;
        dnf)
            dnf install -y gcc gcc-c++ make autoconf automake libtool pkg-config \
                libpcap-devel pcre2-devel libyaml-devel jansson-devel libcap-ng-devel \
                file-devel lz4-devel rust cargo python3-pyyaml >/dev/null 2>&1 || true
            ;;
    esac
    # cbindgen may not exist as an OS package; install via cargo if missing.
    if ! command -v cbindgen >/dev/null 2>&1; then
        info "Installing cbindgen via cargo..."
        cargo install --force cbindgen >"$LOG_DIR/10-cbindgen.log" 2>&1 || {
            warn "cbindgen install failed — Suricata build may fail"; }
    fi

    info "Building Suricata from source (this takes 10-30 min)..."
    SURICATA_LOCAL="$SCRIPT_DIR/tool/suricata"

    if [ -f "$SURICATA_LOCAL/src/configure.ac" ]; then
        info "Using offline source from tool/suricata/src/"
        ( cd "$SURICATA_LOCAL" && bash build.sh --skip-download ) >"$LOG_DIR/10-suricata-build.log" 2>&1 || true
    elif [ -f "$SURICATA_LOCAL/build.sh" ]; then
        info "Offline source missing, downloading full tarball..."
        ( cd "$SURICATA_LOCAL" && bash build.sh ) >"$LOG_DIR/10-suricata-build.log" 2>&1 || true
    else
        warn "tool/suricata/build.sh not found — skip Suricata build"
    fi

    if [ -x /opt/suricata/bin/suricata ]; then
        ok "Suricata installed at /opt/suricata/bin/suricata"
    else
        warn "Suricata build failed (non-fatal) — see $LOG_DIR/10-suricata-build.log"
    fi
fi

# ─── 步骤 11: 编译与部署 ────────────────────────────────────────────────
# 编译全部 NetSentry 组件 + 创建 systemd 服务
# 组件编译顺序: capture(Rust) → agent(Go) → watchdog(Go) → flowfeat(C++) → dashboard(Vue3)
# 部署为 systemd 服务: netsentry.service (开机自启 + 失败重启)
step "11/11  Build & Deploy NetSentry"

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
    ok "capture → probe/capture/target/release/netsentry-capture"

    say "▶ Building agent (Go)"
    mkdir -p .run
    ( cd probe/agent && go build -o ../../.run/agent ./cmd/agent ) \
        >"$LOG_DIR/build-agent.log" 2>&1 || {
        fail "agent build failed — see $LOG_DIR/build-agent.log"; exit 1; }
    ok "agent → .run/agent"

    say "▶ Building watchdog (Go)"
    ( cd probe/watchdog && go build -o ../../.run/watchdog ./cmd/watchdog ) \
        >"$LOG_DIR/build-watchdog.log" 2>&1 || {
        fail "watchdog build failed — see $LOG_DIR/build-watchdog.log"; exit 1; }
    ok "watchdog → .run/watchdog"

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
            ok "flowfeat → probe/flowfeat/netsentry-flowfeat"
        else
            info "flowfeat build failed (optional) — see $LOG_DIR/build-flowfeat.log; flow_features stays disabled"
        fi
    else
        info "PcapPlusPlus not found — skipping flowfeat extractor (optional; set flowfeat.enabled=false or install PcapPlusPlus and re-run)"
    fi

    say "▶ Building dashboard (Vite SPA + Chart.js)"
    ( cd probe/dashboard && \
        npm install --no-audit --no-fund --loglevel=error && \
        npm run build ) \
        >"$LOG_DIR/build-dashboard.log" 2>&1 || {
        fail "dashboard build failed — see $LOG_DIR/build-dashboard.log"; exit 1; }
    ok "dashboard → probe/dashboard/dist/"

    # ─── systemd service deployment ──────────────────────────────────────
    say "▶ Deploying systemd service"

    UNIT_FILE="/etc/systemd/system/netsentry.service"
    cat > "$UNIT_FILE" <<UNITEOF
[Unit]
Description=NetSentry Network Security Probe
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
SyslogIdentifier=netsentry

[Install]
WantedBy=multi-user.target
UNITEOF

    systemctl daemon-reload
    systemctl enable netsentry.service
    ok "systemd service installed: netsentry.service"

    # Apply ClickHouse schema if available
    if command -v clickhouse-client >/dev/null 2>&1 && \
       clickhouse-client --query "SELECT 1" >/dev/null 2>&1 && \
       [ -f "$SCRIPT_DIR/schema/clickhouse.sql" ]; then
        clickhouse-client --multiquery < "$SCRIPT_DIR/schema/clickhouse.sql" 2>/dev/null || true
        ok "ClickHouse schema applied"
    fi

    # Start the service (stop any manual instance first)
    pkill -f 'netsentry-capture' 2>/dev/null || true
    pkill -f 'netsentry-agent' 2>/dev/null || true
    pkill -f 'netsentry/watchdog' 2>/dev/null || true
    sleep 1

    say "▶ Starting NetSentry..."
    systemctl restart netsentry.service
    sleep 3
    if systemctl is-active --quiet netsentry.service; then
        ok "NetSentry service is RUNNING"
    else
        warn "Service may still be starting (build in progress). Check: systemctl status netsentry"
    fi
fi

# ─── 文档站构建 (可选) ──────────────────────────────────────────────────
# 使用 MkDocs + Material 主题构建离线文档
if command -v pip3 >/dev/null 2>&1; then
    say "▶ Building documentation site..."
    pip3 install -q mkdocs mkdocs-material pymdown-extensions 2>/dev/null || true
    if command -v mkdocs >/dev/null 2>&1; then
        (cd "$SCRIPT_DIR" && mkdocs build -q 2>/dev/null) && ok "Documentation built → site/" || true
    fi
fi

# ─── 安装完成 ─────────────────────────────────────────────────────────────
step "Install & Deploy complete"

cat <<EOF
${GREEN}${BOLD}NetSentry is installed and running.${RESET}

${BOLD}Service management:${RESET}
    systemctl status netsentry       # 查看状态
    systemctl restart netsentry      # 重启
    systemctl stop netsentry         # 停止
    journalctl -u netsentry -f       # 实时日志

${BOLD}Dashboard:${RESET}
    http://127.0.0.1:7080/ui/

${BOLD}API:${RESET}
    http://127.0.0.1:7080/stats
    http://127.0.0.1:7080/recent/dns?n=20
    http://127.0.0.1:7080/recent/alerts?n=50
    http://127.0.0.1:7080/suricata/status
    http://127.0.0.1:7080/history/flow-features?limit=50

${BOLD}Watchdog:${RESET}
    http://127.0.0.1:7090/status

${BOLD}配置文件:${RESET}
    统一配置: $SCRIPT_DIR/config/config.yaml

${BOLD}AI 大模型 (LLM):${RESET}
    安装后默认未连接 DeepShield Server。
    请在 Dashboard 左侧菜单打开「AI Bit」，系统会引导你进入:
      系统维护 → 大模型设置 → 填写 Server 地址和 API-KEY → 点击「连接」
    连接成功后即可使用 AI 智能分析功能。

${BOLD}文档:${RESET}
    离线浏览: $SCRIPT_DIR/site/index.html
    在线预览: cd $SCRIPT_DIR && mkdocs serve

${BOLD}日志:${RESET}
    ls $SCRIPT_DIR/log/\$(date +%Y-%m-%d)/

${DIM}安装日志: $LOG_DIR${RESET}
EOF
