// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"runtime"
	"strconv"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/poll"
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
		if e := c.EntryPolyAt(heap.ObjectShape(o), heap.SpaceProtoEpoch(r.Space)); e != nil {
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
				if c.EntryPolyAt(heap.ObjectShape(objs[idx]), heap.SpaceProtoEpoch(r.Space)) == nil {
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
	var want heap.PropCache
	heap.RealmCacheOwn(r, &want, heap.ObjectShape(own), l.Prop().Slot())
	if heap.PropCacheFirstForTest(&c) != heap.PropCacheFirstForTest(&want) {
		t.Errorf("CacheOwn entry = %+v, want %+v", heap.PropCacheFirstForTest(&c), heap.PropCacheFirstForTest(&want))
	}
	r.CheckPropCache(&c)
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
	objBAdded := r.NewObjectFromProperties(
		[]heap.PropKey{heap.NamedKey(keyY), heap.NamedKey(keyX)},
		[]heap.Value{heap.Number(2), heap.Number(3)},
	)

	makeDirty := func() heap.PropCache {
		var c heap.PropCache
		heap.RealmCacheOwn(r, &c, heap.ObjectShape(objA), 7)
		heap.RealmCacheInstanceShape(r, &c, objA, heap.ObjectShape(objB))
		return c
	}

	// Each cache writer has to leave c.First() identical to writing into a fresh PropCache.
	t.Run("PropCacheWriters", func(t *testing.T) {
		shapeB := heap.ObjectShape(objB)
		shapeBAdded := heap.ObjectShape(objBAdded)
		protoHolder := r.NewObjectFromProperties(nil, nil)
		heap.SpaceAdd(r.Space, protoHolder, keyX, heap.Number(5), heap.FlagsData)
		child := heap.NewObject(heap.RealmShapeFor(r, protoHolder))
		childLookup := heap.RealmLookup(r, child, keyX)

		for _, tt := range []struct {
			name string
			set  func(c *heap.PropCache)
			ok   func(e *heap.CacheEntry) bool
		}{
			{
				name: "RealmCacheOwn",
				set:  func(c *heap.PropCache) { heap.RealmCacheOwn(r, c, shapeB, 2) },
				ok: func(e *heap.CacheEntry) bool {
					return e.Shape() == shapeB && e.Kind() == heap.CacheOwn && e.Slot() == 2
				},
			},
			{
				name: "RealmCacheAdd",
				set:  func(c *heap.PropCache) { heap.RealmCacheAdd(r, c, shapeB, shapeBAdded) },
				ok: func(e *heap.CacheEntry) bool {
					return e.Shape() == shapeB && e.Kind() == heap.CacheAdd && e.AddedShape() == shapeBAdded
				},
			},
			{
				name: "RealmCacheFieldAdd",
				set:  func(c *heap.PropCache) { heap.RealmCacheFieldAdd(r, c, shapeB, shapeBAdded) },
				ok: func(e *heap.CacheEntry) bool {
					return e.Shape() == shapeB && e.Kind() == heap.CacheAdd && e.AddedShape() == shapeBAdded
				},
			},
			{
				name: "RealmCacheSetter",
				set:  func(c *heap.PropCache) { heap.RealmCacheSetter(r, c, child, protoHolder, objB) },
				ok: func(e *heap.CacheEntry) bool {
					return e.Shape() == heap.ObjectShape(child) && e.Kind() == heap.CacheSetter && e.Setter() == objB
				},
			},
			{
				name: "RealmCacheAbsent",
				set:  func(c *heap.PropCache) { heap.RealmCacheAbsent(r, c, shapeB) },
				ok: func(e *heap.CacheEntry) bool {
					return e.Shape() == shapeB && e.Kind() == heap.CacheProto && e.Ref() != nil
				},
			},
			{
				name: "RealmReadNamedSlotProto",
				set: func(c *heap.PropCache) {
					heap.RealmReadNamedSlot(r, child, childLookup.Holder(), childLookup.Prop(), c)
				},
				ok: func(e *heap.CacheEntry) bool {
					return e.Shape() == heap.ObjectShape(child) && e.Kind() == heap.CacheProto && e.Ref() != nil
				},
			},
		} {
			var want heap.PropCache
			tt.set(&want)
			wantFirst := heap.PropCacheFirstForTest(&want)
			if !tt.ok(&wantFirst) {
				t.Errorf("%s recorded %+v", tt.name, wantFirst)
			}
			got := makeDirty()
			tt.set(&got)
			if heap.PropCacheFirstForTest(&got) != wantFirst {
				t.Errorf("%s left stale fields: %+v, want %+v", tt.name, heap.PropCacheFirstForTest(&got), wantFirst)
			}
			r.CheckPropCache(&got)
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
		r.CheckGlobalCache(&gc)
		heap.RealmCacheGlobal(r, &gc, g, heap.ObjectShape(g))
		if gc.Holder() != g || gc.Shape() != heap.ObjectShape(g) || gc.Ref() != nil {
			t.Errorf("RealmCacheGlobal retained stale ref=%p", gc.Ref())
		}
		r.CheckGlobalCache(&gc)
	})

	t.Run("GetVWithoutCallAbsent", func(t *testing.T) {
		var c heap.PropCache
		heap.RealmCacheOwn(r, &c, heap.ObjectShape(objA), 5)
		heap.RealmCacheInstanceShape(r, &c, objA, heap.ObjectShape(objB))
		val, ok := heap.RealmGetVWithoutCall(r, heap.ObjectValue(objB), keyX, &c)
		if !ok || !val.IsUndefined() {
			t.Errorf("GetVWithoutCall = (%v, %t), want (undefined, true)", val, ok)
		}
		var want heap.PropCache
		heap.RealmCacheAbsent(r, &want, heap.ObjectShape(objB))
		gotFirst := heap.PropCacheFirstForTest(&c)
		wantFirst := heap.PropCacheFirstForTest(&want)
		if gotFirst.Ref() == nil || gotFirst != wantFirst {
			t.Errorf("GetVWithoutCall absent entry = %+v, want %+v", gotFirst, wantFirst)
		}
		r.CheckPropCache(&c)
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
		p1, ok := heap.ObjectShape(ctor1).Lookup(r.Key(heap.KeyPrototype))
		if !ok {
			t.Fatal("ctor1 prototype property missing")
		}
		p2, ok := heap.ObjectShape(ctor2).Lookup(r.Key(heap.KeyPrototype))
		if !ok {
			t.Fatal("ctor2 prototype property missing")
		}

		var c heap.PropCache
		heap.RealmCacheOwn(r, &c, heap.ObjectShape(objA), 9)
		heap.RealmCacheInstanceShape(r, &c, objA, heap.ObjectShape(objB))

		if slot := heap.RealmOwnFunctionPrototypeSlot(r, ctor1, &c); slot == nil || heap.ValueRawObject(*slot) != objA {
			t.Fatalf("OwnFunctionPrototypeSlot(ctor1) = %v, want objA", slot)
		}
		if e := c.InstanceofEntryAt(ctor1, heap.SpaceProtoEpoch(r.Space)); e == nil || e.Shape() != heap.ObjectShape(ctor1) || e.Slot() != p1.Slot() || e.Ref() != nil {
			t.Errorf("OwnFunctionPrototypeSlot(ctor1) recorded %+v", heap.PropCacheFirstForTest(&c))
		}
		if heap.PropCacheSecondForTest(&c) != (heap.CacheEntry{}) || heap.PropCacheHasOverflowForTest(&c) {
			t.Errorf("OwnFunctionPrototypeSlot(ctor1) retained unused second/overflow entries: second=%+v overflow=%v", heap.PropCacheSecondForTest(&c), heap.PropCacheHasOverflowForTest(&c))
		}
		r.CheckPropCache(&c)

		if slot := heap.RealmOwnFunctionPrototypeSlot(r, ctor2, &c); slot == nil || heap.ValueRawObject(*slot) != objA {
			t.Fatalf("OwnFunctionPrototypeSlot(ctor2) = %v, want objA", slot)
		}
		if e := c.InstanceofEntryAt(ctor2, heap.SpaceProtoEpoch(r.Space)); e == nil || e.Shape() != heap.ObjectShape(ctor2) || e.Slot() != p2.Slot() || e.Ref() != nil {
			t.Errorf("OwnFunctionPrototypeSlot(ctor2) recorded %+v", heap.PropCacheFirstForTest(&c))
		}
		if heap.PropCacheSecondForTest(&c) != (heap.CacheEntry{}) || heap.PropCacheHasOverflowForTest(&c) {
			t.Errorf("OwnFunctionPrototypeSlot(ctor2) rotated old constructor into second/overflow: second=%+v overflow=%v", heap.PropCacheSecondForTest(&c), heap.PropCacheHasOverflowForTest(&c))
		}
		r.CheckPropCache(&c)
	})
}

func TestRealmCacheRejectsForeignRealm(t *testing.T) {
	a, b := heap.NewTestTwoRealms()
	keyX := a.Intern("x")
	heap.SpaceInitMissHolder(a.Space, heap.RealmObjectShape(a))

	ownObj := heap.NewObject(heap.RealmObjectShape(a))
	ownOld := heap.ObjectShape(ownObj)
	heap.SpaceAdd(a.Space, ownObj, keyX, heap.Number(1), heap.FlagsData)
	ownNew := heap.ObjectShape(ownObj)

	foreignObj := heap.NewObject(heap.RealmObjectShape(b))
	foreignOld := heap.ObjectShape(foreignObj)
	heap.SpaceAdd(a.Space, foreignObj, keyX, heap.Number(1), heap.FlagsData)
	foreignNew := heap.ObjectShape(foreignObj)
	foreignProp, _ := foreignNew.Lookup(keyX)

	ownProto := heap.NewObject(heap.RealmObjectShape(a))
	_ = heap.RealmShapeFor(a, ownProto)

	var pc heap.PropCache
	heap.RealmCacheOwn(a, &pc, foreignNew, 0)
	heap.RealmCacheAdd(a, &pc, foreignOld, foreignNew)
	heap.RealmCacheAdd(a, &pc, ownOld, foreignNew)
	heap.RealmCacheFieldAdd(a, &pc, foreignOld, foreignNew)
	heap.RealmCacheFieldAdd(a, &pc, ownOld, foreignNew)
	heap.RealmCacheAbsent(a, &pc, foreignNew)
	heap.RealmCacheSetter(a, &pc, ownObj, foreignObj, foreignObj)
	heap.RealmCacheSetter(a, &pc, ownObj, ownProto, foreignObj)
	heap.RealmCacheRememberRead(a, &pc, foreignObj, foreignObj, foreignProp)
	if heap.PropCacheFirstForTest(&pc) != (heap.CacheEntry{}) {
		t.Errorf("PropCache populated with foreign-realm entry: %+v", heap.PropCacheFirstForTest(&pc))
	}
	if _, _, ok, _, _ := pc.LookupRead(a.Space, foreignObj); ok {
		t.Errorf("PropCache.LookupRead matched foreign-realm object")
	}

	heap.RealmCacheOwn(a, &pc, ownNew, 0)
	heap.RealmCacheInstanceShape(a, &pc, foreignObj, ownNew)
	heap.RealmCacheInstanceShape(a, &pc, ownObj, foreignNew)
	if e := heap.PropCacheFirstForTest(&pc); e.InstanceProto() != nil || e.InstanceShape() != nil {
		t.Errorf("RealmCacheInstanceShape populated foreign prototype/shape: proto=%p shape=%p", e.InstanceProto(), e.InstanceShape())
	}

	heap.RealmCacheSimpleCtor(a, &pc, foreignObj, ownNew, heap.SpaceProtoEpoch(a.Space), 1)
	heap.RealmCacheSimpleCtor(a, &pc, ownObj, foreignNew, heap.SpaceProtoEpoch(a.Space), 1)
	if heap.PropCacheSecondForTest(&pc) != (heap.CacheEntry{}) {
		t.Errorf("RealmCacheSimpleCtor populated foreign constructor/shape: %+v", heap.PropCacheSecondForTest(&pc))
	}
	a.CheckPropCache(&pc)

	var ioCache heap.PropCache
	emptyShape := heap.ObjectShape(a.NewObjectFromProperties(nil, nil))
	ctorWithForeignProto := heap.NewFunctionObject(emptyShape, &heap.Function{})
	heap.ObjectStartMaterialized(ctorWithForeignProto, emptyShape)
	heap.SpaceAdd(a.Space, ctorWithForeignProto, a.Key(heap.KeyPrototype), heap.ObjectValue(foreignObj), heap.FlagsData)
	if slot := heap.RealmOwnFunctionPrototypeSlot(a, ctorWithForeignProto, &ioCache); slot == nil || heap.ValueRawObject(*slot) != foreignObj {
		t.Fatalf("RealmOwnFunctionPrototypeSlot = %v, want foreignObj", slot)
	}
	if heap.PropCacheFirstForTest(&ioCache) != (heap.CacheEntry{}) {
		t.Errorf("RealmOwnFunctionPrototypeSlot cached constructor with foreign prototype: %+v", heap.PropCacheFirstForTest(&ioCache))
	}
	a.CheckPropCache(&ioCache)

	var gc heap.GlobalCache
	heap.RealmCacheGlobal(a, &gc, foreignObj, foreignNew)
	heap.RealmCacheGlobal(a, &gc, ownObj, foreignNew)
	heap.RealmCacheGlobal(a, &gc, foreignObj, ownNew)
	heap.RealmCacheGlobalSlot(a, &gc, foreignObj, foreignObj, foreignProp)
	heap.RealmCacheGlobalSlot(a, &gc, ownObj, foreignObj, foreignProp)
	if gc.Holder() != nil || gc.Shape() != nil || gc.Ref() != nil {
		t.Errorf("GlobalCache populated with foreign-realm object: holder=%p shape=%p ref=%p", gc.Holder(), gc.Shape(), gc.Ref())
	}
	a.CheckGlobalCache(&gc)
}

func TestPropCacheClearsDependentSimpleCtor(t *testing.T) {
	r := heap.NewTestArrayRealm()
	emptyShape := heap.ObjectShape(r.NewObjectFromProperties(nil, nil))
	heap.SpaceInitMissHolder(r.Space, emptyShape)
	keyX := r.Intern("x")

	ctor := r.NewObjectFromProperties(
		[]heap.PropKey{heap.NamedKey(keyX)},
		[]heap.Value{heap.Number(1)},
	)
	proto := r.NewObjectFromProperties(nil, nil)
	finalShape := heap.ObjectShape(ctor)
	epoch := heap.SpaceProtoEpoch(r.Space)

	// CacheSimpleCtor must not be stored when c.first is not CacheOwn.
	var empty heap.PropCache
	heap.RealmCacheSimpleCtor(r, &empty, ctor, finalShape, epoch, 1)
	if heap.PropCacheSecondForTest(&empty) != (heap.CacheEntry{}) {
		t.Errorf("RealmCacheSimpleCtor populated second without CacheOwn first: %+v", heap.PropCacheSecondForTest(&empty))
	}

	seedWithSimpleCtor := func() heap.PropCache {
		var c heap.PropCache
		heap.RealmCacheOwn(r, &c, heap.ObjectShape(ctor), 0)
		heap.RealmCacheInstanceShape(r, &c, proto, emptyShape)
		heap.RealmCacheSimpleCtor(r, &c, ctor, finalShape, epoch, 1)
		if !c.HasSimpleCtor() {
			t.Fatalf("failed to seed CacheSimpleCtor: %+v", heap.PropCacheSecondForTest(&c))
		}
		return c
	}

	tests := []struct {
		name   string
		mutate func(c *heap.PropCache)
	}{
		{
			name: "InstanceShapeUpdate",
			mutate: func(c *heap.PropCache) {
				heap.RealmCacheInstanceShape(r, c, proto, finalShape)
			},
		},
		{
			name: "SameShapeAbsent",
			mutate: func(c *heap.PropCache) {
				heap.RealmCacheAbsent(r, c, heap.ObjectShape(ctor))
			},
		},
		{
			name: "SameShapeReplaceFieldAdd",
			mutate: func(c *heap.PropCache) {
				heap.RealmCacheFieldAdd(r, c, heap.ObjectShape(ctor), finalShape)
			},
		},
		{
			name: "DifferentShapeOwn",
			mutate: func(c *heap.PropCache) {
				heap.RealmCacheOwn(r, c, emptyShape, 0)
			},
		},
		{
			name: "ClearSimpleCtor",
			mutate: func(c *heap.PropCache) {
				heap.RealmClearSimpleCtor(r, c)
			},
		},
		{
			name: "ClearPropCache",
			mutate: func(c *heap.PropCache) {
				heap.RealmClearPropCache(r, c)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := seedWithSimpleCtor()
			tt.mutate(&c)
			if c.HasSimpleCtor() {
				t.Errorf("%s left stale CacheSimpleCtor in second: %+v", tt.name, heap.PropCacheSecondForTest(&c))
			}
			r.CheckPropCache(&c)
		})
	}
}

func TestOpNewPropCacheDoesNotRotateOrRetainStaleEntries(t *testing.T) {
	a, b := heap.NewTestTwoRealms()
	emptyShapeA := heap.RealmObjectShape(a)
	emptyShapeB := heap.RealmObjectShape(b)
	protoKey := a.Key(heap.KeyPrototype)

	makeCtor := func(r *heap.RealmPart, base *heap.Shape, extraName string, proto *heap.Object) *heap.Object {
		ctor := heap.NewFunctionObject(base, &heap.Function{})
		heap.ObjectStartMaterialized(ctor, base)
		if extraName != "" {
			heap.SpaceAdd(r.Space, ctor, r.Intern(wtf8.String(extraName)), heap.Number(1), heap.FlagsData)
		}
		if proto != nil {
			heap.SpaceAdd(r.Space, ctor, protoKey, heap.ObjectValue(proto), heap.FlagsData)
		}
		return ctor
	}

	var c heap.PropCache
	var lastCtor *heap.Object
	var lastProto *heap.Object
	for i := range 7 {
		proto := heap.NewObject(emptyShapeA)
		ctor := makeCtor(a, emptyShapeA, "k"+strconv.Itoa(i), proto)
		instShape := heap.RealmShapeFor(a, proto)
		heap.RealmCacheNewPrototype(a, &c, ctor)
		heap.RealmCacheInstanceShape(a, &c, proto, instShape)
		heap.RealmCacheSimpleCtor(a, &c, ctor, instShape, heap.SpaceProtoEpoch(a.Space), 0)
		lastCtor = ctor
		lastProto = proto
	}

	if e := heap.PropCacheFirstForTest(&c); e.Shape() != heap.ObjectShape(lastCtor) || e.Kind() != heap.CacheOwn || e.InstanceProto() != lastProto {
		t.Errorf("c.first = %+v, want lastCtor/lastProto", e)
	}
	if heap.PropCacheHasOverflowForTest(&c) {
		t.Errorf("OpNew cache populated overflow")
	}
	a.CheckPropCache(&c)

	// Foreign prototype update must clear both CacheSimpleCtor and stale InstanceProto/InstanceShape.
	foreignProto := heap.NewObject(emptyShapeB)
	foreignInstShape := heap.RealmShapeFor(b, foreignProto)
	heap.RealmCacheInstanceShape(a, &c, foreignProto, foreignInstShape)
	if heap.PropCacheSecondForTest(&c) != (heap.CacheEntry{}) {
		t.Errorf("foreign writeInstanceShape left stale second: %+v", heap.PropCacheSecondForTest(&c))
	}
	if e := heap.PropCacheFirstForTest(&c); e.InstanceProto() != nil || e.InstanceShape() != nil {
		t.Errorf("foreign writeInstanceShape left stale instance proto/shape: proto=%p shape=%p", e.InstanceProto(), e.InstanceShape())
	}
	a.CheckPropCache(&c)

	// Uncacheable constructor (foreign realm) must clear c completely.
	heap.RealmCacheInstanceShape(a, &c, lastProto, heap.RealmShapeFor(a, lastProto))
	heap.RealmCacheSimpleCtor(a, &c, lastCtor, heap.RealmShapeFor(a, lastProto), heap.SpaceProtoEpoch(a.Space), 0)
	foreignCtor := makeCtor(b, emptyShapeB, "foreign", foreignProto)
	heap.RealmCacheNewPrototype(a, &c, foreignCtor)
	if heap.PropCacheFirstForTest(&c) != (heap.CacheEntry{}) || heap.PropCacheSecondForTest(&c) != (heap.CacheEntry{}) || heap.PropCacheHasOverflowForTest(&c) {
		t.Errorf("foreign RealmCacheNewPrototype did not clear cache: first=%+v second=%+v overflow=%v", heap.PropCacheFirstForTest(&c), heap.PropCacheSecondForTest(&c), heap.PropCacheHasOverflowForTest(&c))
	}
	a.CheckPropCache(&c)
}

func TestCheckPropCacheValidate(t *testing.T) {
	if !heap.ValidateExec {
		t.Skip("requires -tags=ekumavalidate")
	}
	a, b := heap.NewTestTwoRealms()
	ownObj := heap.NewObject(heap.RealmObjectShape(a))
	ownShape := heap.ObjectShape(ownObj)
	foreignObj := heap.NewObject(heap.RealmObjectShape(b))
	foreignShape := heap.ObjectShape(foreignObj)

	expectPanic := func(t *testing.T, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Error("expected panic, got none")
			}
		}()
		fn()
	}

	for _, tt := range []struct {
		name  string
		setup func(c *heap.PropCache)
	}{
		{
			name: "ForeignShapeInFirst",
			setup: func(c *heap.PropCache) {
				heap.CorruptPropCacheEntryForTest(c, 0, heap.CacheOwn, foreignShape, nil, nil)
			},
		},
		{
			name: "ForeignNextInSecond",
			setup: func(c *heap.PropCache) {
				heap.CorruptPropCacheEntryForTest(c, 1, heap.CacheAdd, ownShape, foreignShape, nil)
			},
		},
		{
			name: "ForeignHolderInOverflow",
			setup: func(c *heap.PropCache) {
				heap.CorruptPropCacheEntryForTest(c, 2, heap.CacheGetter, ownShape, nil, foreignObj)
			},
		},
		{
			name: "OrphanedSimpleCtor",
			setup: func(c *heap.PropCache) {
				heap.CorruptPropCacheEntryForTest(c, 0, heap.CacheProto, ownShape, nil, nil)
				heap.CorruptPropCacheEntryForTest(c, 1, heap.CacheSimpleCtor, nil, ownShape, ownObj)
			},
		},
		{
			name: "ReadsAlongsideSimpleCtor",
			setup: func(c *heap.PropCache) {
				heap.CorruptPropCacheEntryForTest(c, 0, heap.CacheOwn, ownShape, nil, nil)
				heap.CorruptPropCacheEntryForTest(c, 1, heap.CacheSimpleCtor, nil, ownShape, ownObj)
				heap.CorruptPropCacheEntryForTest(c, 2, heap.CacheOwn, ownShape, nil, nil)
			},
		},
		{
			name: "ReadsAlongsideInstanceShape",
			setup: func(c *heap.PropCache) {
				heap.CorruptPropCacheEntryForTest(c, 0, heap.CacheOwn, ownShape, ownShape, ownObj)
				heap.CorruptPropCacheEntryForTest(c, 2, heap.CacheOwn, ownShape, nil, nil)
			},
		},
		{
			name: "UnusedSecondAlongsideInstanceShape",
			setup: func(c *heap.PropCache) {
				heap.CorruptPropCacheEntryForTest(c, 0, heap.CacheOwn, ownShape, ownShape, ownObj)
				heap.CorruptPropCacheEntryForTest(c, 1, heap.CacheOwn, ownShape, nil, nil)
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var c heap.PropCache
			tt.setup(&c)
			expectPanic(t, func() {
				a.CheckPropCache(&c)
			})
		})
	}

	t.Run("ForeignGlobalShape", func(t *testing.T) {
		var gc heap.GlobalCache
		heap.CorruptGlobalCacheForTest(&gc, foreignShape, ownObj)
		expectPanic(t, func() {
			a.CheckGlobalCache(&gc)
		})
	})

	t.Run("ForeignGlobalHolder", func(t *testing.T) {
		var gc heap.GlobalCache
		heap.CorruptGlobalCacheForTest(&gc, ownShape, foreignObj)
		expectPanic(t, func() {
			a.CheckGlobalCache(&gc)
		})
	})
}

func TestPropCacheWriteFirstDropsStaleEntries(t *testing.T) {
	r := heap.NewTestArrayRealm()
	keyX := r.Intern("x")
	keyBump := r.Intern("bump")
	bumpProto := r.NewObjectFromProperties(nil, nil)
	_ = heap.RealmShapeFor(r, bumpProto) // marks bumpProto as prototype so SpaceAdd bumps protoEpoch

	bumpEpoch := func() {
		k := r.Intern(wtf8.String("bump_" + strconv.FormatUint(heap.SpaceProtoEpoch(r.Space), 10)))
		heap.SpaceAdd(r.Space, bumpProto, k, heap.Number(1), heap.FlagsData)
		_ = keyBump
	}

	makeChild := func(setupProto func(proto *heap.Object)) (*heap.Object, *heap.Object) {
		proto := r.NewObjectFromProperties(nil, nil)
		setupProto(proto)
		child := heap.NewObject(heap.RealmShapeFor(r, proto))
		return child, proto
	}

	ownObj := r.NewObjectFromProperties(
		[]heap.PropKey{heap.NamedKey(keyX)},
		[]heap.Value{heap.Number(99)},
	)
	ownShape := heap.ObjectShape(ownObj)

	cases := []struct {
		name  string
		write func(c *heap.PropCache) *heap.Shape
	}{
		{
			name: "CacheProto",
			write: func(c *heap.PropCache) *heap.Shape {
				child, _ := makeChild(func(proto *heap.Object) {
					heap.SpaceAdd(r.Space, proto, keyX, heap.Number(1), heap.FlagsData)
				})
				l := heap.RealmLookup(r, child, keyX)
				heap.RealmReadNamedSlot(r, child, l.Holder(), l.Prop(), c)
				return heap.ObjectShape(child)
			},
		},
		{
			name: "CacheGetter",
			write: func(c *heap.PropCache) *heap.Shape {
				getter := r.NewObjectFromProperties(nil, nil)
				child, _ := makeChild(func(proto *heap.Object) {
					r.DefineAccessor(proto, keyX, getter, nil, heap.FlagEnumerable|heap.FlagConfigurable)
				})
				l := heap.RealmLookup(r, child, keyX)
				heap.RealmReadNamedSlot(r, child, l.Holder(), l.Prop(), c)
				return heap.ObjectShape(child)
			},
		},
		{
			name: "CacheSetter",
			write: func(c *heap.PropCache) *heap.Shape {
				setter := r.NewObjectFromProperties(nil, nil)
				child, proto := makeChild(func(proto *heap.Object) {
					r.DefineAccessor(proto, keyX, nil, setter, heap.FlagEnumerable|heap.FlagConfigurable)
				})
				heap.RealmCacheSetter(r, c, child, proto, setter)
				return heap.ObjectShape(child)
			},
		},
		{
			name: "CacheAdd",
			write: func(c *heap.PropCache) *heap.Shape {
				child, _ := makeChild(func(*heap.Object) {})
				oldShape := heap.ObjectShape(child)
				heap.SpaceAdd(r.Space, child, keyX, heap.Number(1), heap.FlagsData)
				heap.RealmCacheAdd(r, c, oldShape, heap.ObjectShape(child))
				return oldShape
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var c heap.PropCache
			// Fill first, second, and poly with stale-epoch entries of tc.kind plus one live CacheOwn.
			s1 := tc.write(&c)
			s2 := tc.write(&c)
			heap.RealmCacheOwn(r, &c, ownShape, 0)
			s3 := tc.write(&c)

			epoch := heap.SpaceProtoEpoch(r.Space)
			if c.EntryPolyAt(s1, epoch) == nil || c.EntryPolyAt(s2, epoch) == nil || c.EntryPolyAt(s3, epoch) == nil || c.EntryPolyAt(ownShape, epoch) == nil {
				t.Fatalf("expected all 4 seeded shapes in cache before epoch bump")
			}

			// Advance protoEpoch so s1, s2, s3 become stale while ownShape stays valid.
			bumpEpoch()
			sFresh := tc.write(&c)
			newEpoch := heap.SpaceProtoEpoch(r.Space)

			if e := heap.PropCacheFirstForTest(&c); e.Shape() != sFresh {
				t.Errorf("c.first.Shape() = %p, want %p", e.Shape(), sFresh)
			}
			if c.EntryPolyAt(s1, newEpoch) != nil || c.EntryPolyAt(s2, newEpoch) != nil || c.EntryPolyAt(s3, newEpoch) != nil {
				t.Errorf("stale %s entries remained in PropCache after epoch bump and writeFirst", tc.name)
			}
			if c.EntryPolyAt(ownShape, newEpoch) == nil {
				t.Errorf("non-stale CacheOwn entry was unexpectedly dropped from PropCache")
			}
			r.CheckPropCache(&c)
		})
	}
}

func TestPropCacheEvictsMutatedForeignRealmEntries(t *testing.T) {
	a, b := heap.NewTestTwoRealms()
	sp := a.Space

	keyX := a.Intern("x")
	foreignObj := b.NewObjectFromProperties(nil, nil)

	// 1. writeFirst evicts a CacheOwn entry whose prototype chain was mutated to reach realm b,
	// both when the incoming entry is foreign-realm and when it is same-realm.
	t.Run("writeFirstEvictsMutatedCacheOwn", func(t *testing.T) {
		p := a.NewObjectFromProperties(nil, nil)
		o := heap.NewObject(heap.RealmShapeFor(a, p))
		heap.SpaceAdd(sp, o, keyX, heap.Number(1), heap.FlagsData)

		var c heap.PropCache
		heap.RealmCacheOwn(a, &c, heap.ObjectShape(o), 0)
		if e := heap.PropCacheFirstForTest(&c); e.Shape() != heap.ObjectShape(o) {
			t.Fatalf("failed to seed CacheOwn entry")
		}

		// Mutate p's prototype to foreignObj, making o's cached shape retain realm b.
		heap.SpaceSetProto(sp, p, foreignObj)

		// Incoming foreign-realm write must still evict the now-foreign c.first before returning.
		heap.RealmCacheOwn(a, &c, heap.ObjectShape(o), 0)
		if e := heap.PropCacheFirstForTest(&c); e.Shape() != nil {
			t.Errorf("writeFirst retained mutated foreign-realm CacheOwn entry on rejected write: %+v", e)
		}
		a.CheckPropCache(&c)

		// Re-seed with another mutated object and write a fresh same-realm entry: must not rotate
		// the foreign-realm entry into c.second.
		p2 := a.NewObjectFromProperties(nil, nil)
		o2 := heap.NewObject(heap.RealmShapeFor(a, p2))
		heap.SpaceAdd(sp, o2, keyX, heap.Number(2), heap.FlagsData)
		heap.RealmCacheOwn(a, &c, heap.ObjectShape(o2), 0)
		heap.SpaceSetProto(sp, p2, foreignObj)

		local := a.NewObjectFromProperties([]heap.PropKey{heap.NamedKey(keyX)}, []heap.Value{heap.Number(3)})
		heap.RealmCacheOwn(a, &c, heap.ObjectShape(local), 0)
		if e := heap.PropCacheSecondForTest(&c); e.Shape() != nil {
			t.Errorf("writeFirst rotated mutated foreign-realm CacheOwn into second: %+v", e)
		}
		a.CheckPropCache(&c)
	})

	// 2. writeInstanceShape and clearSimpleCtor revalidate c.first when its prototype chain was
	// mutated to reach realm b.
	t.Run("writeInstanceShapeAndClearSimpleCtor", func(t *testing.T) {
		ctorProto := a.NewObjectFromProperties(nil, nil)
		ctor := heap.NewObject(heap.RealmShapeFor(a, ctorProto))
		instProto := a.NewObjectFromProperties(nil, nil)
		instShape := heap.RealmShapeFor(a, instProto)

		var c heap.PropCache
		heap.RealmCacheOwn(a, &c, heap.ObjectShape(ctor), 0)
		heap.RealmCacheInstanceShape(a, &c, instProto, instShape)
		heap.RealmCacheSimpleCtor(a, &c, ctor, instShape, heap.SpaceProtoEpoch(sp), 0)

		// Mutate ctorProto to reach foreignObj.
		heap.SpaceSetProto(sp, ctorProto, foreignObj)

		// clearSimpleCtor must evict both c.second and the now-foreign c.first.
		heap.RealmClearSimpleCtor(a, &c)
		if e1, e2 := heap.PropCacheFirstForTest(&c), heap.PropCacheSecondForTest(&c); e1.Shape() != nil || e2.Kind() != 0 {
			t.Errorf("clearSimpleCtor left foreign entry: first=%+v second=%+v", e1, e2)
		}
		a.CheckPropCache(&c)

		// Repeat for writeInstanceShape.
		ctorProto2 := a.NewObjectFromProperties(nil, nil)
		ctor2 := heap.NewObject(heap.RealmShapeFor(a, ctorProto2))
		heap.RealmCacheOwn(a, &c, heap.ObjectShape(ctor2), 0)
		heap.SpaceSetProto(sp, ctorProto2, foreignObj)
		heap.RealmCacheInstanceShape(a, &c, instProto, instShape)
		if e := heap.PropCacheFirstForTest(&c); e.Shape() != nil {
			t.Errorf("writeInstanceShape left foreign c.first: %+v", e)
		}
		a.CheckPropCache(&c)
	})

	// 3. Rejection paths in RealmCacheSetter, RealmCacheAdd, and RealmCacheGlobalSlot must
	// prune/clear stale mutated-to-foreign entries rather than returning early and pinning them.
	t.Run("rejectionPathsPruneStaleEntries", func(t *testing.T) {
		p := a.NewObjectFromProperties(nil, nil)
		o := heap.NewObject(heap.RealmShapeFor(a, p))
		heap.SpaceAdd(sp, o, keyX, heap.Number(1), heap.FlagsData)

		var c heap.PropCache
		heap.RealmCacheOwn(a, &c, heap.ObjectShape(o), 0)
		heap.SpaceSetProto(sp, p, foreignObj)

		// RealmCacheSetter with nil setter must still prune c.
		local := a.NewObjectFromProperties(nil, nil)
		heap.RealmCacheSetter(a, &c, local, local, nil)
		if e := heap.PropCacheFirstForTest(&c); e.Shape() != nil {
			t.Errorf("RealmCacheSetter rejection left foreign c.first: %+v", e)
		}
		a.CheckPropCache(&c)

		// RealmCacheAdd with a private shape must still prune c.
		p2 := a.NewObjectFromProperties(nil, nil)
		o2 := heap.NewObject(heap.RealmShapeFor(a, p2))
		heap.SpaceAdd(sp, o2, keyX, heap.Number(2), heap.FlagsData)
		heap.RealmCacheOwn(a, &c, heap.ObjectShape(o2), 0)
		heap.SpaceSetProto(sp, p2, foreignObj)

		priv := a.NewObjectFromProperties(nil, nil)
		heap.ObjectMakePrivate(priv)
		heap.RealmCacheAdd(a, &c, heap.ObjectShape(priv), heap.ObjectShape(priv))
		if e := heap.PropCacheFirstForTest(&c); e.Shape() != nil {
			t.Errorf("RealmCacheAdd rejection left foreign c.first: %+v", e)
		}
		a.CheckPropCache(&c)

		// RealmCacheGlobalSlot with a foreign holder must clear gc.
		var gc heap.GlobalCache
		gp := a.NewObjectFromProperties(nil, nil)
		gObj := heap.NewObject(heap.RealmShapeFor(a, gp))
		heap.SpaceAdd(sp, gObj, keyX, heap.Number(3), heap.FlagsData)
		px, _ := heap.ObjectShape(gObj).Lookup(keyX)
		heap.RealmCacheGlobalSlot(a, &gc, gObj, gObj, px)
		if gc.Shape() == nil {
			t.Fatal("failed to seed GlobalCache")
		}
		heap.SpaceSetProto(sp, gp, foreignObj)
		heap.SpaceAdd(sp, foreignObj, keyX, heap.Number(4), heap.FlagsData)
		fx, _ := heap.ObjectShape(foreignObj).Lookup(keyX)
		heap.RealmCacheGlobalSlot(a, &gc, gObj, foreignObj, fx)
		if gc.Shape() != nil || gc.Holder() != nil {
			t.Errorf("RealmCacheGlobalSlot rejection left foreign GlobalCache: shape=%p holder=%p", gc.Shape(), gc.Holder())
		}
		a.CheckGlobalCache(&gc)
	})
}

func TestPropCacheEpochEncapsulation(t *testing.T) {
	r := heap.NewTestArrayRealm()
	sp := r.Space
	emptyShape := heap.ObjectShape(r.NewObjectFromProperties(nil, nil))
	heap.SpaceInitMissHolder(sp, emptyShape)
	keyX := r.Intern("x")

	proto := r.NewObjectFromProperties(nil, nil)
	heap.SpaceAdd(sp, proto, keyX, heap.Number(7), heap.FlagsData)
	child := heap.NewObject(heap.RealmShapeFor(r, proto))
	childShape := heap.ObjectShape(child)

	own := r.NewObjectFromProperties([]heap.PropKey{heap.NamedKey(keyX)}, []heap.Value{heap.Number(1)})
	ownShape := heap.ObjectShape(own)

	epoch := heap.SpaceProtoEpoch(sp)
	staleEpoch := epoch + 1

	// EntryAt / EntryPolyAt / FirstAt / SecondAt reject stale epochs; OwnFirstFast / OwnSecondFast
	// reject non-own kinds.
	var c heap.PropCache
	l := heap.RealmLookup(r, child, keyX)
	heap.RealmReadNamedSlot(r, child, l.Holder(), l.Prop(), &c)
	if c.FirstAt(childShape, epoch) == nil || c.EntryAt(childShape, epoch) == nil || c.EntryPolyAt(childShape, epoch) == nil {
		t.Fatal("expected CacheProto hit at current epoch")
	}
	if c.FirstAt(childShape, staleEpoch) != nil || c.EntryAt(childShape, staleEpoch) != nil || c.EntryPolyAt(childShape, staleEpoch) != nil {
		t.Error("CacheProto entry matched stale epoch")
	}
	if c.OwnFirstFast(childShape) != nil || c.OwnSecondFast(childShape) != nil {
		t.Error("OwnFirstFast/OwnSecondFast returned non-own CacheProto entry")
	}

	// CacheOwn is visible to OwnFirstFast regardless of epoch, while EntryAt requires matching epoch.
	heap.RealmCacheOwn(r, &c, ownShape, 0)
	if c.OwnFirstFast(ownShape) == nil {
		t.Error("OwnFirstFast missed CacheOwn entry")
	}
	if c.EntryAt(ownShape, staleEpoch) != nil {
		t.Error("EntryAt returned CacheOwn entry for stale epoch")
	}

	// InstanceofEntryAt and NewSiteAt / SimpleCtorAt reject stale epochs and OwnFirstFast rejects instanceof.
	ctor := heap.NewFunctionObject(emptyShape, &heap.Function{})
	heap.ObjectStartMaterialized(ctor, emptyShape)
	heap.SpaceAdd(sp, ctor, r.Key(heap.KeyPrototype), heap.ObjectValue(proto), heap.FlagsData)
	var ioCache heap.PropCache
	heap.RealmOwnFunctionPrototypeSlot(r, ctor, &ioCache)
	if ioCache.InstanceofEntryAt(ctor, epoch) == nil {
		t.Error("InstanceofEntryAt missed at current epoch")
	}
	if ioCache.InstanceofEntryAt(ctor, staleEpoch) != nil {
		t.Error("InstanceofEntryAt matched stale epoch")
	}
	if ioCache.OwnFirstFast(heap.ObjectShape(ctor)) != nil {
		t.Error("OwnFirstFast returned cacheInstanceof entry")
	}

	var newCache heap.PropCache
	heap.RealmCacheNewPrototype(r, &newCache, ctor)
	heap.RealmCacheInstanceShape(r, &newCache, proto, childShape)
	heap.RealmCacheSimpleCtor(r, &newCache, ctor, childShape, epoch, 0)
	if newCache.NewSiteAt(heap.ObjectShape(ctor), epoch) == nil {
		t.Error("NewSiteAt missed at current epoch")
	}
	if newCache.NewSiteAt(heap.ObjectShape(ctor), staleEpoch) != nil {
		t.Error("NewSiteAt matched stale epoch")
	}
	if s, sc := newCache.SimpleCtorAt(ctor, epoch); s == nil || sc == nil {
		t.Error("SimpleCtorAt missed at current epoch")
	}
	if s, sc := newCache.SimpleCtorAt(ctor, staleEpoch); s != nil || sc != nil {
		t.Error("SimpleCtorAt matched stale epoch")
	}
}

func TestSlotReallocBackingCollected(t *testing.T) {
	waitValueNil := func(t *testing.T, wp weak.Pointer[heap.Value], label string) {
		t.Helper()
		for range 20 {
			runtime.GC()
			if wp.Value() == nil {
				return
			}
		}
		t.Errorf("%s was still retained after GC", label)
	}

	r := heap.NewTestArrayRealm()
	sp := r.Space
	proto := r.NewObjectFromProperties(nil, nil)
	child := heap.NewObject(heap.RealmShapeFor(r, proto))
	keys := make([]*heap.Object, 100)
	for i := range keys {
		keys[i] = r.Intern(wtf8.String("k" + strconv.Itoa(i)))
		heap.SpaceAdd(sp, proto, keys[i], heap.Number(float64(i)), heap.FlagsData)
	}
	hitKey := r.Intern("hit")
	heap.SpaceAdd(sp, proto, hitKey, heap.Number(42), heap.FlagsData)

	// Prepare a FuncProto with 1 PropCache and 1 GlobalCache.
	bf := &bytecode.Func{
		NumCaches:       1,
		NumGlobalCaches: 1,
	}
	fp := heap.NewFuncProto(poll.Noop{}, bf, r)
	fp.Prepare()

	// Seed CacheProto into fp.Caches()[0].
	l := heap.RealmLookup(r, child, hitKey)
	heap.RealmReadNamedSlot(r, child, l.Holder(), l.Prop(), &fp.Caches()[0])

	// Seed GlobalCache into fp.Globals()[0] on a pinned global object.
	global := heap.NewGlobalObject(heap.RealmObjectShape(r), 0)
	heap.RealmSetGlobal(r, global)
	gKeys := make([]*heap.Object, 100)
	for i := range gKeys {
		gKeys[i] = r.Intern(wtf8.String("gk" + strconv.Itoa(i)))
		heap.SpaceAdd(sp, global, gKeys[i], heap.Number(float64(i)), heap.FlagsData)
	}
	gHit := r.Intern("gHit")
	heap.SpaceAdd(sp, global, gHit, heap.Number(77), heap.FlagsData)
	gl := heap.RealmLookup(r, global, gHit)
	fp.SyncEpoch()
	heap.RealmCacheGlobalSlot(r, &fp.Globals()[0], global, gl.Holder(), gl.Prop())

	protoBacking := heap.ObjectSlotsWeakForTest(proto)
	globalBacking := heap.ObjectSlotsWeakForTest(global)
	epochBefore := heap.SpaceCrossRealmProtoEpoch(sp)

	// Shrink both proto and global slots via property deletion.
	for _, k := range keys {
		heap.SpaceRemove(sp, proto, k)
	}
	for _, k := range gKeys {
		heap.SpaceRemove(sp, global, k)
	}
	if heap.SpaceCrossRealmProtoEpoch(sp) == epochBefore {
		t.Error("expected crossRealmProtoEpoch to advance on prototype/global slot shrink")
	}

	// Pruning the FuncProto must release both stale *Value pointers.
	fp.PruneInlineCaches()
	waitValueNil(t, protoBacking, "CacheProto shrunk slot backing")
	waitValueNil(t, globalBacking, "GlobalCache shrunk slot backing")

	// Re-seed GlobalCache pointing to globalLex (whose holder in GlobalCache is global) and
	// reallocate globalLex's slots without changing global.shape. PruneInlineCaches must still
	// release the discarded globalLex slot backing array.
	globalLex := heap.NewGlobalObject(heap.RealmObjectShape(r), 0)
	lexHit := r.Intern("lexHit")
	heap.SpaceAdd(sp, globalLex, lexHit, heap.Number(88), heap.FlagsData)
	ll := heap.RealmLookup(r, globalLex, lexHit)
	fp.SyncEpoch()
	heap.RealmCacheGlobalSlot(r, &fp.Globals()[0], global, ll.Holder(), ll.Prop())

	lexBacking := heap.ObjectSlotsWeakForTest(globalLex)
	globalShapeBefore := heap.ObjectShape(global)
	epochBefore = heap.SpaceCrossRealmProtoEpoch(sp)
	for i := range 32 {
		k := r.Intern(wtf8.String("lexGrow" + strconv.Itoa(i)))
		heap.SpaceAdd(sp, globalLex, k, heap.Number(float64(i)), heap.FlagsData)
	}
	if heap.SpaceCrossRealmProtoEpoch(sp) == epochBefore {
		t.Error("expected crossRealmProtoEpoch to advance on globalLex slot growth")
	}
	if heap.ObjectShape(global) != globalShapeBefore {
		t.Fatal("expected global.shape to remain unchanged during globalLex growth")
	}
	fp.PruneInlineCaches()
	waitValueNil(t, lexBacking, "GlobalCache same-shape globalLex reallocated slot backing")

	// Re-seed CacheProto and grow proto's slots via SpaceAdd.
	l = heap.RealmLookup(r, child, hitKey)
	heap.RealmReadNamedSlot(r, child, l.Holder(), l.Prop(), &fp.Caches()[0])
	protoGrowBacking := heap.ObjectSlotsWeakForTest(proto)
	epochBefore = heap.SpaceCrossRealmProtoEpoch(sp)
	for i := range 64 {
		k := r.Intern(wtf8.String("pg" + strconv.Itoa(i)))
		heap.SpaceAdd(sp, proto, k, heap.Number(float64(i)), heap.FlagsData)
	}
	if heap.SpaceCrossRealmProtoEpoch(sp) == epochBefore {
		t.Error("expected crossRealmProtoEpoch to advance on prototype slot growth")
	}

	fp.PruneInlineCaches()
	waitValueNil(t, protoGrowBacking, "CacheProto grown slot backing")
	runtime.KeepAlive(fp)
	runtime.KeepAlive(proto)
	runtime.KeepAlive(child)
	runtime.KeepAlive(global)
	runtime.KeepAlive(globalLex)
}

func TestPruneInlineCachesPreservesLiveSameRealmGlobalCache(t *testing.T) {
	r := heap.NewTestArrayRealm()
	sp := r.Space

	global := heap.NewGlobalObject(heap.RealmObjectShape(r), 0)
	heap.RealmSetGlobal(r, global)
	gKey := r.Intern("gLive")
	heap.SpaceAdd(sp, global, gKey, heap.Number(11), heap.FlagsData)

	globalLex := heap.NewGlobalObject(heap.RealmObjectShape(r), 0)
	lexKey := r.Intern("lexLive")
	heap.SpaceAdd(sp, globalLex, lexKey, heap.Number(22), heap.FlagsData)

	bf := &bytecode.Func{
		NumGlobalCaches: 2,
	}
	fp := heap.NewFuncProto(poll.Noop{}, bf, r)
	fp.Prepare()

	gl := heap.RealmLookup(r, global, gKey)
	heap.RealmCacheGlobalSlot(r, &fp.Globals()[0], global, gl.Holder(), gl.Prop())
	ll := heap.RealmLookup(r, globalLex, lexKey)
	heap.RealmCacheGlobalSlot(r, &fp.Globals()[1], global, ll.Holder(), ll.Prop())

	// Advance crossRealmProtoEpoch via an unrelated prototype mutation.
	other := heap.NewTestArrayRealm()
	p := heap.NewInstance(heap.RealmObjectShape(r))
	_ = heap.RealmShapeFor(r, p)
	heap.SpaceSetProto(sp, p, heap.NewInstance(heap.RealmObjectShape(other)))

	fp.PruneInlineCaches()

	for i, name := range []string{"global", "globalLex"} {
		gc := &fp.Globals()[i]
		if gc.Holder() != global || gc.Shape() != heap.ObjectShape(global) || gc.Ref() == nil {
			t.Errorf("%s GlobalCache was unexpectedly cleared by PruneInlineCaches: holder=%p shape=%p ref=%p", name, gc.Holder(), gc.Shape(), gc.Ref())
		}
	}
	runtime.KeepAlive(global)
	runtime.KeepAlive(globalLex)
}

func TestForwardCtorProtoEpochAdvanceDuringResolveSlow(t *testing.T) {
	r, _ := heap.NewTestTwoRealms()
	sp := r.Space

	applyKey := r.Intern("apply")
	initKey := r.Intern("init")
	applyFn := r.NewObjectFromProperties(nil, nil)

	// Install apply on Function.prototype so forwardCtor.resolveTarget finds it on targetFn.
	fnProto := heap.RealmIntrinsic(r, heap.IntrinsicFunctionPrototype)
	heap.SpaceAdd(sp, fnProto, applyKey, heap.ObjectValue(applyFn), heap.FlagsData)

	// targetFP is a SimpleCtor that assigns this.name = arg0. Resolving it against a prototype
	// chain containing an unmaterialized function materializes that function and bumps protoEpoch.
	nameKey := r.Key(heap.KeyName)
	targetBF := &bytecode.Func{
		NumParams:     1,
		NumRegs:       3,
		IsConstructor: true,
		NumCaches:     1,
		Keys:          []wtf8.String{"name"},
		Code: []bytecode.Instr{
			{Op: bytecode.OpLoadThis, A: 1},
			{Op: bytecode.OpSetProp, A: 1, B: 0, C: 0},
			{Op: bytecode.OpReturnUndef},
		},
	}
	targetBF.AnalyzeShortcuts(nil)
	targetFP := heap.NewFuncProto(poll.Noop{}, targetBF, r)
	copy(targetFP.Keys(), []*heap.Object{nameKey})
	targetFP.Prepare()
	if targetFP.SimpleCtor() == nil {
		t.Fatal("expected targetFP to have a SimpleCtor shortcut")
	}
	lazyProto := heap.NewLazyNativeFuncForTest(r, "lazy", 0)
	targetFn := heap.NewScriptFunction(heap.ObjectShape(lazyProto), targetFP, nil, nil)

	// fwdFP is a ForwardCtor: this.init.apply(this, arguments); return this;
	fwdBF := &bytecode.Func{
		NumParams:     1,
		NumRegs:       5,
		IsConstructor: true,
		NumCaches:     2,
		Keys:          []wtf8.String{"init", "apply"},
		Code: []bytecode.Instr{
			{Op: bytecode.OpLoadThis, A: 1},
			{Op: bytecode.OpGetProp, A: 3, B: 1, C: 0},
			{Op: bytecode.OpGetMethod, A: 4, B: 3, C: 1},
			{Op: bytecode.OpApplyFwd, A: 4, B: 4, C: 1},
			{Op: bytecode.OpExtra, A: 2},
			{Op: bytecode.OpReturn, A: 1},
		},
	}
	fwdBF.AnalyzeShortcuts(nil)
	fwdFP := heap.NewFuncProto(poll.Noop{}, fwdBF, r)
	copy(fwdFP.Keys(), []*heap.Object{initKey, applyKey})
	fwdFP.Prepare()
	fc := fwdFP.ForwardCtor()
	if fc == nil {
		t.Fatal("expected fwdFP to have a ForwardCtor shortcut")
	}

	// First prototype caches root1 at epoch0.
	proto1 := r.NewObjectFromProperties(
		[]heap.PropKey{heap.NamedKey(initKey)},
		[]heap.Value{heap.ObjectValue(targetFn)},
	)
	root1 := heap.RealmShapeFor(r, proto1)

	// Second prototype inherits from an unmaterialized non-constructor function so looking up
	// "name" during ResolveSimpleCtor materializes lazyProto and advances protoEpoch.
	proto2 := heap.NewObject(heap.RealmShapeFor(r, lazyProto))
	heap.SpaceAdd(sp, proto2, initKey, heap.ObjectValue(targetFn), heap.FlagsData)
	root2 := heap.RealmShapeFor(r, proto2)

	epoch0 := heap.SpaceProtoEpoch(sp)
	if got, _ := fc.Resolve(root1, proto1, applyFn, epoch0); got != targetFn {
		t.Fatalf("first Resolve = %p, want %p", got, targetFn)
	}
	if heap.SpaceProtoEpoch(sp) != epoch0 {
		t.Fatalf("protoEpoch changed during first Resolve: got %d, want %d", heap.SpaceProtoEpoch(sp), epoch0)
	}

	// Resolve root2 with epoch0; ResolveSimpleCtor materializes lazyProto and advances protoEpoch.
	if got, _ := fc.Resolve(root2, proto2, applyFn, epoch0); got != targetFn {
		t.Fatalf("second Resolve = %p, want %p", got, targetFn)
	}
	epoch1 := heap.SpaceProtoEpoch(sp)
	if epoch1 <= epoch0 {
		t.Fatalf("expected protoEpoch to advance during resolveSlow: before=%d after=%d", epoch0, epoch1)
	}

	fwdFP.PruneInlineCaches()

	applyEpoch, epochs, roots := heap.ForwardCtorEntriesForTest(fc)
	if applyEpoch != epoch1 {
		t.Errorf("applyEpoch = %d, want %d", applyEpoch, epoch1)
	}
	if len(roots) != 1 || roots[0] != root2 {
		t.Errorf("cached roots = %v, want [%p] (stale root1=%p must be evicted)", roots, root2, root1)
	}
	for i, ep := range epochs {
		if ep != epoch1 {
			t.Errorf("entry[%d].epoch = %d, want %d", i, ep, epoch1)
		}
	}
}
