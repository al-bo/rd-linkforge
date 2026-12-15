package cache

import (
	"errors"
	"hash/maphash"
)

// ErrInvalidShardCount indicates that the requested shard count is not positive.
var ErrInvalidShardCount = errors.New("cache: shard count must be positive")

// ShardedLRU distributes keys among independently locked LRUs. Each shard
// evicts its own least recently used key when it reaches its share of capacity.
// The shard layout and hash seed stay fixed for the lifetime of the cache.
type ShardedLRU[K comparable, V any] struct {
	seed   maphash.Seed
	shards []*LRU[K, V]
}

var _ Cache[string, int] = (*ShardedLRU[string, int])(nil)

// NewShardedLRU splits the total capacity as evenly as possible. A small
// cache uses fewer shards so every shard can hold at least one entry.
func NewShardedLRU[K comparable, V any](capacity, shardCount int, opts ...Option) (*ShardedLRU[K, V], error) {
	if capacity <= 0 {
		return nil, ErrInvalidCapacity
	}
	if shardCount <= 0 {
		return nil, ErrInvalidShardCount
	}

	shardCount = min(shardCount, capacity)
	c := &ShardedLRU[K, V]{
		seed:   maphash.MakeSeed(),
		shards: make([]*LRU[K, V], shardCount),
	}
	base, extra := capacity/shardCount, capacity%shardCount
	for i := range c.shards {
		size := base
		if i < extra {
			size++
		}
		shard, err := NewLRU[K, V](size, opts...)
		if err != nil {
			return nil, err
		}
		c.shards[i] = shard
	}
	return c, nil
}

func (c *ShardedLRU[K, V]) shard(key K) *LRU[K, V] {
	index := maphash.Comparable(c.seed, key) % uint64(len(c.shards))
	return c.shards[index]
}

// Get marks a hit as most recently used in its shard.
func (c *ShardedLRU[K, V]) Get(key K) (V, bool) {
	return c.shard(key).Get(key)
}

// Put inserts or updates a key in its shard.
func (c *ShardedLRU[K, V]) Put(key K, value V) {
	c.shard(key).Put(key, value)
}

// Delete removes the key if present.
func (c *ShardedLRU[K, V]) Delete(key K) {
	c.shard(key).Delete(key)
}

// Len sums shard sizes. Concurrent writes can occur between shard reads.
func (c *ShardedLRU[K, V]) Len() int {
	total := 0
	for _, shard := range c.shards {
		total += shard.Len()
	}
	return total
}
