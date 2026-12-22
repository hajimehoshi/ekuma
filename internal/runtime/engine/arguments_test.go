// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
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
}
