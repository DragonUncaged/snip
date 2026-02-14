package analytics

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"snip/internal/store"
)

// memSink collects flushed batches.
type memSink struct {
	mu      sync.Mutex
	batches [][]store.Click
	err     error
}

func (s *memSink) InsertClicks(_ context.Context, clicks []store.Click) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	// The recorder reuses its batch slice, so keep a copy.
	s.batches = append(s.batches, slices.Clone(clicks))
	return nil
}

func (s *memSink) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, b := range s.batches {
		n += len(b)
	}
	return n
}

func TestCloseFlushesWhatIsBuffered(t *testing.T) {
	sink := &memSink{}
	var flushed []string
	r := New(sink, func(codes []string) { flushed = append(flushed, codes...) })

	r.Record(store.Click{LinkID: 1, Code: "abc"})
	r.Record(store.Click{LinkID: 1, Code: "abc"})
	r.Record(store.Click{LinkID: 2, Code: "xyz"})
	r.Close()

	if got := sink.total(); got != 3 {
		t.Errorf("sink received %d clicks, want 3", got)
	}
	slices.Sort(flushed)
	if !slices.Equal(flushed, []string{"abc", "xyz"}) {
		t.Errorf("onFlush codes = %v, want each code once", flushed)
	}
}

func TestLargeBurstsAreSplitIntoBatches(t *testing.T) {
	sink := &memSink{}
	r := New(sink, nil)

	const n = flushBatch*2 + 100
	for i := 0; i < n; i++ {
		r.Record(store.Click{LinkID: int64(i), Code: "abc"})
	}
	r.Close()

	if got := sink.total(); got != n {
		t.Errorf("sink received %d clicks, want %d", got, n)
	}
	for i, b := range sink.batches {
		if len(b) > flushBatch {
			t.Errorf("batch %d has %d clicks, over the %d cap", i, len(b), flushBatch)
		}
	}
}

func TestFailedFlushDoesNotReportCodes(t *testing.T) {
	sink := &memSink{err: errors.New("database is down")}
	called := false
	r := New(sink, func([]string) { called = true })

	r.Record(store.Click{LinkID: 1, Code: "abc"})
	r.Close()

	if called {
		t.Error("onFlush ran although nothing was persisted")
	}
}
