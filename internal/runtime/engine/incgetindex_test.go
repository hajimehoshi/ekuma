// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"math"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// hasUnrollableIncGetIndex reports whether code contains three consecutive OpIncGetIndexAdd
// instructions on the same array and accumulator, whether any register aliases, and whether
// FlagUnrollIncGetIndex is set.
func hasUnrollableIncGetIndex(code []bytecode.Instr) (found, aliased, unrollFlag bool) {
	for pc := 0; pc+2 < len(code); pc++ {
		i0, i1, i2 := code[pc], code[pc+1], code[pc+2]
		if i0.Op == bytecode.OpIncGetIndexAdd && i1.Op == bytecode.OpIncGetIndexAdd && i2.Op == bytecode.OpIncGetIndexAdd &&
			i1.A == i0.A && i1.B == i0.B && i2.A == i0.A && i2.B == i0.B {
			found = true
			if i0.A == i0.B || i0.C == i1.C || i0.C == i2.C || i1.C == i2.C {
				aliased = true
			}
			if i0.Flags&bytecode.FlagUnrollIncGetIndex != 0 {
				unrollFlag = true
			}
		}
	}
	return found, aliased, unrollFlag
}

func TestIncGetIndexUnrollAliasing(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "incgetindex_aliasing", `
		function fReturn(a, i0, i1, i2, s) {
			a = a[++i0];
			return s + a + a[++i1] + a[++i2];
		}
		function fWithState(a, i0, i1, i2, s) {
			a = a[++i0];
			const r = s + a + a[++i1] + a[++i2];
			return [r, a, i0, i1, i2];
		}
		function gReturn(a, i0, i2, s) {
			a = a[++i0];
			return s + a + a[++a] + a[++i2];
		}
		function gWithState(a, i0, i2, s) {
			a = a[++i0];
			const r = s + a + a[++a] + a[++i2];
			return [r, a, i0, i2];
		}
		function control(a, i0, i1, i2, s) {
			s += a[++i0];
			s += a[++i1];
			s += a[++i2];
			return [s, i0, i1, i2];
		}

		const arr = [];
		for (let k = 0; k < 256; k++) {
			arr.push(k + 0.5);
		}
		const arrIntAt1 = [];
		for (let k = 0; k < 256; k++) {
			arrIntAt1.push(k === 1 ? 1 : k + 0.5);
		}

		({
			fReturn,
			fWithState,
			gReturn,
			gWithState,
			control,
			arr,
			arrIntAt1,
			rFRet: fReturn(arr, 0, 1, 2, 10),
			rFState: fWithState(arr, 0, 1, 2, 10),
			rGRet: gReturn(arrIntAt1, 0, 2, 10),
			rGState: gWithState(arrIntAt1, 0, 2, 10),
			rCtrl: control(arr, 0, 1, 2, 10),
		});
	`)
	if err != nil {
		t.Fatal(err)
	}

	res := v.Object()
	get := func(name string) heap.Value {
		return cx.Get(res, heap.NamedKey(cx.Intern(wtf8.String(name))))
	}

	// Verify both arrays use PackedNums storage so the unrolled fast path is eligible.
	for _, name := range []string{"arr", "arrIntAt1"} {
		if !heap.ObjectRaw(get(name).Object()).IsPackedNums() {
			t.Fatalf("%s: expected PackedNums storage", name)
		}
	}

	// Verify control compiles to the 3x OpIncGetIndexAdd sequence targeted by the unrolled fast path.
	fn := heap.ObjectFn(get("control").Object())
	if fn == nil || fn.Code() == nil {
		t.Fatal("control: missing compiled bytecode")
	}
	found, aliased, unrollFlag := hasUnrollableIncGetIndex(fn.Code().Code())
	if !found || aliased || !unrollFlag {
		t.Fatalf("control: unroll = (found=%t, aliased=%t, unroll=%t), want (true, false, true)", found, aliased, unrollFlag)
	}

	checkNaN := func(name string, val heap.Value) {
		t.Helper()
		if !val.IsNumber() || !math.IsNaN(val.Number()) {
			t.Errorf("%s = %v, want NaN", name, val)
		}
	}
	checkNum := func(name string, val heap.Value, want float64) {
		t.Helper()
		if !val.IsNumber() || val.Number() != want {
			t.Errorf("%s = %v, want %v", name, val, want)
		}
	}
	elem := func(arr heap.Value, idx uint32) heap.Value {
		e, ok := heap.ObjectElementAt(arr.Object(), idx)
		if !ok {
			t.Fatalf("missing element %d", idx)
		}
		return e
	}

	checkNaN("fReturn", get("rFRet"))
	fState := get("rFState")
	checkNaN("fWithState[0]", elem(fState, 0))
	checkNum("fWithState[1] (a)", elem(fState, 1), 1.5)
	checkNum("fWithState[2] (i0)", elem(fState, 2), 1)
	checkNum("fWithState[3] (i1)", elem(fState, 3), 2)
	checkNum("fWithState[4] (i2)", elem(fState, 4), 3)

	checkNaN("gReturn", get("rGRet"))
	gState := get("rGState")
	checkNaN("gWithState[0]", elem(gState, 0))
	checkNum("gWithState[1] (a)", elem(gState, 1), 2)
	checkNum("gWithState[2] (i0)", elem(gState, 2), 1)
	checkNum("gWithState[3] (i2)", elem(gState, 3), 3)

	ctrl := get("rCtrl")
	checkNum("control[0]", elem(ctrl, 0), 17.5)
	checkNum("control[1] (i0)", elem(ctrl, 1), 1)
	checkNum("control[2] (i1)", elem(ctrl, 2), 2)
	checkNum("control[3] (i2)", elem(ctrl, 3), 3)
}
