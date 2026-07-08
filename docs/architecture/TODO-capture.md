# Capture & Agent 深度优化路线图

> 状态截止 2026-07-08。Phase 1–5 结构已实现并提交。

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
| Phase 6 | Agent-Embedded Capture (cgo + Rust FFI, zero IPC) | `dddd02a0` |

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

- 每个 pump 创建独立 `Dispatcher` 实例（自己的 ipIntern map、stats、session slice）
- 热路径 **零锁零 atomic**：纯本地内存追加
- 每 N ms 或 buffer 满时，swap 给 merge goroutine（单次指针交换）
- merge goroutine 负责：
  - cache Ring.Push（仍是 atomic，但单 writer）
  - store batcher.push（单 writer → channel 无争抢）
  - 全局 stats 汇总（一次性 Add）
- dashboard 数据新鲜度从 "实时" 变为 "~1-5ms"（可接受）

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
    // ...existing v4 fields...
    ja3_hash: [u8; 16],                    // nDPI 已内部计算
    ja3s_hash: [u8; 16],                   // server hello 指纹
    dns_answers: [u8; 64],                 // 最多 4 个 IPv4/IPv6 answer
    dns_answer_count: u8,
    http_method: u8,                       // 0=unknown, 1=GET, 2=POST, ...
    http_status: u16,                      // 0 if not HTTP response
    http_path_len: u16,                    // path 长度（bytes in payload）
    tls_cert_sha1: [u8; 20],              // 首证书指纹（TLS 1.2 only）
    tls_version: u16,                      // 0x0303 = TLS 1.2, 0x0304 = 1.3
}
```

### 实现步骤

1. `src/ndpi_ffi.rs`: 通过 `ndpi_flow_get_ja3_*()` / `ndpi_detected_protocol_*()` 提取字段
2. `src/ipc/wire.rs`: 扩展 FlowSnapshot 序列化（保持向后兼容 — version 字段判断）
3. `src/flow_table.rs`: 在 flow 终结时填充 v5 字段
4. Agent `ipc/decode.go`: 解析 v5 字段，直接填入 model.Flow
5. Agent 在 `parse_level: 0` 下直接使用 FlowSnapshot 的 JA3/DNS/HTTP 字段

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

## Phase 6: Agent 内嵌 Capture（终极方案，40G+）

**目标：** 消除 IPC 开销（~30ns/pkt → ~2ns 函数调用）。

### 方案

- `go build -buildmode=c-shared` → `libnetsentry_agent.so`
- capture `dlopen()` → 注册 `on_packet` / `on_flow` 回调
- 同进程、同线程调用，零 cache-line ping-pong

### 权衡

| 优势 | 劣势 |
|------|------|
| 消除全部 IPC 开销 | 丧失进程隔离（一方 panic 全挂）|
| 可共享流表引用 | Go GC STW 影响 Rust 延迟 |
| 部署简化（单进程）| 构建复杂（cgo + Rust FFI）|
| 适合 40G+ 场景 | 10G 下不值得 |

---

## 优先级与时间线

```
NOW ────────── Phase 1 (Shared-Nothing) ──→ 1-2 天
              ↓
NEXT ─────── Phase 2 (Wire v5 结构化) ───→ 3-5 天 (需要 Rust)
              ↓
M2 ────────── Phase 3 (eBPF Pre-Filter) ──→ 1-2 周
              ↓
PRE-PROD ──── Phase 4 (WAL Store) ────────→ 3-5 天
              ↓
25G+ ──────── Phase 5 (列式 IPC) ─────────→ 1 周
              ↓
40G+ ──────── Phase 6 (Agent 内嵌) ───────→ 2 周
```

---

## 验收指标

| 阶段 | 目标吞吐 | 目标 CPU (10G 混合) |
|------|----------|-------------------|
| 当前（P0-P3 完成）| 25-40 Mpps / ~80 Gbps | 5 核 |
| Phase 1 完成 | 50-80 Mpps / ~150 Gbps | 5 核 |
| Phase 2 完成 | 80-120 Mpps / ~200 Gbps | 3 核 |
| Phase 3 完成 | 100+ Mpps / 线速 | 0.5 核 |
