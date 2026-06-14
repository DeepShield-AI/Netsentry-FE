#!/usr/bin/env bash
# bootstrap-from-netvisor.sh
#
# 从 /root/NetVisor 批量迁移 🟢 档可复用代码到 SiteGuard。
# 用法：bash scripts/bootstrap-from-netvisor.sh
#
# 配套文档：/root/SiteGuard-planning/asset-migration.md

set -euo pipefail

NETVISOR=/root/NetVisor/sniffer
SITEGUARD=/root/SiteGuard

if [[ ! -d "$NETVISOR" ]]; then
    echo "[ERROR] NetVisor not found at $NETVISOR" >&2
    exit 1
fi
if [[ ! -d "$SITEGUARD" ]]; then
    echo "[ERROR] SiteGuard skeleton not found at $SITEGUARD" >&2
    exit 1
fi

echo "=== [1/5] 迁移 pkg/model / pkg/bytesize / internal/cache ==="
cp "$NETVISOR/pkg/model/model.go"        "$SITEGUARD/probe/agent/pkg/model/model.go"
cp "$NETVISOR/pkg/model/query.go"        "$SITEGUARD/probe/agent/pkg/model/query.go"
cp "$NETVISOR/pkg/bytesize/bytesize.go"  "$SITEGUARD/probe/agent/pkg/bytesize/bytesize.go"
cp "$NETVISOR/internal/cache/ring.go"    "$SITEGUARD/probe/agent/internal/cache/ring.go"

echo "=== [2/5] 迁移 internal/parser ==="
cp "$NETVISOR/internal/parser/parser.go" "$SITEGUARD/probe/agent/internal/parser/parser.go"
cp "$NETVISOR/internal/parser/tls.go"    "$SITEGUARD/probe/agent/internal/parser/tls.go"

echo "=== [3/5] 迁移 internal/sslblacklist → internal/intel/ja3 ==="
mkdir -p "$SITEGUARD/probe/agent/internal/intel/ja3"
cp "$NETVISOR/internal/sslblacklist/loader.go" "$SITEGUARD/probe/agent/internal/intel/ja3/loader.go"
sed -i 's|^package sslblacklist|package ja3|' \
    "$SITEGUARD/probe/agent/internal/intel/ja3/loader.go"

echo "=== [4/5] 改 import 路径 sniffer/* -> siteguard/probe/agent/* ==="
find "$SITEGUARD/probe/agent" -name '*.go' -type f -exec sed -i \
    -e 's|"sniffer/pkg/|"siteguard/probe/agent/pkg/|g' \
    -e 's|"sniffer/internal/|"siteguard/probe/agent/internal/|g' \
    {} +

echo "=== [5/5] 添加 probe/agent 依赖（gopacket / miekg/dns）==="
pushd "$SITEGUARD/probe/agent" >/dev/null
go mod edit -require=github.com/google/gopacket@v1.1.19
go mod edit -require=github.com/miekg/dns@v1.1.62
go mod tidy
go build ./... && echo "[OK] go build passed"
popd >/dev/null

echo ""
echo "✅ 迁移完成。下一步："
echo "   1. cd $SITEGUARD && go work sync"
echo "   2. make probe-agent          # 编译"
echo "   3. ./bin/siteguard-agent --version"
echo ""
echo "未迁移（M1/M2 再做）："
echo "   - internal/mazu      (需要 config，M2)"
echo "   - internal/maltrail  (需要 store + config，M1 末)"
echo "   - internal/capture   (需要 Rust sidecar 完成后，M2)"
echo "   - frontend/          (Vue 组件，手动拷 console/src/ 见 §3 of asset-migration.md)"
