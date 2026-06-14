// Package store 是 Manager 侧的存储客户端集合。
//
// 双栈：
//   - pgx (PostgreSQL): 用户/租户/规则/审计——强一致
//   - clickhouse-go v2: 流量数据查询（写入由 probe agent 完成）
//
// 实现节点：M1 阶段。
package store
