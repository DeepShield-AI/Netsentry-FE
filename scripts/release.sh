#!/usr/bin/env bash
# release.sh
#
# 多平台构建 + 校验和 + 可选签名，产物落到 dist/。
# 实施节点：M3（GA 发布流程）。
#
# 用法：
#   bash scripts/release.sh                  # 默认 linux/amd64
#   PLATFORMS="linux/amd64 linux/arm64" bash scripts/release.sh
#   SIGN=1 GPG_KEY_ID=xxx bash scripts/release.sh

set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DIST="$ROOT/dist"
VERSION="${VERSION:-$(date +%Y%m%d-%H%M)-dev}"
PLATFORMS="${PLATFORMS:-linux/amd64}"
SIGN="${SIGN:-0}"

echo "=== SiteGuard release ==="
echo "  Version:   $VERSION"
echo "  Platforms: $PLATFORMS"
echo "  Dist:      $DIST"
echo ""

rm -rf "$DIST"
mkdir -p "$DIST"

# ─── 构建 Go 二进制 ───────────────────────────────────────────────────────
for plat in $PLATFORMS; do
    GOOS="${plat%/*}"
    GOARCH="${plat#*/}"
    SUFFIX="${GOOS}-${GOARCH}"

    echo "=== Building Go binaries for $plat ==="

    pushd "$ROOT/probe/agent" >/dev/null
    GOOS="$GOOS" GOARCH="$GOARCH" CGO_ENABLED=0 \
        go build -trimpath \
            -ldflags="-s -w -X main.appVersion=$VERSION" \
            -o "$DIST/siteguard-agent-$SUFFIX" \
            ./cmd/agent
    popd >/dev/null

    pushd "$ROOT/manager" >/dev/null
    GOOS="$GOOS" GOARCH="$GOARCH" CGO_ENABLED=0 \
        go build -trimpath \
            -ldflags="-s -w -X main.appVersion=$VERSION" \
            -o "$DIST/siteguard-manager-$SUFFIX" \
            ./cmd/manager
    popd >/dev/null
done

# ─── 构建 Rust 二进制（当前架构）─────────────────────────────────────────
echo "=== Building Rust binary (host arch) ==="
if command -v cargo >/dev/null 2>&1; then
    pushd "$ROOT/probe/capture" >/dev/null
    cargo build --release
    HOST_TRIPLE="$(rustc -vV | awk '/host:/ {print $2}')"
    cp "target/release/siteguard-capture" \
       "$DIST/siteguard-capture-$HOST_TRIPLE"
    popd >/dev/null
else
    echo "  [SKIP] cargo not found"
fi

# ─── 构建 Console ────────────────────────────────────────────────────────
echo "=== Building Console ==="
if command -v pnpm >/dev/null 2>&1; then
    pushd "$ROOT/console" >/dev/null
    pnpm install --frozen-lockfile
    pnpm build
    tar -czf "$DIST/siteguard-console-$VERSION.tar.gz" -C dist .
    popd >/dev/null
else
    echo "  [SKIP] pnpm not found"
fi

# ─── 校验和 ────────────────────────────────────────────────────────────────
echo "=== Generating checksums ==="
pushd "$DIST" >/dev/null
sha256sum siteguard-* > SHA256SUMS
echo "  SHA256SUMS:"
sed 's/^/    /' SHA256SUMS
popd >/dev/null

# ─── 可选 GPG 签名 ────────────────────────────────────────────────────────
if [[ "$SIGN" == "1" ]]; then
    if [[ -z "${GPG_KEY_ID:-}" ]]; then
        echo "[ERROR] SIGN=1 but GPG_KEY_ID not set" >&2
        exit 1
    fi
    echo "=== Signing with GPG key $GPG_KEY_ID ==="
    pushd "$DIST" >/dev/null
    gpg --detach-sign --armor \
        --local-user "$GPG_KEY_ID" \
        SHA256SUMS
    popd >/dev/null
fi

echo ""
echo "✅ Release artifacts in $DIST"
ls -lh "$DIST"
