package stripedlocks

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func findKeysOnDistinctStripes(t *testing.T, s *StripedLocks) (string, string) {
	t.Helper()

	const keyA = "key-0"
	lockA := s.lockForKey(keyA)
	var keyB string
	foundSeparateLock := false
	for i := 1; i <= 1000; i++ {
		keyB = fmt.Sprintf("key-%d", i)
		if s.lockForKey(keyB) != lockA {
			foundSeparateLock = true
			break
		}
	}
	if !foundSeparateLock {
		t.Fatalf("failed to find two keys on distinct stripes for stripe count %d", s.size)
	}
	return keyA, keyB
}

func TestNew(t *testing.T) {
	t.Parallel()

	type TestCase struct {
		Name     string
		Opts     []Option
		WantSize uint64
	}

	testCases := []TestCase{
		{
			Name:     "default_no_options",
			Opts:     nil,
			WantSize: DefaultStripeCount,
		},
		{
			Name:     "with_size_zero_uses_default",
			Opts:     []Option{WithSize(0)},
			WantSize: DefaultStripeCount,
		},
		{
			Name:     "with_size_one",
			Opts:     []Option{WithSize(1)},
			WantSize: 1,
		},
		{
			Name:     "with_size_power_of_two",
			Opts:     []Option{WithSize(16)},
			WantSize: 16,
		},
		{
			Name:     "with_size_non_power_of_two",
			Opts:     []Option{WithSize(13)},
			WantSize: 13,
		},
		{
			Name:     "nil_options_ignored",
			Opts:     []Option{nil, WithSize(8), nil},
			WantSize: 8,
		},
		{
			Name:     "multiple_with_size_last_wins",
			Opts:     []Option{WithSize(8), WithSize(32)},
			WantSize: 32,
		},
		{
			Name:     "with_size_zero_resets_to_default",
			Opts:     []Option{WithSize(8), WithSize(0)},
			WantSize: DefaultStripeCount,
		},
		{
			Name:     "with_size_nonzero_overrides_zero",
			Opts:     []Option{WithSize(0), WithSize(8)},
			WantSize: 8,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()

			s := New(tc.Opts...)
			if s.size != tc.WantSize {
				t.Errorf("New(%s) size = %d, want %d", tc.Name, s.size, tc.WantSize)
			}
			if got := uint64(len(s.locks)); got != tc.WantSize {
				t.Errorf("New(%s) len(locks) = %d, want %d", tc.Name, got, tc.WantSize)
			}
		})
	}
}

func TestLockAndTryLock(t *testing.T) {
	t.Parallel()

	type TestCase struct {
		Name string
		Key  string
	}

	testCases := []TestCase{
		{
			Name: "ascii_key",
			Key:  "bucket/object",
		},
		{
			Name: "empty_key",
			Key:  "",
		},
		{
			Name: "unicode_key",
			Key:  "日本語-🔑",
		},
		{
			Name: "embedded_nul_key",
			Key:  "prefix\x00suffix",
		},
		{
			Name: "long_key",
			Key:  strings.Repeat("k", 4096),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()

			s := New()

			if got := s.TryLock(tc.Key); !got {
				t.Fatalf("TryLock(%q) on unlocked key = %v, want true", tc.Key, got)
			}
			if got := s.TryLock(tc.Key); got {
				t.Errorf("TryLock(%q) while held via TryLock = %v, want false", tc.Key, got)
			}
			s.Unlock(tc.Key)

			s.Lock(tc.Key)
			if got := s.TryLock(tc.Key); got {
				t.Errorf("TryLock(%q) while held via Lock = %v, want false", tc.Key, got)
			}
			s.Unlock(tc.Key)

			if got := s.TryLock(tc.Key); !got {
				t.Fatalf("TryLock(%q) after Unlock = %v, want true", tc.Key, got)
			}
			s.Unlock(tc.Key)
		})
	}
}

func TestLockForKeyConsistent(t *testing.T) {
	t.Parallel()

	s := New(WithSize(16))
	keys := []string{
		"",
		"alpha",
		"beta",
		"bucket/path/to/object",
		"日本語-🔑",
	}

	for _, key := range keys {
		first := s.lockForKey(key)
		for i := range 10 {
			if got := s.lockForKey(key); got != first {
				t.Errorf("lockForKey(%q) call %d = %p, want %p", key, i, got, first)
			}
		}
	}
}

func TestStripeDistribution(t *testing.T) {
	t.Parallel()

	type TestCase struct {
		Name string
		Size uint64
	}

	testCases := []TestCase{
		{
			Name: "size_1",
			Size: 1,
		},
		{
			Name: "size_8",
			Size: 8,
		},
		{
			Name: "size_13",
			Size: 13,
		},
		{
			Name: "size_16",
			Size: 16,
		},
	}

	const numKeys = 1000
	for _, tc := range testCases {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()

			s := New(WithSize(tc.Size))
			validLocks := make(map[*sync.Mutex]struct{}, tc.Size)
			for i := range s.locks {
				validLocks[&s.locks[i]] = struct{}{}
			}

			seen := make(map[*sync.Mutex]struct{}, tc.Size)
			for i := range numKeys {
				key := fmt.Sprintf("key-%d", i)
				mu := s.lockForKey(key)
				if _, ok := validLocks[mu]; !ok {
					t.Fatalf("lockForKey(%q) = %p, which is not a member of locks slice", key, mu)
				}
				seen[mu] = struct{}{}
			}

			if got, want := uint64(len(seen)), tc.Size; got != want {
				t.Errorf("lockForKey across %d keys hit %d distinct stripes, want %d", numKeys, got, want)
			}
		})
	}
}

func TestSingleStripeSerializesDistinctKeys(t *testing.T) {
	t.Parallel()

	const keyA = "key-a"
	const keyB = "key-b"
	s := New(WithSize(1))

	if lockA, lockB := s.lockForKey(keyA), s.lockForKey(keyB); lockA != lockB {
		t.Fatalf("lockForKey(%q) = %p, lockForKey(%q) = %p; want identical mutex with WithSize(1)", keyA, lockA, keyB, lockB)
	}

	s.Lock(keyA)
	if got := s.TryLock(keyB); got {
		s.Unlock(keyB)
		t.Errorf("TryLock(%q) while %q is locked with WithSize(1) = %v, want false", keyB, keyA, got)
	}
	s.Unlock(keyA)

	if got := s.TryLock(keyB); !got {
		t.Fatalf("TryLock(%q) after Unlock(%q) = %v, want true", keyB, keyA, got)
	}
	s.Unlock(keyB)
}

func TestIndependentInstances(t *testing.T) {
	t.Parallel()

	const key = "shared-key"
	s1 := New(WithSize(1))
	s2 := New(WithSize(1))

	s1.Lock(key)
	defer s1.Unlock(key)

	if got := s2.TryLock(key); !got {
		t.Fatalf("s2.TryLock(%q) while s1 holds lock = %v, want true", key, got)
	}
	s2.Unlock(key)
}

func TestDistinctStripesDoNotBlockEachOther(t *testing.T) {
	t.Parallel()

	s := New(WithSize(16))
	keyA, keyB := findKeysOnDistinctStripes(t, s)

	s.Lock(keyA)

	if got := s.TryLock(keyB); !got {
		s.Unlock(keyA)
		t.Fatalf("TryLock(%q) while distinct stripe key %q is locked = %v, want true", keyB, keyA, got)
	}
	s.Unlock(keyB)

	acquiredB := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		s.Lock(keyB)
		close(acquiredB)
		s.Unlock(keyB)
	})

	select {
	case <-acquiredB:
		s.Unlock(keyA)
	case <-time.After(5 * time.Second):
		s.Unlock(keyA)
		wg.Wait()
		t.Fatalf("Lock(%q) blocked while distinct stripe key %q was held", keyB, keyA)
	}
	wg.Wait()
}

func TestLockBlocksUntilUnlock(t *testing.T) {
	t.Parallel()

	const key = "contended-key"
	var sharedValue int
	var gotValue int
	var unlocked atomic.Bool
	var acquiredBeforeUnlock atomic.Bool
	started := make(chan struct{})
	acquired := make(chan struct{})
	s := New()

	s.Lock(key)

	var wg sync.WaitGroup
	wg.Go(func() {
		close(started)
		s.Lock(key)
		if !unlocked.Load() {
			acquiredBeforeUnlock.Store(true)
		}
		gotValue = sharedValue
		sharedValue = 99
		close(acquired)
		s.Unlock(key)
	})

	<-started
	if got := s.TryLock(key); got {
		t.Errorf("TryLock(%q) while held = %v, want false", key, got)
	}
	select {
	case <-acquired:
		t.Fatalf("Lock(%q) acquired by second goroutine before Unlock(%q)", key, key)
	default:
	}

	sharedValue = 42
	unlocked.Store(true)
	s.Unlock(key)

	select {
	case <-acquired:
	case <-time.After(5 * time.Second):
		t.Fatalf("Lock(%q) did not unblock after Unlock(%q)", key, key)
	}
	wg.Wait()

	if acquiredBeforeUnlock.Load() {
		t.Errorf("Lock(%q) returned before Unlock(%q) was called", key, key)
	}
	if gotValue != 42 {
		t.Errorf("value observed after Lock(%q) = %d, want 42", key, gotValue)
	}
	if sharedValue != 99 {
		t.Errorf("sharedValue after waiter Unlock(%q) = %d, want 99", key, sharedValue)
	}
}
