// Package api 暴露 probe agent 的对外接口。
//
// 两类入口：
//   - gRPC 服务：被 Manager 调用（心跳上报、配置接收、查询本地缓存）
//   - HTTP 服务：本地 /health、/metrics、调试接口
//
// 替代 NetVisor `internal/agent/server.go` 那个 870 行手写 HTTP+JSON-RPC 大 switch。
// 全面 gRPC + protobuf，不要再有 god-object。
//
// 实现节点：M1 阶段。
package api
