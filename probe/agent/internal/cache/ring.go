// Package cache 提供高速无锁环形缓冲区，给 UI / API 看 "最近 N 条"。
//
// 设计来自 NetVisor `sniffer/internal/cache`，用 Go 1.24 泛型重写以避免
// interface{} 装箱开销和类型断言。语义保持一致：
//
//   - Push 在满时覆盖最老的（生产者无阻塞）
//   - Snapshot 返回当前所有条目的拷贝（消费者按时间序读取）
//   - 多生产者 / 多消费者并发安全（atomic 计数器）
//
// 容量必须是 2 的幂次（mask 取模），不是会自动向上取整。
package cache

import (
	"sync/atomic"
)

// Ring 是一个 lock-free 环形 buffer，固定容量。
type Ring[T any] struct {
	capacity int
	mask     uint64
	items    []atomic.Pointer[T]
	head     atomic.Uint64 // 单调递增的写位置（永不回绕）
	count    atomic.Int64  // 当前元素数（封顶 capacity）
}

// New 创建一个 ring。容量会向上取整到 2 的幂次，最小 16。
func New[T any](capacity int) *Ring[T] {
	if capacity < 16 {
		capacity = 16
	}
	capacity = nextPow2(capacity)
	return &Ring[T]{
		capacity: capacity,
		mask:     uint64(capacity - 1),
		items:    make([]atomic.Pointer[T], capacity),
	}
}

// Push 插入一个条目。满时覆盖最老的，永不阻塞。
//
// 注意：传入的 *T 应该已经独立于 hot path 数据（例如不要传 mmap 借用的指针）。
// 调用方负责确保 *T 在 ring 里的生命期内有效。
func (r *Ring[T]) Push(item *T) {
	pos := r.head.Add(1) - 1
	idx := pos & r.mask
	r.items[idx].Store(item)

	// count 封顶在 capacity（CAS 循环避免超过）
	for {
		c := r.count.Load()
		if c >= int64(r.capacity) {
			return
		}
		if r.count.CompareAndSwap(c, c+1) {
			return
		}
	}
}

// Snapshot 返回 buffer 当前所有条目的拷贝，从最老到最新。
// 并发安全；遇到 nil 槽位（罕见，写入还未完成）会跳过。
func (r *Ring[T]) Snapshot() []*T {
	count := int(r.count.Load())
	if count == 0 {
		return nil
	}
	if count > r.capacity {
		count = r.capacity
	}

	out := make([]*T, 0, count)
	head := r.head.Load()

	if uint64(count) < uint64(r.capacity) {
		// 还没满，从 0 读到 head
		for i := uint64(0); i < uint64(count); i++ {
			if p := r.items[i].Load(); p != nil {
				out = append(out, p)
			}
		}
		return out
	}

	// 满了：从 (head & mask) 开始，环形读 capacity 个
	start := head & r.mask
	for i := 0; i < r.capacity; i++ {
		idx := (start + uint64(i)) & r.mask
		if p := r.items[idx].Load(); p != nil {
			out = append(out, p)
		}
	}
	return out
}

// SnapshotLast 返回最新的 n 条（按时间从老到新）。n 大于当前数量时返回全部。
func (r *Ring[T]) SnapshotLast(n int) []*T {
	all := r.Snapshot()
	if n <= 0 || n >= len(all) {
		return all
	}
	return all[len(all)-n:]
}

// Len 返回当前条目数。
func (r *Ring[T]) Len() int {
	c := r.count.Load()
	if c < 0 {
		return 0
	}
	return int(c)
}

// Cap 返回容量。
func (r *Ring[T]) Cap() int { return r.capacity }

// Clear 清空 ring。
func (r *Ring[T]) Clear() {
	for i := range r.items {
		r.items[i].Store(nil)
	}
	r.head.Store(0)
	r.count.Store(0)
}

func nextPow2(n int) int {
	if n <= 1 {
		return 1
	}
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}
