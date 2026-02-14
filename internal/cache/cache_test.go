package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"snip/internal/store"
)

// source is a fake database lookup that counts how often it is asked.
type source struct {
	calls atomic.Int64
	links map[string]*store.Link
	err   error
	// gate, when set, blocks every lookup until it is closed.
	gate chan struct{}
}

func (s *source) lookup(_ context.Context, code string) (*store.Link, error) {
	s.calls.Add(1)
	if s.gate != nil {
		<-s.gate
	}
	if s.err != nil {
		return nil, s.err
	}
	if l, ok := s.links[code]; ok {
		return l, nil
	}
	return nil, store.ErrNotFound
}

func newSource() *source {
	return &source{links: map[string]*store.Link{
		"abc": {ID: 1, Code: "abc", TargetURL: "https://example.com"},
	}}
}

func TestHitSkipsTheLookup(t *testing.T) {
	src := newSource()
	c := New(10, time.Minute, src.lookup)

	for i := 0; i < 3; i++ {
		l, err := c.Get(context.Background(), "abc")
		if err != nil || l.TargetURL != "https://example.com" {
			t.Fatalf("Get = %+v, %v", l, err)
		}
	}
	if n := src.calls.Load(); n != 1 {
		t.Errorf("%d lookups for 3 reads of the same code, want 1", n)
	}
}

func TestUnknownCodesAreCachedToo(t *testing.T) {
	src := newSource()
	c := New(10, time.Minute, src.lookup)

	for i := 0; i < 3; i++ {
		if _, err := c.Get(context.Background(), "nope"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("Get = %v, want ErrNotFound", err)
		}
	}
	if n := src.calls.Load(); n != 1 {
		t.Errorf("%d lookups for 3 reads of an unknown code, want 1", n)
	}
}

func TestInvalidateForcesAFreshLookup(t *testing.T) {
	src := newSource()
	c := New(10, time.Minute, src.lookup)
	ctx := context.Background()

	if _, err := c.Get(ctx, "new"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Get = %v, want ErrNotFound", err)
	}
	src.links["new"] = &store.Link{ID: 2, Code: "new"}
	c.Invalidate("new")

	if l, err := c.Get(ctx, "new"); err != nil || l.ID != 2 {
		t.Errorf("Get after Invalidate = %+v, %v", l, err)
	}
}

func TestLookupFailuresAreNotCached(t *testing.T) {
	src := newSource()
	src.err = errors.New("database is down")
	c := New(10, time.Minute, src.lookup)
	ctx := context.Background()

	if _, err := c.Get(ctx, "abc"); err == nil || errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Get = %v, want the lookup error", err)
	}
	src.err = nil
	if _, err := c.Get(ctx, "abc"); err != nil {
		t.Errorf("Get after recovery = %v, want the link", err)
	}
}

func TestEntriesExpire(t *testing.T) {
	src := newSource()
	c := New(10, 20*time.Millisecond, src.lookup)
	ctx := context.Background()

	c.Get(ctx, "abc")
	time.Sleep(60 * time.Millisecond)
	c.Get(ctx, "abc")
	if n := src.calls.Load(); n != 2 {
		t.Errorf("%d lookups across a TTL expiry, want 2", n)
	}
}

func TestConcurrentMissesShareOneLookup(t *testing.T) {
	src := newSource()
	src.gate = make(chan struct{})
	c := New(10, time.Minute, src.lookup)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Get(context.Background(), "abc"); err != nil {
				t.Errorf("Get = %v", err)
			}
		}()
	}
	// Let the readers pile up behind the blocked lookup, then release it.
	// Any reader that arrives late finds the cached entry instead.
	time.Sleep(20 * time.Millisecond)
	close(src.gate)
	wg.Wait()

	if n := src.calls.Load(); n != 1 {
		t.Errorf("%d lookups for 50 concurrent misses, want 1", n)
	}
}
