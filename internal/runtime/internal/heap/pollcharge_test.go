// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func catchInterrupt(fn func()) *heap.InterruptSignal {
	var sig *heap.InterruptSignal
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				if s, ok := rec.(*heap.InterruptSignal); ok {
					sig = s
					return
				}
				panic(rec)
			}
		}()
		fn()
	}()
	return sig
}

func TestSparseIndexTreeAllocCharging(t *testing.T) {
	// Size the sparse object dynamically from poll.Interval so B-tree node allocations
	// cross the allocation-debt threshold on both 32-bit and 64-bit targets.
	const minKeysPerNode = 31
	approxNodeBytes := int(unsafe.Sizeof([64]uint32{})) + int(unsafe.Sizeof(uintptr(0)))
	nodesNeeded := poll.Interval/approxNodeBytes + 2
	numIndices := max(128, nodesNeeded*minKeysPerNode)

	t.Run("sparseIndexCache", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		a := r.NewArray(nil)
		// Force sparse storage by adding non-default attributes on index 0.
		heap.RealmReplaceOwn(r, a, heap.IndexKey(0), heap.Number(0), heap.FlagEnumerable)
		for i := 1; i <= numIndices; i++ {
			heap.SpaceAdd(r.Space, a, heap.RealmIndexName(r, uint32(i*17)), heap.Number(float64(i)), heap.FlagsData)
		}

		cause := errors.New("sparse tree interrupted")
		heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
		heap.PollerSetInterrupted(&r.Space.Poller, true)

		sig := catchInterrupt(func() {
			heap.RealmSkipHoles(r, a, 1, int64(numIndices*17+10))
		})
		if sig == nil || !errors.Is(sig.Cause, cause) {
			t.Errorf("sparseIndexCache.ensure interrupt = %v, want cause %v", sig, cause)
		}
	})

	t.Run("largeIndexCache", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		o := heap.NewObject(heap.RealmObjectShape(r))
		const base = int64(heap.MaxArrayIndex) + 10
		for i := range numIndices {
			k := r.Intern(wtf8.String(strconv.FormatInt(base+int64(i)*17, 10)))
			heap.SpaceAdd(r.Space, o, k, heap.Number(float64(i)), heap.FlagsData)
		}

		cause := errors.New("large tree interrupted")
		heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
		heap.PollerSetInterrupted(&r.Space.Poller, true)

		sig := catchInterrupt(func() {
			heap.RealmSkipHoles(r, o, base, base+int64(numIndices)*17+10)
		})
		if sig == nil || !errors.Is(sig.Cause, cause) {
			t.Errorf("largeIndexCache.ensure interrupt = %v, want cause %v", sig, cause)
		}
	})
}

func TestRealmIndexNamePollCharging(t *testing.T) {
	r := heap.NewTestArrayRealm()
	// Intern enough distinct index strings to trigger string-table growth and allocation debt.
	n := max(4096, poll.AllocLimit[uintptr]()*2)

	cause := errors.New("index name interrupted")
	heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
	heap.PollerSetInterrupted(&r.Space.Poller, true)

	sig := catchInterrupt(func() {
		for i := 10; i < 10+n; i++ {
			_ = heap.RealmIndexName(r, uint32(i))
		}
	})
	if sig == nil || !errors.Is(sig.Cause, cause) {
		t.Errorf("RealmIndexName interrupt = %v, want cause %v", sig, cause)
	}
}

func TestErrorStackBuilderCharging(t *testing.T) {
	r := heap.NewTestArrayRealm()
	msg := wtf8.String(strings.Repeat("e", poll.Interval*2+17))

	cause := errors.New("error stack interrupted")
	heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
	heap.PollerSetInterrupted(&r.Space.Poller, true)

	sig := catchInterrupt(func() {
		_ = heap.FormatStack(&r.Space.Poller, "Error", msg, limits.MaxStringLength)
	})
	if sig == nil || !errors.Is(sig.Cause, cause) {
		t.Errorf("FormatStack interrupt = %v, want cause %v", sig, cause)
	}
}

func TestCheckpointsOfAllocCharging(t *testing.T) {
	r := heap.NewTestArrayRealm()
	// A non-ASCII string with mostly 1-byte ASCII bytes forces checkpointsOf to grow its
	// uint32 checkpoint slice past its initial len(s)/(3*64)+1 capacity and cross poll.Interval.
	nCheckpoints := poll.AllocLimit[uint32]() + 64
	raw := wtf8.String("\u00e9" + strings.Repeat("a", nCheckpoints*64))
	v := r.NewString(raw)
	o := heap.ValueRawObject(v)
	targetIdx := heap.ObjectStringLength(o) / 2

	cause := errors.New("checkpointsOf interrupted")
	heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
	heap.PollerSetInterrupted(&r.Space.Poller, true)

	sig := catchInterrupt(func() {
		_ = heap.ObjectUnitAt(o, &r.Space.Poller, targetIdx)
	})
	if sig == nil || !errors.Is(sig.Cause, cause) {
		t.Errorf("checkpointsOf interrupt = %v, want cause %v", sig, cause)
	}
}
