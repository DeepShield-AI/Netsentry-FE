# scripts/

维护脚本（迁移、初始化、CI 辅助）。

| 脚本 | 用途 | 状态 |
|---|---|---|
| `bootstrap-from-netvisor.sh` | 从 NetVisor 批量拷贝 🟢 档代码并改 import 路径 | ✅ 就绪 |
| `init-clickhouse.sh` | 应用 schema/clickhouse.sql（自动检测 docker / 本地 client） | ✅ 就绪 |
| `init-postgres.sh` | 应用 schema/postgres.sql（自动检测 docker / 本地 psql） | ✅ 就绪 |
| `gen-proto.sh` | 编译 proto/*.proto 到 Go / Python / TS | ✅ 就绪（待 .proto 落地） |
| `release.sh` | 多平台构建 + 校验和 + 可选 GPG 签名 | ✅ 就绪 |

## 用法速记

```bash
# 起依赖栈后初始化 schema
docker compose -f deploy/compose/docker-compose.yml up -d clickhouse postgres
bash scripts/init-clickhouse.sh
bash scripts/init-postgres.sh

# 从 NetVisor 迁移 🟢 档 Go 代码
bash scripts/bootstrap-from-netvisor.sh

# M1 起，.proto 落地后
bash scripts/gen-proto.sh

# M3 发布
VERSION=1.0.0 PLATFORMS="linux/amd64 linux/arm64" bash scripts/release.sh
SIGN=1 GPG_KEY_ID=ABCD1234 bash scripts/release.sh
```

## bootstrap-from-netvisor.sh

迁移路径见 `/root/SiteGuard-planning/asset-migration.md`。这个脚本会：

1. 拷 🟢 档代码到 SiteGuard 对应位置
2. 用 sed 改 import 路径 `sniffer/* → siteguard/probe/agent/*`
3. 重命名包（sslblacklist → ja3）
4. 验证 `go build ./...` 通过
5. 拷 Vue 前端到 `console/src/`
