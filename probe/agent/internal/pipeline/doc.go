// Package pipeline 是 probe agent 的主流水线编排。
//
// 替代 NetVisor 的 `internal/capture/capture.go` 那个 800 行 god-object。
// 不再"每包 spawn 5-7 goroutine"，改成：
//
//	[Rust capture IPC] → bounded chan *Packet → worker pool
//	                                              ├─ parser
//	                                              ├─ alert engine
//	                                              ├─ store batch
//	                                              └─ ml feature aggregator
//
// 实现节点：M1 阶段。
package pipeline
