// Package rule 是规则中心。
//
// 职责：
//   - 告警规则的 CRUD（存 PostgreSQL）
//   - 威胁情报订阅（Maltrail / JA3 黑名单 / 自定义）
//   - 规则变更后增量推送到所有 probe agent
//
// 数据流：Console → API → rule store → probe agent 内存索引（原子热更新）
//
// 实现节点：M1 阶段。
package rule
