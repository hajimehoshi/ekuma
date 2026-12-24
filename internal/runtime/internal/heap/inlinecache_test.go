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
	// Seed c.first with a CacheOwn entry that also has the prototype and the shape of instances.
	heap.RealmCacheOwn(r, &c, heap.ObjectShape(proto), 3)
	heap.RealmCacheInstanceShape(r, &c, proto, heap.ObjectShape(own))

	l := heap.RealmLookup(r, own, keyX)
	val, _, _ := heap.RealmReadNamedSlot(r, own, l.Holder(), l.Prop(), &c)
	if val.Number() != 42 {
		t.Errorf("ReadNamedSlot = %v, want 42", val.Number())
	}
	var want heap.CacheEntry
	want.SetOwn(heap.ObjectShape(own), l.Prop().Slot())
	if *c.First() != want {
		t.Errorf("CacheOwn entry = %+v, want %+v", *c.First(), want)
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

	// Each setter has to leave a dirty entry as it leaves a new one.
	t.Run("CacheEntrySetters", func(t *testing.T) {
		epoch := heap.SpaceProtoEpoch(r.Space) + 5
		shapeA, shapeB := heap.ObjectShape(objA), heap.ObjectShape(objB)
		for _, tt := range []struct {
			name string
			set  func(e *heap.CacheEntry)
			ok   func(e *heap.CacheEntry) bool
		}{
			{
				name: "SetOwn",
				set:  func(e *heap.CacheEntry) { e.SetOwn(shapeB, 2) },
				ok:   func(e *heap.CacheEntry) bool { return e.Kind() == heap.CacheOwn && e.Slot() == 2 },
			},
			{
				name: "SetInstanceof",
				set:  func(e *heap.CacheEntry) { e.SetInstanceof(shapeB, 3, objB, epoch) },
				ok: func(e *heap.CacheEntry) bool {
					return e.Kind() == heap.CacheOwn && e.Slot() == 3 && e.InstanceofConstructor() == objB && e.Epoch() == epoch
				},
			},
			{
				name: "SetOwnGetter",
				set:  func(e *heap.CacheEntry) { e.SetOwnGetter(shapeB, 4) },
				ok:   func(e *heap.CacheEntry) bool { return e.Kind() == heap.CacheOwnGetter && e.Slot() == 4 },
			},
			{
				name: "SetProto",
				set:  func(e *heap.CacheEntry) { e.SetProto(shapeB, &dummyVal, epoch) },
				ok: func(e *heap.CacheEntry) bool {
					return e.Kind() == heap.CacheProto && e.Ref() == &dummyVal && e.Epoch() == epoch
				},
			},
			{
				name: "SetGetter",
				set:  func(e *heap.CacheEntry) { e.SetGetter(shapeB, objB, epoch) },
				ok: func(e *heap.CacheEntry) bool {
					return e.Kind() == heap.CacheGetter && e.Getter() == objB && e.Epoch() == epoch
				},
			},
			{
				name: "SetSetter",
				set:  func(e *heap.CacheEntry) { e.SetSetter(shapeB, objB, epoch) },
				ok: func(e *heap.CacheEntry) bool {
					return e.Kind() == heap.CacheSetter && e.Setter() == objB && e.Epoch() == epoch
				},
			},
			{
				name: "SetAdd",
				set:  func(e *heap.CacheEntry) { e.SetAdd(shapeB, shapeA, epoch) },
				ok: func(e *heap.CacheEntry) bool {
					return e.Kind() == heap.CacheAdd && e.AddedShape() == shapeA && e.Epoch() == epoch
				},
			},
		} {
			var want heap.CacheEntry
			tt.set(&want)
			if want.Shape() != shapeB || !tt.ok(&want) {
				t.Errorf("%s recorded %+v", tt.name, want)
			}
			got := makeDirty()
			tt.set(&got)
			if got != want {
				t.Errorf("%s left stale fields: %+v, want %+v", tt.name, got, want)
			}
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
		var want heap.CacheEntry
		want.SetProto(heap.ObjectShape(objB), e.Ref(), heap.SpaceProtoEpoch(r.Space))
		if e.Ref() == nil || *e != want {
			t.Errorf("GetVWithoutCall absent entry = %+v, want %+v", *e, want)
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
		instanceofEntry := func(ctor *heap.Object) heap.CacheEntry {
			p, ok := heap.ObjectShape(ctor).Lookup(r.Key(heap.KeyPrototype))
			if !ok {
				t.Fatal("prototype property missing")
			}
			var e heap.CacheEntry
			e.SetInstanceof(heap.ObjectShape(ctor), p.Slot(), ctor, heap.SpaceProtoEpoch(r.Space))
			return e
		}
		ctor1 := makeCtor(nil)
		ctor2 := makeCtor(keyY)

		var c heap.PropCache
		heap.RealmCacheOwn(r, &c, heap.ObjectShape(objA), 9)
		heap.RealmCacheInstanceShape(r, &c, objA, heap.ObjectShape(objB))

		if slot := heap.RealmOwnFunctionPrototypeSlot(r, ctor1, &c); slot == nil || heap.ValueRawObject(*slot) != objA {
			t.Fatalf("OwnFunctionPrototypeSlot(ctor1) = %v, want objA", slot)
		}
		if got, want := *c.First(), instanceofEntry(ctor1); got != want {
			t.Errorf("OwnFunctionPrototypeSlot(ctor1) recorded %+v, want %+v", got, want)
		}
		if *c.Second() != (heap.CacheEntry{}) || c.Overflow() != nil {
			t.Errorf("OwnFunctionPrototypeSlot(ctor1) retained unused second/overflow entries: second=%+v overflow=%v", *c.Second(), c.Overflow())
		}

		if slot := heap.RealmOwnFunctionPrototypeSlot(r, ctor2, &c); slot == nil || heap.ValueRawObject(*slot) != objA {
			t.Fatalf("OwnFunctionPrototypeSlot(ctor2) = %v, want objA", slot)
		}
		if got, want := *c.First(), instanceofEntry(ctor2); got != want {
			t.Errorf("OwnFunctionPrototypeSlot(ctor2) recorded %+v, want %+v", got, want)
		}
		if *c.Second() != (heap.CacheEntry{}) || c.Overflow() != nil {
			t.Errorf("OwnFunctionPrototypeSlot(ctor2) rotated old constructor into second/overflow: second=%+v overflow=%v", *c.Second(), c.Overflow())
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
	if *pc.First() != (heap.CacheEntry{}) {
		t.Errorf("PropCache populated with foreign-realm shape: %+v", *pc.First())
	}
	if _, _, ok, _, _ := pc.LookupRead(a.Space, foreignObj); ok {
		t.Errorf("PropCache.LookupRead matched foreign-realm object")
	}

	heap.RealmCacheOwn(a, &pc, heap.ObjectShape(ownObj), 0)
	heap.RealmCacheInstanceShape(a, &pc, foreignObj, foreignNew)
	if e := pc.First(); e.InstanceProto() != nil || e.InstanceShape() != nil {
		t.Errorf("RealmCacheInstanceShape populated foreign prototype/shape: proto=%p shape=%p", e.InstanceProto(), e.InstanceShape())
	}

	var ioCache heap.PropCache
	emptyShape := heap.ObjectShape(a.NewObjectFromProperties(nil, nil))
	ctorWithForeignProto := heap.NewFunctionObject(emptyShape, &heap.Function{})
	heap.ObjectStartMaterialized(ctorWithForeignProto, emptyShape)
	heap.SpaceAdd(a.Space, ctorWithForeignProto, a.Key(heap.KeyPrototype), heap.ObjectValue(foreignObj), heap.FlagsData)
	if slot := heap.RealmOwnFunctionPrototypeSlot(a, ctorWithForeignProto, &ioCache); slot == nil || heap.ValueRawObject(*slot) != foreignObj {
		t.Fatalf("RealmOwnFunctionPrototypeSlot = %v, want foreignObj", slot)
	}
	if *ioCache.First() != (heap.CacheEntry{}) {
		t.Errorf("RealmOwnFunctionPrototypeSlot cached constructor with foreign prototype: %+v", *ioCache.First())
	}

	var gc heap.GlobalCache
	heap.RealmCacheGlobal(a, &gc, foreignObj, foreignNew)
	heap.RealmCacheGlobalSlot(a, &gc, foreignObj, foreignObj, foreignProp)
	if gc.Holder() != nil || gc.Shape() != nil || gc.Ref() != nil {
		t.Errorf("GlobalCache populated with foreign-realm object: holder=%p shape=%p ref=%p", gc.Holder(), gc.Shape(), gc.Ref())
	}
}
