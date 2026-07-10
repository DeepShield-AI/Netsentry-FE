#!/usr/bin/env bash
# ─── Suricata 源码构建脚本 ────────────────────────────────────────────────────
# 从 tool/suricata/src/ 编译并安装到 /opt/suricata。
#
# 用法：
#   bash build.sh                    # 自动下载源码（如无）+ 编译 + 安装
#   bash build.sh --skip-download    # 假设 src/ 已有源码
#   SURICATA_VERSION=7.0.8 bash build.sh  # 指定版本
#
# 依赖：
#   apt install -y build-essential autoconf automake libtool pkg-config \
#       libpcap-dev libpcre2-dev libyaml-dev libjansson-dev libcap-ng-dev \
#       libmagic-dev liblz4-dev rustc cargo cbindgen python3-yaml python3-distutils
#
# 安装后规则更新：
#   /opt/suricata/bin/suricata-update

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
SRC_DIR="$SCRIPT_DIR/src"
SURICATA_VERSION="${SURICATA_VERSION:-7.0.8}"
SURICATA_PREFIX="${SURICATA_PREFIX:-/opt/suricata}"
SKIP_DOWNLOAD=0

for arg in "$@"; do
    case "$arg" in
        --skip-download) SKIP_DOWNLOAD=1 ;;
    esac
done

# ─── 安装编译依赖 ──────────────────────────────────────────────────────────
install_deps() {
    echo "▶ 检查编译依赖..."
    local missing=()
    for pkg in build-essential autoconf automake libtool pkg-config \
               libpcap-dev libpcre2-dev libyaml-dev libjansson-dev \
               libcap-ng-dev libmagic-dev liblz4-dev rustc cargo cbindgen; do
        if ! dpkg -s "$pkg" >/dev/null 2>&1; then
            missing+=("$pkg")
        fi
    done
    if [ ${#missing[@]} -gt 0 ]; then
        echo "  安装缺少的包: ${missing[*]}"
        apt-get update -qq
        apt-get install -y -qq "${missing[@]}"
    else
        echo "✓ 所有编译依赖已安装"
    fi
}

# ─── 检查 / 下载源码 ──────────────────────────────────────────────────────────
if [ -f "$SRC_DIR/configure.ac" ]; then
    echo "✓ 使用本地离线源码 $SRC_DIR"
elif [ "$SKIP_DOWNLOAD" = "1" ]; then
    echo "ERR: $SRC_DIR/configure.ac 不存在且 --skip-download 已指定" >&2
    exit 1
else
    echo "▶ 本地源码不存在，下载 Suricata $SURICATA_VERSION 源码..."
    rm -rf "$SRC_DIR"
    mkdir -p "$SRC_DIR"

    TARBALL_URL="https://www.openinfosecfoundation.org/download/suricata-${SURICATA_VERSION}.tar.gz"
    echo "  URL: $TARBALL_URL"

    if command -v curl >/dev/null 2>&1; then
        curl -fSL "$TARBALL_URL" -o /tmp/suricata-src.tar.gz
    elif command -v wget >/dev/null 2>&1; then
        wget -q "$TARBALL_URL" -O /tmp/suricata-src.tar.gz
    else
        echo "ERR: 需要 curl 或 wget" >&2
        exit 1
    fi

    tar -xzf /tmp/suricata-src.tar.gz --strip-components=1 -C "$SRC_DIR"
    rm -f /tmp/suricata-src.tar.gz
    echo "✓ 源码已下载到 $SRC_DIR"
fi

# ─── 编译 ─────────────────────────────────────────────────────────────────────
install_deps

echo "▶ 编译 Suricata $SURICATA_VERSION (prefix=$SURICATA_PREFIX)..."
echo "  并行度: $(nproc) 核"

cd "$SRC_DIR"

# 若无 configure，先 autoreconf
if [ ! -f configure ]; then
    echo "  运行 autoreconf..."
    autoreconf -fvi
fi

./configure \
    --prefix="$SURICATA_PREFIX" \
    --enable-af-packet \
    --disable-gccmarch-native \
    --enable-unix-socket \
    --enable-pcre2 \
    --with-libjansson-libraries=/usr/lib \
    --with-libjansson-includes=/usr/include

make -j"$(nproc)"

# ─── 安装 ─────────────────────────────────────────────────────────────────────
echo "▶ 安装到 $SURICATA_PREFIX ..."
make install
make install-conf

# ─── 更新规则 ─────────────────────────────────────────────────────────────────
echo "▶ 下载 ET Open 规则集..."
if [ -x "$SURICATA_PREFIX/bin/suricata-update" ]; then
    "$SURICATA_PREFIX/bin/suricata-update" --suricata "$SURICATA_PREFIX/bin/suricata" || true
elif command -v suricata-update >/dev/null 2>&1; then
    suricata-update --suricata "$SURICATA_PREFIX/bin/suricata" || true
else
    echo "  WARN: suricata-update 未找到，请手动下载规则"
fi

# ─── 验证 ─────────────────────────────────────────────────────────────────────
if [ -x "$SURICATA_PREFIX/bin/suricata" ]; then
    VER=$("$SURICATA_PREFIX/bin/suricata" --build-info 2>/dev/null | head -1)
    echo "✓ Suricata 安装成功: $VER"
    echo "  路径: $SURICATA_PREFIX/bin/suricata"
else
    echo "ERR: 安装后未找到 $SURICATA_PREFIX/bin/suricata" >&2
    exit 1
fi

echo
echo "NetSentry config.yaml 中配置:"
echo "  suricata:"
echo "    enabled: true"
echo "    bin_path: $SURICATA_PREFIX/bin/suricata"
echo
