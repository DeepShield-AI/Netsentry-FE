// Package probe 管理探针生命周期：注册、心跳、配置下发、健康监控。
//
// 借鉴 NetVisor `controller_redo` 的接口设计，重写为：
//   - gRPC 接口（替代手写 HTTP+JSON）
//   - 存储改 PostgreSQL（替代 JSON 文件）
//   - 支持多租户隔离
//
// 实现节点：M1 阶段。迁移参考：/root/SiteGuard-planning/asset-migration.md §2.1
package probe
