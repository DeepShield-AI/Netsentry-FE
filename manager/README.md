# siteguard-manager

**集中控制面**。一套部署管理 N 个探针节点。

## 职责

- 探针纳管（注册、心跳、配置下发）
- 多租户隔离 + RBAC
- 规则中心（告警规则、威胁情报订阅）
- 告警关联与去重
- 用户/角色/审计
- 模型仓库 + 推送
- 提供 gRPC（给探针）+ HTTP（给浏览器）双协议

## 编译 & 运行

```bash
go build -o ../bin/siteguard-manager ./cmd/manager
../bin/siteguard-manager --config configs/manager.yaml
```

测试：
```bash
curl http://localhost:7090/health
```

## 包结构（M1+ 陆续填充）

```
cmd/manager/      main 入口（M0 ✅）
configs/          manager.yaml（M0 ✅）
internal/
  api/            gRPC + HTTP gateway (M1)
  probe/          探针注册、心跳、配置下发 (M1)
  rule/           规则中心 (M1)
  store/          ClickHouse + Postgres 客户端 (M1)
  tenant/         多租户 (M2)
  alert/          告警关联引擎 (M2)
  audit/          操作审计 (M2)
  ml/             模型仓库与推送 (M2)
```

参见 `internal/README.md`。
