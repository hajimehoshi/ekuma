// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date

import "sync"

type genEntry[K comparable, V any] struct {
	key K
	val V
}

// genCache is a bounded two-generation cache. Entries inserted into cur rotate into prev
// when cur reaches max, and hits in prev are promoted back to cur.
type genCache[K comparable, V any] struct {
	mu   sync.RWMutex
	cur  map[K]genEntry[K, V]
	prev map[K]genEntry[K, V]
	max  int
}

func (c *genCache[K, V]) peek(k K) (v V, ok bool, inPrev bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e, found := c.cur[k]; found {
		return e.val, true, false
	}
	if e, found := c.prev[k]; found {
		return e.val, true, true
	}
	return v, false, false
}

func (c *genCache[K, V]) promote(k K) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.cur[k]; ok {
		return
	}
	e, ok := c.prev[k]
	if !ok {
		return
	}
	c.putLocked(e.key, e.val)
}

func (c *genCache[K, V]) get(k K) (V, bool) {
	v, ok, inPrev := c.peek(k)
	if ok && inPrev {
		c.promote(k)
	}
	return v, ok
}

func (c *genCache[K, V]) putLocked(k K, v V) {
	if len(c.cur) >= c.max {
		c.prev, c.cur = c.cur, c.prev
		clear(c.cur)
	}
	if c.cur == nil {
		c.cur = make(map[K]genEntry[K, V])
	}
	c.cur[k] = genEntry[K, V]{
		key: k,
		val: v,
	}
}

func (c *genCache[K, V]) store(k K, v V) V {
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.cur[k]; ok {
		return existing.val
	}
	if existing, ok := c.prev[k]; ok {
		c.putLocked(existing.key, existing.val)
		return existing.val
	}
	c.putLocked(k, v)
	return v
}

func (c *genCache[K, V]) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.cur)
	clear(c.prev)
}
