// Package manager 是 probe agent 对中心 Manager 的 gRPC client。
//
// 注意：这是 *客户端* 包，名字虽然叫 manager，但它住在 probe agent 里。
// 真正的 Manager 服务端是顶层 `/manager` Go module。
//
// 职责（M1+）：
//   - 启动时向 Manager 注册（enrollment token + capabilities）
//   - 周期心跳（默认 10s），上报 pps/bps/drops/cpu/mem
//   - 接收配置变更（BPF filter / 抓包参数 / 日志级别）
//   - 接收告警规则变更，触发本地 alert engine 原子热更新
//   - 接收 ML 模型推送通知，转告 ml client 切换版本
//
// 实现要点：
//   - 用 `grpc.WithConnectParams` 配置重连退避（exponential backoff）
//   - 断网期间本地继续工作，配置使用最后一次成功拉取的版本
//   - 心跳 + 配置同步走同一双向 streaming，减少连接数
package manager
