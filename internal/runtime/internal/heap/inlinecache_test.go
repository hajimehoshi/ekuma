// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"strconv"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestPropCacheMegamorphicSettles(t *testing.T) {
	r := heap.NewTestArrayRealm()
	keyX := r.Intern("x")

	objs := make([]*heap.Object, 16)
	for j := range 16 {
		keys := make([]heap.PropKey, j+1)
		vals := make([]heap.Value, j+1)
		for q := range j {
			keys[q] = heap.NamedKey(r.Intern(wtf8.String("p" + strconv.Itoa(q))))
			vals[q] = heap.Number(float64(q))
		}
		keys[j] = heap.NamedKey(keyX)
		vals[j] = heap.Number(float64(j + 1))
		objs[j] = r.NewObjectFromProperties(keys, vals)
	}

	read := func(c *heap.PropCache, o *heap.Object) heap.Value {
		if e := c.EntryPoly(heap.ObjectShape(o)); e != nil {
			return e.OwnValue(o)
		}
		if h, prop, ok, refill, rotate := c.LookupRead(r.Space, o); ok {
			if refill {
				val, _ := heap.RealmRefillNamedSlot(r, o, h, prop, c, rotate)
				return val
			}
			val, _, _ := heap.RealmReadNamedSlot(r, o, h, prop, nil)
			return val
		}
		l := heap.RealmLookup(r, o, keyX)
		val, _, displaced := heap.RealmReadNamedSlot(r, o, l.Holder(), l.Prop(), c)
		if displaced {
			heap.RealmCacheRememberRead(r, c, o, l.Holder(), l.Prop())
		}
		return val
	}

	makeMega := func() *heap.PropCache {
		var c heap.PropCache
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
				if c.EntryPoly(heap.ObjectShape(objs[idx])) == nil {
					t.Errorf("shape %d not promoted into inline/poly cache after settling", idx)
				}
			}
		})
	}
}

func TestReadNamedSlotClearsUnusedFields(t *testing.T) {
	r := heap.NewTestArrayRealm()
	keyX := r.Intern("x")
	own := r.NewObjectFromProperties(
		[]heap.PropKey{heap.NamedKey(keyX)},
		[]heap.Value{heap.Number(42)},
	)
	proto := r.NewObjectFromProperties(
		[]heap.PropKey{heap.NamedKey(keyX)},
		[]heap.Value{heap.Number(7)},
	)

	var c heap.PropCache
	// Seed c.first with a CacheOwn entry augmented with holder and next via RealmCacheInstanceShape.
	heap.RealmCacheOwn(r, &c, heap.ObjectShape(proto), 3)
	heap.RealmCacheInstanceShape(r, &c, proto, heap.ObjectShape(own))

	l := heap.RealmLookup(r, own, keyX)
	val, _, _ := heap.RealmReadNamedSlot(r, own, l.Holder(), l.Prop(), &c)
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
	r := heap.NewTestArrayRealm()
	emptyShape := heap.ObjectShape(r.NewObjectFromProperties(nil, nil))
	heap.SpaceInitMissHolder(r.Space, emptyShape)
	keyX := r.Intern("x")
	keyY := r.Intern("y")
	objA := r.NewObjectFromProperties(
		[]heap.PropKey{heap.NamedKey(keyX)},
		[]heap.Value{heap.Number(1)},
	)
	objB := r.NewObjectFromProperties(
		[]heap.PropKey{heap.NamedKey(keyY)},
		[]heap.Value{heap.Number(2)},
	)
	dummyVal := heap.Number(99)

	makeDirty := func() heap.CacheEntry {
		var e heap.CacheEntry
		e.SetOwn(heap.ObjectShape(objA), 7)
		e.SetInstanceShape(objA, heap.ObjectShape(objB))
		return e
	}

	t.Run("CacheEntrySetters", func(t *testing.T) {
		epoch := heap.SpaceProtoEpoch(r.Space) + 5

		e := makeDirty()
		e.SetOwn(heap.ObjectShape(objB), 2)
		if e.Shape() != heap.ObjectShape(objB) || e.Kind() != heap.CacheOwn || e.Slot() != 2 ||
			e.Holder() != nil || e.Next() != nil || e.Ref() != nil || e.Epoch() != 0 {
			t.Errorf("SetOwn left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetInheritedOwn(heap.ObjectShape(objB), 3, epoch)
		if e.Shape() != heap.ObjectShape(objB) || e.Kind() != heap.CacheOwn || e.Slot() != 3 || e.Epoch() != epoch ||
			e.Holder() != nil || e.Next() != nil || e.Ref() != nil {
			t.Errorf("SetInheritedOwn left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetOwnGetter(heap.ObjectShape(objB), 4)
		if e.Shape() != heap.ObjectShape(objB) || e.Kind() != heap.CacheOwnGetter || e.Slot() != 4 ||
			e.Holder() != nil || e.Next() != nil || e.Ref() != nil || e.Epoch() != 0 {
			t.Errorf("SetOwnGetter left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetProto(heap.ObjectShape(objB), &dummyVal, epoch)
		if e.Shape() != heap.ObjectShape(objB) || e.Kind() != heap.CacheProto || e.Ref() != &dummyVal || e.Epoch() != epoch ||
			e.Holder() != nil || e.Next() != nil || e.Slot() != 0 {
			t.Errorf("SetProto left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetGetter(heap.ObjectShape(objB), objB, epoch)
		if e.Shape() != heap.ObjectShape(objB) || e.Kind() != heap.CacheGetter || e.Holder() != objB || e.Epoch() != epoch ||
			e.Next() != nil || e.Ref() != nil || e.Slot() != 0 {
			t.Errorf("SetGetter left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetSetter(heap.ObjectShape(objB), objB, epoch)
		if e.Shape() != heap.ObjectShape(objB) || e.Kind() != heap.CacheSetter || e.Holder() != objB || e.Epoch() != epoch ||
			e.Next() != nil || e.Ref() != nil || e.Slot() != 0 {
			t.Errorf("SetSetter left stale fields: %+v", e)
		}

		e = makeDirty()
		e.SetAdd(heap.ObjectShape(objA), heap.ObjectShape(objB), epoch)
		if e.Shape() != heap.ObjectShape(objA) || e.Kind() != heap.CacheAdd || e.Next() != heap.ObjectShape(objB) || e.Epoch() != epoch ||
			e.Holder() != nil || e.Ref() != nil || e.Slot() != 0 {
			t.Errorf("SetAdd left stale fields: %+v", e)
		}
	})

	t.Run("GlobalCache", func(t *testing.T) {
		emptyShape := heap.ObjectShape(r.NewObjectFromProperties(nil, nil))
		g := heap.NewGlobalObject(emptyShape, 4)
		if !heap.ObjectShape(g).Private() {
			t.Errorf("NewGlobalObject shape is not private")
		}
		heap.SpaceAdd(r.Space, g, keyX, heap.Number(10), heap.FlagsData)
		p, ok := heap.ObjectShape(g).Lookup(keyX)
		if !ok {
			t.Fatal("global property x missing")
		}
		var gc heap.GlobalCache
		heap.RealmCacheGlobalSlot(r, &gc, g, g, p)
		if gc.Holder() != g || gc.Shape() != heap.ObjectShape(g) || gc.Ref() == nil {
			t.Errorf("RealmCacheGlobalSlot did not populate GlobalCache: holder=%p shape=%p ref=%p", gc.Holder(), gc.Shape(), gc.Ref())
		}
		heap.RealmCacheGlobal(r, &gc, g, heap.ObjectShape(g))
		if gc.Holder() != g || gc.Shape() != heap.ObjectShape(g) || gc.Ref() != nil {
			t.Errorf("RealmCacheGlobal retained stale ref=%p", gc.Ref())
		}
	})

	t.Run("GetVWithoutCallAbsent", func(t *testing.T) {
		var c heap.PropCache
		heap.RealmCacheOwn(r, &c, heap.ObjectShape(objA), 5)
		heap.RealmCacheInstanceShape(r, &c, objA, heap.ObjectShape(objB))
		val, ok := heap.RealmGetVWithoutCall(r, heap.ObjectValue(objB), keyX, &c)
		if !ok || !val.IsUndefined() {
			t.Errorf("GetVWithoutCall = (%v, %t), want (undefined, true)", val, ok)
		}
		e := c.First()
		if e.Shape() != heap.ObjectShape(objB) || e.Kind() != heap.CacheProto || e.Ref() == nil ||
			e.Holder() != nil || e.Next() != nil || e.Slot() != 0 {
			t.Errorf("GetVWithoutCall absent entry retained stale fields: %+v", *e)
		}
	})

	t.Run("OwnFunctionPrototypeSlot", func(t *testing.T) {
		makeCtor := func(extraKey *heap.Object) *heap.Object {
			emptyShape := heap.ObjectShape(r.NewObjectFromProperties(nil, nil))
			ctor := heap.NewFunctionObject(emptyShape, &heap.Function{})
			heap.ObjectStartMaterialized(ctor, emptyShape)
			if extraKey != nil {
				heap.SpaceAdd(r.Space, ctor, extraKey, heap.Number(1), heap.FlagsData)
			}
			heap.SpaceAdd(r.Space, ctor, r.Key(heap.KeyPrototype), heap.ObjectValue(objA), heap.FlagsData)
			return ctor
		}
		ctor1 := makeCtor(nil)
		ctor2 := makeCtor(keyY)

		var c heap.PropCache
		heap.RealmCacheOwn(r, &c, heap.ObjectShape(objA), 9)
		heap.RealmCacheInstanceShape(r, &c, objA, heap.ObjectShape(objB))

		if slot := heap.RealmOwnFunctionPrototypeSlot(r, ctor1, &c); slot == nil || heap.ValueRawObject(*slot) != objA {
			t.Fatalf("OwnFunctionPrototypeSlot(ctor1) = %v, want objA", slot)
		}
		if e := c.First(); e.Shape() != heap.ObjectShape(ctor1) || e.Kind() != heap.CacheOwn ||
			e.Holder() != ctor1 || e.Next() != nil || e.Ref() != nil {
			t.Errorf("OwnFunctionPrototypeSlot(ctor1) retained stale fields: %+v", *e)
		}
		if c.Second().Shape() != nil || c.Second().Holder() != nil || c.Overflow() != nil {
			t.Errorf("OwnFunctionPrototypeSlot(ctor1) retained unused second/overflow entries: second=%+v overflow=%v", *c.Second(), c.Overflow())
		}

		if slot := heap.RealmOwnFunctionPrototypeSlot(r, ctor2, &c); slot == nil || heap.ValueRawObject(*slot) != objA {
			t.Fatalf("OwnFunctionPrototypeSlot(ctor2) = %v, want objA", slot)
		}
		if c.First().Shape() != heap.ObjectShape(ctor2) || c.First().Holder() != ctor2 {
			t.Errorf("OwnFunctionPrototypeSlot(ctor2) did not overwrite first: %+v", *c.First())
		}
		if c.Second().Shape() != nil || c.Second().Holder() != nil || c.Overflow() != nil {
			t.Errorf("OwnFunctionPrototypeSlot(ctor2) rotated old constructor into second/overflow: second=%+v overflow=%v", *c.Second(), c.Overflow())
		}
		if e := c.First(); e.Holder() != ctor2 || e.Next() != nil || e.Ref() != nil {
			t.Errorf("OwnFunctionPrototypeSlot(ctor2) retained stale fields: %+v", *e)
		}
	})
}

func TestRealmCacheRejectsForeignRealm(t *testing.T) {
	a, b := heap.NewTestTwoRealms()
	keyX := a.Intern("x")
	heap.SpaceInitMissHolder(a.Space, heap.RealmObjectShape(a))

	ownObj := heap.NewObject(heap.RealmObjectShape(a))
	foreignObj := heap.NewObject(heap.RealmObjectShape(b))
	foreignOld := heap.ObjectShape(foreignObj)
	heap.SpaceAdd(a.Space, foreignObj, keyX, heap.Number(1), heap.FlagsData)
	foreignNew := heap.ObjectShape(foreignObj)
	foreignProp, _ := foreignNew.Lookup(keyX)

	var pc heap.PropCache
	heap.RealmCacheOwn(a, &pc, foreignNew, 0)
	heap.RealmCacheAdd(a, &pc, foreignOld, foreignNew)
	heap.RealmCacheFieldAdd(a, &pc, foreignOld, foreignNew)
	heap.RealmCacheAbsent(a, &pc, foreignNew)
	heap.RealmCacheSetter(a, &pc, ownObj, foreignObj, foreignObj)
	heap.RealmCacheRememberRead(a, &pc, foreignObj, foreignObj, foreignProp)
	if pc.Shape() != nil || pc.Kind() != 0 {
		t.Errorf("PropCache populated with foreign-realm shape: shape=%p kind=%d", pc.Shape(), pc.Kind())
	}
	if _, _, ok, _, _ := pc.LookupRead(a.Space, foreignObj); ok {
		t.Errorf("PropCache.LookupRead matched foreign-realm object")
	}

	heap.RealmCacheOwn(a, &pc, heap.ObjectShape(ownObj), 0)
	heap.RealmCacheInstanceShape(a, &pc, foreignObj, foreignNew)
	if pc.Holder() != nil || pc.Next() != nil {
		t.Errorf("RealmCacheInstanceShape populated foreign prototype/shape: holder=%p next=%p", pc.Holder(), pc.Next())
	}

	var ioCache heap.PropCache
	emptyShape := heap.ObjectShape(a.NewObjectFromProperties(nil, nil))
	ctorWithForeignProto := heap.NewFunctionObject(emptyShape, &heap.Function{})
	heap.ObjectStartMaterialized(ctorWithForeignProto, emptyShape)
	heap.SpaceAdd(a.Space, ctorWithForeignProto, a.Key(heap.KeyPrototype), heap.ObjectValue(foreignObj), heap.FlagsData)
	if slot := heap.RealmOwnFunctionPrototypeSlot(a, ctorWithForeignProto, &ioCache); slot == nil || heap.ValueRawObject(*slot) != foreignObj {
		t.Fatalf("RealmOwnFunctionPrototypeSlot = %v, want foreignObj", slot)
	}
	if ioCache.Shape() != nil || ioCache.Holder() != nil {
		t.Errorf("RealmOwnFunctionPrototypeSlot cached constructor with foreign prototype: shape=%p holder=%p", ioCache.Shape(), ioCache.Holder())
	}

	var gc heap.GlobalCache
	heap.RealmCacheGlobal(a, &gc, foreignObj, foreignNew)
	heap.RealmCacheGlobalSlot(a, &gc, foreignObj, foreignObj, foreignProp)
	if gc.Holder() != nil || gc.Shape() != nil || gc.Ref() != nil {
		t.Errorf("GlobalCache populated with foreign-realm object: holder=%p shape=%p ref=%p", gc.Holder(), gc.Shape(), gc.Ref())
	}
}
