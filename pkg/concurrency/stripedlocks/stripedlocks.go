// Package stripedlocks provides a striped collection of mutexes keyed by hash.
//
// Because distinct keys may hash to the same underlying stripe, callers must be careful to avoid
// two deadlock scenarios:
//
//   - Single-goroutine self-deadlock (hash collision): A goroutine holds the lock for one key and
//     attempts to lock a second key that hashes to the same stripe. Because sync.Mutex is not
//     reentrant, the goroutine blocks forever waiting on itself.
//   - Cross-goroutine (AB-BA) deadlock: Two goroutines acquire locks for multiple keys in opposite
//     stripe orders (for example, one locks stripe A then waits on stripe B while another locks
//     stripe B then waits on stripe A). Sorting keys by name does not prevent this, because key
//     order does not correspond to hashed stripe order.
//
// To avoid deadlocks, a goroutine must hold at most one lock from a StripedLocks instance at a
// time, releasing it (for example, via a deferred Unlock) before acquiring another. While holding a
// lock, a goroutine must also avoid blocking on another goroutine or external lock that may acquire
// a lock from the same StripedLocks instance.
package stripedlocks

import (
	"hash/maphash"
	"sync"
)

// DefaultStripeCount is the default number of stripes used by [New] when [WithSize] is not supplied
// or is set to 0.
const DefaultStripeCount uint64 = 256

// StripedLocks manages a fixed collection of mutexes for lock striping, mapping keys to mutexes by
// hash. It is safe for concurrent use, provided a given goroutine only locks a single item at a
// time.
//
// This struct should not be directly instantiated; callers should use the [New] function instead.
type StripedLocks struct {
	locks    []sync.Mutex
	hashSeed maphash.Seed
	size     uint64
}

// New returns a [StripedLocks] configured with the provided options.
//
// If [WithSize] is not provided or is 0, [DefaultStripeCount] stripes are allocated.
func New(opts ...Option) *StripedLocks {
	cfg := options{size: DefaultStripeCount}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	if cfg.size == 0 {
		cfg.size = DefaultStripeCount
	}

	return &StripedLocks{
		locks:    make([]sync.Mutex, cfg.size),
		hashSeed: maphash.MakeSeed(),
		size:     cfg.size,
	}
}

// Lock acquires the mutex associated with key.
func (s *StripedLocks) Lock(key string) {
	s.lockForKey(key).Lock()
}

// TryLock attempts to acquire the mutex associated with key and reports whether it succeeded.
func (s *StripedLocks) TryLock(key string) bool {
	return s.lockForKey(key).TryLock()
}

// Unlock releases the mutex associated with key.
func (s *StripedLocks) Unlock(key string) {
	s.lockForKey(key).Unlock()
}

func (s *StripedLocks) lockForKey(key string) *sync.Mutex {
	idx := maphash.String(s.hashSeed, key) % s.size
	return &s.locks[idx]
}

