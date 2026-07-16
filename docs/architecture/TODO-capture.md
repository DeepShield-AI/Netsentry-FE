# Capture & Agent 深度优化路线图

> 状态截止 2026-07-08。Phase 1–5 已全部实现并提交；Phase 6（Embedded FFI）已删除（10G 下不值得）；运行期兼容性 bug 已修复。

## 已完成（本轮）

| 编号 | 优化 | 提交 |
|------|------|------|
| P0-1 | `parse_level` 配置门控（0/1/2） | `df59eb2b` |
| P0-2 | PopBatch 自适应大小 64→512 | `df59eb2b` |
| P0-3 | IP string intern（sync.Map 去重） | `df59eb2b` |
| P1 | SHM slot prefetchRead（4 ahead） | `df59eb2b` |
| P2 | Session sync.Pool + AcquireSession | `df59eb2b` |
| P3 | Eventfd 唤醒（Go 侧 + pump 集成） | `df59eb2b` |
| 前序 | MAZU 模块完全移除 + 零分配 parser | `88ce0240` |
| Phase 1 | Shared-Nothing Pipeline (IsolatedHandler flow buffering) | `0c1a0681` |
| Phase 2 | Wire v5 结构化提取 (JA3/DNS/HTTP/TLS fields) | `0c1a0681` |
| Phase 3 | eBPF Pre-Filter (XDP flow_filter.bpf.c + FlowFilter controller) | `0c1a0681` |
| Phase 4 | WAL Store (mmap append-only + async flusher) | `0c1a0681` |
| Phase 5 | Column-Oriented Batch IPC (ColumnBatch frame type) | `0c1a0681` |
| ~~Phase 6~~ | ~~Agent-Embedded Capture~~ — 已删除（10G 下不值得） | — |
| Fix-1 | WireVersionCurrent bump 4→5 + IsolatedHandler low-rate flush | `95b2a89c` |
| Fix-2 | SHM ring auto-recovery on capture restart (producer reset detection) | `873db094` |
| IPC-Opt | 异步 Flow Snapshot Worker Pool + Go GC 调优（`GOGC=400` / `GOMEMLIMIT` 动态计算），IPC 丢包率从 21% 降至接近 0% | `isolated.go` / `main.go` / `start.sh` |

---

## Phase 1: Shared-Nothing Pipeline（Agent 侧，Go）

**目标：** 消除 5 个 pump goroutine 对同一 Dispatcher 的所有跨核争抢。

### 架构

```
pump[0] → dispatcher[0] → localBuf[0] ─┐
pump[1] → dispatcher[1] → localBuf[1] ─┤─→ merge goroutine → cache/store
pump[2] → dispatcher[2] → localBuf[2] ─┤
pump[3] → dispatcher[3] → localBuf[3] ─┤
pump[4] → dispatcher[4] → localBuf[4] ─┘
```

### 实现要点

- 每个 SHM pump 通过 `HandlerFactory` 创建独立的 `IsolatedHandler`
- `IsolatedHandler` 本地缓冲 flow 快照：`flowBuf []FlowSnapshotFrame`
- 触发 flush 条件：
  - 缓冲达到 `maxBufSize = 256`
  - 距离上次 flush 超过 `flushEvery = 2 ms`（缓冲 < 16 时逐帧检查，避免低流量滞留）
  - 心跳事件调用 `OnHeartbeat` 时兜底 flush
- `flushFlows()` 一次性调用共享 `Dispatcher.OnFlowSnapshot`，将每 flow 的锁竞争转化为每 256 flow 一次
- dashboard 数据新鲜度从 "实时" 变为 "~1-5ms"（可接受）

### 关键文件

- `probe/agent/internal/pipeline/isolated.go`：`IsolatedHandler` + `HandlerPool`
- `probe/agent/internal/ipc/reader.go`：`SetHandlerFactory` 支持 per-pump handler

### 预估收益

| 场景 | 现在 | Shared-Nothing 后 |
|------|------|-------------------|
| 5-pump 混合流量 | ~25-40 Mpps | ~50-80 Mpps |
| Level 0（无解析）| ~50-70 Mpps | ~120-150 Mpps |

---

## Phase 2: Capture 侧结构化提取（Rust）

**目标：** 在 capture 完成所有 L7 提取，agent `parse_level: 0` 仍有全部安全能力。

### Wire v5 FlowSnapshot 扩展字段

```rust
struct FlowSnapshotV5 {
    // ...existing v4 fields (186 bytes)...
    ja3_hash: [u8; 16],          // JA3 client fingerprint (MD5)
    ja3s_hash: [u8; 16],         // JA3S server fingerprint (MD5)
    dns_answers: [u8; 64],        // 最多 4 个 IPv4/IPv6 answer IPs
    dns_answer_count: u8,
    http_method: u8,              // 0=unknown, 1=GET, 2=POST, ...
    http_status: u16,             // 0 if not HTTP response
    tls_cert_sha1: [u8; 20],     // 首证书指纹（TLS 1.2 only）
    tls_version: u16,             // 0x0303 = TLS 1.2, 0x0304 = 1.3
    // padding to 4-byte alignment
}
```

v4 payload 大小 210 字节，v5 payload 大小 **332 字节**（含 2 字节对齐填充后 Wire 实际发送 334 字节）。

### 实现步骤

1. `src/ndpi/detector.rs` / `src/ndpi/mod.rs`: nDPI FFI 调用与 stub 兼容
2. `src/ipc/wire.rs`: `VERSION: u16 = 5`，扩展 `FlowSnapshotEntry` 序列化/反序列化，保持向后兼容
3. `src/flow/mod.rs`: `FlowStats` / `FlowSnapshot` 增加 v5 字段；手动实现 `Default`
4. `src/worker.rs`: 在 flow 终结 / drain 时填充 v5 字段
5. Agent `internal/ipc/wire.go`: 更新 `FlowSnapshotFrame` 结构体、`DecodeFlowSnapshot`、size constants，支持 v1–v5 兼容
6. Agent `internal/pipeline/dispatcher.go`: 使用 v5 字段填充告警与 store

### 预估收益

- Agent CPU 降 90%（仅做 flow store + alert emit，不做任何包解析）
- capture 侧增加 ~20ns/flow（一次性提取，非 per-packet）

---

## Phase 3: eBPF Pre-Filter + 内核态 Flow 聚合

**目标：** 90% 的包不出内核态（已分类流的后续包直接在 eBPF 中计数）。

### 架构

```
NIC → XDP/tc prog → if (flow_key in classified_map) {
                       map[flow_key].packets++
                       map[flow_key].bytes += len
                       return XDP_DROP / TC_ACT_OK
                     } else {
                       pass_to_af_packet_userspace()
                     }
```

### 实现步骤

1. `src/ebpf/flow_filter.bpf.c`: XDP program + per-CPU hash map
2. capture 在 nDPI 分类完成后，将 flow 五元组写入 eBPF map
3. 后续包在内核态直接聚合（每秒 perf_event 或 ring_buffer 回传增量）
4. capture 每秒 dump map → 生成 FlowSnapshot（无需 per-packet IPC）

### 预估收益

| 场景 | 当前 | eBPF 后 |
|------|------|---------|
| Userspace pps | 10-14 Mpps | ~1-2 Mpps（仅新流） |
| 有效吞吐 | 10 Gbps | **100 Gbps+** |
| CPU 占用 | 2-3 核 | 0.2 核（稳态） |

---

## Phase 4: Tiered Store（WAL 分层存储）

**目标：** 热路径不依赖 ClickHouse 可用性，保证零丢数据。

### 架构

```
Agent hot path → WAL (mmap append-only, ~5ns/row)
                   ↓ async, rate-limited
                 ClickHouse batch insert
```

### 设计

- WAL 格式：ClickHouse Native block format（flush 时零序列化）
- WAL 文件轮转：每 64MB 或 10s 封存一个 segment
- 后台 flusher：读封存 segment → batch insert → 删除 segment
- ClickHouse 宕机：WAL 持续写入（磁盘容量为上限）
- 恢复后自动追赶（按 segment 时间序重放）

### 收益

- 热路径延迟：channel send (~20ns) → mmap append (~5ns)
- 数据持久性：进程 crash 最多丢 1 page (4KB ≈ 20 行)
- ClickHouse 维护窗口：agent 不丢数据

---

## Phase 5: 列式批量 IPC（Column-Oriented Batch）

**目标：** 减少 per-frame header 开销，利用 SIMD 批量处理。

### Wire 格式

```
[Batch Header: 8 bytes]
  magic(2) | version(1) | frame_type(1) | count(2) | reserved(2)
[Column: SrcIP]    → count × 16 bytes (contiguous, SIMD-friendly)
[Column: DstIP]    → count × 16 bytes
[Column: SrcPort]  → count × 2 bytes
[Column: DstPort]  → count × 2 bytes
[Column: Protocol] → count × 1 byte
[Column: Flags]    → count × 1 byte
[Column: TsNs]     → count × 8 bytes
[Column: PayloadLen] → count × 2 bytes
[Payload blob]     → concatenated payloads
```

### 收益

- Ring header 开销：64× 减少（1 header/batch vs 1 header/frame）
- Agent 可用 SIMD 批量 filter（如 AVX2 比较 64 个 port 只需 1 条指令）
- ClickHouse 写入：已是列格式，零转换 flush

---

## ~~Phase 6: Agent 内嵌 Capture~~（已删除）

**结论**：10G 场景下 SHM ring IPC ~30ns/pkt 远非瓶颈，Embedded Capture 引入的
cgo/staticlib 构建复杂度和进程隔离丧失不值得。代码已于 2026-07-08 删除。

如未来有 40G+ 需求，可重新评估 Rust → Go FFI 方案。

---

## 优先级与时间线（2026-07-08 已更新）

```
DONE ─── Phase 1 (Shared-Nothing) ──→ 0c1a0681
DONE ─── Phase 2 (Wire v5 结构化) ──→ 0c1a0681
DONE ─── Phase 3 (eBPF Pre-Filter) ──→ 0c1a0681
DONE ─── Phase 4 (WAL Store) ────────→ 0c1a0681
DONE ─── Phase 5 (列式 IPC) ─────────→ 0c1a0681
DEL  ─── Phase 6 (Agent 内嵌) ───────→ 已删除（10G 下不值得）
DONE ─── 运行期修复（Wire v5 兼容 + 低流量 flush + 重启自愈）──→ 95b2a89c, 873db094

NEXT ─── M2 启用 eBPF Pre-Filter + ColumnBatch 生产化
```

---

## 验收指标

| 阶段 | 目标吞吐 | 目标 CPU (10G 混合) |
|------|----------|-------------------|
| 当前（P0-P3 完成）| 25-40 Mpps / ~80 Gbps | 5 核 |
| Phase 1 完成 | 50-80 Mpps / ~150 Gbps | 5 核 |
| Phase 2 完成 | 80-120 Mpps / ~200 Gbps | 3 核 |
| Phase 3 完成 | 100+ Mpps / 线速 | 0.5 核 |
| Phase 4–5 就位 | 生产路径 SHM + WAL；ColumnBatch 待 M2 启用 | — |
