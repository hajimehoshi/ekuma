// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package parser

import (
	"slices"

	"github.com/hajimehoshi/ekuma/internal/ast"
	"github.com/hajimehoshi/ekuma/internal/poll"
)

// slab hands out values of T from shared chunks, so that the many small nodes of a syntax
// tree do not need an allocation each.
type slab[T any] struct {
	// chunk is the latest chunk, whose first used values are handed out, and next is the length
	// it was asked for.
	chunk []T
	used  int
	next  int
}

const (
	minSlabChunk = 2
	maxSlabChunk = 64
)

// newNode returns a pointer to a value of s that holds v.
func newNode[T any](poller poll.Poller, s *slab[T], v T) *T {
	n := alloc(poller, s)
	*n = v
	return n
}

// alloc returns a pointer to a zero value of s.
func alloc[T any](poller poll.Poller, s *slab[T]) *T {
	if s.used == len(s.chunk) {
		allocGrow(poller, s)
	}
	// Handing out a value changes only the count, so it stores no pointer.
	n := &s.chunk[s.used]
	s.used++
	return n
}

//go:noinline
func allocGrow[T any](poller poll.Poller, s *slab[T]) {
	// The chunks start small so that a short source does not pay for large ones.
	s.next = min(max(s.next*2, minSlabChunk), maxSlabChunk)
	poll.BeforeAllocFor[T](poller, s.next)
	// slices.Grow rounds the capacity up to what the allocation can hold.
	//ekuma:bounded-stdlib grows AST arena slab bounded by parsed source size
	s.chunk = slices.Grow([]T(nil), s.next)
	s.chunk = s.chunk[:cap(s.chunk)]
	s.used = 0
}

// nodeSlabs holds the slabs of the most frequent kinds of nodes.
type nodeSlabs struct {
	identifier slab[ast.Identifier]
	member     slab[ast.MemberExpr]
	call       slab[ast.CallExpr]
	function   slab[ast.Function]
	exprStmt   slab[ast.ExprStmt]
	assign     slab[ast.AssignExpr]
	number     slab[ast.NumberLit]
	str        slab[ast.StringLit]
	scope      slab[ast.Scope]
	ifStmt     slab[ast.IfStmt]
	varDecl    slab[ast.VarDecl]
	this       slab[ast.ThisExpr]
	binary     slab[ast.BinaryExpr]
	block      slab[ast.BlockStmt]
	logical    slab[ast.LogicalExpr]
	ret        slab[ast.ReturnStmt]
	newExpr    slab[ast.NewExpr]
	array      slab[ast.ArrayLit]
	object     slab[ast.ObjectLit]
}

// listStack holds the items of lists being parsed, whose lengths are not known in advance.
// Nested lists share it: a list starts at a mark and is taken off before the enclosing list
// continues.
type listStack[T any] struct {
	items []T
	high  int

	// chunk is the latest chunk that taken lists are copied into, whose first used elements are
	// handed out, and next is the length it was asked for.
	chunk []T
	used  int
	next  int
}

// The lengths of the first and of the longest chunks of a listStack.
const (
	minListStackChunk = 4
	maxListStackChunk = 256
)

// mark returns the position where a list that starts now begins.
func (s *listStack[T]) mark() int {
	return len(s.items)
}

func (s *listStack[T]) push(poller poll.Poller, v T) {
	if len(s.items) == cap(s.items) {
		s.items = growSlice(poller, s.items)
	}
	s.items = append(s.items, v)
	if len(s.items) > s.high {
		s.high = len(s.items)
	}
}

//go:noinline
func growSlice[T any](poller poll.Poller, s []T) []T {
	oldCap := cap(s)
	var newCap int
	if oldCap < 256 {
		newCap = max(oldCap*2, 8)
	} else {
		newCap = oldCap + oldCap/4
	}
	grown := poll.MakeSliceCap[T](poller, len(s), newCap)
	if poller != nil && newCap > poll.AllocLimit[T]() {
		poller.Poll()
	}
	poll.Copy(poller, grown, s)
	return grown
}

// take removes the items from mark on and returns them in a slice with no spare capacity, or
// nil when there are none.
func (s *listStack[T]) take(poller poll.Poller, mark int) []T {
	items := s.items[mark:]
	if mark == 0 && len(items) > maxListStackChunk && cap(s.items) <= len(items)*2 {
		list := items[:len(items):len(items)]
		s.items = nil
		s.high = 0
		return list
	}
	list := s.alloc(poller, len(items))
	if poller != nil && len(items) > poll.AllocLimit[T]() {
		poller.Poll()
	}
	poll.Copy(poller, list, items)
	// The items from mark on stay in the storage, which goes away with the parser.
	s.items = s.items[:mark]
	return list
}

// alloc returns a slice of n zero values with no spare capacity, or nil when n is 0.
func (s *listStack[T]) alloc(poller poll.Poller, n int) []T {
	if n == 0 {
		return nil
	}
	if n > len(s.chunk)-s.used {
		// The chunks start small so that a short source does not pay for large ones.
		size := min(max(s.next*2, minListStackChunk), maxListStackChunk)
		if n > size {
			return poll.MakeSlice[T](poller, n)
		}
		s.next = size
		poll.BeforeAllocFor[T](poller, size)
		// slices.Grow rounds the capacity up to what the allocation can hold.
		//ekuma:bounded-stdlib grows AST arena slab bounded by parsed source size
		s.chunk = slices.Grow([]T(nil), size)
		s.chunk = s.chunk[:cap(s.chunk)]
		s.used = 0
	}
	list := s.chunk[s.used : s.used+n : s.used+n]
	s.used += n
	return list
}
