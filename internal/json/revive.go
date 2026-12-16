// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package json

import (
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// indexKey returns the property key for the integer index i, which may be beyond the array indices.
func indexKey(cx *engine.ExecutionContext, i int64) storage.PropKey {
	if i >= 0 && i <= storage.MaxArrayIndex {
		return storage.IndexKey(uint32(i))
	}
	return storage.NamedKey(cx.Intern(numconv.NumberToString(float64(i))))
}

// reviver is the state of one call of [Revive].
type reviver struct {
	cx        *engine.ExecutionContext
	srcVal    storage.Value
	fn        *storage.Object
	keySource *storage.Object
}

// Revive implements the steps of JSON.parse that call the function fn on the value v and
// its parts. v and rec are the results of ParseValueWithRecord on srcVal.
func Revive(cx *engine.ExecutionContext, srcVal, v storage.Value, rec *record, fn *storage.Object) storage.Value {
	savedDepth := cx.JSONDepth()
	defer cx.SetJSONDepth(savedDepth)
	root := cx.NewOrdinaryObject()
	k := storage.NamedKey(cx.Intern(""))
	cx.CreateDataPropertyOrThrow(root, k, v)
	r := &reviver{
		cx:        cx,
		srcVal:    srcVal,
		fn:        fn,
		keySource: cx.Intern("source"),
	}
	return r.internalize(root, k, rec)
}

// internalize implements InternalizeJSONProperty.
func (r *reviver) internalize(holder *storage.Object, name storage.PropKey, rec *record) storage.Value {
	cx := r.cx
	cx.PollStep()
	if !cx.EnterJSON(limits.MaxJSONDepth + 1) {
		cx.ThrowRangeError("maximum call stack size exceeded")
	}
	val := cx.Get(holder, name)
	ctx := cx.NewOrdinaryObject()
	if rec != nil && storage.SameValue(rec.value, val) {
		if !val.IsObject() {
			cx.CreateDataPropertyOrThrow(ctx, storage.NamedKey(r.keySource), cx.SliceString(r.srcVal, rec.source))
		}
	} else {
		rec = nil
	}
	if val.IsObject() {
		o := val.Object()
		update := func(k storage.PropKey, sub *record) {
			v := r.internalize(o, k, sub)
			if v.IsUndefined() {
				cx.DeleteProp(o, k)
			} else {
				cx.CreateDataProperty(o, k, v)
			}
		}
		if cx.IsArray(val) {
			n := cx.LengthOfArrayLike(o)
			for i := range n {
				var sub *record
				if rec != nil {
					sub = rec.element(i)
				}
				update(indexKey(cx, i), sub)
			}
		} else {
			for _, k := range cx.EnumerableOwnKeys(o, nil) {
				var sub *record
				if rec != nil {
					sub = rec.entry(k)
				}
				update(k, sub)
			}
		}
	}
	res := cx.Call(r.fn, storage.ObjectValue(holder), cx.KeyValue(name), val, storage.ObjectValue(ctx))
	cx.LeaveJSON()
	return res
}
