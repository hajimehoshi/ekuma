// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"strconv"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestPropCacheMegamorphicSettles(t *testing.T) {
	r := storage.NewTestArrayRealm()
	keyX := r.Intern("x")

	objs := make([]*storage.Object, 16)
	for j := range 16 {
		keys := make([]storage.PropKey, j+1)
		vals := make([]storage.Value, j+1)
		for q := range j {
			keys[q] = storage.NamedKey(r.Intern(wtf8.String("p" + strconv.Itoa(q))))
			vals[q] = storage.Number(float64(q))
		}
		keys[j] = storage.NamedKey(keyX)
		vals[j] = storage.Number(float64(j + 1))
		objs[j] = r.NewObjectFromProperties(keys, vals)
	}

	read := func(c *storage.PropCache, o *storage.Object) storage.Value {
		if e := c.EntryPoly(o.Shape()); e != nil {
			return e.OwnValue(o)
		}
		if h, prop, ok, refill, rotate := c.LookupRead(r.Space, o); ok {
			if refill {
				val, _ := r.Space.RefillNamedSlot(o, h, prop, c, rotate)
				return val
			}
			val, _, _ := r.Space.ReadNamedSlot(o, h, prop, nil)
			return val
		}
		l := r.Lookup(o, keyX)
		val, _, displaced := r.Space.ReadNamedSlot(o, l.Holder(), l.Prop(), c)
		if displaced {
			c.RememberRead(r.Space, o, l.Holder(), l.Prop())
		}
		return val
	}

	makeMega := func() *storage.PropCache {
		var c storage.PropCache
		// Prime all 16 shapes twice so every shape is recorded in the megamorphic table.
		for range 2 {
			for _, o := range objs {
				read(&c, o)
			}
		}
		return &c
	}

	tests := []struct {
		name    string
		pattern []int
		active  []int
	}{
		{
			name:    "A_A_B",
			pattern: []int{2, 2, 3},
			active:  []int{2, 3},
		},
		{
			name:    "A_A_B_B",
			pattern: []int{2, 2, 3, 3},
			active:  []int{2, 3},
		},
		{
			name:    "A_B_A_B",
			pattern: []int{2, 3},
			active:  []int{2, 3},
		},
		{
			name:    "cycle_of_3",
			pattern: []int{1, 2, 3},
			active:  []int{1, 2, 3},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := makeMega()
			for i := range 300 {
				idx := tt.pattern[i%len(tt.pattern)]
				got := read(c, objs[idx])
				want := float64(idx + 1)
				if got.Number() != want {
					t.Errorf("read(%d) = %v, want %v", idx, got.Number(), want)
				}
			}
			for _, idx := range tt.active {
				if c.EntryPoly(objs[idx].Shape()) == nil {
					t.Errorf("shape %d not promoted into inline/poly cache after settling", idx)
				}
			}
		})
	}
}

func TestReadNamedSlotClearsUnusedFields(t *testing.T) {
	r := storage.NewTestArrayRealm()
	keyX := r.Intern("x")
	own := r.NewObjectFromProperties(
		[]storage.PropKey{storage.NamedKey(keyX)},
		[]storage.Value{storage.Number(42)},
	)
	proto := r.NewObjectFromProperties(
		[]storage.PropKey{storage.NamedKey(keyX)},
		[]storage.Value{storage.Number(7)},
	)

	var c storage.PropCache
	// Seed c.first with a CacheOwn entry augmented with holder and next via SetInstanceShape.
	c.SetOwn(proto.Shape(), 3)
	c.SetInstanceShape(proto, own.Shape())

	l := r.Lookup(own, keyX)
	val, _, _ := r.Space.ReadNamedSlot(own, l.Holder(), l.Prop(), &c)
	if val.Number() != 42 {
		t.Errorf("ReadNamedSlot = %v, want 42", val.Number())
	}
	if c.First().Holder() != nil {
		t.Errorf("CacheOwn entry retained stale holder %p", c.First().Holder())
	}
	if c.First().Ref() != nil {
		t.Errorf("CacheOwn entry retained stale ref %p", c.First().Ref())
	}
	if c.First().Next() != nil {
		t.Errorf("CacheOwn entry retained stale next %p", c.First().Next())
	}
}

func TestCacheSettersClearUnusedFields(t *testing.T) {
	r := storage.NewTestArrayRealm()
	emptyShape := r.NewObjectFromProperties(nil, nil).Shape()
	r.Space.InitMissHolder(emptyShape)
	keyX := r.Intern("x")
	keyY := r.Intern("y")
	objA := r.NewObjectFromProperties(
		[]storage.PropKey{storage.NamedKey(keyX)},
		[]storage.Value{storage.Number(1)},
	)
	objB := r.NewObjectFromProperties(
		[]storage.PropKey{storage.NamedKey(keyY)},
		[]storage.Value{storage.Number(2)},
	)
	dummyVal := storage.Number(99)

	makeDirty := func() storage.CacheEntry {
		var e storage.CacheEntry
		e.SetOwn(objA.Shape(), 7)
		e.SetInstanceShape(objA, objB.Shape())
		return e
	}

	t.Run("CacheEntrySetters", func(t *testing.T) {
		epoch := r.Space.ProtoEpoch() + 5

		e := makeDirty()
		e.SetOwn(objB.Shape(), 2)
		if e.Shape() != objB.Shape() || e.Kind() != storage.CacheOwn || e.Slot() != 2 ||
			e.Holder() != nil || e.Next() != nil || e.Ref() != nil || e.Epoch() != 0 {
			t.Errorf("SetOwn left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetInheritedOwn(objB.Shape(), 3, epoch)
		if e.Shape() != objB.Shape() || e.Kind() != storage.CacheOwn || e.Slot() != 3 || e.Epoch() != epoch ||
			e.Holder() != nil || e.Next() != nil || e.Ref() != nil {
			t.Errorf("SetInheritedOwn left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetOwnGetter(objB.Shape(), 4)
		if e.Shape() != objB.Shape() || e.Kind() != storage.CacheOwnGetter || e.Slot() != 4 ||
			e.Holder() != nil || e.Next() != nil || e.Ref() != nil || e.Epoch() != 0 {
			t.Errorf("SetOwnGetter left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetProto(objB.Shape(), &dummyVal, epoch)
		if e.Shape() != objB.Shape() || e.Kind() != storage.CacheProto || e.Ref() != &dummyVal || e.Epoch() != epoch ||
			e.Holder() != nil || e.Next() != nil || e.Slot() != 0 {
			t.Errorf("SetProto left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetGetter(objB.Shape(), objB, epoch)
		if e.Shape() != objB.Shape() || e.Kind() != storage.CacheGetter || e.Holder() != objB || e.Epoch() != epoch ||
			e.Next() != nil || e.Ref() != nil || e.Slot() != 0 {
			t.Errorf("SetGetter left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetSetter(objB.Shape(), objB, epoch)
		if e.Shape() != objB.Shape() || e.Kind() != storage.CacheSetter || e.Holder() != objB || e.Epoch() != epoch ||
			e.Next() != nil || e.Ref() != nil || e.Slot() != 0 {
			t.Errorf("SetSetter left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetAdd(objA.Shape(), objB.Shape(), epoch)
		if e.Shape() != objA.Shape() || e.Kind() != storage.CacheAdd || e.Next() != objB.Shape() || e.Epoch() != epoch ||
			e.Holder() != nil || e.Ref() != nil || e.Slot() != 0 {
			t.Errorf("SetAdd left stale fields: %+v", e)
		}
	})

	t.Run("GlobalCache", func(t *testing.T) {
		emptyShape := r.NewObjectFromProperties(nil, nil).Shape()
		g := storage.NewGlobalObject(emptyShape, 4)
		if !g.Shape().Private() {
			t.Errorf("NewGlobalObject shape is not private")
		}
		r.Add(g, keyX, storage.Number(10), storage.FlagsData)
		p, ok := g.Shape().Lookup(keyX)
		if !ok {
			t.Fatal("global property x missing")
		}
		var gc storage.GlobalCache
		gc.Remember(g, g, p)
		if gc.Holder() != g || gc.Shape() != g.Shape() || gc.Ref() == nil {
			t.Errorf("Remember did not populate GlobalCache: holder=%p shape=%p ref=%p", gc.Holder(), gc.Shape(), gc.Ref())
		}
		gc.SetGlobal(g, g.Shape())
		if gc.Holder() != g || gc.Shape() != g.Shape() || gc.Ref() != nil {
			t.Errorf("SetGlobal retained stale ref=%p", gc.Ref())
		}
	})

	t.Run("GetVWithoutCallAbsent", func(t *testing.T) {
		var c storage.PropCache
		c.SetOwn(objA.Shape(), 5)
		c.SetInstanceShape(objA, objB.Shape())
		val, ok := r.GetVWithoutCall(storage.ObjectValue(objB), keyX, &c)
		if !ok || !val.IsUndefined() {
			t.Errorf("GetVWithoutCall = (%v, %t), want (undefined, true)", val, ok)
		}
		e := c.First()
		if e.Shape() != objB.Shape() || e.Kind() != storage.CacheProto || e.Ref() == nil ||
			e.Holder() != nil || e.Next() != nil || e.Slot() != 0 {
			t.Errorf("GetVWithoutCall absent entry retained stale fields: %+v", *e)
		}
	})

	t.Run("OwnFunctionPrototypeSlot", func(t *testing.T) {
		makeCtor := func(extraKey *storage.Object) *storage.Object {
			emptyShape := r.NewObjectFromProperties(nil, nil).Shape()
			ctor := storage.NewFunctionObject(emptyShape, &storage.Function{})
			ctor.StartMaterialized(emptyShape)
			if extraKey != nil {
				r.Add(ctor, extraKey, storage.Number(1), storage.FlagsData)
			}
			r.Add(ctor, r.Key(storage.KeyPrototype), storage.ObjectValue(objA), storage.FlagsData)
			return ctor
		}
		ctor1 := makeCtor(nil)
		ctor2 := makeCtor(keyY)

		var c storage.PropCache
		c.SetOwn(objA.Shape(), 9)
		c.SetInstanceShape(objA, objB.Shape())

		if slot := r.OwnFunctionPrototypeSlot(ctor1, &c); slot == nil || slot.RawObject() != objA {
			t.Fatalf("OwnFunctionPrototypeSlot(ctor1) = %v, want objA", slot)
		}
		if e := c.First(); e.Shape() != ctor1.Shape() || e.Kind() != storage.CacheOwn ||
			e.Holder() != nil || e.Next() != nil || e.Ref() != nil {
			t.Errorf("OwnFunctionPrototypeSlot(ctor1) retained stale fields: %+v", *e)
		}
		if c.Second().Shape() != objA.Shape() {
			t.Errorf("OwnFunctionPrototypeSlot(ctor1) did not preserve previous entry in second")
		}

		if slot := r.OwnFunctionPrototypeSlot(ctor2, &c); slot == nil || slot.RawObject() != objA {
			t.Fatalf("OwnFunctionPrototypeSlot(ctor2) = %v, want objA", slot)
		}
		if c.First().Shape() != ctor2.Shape() || c.Second().Shape() != ctor1.Shape() {
			t.Errorf("OwnFunctionPrototypeSlot(ctor2) did not rotate ctor1 into second")
		}
		if e := c.First(); e.Holder() != nil || e.Next() != nil || e.Ref() != nil {
			t.Errorf("OwnFunctionPrototypeSlot(ctor2) retained stale fields: %+v", *e)
		}
	})
}
