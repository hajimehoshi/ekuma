// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"testing"
	"time"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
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

type pollFaultSentinel struct{}

type countingPoller struct {
	count uint64
}

func (p *countingPoller) Poll() {
	p.count++
}

func (p *countingPoller) ChargeAlloc(bytes int) {
	if bytes > 0 {
		p.Poll()
	}
}

type failOnNthPoller struct {
	limit uint64
	count uint64
}

func (p *failOnNthPoller) Poll() {
	p.count++
	if p.count >= p.limit {
		panic(pollFaultSentinel{})
	}
}

func (p *failOnNthPoller) ChargeAlloc(bytes int) {
	if bytes > 0 {
		p.Poll()
	}
}

func runAllPollFaults[S any](t *testing.T, setup func() S, op func(S, poll.Poller), verify func(*testing.T, S, bool)) {
	t.Helper()

	var totalPolls uint64
	func() {
		state := setup()
		cp := &countingPoller{}
		op(state, cp)
		totalPolls = cp.count
		verify(t, state, false)
	}()
	runtime.GC()
	runtime.GC()

	if totalPolls == 0 {
		t.Fatal("baseline operation performed 0 polls")
	}

	for _, k := range pollFaultPoints(totalPolls) {
		func() {
			state := setup()
			fp := &failOnNthPoller{
				limit: k,
			}
			var interrupted bool
			func() {
				defer func() {
					if r := recover(); r != nil {
						if _, ok := r.(pollFaultSentinel); ok {
							interrupted = true
							return
						}
						panic(r)
					}
				}()
				op(state, fp)
			}()
			if !interrupted {
				t.Errorf("k=%d/%d: operation did not interrupt (polls=%d)", k, totalPolls, fp.count)
			}
			verify(t, state, true)
		}()
		runtime.GC()
		runtime.GC()
	}
}

func runContextPollFault(poller *heap.Poller, limit uint64, fn func()) (interrupted bool) {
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

func runAllContextPollFaults[S any](t *testing.T, setup func() (S, *heap.Poller), op func(S) error, verify func(*testing.T, S, bool)) {
	t.Helper()

	var totalPolls uint64
	func() {
		state, poller := setup()
		heap.PollerStartPollWatchdog(poller, 0, nil)
		if err := op(state); err != nil {
			t.Fatalf("baseline operation failed: %v", err)
		}
		totalPolls, _ = heap.PollerStopPollWatchdog(poller)
		heap.PollerResetAllocDebt(poller)
		verify(t, state, false)
	}()
	runtime.GC()
	runtime.GC()

	if totalPolls == 0 {
		t.Fatal("baseline operation performed 0 polls")
	}

	for _, k := range pollFaultPoints(totalPolls) {
		func() {
			state, poller := setup()
			var opErr error
			interrupted := runContextPollFault(poller, k, func() {
				opErr = op(state)
			})
			if !interrupted && opErr == nil {
				t.Errorf("k=%d/%d: operation did not interrupt", k, totalPolls)
			}
			verify(t, state, true)
		}()
		runtime.GC()
		runtime.GC()
	}
}

func TestFinalizationRegistryPollFaultExhaustive(t *testing.T) {
	t.Run("Unregister", func(t *testing.T) {
		type state struct {
			cx              *engine.ExecutionContext
			frObj           *heap.Object
			fr              *engine.FinalizationRegistry
			tok             heap.Value
			sharedTarget    heap.Value
			distinctTargets []heap.Value
		}
		runAllPollFaults(t,
			func() state {
				cx, _ := engine.NewExecutionContext(nil)
				cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
					return heap.Undefined
				})
				frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
				fr := engine.FinalizationRegistryData(heap.ObjectValue(frObj))

				tok := cx.NewPlainObject()
				sharedTarget := cx.NewPlainObject()
				for i := range 128 {
					fr.Register(nil, sharedTarget, heap.Number(float64(i)), tok)
				}
				distinctTargets := make([]heap.Value, 128)
				for i := range distinctTargets {
					distinctTargets[i] = cx.NewPlainObject()
					fr.Register(nil, distinctTargets[i], heap.Number(float64(i)), tok)
				}
				return state{
					cx:              cx,
					frObj:           frObj,
					fr:              fr,
					tok:             tok,
					sharedTarget:    sharedTarget,
					distinctTargets: distinctTargets,
				}
			},
			func(s state, p poll.Poller) {
				s.fr.Unregister(p, s.tok)
			},
			func(t *testing.T, s state, _ bool) {
				if err := engine.FinalizationRegistryConsistent(s.fr); err != nil {
					t.Errorf("inconsistent after Unregister: %v", err)
				}
				s.fr.Unregister(nil, s.tok)
				if err := engine.FinalizationRegistryConsistent(s.fr); err != nil {
					t.Errorf("inconsistent after Unregister retry: %v", err)
				}
				cells, tokens, tokenCleanups, _, _ := engine.FinalizationRegistryStats(s.fr)
				if cells != 0 || tokens != 0 || tokenCleanups != 0 {
					t.Errorf("after retry: cells=%d tokens=%d tokenCleanups=%d, want 0/0/0", cells, tokens, tokenCleanups)
				}
				runtime.KeepAlive(s.tok)
				runtime.KeepAlive(s.sharedTarget)
				runtime.KeepAlive(s.distinctTargets)
				runtime.KeepAlive(s.frObj)
			},
		)
	})

	t.Run("DrainDeadTokens", func(t *testing.T) {
		type state struct {
			cx       *engine.ExecutionContext
			frObj1   *heap.Object
			frObj2   *heap.Object
			fr1      *engine.FinalizationRegistry
			fr2      *engine.FinalizationRegistry
			target   heap.Value
			liveToks []heap.Value
		}
		const deadTokenCount = 80
		const cellsPerDeadToken = 2
		const liveCount = 24
		const wantCells = deadTokenCount*cellsPerDeadToken + liveCount
		runAllPollFaults(t,
			func() state {
				cx, _ := engine.NewExecutionContext(nil)
				cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
					return heap.Undefined
				})
				frObj1 := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
				frObj2 := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
				fr1 := engine.FinalizationRegistryData(heap.ObjectValue(frObj1))
				fr2 := engine.FinalizationRegistryData(heap.ObjectValue(frObj2))

				target := cx.NewPlainObject()
				liveToks := make([]heap.Value, liveCount)
				for i := range liveToks {
					liveToks[i] = cx.NewPlainObject()
					fr1.Register(nil, target, heap.Number(float64(i)), liveToks[i])
					fr2.Register(nil, target, heap.Number(float64(i)), liveToks[i])
				}

				weakToks := make([]weak.Pointer[heap.Object], deadTokenCount)
				func() {
					for i := range deadTokenCount {
						tok := cx.NewPlainObject()
						weakToks[i] = weak.Make(heap.ValueRawObject(tok))
						for j := range cellsPerDeadToken {
							fr1.Register(nil, target, heap.Number(float64(j)), tok)
							fr2.Register(nil, target, heap.Number(float64(j)), tok)
						}
					}
				}()
				for range 40 {
					runtime.GC()
					allDead := true
					for _, w := range weakToks {
						if w.Value() != nil {
							allDead = false
							break
						}
					}
					if allDead && engine.FinalizationPending(cx) {
						break
					}
					time.Sleep(time.Millisecond)
				}
				// Allow all cleanup callbacks to enqueue dead tokens.
				runtime.GC()
				time.Sleep(2 * time.Millisecond)
				if !engine.FinalizationPending(cx) {
					t.Fatal("dead tokens were not queued after GC")
				}
				return state{
					cx:       cx,
					frObj1:   frObj1,
					frObj2:   frObj2,
					fr1:      fr1,
					fr2:      fr2,
					target:   target,
					liveToks: liveToks,
				}
			},
			func(s state, p poll.Poller) {
				engine.DrainDeadTokens(s.cx, p)
			},
			func(t *testing.T, s state, _ bool) {
				if err := engine.FinalizationRegistryConsistent(s.fr1); err != nil {
					t.Errorf("fr1 inconsistent: %v", err)
				}
				if err := engine.FinalizationRegistryConsistent(s.fr2); err != nil {
					t.Errorf("fr2 inconsistent: %v", err)
				}
				for range 40 {
					runtime.GC()
					engine.DrainDeadTokens(s.cx, nil)
					_, tok1, tc1, _, _ := engine.FinalizationRegistryStats(s.fr1)
					_, tok2, tc2, _, _ := engine.FinalizationRegistryStats(s.fr2)
					if tok1 == liveCount && tc1 == liveCount && tok2 == liveCount && tc2 == liveCount && !engine.FinalizationPending(s.cx) {
						break
					}
					time.Sleep(time.Millisecond)
				}
				cells1, tok1, tc1, _, _ := engine.FinalizationRegistryStats(s.fr1)
				cells2, tok2, tc2, _, _ := engine.FinalizationRegistryStats(s.fr2)
				if cells1 != wantCells || tok1 != liveCount || tc1 != liveCount {
					t.Errorf("fr1 after resume: cells=%d tokens=%d tokenCleanups=%d, want %d/%d/%d", cells1, tok1, tc1, wantCells, liveCount, liveCount)
				}
				if cells2 != wantCells || tok2 != liveCount || tc2 != liveCount {
					t.Errorf("fr2 after resume: cells=%d tokens=%d tokenCleanups=%d, want %d/%d/%d", cells2, tok2, tc2, wantCells, liveCount, liveCount)
				}
				runtime.KeepAlive(s.target)
				runtime.KeepAlive(s.liveToks)
				runtime.KeepAlive(s.frObj1)
				runtime.KeepAlive(s.frObj2)
			},
		)
	})

	t.Run("NextDeadCellAndRemove", func(t *testing.T) {
		type state struct {
			cx          *engine.ExecutionContext
			frObj1      *heap.Object
			frObj2      *heap.Object
			fr1         *engine.FinalizationRegistry
			fr2         *engine.FinalizationRegistry
			liveTargets []heap.Value
			got         map[float64]bool
		}
		runAllPollFaults(t,
			func() state {
				cx, _ := engine.NewExecutionContext(nil)
				cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
					return heap.Undefined
				})
				frObj1 := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
				frObj2 := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
				fr1 := engine.FinalizationRegistryData(heap.ObjectValue(frObj1))
				fr2 := engine.FinalizationRegistryData(heap.ObjectValue(frObj2))

				// Keep 90 live targets + 1 dead target before unregistering 270 bulk targets
				// (peak = 361, threshold = 90) so Unregister leaves len=91 (> 90) unshrunk
				// and taking the dead target in NextDeadCell drops len to 90 (<= 90) and shrinks.
				liveTargets := make([]heap.Value, 90)
				for i := range liveTargets {
					liveTargets[i] = cx.NewPlainObject()
					fr1.Register(nil, liveTargets[i], heap.Number(float64(i)), heap.Undefined)
				}
				func() {
					deadTarget := cx.NewPlainObject()
					fr1.Register(nil, deadTarget, heap.Number(1), heap.Undefined)
					fr1.Register(nil, deadTarget, heap.Number(2), heap.Undefined)
					fr2.Register(nil, deadTarget, heap.Number(3), heap.Undefined)
				}()
				bulkTok := cx.NewPlainObject()
				for range 270 {
					fr1.Register(nil, cx.NewPlainObject(), heap.Undefined, bulkTok)
				}
				fr1.Unregister(nil, bulkTok)
				for range 40 {
					runtime.GC()
					if engine.FinalizationPending(cx) {
						break
					}
					time.Sleep(time.Millisecond)
				}
				if !engine.FinalizationPending(cx) {
					t.Fatal("dead target was not queued after GC")
				}
				return state{
					cx:          cx,
					frObj1:      frObj1,
					frObj2:      frObj2,
					fr1:         fr1,
					fr2:         fr2,
					liveTargets: liveTargets,
					got:         map[float64]bool{},
				}
			},
			func(s state, p poll.Poller) {
				for {
					r, id, held, ok := engine.NextDeadCell(s.cx, p)
					if !ok {
						return
					}
					s.got[held.Number()] = true
					engine.RemoveFinalizationCell(r, p, id)
				}
			},
			func(t *testing.T, s state, _ bool) {
				if err := engine.FinalizationRegistryConsistent(s.fr1); err != nil {
					t.Errorf("fr1 inconsistent: %v", err)
				}
				if err := engine.FinalizationRegistryConsistent(s.fr2); err != nil {
					t.Errorf("fr2 inconsistent: %v", err)
				}
				for {
					r, id, held, ok := engine.NextDeadCell(s.cx, nil)
					if !ok {
						break
					}
					s.got[held.Number()] = true
					engine.RemoveFinalizationCell(r, nil, id)
				}
				for _, want := range []float64{1, 2, 3} {
					if !s.got[want] {
						t.Errorf("dead cell held=%v was lost across poll interrupt", want)
					}
				}
				if engine.FinalizationPending(s.cx) {
					t.Errorf("FinalizationPending = true after draining all dead cells")
				}
				runtime.KeepAlive(s.liveTargets)
				runtime.KeepAlive(s.frObj1)
				runtime.KeepAlive(s.frObj2)
			},
		)
	})

	t.Run("RemoveDeadToken", func(t *testing.T) {
		type state struct {
			cx       *engine.ExecutionContext
			frObj    *heap.Object
			fr       *engine.FinalizationRegistry
			target   heap.Value
			deadTok  heap.Value
			liveToks []heap.Value
			w        weak.Pointer[heap.Object]
		}
		const otherTokens = 100
		const cellsOnDead = poll.Interval + 4
		runAllPollFaults(t,
			func() state {
				cx, _ := engine.NewExecutionContext(nil)
				cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
					return heap.Undefined
				})
				frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
				fr := engine.FinalizationRegistryData(heap.ObjectValue(frObj))

				target := cx.NewPlainObject()
				deadTok := cx.NewPlainObject()
				for i := range cellsOnDead {
					fr.Register(nil, target, heap.Number(float64(i)), deadTok)
				}
				liveToks := make([]heap.Value, otherTokens)
				for i := range liveToks {
					liveToks[i] = cx.NewPlainObject()
					fr.Register(nil, target, heap.Number(float64(i)), liveToks[i])
				}
				for i := 10; i < otherTokens; i++ {
					fr.Unregister(nil, liveToks[i])
				}
				return state{
					cx:       cx,
					frObj:    frObj,
					fr:       fr,
					target:   target,
					deadTok:  deadTok,
					liveToks: liveToks,
					w:        weak.Make(heap.ValueRawObject(deadTok)),
				}
			},
			func(s state, p poll.Poller) {
				engine.RemoveDeadToken(s.fr, p, s.w)
			},
			func(t *testing.T, s state, _ bool) {
				if err := engine.FinalizationRegistryConsistent(s.fr); err != nil {
					t.Errorf("inconsistent after RemoveDeadToken: %v", err)
				}
				engine.RemoveDeadToken(s.fr, nil, s.w)
				if err := engine.FinalizationRegistryConsistent(s.fr); err != nil {
					t.Errorf("inconsistent after RemoveDeadToken resume: %v", err)
				}
				cells, tokens, _, _, _ := engine.FinalizationRegistryStats(s.fr)
				if cells != cellsOnDead+10 || tokens != 10 {
					t.Errorf("after resume: cells=%d tokens=%d, want %d/10", cells, tokens, cellsOnDead+10)
				}
				runtime.KeepAlive(s.target)
				runtime.KeepAlive(s.deadTok)
				runtime.KeepAlive(s.liveToks)
				runtime.KeepAlive(s.frObj)
			},
		)
	})
}

func TestDedupCleanupTablePollFaultExhaustive(t *testing.T) {
	const keep = 9000
	const peak = keep*4 + 2
	const minShrink = 64

	type state struct {
		table      *engine.TestDedupCleanupTable[int, int]
		owner1Keys *poll.PeakMap[int, struct{}]
		owner2Keys *poll.PeakMap[int, struct{}]
		objs       []*int
	}

	runAllPollFaults(t,
		func() state {
			var table engine.TestDedupCleanupTable[int, int]
			var owner1Keys poll.PeakMap[int, struct{}]
			var owner2Keys poll.PeakMap[int, struct{}]

			objs := make([]*int, peak)
			for i := range peak {
				objs[i] = new(int)
				table.Add(i, 1, &owner1Keys, func() runtime.Cleanup {
					return runtime.AddCleanup(objs[i], func(int) {}, i)
				})
			}
			table.Add(0, 2, &owner2Keys, func() runtime.Cleanup {
				t.Fatal("shared key registered a duplicate cleanup")
				return runtime.Cleanup{}
			})
			for i := keep; i < peak-1; i++ {
				if c, stop := table.Detach(i, 1, &owner1Keys); stop {
					c.Stop()
				}
			}
			return state{
				table:      &table,
				owner1Keys: &owner1Keys,
				owner2Keys: &owner2Keys,
				objs:       objs,
			}
		},
		func(s state, p poll.Poller) {
			if c, stop := s.table.Detach(peak-1, 1, s.owner1Keys); stop {
				c.Stop()
			}
			s.table.Shrink(p, peak-1, s.owner1Keys, minShrink)
		},
		func(t *testing.T, s state, _ bool) {
			if got := s.table.OwnerCount(peak - 1); got != 0 {
				t.Errorf("OwnerCount(peak-1) = %d, want 0", got)
			}
			for i := 1; i < keep; i++ {
				if c, stop := s.table.Detach(i, 1, s.owner1Keys); stop {
					c.Stop()
				}
			}
			if _, stop := s.table.Detach(0, 1, s.owner1Keys); stop {
				t.Errorf("Detach(shared key, owner 1) stop = true, want false")
			}
			if got := s.table.OwnerCount(0); got != 1 {
				t.Errorf("OwnerCount(0) = %d, want 1", got)
			}
			if c, stop := s.table.Detach(0, 2, s.owner2Keys); !stop {
				t.Errorf("Detach(shared key, owner 2) stop = false, want true")
			} else {
				c.Stop()
			}
			if got := s.table.Len(); got != 0 {
				t.Errorf("table.Len() = %d, want 0", got)
			}
			runtime.KeepAlive(s.objs)
		},
	)
}

func TestAsyncWaitersPollFaultExhaustive(t *testing.T) {
	t.Run("ReceiveNotifications", func(t *testing.T) {
		type state struct {
			cx    *engine.ExecutionContext
			block *heap.SharedDataBlock
			buf   *heap.Object
		}
		const notified = 300
		const kept = 10
		const total = notified + kept
		runAllPollFaults(t,
			func() state {
				cx := newTestContext(t)
				notifier := newTestContext(t)
				block := heap.NewSharedDataBlock(nil, 4, -1)
				b := cx.NewSharedArrayBufferObject(nil, block)
				ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)
				nb := heap.ObjectExtState(notifier.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)
				for i := range total {
					timeout := math.Inf(1)
					if i%2 == 0 {
						timeout = 60_000
					}
					if _, ok := cx.Wait(ta, 0, 0, timeout, true); !ok {
						t.Fatal("waitAsync did not register a waiter")
					}
				}
				if n := notifier.NotifyWaiters(nb, 0, notified); n != notified {
					t.Fatalf("notified %d waiters, want %d", n, notified)
				}
				if !engine.HasPendingNotifications(cx) {
					t.Fatal("expected pending notifications after NotifyWaiters")
				}
				return state{
					cx:    cx,
					block: block,
					buf:   b,
				}
			},
			func(s state, p poll.Poller) {
				engine.ReceiveNotifications(s.cx, p)
			},
			func(t *testing.T, s state, _ bool) {
				engine.ReceiveNotifications(s.cx, nil)
				if _, err := s.cx.RunJobs(); err != nil {
					t.Fatalf("RunJobs: %v", err)
				}
				allLen, _, timedLen, _, _ := engine.AsyncWaitersStats(s.cx)
				if allLen != kept || timedLen != kept/2 {
					t.Errorf("AsyncWaitersStats after resume: all=%d timed=%d, want %d/%d", allLen, timedLen, kept, kept/2)
				}
				if engine.HasPendingNotifications(s.cx) {
					t.Errorf("HasPendingNotifications = true after resume, want false")
				}
				runtime.KeepAlive(s.block)
				runtime.KeepAlive(s.buf)
			},
		)
	})

	t.Run("PruneOrphanWaiters", func(t *testing.T) {
		type state struct {
			cx        *engine.ExecutionContext
			liveBlock *heap.SharedDataBlock
			liveBuf   *heap.Object
		}
		const deadBlocks = 128
		runAllPollFaults(t,
			func() state {
				cx := newTestContext(t)
				liveBlock := heap.NewSharedDataBlock(nil, 4, -1)
				liveBuf := cx.NewSharedArrayBufferObject(nil, liveBlock)
				liveTA := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, liveBuf, 0, 1)).(*heap.TypedArray)
				if _, ok := cx.Wait(liveTA, 0, 0, math.Inf(1), true); !ok {
					t.Fatal("waitAsync did not register live waiter")
				}
				weakBlocks := make([]weak.Pointer[heap.SharedDataBlock], deadBlocks)
				func() {
					for i := range deadBlocks {
						blk := heap.NewSharedDataBlock(nil, 4, -1)
						weakBlocks[i] = weak.Make(blk)
						buf := cx.NewSharedArrayBufferObject(nil, blk)
						ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, buf, 0, 1)).(*heap.TypedArray)
						if _, ok := cx.Wait(ta, 0, 0, math.Inf(1), true); !ok {
							t.Fatal("waitAsync did not register orphan waiter")
						}
					}
				}()
				for range 40 {
					runtime.GC()
					allDead := true
					for _, w := range weakBlocks {
						if w.Value() != nil {
							allDead = false
							break
						}
					}
					if allDead {
						break
					}
					time.Sleep(time.Millisecond)
				}
				// Allow runtime.AddCleanup callbacks to enqueue dead blocks.
				runtime.GC()
				time.Sleep(2 * time.Millisecond)
				return state{
					cx:        cx,
					liveBlock: liveBlock,
					liveBuf:   liveBuf,
				}
			},
			func(s state, p poll.Poller) {
				engine.PruneOrphanWaiters(s.cx, p)
			},
			func(t *testing.T, s state, _ bool) {
				deadline := time.Now().Add(5 * time.Second)
				for {
					runtime.GC()
					engine.PruneOrphanWaiters(s.cx, nil)
					allLen, _, _, _, _ := engine.AsyncWaitersStats(s.cx)
					if allLen == 1 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("orphan waiters not pruned after resume: allLen=%d, want 1", allLen)
					}
					time.Sleep(time.Millisecond)
				}
				runtime.KeepAlive(s.liveBlock)
				runtime.KeepAlive(s.liveBuf)
			},
		)
	})
}

func TestMappedArgumentsPollFaultExhaustive(t *testing.T) {
	const n = 400
	params := buildParamList(n, false)
	setupSrc := fmt.Sprintf(`
		function f(%s) {
			return arguments;
		}
		var args = f.apply(null, Array.from({ length: %d }, (_, i) => i));
		for (let i = 1; i < 300; i++) {
			delete args[i];
		}
		args;
	`, params, n)

	type state struct {
		cx *engine.ExecutionContext
		v  heap.Value
		o  *heap.Object
	}

	runAllContextPollFaults(t,
		func() (state, *heap.Poller) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			v := evalHelperTestScript(t, cx, "mapped_args_setup.js", setupSrc)
			poller := engine.PollerOf(cx)
			heap.PollerResetAllocDebt(poller)
			heap.PollerChargeAlloc(poller, poll.Interval-1)
			return state{
				cx: cx,
				v:  v,
				o:  heap.ValueRawObject(v),
			}, poller
		},
		func(s state) error {
			defineProp := s.cx.Get(
				s.cx.Get(heap.RealmGlobal(engine.RealmPartOf(s.cx)), heap.NamedKey(s.cx.Intern("Object"))).Object(),
				heap.NamedKey(s.cx.Intern("defineProperty")),
			).Object()
			desc := s.cx.NewPlainObject()
			s.cx.Define(desc.Object(), s.cx.Intern("value"), heap.Number(99), heap.FlagsData)
			s.cx.Define(desc.Object(), s.cx.Intern("writable"), heap.False, heap.FlagsData)
			s.cx.Call(defineProp, heap.Undefined, s.v, heap.Number(0), desc)
			return nil
		},
		func(t *testing.T, s state, _ bool) {
			if err := engine.ArgumentsMapConsistent(s.o); err != nil {
				t.Errorf("ArgumentsMapConsistent failed: %v", err)
			}
			runtime.KeepAlive(s.v)
		},
	)
}

func TestAsyncModulePollFaultExhaustive(t *testing.T) {
	t.Run("AsyncGraph", func(t *testing.T) {
		type state struct {
			cx   *engine.ExecutionContext
			mods []*engine.Module
		}
		runAllContextPollFaults(t,
			func() (state, *heap.Poller) {
				cx, _ := engine.NewExecutionContext(nil)
				builtin.Install(cx)
				dep, err := cx.ParseModule(nil, "dep.mjs", `
					const pre = 'a'.repeat(70000);
					await Promise.resolve(pre.length);
					const post = 'b'.repeat(70000);
					export const value = pre.length + post.length;
				`, nil)
				if err != nil {
					t.Fatal(err)
				}
				entry, err := cx.ParseModule(nil, "entry.mjs", `
					import { value } from "dep";
					await Promise.resolve(value);
					const tail = 'c'.repeat(70000);
					export const out = value + tail.length;
				`, nil)
				if err != nil {
					t.Fatal(err)
				}
				engine.SetModuleLoaderForTest(cx, func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
					if req.Specifier == "dep" {
						return dep, nil
					}
					return nil, fmt.Errorf("unexpected specifier %q", req.Specifier)
				})
				poller := engine.PollerOf(cx)
				heap.PollerResetAllocDebt(poller)
				return state{
					cx:   cx,
					mods: []*engine.Module{dep, entry},
				}, poller
			},
			func(s state) error {
				if _, err := s.mods[1].Evaluate(); err != nil {
					return err
				}
				for {
					ran, err := s.cx.RunJobs()
					if err != nil {
						return err
					}
					if !ran {
						return nil
					}
				}
			},
			func(t *testing.T, s state, faulted bool) {
				engine.SetModuleLoaderForTest(s.cx, nil)
				for i, m := range s.mods {
					if !faulted || engine.IsModuleEvaluated(m) {
						if diag := engine.CheckModuleEvaluatedInvariants(m); diag != "" {
							t.Errorf("module %d violated invariant: %s", i, diag)
						}
					}
				}
			},
		)
	})

	t.Run("FailedSCC", func(t *testing.T) {
		type state struct {
			cx   *engine.ExecutionContext
			mods []*engine.Module
		}
		runAllContextPollFaults(t,
			func() (state, *heap.Poller) {
				cx, _ := engine.NewExecutionContext(nil)
				builtin.Install(cx)
				cx.DeferUnhandledRejections()
				modA, err := cx.ParseModule(nil, "a.mjs", `
					import { b } from "b";
					const pre = 'a'.repeat(70000);
					await Promise.resolve(pre.length);
					export const a = b + pre.length;
				`, nil)
				if err != nil {
					t.Fatal(err)
				}
				modB, err := cx.ParseModule(nil, "b.mjs", `
					import { a } from "a";
					await Promise.resolve();
					const body = 'b'.repeat(70000);
					throw new Error("scc failure " + body.length);
					export const b = a;
				`, nil)
				if err != nil {
					t.Fatal(err)
				}
				engine.SetModuleLoaderForTest(cx, func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
					switch req.Specifier {
					case "a":
						return modA, nil
					case "b":
						return modB, nil
					default:
						return nil, fmt.Errorf("unexpected specifier %q", req.Specifier)
					}
				})
				poller := engine.PollerOf(cx)
				heap.PollerResetAllocDebt(poller)
				return state{
					cx:   cx,
					mods: []*engine.Module{modA, modB},
				}, poller
			},
			func(s state) error {
				if _, err := s.mods[0].Evaluate(); err != nil {
					return err
				}
				for {
					ran, err := s.cx.RunJobs()
					if err != nil {
						return err
					}
					if !ran {
						return nil
					}
				}
			},
			func(t *testing.T, s state, faulted bool) {
				engine.SetModuleLoaderForTest(s.cx, nil)
				for i, m := range s.mods {
					if !faulted || engine.IsModuleEvaluated(m) {
						if diag := engine.CheckModuleEvaluatedInvariants(m); diag != "" {
							t.Errorf("module %d violated invariant: %s", i, diag)
						}
					}
				}
			},
		)
	})
}
