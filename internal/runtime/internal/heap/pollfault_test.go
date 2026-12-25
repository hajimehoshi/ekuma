// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func pollFaultPoints(total uint64) []uint64 {
	if total == 0 {
		return nil
	}
	if total <= 128 {
		pts := make([]uint64, total)
		for i := range total {
			pts[i] = i + 1
		}
		return pts
	}
	pts := make([]uint64, 0, 128)
	for k := uint64(1); k <= 32; k++ {
		pts = append(pts, k)
	}
	lo, hi := uint64(33), total-32
	if lo <= hi {
		const midCount = 64
		span := hi - lo
		for i := range uint64(midCount) {
			k := lo + (span*i)/(midCount-1)
			if len(pts) == 0 || pts[len(pts)-1] < k {
				pts = append(pts, k)
			}
		}
	}
	for k := total - 31; k <= total; k++ {
		if len(pts) == 0 || pts[len(pts)-1] < k {
			pts = append(pts, k)
		}
	}
	return pts
}

func runHeapPollFault(poller *heap.Poller, limit uint64, fn func()) (interrupted bool) {
	cause := errors.New("test poll fault")
	heap.PollerStartPollWatchdog(poller, limit, nil)
	heap.PollerSetInterruptCause(poller, &cause)
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(*heap.InterruptSignal); ok {
				interrupted = true
			} else {
				panic(r)
			}
		}
		heap.PollerStopPollWatchdog(poller)
		heap.PollerSetInterrupted(poller, false)
		heap.PollerSetInterruptCause(poller, nil)
		heap.PollerClearRaised(poller)
		heap.PollerResetAllocDebt(poller)
	}()
	fn()
	return false
}

func runAllPollFaults[S any](t *testing.T, setup func() (S, *heap.Poller), op func(S), verify func(*testing.T, S)) {
	t.Helper()

	var totalPolls uint64
	func() {
		state, poller := setup()
		heap.PollerStartPollWatchdog(poller, 0, nil)
		op(state)
		totalPolls, _ = heap.PollerStopPollWatchdog(poller)
		heap.PollerResetAllocDebt(poller)
		verify(t, state)
	}()
	runtime.GC()
	runtime.GC()

	if totalPolls == 0 {
		t.Fatal("baseline operation performed 0 polls")
	}

	for _, k := range pollFaultPoints(totalPolls) {
		func() {
			state, poller := setup()
			interrupted := runHeapPollFault(poller, k, func() {
				op(state)
			})
			if !interrupted {
				t.Errorf("k=%d/%d: operation did not interrupt", k, totalPolls)
			}
			verify(t, state)
		}()
		runtime.GC()
		runtime.GC()
	}
}

func TestWeakTablePollFaultExhaustive(t *testing.T) {
	newSpaceKeys := func(r *heap.RealmPart, n int) []heap.Value {
		keys := make([]heap.Value, n)
		for i := range keys {
			keys[i] = heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r)))
		}
		return keys
	}

	t.Run("SetHeapToPrimAndShrinkKeys", func(t *testing.T) {
		type state struct {
			r      *heap.RealmPart
			first  *heap.WeakTable
			table  *heap.WeakTable
			keys   []heap.Value
			oldVal heap.Value
		}
		const n = 2000
		const keep = 500
		runAllPollFaults(t,
			func() (state, *heap.Poller) {
				r := heap.NewTestArrayRealm()
				first, table := heap.NewWeakTable(), heap.NewWeakTable()
				keys := newSpaceKeys(r, n)
				for _, k := range keys {
					first.Set(k, heap.Number(0))
					table.Set(k, heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r))))
				}
				for i := keep; i < n; i++ {
					table.Delete(keys[i])
				}
				oldVal, ok := table.Get(keys[0])
				if !ok {
					t.Fatal("missing keys[0] in setup")
				}
				heap.PollerResetAllocDebt(&r.Space.Poller)
				heap.PollerChargeAlloc(&r.Space.Poller, poll.Interval-1)
				return state{
					r:      r,
					first:  first,
					table:  table,
					keys:   keys[:keep],
					oldVal: oldVal,
				}, &r.Space.Poller
			},
			func(s state) {
				s.table.Set(s.keys[0], heap.Number(42))
				s.table.Delete(s.keys[1])
			},
			func(t *testing.T, s state) {
				if err := heap.WeakTableConsistentForTest(s.table, s.keys); err != nil {
					t.Errorf("inconsistent WeakTable: %v", err)
				}
				if got, ok := s.table.Get(s.keys[0]); !ok || (!heap.SameValue(nil, got, s.oldVal) && !heap.SameValue(nil, got, heap.Number(42))) {
					t.Errorf("keys[0] corrupted: got (%v, %v)", got, ok)
				}
				s.table.Set(s.keys[0], heap.Number(42))
				s.table.Delete(s.keys[1])
				if err := heap.WeakTableConsistentForTest(s.table, s.keys); err != nil {
					t.Errorf("inconsistent WeakTable after retry: %v", err)
				}
				runtime.KeepAlive(s.first)
				runtime.KeepAlive(s.keys)
			},
		)
	})

	t.Run("SetPrimToHeapAndShrinkPrims", func(t *testing.T) {
		type state struct {
			r      *heap.RealmPart
			first  *heap.WeakTable
			table  *heap.WeakTable
			keys   []heap.Value
			newVal heap.Value
		}
		const n = 2500
		const keep = 716
		runAllPollFaults(t,
			func() (state, *heap.Poller) {
				r := heap.NewTestArrayRealm()
				first, table := heap.NewWeakTable(), heap.NewWeakTable()
				keys := newSpaceKeys(r, n)
				for i, k := range keys {
					first.Set(k, heap.Number(0))
					table.Set(k, heap.Number(float64(i)))
				}
				for i := keep; i < n; i++ {
					table.Delete(keys[i])
				}
				newVal := heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r)))
				heap.PollerResetAllocDebt(&r.Space.Poller)
				heap.PollerChargeAlloc(&r.Space.Poller, poll.Interval-1)
				return state{
					r:      r,
					first:  first,
					table:  table,
					keys:   keys[:keep],
					newVal: newVal,
				}, &r.Space.Poller
			},
			func(s state) {
				s.table.Set(s.keys[0], s.newVal)
				s.table.Delete(s.keys[1])
			},
			func(t *testing.T, s state) {
				if err := heap.WeakTableConsistentForTest(s.table, s.keys); err != nil {
					t.Errorf("inconsistent WeakTable: %v", err)
				}
				if got, ok := s.table.Get(s.keys[0]); !ok || (!heap.SameValue(nil, got, heap.Number(0)) && !heap.SameValue(nil, got, s.newVal)) {
					t.Errorf("keys[0] corrupted: got (%v, %v)", got, ok)
				}
				s.table.Set(s.keys[0], s.newVal)
				s.table.Delete(s.keys[1])
				if err := heap.WeakTableConsistentForTest(s.table, s.keys); err != nil {
					t.Errorf("inconsistent WeakTable after retry: %v", err)
				}
				runtime.KeepAlive(s.first)
				runtime.KeepAlive(s.keys)
			},
		)
	})

	t.Run("GrowAndSweepPrimTable", func(t *testing.T) {
		type state struct {
			r     *heap.RealmPart
			first *heap.WeakTable
			table *heap.WeakTable
			keys  []heap.Value
		}
		const n = 2200
		runAllPollFaults(t,
			func() (state, *heap.Poller) {
				r := heap.NewTestArrayRealm()
				first, table := heap.NewWeakTable(), heap.NewWeakTable()
				keys := newSpaceKeys(r, n)
				for _, k := range keys {
					first.Set(k, heap.Number(0))
				}
				heap.PollerResetAllocDebt(&r.Space.Poller)
				return state{
					r:     r,
					first: first,
					table: table,
					keys:  keys,
				}, &r.Space.Poller
			},
			func(s state) {
				for i, k := range s.keys {
					s.table.Set(k, heap.Number(float64(i)))
				}
				for i := range s.keys {
					if i%2 == 0 {
						s.table.Delete(s.keys[i])
					}
				}
			},
			func(t *testing.T, s state) {
				if err := heap.WeakTableConsistentForTest(s.table, s.keys); err != nil {
					t.Errorf("inconsistent WeakTable: %v", err)
				}
				runtime.KeepAlive(s.first)
				runtime.KeepAlive(s.keys)
			},
		)
	})
}

func TestRealmMaterializePollFaultExhaustive(t *testing.T) {
	type state struct {
		r  *heap.RealmPart
		fn *heap.Object
	}
	longName := wtf8.String(strings.Repeat("fn_", poll.Chunk))
	runAllPollFaults(t,
		func() (state, *heap.Poller) {
			a, _ := heap.NewTestTwoRealms()
			fn := heap.NewLazyNativeFuncForTest(a, longName, 3)
			return state{
				r:  a,
				fn: fn,
			}, &a.Space.Poller
		},
		func(s state) {
			heap.RealmMaterialize(s.r, s.fn)
		},
		func(t *testing.T, s state) {
			if err := heap.FunctionMaterializeConsistentForTest(s.r, s.fn); err != nil {
				t.Errorf("inconsistent function after RealmMaterialize interrupt: %v", err)
			}
			// Retrying RealmMaterialize after interruption must complete cleanly.
			heap.RealmMaterialize(s.r, s.fn)
			if err := heap.FunctionMaterializeConsistentForTest(s.r, s.fn); err != nil {
				t.Errorf("inconsistent function after RealmMaterialize retry: %v", err)
			}
		},
	)
}

func newTestSpliceArrayRealm() *heap.RealmPart {
	r := heap.NewTestArrayRealm()
	arrProto := heap.RealmIntrinsic(r, heap.IntrinsicArrayPrototype)
	ctor := heap.NewObject(heap.RealmObjectShape(r))
	speciesGetter := heap.NewObject(heap.RealmObjectShape(r))
	r.SetIntrinsic(heap.IntrinsicArray, ctor)
	r.SetIntrinsic(heap.IntrinsicArraySpeciesGetter, speciesGetter)
	heap.SpaceAdd(r.Space, arrProto, r.Key(heap.KeyConstructor), heap.ObjectValue(ctor), heap.FlagsHidden)
	heap.SpaceAdd(r.Space, ctor, r.WellKnownSymbol(heap.SymbolSpecies), heap.NewAccessor(speciesGetter, nil), heap.FlagAccessor|heap.FlagConfigurable)
	return r
}

func TestArrayShiftPollFaultExhaustive(t *testing.T) {
	const arrLen = poll.Interval*2 + 64

	t.Run("SpliceInPlaceShrinkBoxed", func(t *testing.T) {
		type state struct {
			r   *heap.RealmPart
			arr *heap.Object
		}
		runAllPollFaults(t,
			func() (state, *heap.Poller) {
				r := newTestSpliceArrayRealm()
				elems := make([]heap.Value, arrLen, arrLen+128)
				for i := range elems {
					elems[i] = heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r)))
				}
				arr := heap.NewArray(heap.RealmArrayShape(r), elems)
				return state{
					r:   r,
					arr: arr,
				}, &r.Space.Poller
			},
			func(s state) {
				if _, ok := heap.RealmSpliceElements(s.r, s.arr, arrLen, 4, 64, []heap.Value{heap.Number(1), heap.Number(2)}); !ok {
					t.Fatal("RealmSpliceElements returned false")
				}
			},
			func(t *testing.T, s state) {
				if err := heap.ArrayStorageConsistentForTest(s.arr); err != nil {
					t.Errorf("inconsistent array after splice shrink interrupt: %v", err)
				}
				n := heap.ObjectElemCount(s.arr)
				if n != arrLen && n != arrLen-62 {
					t.Errorf("unexpected elemsLen=%d, want %d or %d", n, arrLen, arrLen-62)
				}
			},
		)
	})

	t.Run("SpliceInPlaceGrowBoxed", func(t *testing.T) {
		type state struct {
			r     *heap.RealmPart
			arr   *heap.Object
			items []heap.Value
		}
		runAllPollFaults(t,
			func() (state, *heap.Poller) {
				r := newTestSpliceArrayRealm()
				elems := make([]heap.Value, arrLen, arrLen+128)
				for i := range elems {
					elems[i] = heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r)))
				}
				arr := heap.NewArray(heap.RealmArrayShape(r), elems)
				items := make([]heap.Value, 64)
				for i := range items {
					items[i] = heap.Number(float64(i))
				}
				return state{
					r:     r,
					arr:   arr,
					items: items,
				}, &r.Space.Poller
			},
			func(s state) {
				if _, ok := heap.RealmSpliceElements(s.r, s.arr, arrLen, 4, 4, s.items); !ok {
					t.Fatal("RealmSpliceElements returned false")
				}
			},
			func(t *testing.T, s state) {
				if err := heap.ArrayStorageConsistentForTest(s.arr); err != nil {
					t.Errorf("inconsistent array after splice grow interrupt: %v", err)
				}
				n := heap.ObjectElemCount(s.arr)
				if n != arrLen && n != arrLen+60 {
					t.Errorf("unexpected elemsLen=%d, want %d or %d", n, arrLen, arrLen+60)
				}
			},
		)
	})

	t.Run("SpliceInPlacePackedInts", func(t *testing.T) {
		type state struct {
			r     *heap.RealmPart
			arr   *heap.Object
			items []heap.Value
		}
		runAllPollFaults(t,
			func() (state, *heap.Poller) {
				r := newTestSpliceArrayRealm()
				arr := r.NewArrayWithRoom(0, arrLen+128)
				for i := range arrLen {
					heap.RealmAddIndex(r, arr, uint32(i), heap.Number(float64(i)), heap.FlagsData)
				}
				items := make([]heap.Value, 32)
				for i := range items {
					items[i] = heap.Number(float64(i + 100))
				}
				return state{
					r:     r,
					arr:   arr,
					items: items,
				}, &r.Space.Poller
			},
			func(s state) {
				if _, ok := heap.RealmSpliceElements(s.r, s.arr, arrLen, 4, 8, s.items); !ok {
					t.Fatal("RealmSpliceElements returned false")
				}
			},
			func(t *testing.T, s state) {
				if err := heap.ArrayStorageConsistentForTest(s.arr); err != nil {
					t.Errorf("inconsistent packed array after splice interrupt: %v", err)
				}
				n := heap.ObjectElemCount(s.arr)
				if n != arrLen && n != arrLen+24 {
					t.Errorf("unexpected elemsLen=%d, want %d or %d", n, arrLen, arrLen+24)
				}
			},
		)
	})

	t.Run("UnshiftInPlaceBoxed", func(t *testing.T) {
		type state struct {
			r     *heap.RealmPart
			arr   *heap.Object
			items []heap.Value
		}
		runAllPollFaults(t,
			func() (state, *heap.Poller) {
				r := heap.NewTestArrayRealm()
				elems := make([]heap.Value, arrLen, arrLen+128)
				for i := range elems {
					elems[i] = heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r)))
				}
				arr := heap.NewArray(heap.RealmArrayShape(r), elems)
				items := make([]heap.Value, 32)
				for i := range items {
					items[i] = heap.Number(float64(i))
				}
				return state{
					r:     r,
					arr:   arr,
					items: items,
				}, &r.Space.Poller
			},
			func(s state) {
				heap.RealmPrependElements(s.r, s.arr, s.items)
			},
			func(t *testing.T, s state) {
				if err := heap.ArrayStorageConsistentForTest(s.arr); err != nil {
					t.Errorf("inconsistent array after unshift interrupt: %v", err)
				}
				n := heap.ObjectElemCount(s.arr)
				if n != arrLen && n != arrLen+32 {
					t.Errorf("unexpected elemsLen=%d, want %d or %d", n, arrLen, arrLen+32)
				}
			},
		)
	})
}
