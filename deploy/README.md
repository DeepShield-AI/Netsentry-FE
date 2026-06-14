# SiteGuard Deployment

## 推荐：一键安装部署（当前主路径）

```bash
sudo bash install.sh --yes       # 安装依赖 + 编译 + 部署 systemd 服务
# 国内服务器：
sudo bash install.sh --yes --cn  # 自动使用国内镜像
```

安装完成后 SiteGuard 以 systemd 服务运行，开机自启。
详见仓库根 `INSTALL.md`。

## Docker Compose（开发依赖栈）

```bash
cd deploy/compose
docker compose up -d
```

起 5 个基础依赖组件（不含 siteguard-* 进程本身）：
- ClickHouse :9000 / :8123
- PostgreSQL :5432
- Redis :6379（预留）
- Kafka :9092（预留）
- MinIO :9100 / :9101（预留）

当前只需 ClickHouse（且可选）。其余为未来集中管控预留。
