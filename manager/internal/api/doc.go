// Package api 是 Manager 的对外接口层。
//
// 双协议：
//   - gRPC 服务（:7090）：探针接入与控制
//   - HTTP gateway（:7080）：浏览器 Console 通过 REST 访问
//
// 实现节点：M1 阶段。
package api
