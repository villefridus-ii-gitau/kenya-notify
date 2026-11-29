package engine

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeyedLocksSerializeSameKey(t *testing.T) {
	var locks keyedLocks
	var active, maxActive atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock, err := locks.lock(context.Background(), "gck::msg_1")
			if err != nil {
				t.Errorf("lock: %v", err)
				return
			}
			current := active.Add(1)
			for {
				old := maxActive.Load()
				if current <= old || maxActive.CompareAndSwap(old, current) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			active.Add(-1)
			unlock()
		}()
	}
	wg.Wait()
	if got := maxActive.Load(); got != 1 {
		t.Fatalf("same-key holders overlapped: max=%d", got)
	}
}

func TestKeyedLocksAllowDifferentKeysInParallel(t *testing.T) {
	var locks keyedLocks
	first, err := locks.lock(context.Background(), "gck::a")
	if err != nil {
		t.Fatal(err)
	}
	defer first()

	acquired := make(chan func(), 1)
	go func() {
		unlock, err := locks.lock(context.Background(), "gck::b")
		if err != nil {
			t.Errorf("lock: %v", err)
			return
		}
		acquired <- unlock
	}()
	select {
	case unlock := <-acquired:
		unlock()
	case <-time.After(time.Second):
		t.Fatal("different keys were serialized")
	}
}

func TestKeyedLocksRespectContextCancellation(t *testing.T) {
	var locks keyedLocks
	unlock, err := locks.lock(context.Background(), "gck::a")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := locks.lock(ctx, "gck::a"); err == nil {
		t.Fatal("expected context error while key is held")
	}
}
