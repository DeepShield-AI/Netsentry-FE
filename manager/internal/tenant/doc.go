// Package tenant 实现多租户隔离。
//
// 模型：
//   - Tenant（租户）→ Organization（组织）→ User
//   - 每条数据带 tenant_id，所有查询自动注入过滤
//   - 资源配额（探针数、规则数、存储天数）
//
// 实现节点：M2 阶段。
package tenant
