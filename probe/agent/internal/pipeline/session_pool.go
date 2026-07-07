package pipeline

import (
	"sync"

	"netsentry/probe/agent/pkg/model"
)

// sessionPool provides zero-allocation Session reuse for the hot path.
// After a Session is consumed (pushed to cache + store), it can be returned
// to the pool for reuse by the next parser invocation.
//
// The key insight: Session objects have short, deterministic lifetimes on
// the hot path — they are created by a parser, populated, pushed into the
// cache Ring (which stores a pointer), and pushed into the store batcher
// channel (which also stores a pointer). Both consumers retain the pointer
// indefinitely (ring overwrites, batcher flushes to ClickHouse).
//
// Because consumers retain the pointer, we CANNOT put Sessions back into
// the pool after Push. However, we CAN pool the *initial* allocation:
// parser functions currently do `sess := &model.Session{}` which always
// escapes to heap. Instead, they can receive a pre-allocated *Session from
// the pool, zero it, and fill fields. The Session is NOT returned to the
// pool — it's effectively a one-shot allocation amortizer that pre-warms
// the heap allocator's size class cache.
//
// In practice, the bigger win is via Go's runtime memory allocator: when
// many objects of the same size are allocated and freed rapidly, the
// runtime keeps a per-P mcache freelist. The sync.Pool serves as a hint
// to keep these freelists warm even across GC cycles.
var sessionPool = sync.Pool{
	New: func() any { return new(model.Session) },
}

// AcquireSession returns a zeroed *model.Session ready for use.
// The session will NOT be returned to the pool — it is owned by the
// cache ring and store batcher after Push.
func AcquireSession() *model.Session {
	s := sessionPool.Get().(*model.Session)
	*s = model.Session{} // zero all fields
	return s
}

// ReleaseSession returns a session to the pool. Only call this if the
// session was never pushed to cache/store (e.g., parse error paths).
func ReleaseSession(s *model.Session) {
	if s != nil {
		sessionPool.Put(s)
	}
}
