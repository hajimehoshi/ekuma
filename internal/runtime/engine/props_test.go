// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/runtime/quiet"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestPrimitiveElements(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	o := heap.ValueMaterializeString(cx.NewString("abc"))
	if _, ok := heap.Element(o, 0); ok {
		t.Error("Element reported a stored element for a primitive")
	}
	if o.SetElement(0, heap.True) {
		t.Error("SetElement reported a stored element for a primitive")
	}
}

func TestCachedReadThroughLazyPrototype(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	key := cx.Intern("value")
	var receiver *heap.Object
	proto := cx.NewLazyObject(nil, func(cx *engine.ExecutionContext, proto *heap.Object) {
		cx.Define(receiver, key, heap.Number(2), heap.FlagsData)
		cx.Define(proto, key, heap.Number(1), heap.FlagsData)
	})
	receiver = cx.NewObject(proto)

	var cache engine.PropertyCache
	for _, want := range []float64{1, 2} {
		got := cx.GetVCached(heap.ObjectValue(receiver), heap.NamedKey(key), &cache)
		if !got.IsNumber() || got.Number() != want {
			t.Errorf("read returned %v, want %v", got, want)
		}
	}
}

// Each operation gets a fresh object so an earlier lookup cannot initialize it.
func TestLazyPropertyOperations(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script string
	}{
		{
			name:   "indexed getter",
			script: `const child = Object.create(subject); child[1] === child;`,
		},
		{
			name:   "own descriptor",
			script: `Object.getOwnPropertyDescriptor(subject, "0")?.value;`,
		},
		{
			name:   "inherited query key",
			script: `["installed", "ByInit"].join("") in subject;`,
		},
		{
			name:   "inherited read-only index",
			script: `Reflect.set(Object.create(subject), 0, false);`,
		},
		{
			name:   "redefine index",
			script: `Reflect.defineProperty(subject, 1, {value: 2});`,
		},
		{
			name:   "delete index",
			script: `delete subject[0]; Reflect.ownKeys(subject).includes("0");`,
		},
		{
			name: "array species constructor",
			script: `
				const proto = Object.getPrototypeOf(subject);
				proto.constructor = Array;
				delete Array.prototype.constructor;
				Object.setPrototypeOf(Array.prototype, subject);
				[].slice();
				Object.hasOwn(proto, "installedByInit");
			`,
		},
		{
			name: "array iterator",
			script: `
				const proto = Object.getPrototypeOf(subject);
				proto[Symbol.iterator] = Array.prototype.values;
				delete Array.prototype[Symbol.iterator];
				Object.setPrototypeOf(Array.prototype, subject);
				for (const value of []) {}
				Object.hasOwn(proto, "installedByInit");
			`,
		},
		{
			name:   "enumerate",
			script: `Reflect.ownKeys(subject).join();`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runLazyPropertyOperation(t, tc.script, true)
			want := runLazyPropertyOperation(t, tc.script, false)
			if got != want {
				t.Errorf("lazy object returned %q, eagerly initialized object returned %q", got, want)
			}
		})
	}
}

func runLazyPropertyOperation(t *testing.T, script string, lazy bool) string {
	t.Helper()
	cx := newTestContext(t)
	proto := cx.NewObject(nil)
	init := func(cx *engine.ExecutionContext, o *heap.Object) {
		var data heap.PropDesc
		data.SetValue(heap.True)
		data.SetConfigurable(true)
		cx.DefinePropertyOrThrow(o, heap.IndexKey(0), data)
		var accessor heap.PropDesc
		accessor.SetGetter(cx.NewFunction("get 1", func(_ *engine.ExecutionContext, this heap.Value, _ []heap.Value) heap.Value {
			return this
		}).Object())
		cx.DefinePropertyOrThrow(o, heap.IndexKey(1), accessor)
		cx.Define(proto, cx.Intern("installedByInit"), heap.True, heap.FlagsData)
	}
	var subject *heap.Object
	if lazy {
		subject = cx.NewLazyObject(proto, init)
	} else {
		subject = cx.NewObject(proto)
		init(cx, subject)
	}
	cx.Define(cx.GlobalObject().Object(), cx.Intern("subject"), heap.ObjectValue(subject), heap.FlagsData)
	v, err := runScript(cx, "lookup", script)
	if err != nil {
		t.Fatalf("lazy=%t: %v", lazy, err)
	}
	return string(cx.ToString(v))
}

func TestGlobalReadThroughLazyPrototype(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	declare, err := cx.ParseScript(nil, "declare", "let fromLazy = 2;")
	if err != nil {
		t.Fatal(err)
	}
	global := cx.GlobalObject().Object()
	proto := cx.NewLazyObject(cx.ProtoOf(global), func(cx *engine.ExecutionContext, o *heap.Object) {
		cx.Define(o, cx.Intern("fromLazy"), heap.Number(1), heap.FlagsData)
		declare.CallScript()
	})
	cx.SetPrototypeOf(global, proto)
	v, err := runScript(cx, "read", "fromLazy")
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsNumber() || v.Number() != 2 {
		t.Errorf("global read returned %v, want 2", v)
	}
}

func TestPlainOwnPropertyQueryDefersLazyInitialization(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	o := cx.NewLazyObject(nil, func(*engine.ExecutionContext, *heap.Object) {
		t.Error("side-effect-free query ran the initializer")
	})
	if _, ok := cx.Quiet().HasOwnPropertyPlain(o, heap.Number(0)); ok {
		t.Error("side-effect-free query accepted an uninitialized object")
	}
}

func TestCachedStringReadAcrossRealms(t *testing.T) {
	a, _ := engine.NewExecutionContext(nil)
	key := a.Intern("value")
	a.Define(a.Intrinsic(heap.IntrinsicStringPrototype), key, heap.Number(1), heap.FlagsData)
	b := a.CreateRealm(func(cx *engine.ExecutionContext) {
		cx.Define(cx.Intrinsic(heap.IntrinsicStringPrototype), key, heap.Number(2), heap.FlagsData)
	})

	str := a.NewString("text")
	var cache engine.PropertyCache
	if got := a.GetVCached(str, heap.NamedKey(key), &cache); !got.IsNumber() || got.Number() != 1 {
		t.Errorf("read in first realm returned %v, want 1", got)
	}
	if got := b.GetVCached(str, heap.NamedKey(key), &cache); !got.IsNumber() || got.Number() != 2 {
		t.Errorf("read in second realm returned %v, want 2", got)
	}
}

func TestGetPrototypeFromConstructorMissingIntrinsic(t *testing.T) {
	cx := newTestContext(t)
	var target heap.Value
	cx.CreateRealm(func(cx *engine.ExecutionContext) {
		var err error
		target, err = runScript(cx, "target", `function Target() {} Target.prototype = null; Target;`)
		if err != nil {
			t.Fatal(err)
		}
	})

	// Only the initial realm has the Date built-in.
	defer func() {
		if recover() == nil {
			t.Error("expected a panic for the missing Date prototype in the target's realm")
		}
	}()
	cx.GetPrototypeFromConstructor(target.Object(), heap.IntrinsicDatePrototype)
}

func TestReadNamedSlotDoesNotDisplaceCacheOnUncachedPaths(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	key := cx.Intern("x")

	proto := cx.NewObject(nil)
	var acc heap.PropDesc
	acc.SetSetter(cx.NewFunction("set x", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		return heap.Undefined
	}).Object())
	cx.DefinePropertyOrThrow(proto, heap.NamedKey(key), acc)

	// Seed c with two distinct own-property shapes.
	a := cx.NewObject(nil)
	cx.Define(a, key, heap.Number(1), heap.FlagsData)
	b := cx.NewObject(proto)
	cx.Define(b, cx.Intern("other"), heap.Number(0), heap.FlagsData)
	cx.Define(b, key, heap.Number(2), heap.FlagsData)

	// Inherited setter-only accessor object (uncached by ReadNamedSlot).
	cObj := cx.NewObject(proto)
	cx.Define(cObj, cx.Intern("third"), heap.Number(0), heap.FlagsData)

	var c heap.PropCache
	pa, _ := heap.ObjectShape(a).Lookup(key)
	pb, _ := heap.ObjectShape(b).Lookup(key)
	pc, _ := heap.ObjectShape(proto).Lookup(key)

	epoch := heap.SpaceProtoEpoch(engine.RealmPartOf(cx).Space)
	heap.RealmReadNamedSlot(engine.RealmPartOf(cx), a, a, pa, &c)
	heap.RealmReadNamedSlot(engine.RealmPartOf(cx), b, b, pb, &c)
	if c.EntryAt(heap.ObjectShape(b), epoch) == nil || c.EntryAt(heap.ObjectShape(a), epoch) == nil {
		t.Fatalf("unexpected initial cache state: a=%v b=%v", c.EntryAt(heap.ObjectShape(a), epoch), c.EntryAt(heap.ObjectShape(b), epoch))
	}

	val, getter, displaced := heap.RealmReadNamedSlot(engine.RealmPartOf(cx), cObj, proto, pc, &c)
	if !val.IsUndefined() || getter != nil || displaced {
		t.Errorf("ReadNamedSlot on inherited setter-only accessor = (%v, %v, %v), want (undefined, nil, false)", val, getter, displaced)
	}
	if c.EntryAt(heap.ObjectShape(b), epoch) == nil || c.EntryAt(heap.ObjectShape(a), epoch) == nil || c.EntryPolyAt(heap.ObjectShape(cObj), epoch) != nil {
		t.Errorf("uncached ReadNamedSlot corrupted cache: a=%v b=%v c=%v", c.EntryAt(heap.ObjectShape(a), epoch), c.EntryAt(heap.ObjectShape(b), epoch), c.EntryPolyAt(heap.ObjectShape(cObj), epoch))
	}
}

func TestStringIteratorClearsStringOnExhaustion(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	it := quiet.NewStringIterator("a")
	if v, ok := quiet.StringIteratorStep(cx.Quiet(), nil, it); !ok || v.String() != "a" {
		t.Fatalf("first step = (%q, %v), want (\"a\", true)", v.String(), ok)
	}
	if it.Str() != "" {
		t.Errorf("exhausted StringIterator retained Str = %q", it.Str())
	}
	if _, ok := quiet.StringIteratorStep(cx.Quiet(), nil, it); ok {
		t.Errorf("second step unexpectedly succeeded")
	}
}

func TestObjectTagStringDoesNotCacheLongTags(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	long := wtf8.String(make([]byte, 128))
	v1 := cx.ObjectTagString(long)
	v2 := cx.ObjectTagString(long)
	if heap.ValueMaterializeString(v1) == heap.ValueMaterializeString(v2) {
		t.Errorf("long Symbol.toStringTag was cached permanently in ObjectTagStrings")
	}
	short := wtf8.String("CustomTag")
	s1 := cx.ObjectTagString(short)
	s2 := cx.ObjectTagString(short)
	if heap.ValueMaterializeString(s1) != heap.ValueMaterializeString(s2) {
		t.Errorf("short Symbol.toStringTag was not cached")
	}
}

func TestForInLazyPrototypeMutation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		reparent bool
		want     string
	}{
		{
			name:     "DetachToNil",
			reparent: false,
			want:     "own",
		},
		{
			name:     "ReparentToOther",
			reparent: true,
			want:     "own,fromP3",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			var p1, p3 *heap.Object
			if tc.reparent {
				p3 = cx.NewObject(nil)
				cx.Define(p3, cx.Intern("fromP3"), heap.Number(3), heap.FlagsData)
			}
			p2 := cx.NewLazyObject(nil, func(cx *engine.ExecutionContext, o *heap.Object) {
				cx.SetPrototypeOf(p1, p3)
				cx.Define(o, cx.Intern("fromP2"), heap.Number(2), heap.FlagsData)
			})
			p1 = cx.NewObject(p2)
			obj := cx.NewObject(p1)
			cx.Define(obj, cx.Intern("own"), heap.Number(1), heap.FlagsData)
			cx.Define(cx.GlobalObject().Object(), cx.Intern("obj"), heap.ObjectValue(obj), heap.FlagsData)

			v, err := runScript(cx, "forin", `
				const keys = [];
				for (const k in obj) {
					keys.push(k);
				}
				keys.join(",");
			`)
			if err != nil {
				t.Fatalf("runScript: %v", err)
			}
			if got := string(v.String()); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestKeyStringSymbolLimitAndPoll(t *testing.T) {
	t.Run("EnforcesStringLengthLimit", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		desc := wtf8.String(strings.Repeat("a", 12))
		sym := cx.NewSymbol(desc, true)

		prev := limits.SetStringLength(16)
		defer limits.SetStringLength(prev)

		// "Symbol(" (7) + 12 + ")" (1) = 20 > 16 must throw RangeError.
		var threw bool
		func() {
			defer func() {
				if r := recover(); r != nil {
					threw = true
				}
			}()
			_ = cx.KeyString(heap.NamedKey(sym))
		}()
		if !threw {
			t.Error("KeyString did not throw when Symbol(desc) exceeded limits.StringLength()")
		}
	})

	t.Run("PollsOnLargeDescription", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		desc := wtf8.String(strings.Repeat("a", poll.Interval*2))
		sym := cx.NewSymbol(desc, true)
		stop := errors.New("stop")

		cx.Interrupt(stop)
		var interrupted bool
		func() {
			defer func() {
				if r := recover(); r != nil {
					interrupted = true
				}
			}()
			_ = cx.KeyString(heap.NamedKey(sym))
		}()
		if !interrupted {
			t.Error("KeyString did not stop on interrupted context for large symbol description")
		}
	})
}

func TestCreateDataPropertyChecksConstraintsBeforeOverflow(t *testing.T) {
	prev := heap.SetMaxValueSliceLen(4)
	defer heap.SetMaxValueSliceLen(prev)

	newDenseAtLimit := func(cx *engine.ExecutionContext) *heap.Object {
		arr := cx.NewArray(nil)
		for i := range uint32(4) {
			if !cx.CreateDataProperty(arr, heap.IndexKey(i), heap.Number(float64(i))) {
				t.Fatalf("CreateDataProperty(%d) = false, want true", i)
			}
		}
		return arr
	}

	t.Run("NonExtensibleArray", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		arr := newDenseAtLimit(cx)
		if !cx.PreventExtensions(arr) {
			t.Fatal("PreventExtensions = false, want true")
		}
		if cx.CreateDataProperty(arr, heap.IndexKey(4), heap.Number(4)) {
			t.Error("CreateDataProperty on non-extensible array at dense limit = true, want false")
		}
	})

	t.Run("FrozenLengthArray", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		arr := newDenseAtLimit(cx)
		var desc heap.PropDesc
		desc.SetWritable(false)
		if !cx.DefineOwnProperty(arr, heap.NamedKey(cx.Key(heap.KeyLength)), desc) {
			t.Fatal("DefineOwnProperty(length, writable:false) = false, want true")
		}
		if cx.CreateDataProperty(arr, heap.IndexKey(4), heap.Number(4)) {
			t.Error("CreateDataProperty on frozen-length array at dense limit = true, want false")
		}
	})
}
