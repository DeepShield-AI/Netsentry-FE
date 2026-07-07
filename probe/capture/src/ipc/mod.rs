//! 与 Go agent 的 IPC：共享内存 SPSC ring + wire format。
//!
//! - `wire`: 帧格式定义（与 Go 端对齐）
//! - `ring`: mmap + atomic 双索引 SPSC 实现
//!
//! 一个 capture worker 持有一个 `IpcWriter`；agent 端一个 reader goroutine
//! 对应一个文件 `/dev/shm/netsentry/cap-w{N}.ring`。

pub mod heartbeat_shm;
pub mod ring;
pub mod wire;

pub use heartbeat_shm::HeartbeatShmWriter;
pub use ring::IpcWriter;
