// Package cache is the read path for redirects: an in-process LRU with TTL in
// front of Postgres, with singleflight so a cache-miss stampede on a hot code
// results in exactly one database query.
//
// This is deliberately per-instance, not distributed. Short-link resolution
// tolerates 60 seconds of staleness, so N instances each keeping their own
// LRU is simpler and faster than sharing a Redis hop — see the README's
// scaling notes for when (and how) to introduce one.
package cache

import (
	"context"
	"errors"
	"time"

	lru "github.com/hashicorp/golang-lru/v2/expirable"
	"golang.org/x/sync/singleflight"

	"snip/internal/store"
)

// notFound is cached too (negative caching) so unknown codes can't be used to
// hammer the database.
var notFound = &store.Link{}

type Cache struct {
	lru    *lru.LRU[string, *store.Link]
	group  singleflight.Group
	lookup func(ctx context.Context, code string) (*store.Link, error)
}

func New(size int, ttl time.Duration, lookup func(ctx context.Context, code string) (*store.Link, error)) *Cache {
	return &Cache{
		lru:    lru.NewLRU[string, *store.Link](size, nil, ttl),
		lookup: lookup,
	}
}

// Get returns the link for a code, from cache or via a single deduplicated
// database lookup. Returns store.ErrNotFound for unknown codes.
func (c *Cache) Get(ctx context.Context, code string) (*store.Link, error) {
	if l, ok := c.lru.Get(code); ok {
		if l == notFound {
			return nil, store.ErrNotFound
		}
		return l, nil
	}
	v, err, _ := c.group.Do(code, func() (any, error) {
		l, err := c.lookup(ctx, code)
		if errors.Is(err, store.ErrNotFound) {
			c.lru.Add(code, notFound)
			return nil, err
		}
		if err != nil {
			return nil, err
		}
		c.lru.Add(code, l)
		return l, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*store.Link), nil
}

// Invalidate drops a code after a create/delete so readers never see a stale
// negative entry (or a deleted link) for longer than one round trip.
func (c *Cache) Invalidate(code string) {
	c.lru.Remove(code)
}
