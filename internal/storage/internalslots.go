// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

// TemporalData returns the internal slots of the Temporal object v, or nil when v is not one.
func TemporalData(v Value) any {
	if v.IsObject() && v.o.Class == ClassTemporal {
		return v.o.ExtState()
	}
	return nil
}

// IntlData returns the internal slots of the Intl object v, or nil when v is not one.
func IntlData(v Value) any {
	if v.IsObject() && v.o.Class == ClassIntl {
		return v.o.ExtState()
	}
	return nil
}

// ThisTimeValue implements thisTimeValue. It reports false when the specification throws.
func ThisTimeValue(v Value) (float64, bool) {
	if v.IsObject() && v.o.Class == ClassDate {
		return *v.o.ExtState().(*float64), true
	}
	return 0, false
}

// SetDateValue sets the [[DateValue]] of the Date object v to tv.
func SetDateValue(v Value, tv float64) {
	*v.o.ExtState().(*float64) = tv
}

// IteratorState returns the state of the built-in iterator object v,
// or nil when v is not such an object.
func IteratorState(v Value) any {
	if v.o != nil && v.o.Class == ClassIterator {
		return v.o.ExtState()
	}
	return nil
}

// ThisNumberValue implements ThisNumberValue. It reports false when the specification throws.
func ThisNumberValue(v Value) (float64, bool) {
	if v.o == NumberObject {
		return v.n, true
	}
	if v.IsObject() && v.o.Class == ClassNumber {
		return v.o.ExtState().(float64), true
	}
	return 0, false
}

// ThisBooleanValue implements ThisBooleanValue. It reports false when the specification throws.
func ThisBooleanValue(v Value) (bool, bool) {
	if v.IsBool() {
		return v.o == TrueObject, true
	}
	if v.IsObject() && v.o.Class == ClassBoolean {
		return v.o.ExtState().(bool), true
	}
	return false, false
}

// ThisStringValue implements ThisStringValue. It reports false when the specification throws.
func ThisStringValue(v Value) (Value, bool) {
	if v.IsString() {
		return v, true
	}
	if v.IsObject() && v.o.Class == ClassString {
		return ObjectValue(v.o.ExtState().(*Object)), true
	}
	return Undefined, false
}

// ThisBigIntValue implements ThisBigIntValue. It reports false when the specification throws.
func ThisBigIntValue(v Value) (Value, bool) {
	if v.IsBigInt() {
		return v, true
	}
	if v.IsObject() && v.o.Class == ClassBigInt {
		return v.o.ExtState().(Value), true
	}
	return Undefined, false
}

// ThisSymbolValue implements ThisSymbolValue. It reports false when the specification throws.
func ThisSymbolValue(v Value) (*Object, bool) {
	if v.IsSymbol() {
		return v.o, true
	}
	if v.IsObject() && v.o.Class == ClassSymbol {
		return v.o.ExtState().(*Object), true
	}
	return nil, false
}

// IsRawJSON reports whether o has the internal slot [[IsRawJSON]].
func (o *Object) IsRawJSON() bool {
	return o.Class == ClassRawJSON
}

// DisposableStackState returns the state of v when it is a DisposableStack object, or
// an AsyncDisposableStack object when async is set, and nil otherwise.
func DisposableStackState(v Value, async bool) any {
	c := ClassDisposableStack
	if async {
		c = ClassAsyncDisposableStack
	}
	if v.IsObject() && v.o.Class == c {
		return v.o.ExtState()
	}
	return nil
}
