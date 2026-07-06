// Package ipc 是 probe agent 跟 capture sidecar (Rust) 的 IPC 消费端。
//
// 数据通路（M1 已实现）：
//
//	Rust capture worker N  ──写──►  /dev/shm/netsentry/cap-wN.ring  ──读──►  Go agent
//
// 关键类型：
//   - Ring        : 单个 SHM SPSC ring 的低层读端（mmap + atomic）
//   - Reader      : 自动发现并管理多个 worker ring，每 ring 一个 goroutine
//   - Handler     : 业务回调接口，每帧调一次
//   - PacketFrame / FlowSnapshotFrame / HeartbeatFrame : 解码后的三类帧
//
// Wire format 与 Rust 端 probe/capture/src/ipc/wire.rs 字节对齐。
// 见 wire.go 顶部常量。
//
// 用法示例：
//
//	r := ipc.New(ipc.Config{ShmDir: "/dev/shm/netsentry"}, myHandler)
//	ctx, cancel := context.WithCancel(context.Background())
//	go func() { _ = r.Start(ctx) }()
//	// ... cancel() to stop
package ipc
