// Package ml 是 probe agent 对 ml server 的 gRPC client。
//
// 不要把这个包和 `manager/internal/ml` 混淆：
//   - 这里：探针内 agent → 本机 ml server (gRPC)
//   - manager/internal/ml：管理端模型仓库 + 推送到 ml server
//
// 职责（M2）：
//   - 维护到 `netsentry-ml` 服务的 gRPC 连接池
//   - 把 probe 端聚合好的流特征向量批量发给 ml server
//   - 收回标签 + 置信度，注入到流记录
//   - 处理模型版本切换（与 ml server 协商）
//
// 调用频率：每个流结束时 1 次，或周期聚合（每 N 秒批量推断）。
// 不在每包路径上调用。
package ml
