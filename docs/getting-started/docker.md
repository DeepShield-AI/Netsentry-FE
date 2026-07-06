# Docker 部署

Docker Compose 用于启动开发依赖栈（ClickHouse 等），NetSentry 进程本身仍以系统服务运行。

## 启动依赖栈

```bash
cd deploy/compose
docker compose up -d
```

起 5 个基础依赖组件：

| 服务 | 端口 | 说明 |
|------|------|------|
| ClickHouse | `:9000` / `:8123` | 持久化存储 |
| PostgreSQL | `:5432` | 预留 (M2 集中管控) |
| Redis | `:6379` | 预留 (规则缓存) |
| Kafka | `:9092` | 预留 (告警总线) |
| MinIO | `:9100` / `:9101` | 预留 (对象存储) |

!!! note "最小依赖"
    当前只需 ClickHouse（且可选）。其余为未来集中管控预留。
    不安装 ClickHouse 时 agent 使用内存 Noop store，重启后数据丢失但功能完整。

## 仅启动 ClickHouse

```bash
cd deploy/compose
docker compose up -d clickhouse
```

## 验证连接

```bash
# ClickHouse HTTP 接口
curl http://127.0.0.1:8123/ping

# 查看 NetSentry 表
clickhouse-client -q "SHOW TABLES FROM netsentry"
```

## 与 install.sh 的区别

| 方式 | 适合场景 |
|------|----------|
| `install.sh --yes` | 生产部署，ClickHouse 直接装在系统上 |
| Docker Compose | 开发/测试，依赖栈容器化便于重置 |

两者可混合使用：Docker 起 ClickHouse，`install.sh --skip-clickhouse` 安装 NetSentry 本体。
