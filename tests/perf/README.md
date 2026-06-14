# tests/perf/

**性能基线**。每周自动跑，结果发布到内部看板。

## 测试矩阵

| 场景 | 工具 | 目标 |
|---|---|---|
| 单核 pps（64B 小包） | T-Rex / pktgen-DPDK | M1:100k → M2:500k → M3:1.5M |
| 单核 bps（混合包） | T-Rex | M1:1G → M2:5G → M3:10G |
| ClickHouse 批量写 | clickhouse-benchmark | M1:50k/s → M3:1M/s |
| 告警延迟 P99 | 自研 e2e（注入特定流） | M1:<1s → M3:<200ms |
| 内存稳态 RAM | `ps`/`pmap` 长跑 | M3 探针 < 32GB |
| GC 停顿 P99（Go） | runtime/metrics | < 5ms |

## 目录布局

```
perf/
├── pktgen/             T-Rex / pktgen 流量脚本
├── e2e-latency/        端到端延迟测试套件
├── store-bench/        ClickHouse 写入压测
├── results/            历次跑分（CSV/JSON，按日期）
└── dashboards/         Grafana JSON 看板
```

## CI 集成

每周一 02:00 自动跑，失败回退（regression）发邮件 + Slack。
基线值从 `baselines/<release>.yaml` 读取，新版本不得低于上一版 95%。
