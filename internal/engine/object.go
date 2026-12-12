// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"strconv"

	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// NewInstance returns a new empty ordinary instance with prototype proto, which may be nil.
func (cx *ExecutionContext) NewInstance(proto *storage.Object) *storage.Object {
	return storage.NewInstance(cx.ShapeFor(proto))
}

// NewOrdinaryObject returns a new empty ordinary object whose prototype is %Object.prototype%.
func (cx *ExecutionContext) NewOrdinaryObject() *storage.Object {
	return storage.NewObject(cx.realm.ObjectShape())
}

// indexStringCount is the number of the smallest array indices whose strings are shared.
const indexStringCount = 1024

// indexString returns the string of the array index i.
func (cx *ExecutionContext) indexString(i uint32) storage.Value {
	if i < 10 {
		return storage.Character(byte('0' + i))
	}
	if i >= indexStringCount {
		return cx.newIndexString(i)
	}
	t := cx.IndexStrings()
	if int(i) >= len(t) {
		t = append(t, make([]storage.Value, int(i)+1-len(t))...)
		t = t[:cap(t)]
		cx.SetIndexStrings(t)
	}
	if v := t[i]; !v.IsUndefined() {
		return v
	}
	v := cx.newIndexString(i)
	o := v.MaterializeString()
	o.SetArrayIndex(i)
	v = storage.ObjectValue(o)
	t[i] = v
	return v
}

// newIndexString returns a new string of the array index i, which is at least 10.
func (cx *ExecutionContext) newIndexString(i uint32) storage.Value {
	v := cx.NewString(wtf8.String(strconv.FormatUint(uint64(i), 10)))
	if !v.IsShortString() {
		v.RawObject().SetArrayIndex(i)
	}
	return v
}

// stringKey returns the property key for the string o.
func (cx *ExecutionContext) stringKey(o *storage.Object) *storage.Object {
	if o.Flags()&storage.ObjInterned != 0 {
		return o
	}
	if k, ok := o.CachedKey(); ok {
		return k
	}
	k := cx.Intern(o.String())
	o.SetExtState(k)
	return k
}
