// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func buildParamList(n int, duplicateFirst bool) string {
	var b strings.Builder
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		if duplicateFirst && i == 1 {
			b.WriteString("p0")
			continue
		}
		fmt.Fprintf(&b, "p%d", i)
	}
	return b.String()
}

func TestMappedArgumentsNoDenseElems(t *testing.T) {
	t.Run("AllMapped", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		const n = 2000
		params := buildParamList(n, false)
		src := fmt.Sprintf(`
			function f(%s) {
				p0 = 100;
				arguments[1] = 200;
				if (arguments[0] !== 100 || p1 !== 200) {
					throw new Error("mapping broken");
				}
				if (arguments.length !== %d || arguments.callee !== f) {
					throw new Error("metadata broken");
				}
				return arguments;
			}
			const args = Array.from({ length: %d }, (_, i) => i);
			const res = f.apply(null, args);
			if (res[0] !== 100 || res[1] !== 200 || res[%d] !== %d) {
				throw new Error("values broken");
			}
			delete res[0];
			if (0 in res || res[0] !== undefined) {
				throw new Error("delete broken");
			}
			Object.freeze(res);
			if (!Object.isFrozen(res) || res[1] !== 200) {
				throw new Error("freeze broken");
			}
			res;
		`, params, n, n, n-1, n-1)
		v := evalHelperTestScript(t, cx, "mapped_all.js", src)
		o := heap.ValueRawObject(v)
		if got := heap.ObjectElemCount(o); got != 0 {
			t.Errorf("ObjectElemCount = %d, want 0", got)
		}
		if got := heap.ObjectElemRoom(o); got != 0 {
			t.Errorf("ObjectElemRoom = %d, want 0", got)
		}
	})

	t.Run("MostlyMappedWithExtra", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		const n = 2000
		params := buildParamList(n, false)
		src := fmt.Sprintf(`
			function f(%s) {
				p0 = 42;
				return arguments;
			}
			const args = Array.from({ length: %d }, (_, i) => i);
			const res = f.apply(null, args);
			if (res.length !== %d || res[0] !== 42 || res[%d] !== %d) {
				throw new Error("extra arg broken");
			}
			const keys = Object.keys(res);
			if (keys.length !== %d || keys[0] !== "0" || keys[%d] !== "%d") {
				throw new Error("key order broken");
			}
			res;
		`, params, n+1, n+1, n, n, n+1, n, n)
		v := evalHelperTestScript(t, cx, "mapped_extra.js", src)
		o := heap.ValueRawObject(v)
		if got := heap.ObjectElemCount(o); got != 0 {
			t.Errorf("ObjectElemCount = %d, want 0", got)
		}
		if got := heap.ObjectElemRoom(o); got != 0 {
			t.Errorf("ObjectElemRoom = %d, want 0", got)
		}
	})

	t.Run("DuplicateParamShadowed", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		const n = 2000
		params := buildParamList(n, true)
		src := fmt.Sprintf(`
			function f(%s) {
				p0 = 999;
				if (arguments[0] !== 0) {
					throw new Error("shadowed index 0 must stay unmapped");
				}
				if (arguments[1] !== 999) {
					throw new Error("index 1 must map to p0");
				}
				return arguments;
			}
			const args = Array.from({ length: %d }, (_, i) => i);
			f.apply(null, args);
		`, params, n)
		v := evalHelperTestScript(t, cx, "mapped_dup.js", src)
		o := heap.ValueRawObject(v)
		if got := heap.ObjectElemCount(o); got != 0 {
			t.Errorf("ObjectElemCount = %d, want 0", got)
		}
		if got := heap.ObjectElemRoom(o); got != 0 {
			t.Errorf("ObjectElemRoom = %d, want 0", got)
		}
	})

	t.Run("DeleteUnmappedTrailingElems", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		src := `
			function f(a) {
				return arguments;
			}
			const args = Array.from({ length: 2500 }, (_, i) => i);
			const res = f.apply(null, args);
			for (let i = 1; i < 2500; i++) {
				delete res[i];
			}
			if (res[0] !== 0 || 1 in res || 2499 in res) {
				throw new Error("delete trailing unmapped broken");
			}
			res;
		`
		v := evalHelperTestScript(t, cx, "mapped_delete_trailing.js", src)
		o := heap.ValueRawObject(v)
		if got := heap.ObjectElemCount(o); got != 0 {
			t.Errorf("ObjectElemCount after deleting unmapped elems = %d, want 0", got)
		}
		if got := heap.ObjectElemRoom(o); got != 0 {
			t.Errorf("ObjectElemRoom after deleting unmapped elems = %d, want 0", got)
		}
	})
}

func TestMappedArgumentsUnmapCleanup(t *testing.T) {
	t.Run("DetachMapOnDeleteAll", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		const n = 200
		params := buildParamList(n, false)
		src := fmt.Sprintf(`
			function f(%s) {
				return arguments;
			}
			const args = Array.from({ length: %d }, (_, i) => i);
			const res = f.apply(null, args);
			for (let i = 0; i < %d; i++) {
				delete res[i];
			}
			res;
		`, params, n, n)
		v := evalHelperTestScript(t, cx, "detach_delete_all.js", src)
		o := heap.ValueRawObject(v)
		if hasMap, length, capacity := engine.ArgumentsMapStats(o); hasMap || length != 0 || capacity != 0 {
			t.Errorf("ArgumentsMapStats = (%t, %d, %d), want (false, 0, 0)", hasMap, length, capacity)
		}
	})

	t.Run("DetachMapOnDefineProperty", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		src := `
			function f(a, b, c) {
				Object.defineProperty(arguments, 0, { value: 10, writable: false });
				Object.defineProperty(arguments, 1, { get() { return 20; } });
				delete arguments[2];
				if (a !== 10 || arguments[0] !== 10 || arguments[1] !== 20 || (2 in arguments)) {
					throw new Error("define/delete semantics broken");
				}
				return arguments;
			}
			f(1, 2, 3);
		`
		v := evalHelperTestScript(t, cx, "detach_define.js", src)
		o := heap.ValueRawObject(v)
		if hasMap, length, capacity := engine.ArgumentsMapStats(o); hasMap || length != 0 || capacity != 0 {
			t.Errorf("ArgumentsMapStats = (%t, %d, %d), want (false, 0, 0)", hasMap, length, capacity)
		}
	})

	t.Run("ShrinkParamsOnTailDelete", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		const n = 300
		params := buildParamList(n, false)
		src := fmt.Sprintf(`
			function f(%s) {
				for (let i = %d; i >= 1; i--) {
					delete arguments[i];
				}
				p0 = 777;
				if (arguments[0] !== 777) {
					throw new Error("remaining mapped param broken");
				}
				return arguments;
			}
			const args = Array.from({ length: %d }, (_, i) => i);
			f.apply(null, args);
		`, params, n-1, n)
		v := evalHelperTestScript(t, cx, "shrink_tail.js", src)
		o := heap.ValueRawObject(v)
		hasMap, length, capacity := engine.ArgumentsMapStats(o)
		if !hasMap || length != 1 || capacity > 64 {
			t.Errorf("ArgumentsMapStats = (%t, %d, %d), want (true, 1, <=64)", hasMap, length, capacity)
		}
	})

	t.Run("SparsifyDenseElemsOnMappedDelete", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		const n = 2000
		const total = 2200
		params := buildParamList(n, false)
		src := fmt.Sprintf(`
			function f(%s) {
				return arguments;
			}
			const args = Array.from({ length: %d }, (_, i) => i);
			const res = f.apply(null, args);
			for (let i = %d; i < %d; i++) {
				delete res[i];
			}
			for (let i = 0; i < %d; i++) {
				delete res[i];
			}
			if (res.length !== %d || res[2070] !== 2070 || res[2199] !== 2199 || (0 in res) || (2000 in res)) {
				throw new Error("remaining unmapped elements broken");
			}
			res;
		`, params, total, n, n+70, n, total)
		v := evalHelperTestScript(t, cx, "sparsify_mapped_delete.js", src)
		o := heap.ValueRawObject(v)
		if hasMap, length, capacity := engine.ArgumentsMapStats(o); hasMap || length != 0 || capacity != 0 {
			t.Errorf("ArgumentsMapStats = (%t, %d, %d), want (false, 0, 0)", hasMap, length, capacity)
		}
		if got := heap.ObjectElemCount(o); got != 0 {
			t.Errorf("ObjectElemCount = %d, want 0", got)
		}
		if got := heap.ObjectElemRoom(o); got != 0 {
			t.Errorf("ObjectElemRoom = %d, want 0", got)
		}
	})

	t.Run("ReleaseParamsOnLeadingDelete", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		const n = 400
		params := buildParamList(n, false)
		src := fmt.Sprintf(`
			var setLast, getLast;
			function f(%s) {
				setLast = function(v) { p%d = v; };
				getLast = function() { return p%d; };
				return arguments;
			}
			const args = Array.from({ length: %d }, (_, i) => i);
			f.apply(null, args);
		`, params, n-1, n-1, n)
		v := evalHelperTestScript(t, cx, "leading_delete_setup.js", src)
		o := heap.ValueRawObject(v)
		cx.Define(heap.RealmGlobal(engine.RealmPartOf(cx)), cx.Intern("targetArgs"), v, heap.FlagsData)

		backing := engine.ArgumentsMapParamsBacking(o)
		if backing.Value() == nil {
			t.Fatal("expected non-nil params backing array before leading deletes")
		}

		// Delete 0..n-2 while leaving n-1 mapped.
		evalHelperTestScript(t, cx, "leading_delete.js", fmt.Sprintf(`
			for (let i = 0; i < %d; i++) {
				delete targetArgs[i];
			}
			setLast(12345);
			if (targetArgs[%d] !== 12345) {
				throw new Error("remaining trailing mapped param broken after leading deletes");
			}
			targetArgs[%d] = 54321;
			if (getLast() !== 54321) {
				throw new Error("write to remaining trailing mapped param broken");
			}
		`, n-1, n-1, n-1))

		hasMap, length, capacity := engine.ArgumentsMapStats(o)
		if !hasMap || length != 0 || capacity != 0 {
			t.Errorf("ArgumentsMapStats after leading deletes = (%t, %d, %d), want (true, 0, 0)", hasMap, length, capacity)
		}
		remaining, sparseLen, sparsePeak := engine.ArgumentsMapSparseStats(o)
		if remaining != 1 || sparseLen != 1 || sparsePeak >= 64 {
			t.Errorf("ArgumentsMapSparseStats = (%d, %d, %d), want (1, 1, <64)", remaining, sparseLen, sparsePeak)
		}
		if err := engine.ArgumentsMapConsistent(o); err != nil {
			t.Errorf("ArgumentsMapConsistent after leading deletes: %v", err)
		}

		for range 20 {
			runtime.GC()
			if backing.Value() == nil {
				break
			}
		}
		if backing.Value() != nil {
			t.Error("oversized argumentsMap.params backing slice was not released after deleting 0..N-2")
		}

		// Deleting the last remaining mapped parameter detaches argumentsMap.
		evalHelperTestScript(t, cx, "leading_delete_last.js", fmt.Sprintf(`delete targetArgs[%d];`, n-1))
		if hasMap, length, capacity := engine.ArgumentsMapStats(o); hasMap || length != 0 || capacity != 0 {
			t.Errorf("ArgumentsMapStats after final delete = (%t, %d, %d), want (false, 0, 0)", hasMap, length, capacity)
		}
		runtime.KeepAlive(o)
	})
}

func TestDefineMappedArgumentPollInterrupt(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	// Create 400 mapped parameters and delete 1..299 so remaining is 101 (> 400/4).
	// Unmapping index 0 via Object.defineProperty drops remaining to 100 (<= 400/4) and
	// triggers sparsifyArgumentsMap, which polls before allocating the sparse map.
	const n = 400
	params := buildParamList(n, false)
	v := evalHelperTestScript(t, cx, "define_interrupt_setup.js", fmt.Sprintf(`
		var setFirst, setLast;
		function f(%s) {
			setFirst = function(x) { p0 = x; };
			setLast = function(x) { p%d = x; };
			return arguments;
		}
		var args = f.apply(null, Array.from({ length: %d }, (_, i) => i));
		for (let i = 1; i < 300; i++) {
			delete args[i];
		}
		args;
	`, params, n-1, n))
	o := heap.ValueRawObject(v)

	defineProp := cx.Get(
		cx.Get(heap.RealmGlobal(engine.RealmPartOf(cx)), heap.NamedKey(cx.Intern("Object"))).Object(),
		heap.NamedKey(cx.Intern("defineProperty")),
	).Object()
	desc := cx.NewPlainObject()
	cx.Define(desc.Object(), cx.Intern("value"), heap.Number(99), heap.FlagsData)
	cx.Define(desc.Object(), cx.Intern("writable"), heap.False, heap.FlagsData)
	engine.EnsureStackForTest(cx, 1)

	poller := engine.PollerOf(cx)
	cause := errors.New("test defineMappedArgument poll interrupt")
	heap.PollerResetAllocDebt(poller)
	// Leave room for defineOrdinaryOwnProperty's Shape allocation charge so the poll triggers
	// in sparsifyArgumentsMap after parameter 0 is unmapped.
	heap.PollerChargeAlloc(poller, poll.Interval-512)
	heap.PollerStartPollWatchdog(poller, 1, nil)
	heap.PollerSetInterruptCause(poller, &cause)

	var interrupted bool
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(*heap.InterruptSignal); ok {
					interrupted = true
					return
				}
				panic(r)
			}
		}()
		cx.Call(defineProp, heap.Undefined, v, heap.Number(0), desc)
	}()

	heap.PollerStopPollWatchdog(poller)
	heap.PollerSetInterrupted(poller, false)
	heap.PollerSetInterruptCause(poller, nil)
	heap.PollerClearRaised(poller)
	heap.PollerResetAllocDebt(poller)

	if !interrupted {
		t.Fatal("expected Object.defineProperty on mapped argument to poll and interrupt")
	}
	if err := engine.ArgumentsMapConsistent(o); err != nil {
		t.Errorf("ArgumentsMapConsistent after poll interrupt: %v", err)
	}

	// Parameter 0 was unmapped before sparsify polled, parameter n-1 stays mapped, and
	// deleting all remaining mapped parameters must cleanly detach argumentsMap.
	evalHelperTestScript(t, cx, "define_interrupt_verify.js", fmt.Sprintf(`
		setFirst(777);
		if (args[0] !== 99) {
			throw new Error("unmapped parameter 0 unexpectedly stayed mapped");
		}
		setLast(888);
		if (args[%d] !== 888) {
			throw new Error("remaining mapped parameter broken after poll interrupt");
		}
		for (let i = 300; i < %d; i++) {
			delete args[i];
		}
	`, n-1, n))
	if hasMap, length, capacity := engine.ArgumentsMapStats(o); hasMap || length != 0 || capacity != 0 {
		t.Errorf("ArgumentsMapStats after unmapping all params = (%t, %d, %d), want (false, 0, 0)", hasMap, length, capacity)
	}
}

func TestMappedArgumentsShadowedDuplicatesSparseAndEmpty(t *testing.T) {
	t.Run("HeavilyShadowedUsesSparseDirectly", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		const n = 200
		var b strings.Builder
		for i := range n {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString("a")
		}
		src := fmt.Sprintf(`
			function f(%s) {
				a = 999;
				if (arguments[0] !== 0 || arguments[%d] !== 999) {
					throw new Error("duplicate param mapping broken");
				}
				return arguments;
			}
			const args = Array.from({ length: %d }, (_, i) => i);
			f.apply(null, args);
		`, b.String(), n-1, n)
		v := evalHelperTestScript(t, cx, "shadowed_sparse.js", src)
		o := heap.ValueRawObject(v)
		if hasMap, length, capacity := engine.ArgumentsMapStats(o); !hasMap || length != 0 || capacity != 0 {
			t.Errorf("ArgumentsMapStats = (%t, %d, %d), want (true, 0, 0) for direct sparse map", hasMap, length, capacity)
		}
		if remaining, sparseLen, _ := engine.ArgumentsMapSparseStats(o); remaining != 1 || sparseLen != 1 {
			t.Errorf("ArgumentsMapSparseStats = (%d, %d), want (1, 1)", remaining, sparseLen)
		}
		if err := engine.ArgumentsMapConsistent(o); err != nil {
			t.Errorf("ArgumentsMapConsistent: %v", err)
		}
	})

	t.Run("AllPassedArgsShadowedSkipsArgumentsMap", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		const n = 100
		var b strings.Builder
		for i := range n {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString("a")
		}
		src := fmt.Sprintf(`
			function f(%s) {
				a = 777;
				if (arguments.length !== 50 || arguments[0] !== 0 || arguments[49] !== 49) {
					throw new Error("shadowed arguments values broken");
				}
				return arguments;
			}
			const args = Array.from({ length: 50 }, (_, i) => i);
			f.apply(null, args);
		`, b.String())
		v := evalHelperTestScript(t, cx, "shadowed_none.js", src)
		o := heap.ValueRawObject(v)
		if hasMap, length, capacity := engine.ArgumentsMapStats(o); hasMap || length != 0 || capacity != 0 {
			t.Errorf("ArgumentsMapStats = (%t, %d, %d), want (false, 0, 0)", hasMap, length, capacity)
		}
	})
}

func TestLazyArgumentsAfterClosureCapture(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	src := `
		function regular(a, b, c) {
			let local1 = 10;
			let local2 = 20;
			const getA = () => a;
			const getLocals = () => local1 + local2;
			const args = eval("arguments");
			args[0] = 100;
			b = 200;
			local1 = 30;
			if (getA() !== 100 || args[1] !== 200 || args[2] !== 3 || args[3] !== 4 || getLocals() !== 50) {
				throw new Error("regular lazy arguments merge broken");
			}
		}
		regular(1, 2, 3, 4);

		function* gen(a, b, c) {
			let local1 = 10;
			let local2 = 20;
			const getA = () => a;
			const getLocals = () => local1 + local2;
			const args = eval("arguments");
			yield args[0] + getLocals();
			args[0] = 500;
			b = 600;
			local2 = 40;
			return getA() + args[1] + args[2] + args[3] + getLocals();
		}
		const g = gen(1, 2, 3, 4);
		if (g.next().value !== 31) throw new Error("generator yield mismatch");
		const end = g.next();
		if (!end.done || end.value !== 500 + 600 + 3 + 4 + 50) {
			throw new Error("generator lazy arguments merge broken: " + end.value);
		}
	`
	evalHelperTestScript(t, cx, "lazy_args_merge.js", src)
}
