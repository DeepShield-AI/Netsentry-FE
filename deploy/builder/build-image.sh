#!/usr/bin/env bash
# Build the netsentry-builder Docker image.
#
# Usage:
#   bash deploy/builder/build-image.sh              # build only
#   bash deploy/builder/build-image.sh --push       # build + push to registry
#
# Mirrors: APT=aliyun, Rust=rsproxy.cn, Cargo=TUNA
# nDPI source is copied from tool/nDPI into the build context.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
BUILD_CTX="$SCRIPT_DIR"

PUSH=0
REGISTRY="47.97.67.233:5000"
IMAGE_NAME="deepshield/zerotrace-builder"
TAG="latest"

for arg in "$@"; do
    case "$arg" in
        --push)    PUSH=1 ;;
        --help|-h) sed -n '2,7p' "$0"; exit 0 ;;
        *) echo "unknown flag: $arg" >&2; exit 2 ;;
    esac
done

# ── Prepare nDPI source in build context ─────────────────────────────────
NDPI_CTX="$BUILD_CTX/ndpi-src"
rm -rf "$NDPI_CTX"
if [ -d "$REPO_ROOT/tool/nDPI/src" ]; then
    echo "▶ Copying bundled nDPI source into build context..."
    cp -a "$REPO_ROOT/tool/nDPI" "$NDPI_CTX"
else
    echo "✗ Bundled nDPI not found at tool/nDPI — cannot build." >&2
    exit 1
fi

# ── Build ────────────────────────────────────────────────────────────────
FULL_TAG="$REGISTRY/$IMAGE_NAME:$TAG"

echo "▶ Building $FULL_TAG (aliyun APT + rsproxy Rust + TUNA crates) ..."
docker build \
    -t "$IMAGE_NAME:$TAG" \
    -t "$FULL_TAG" \
    "$BUILD_CTX"

# Cleanup ndpi-src copy
rm -rf "$NDPI_CTX"

echo "✓ Image built: $FULL_TAG"
echo "  Size: $(docker images --format '{{.Size}}' "$FULL_TAG")"

# ── Push ─────────────────────────────────────────────────────────────────
if [ "$PUSH" = "1" ]; then
    echo "▶ Pushing to $REGISTRY..."
    docker push "$FULL_TAG"
    echo "✓ Pushed $FULL_TAG"
fi

echo
echo "Usage:"
echo "  docker run --rm -v \$PWD/probe/capture:/zerotrace $FULL_TAG \\"
echo "      bash -c 'cd /zerotrace && cargo build --release'"
