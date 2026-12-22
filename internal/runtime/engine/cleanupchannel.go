// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"runtime"
	"sync"
	"sync/atomic"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// cleanupChannel bridges Go runtime.AddCleanup callbacks to an agent's mailbox.
// Push may be called from any goroutine; take and close are called by the owning agent.
type cleanupChannel[T any] struct {
	pending atomic.Bool
	mailbox weak.Pointer[mailbox]

	mu     sync.Mutex
	closed bool
	items  []T
}

func (c *cleanupChannel[T]) init(mb *mailbox) {
	c.mailbox = weak.Make(mb)
}

func (c *cleanupChannel[T]) isPending() bool {
	return c.pending.Load()
}

func (c *cleanupChannel[T]) push(v T) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.items = append(c.items, v)
	c.pending.Store(true)
	if mb := c.mailbox.Value(); mb != nil {
		mb.poke()
	}
}

func (c *cleanupChannel[T]) take() []T {
	c.mu.Lock()
	defer c.mu.Unlock()
	items := c.items
	c.items = nil
	c.pending.Store(false)
	return items
}

func (c *cleanupChannel[T]) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.items = nil
	c.pending.Store(false)
}

// cleanupEntry holds a single runtime.Cleanup shared across owners for one key.
type cleanupEntry[Owner comparable] struct {
	cleanup runtime.Cleanup
	owners  poll.PeakMap[Owner, struct{}]
}

// dedupCleanupTable deduplicates runtime.AddCleanup per key across multiple owners.
// Callers must synchronize access with a mutex.
type dedupCleanupTable[K comparable, Owner comparable] struct {
	entries poll.PeakMap[K, *cleanupEntry[Owner]]
}

func (t *dedupCleanupTable[K, Owner]) len() int {
	return t.entries.Len()
}

func (t *dedupCleanupTable[K, Owner]) add(key K, owner Owner, ownerKeys *poll.PeakMap[K, struct{}], register func() runtime.Cleanup) {
	ownerKeys.Set(key, struct{}{})
	e := t.entries.At(key)
	if e == nil {
		e = &cleanupEntry[Owner]{
			cleanup: register(),
		}
		e.owners.Set(owner, struct{}{})
		t.entries.Set(key, e)
		return
	}
	e.owners.Set(owner, struct{}{})
}

func (t *dedupCleanupTable[K, Owner]) detach(key K, owner Owner, ownerKeys *poll.PeakMap[K, struct{}]) (runtime.Cleanup, bool) {
	ownerKeys.Delete(key)
	e := t.entries.At(key)
	if e == nil {
		return runtime.Cleanup{}, false
	}
	e.owners.Delete(owner)
	if e.owners.Len() == 0 {
		t.entries.Delete(key)
		return e.cleanup, true
	}
	return runtime.Cleanup{}, false
}

func (t *dedupCleanupTable[K, Owner]) shrink(poller poll.Poller, key K, ownerKeys *poll.PeakMap[K, struct{}], minShrink int) {
	ownerKeys.ShrinkIfNeeded(poller, minShrink)
	if e := t.entries.At(key); e != nil {
		e.owners.ShrinkIfNeeded(poller, minShrink)
	}
	t.entries.ShrinkIfNeeded(poller, minShrink)
}

func (t *dedupCleanupTable[K, Owner]) detachOwner(owner Owner, ownerKeys *poll.PeakMap[K, struct{}], minShrink int, toStop []runtime.Cleanup) []runtime.Cleanup {
	//ekuma:bounded-loop runs on Go runtime.Cleanup goroutine after GC with no execution context
	for key := range ownerKeys.All() {
		e := t.entries.At(key)
		if e == nil {
			continue
		}
		e.owners.Delete(owner)
		if e.owners.Len() == 0 {
			t.entries.Delete(key)
			toStop = append(toStop, e.cleanup)
		} else {
			e.owners.ShrinkIfNeeded(poll.Noop{}, minShrink)
		}
	}
	ownerKeys.Reset()
	t.entries.ShrinkIfNeeded(poll.Noop{}, minShrink)
	return toStop
}

func (t *dedupCleanupTable[K, Owner]) take(key K) *cleanupEntry[Owner] {
	e := t.entries.At(key)
	if e == nil {
		return nil
	}
	t.entries.Delete(key)
	return e
}

func (t *dedupCleanupTable[K, Owner]) shrinkEntries(poller poll.Poller, minShrink int) {
	t.entries.ShrinkIfNeeded(poller, minShrink)
}

func (t *dedupCleanupTable[K, Owner]) drainCleanups(toStop []runtime.Cleanup) []runtime.Cleanup {
	//ekuma:bounded-loop runs during agent.Discard when the VM is already unusable
	for _, e := range t.entries.All() {
		toStop = append(toStop, e.cleanup)
	}
	t.entries.Reset()
	return toStop
}
