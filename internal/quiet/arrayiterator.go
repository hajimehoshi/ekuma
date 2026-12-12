// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// ArrayIterator is the state of an Array Iterator object.
type ArrayIterator struct {
	// object is nil once the iterator is done.
	object    *storage.Object
	nextIndex int64
	kind      IterationKind
}

// NewArrayIterator returns an array iterator over object starting at nextIndex.
func NewArrayIterator(object *storage.Object, nextIndex int64, kind IterationKind) *ArrayIterator {
	return &ArrayIterator{
		object:    object,
		nextIndex: nextIndex,
		kind:      kind,
	}
}

func (it *ArrayIterator) Object() *storage.Object { return it.object }
func (it *ArrayIterator) NextIndex() int64        { return it.nextIndex }
func (it *ArrayIterator) SetNextIndex(i int64)    { it.nextIndex = i }
func (it *ArrayIterator) Kind() IterationKind     { return it.kind }

// Release clears the target object reference once the iterator is exhausted.
func (it *ArrayIterator) Release() {
	it.object = nil
}

// Result returns what the iterator yields for key and value.
func (it *ArrayIterator) Result(q Context, key, value storage.Value) storage.Value {
	switch it.kind {
	case IterateKeys:
		return key
	case IterateValues:
		return value
	default:
		return storage.RawObjectValue(q.NewArrayPair(key, value))
	}
}

// StepPlain advances the iterator when that neither runs code nor throws. It declines without
// advancing otherwise.
func (it *ArrayIterator) StepPlain(q Context) (key, value storage.Value, st PairStep) {
	if it == nil {
		return storage.Undefined, storage.Undefined, PairDeclined
	}
	r := q.Realm
	o := it.object
	if o == nil {
		return storage.Undefined, storage.Undefined, PairDone
	}
	i := it.nextIndex
	var length int64
	switch {
	case o.Kind() == storage.KindArray:
		length = int64(o.Length())
	case o.Class() == storage.ClassTypedArray:
		t, _ := o.TypedArrayState()
		if it.kind != IterateKeys && i <= storage.MaxArrayIndex {
			if b, ok := t.ElementBytes(uint32(i)); ok {
				value, ok = r.ElementFromBytes(t.ElementType(), b)
				if !ok {
					return storage.Undefined, storage.Undefined, PairDeclined
				}
				it.nextIndex = i + 1
				r.PollAtIndex(i)
				return storage.Number(float64(i)), value, PairYielded
			}
			if t.ArrayBuffer().IsShared() {
				return it.stepShared(q, t)
			}
		}
		n, ok := t.Length()
		if !ok {
			return storage.Undefined, storage.Undefined, PairDeclined
		}
		length = int64(n)
	default:
		return storage.Undefined, storage.Undefined, PairDeclined
	}
	if i >= length {
		it.Release()
		return storage.Undefined, storage.Undefined, PairDone
	}
	key = storage.Number(float64(i))
	if it.kind == IterateKeys {
		it.nextIndex = i + 1
		return key, storage.Undefined, PairYielded
	}
	if e, ok := o.ElementAt(uint32(i)); ok && i <= storage.MaxArrayIndex {
		value = e
		it.nextIndex = i + 1
		r.PollAtIndex(i)
		return key, value, PairYielded
	}
	return storage.Undefined, storage.Undefined, PairDeclined
}

// stepShared is [ArrayIterator.StepPlain] for the next element of t, whose buffer is shared.
func (it *ArrayIterator) stepShared(q Context, t *storage.TypedArray) (key, value storage.Value, st PairStep) {
	i := it.nextIndex
	n, ok := t.Length()
	if !ok {
		return storage.Undefined, storage.Undefined, PairDeclined
	}
	if i >= int64(n) {
		it.Release()
		return storage.Undefined, storage.Undefined, PairDone
	}
	x, ok := t.LoadElement(int(i))
	if !ok {
		return storage.Undefined, storage.Undefined, PairDeclined
	}
	value, ok = q.Realm.ElementFromBits(t.ElementType(), x)
	if !ok {
		return storage.Undefined, storage.Undefined, PairDeclined
	}
	it.nextIndex = i + 1
	q.Realm.PollAtIndex(i)
	return storage.Number(float64(i)), value, PairYielded
}
