// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import "github.com/hajimehoshi/ekuma/internal/bytecode"

// ClassElement is an element that the constructor of a class adds to every instance.
type ClassElement struct {
	Kind int
	Key  Value
	Val  *Object

	// Setter is the setter function of a private accessor element, or nil when absent.
	Setter *Object

	// Init is the initial value of a field without an initializer function.
	Init Value

	// Dec is what the decorators of a field add to it, or nil.
	Dec *FieldDecoration

	// cacheSlot is the 1-based index into classFieldCaches.caches, or 0 when uncached.
	cacheSlot int32
}

func (e *ClassElement) isPublicField() bool {
	return e.Kind == bytecode.ElemField && (e.Key.o == nil || e.Key.o.class != ClassPrivateName)
}

// PropCache returns the public-field inline cache for e from caches, or nil when e has none.
func (e *ClassElement) PropCache(caches []PropCache) *PropCache {
	if e.cacheSlot <= 0 {
		return nil
	}
	return &caches[e.cacheSlot-1]
}

// FieldDecoration is what the decorators of a field or an auto-accessor add to it.
type FieldDecoration struct {
	// Initializers are the initializers that the decorators returned, in execution order (outer to inner).
	//ekuma:retention-policy immutable per-field decorator initializer list; lifetime matches class constructor
	Initializers []*Object
	// Extra are the initializers that the decorators added with addInitializer.
	//ekuma:retention-policy immutable per-field extra initializer list; lifetime matches class constructor
	Extra []*Object
}
