// Package analytics records click events off the redirect hot path. Events go
// into a buffered channel and a single worker flushes them to Postgres in
// batches (COPY + one aggregated counter update), so a burst of traffic costs
// the database a handful of statements instead of one insert per click.
package analytics

import (
	"context"
	"log/slog"
	"time"

	"snip/internal/store"
)

const (
	bufferSize    = 8192
	flushInterval = 3 * time.Second
	flushBatch    = 512
)

// Sink persists a batch of clicks. *store.Store is the real implementation.
type Sink interface {
	InsertClicks(ctx context.Context, clicks []store.Click) error
}

type Recorder struct {
	sink    Sink
	events  chan store.Click
	done    chan struct{}
	onFlush func(codes []string)
}

// New starts the flush worker. onFlush (optional) receives the distinct codes
// of every flushed batch — the server uses it to invalidate cached links so
// click counters (and max_clicks/expiry enforcement) lag by at most one flush
// interval instead of a full cache TTL.
func New(sink Sink, onFlush func(codes []string)) *Recorder {
	r := &Recorder{
		sink:    sink,
		events:  make(chan store.Click, bufferSize),
		done:    make(chan struct{}),
		onFlush: onFlush,
	}
	go r.run()
	return r
}

// Record enqueues a click without blocking. Under extreme pressure events are
// dropped rather than slowing redirects down — analytics is best-effort.
func (r *Recorder) Record(c store.Click) {
	select {
	case r.events <- c:
	default:
		slog.Warn("analytics buffer full, dropping click", "link_id", c.LinkID)
	}
}

// Close flushes whatever is buffered and stops the worker.
func (r *Recorder) Close() {
	close(r.events)
	<-r.done
}

func (r *Recorder) run() {
	defer close(r.done)
	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()

	batch := make([]store.Click, 0, flushBatch)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := r.sink.InsertClicks(ctx, batch)
		cancel()
		if err != nil {
			slog.Error("flushing clicks failed", "count", len(batch), "err", err)
		} else if r.onFlush != nil {
			seen := map[string]bool{}
			codes := make([]string, 0, len(batch))
			for _, c := range batch {
				if c.Code != "" && !seen[c.Code] {
					seen[c.Code] = true
					codes = append(codes, c.Code)
				}
			}
			r.onFlush(codes)
		}
		batch = batch[:0]
	}

	for {
		select {
		case c, ok := <-r.events:
			if !ok {
				flush()
				return
			}
			batch = append(batch, c)
			if len(batch) >= flushBatch {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}
