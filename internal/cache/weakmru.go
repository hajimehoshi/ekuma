// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package cache

import (
	"slices"
	"sync"
	"weak"
)

// WeakEntry holds a weak reference managed by a [WeakMRU].
// The zero value is empty and ready to use.
type WeakEntry[T any] struct {
	wp weak.Pointer[T]
}

// WeakMRU pins recently used values strongly so weak references to them survive GC.
type WeakMRU[T any] struct {
	mu  sync.RWMutex
	mru []*T
	hot int
}

// NewWeakMRU returns a [WeakMRU] that retains up to size recently used values.
// Values in the first hot slots skip write-locking on repeated hits.
func NewWeakMRU[T any](size, hot int) *WeakMRU[T] {
	if size < 0 {
		size = 0
	}
	hot = min(max(hot, 0), size)
	return &WeakMRU[T]{
		mru: make([]*T, size),
		hot: hot,
	}
}

// Peek returns the cached value of e if still live, or nil.
func (c *WeakMRU[T]) Peek(e *WeakEntry[T]) *T {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return e.wp.Value()
}

// Get returns the cached value of e, or calls load to populate it and pins the result.
func (c *WeakMRU[T]) Get(e *WeakEntry[T], load func() *T) *T {
	if v, hot := c.peek(e); v != nil {
		if !hot {
			c.Pin(v)
		}
		return v
	}
	return c.store(e, load())
}

// Pin promotes v to the front of the MRU ring unless it is already in the hot prefix.
func (c *WeakMRU[T]) Pin(v *T) {
	if c.isHot(v) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pinLocked(v)
}

// Clear releases all strong references held in the MRU ring.
func (c *WeakMRU[T]) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.mru)
}

func (c *WeakMRU[T]) peek(e *WeakEntry[T]) (v *T, hot bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	v = e.wp.Value()
	if v != nil {
		hot = slices.Contains(c.mru[:c.hot], v)
	}
	return v, hot
}

func (c *WeakMRU[T]) isHot(v *T) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Contains(c.mru[:c.hot], v)
}

func (c *WeakMRU[T]) store(e *WeakEntry[T], v *T) *T {
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing := e.wp.Value(); existing != nil {
		c.pinLocked(existing)
		return existing
	}
	e.wp = weak.Make(v)
	c.pinLocked(v)
	return v
}

func (c *WeakMRU[T]) pinLocked(v *T) {
	if len(c.mru) == 0 || c.mru[0] == v {
		return
	}
	for i := 1; i < len(c.mru); i++ {
		if c.mru[i] == v {
			copy(c.mru[1:i+1], c.mru[0:i])
			c.mru[0] = v
			return
		}
	}
	copy(c.mru[1:], c.mru[:len(c.mru)-1])
	c.mru[0] = v
}
