# tests/integration/

**跨模块集成测试**——多个组件协作的正确性。

## 用例分类

| 类别 | 例子 |
|---|---|
| 抓包 → 入库 | 注入已知 PCAP，验证 ClickHouse 出现期望的会话记录 |
| 告警端到端 | 注入命中规则的流量，验证 alert_logs 表 + Kafka 消息 + Console WS 推送 |
| 配置下发 | 在 Manager 改规则，验证 probe agent 内存索引更新 |
| 探针注册 | 新探针接入，验证 Manager probes 表更新 |
| 多租户隔离 | 租户 A 查询不到租户 B 的数据 |
| 模型推送 | Manager 推 ONNX → ml server 加载 → 推断结果变化 |

## 运行

```bash
# 起依赖栈
docker compose -f ../../deploy/compose/docker-compose.yml up -d

# 起 manager + agent + ml
make -C ../.. run-dev

# 跑集成测试
go test -tags=integration ./...
```

## 目录布局

```
integration/
├── fixtures/           输入 PCAP / 配置 / 规则
├── helpers/            测试辅助（启停服务、查 CH、查 PG）
├── pipeline_test.go    抓包→入库主链路
├── alert_test.go       告警端到端
├── multi_tenant_test.go
└── ...
```
