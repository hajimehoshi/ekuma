// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Native identifies a registered native function. The zero value identifies none.
type Native struct {
	index uint16

	// fastIndex is the index of what callers use instead of calling the function, or 0.
	fastIndex uint8
}

// NewNative returns a Native with the given table index and fast-path index.
func NewNative(index uint16, fastIndex uint8) Native {
	return Native{
		index:     index,
		fastIndex: fastIndex,
	}
}

// Index returns the native function table index.
func (n Native) Index() uint16 {
	return n.index
}

// FastIndex returns the fast-path table index, or 0.
func (n Native) FastIndex() uint8 {
	return n.fastIndex
}

// HasFast reports whether there is something that callers use instead of calling the function.
func (n Native) HasFast() bool {
	// Widening the index as nativeFastOf does lets the compiler share its register.
	return uint(n.fastIndex) != 0
}

// NativeInfo is the description of a native function.
type NativeInfo struct {
	native Native

	// name and length are the initial values of the properties name and length.
	name   wtf8.String
	length int32

	// extremum says that the function is Math.min or Math.max, which the interpreter computes
	// for two numbers.
	extremum Extremum

	// frameless says that calls of the function show no frame, as agent.SetFrameless describes.
	frameless bool

	// prototype is the intrinsic of realm that the property prototype of the function holds,
	// when fixedPrototype is set. The property can then be neither changed nor deleted.
	prototype      Intrinsic
	fixedPrototype bool

	// realm is the [[Realm]] of the function, or nil for a proxy.
	realm *RealmPart
}

func (i *NativeInfo) Native() Native          { return i.native }
func (i *NativeInfo) SetNative(n Native)      { i.native = n }
func (i *NativeInfo) Extremum() Extremum      { return i.extremum }
func (i *NativeInfo) SetExtremum(e Extremum)  { i.extremum = e }
func (i *NativeInfo) SetFrameless()           { i.frameless = true }
func (i *NativeInfo) Prototype() Intrinsic    { return i.prototype }
func (i *NativeInfo) HasFixedPrototype() bool { return i.fixedPrototype }
func (i *NativeInfo) Realm() *RealmPart       { return i.realm }
func (i *NativeInfo) SetFixedPrototype(id Intrinsic) {
	i.prototype = id
	i.fixedPrototype = true
}

// nativeObject keeps a native function and its metadata in one allocation.
type nativeObject struct {
	PropertyObject
	state Function
	info  NativeInfo
}

// NewNativeWithState returns a native function of r with the given internal state.
func (r *RealmPart) NewNativeWithState(name wtf8.String, length int, f Native, state any) *Object {
	n := &nativeObject{
		info: NativeInfo{
			native: f,
			name:   name,
			length: int32(length),
			realm:  r,
		},
	}
	n.state.info = &n.info
	return n.InitFunction(r.Shapes.Function, &n.state, state)
}

// NewNativeFunctionWithShape returns a native function object of r with shape s.
func (r *RealmPart) NewNativeFunctionWithShape(s *Shape, f Native) *Object {
	return NewFunctionObject(s, &Function{
		info: &NativeInfo{
			native: f,
			realm:  r,
		},
	})
}

// ProxyInfo describes every callable proxy. It must not be modified.
var ProxyInfo NativeInfo

// Extremum identifies Math.min or Math.max for agent.SetExtremum.
type Extremum uint8
