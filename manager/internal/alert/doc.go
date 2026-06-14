// Package alert 是 Manager 侧的告警关联引擎。
//
// 注意区分：
//   - probe agent 的 alert/ 包：单点规则匹配（每包/每会话级）
//   - 这里的 alert/ 包：跨探针、跨时间窗的告警关联与去重
//
// 数据流：
//   probe → Kafka(siteguard.alerts) → Manager alert engine
//                                       ├─ 去重（同源同类合并）
//                                       ├─ 关联（基于资产/会话/时间）
//                                       └─ 状态机（new → ack → resolved）
//   → ClickHouse + Console WebSocket 推送
//
// 实现节点：M2 阶段。
package alert
