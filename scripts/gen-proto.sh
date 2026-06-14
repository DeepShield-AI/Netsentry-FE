#!/usr/bin/env bash
# gen-proto.sh
#
# 从 proto/ 编译 .proto 到 Go / Python / TypeScript 各语言。
# 实施节点：M1（M0 阶段还没有 .proto 文件）
#
# 用法：bash scripts/gen-proto.sh

set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PROTO_DIR="$ROOT/proto"

if [[ ! -d "$PROTO_DIR" ]]; then
    echo "[ERROR] $PROTO_DIR does not exist" >&2
    exit 1
fi

PROTO_FILES=$(find "$PROTO_DIR" -name '*.proto' 2>/dev/null || true)
if [[ -z "$PROTO_FILES" ]]; then
    echo "[INFO] No .proto files yet. This is expected in M0."
    echo "      Place your .proto under $PROTO_DIR/{common,probe,ml,console}/"
    echo "      Then re-run this script."
    exit 0
fi

# ─── 依赖检查 ─────────────────────────────────────────────────────────────
need() {
    if ! command -v "$1" >/dev/null 2>&1; then
        echo "[ERROR] missing tool: $1" >&2
        echo "  Hint: $2" >&2
        exit 1
    fi
}

need protoc            "apt install protobuf-compiler (>=25)"
need protoc-gen-go     "go install google.golang.org/protobuf/cmd/protoc-gen-go@latest"
need protoc-gen-go-grpc "go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest"

# 可选工具
if command -v buf >/dev/null 2>&1; then
    echo "=== [pre] buf lint ==="
    (cd "$PROTO_DIR" && buf lint || true)
fi

# ─── Go ───────────────────────────────────────────────────────────────────
GO_OUT_PROBE="$ROOT/probe/agent/internal/api/pb"
GO_OUT_MANAGER="$ROOT/manager/internal/api/pb"
mkdir -p "$GO_OUT_PROBE" "$GO_OUT_MANAGER"

echo "=== [1/3] Generating Go code ==="
for f in $PROTO_FILES; do
    echo "  $f"
    protoc \
        --proto_path="$PROTO_DIR" \
        --go_out="$GO_OUT_PROBE" --go_opt=paths=source_relative \
        --go-grpc_out="$GO_OUT_PROBE" --go-grpc_opt=paths=source_relative \
        "$f"
done
cp -r "$GO_OUT_PROBE/." "$GO_OUT_MANAGER/" 2>/dev/null || true

# ─── Python ───────────────────────────────────────────────────────────────
PY_OUT="$ROOT/probe/ml/server/proto"
mkdir -p "$PY_OUT"

if command -v python3 >/dev/null 2>&1 && python3 -c "import grpc_tools" 2>/dev/null; then
    echo "=== [2/3] Generating Python code ==="
    for f in $PROTO_FILES; do
        echo "  $f"
        python3 -m grpc_tools.protoc \
            --proto_path="$PROTO_DIR" \
            --python_out="$PY_OUT" \
            --grpc_python_out="$PY_OUT" \
            "$f"
    done
    touch "$PY_OUT/__init__.py"
else
    echo "=== [2/3] Skipping Python (grpc_tools not installed) ==="
    echo "  pip install grpcio-tools"
fi

# ─── TypeScript ───────────────────────────────────────────────────────────
TS_OUT="$ROOT/console/src/proto"
mkdir -p "$TS_OUT"

if command -v protoc-gen-ts_proto >/dev/null 2>&1; then
    echo "=== [3/3] Generating TypeScript code ==="
    for f in $PROTO_FILES; do
        echo "  $f"
        protoc \
            --proto_path="$PROTO_DIR" \
            --plugin="protoc-gen-ts_proto=$(command -v protoc-gen-ts_proto)" \
            --ts_proto_out="$TS_OUT" \
            --ts_proto_opt=esModuleInterop=true,outputServices=grpc-web \
            "$f"
    done
else
    echo "=== [3/3] Skipping TypeScript (protoc-gen-ts_proto not installed) ==="
    echo "  npm install -g ts-proto"
fi

echo ""
echo "✅ Proto generation done."
echo "   Go     → $GO_OUT_PROBE  +  $GO_OUT_MANAGER"
echo "   Python → $PY_OUT"
echo "   TS     → $TS_OUT"
