#!/usr/bin/env bash
# ─── Zeek 源码构建脚本 ─────────────────────────────────────────────────────
# 从 third_party/zeek/src/ 编译并安装到 /opt/zeek。
#
# 用法：
#   bash build.sh                # 自动下载源码（如无）+ 编译 + 安装
#   bash build.sh --skip-download  # 假设 src/ 已有源码
#   ZEEK_VERSION=7.0.3 bash build.sh  # 指定版本
#
# 依赖：cmake, gcc/g++, swig, bison, flex, libpcap-dev, libssl-dev, zlib1g-dev, python3

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
SRC_DIR="$SCRIPT_DIR/src"
ZEEK_VERSION="${ZEEK_VERSION:-7.0.3}"
ZEEK_PREFIX="${ZEEK_PREFIX:-/opt/zeek}"
SKIP_DOWNLOAD=0

for arg in "$@"; do
    case "$arg" in
        --skip-download) SKIP_DOWNLOAD=1 ;;
    esac
done

# ─── 检查 / 下载源码 ─────────────────────────────────────────────────────────
if [ -f "$SRC_DIR/configure" ]; then
    echo "✓ 使用本地离线源码 $SRC_DIR ($(head -1 "$SRC_DIR/VERSION" 2>/dev/null || echo 'unknown version'))"
elif [ "$SKIP_DOWNLOAD" = "1" ]; then
    echo "ERR: $SRC_DIR/configure 不存在且 --skip-download 已指定" >&2
    exit 1
else
    echo "▶ 本地源码不存在，下载 Zeek $ZEEK_VERSION 源码..."
    rm -rf "$SRC_DIR"
    mkdir -p "$SRC_DIR"

    TARBALL_URL="https://download.zeek.org/zeek-${ZEEK_VERSION}.tar.gz"
    echo "  URL: $TARBALL_URL"

    if command -v curl >/dev/null 2>&1; then
        curl -fSL "$TARBALL_URL" -o /tmp/zeek-src.tar.gz
    elif command -v wget >/dev/null 2>&1; then
        wget -q "$TARBALL_URL" -O /tmp/zeek-src.tar.gz
    else
        echo "ERR: 需要 curl 或 wget" >&2
        exit 1
    fi

    tar -xzf /tmp/zeek-src.tar.gz --strip-components=1 -C "$SRC_DIR"
    rm -f /tmp/zeek-src.tar.gz
    echo "✓ 源码已下载到 $SRC_DIR"
fi

# ─── 编译 ────────────────────────────────────────────────────────────────────
echo "▶ 编译 Zeek $ZEEK_VERSION (prefix=$ZEEK_PREFIX)..."
echo "  并行度: $(nproc) 核"

cd "$SRC_DIR"

./configure \
    --prefix="$ZEEK_PREFIX" \
    --disable-broker-tests \
    --disable-auxtools \
    --disable-python \
    --build-type=Release

make -j"$(nproc)"

# ─── 安装 ────────────────────────────────────────────────────────────────────
echo "▶ 安装到 $ZEEK_PREFIX ..."
make install

# ─── 验证 ────────────────────────────────────────────────────────────────────
if [ -x "$ZEEK_PREFIX/bin/zeek" ]; then
    VER=$("$ZEEK_PREFIX/bin/zeek" --version 2>/dev/null | head -1)
    echo "✓ Zeek 安装成功: $VER"
    echo "  路径: $ZEEK_PREFIX/bin/zeek"
else
    echo "ERR: 安装后未找到 $ZEEK_PREFIX/bin/zeek" >&2
    exit 1
fi

# ─── 添加到 PATH 提示 ─────────────────────────────────────────────────────────
echo
echo "如需全局使用，添加到 PATH："
echo "  export PATH=\"$ZEEK_PREFIX/bin:\$PATH\""
echo
echo "SiteGuard config/config.yaml 中已配置 bin_path: \"$ZEEK_PREFIX/bin/zeek\""
