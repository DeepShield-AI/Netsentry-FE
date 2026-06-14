# SiteGuard Tests

| 目录 | 用途 |
|---|---|
| `fixtures/` | PCAP 样本、JSON fixture、模型 fixture——从 NetVisor 抢救 |
| `integration/` | 跨模块集成测试（M1+） |
| `perf/` | 性能基线（M1+，pps / bps 看板） |
| `e2e/` | 端到端测试（用 Cypress / Playwright，M2+） |
| `chaos/` | 混沌测试：杀进程、断网、磁盘满（M3+） |

## M0 第一周任务

**抢救 NetVisor 的所有测试 fixture**：

```bash
# 由用户手动执行（脚本工具不可用）
mkdir -p /root/SiteGuard/tests/fixtures/{pcap,parser,alert}
find /root/NetVisor -name '*.pcap' -exec cp {} fixtures/pcap/ \;
find /root/NetVisor -name 'testdata' -type d -exec cp -r {} fixtures/ \;
find /root/NetVisor -name '*_test.go' | head -20   # 审计是否有遗漏
```

## 性能基线（M1+）

每周自动跑一次，结果发布到内部 wiki：

| 指标 | 目标值 | 工具 |
|---|---|---|
| 单核 pps | 100k → 500k → 1.5M | T-Rex / pktgen |
| ClickHouse 写入 | 50k/s → 1M/s | clickhouse-benchmark |
| 告警延迟 P99 | < 1s → < 200ms | 自研 e2e |
