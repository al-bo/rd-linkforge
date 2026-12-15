package cache

import (
	"container/list"
	"errors"
	"sync"
	"time"
)

// ErrInvalidCapacity indicates that the requested capacity is not positive.
var ErrInvalidCapacity = errors.New("cache: capacity must be positive")

// LRU is a bounded least-recently-used cache. It is safe for concurrent use.
// Use NewLRU to initialize an LRU. An LRU must not be copied after first use.
// Expiration is lazy. Len and Keys include expired entries until Get discovers
// and removes them, or they are otherwise deleted or evicted.
type LRU[K comparable, V any] struct {
	mu     sync.Mutex
	list   list.List
	keyMap map[K]*list.Element
	size   int
	ttl    time.Duration
	now    func() time.Time
}

type entry[K comparable, V any] struct {
	key       K
	value     V
	expiresAt time.Time
}

var _ Cache[string, int] = (*LRU[string, int])(nil)

type options struct {
	ttl time.Duration
	now func() time.Time
}

// Option configures an LRU during construction. Options returned by this
// package can be reused across concurrent calls to NewLRU.
type Option func(*options)

func WithTTL(ttl time.Duration) Option {
	return func(cfg *options) {
		if ttl > 0 {
			cfg.ttl = ttl
		}
	}
}

func WithClock(now func() time.Time) Option {
	return func(cfg *options) {
		if now != nil {
			cfg.now = now
		}
	}
}

// NewLRU returns nil and ErrInvalidCapacity when capacity is zero or negative.
func NewLRU[K comparable, V any](capacity int, opts ...Option) (*LRU[K, V], error) {
	if capacity <= 0 {
		return nil, ErrInvalidCapacity
	}

	cfg := options{now: time.Now}
	for _, opt := range opts {
		opt(&cfg)
	}

	lru := &LRU[K, V]{
		keyMap: make(map[K]*list.Element),
		size:   capacity,
		ttl:    cfg.ttl,
		now:    cfg.now,
	}

	return lru, nil
}

// Get marks a hit as most recently used. A miss returns the zero value and false.
func (c *LRU[K, V]) Get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var empty V
	v, ok := c.keyMap[key]

	if !ok {
		return empty, false
	}

	item := v.Value.(entry[K, V])
	if c.ttl > 0 && !c.now().Before(item.expiresAt) {
		c.list.Remove(v)
		delete(c.keyMap, key)
		return empty, false
	}

	c.list.MoveToFront(v)
	return item.value, true
}

// Put adds or updates key and marks it as most recently used.
// At capacity, it evicts the least recently used entry before adding a new key.
func (c *LRU[K, V]) Put(key K, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()

	item := entry[K, V]{key: key, value: value}
	if c.ttl > 0 {
		item.expiresAt = c.now().Add(c.ttl)
	}

	if element, ok := c.keyMap[key]; ok {
		element.Value = item
		c.list.MoveToFront(element)
		return
	}

	if c.list.Len() == c.size {
		oldest := c.list.Back()
		oldKey := oldest.Value.(entry[K, V]).key
		c.list.Remove(oldest)
		delete(c.keyMap, oldKey)
	}

	element := c.list.PushFront(item)
	c.keyMap[key] = element
}

// Delete removes key if present; a missing key has no effect.
func (c *LRU[K, V]) Delete(key K) {
	c.mu.Lock()
	defer c.mu.Unlock()

	v, ok := c.keyMap[key]
	if ok {
		c.list.Remove(v)
		delete(c.keyMap, key)
	}
}

// Len returns the number of stored entries.
func (c *LRU[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.keyMap)
}

// Keys returns keys from most to least recently used without changing their order.
func (c *LRU[K, V]) Keys() []K {
	c.mu.Lock()
	defer c.mu.Unlock()

	keys := make([]K, 0, c.list.Len())
	for element := c.list.Front(); element != nil; element = element.Next() {
		keys = append(keys, element.Value.(entry[K, V]).key)
	}
	return keys
}
