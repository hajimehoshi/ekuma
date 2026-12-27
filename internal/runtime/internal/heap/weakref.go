// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// CanBeHeldWeakly implements CanBeHeldWeakly.
func (sp *Space) CanBeHeldWeakly(v Value) bool {
	return v.IsObject() || sp.canHoldPrimitiveWeakly(v)
}

func (sp *Space) canHoldPrimitiveWeakly(v Value) bool {
	if !v.IsSymbol() {
		return false
	}
	_, registered := sp.KeyForSymbol(v.o)
	return !registered
}

// WeakRefDeref implements WeakRefDeref for the WeakRef object v.
// It reports false when v is not a WeakRef object.
func (sp *Space) WeakRefDeref(v Value) (Value, bool) {
	if !v.IsObject() || v.o.class != ClassWeakRef {
		return Undefined, false
	}
	t := ObjectExtState(v.o).(weak.Pointer[Object]).Value()
	if t == nil {
		return Undefined, true
	}
	sp.AddToKeptObjects(t)
	return Value{o: t}, true
}

// keptObjects is a [[KeptAlive]] list: the objects and symbols that must stay alive until the
// current job ends.
type keptObjects struct {
	//ekuma:retention-policy spec [[KeptAlive]] set cleared at the end of every job by SpaceClearKeptObjects
	objects map[*Object]struct{}
}

func (k *keptObjects) add(p poll.Poller, o *Object) {
	if k.objects == nil {
		k.objects = poll.MakeMap[*Object, struct{}](p, 1)
	} else if _, ok := k.objects[o]; !ok {
		poll.BeforeAllocFor[*Object](p, 1)
	}
	k.objects[o] = struct{}{}
}

func (k *keptObjects) clear() {
	k.objects = nil
}

// AddToKeptObjects implements AddToKeptObjects: o stays alive until the current job ends.
func (sp *Space) AddToKeptObjects(o *Object) {
	sp.keptObjects.add(&sp.Poller, o)
}

// SpaceClearKeptObjects implements ClearKeptObjects.
// It must be called when a job ends: after each promise job, and when the outermost call into
// the engine returns.
func SpaceClearKeptObjects(sp *Space) {
	sp.keptObjects.clear()
}
