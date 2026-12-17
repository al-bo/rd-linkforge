package cache

import (
	"errors"
	"testing"
	"time"
)

func TestShardedLRUCapacity(t *testing.T) {
	for _, tc := range []struct {
		capacity, shards int
		sizes            []int
		wantErr          error
	}{
		{0, 2, nil, ErrInvalidCapacity},
		{-1, 2, nil, ErrInvalidCapacity},
		{8, 0, nil, ErrInvalidShardCount},
		{8, -1, nil, ErrInvalidShardCount},
		{1, 32, []int{1}, nil},
		{3, 32, []int{1, 1, 1}, nil},
		{8, 3, []int{3, 3, 2}, nil},
		{12, 4, []int{3, 3, 3, 3}, nil},
	} {
		c, err := NewShardedLRU[string, int](tc.capacity, tc.shards)
		if !errors.Is(err, tc.wantErr) || (c == nil) != (tc.wantErr != nil) {
			t.Fatalf("NewShardedLRU(%d, %d) = %v, %v; want error %v", tc.capacity, tc.shards, c, err, tc.wantErr)
		}
		if err != nil {
			continue
		}
		if len(c.shards) != len(tc.sizes) {
			t.Fatalf("capacity %d: got %d shards, want %d", tc.capacity, len(c.shards), len(tc.sizes))
		}
		for i, size := range tc.sizes {
			if got := c.shards[i].size; got != size {
				t.Errorf("capacity %d: shard %d holds %d entries, want %d", tc.capacity, i, got, size)
			}
		}
	}
}

func TestShardedLRULocalEviction(t *testing.T) {
	c, err := NewShardedLRU[int, int](4, 2)
	if err != nil {
		t.Fatal(err)
	}

	// Five keys guarantee three in the same shard for every random seed.
	groups := make(map[*LRU[int, int]][]int)
	var keys []int
	for key := range 5 {
		shard := c.shard(key)
		groups[shard] = append(groups[shard], key)
		if len(groups[shard]) == 3 {
			keys = groups[shard]
			break
		}
	}
	recent, oldest, next := keys[0], keys[1], keys[2]
	c.Put(recent, 1)
	c.Put(oldest, 2)
	c.Get(recent)
	c.Put(next, 3)
	if _, ok := c.Get(oldest); ok || c.Len() != 2 {
		t.Fatal("the full shard should evict its oldest key even when another shard has room")
	}
	if v, ok := c.Get(recent); !ok || v != 1 {
		t.Fatal("recently used key was evicted")
	}
	if v, ok := c.Get(next); !ok || v != 3 {
		t.Fatal("new key missing")
	}
}

func TestShardedLRUUpdateExpiryAndDelete(t *testing.T) {
	clock := &fakeClock{now: time.Unix(0, 0)}
	c, err := NewShardedLRU[string, int](10, 3, WithClock(clock.Now), WithTTL(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	c.Put("docs", 1)
	clock.now = clock.now.Add(30 * time.Second)
	c.Put("docs", 2)
	clock.now = clock.now.Add(30 * time.Second)
	if v, ok := c.Get("docs"); !ok || v != 2 || c.Len() != 1 {
		t.Fatal("Put should replace the value and restart the TTL")
	}
	clock.now = clock.now.Add(30 * time.Second)
	if _, ok := c.Get("docs"); ok || c.Len() != 0 {
		t.Fatal("Get should remove the entry at its new expiration time")
	}
	c.Put("docs", 3)
	c.Delete("docs")
	c.Delete("docs")
	if _, ok := c.Get("docs"); ok || c.Len() != 0 {
		t.Fatal("deleted key is still cached")
	}
}

func TestShardedLRUConcurrentAccess(t *testing.T) {
	c, err := NewShardedLRU[int, int](50, 8)
	if err != nil {
		t.Fatal(err)
	}
	hw5Hammer(t, c, 8, 3000)
	total := 0
	for _, shard := range c.shards {
		keys := shard.Keys()
		if len(keys) > shard.size {
			t.Errorf("shard has %d entries, capacity is %d", len(keys), shard.size)
		}
		for _, key := range keys {
			if c.shard(key) != shard {
				t.Errorf("key %d stored in the wrong shard", key)
			}
		}
		total += len(keys)
	}
	if n := c.Len(); n != total {
		t.Errorf("Len = %d, found %d entries in shards", n, total)
	}
}
