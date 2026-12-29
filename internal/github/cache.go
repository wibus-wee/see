package github

import (
	"container/list"
	"context"
	"strings"
	"sync"
	"time"

	"see/internal/safego"
)

const (
	defaultCacheMaxBytes = 64 << 20 // 64 MiB total ETag cache budget
	defaultCacheMaxEntry = 32 << 20 // 32 MiB max single cached response
)

type cacheEntry struct {
	key      string
	etag     string
	body     []byte
	storedAt time.Time
}

// etagCache is a bounded in-memory LRU cache keyed by normalized request URL + Accept header.
type etagCache struct {
	mu       sync.Mutex
	maxBytes int
	maxEntry int
	curBytes int
	order    *list.List
	entries  map[string]*list.Element
}

func newETagCache(maxBytes, maxEntry int) *etagCache {
	if maxBytes <= 0 {
		maxBytes = defaultCacheMaxBytes
	}
	if maxEntry <= 0 || maxEntry > maxBytes {
		maxEntry = min(defaultCacheMaxEntry, maxBytes)
	}
	return &etagCache{
		maxBytes: maxBytes,
		maxEntry: maxEntry,
		order:    list.New(),
		entries:  make(map[string]*list.Element),
	}
}

func (c *etagCache) Get(key string) (etag string, body []byte, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, found := c.entries[key]
	if !found {
		return "", nil, false
	}
	c.order.MoveToFront(elem)
	ent := elem.Value.(*cacheEntry)
	cp := make([]byte, len(ent.body))
	copy(cp, ent.body)
	return ent.etag, cp, true
}

func (c *etagCache) Put(key, etag string, body []byte) {
	if etag == "" || len(body) > c.maxEntry {
		return
	}
	cp := make([]byte, len(body))
	copy(cp, body)

	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, found := c.entries[key]; found {
		ent := elem.Value.(*cacheEntry)
		c.curBytes -= len(ent.body)
		ent.etag = etag
		ent.body = cp
		ent.storedAt = time.Now()
		c.curBytes += len(cp)
		c.order.MoveToFront(elem)
		c.evictLocked()
		return
	}
	ent := &cacheEntry{
		key:      key,
		etag:     etag,
		body:     cp,
		storedAt: time.Now(),
	}
	elem := c.order.PushFront(ent)
	c.entries[key] = elem
	c.curBytes += len(cp)
	c.evictLocked()
}

func (c *etagCache) evictLocked() {
	for c.curBytes > c.maxBytes && c.order.Len() > 0 {
		back := c.order.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*cacheEntry)
		c.curBytes -= len(ent.body)
		delete(c.entries, ent.key)
		c.order.Remove(back)
	}
}

func (c *etagCache) InvalidateContains(substr string) {
	if substr == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, elem := range c.entries {
		if strings.Contains(k, substr) {
			ent := elem.Value.(*cacheEntry)
			c.curBytes -= len(ent.body)
			delete(c.entries, k)
			c.order.Remove(elem)
		}
	}
}

func (c *etagCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order.Init()
	clear(c.entries)
	c.curBytes = 0
}

func (c *etagCache) Bytes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.curBytes
}

type flightCall[T any] struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	val     T
	err     error
}

// singleFlight deduplicates concurrent identical read calls without letting one
// cancelled caller poison unrelated concurrent waiters.
type singleFlight[T any] struct {
	mu    sync.Mutex
	calls map[string]*flightCall[T]
}

func (g *singleFlight[T]) Do(ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*flightCall[T])
	}
	call, joined := g.calls[key]
	if joined {
		call.waiters++
		g.mu.Unlock()
		return g.wait(ctx, call)
	}
	flightCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	call = &flightCall[T]{
		done:    make(chan struct{}),
		cancel:  cancel,
		waiters: 1,
	}
	g.calls[key] = call
	g.mu.Unlock()

	safego.Go("github/singleflight", func() {
		defer cancel()
		val, err := fn(flightCtx)
		g.mu.Lock()
		call.val = val
		call.err = err
		delete(g.calls, key)
		close(call.done)
		g.mu.Unlock()
	})

	return g.wait(ctx, call)
}

func (g *singleFlight[T]) wait(ctx context.Context, call *flightCall[T]) (T, error) {
	select {
	case <-call.done:
		return call.val, call.err
	case <-ctx.Done():
		g.mu.Lock()
		call.waiters--
		if call.waiters == 0 {
			call.cancel()
		}
		g.mu.Unlock()
		var zero T
		return zero, ctx.Err()
	}
}
