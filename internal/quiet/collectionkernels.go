// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"github.com/hajimehoshi/ekuma/internal/collection"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// MapIterator is the state of a Map Iterator object.
type MapIterator struct {
	// table is nil once the iterator is done.
	table  *collection.Table
	cursor collection.Cursor
	kind   IterationKind
}

// NewMapIterator returns a map iterator over table.
func NewMapIterator(table *collection.Table, kind IterationKind) *MapIterator {
	return &MapIterator{
		table:  table,
		cursor: table.Start(),
		kind:   kind,
	}
}

// Release clears the table and cursor references once the iterator is exhausted.
func (it *MapIterator) Release() {
	it.table = nil
	it.cursor = collection.Cursor{}
}

// SetIterator is the state of a Set Iterator object.
type SetIterator struct {
	// table is nil once the iterator is done.
	table  *collection.Table
	cursor collection.Cursor
	kind   IterationKind
}

// NewSetIterator returns a set iterator over table.
func NewSetIterator(table *collection.Table, kind IterationKind) *SetIterator {
	return &SetIterator{
		table:  table,
		cursor: table.Start(),
		kind:   kind,
	}
}

// Release clears the table and cursor references once the iterator is exhausted.
func (it *SetIterator) Release() {
	it.table = nil
	it.cursor = collection.Cursor{}
}

// MapData returns the [[MapData]] of this, or nil when this is not a Map object.
func MapData(this storage.Value) *collection.Table {
	if o := this.Object(); o != nil && o.Class() == storage.ClassMap {
		if t, ok := o.ExtState().(*collection.Table); ok {
			return t
		}
		t, _ := o.ExtState().(*collection.Table)
		return t
	}
	return nil
}

// SetData returns the [[SetData]] of this, or nil when this is not a Set object.
func SetData(this storage.Value) *collection.Table {
	if o := this.Object(); o != nil && o.Class() == storage.ClassSet {
		if t, ok := o.ExtState().(*collection.Table); ok {
			return t
		}
		t, _ := o.ExtState().(*collection.Table)
		return t
	}
	return nil
}

// NewMapObject returns a Map object with the prototype proto whose [[MapData]] is data.
func (q Context) NewMapObject(proto *storage.Object, data *collection.Table) *storage.Object {
	return storage.NewObjectWithState(q.Realm.ShapeFor(proto), storage.ClassMap, data)
}

// NewSetObject returns a Set object with the prototype proto whose [[SetData]] is data.
func (q Context) NewSetObject(proto *storage.Object, data *collection.Table) *storage.Object {
	return storage.NewObjectWithState(q.Realm.ShapeFor(proto), storage.ClassSet, data)
}

// iterationUnobservable reports whether iterating the Map or Set o calls the method iter as its
// @@iterator, which proto holds, and the method next, which iterProto holds.
func iterationUnobservable(q Context, o, proto, iter, iterProto, next *storage.Object) bool {
	return q.InheritsMethod(o, proto, q.WellKnownSymbol(storage.SymbolIterator), iter) && q.HasOwnMethod(iterProto, q.Key(storage.KeyNext), next)
}

// NewMapCopy returns the Map that the constructor makes with proto from iterable when that calls
// the original methods of a Map only. It reports false otherwise.
func NewMapCopy(q Context, proto *storage.Object, iterable storage.Value) (*storage.Object, bool) {
	src := MapData(iterable)
	if src == nil || proto != q.Intrinsic(storage.IntrinsicMapPrototype) {
		return nil, false
	}
	if !q.HasOwnMethod(proto, q.Key(storage.KeySet), q.Intrinsic(storage.IntrinsicMapPrototypeSet)) {
		return nil, false
	}
	if !iterationUnobservable(q, iterable.Object(), proto, q.Intrinsic(storage.IntrinsicMapPrototypeEntries), q.Intrinsic(storage.IntrinsicMapIteratorPrototype), q.Intrinsic(storage.IntrinsicMapIteratorPrototypeNext)) {
		return nil, false
	}
	return q.NewMapObject(proto, src.Clone(q.Poll)), true
}

// NewSetCopy returns the Set that the constructor makes with proto from iterable when that calls
// the original methods of a Set only. It reports false otherwise.
func NewSetCopy(q Context, proto *storage.Object, iterable storage.Value) (*storage.Object, bool) {
	src := SetData(iterable)
	if src == nil || proto != q.Intrinsic(storage.IntrinsicSetPrototype) {
		return nil, false
	}
	if !q.HasOwnMethod(proto, q.Key(storage.KeyAdd), q.Intrinsic(storage.IntrinsicSetPrototypeAdd)) {
		return nil, false
	}
	if !iterationUnobservable(q, iterable.Object(), proto, q.Intrinsic(storage.IntrinsicSetPrototypeValues), q.Intrinsic(storage.IntrinsicSetIteratorPrototype), q.Intrinsic(storage.IntrinsicSetIteratorPrototypeNext)) {
		return nil, false
	}
	return q.NewSetObject(proto, src.Clone(q.Poll)), true
}

func MapDeleteKernel(q Context, this, k storage.Value) (storage.Value, bool) {
	if t := MapData(this); t != nil {
		return storage.Bool(t.Delete(k)), true
	}
	return storage.Undefined, false
}

func MapGetKernel(q Context, this, k storage.Value) (storage.Value, bool) {
	if t := MapData(this); t != nil {
		v, _ := t.Get(k)
		return v, true
	}
	return storage.Undefined, false
}

func MapHasKernel(q Context, this, k storage.Value) (storage.Value, bool) {
	if t := MapData(this); t != nil {
		return storage.Bool(t.Has(k)), true
	}
	return storage.Undefined, false
}

func MapSetKernel(q Context, this, k, v storage.Value) (storage.Value, bool) {
	if t := MapData(this); t != nil {
		t.Set(k, v)
		return this, true
	}
	return storage.Undefined, false
}

func MapSizeKernel(q Context, this storage.Value) (storage.Value, bool) {
	if t := MapData(this); t != nil {
		return storage.Number(float64(t.Size())), true
	}
	return storage.Undefined, false
}

func MapIteratorStep(q Context, iterator *storage.Object, it *MapIterator) (storage.Value, bool) {
	if it.table == nil {
		return storage.Undefined, false
	}
	k, v, ok := it.table.NextPolled(&it.cursor, q.Poll)
	if !ok {
		it.Release()
		return storage.Undefined, false
	}
	switch it.kind {
	case IterateKeys:
		return k, true
	case IterateValues:
		return v, true
	}
	return storage.ObjectValue(CreationContext(iterator).NewArrayPair(k, v)), true
}

// MapIteratorPairStep is the pair step of the next method of Map Iterator objects.
func MapIteratorPairStep(state any) (storage.Value, storage.Value, PairStep) {
	it, _ := state.(*MapIterator)
	if it == nil || it.kind != IterateEntries {
		return storage.Undefined, storage.Undefined, PairDeclined
	}
	if it.table == nil {
		return storage.Undefined, storage.Undefined, PairDone
	}
	if it.table.HasPendingGenerations(&it.cursor) {
		return storage.Undefined, storage.Undefined, PairDeclined
	}
	k, v, ok := it.table.Next(&it.cursor)
	if !ok {
		it.Release()
		return storage.Undefined, storage.Undefined, PairDone
	}
	return k, v, PairYielded
}

func SetAddKernel(q Context, this, v storage.Value) (storage.Value, bool) {
	t := SetData(this)
	if t == nil {
		return storage.Undefined, false
	}
	t.Add(v)
	return this, true
}

func SetDeleteKernel(q Context, this, v storage.Value) (storage.Value, bool) {
	if t := SetData(this); t != nil {
		return storage.Bool(t.Delete(v)), true
	}
	return storage.Undefined, false
}

func SetHasKernel(q Context, this, v storage.Value) (storage.Value, bool) {
	if t := SetData(this); t != nil {
		return storage.Bool(t.Has(v)), true
	}
	return storage.Undefined, false
}

func SetSizeKernel(q Context, this storage.Value) (storage.Value, bool) {
	if t := SetData(this); t != nil {
		return storage.Number(float64(t.Size())), true
	}
	return storage.Undefined, false
}

func SetIteratorStep(q Context, iterator *storage.Object, it *SetIterator) (storage.Value, bool) {
	if it.table == nil {
		return storage.Undefined, false
	}
	k, _, ok := it.table.NextPolled(&it.cursor, q.Poll)
	if !ok {
		it.Release()
		return storage.Undefined, false
	}
	if it.kind == IterateEntries {
		return storage.ObjectValue(CreationContext(iterator).NewArrayPair(k, k)), true
	}
	return k, true
}

// SetIteratorPairStep is the pair step of the next method of Set Iterator objects.
func SetIteratorPairStep(state any) (storage.Value, storage.Value, PairStep) {
	it, _ := state.(*SetIterator)
	if it == nil || it.kind != IterateEntries {
		return storage.Undefined, storage.Undefined, PairDeclined
	}
	if it.table == nil {
		return storage.Undefined, storage.Undefined, PairDone
	}
	if it.table.HasPendingGenerations(&it.cursor) {
		return storage.Undefined, storage.Undefined, PairDeclined
	}
	k, _, ok := it.table.Next(&it.cursor)
	if !ok {
		it.Release()
		return storage.Undefined, storage.Undefined, PairDone
	}
	return k, k, PairYielded
}

// WeakMapData returns the [[WeakMapData]] of this, or nil when this is not a WeakMap object.
func WeakMapData(this storage.Value) *storage.WeakTable {
	if o := this.Object(); o != nil && o.Class() == storage.ClassWeakMap {
		if t, ok := o.ExtState().(*storage.WeakTable); ok {
			return t
		}
		return o.ExtState().(*storage.WeakTable)
	}
	return nil
}

// WeakSetData returns the [[WeakSetData]] of this, or nil when this is not a WeakSet object.
func WeakSetData(this storage.Value) *storage.WeakTable {
	if o := this.Object(); o != nil && o.Class() == storage.ClassWeakSet {
		if t, ok := o.ExtState().(*storage.WeakTable); ok {
			return t
		}
		return o.ExtState().(*storage.WeakTable)
	}
	return nil
}

func WeakMapDeleteKernel(q Context, this, k storage.Value) (storage.Value, bool) {
	if t := WeakMapData(this); t != nil {
		return storage.Bool(q.Realm.CanBeHeldWeakly(k) && t.Delete(k)), true
	}
	return storage.Undefined, false
}

func WeakMapGetKernel(q Context, this, k storage.Value) (storage.Value, bool) {
	t := WeakMapData(this)
	if t == nil {
		return storage.Undefined, false
	}
	if !q.Realm.CanBeHeldWeakly(k) {
		return storage.Undefined, true
	}
	v, _ := t.Get(k)
	return v, true
}

func WeakMapHasKernel(q Context, this, k storage.Value) (storage.Value, bool) {
	if t := WeakMapData(this); t != nil {
		return storage.Bool(q.Realm.CanBeHeldWeakly(k) && t.Has(k)), true
	}
	return storage.Undefined, false
}

func WeakMapSetKernel(q Context, this, k, v storage.Value) (storage.Value, bool) {
	if t := WeakMapData(this); t != nil && q.Realm.CanBeHeldWeakly(k) {
		t.Set(k, v)
		return this, true
	}
	return storage.Undefined, false
}

func WeakSetAddKernel(q Context, this, k storage.Value) (storage.Value, bool) {
	if t := WeakSetData(this); t != nil && q.Realm.CanBeHeldWeakly(k) {
		t.Set(k, storage.True)
		return this, true
	}
	return storage.Undefined, false
}

func WeakSetDeleteKernel(q Context, this, k storage.Value) (storage.Value, bool) {
	if t := WeakSetData(this); t != nil {
		return storage.Bool(q.Realm.CanBeHeldWeakly(k) && t.Delete(k)), true
	}
	return storage.Undefined, false
}

func WeakSetHasKernel(q Context, this, k storage.Value) (storage.Value, bool) {
	if t := WeakSetData(this); t != nil {
		return storage.Bool(q.Realm.CanBeHeldWeakly(k) && t.Has(k)), true
	}
	return storage.Undefined, false
}
