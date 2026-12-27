// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"runtime"
	"strconv"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// runScript parses src as a script of cx and evaluates it.
func runScript(cx *engine.ExecutionContext, file, src string) (heap.Value, error) {
	s, err := cx.ParseScript(nil, file, wtf8.FromValidUTF8(nil, src))
	if err != nil {
		return heap.Undefined, err
	}
	v, _, err := s.ScriptEvaluation()
	return v, err
}

func newTestContext(t *testing.T) *engine.ExecutionContext {
	t.Helper()
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	if _, err := runScript(cx, "init", `var o, i = 0;`); err != nil {
		t.Fatalf("runScript: %v", err)
	}
	return cx
}

func TestDynamicKeysCollected(t *testing.T) {
	const (
		rounds = 20
		keys   = 5000
		max    = 4 * keys
	)
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "assign",
			src:  `for (let n = i + 5000; i < n; i++) { o = {}; o["k" + i] = i; }`,
		},
		{
			name: "JSON.parse",
			src:  `for (let n = i + 5000; i < n; i++) { o = JSON.parse('{"k' + i + '":' + i + '}'); }`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			if _, err := runScript(cx, "keep", `var kept = {}; kept["k" + 0] = 0;`); err != nil {
				t.Fatalf("runScript: %v", err)
			}
			for range rounds {
				if _, err := runScript(cx, "round", tc.src); err != nil {
					t.Fatalf("runScript: %v", err)
				}
				runtime.GC()
			}
			if got := engine.InternedCount(cx); got > max {
				t.Errorf("got %d interned strings after %d keys, want at most %d", got, rounds*keys, max)
			}
			if got := engine.ObjectTransitionCount(cx); got > max {
				t.Errorf("got %d transitions after %d keys, want at most %d", got, rounds*keys, max)
			}
			// The key of a live object stays the same key.
			v, err := runScript(cx, "check", `kept["k" + 0] === 0 && JSON.stringify(Object.assign({}, kept)) === '{"k0":0}'`)
			if err != nil {
				t.Fatalf("runScript: %v", err)
			}
			if !heap.ToBoolean(v) {
				t.Errorf("the property of a live object was not found")
			}
		})
	}
}

func TestSingleEvaluateDynamicKeysBoundedTransitions(t *testing.T) {
	cx := newTestContext(t)
	var midCount int
	gcFn := cx.NewFunction("gc", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		for range 3 {
			runtime.GC()
		}
		return heap.Undefined
	})
	sampleFn := cx.NewFunction("sample", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		midCount = engine.ObjectTransitionCount(cx)
		return heap.Undefined
	})
	cx.Define(cx.GlobalObject().Object(), cx.Intern("gc"), gcFn, heap.FlagsData)
	cx.Define(cx.GlobalObject().Object(), cx.Intern("sample"), sampleFn, heap.FlagsData)

	// All rounds run inside a single ScriptEvaluation, before exitReclaim / SpaceSweepStale runs.
	const rounds = 6
	const perRound = 1000
	if _, err := runScript(cx, "single-eval", `
		for (let r = 0; r < 6; r++) {
			for (let i = 0; i < 1000; i++) {
				o = {};
				o["single_" + r + "_" + i] = i;
			}
			gc();
		}
		// One more dynamic property addition after GC triggers inline full sweep.
		o = {};
		o["single_final"] = 0;
		sample();
	`); err != nil {
		t.Fatalf("runScript: %v", err)
	}

	if midCount > 2*perRound {
		t.Errorf("ObjectTransitionCount during single Evaluate = %d after %d dynamic keys, want <= %d",
			midCount, rounds*perRound, 2*perRound)
	}
}

func TestSlidingWindowSparsifiesElems(t *testing.T) {
	for _, tc := range []struct {
		name string
		init string
	}{
		{name: "object", init: "{}"},
		{name: "array", init: "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			v, err := runScript(cx, "window", `
				const p = `+tc.init+`;
				for (let i = 0; i < 4000; i++) {
					p[i] = i;
					if (i >= 100) delete p[i - 100];
				}
				p;
			`)
			if err != nil {
				t.Fatalf("runScript: %v", err)
			}
			obj := v.Object()
			if heap.ObjectElemCount(obj) != 0 {
				t.Errorf("ElemCount() = %d, want 0 (dense elems should have been sparsified)", heap.ObjectElemCount(obj))
			}
			if !heap.ObjectIsSparse(obj) {
				t.Errorf("ObjSparse not set after sliding-window deletions")
			}
			check, err := runScript(cx, "check", `
				let ok = Object.keys(p).length === 100;
				for (let i = 3900; i < 4000; i++) ok = ok && p[i] === i;
				ok && (Array.isArray(p) ? p.length === 4000 : true);
			`)
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if !heap.ToBoolean(check) {
				t.Errorf("live elements or length corrupted after sparsification")
			}
		})
	}
}

func TestLargeInternedKeysSwept(t *testing.T) {
	cx := newTestContext(t)
	if _, err := runScript(cx, "setup", `var big = 'a'.repeat(512 * 1024);`); err != nil {
		t.Fatalf("runScript: %v", err)
	}
	base := engine.InternedCount(cx)
	for round := range 20 {
		if _, err := runScript(cx, "round", `
			(function() {
				var o = {};
				o['k`+string(rune('a'+round))+`' + big] = 1;
			})();
		`); err != nil {
			t.Fatalf("runScript: %v", err)
		}
		runtime.GC()
	}
	if got := engine.InternedCount(cx) - base; got >= 20 {
		t.Errorf("got %d added interned entries after 20 large dead keys, want fewer than 20", got)
	}
}

func TestArrayStoreGap(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want int
	}{
		{
			src:  "var a = []; a[1023] = 1; a",
			want: 0,
		},
		{
			src:  "var a = []; a[1023] = 1; a[1022] = 2; a",
			want: 1024,
		},
		{
			src:  "var a = []; a[1024] = 1; a[1023] = 2; a",
			want: 0,
		},
		{
			src:  "var a = []; a[500] = 1; a[3] = 2; a",
			want: 4,
		},
		{
			src:  "var a = [1, 2, 3]; a[500] = 1; a",
			want: 3,
		},
		{
			src:  "var a = []; a[1024] = 1; a[500] = 2; a",
			want: 0,
		},
		{
			src:  "var a = {}; a[127] = 1; a[126] = 2; a",
			want: 0,
		},
	} {
		cx := newTestContext(t)
		v, err := runScript(cx, "gap", tc.src)
		if err != nil {
			t.Fatalf("%s: %v", tc.src, err)
		}
		if got := heap.ObjectElemCount(v.Object()); got != tc.want {
			t.Errorf("%s: ElemCount() = %d, want %d", tc.src, got, tc.want)
		}
	}
}

func TestInternalValueConversion(t *testing.T) {
	cx := newTestContext(t)
	v := heap.NewAccessor(nil, nil)
	for _, name := range []string{"ToString", "ToNumber"} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("converted an internal accessor")
				}
			}()
			if name == "ToString" {
				cx.ToString(v)
			} else {
				cx.ToNumber(v)
			}
		})
	}
}

func TestInterleavedDeleteSparsifiesBoth(t *testing.T) {
	cx := newTestContext(t)
	if _, err := runScript(cx, "interleaved", `
		var a = [], b = [];
		for (var i = 0; i < 2048; i++) {
			a.push(i);
			b.push(i);
		}
		for (var i = 0; i < 2048; i++) {
			delete a[i];
			delete b[i];
		}
	`); err != nil {
		t.Fatalf("runScript: %v", err)
	}
	for _, name := range []string{"a", "b"} {
		v, err := runScript(cx, name, name)
		if err != nil {
			t.Fatalf("runScript(%s): %v", name, err)
		}
		el := v.Object()
		if got := heap.ObjectElemCount(el); got != 0 {
			t.Errorf("%s ElemCount = %d, want 0", name, got)
		}
		if got := heap.ObjectElemRoom(el); got != 0 {
			t.Errorf("%s ElemRoom = %d, want 0", name, got)
		}
	}
}

func TestNonExtensibleDeleteReleasesDenseElems(t *testing.T) {
	for _, tc := range []struct {
		name string
		keep int
	}{
		{
			name: "empty",
			keep: 0,
		},
		{
			name: "sparse",
			keep: 10,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			v, err := runScript(cx, tc.name, `
				var a = [];
				for (var i = 0; i < 2048; i++) a.push(i);
				Object.preventExtensions(a);
				for (var i = `+strconv.Itoa(tc.keep)+`; i < 2048; i++) delete a[i];
				a;
			`)
			if err != nil {
				t.Fatalf("runScript: %v", err)
			}
			obj := v.Object()
			if got := heap.ObjectElemCount(obj); got != 0 {
				t.Errorf("ElemCount = %d, want 0", got)
			}
			if got := heap.ObjectElemRoom(obj); got != 0 {
				t.Errorf("ElemRoom = %d, want 0", got)
			}
			check, err := runScript(cx, "check", `
				!Object.isExtensible(a) &&
				(function() {
					"use strict";
					try { a[2047] = 1; return false; } catch (e) { return e instanceof TypeError; }
				})() &&
				Object.keys(a).length === `+strconv.Itoa(tc.keep)+`;
			`)
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if !heap.ToBoolean(check) {
				t.Error("non-extensible semantics or remaining elements corrupted after dense storage release")
			}
		})
	}
}
