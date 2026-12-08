// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ekumavalidate

package storage

import (
	"math"
)

// ValidateExec enables the interpreter's frame and bytecode checks. The registers must belong
// to the running frame. Each instruction must write only the registers in [bytecode.Opcode.Operands]
// and continue where [bytecode.Opcode.Flow] or a jump target allows. A cache that answers for a
// property lookup must answer as the lookup does (see cachecheck_validate.go). Every request for room
// on the stack moves the stack, so that registers that are not reloaded after one are stale.
const ValidateExec = true

// StalePoison fills the stack storage that the interpreter has moved away from. It has no shape,
// so that most uses as an object fail at once.
var StalePoison = Value{
	n: math.Inf(-1),
	o: &Object{
		kind:       KindObject,
		objectTail: &zeroTail,
	},
}

// IsStale reports whether v was read from storage that the stack has moved away from.
func IsStale(v Value) bool {
	return v.o == StalePoison.o
}

// CheckValue checks that v was not read from stale registers.
func CheckValue(v Value) {
	if IsStale(v) {
		panic("storage: a value was read from stale registers")
	}
}

// checkArrayProtoPlain checks that the prototypes of plain arrays have no index property and run no
// code.
func (r *RealmPart) checkArrayProtoPlain() {
	a := r.Intrinsic(IntrinsicArrayPrototype)
	o := r.Intrinsic(IntrinsicObjectPrototype)
	if a.kind != KindArray || (a.flags&ObjExotic != 0 && !a.IsLazyPrototype()) || a.flags&ObjSparse != 0 || a.ElemCount() != 0 ||
		a.shape.proto != o || o.shape.proto != nil || !a.InheritsNoIndex() {
		panic("storage: the prototypes of plain arrays are not plain")
	}
}
