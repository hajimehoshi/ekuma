// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"encoding/binary"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// MinElems is the number of elements that the storage of an array has room for when it is
// first allocated to add an element.
const MinElems = 4

// MaxPresizedElems is the largest length for which packed arrays presize or double their
// storage upfront.
const MaxPresizedElems = 65536

// maxPresizedBoxedElems is the largest length for which ArrayCreate allocates boxed element
// storage upfront.
const maxPresizedBoxedElems = 1024

// minShrinkElems is the capacity up to which the storage of the elements of an array is kept
// however few elements remain.
const minShrinkElems = 64

// shiftCopyElems is the length below which removing the first element of an array moves
// the other elements, so that the storage keeps its room for elements added later.
const shiftCopyElems = 32

// NewArray returns a new array with the given elements, which it may keep.
func (r *RealmPart) NewArray(elems []Value) *Object {
	if len(elems) > packElemsThreshold && elems[0].o == numberObject && allNumeric(&r.Poller, elems) {
		return r.newPackedFromValues(elems)
	}
	return newArray(r.shapes.array, elems)
}

// NewArrayUnpolled returns a new array with the given elements without polling for interruptions.
// It is intended for host APIs that do not take a context.Context and must remain statically
// poll-free.
func (r *RealmPart) NewArrayUnpolled(elems []Value) *Object {
	// Separate from NewArray so unpolled host APIs do not reach r.Poller or the packed-array scan.
	return newArray(r.shapes.array, elems)
}

func (r *RealmPart) newPackedFromValues(elems []Value) *Object {
	p := &r.Poller
	if len(elems) >= packedIntThreshold {
		ints := make([]int32, len(elems))
		for i, v := range elems {
			if i > 0 && i&(poll.Interval-1) == 0 {
				p.Poll()
			}
			iv, ok := isInt32Val(v.n)
			if !ok {
				nums := make([]float64, len(elems))
				widenInts(p, nums[:i], ints[:i])
				writeNums(p, nums[i:], elems[i:])
				return r.newPackedNumArray(nums)
			}
			ints[i] = iv
		}
		return r.newPackedIntArray(ints)
	}
	nums := make([]float64, len(elems))
	writeNums(p, nums, elems)
	return r.newPackedNumArray(nums)
}

// NewArrayOfLength returns a new array of the length n whose first elements are elems, which it
// may keep. n must not be less than len(elems).
func (r *RealmPart) NewArrayOfLength(elems []Value, n uint32) *Object {
	if int64(len(elems)) == int64(n) {
		return r.NewArray(elems)
	}
	if keptRoom(len(elems), cap(elems)) < cap(elems) {
		fitted := make([]Value, len(elems))
		Copy(&r.Poller, fitted, elems)
		elems = fitted
	}
	a := newArray(r.shapes.array, elems)
	a.length = n
	return a
}

// keptRoom returns how many elements a new array keeps room for when its storage for n elements
// has room for c.
func keptRoom(n, c int) int {
	if c > maxPresizedBoxedElems && n < c/4 {
		// The array would keep the storage of many elements that it does not have.
		return n
	}
	return c
}

// ArrayBuilder collects the elements of a new array.
type ArrayBuilder struct {
	realm *RealmPart
	room  int
	// kind tells which of ints, nums and vals holds the elements.
	kind itemsStorage
	// noPromote reports that b keeps its kind of storage: it has seen an element incompatible
	// with a narrower storage (a non-number for itemsBoxed, or a non-int32 number for
	// itemsNums), or it has taken []float64 elements that are presumed not to be all int32.
	noPromote bool
	ints      []int32
	nums      []float64
	vals      []Value
}

// growPackedCap returns the capacity for newly promoted packed numeric storage of n elements.
func growPackedCap(n int) int {
	return packedCapacity(n, n+1)
}

// NewArrayBuilder returns a builder of an array with room for n elements.
func (r *RealmPart) NewArrayBuilder(n int) ArrayBuilder {
	b := ArrayBuilder{
		realm: r,
		room:  min(n, denseSliceLimit()),
	}
	// The elements of a long array of numbers end up packed, so they are collected unboxed.
	if n >= packedIntThreshold {
		b.kind = itemsInts
	}
	return b
}

// SmallAddressSpace reports whether allocations must fit in a 32-bit address space.
const SmallAddressSpace = strconv.IntSize == 32 || runtime.GOARCH == "wasm"

// Use the same physical limit for both packed formats so any int32 array can
// widen to float64. Allow room for two float64 buffers during growth.
func denseSliceLimit() int {
	if SmallAddressSpace {
		return math.MaxInt32 / 16
	}
	return min(math.MaxInt, MaxArrayIndex+1)
}

var maxDenseValueSliceLen = int64(denseSliceLimit())

// MaxValueSliceLen returns the active maximum length for dense []Value slices.
func MaxValueSliceLen() int64 {
	return maxDenseValueSliceLen
}

// MaxCollectionEntries returns the maximum number of live entries in a keyed collection.
func MaxCollectionEntries() int {
	const maxEntries = 1 << 24
	return int(min(int64(maxEntries), MaxValueSliceLen()))
}

// MakeValues allocates a []Value slice of length n if 0 <= n <= MaxValueSliceLen.
func MakeValues(n int64) ([]Value, bool) {
	if n < 0 || n > maxDenseValueSliceLen {
		return nil, false
	}
	if n == 0 {
		return nil, true
	}
	return make([]Value, int(n)), true
}

// MakeValuesCap allocates a zero-length []Value slice with capacity n if 0 <= n <= MaxValueSliceLen.
func MakeValuesCap(n int64) ([]Value, bool) {
	if n < 0 || n > maxDenseValueSliceLen {
		return nil, false
	}
	if n == 0 {
		return nil, true
	}
	return make([]Value, 0, int(n)), true
}

// SetMaxValueSliceLen overrides the active maximum length for dense []Value slices and returns the
// previous value. It is intended for testing 32-bit slice length limits on 64-bit platforms.
func SetMaxValueSliceLen(n int64) int64 {
	prev := maxDenseValueSliceLen
	maxDenseValueSliceLen = n
	return prev
}

// AppendValue appends v to s without exceeding MaxValueSliceLen.
// It reports false and leaves s unchanged when s is already at the limit.
func AppendValue(s []Value, v Value) ([]Value, bool) {
	if len(s) < cap(s) {
		return append(s, v), true
	}
	return appendValueSlow(s, v)
}

//go:noinline
func appendValueSlow(s []Value, v Value) ([]Value, bool) {
	limit := maxDenseValueSliceLen
	n := len(s)
	if int64(n) >= limit {
		return s, false
	}
	c := int64(cap(s))
	var newCap int64
	if c == 0 {
		newCap = 8
	} else if c < 256 {
		newCap = c * 2
	} else {
		newCap = c + c/4
	}
	if newCap < int64(n)+1 {
		newCap = int64(n) + 1
	}
	if newCap > limit {
		newCap = limit
	}
	grown := make([]Value, n+1, int(newCap))
	copy(grown, s)
	grown[n] = v
	return grown, true
}

// Append adds v after the elements of b. It reports false if the elements would exceed the storage limit.
func (b *ArrayBuilder) Append(v Value) bool {
	// vals has room only while it holds the elements.
	if vals := b.vals; len(vals) < cap(vals) {
		b.vals = append(vals, v)
		return true
	}
	return b.append(v)
}

// append is Append when vals has no room.
//
//go:noinline
func (b *ArrayBuilder) append(v Value) bool {
	// ints and nums have room only while they hold the elements.
	if v.o == numberObject {
		if n := len(b.ints); n < cap(b.ints) {
			if iv, ok := isInt32Val(v.n); ok {
				b.ints = b.ints[:n+1]
				b.ints[n] = iv
				return true
			}
		} else if n := len(b.nums); n < cap(b.nums) {
			b.nums = b.nums[:n+1]
			b.nums[n] = v.n
			return true
		}
	}
	return b.appendSlow(v)
}

// appendSlow is append when neither ints nor nums has room for v.
//
//go:noinline
func (b *ArrayBuilder) appendSlow(v Value) bool {
	if max(len(b.ints), len(b.nums), len(b.vals)) >= denseSliceLimit() {
		return false
	}
	p := &b.realm.Poller
	if b.kind == itemsInts {
		if v.o == numberObject {
			if iv, ok := isInt32Val(v.n); ok {
				if cap(b.ints) == 0 {
					b.ints = make([]int32, 0, b.room)
				} else if n := len(b.ints); n >= PollChunk {
					b.ints = appendSlice(p, b.ints, []int32{iv})
					return true
				} else if n >= packedGrowthThreshold && n < MaxPresizedElems {
					grown := make([]int32, n, min(2*n, MaxPresizedElems))
					copy(grown, b.ints)
					b.ints = grown
				}
				b.ints = append(b.ints, iv)
				return true
			}
			nums := make([]float64, len(b.ints), b.growCap(cap(b.ints), len(b.ints)+1))
			widenInts(p, nums, b.ints)
			b.nums = append(nums, v.n)
			b.ints = nil
			b.kind = itemsNums
			b.noPromote = true
			return true
		}
		limit := maxDenseValueSliceLen
		if int64(len(b.ints)) >= limit {
			return false
		}
		vals := make([]Value, len(b.ints), b.growValueCap(cap(b.ints), len(b.ints)+1, limit))
		boxInts(p, vals, b.ints)
		b.vals = append(vals, v)
		b.ints = nil
		b.kind = itemsBoxed
		b.noPromote = true
		return true
	}
	if b.kind == itemsNums {
		if v.o == numberObject {
			n := len(b.nums)
			if !b.noPromote && n >= packedIntThreshold {
				if iv, ok := isInt32Val(v.n); ok {
					if ints, ok := intsOf(p, b.nums, growPackedCap(n)); ok {
						b.ints = append(ints, iv)
						b.nums = nil
						b.kind = itemsInts
						return true
					}
				}
				b.noPromote = true
			}
			if n >= PollChunk {
				b.nums = appendSlice(p, b.nums, []float64{v.n})
				return true
			}
			if n >= packedGrowthThreshold && n < MaxPresizedElems {
				grown := make([]float64, n, min(2*n, MaxPresizedElems))
				copy(grown, b.nums)
				b.nums = grown
			}
			b.nums = append(b.nums, v.n)
			return true
		}
		limit := maxDenseValueSliceLen
		if int64(len(b.nums)) >= limit {
			return false
		}
		vals := make([]Value, len(b.nums), b.growValueCap(cap(b.nums), len(b.nums)+1, limit))
		boxNums(p, vals, b.nums)
		b.vals = append(vals, v)
		b.nums = nil
		b.kind = itemsBoxed
		b.noPromote = true
		return true
	}
	if v.o != numberObject {
		b.noPromote = true
	} else if !b.noPromote && len(b.vals) >= packElemsThreshold {
		n := len(b.vals)
		switch classifyItems(p, b.vals) {
		case itemsBoxed:
			b.noPromote = true
		case itemsInts:
			if iv, ok := isInt32Val(v.n); ok {
				if n >= packedIntThreshold {
					ints := make([]int32, n, growPackedCap(n))
					writeInts(p, ints, b.vals)
					b.ints = append(ints, iv)
					b.vals = nil
					b.kind = itemsInts
					return true
				}
			} else {
				b.noPromote = true
			}
			nums := make([]float64, n, growPackedCap(n))
			writeNums(p, nums, b.vals)
			b.nums = append(nums, v.n)
			b.vals = nil
			b.kind = itemsNums
			return true
		case itemsNums:
			nums := make([]float64, n, growPackedCap(n))
			writeNums(p, nums, b.vals)
			b.nums = append(nums, v.n)
			b.vals = nil
			b.kind = itemsNums
			b.noPromote = true
			return true
		}
	}
	limit := maxDenseValueSliceLen
	n := len(b.vals)
	if int64(n) >= limit {
		return false
	}
	if cap(b.vals) == 0 {
		room := b.room
		if int64(room) > limit {
			room = int(limit)
		}
		if room < 1 {
			room = 1
		}
		b.vals = make([]Value, 0, room)
	} else if n == cap(b.vals) {
		if n >= PollChunk {
			p.Poll()
		}
		grown := make([]Value, n, b.growValueCap(cap(b.vals), n+1, limit))
		Copy(p, grown, b.vals)
		b.vals = grown
	}
	b.vals = append(b.vals, v)
	return true
}

func (b *ArrayBuilder) growCap(curCap, need int) int {
	return max(b.room, packedCapacity(curCap, need))
}

func packedCapacity(room, need int) int {
	return min(denseSliceLimit(), max(need, min(2*room, MaxPresizedElems), room+room/4))
}

func (b *ArrayBuilder) growValueCap(curCap, need int, limit int64) int {
	c := int64(curCap)
	var grown int64
	if c == 0 {
		grown = 8
	} else if c < MaxPresizedElems {
		grown = min(2*c, MaxPresizedElems)
	} else {
		grown = c + c/4
	}
	c = min(max(int64(need), int64(b.room), grown), limit)
	return int(c)
}

// AppendElementsOf appends all elements of src to b when src is an array with an own data
// property at every index below its length. It reports false and leaves b unchanged otherwise.
func (b *ArrayBuilder) AppendElementsOf(src *Object) bool {
	if src == nil || !src.elemsComplete() {
		return false
	}
	if src.ElemCount() > denseSliceLimit()-max(len(b.ints), len(b.nums), len(b.vals)) {
		return false
	}
	p := &b.realm.Poller
	if src.isPackedInts() {
		ints := *src.ints()
		if len(ints) == 0 {
			return true
		}
		return b.appendInts(ints)
	}
	if src.isPackedNums() {
		nums := *src.nums()
		if len(nums) == 0 {
			return true
		}
		return b.appendNums(nums)
	}
	elems := src.elems
	if hasHole(p, elems) {
		return false
	}
	if len(elems) == 0 {
		return true
	}
	return b.appendValues(elems)
}

func (b *ArrayBuilder) appendInts(src []int32) bool {
	p := &b.realm.Poller
	switch b.kind {
	case itemsInts:
		n := len(b.ints)
		newLen := n + len(src)
		if newLen > cap(b.ints) {
			if newLen > PollChunk {
				p.Poll()
			}
			grown := make([]int32, newLen, b.growCap(cap(b.ints), newLen))
			Copy(p, grown, b.ints)
			b.ints = grown
		} else {
			b.ints = b.ints[:newLen]
		}
		Copy(p, b.ints[n:], src)
		return true
	case itemsNums:
		if cap(b.nums) == 0 {
			b.nums = make([]float64, len(src), max(len(src), b.room))
			widenInts(p, b.nums, src)
			return true
		}
		b.nums = appendIntsToNums(p, b.nums, src)
		return true
	}
	if !b.noPromote && len(b.vals)+len(src) > packElemsThreshold {
		total := len(b.vals) + len(src)
		switch classifyItems(p, b.vals) {
		case itemsBoxed:
			b.noPromote = true
		case itemsInts:
			if total >= packedIntThreshold {
				ints := make([]int32, total, b.growCap(cap(b.vals), total))
				writeInts(p, ints, b.vals)
				Copy(p, ints[len(b.vals):], src)
				b.ints = ints
				b.vals = nil
				b.kind = itemsInts
				return true
			}
			nums := make([]float64, total, b.growCap(cap(b.vals), total))
			writeNums(p, nums, b.vals)
			widenInts(p, nums[len(b.vals):], src)
			b.nums = nums
			b.vals = nil
			b.kind = itemsNums
			return true
		case itemsNums:
			nums := make([]float64, total, b.growCap(cap(b.vals), total))
			writeNums(p, nums, b.vals)
			widenInts(p, nums[len(b.vals):], src)
			b.nums = nums
			b.vals = nil
			b.kind = itemsNums
			b.noPromote = true
			return true
		}
	}
	n := len(b.vals)
	limit := maxDenseValueSliceLen
	if int64(n)+int64(len(src)) > limit {
		return false
	}
	newLen := n + len(src)
	if newLen > cap(b.vals) {
		if newLen > PollChunk {
			p.Poll()
		}
		grown := make([]Value, newLen, b.growValueCap(cap(b.vals), newLen, limit))
		Copy(p, grown, b.vals)
		b.vals = grown
	} else {
		b.vals = b.vals[:newLen]
	}
	boxInts(p, b.vals[n:], src)
	return true
}

func (b *ArrayBuilder) appendNums(src []float64) bool {
	p := &b.realm.Poller
	switch b.kind {
	case itemsInts:
		n := len(b.ints)
		newLen := n + len(src)
		nums := make([]float64, newLen, b.growCap(cap(b.ints), newLen))
		widenInts(p, nums, b.ints)
		Copy(p, nums[n:], src)
		b.nums = nums
		b.ints = nil
		b.kind = itemsNums
		b.noPromote = true
		return true
	case itemsNums:
		if len(src) >= packedIntThreshold {
			b.noPromote = true
		}
		n := len(b.nums)
		newLen := n + len(src)
		if newLen > cap(b.nums) {
			if newLen > PollChunk {
				p.Poll()
			}
			grown := make([]float64, newLen, b.growCap(cap(b.nums), newLen))
			Copy(p, grown, b.nums)
			b.nums = grown
		} else {
			b.nums = b.nums[:newLen]
		}
		Copy(p, b.nums[n:], src)
		return true
	}
	if !b.noPromote && len(b.vals)+len(src) > packElemsThreshold {
		if allNumeric(p, b.vals) {
			total := len(b.vals) + len(src)
			nums := make([]float64, total, b.growCap(cap(b.vals), total))
			writeNums(p, nums, b.vals)
			Copy(p, nums[len(b.vals):], src)
			b.nums = nums
			b.vals = nil
			b.kind = itemsNums
			if len(src) >= packedIntThreshold {
				b.noPromote = true
			}
			return true
		}
		b.noPromote = true
	}
	n := len(b.vals)
	limit := maxDenseValueSliceLen
	if int64(n)+int64(len(src)) > limit {
		return false
	}
	newLen := n + len(src)
	if newLen > cap(b.vals) {
		if newLen > PollChunk {
			p.Poll()
		}
		grown := make([]Value, newLen, b.growValueCap(cap(b.vals), newLen, limit))
		Copy(p, grown, b.vals)
		b.vals = grown
	} else {
		b.vals = b.vals[:newLen]
	}
	boxNums(p, b.vals[n:], src)
	return true
}

func (b *ArrayBuilder) appendValues(src []Value) bool {
	p := &b.realm.Poller
	switch b.kind {
	case itemsInts:
		n := len(b.ints)
		newLen := n + len(src)
		switch classifyItems(p, src) {
		case itemsInts:
			if newLen > cap(b.ints) {
				if newLen > PollChunk {
					p.Poll()
				}
				grown := make([]int32, newLen, b.growCap(cap(b.ints), newLen))
				Copy(p, grown, b.ints)
				b.ints = grown
			} else {
				b.ints = b.ints[:newLen]
			}
			writeInts(p, b.ints[n:], src)
		case itemsNums:
			nums := make([]float64, newLen, b.growCap(cap(b.ints), newLen))
			widenInts(p, nums, b.ints)
			writeNums(p, nums[n:], src)
			b.nums = nums
			b.ints = nil
			b.kind = itemsNums
			b.noPromote = true
		default:
			limit := maxDenseValueSliceLen
			if int64(n)+int64(len(src)) > limit {
				return false
			}
			vals := make([]Value, newLen, b.growValueCap(cap(b.ints), newLen, limit))
			boxInts(p, vals, b.ints)
			Copy(p, vals[n:], src)
			b.vals = vals
			b.ints = nil
			b.kind = itemsBoxed
			b.noPromote = true
		}
		return true
	case itemsNums:
		n := len(b.nums)
		newLen := n + len(src)
		if !b.noPromote {
			switch classifyItems(p, src) {
			case itemsInts:
				if newLen > cap(b.nums) {
					if newLen > PollChunk {
						p.Poll()
					}
					grown := make([]float64, newLen, b.growCap(cap(b.nums), newLen))
					Copy(p, grown, b.nums)
					b.nums = grown
				} else {
					b.nums = b.nums[:newLen]
				}
				writeNums(p, b.nums[n:], src)
				return true
			case itemsNums:
				b.noPromote = true
				if newLen > cap(b.nums) {
					if newLen > PollChunk {
						p.Poll()
					}
					grown := make([]float64, newLen, b.growCap(cap(b.nums), newLen))
					Copy(p, grown, b.nums)
					b.nums = grown
				} else {
					b.nums = b.nums[:newLen]
				}
				writeNums(p, b.nums[n:], src)
				return true
			}
		} else if allNumeric(p, src) {
			if newLen > cap(b.nums) {
				if newLen > PollChunk {
					p.Poll()
				}
				grown := make([]float64, newLen, b.growCap(cap(b.nums), newLen))
				Copy(p, grown, b.nums)
				b.nums = grown
			} else {
				b.nums = b.nums[:newLen]
			}
			writeNums(p, b.nums[n:], src)
			return true
		}
		limit := maxDenseValueSliceLen
		if int64(n)+int64(len(src)) > limit {
			return false
		}
		vals := make([]Value, newLen, b.growValueCap(cap(b.nums), newLen, limit))
		boxNums(p, vals, b.nums)
		Copy(p, vals[n:], src)
		b.vals = vals
		b.nums = nil
		b.kind = itemsBoxed
		b.noPromote = true
		return true
	}
	if !b.noPromote && len(b.vals)+len(src) > packElemsThreshold {
		srcKind := classifyItems(p, src)
		if srcKind == itemsBoxed {
			b.noPromote = true
		} else {
			dstKind := classifyItems(p, b.vals)
			if dstKind == itemsBoxed {
				b.noPromote = true
			} else {
				total := len(b.vals) + len(src)
				if dstKind == itemsInts && srcKind == itemsInts && total >= packedIntThreshold {
					ints := make([]int32, total, b.growCap(cap(b.vals), total))
					writeInts(p, ints, b.vals)
					writeInts(p, ints[len(b.vals):], src)
					b.ints = ints
					b.vals = nil
					b.kind = itemsInts
					return true
				}
				nums := make([]float64, total, b.growCap(cap(b.vals), total))
				writeNums(p, nums, b.vals)
				writeNums(p, nums[len(b.vals):], src)
				b.nums = nums
				b.vals = nil
				b.kind = itemsNums
				if dstKind == itemsNums || srcKind == itemsNums {
					b.noPromote = true
				}
				return true
			}
		}
	}
	n := len(b.vals)
	limit := maxDenseValueSliceLen
	if int64(n)+int64(len(src)) > limit {
		return false
	}
	newLen := n + len(src)
	if newLen > cap(b.vals) {
		if newLen > PollChunk {
			p.Poll()
		}
		grown := make([]Value, newLen, b.growValueCap(cap(b.vals), newLen, limit))
		Copy(p, grown, b.vals)
		b.vals = grown
	} else {
		b.vals = b.vals[:newLen]
	}
	Copy(p, b.vals[n:], src)
	return true
}

// Array returns a new array of the length n whose first elements are the elements of b, which
// must not be used afterwards. n must not be less than the number of the elements.
func (b *ArrayBuilder) Array(n uint32) *Object {
	r := b.realm
	p := &r.Poller
	switch b.kind {
	case itemsInts:
		ints := b.ints
		if len(ints) <= packElemsThreshold && int64(len(ints)) <= maxDenseValueSliceLen {
			if len(ints) <= MaxInlineObjectValues && uint32(len(ints)) == n {
				a := r.NewArrayWithRoom(len(ints), 0)
				boxInts(p, a.elems, ints)
				return a
			}
			vals := make([]Value, len(ints))
			boxInts(p, vals, ints)
			return r.NewArrayOfLength(vals, n)
		}
		if keptRoom(len(ints), cap(ints)) < cap(ints) {
			ints = appendSlice(p, nil, ints)
		}
		a := r.newPackedIntArray(ints)
		a.length = n
		return a
	case itemsNums:
		nums := b.nums
		if len(nums) <= packElemsThreshold && int64(len(nums)) <= maxDenseValueSliceLen {
			if len(nums) <= MaxInlineObjectValues && uint32(len(nums)) == n {
				a := r.NewArrayWithRoom(len(nums), 0)
				boxNums(p, a.elems, nums)
				return a
			}
			vals := make([]Value, len(nums))
			boxNums(p, vals, nums)
			return r.NewArrayOfLength(vals, n)
		}
		if !b.noPromote && len(nums) >= packedIntThreshold {
			if ints, ok := intsOf(p, nums, len(nums)); ok {
				a := r.newPackedIntArray(ints)
				a.length = n
				return a
			}
		}
		if keptRoom(len(nums), cap(nums)) < cap(nums) {
			nums = appendSlice(p, nil, nums)
		}
		a := r.newPackedNumArray(nums)
		a.length = n
		return a
	}
	if b.noPromote && int64(len(b.vals)) == int64(n) {
		vals := b.vals
		if keptRoom(len(vals), cap(vals)) < cap(vals) {
			fitted := make([]Value, len(vals))
			Copy(p, fitted, vals)
			vals = fitted
		}
		return newArray(r.shapes.array, vals)
	}
	return r.NewArrayOfLength(b.vals, n)
}

// ArrayWithRoom is Array for an array to which elements are added later. Its storage has room for
// them unless b has few elements for its room.
func (b *ArrayBuilder) ArrayWithRoom(n uint32) *Object {
	p := &b.realm.Poller
	vals := b.vals
	switch b.kind {
	case itemsInts:
		if int64(len(b.ints)) > maxDenseValueSliceLen {
			return b.Array(n)
		}
		room := keptRoom(len(b.ints), max(cap(b.ints), b.room))
		vals = make([]Value, len(b.ints), valueRoom(len(b.ints), room))
		boxInts(p, vals, b.ints)
	case itemsNums:
		if int64(len(b.nums)) > maxDenseValueSliceLen {
			return b.Array(n)
		}
		room := keptRoom(len(b.nums), max(cap(b.nums), b.room))
		vals = make([]Value, len(b.nums), valueRoom(len(b.nums), room))
		boxNums(p, vals, b.nums)
	default:
		if cap(vals) == 0 {
			vals = make([]Value, 0, valueRoom(0, keptRoom(0, b.room)))
		}
	}
	return b.realm.NewArrayOfLength(vals, n)
}

// newArray returns a new array with the shape s and the given elements, which it keeps.
func newArray(s *Shape, elems []Value) *Object {
	return (&PropertyObject{
		kind:   KindArray,
		class:  ClassArray,
		shape:  s,
		elems:  elems,
		length: uint32(len(elems)),
	}).init()
}

func (r *RealmPart) newPackedNumArray(nums []float64) *Object {
	a := (&PropertyObject{
		kind:   KindArray,
		class:  ClassArray,
		pinned: packedNums,
		shape:  r.shapes.array,
		length: uint32(len(nums)),
	}).init()
	*a.nums() = nums
	return a
}

func (r *RealmPart) newPackedIntArray(ints []int32) *Object {
	a := (&PropertyObject{
		kind:   KindArray,
		class:  ClassArray,
		pinned: packedInts,
		shape:  r.shapes.array,
		length: uint32(len(ints)),
	}).init()
	*a.ints() = ints
	return a
}

// ArrayCreate implements ArrayCreate.
func (r *RealmPart) ArrayCreate(length uint32, proto *Object) *Object {
	var a *Object
	if length > 0 && length <= maxPresizedBoxedElems {
		// The array is usually filled up to its length afterwards.
		var elems []Value
		a, elems = newTailObjectWithStorage(int(length))
		a.kind = KindArray
		a.class = ClassArray
		a.shape = r.shapes.array
		a.initElems(elems[:0])
	} else {
		a = r.NewArray(nil)
	}
	r.SetProto(a, proto)
	a.length = length
	return a
}

// pairArray is an array of two elements together with the storage of its elements,
// so that creating one is a single allocation.
type pairArray struct {
	PropertyObject
	pair [2]Value
}

// NewArrayPair returns a new array with the elements a and b.
func (r *RealmPart) NewArrayPair(a, b Value) *Object {
	p := &pairArray{
		kind:   KindArray,
		class:  ClassArray,
		pinned: pinnedElems,
		shape:  r.shapes.array,
		length: 2,
		pair:   [2]Value{a, b},
	}
	p.elems = p.pair[:]
	return p.init()
}

// NewTemplateArray returns a new frozen array with the elements vals, which still can be given
// named properties by [Space.Add].
func (r *RealmPart) NewTemplateArray(vals []Value) *Object {
	a := r.NewArray(nil)
	for i, v := range vals {
		r.PollAtIndex(int64(i))
		r.Add(a, r.IndexName(uint32(i)), v, FlagEnumerable)
	}
	a.length = uint32(len(vals))
	a.flags |= objSparse | objFrozenLength | objNotExtensible
	return a
}

// FreezeLength makes the length of the array o read-only, or marks the private name o as one
// for a method.
func (o *Object) FreezeLength() {
	if ValidateExec && o.kind != KindArray && o.class != ClassPrivateName {
		panic("storage: FreezeLength on non-array/private-name")
	}
	o.ensureUnpacked()
	o.flags |= objFrozenLength
}

// InheritsNoIndex reports whether no prototype of o has a property with an array index, and
// looking for one runs no JavaScript. It says nothing about o itself.
func (o *Object) InheritsNoIndex() bool {
	for i, h := int64(0), o.shape.proto; h != nil; i, h = i+1, h.shape.proto {
		o.shape.space.PollAtIndex(i)
		if h.ElemCount() != 0 || h.flags&objSparse != 0 || (h.flags&objExotic != 0 && !h.IsLazyPrototype()) ||
			h.class != ClassObject && h.class != ClassArray && h.class != ClassFunction {
			return false
		}
	}
	return true
}

// HolesAreAbsent reports whether o is an array, and an array index that it does not store is
// absent from it and its prototypes, and finding that out runs no JavaScript. An array marked
// objSparse stores some indices in its shape.
func (o *Object) HolesAreAbsent() bool {
	return o.kind == KindArray && o.InheritsNoIndex()
}

// ArrayProtoPlain is [Object.InheritsNoIndex] for the objects whose prototype is %Array.prototype%,
// except that it also reports false when %Object.prototype% does not follow in the prototype chain.
func (r *RealmPart) ArrayProtoPlain() bool {
	plain := !r.protoElemsDirty
	if !plain {
		// %Array.prototype% is an array and %Object.prototype% an ordinary object from the start;
		// neither gains indexed-property behavior of its own (a lazy prototype's objExotic flag
		// affects only named properties).
		a := r.Intrinsic(IntrinsicArrayPrototype)
		o := r.Intrinsic(IntrinsicObjectPrototype)
		plain = a.shape.proto == o && o.shape.proto == nil &&
			a.ElemCount() == 0 && o.ElemCount() == 0 && (a.flags|o.flags)&objSparse == 0
	}
	if ValidateExec && plain {
		r.checkArrayProtoPlain()
	}
	return plain
}

// NewElementsPlain reports whether storing a new element in the array o defines it as an own
// data property without consulting a prototype, when o accepts it.
func (r *RealmPart) NewElementsPlain(o *Object) bool {
	return o.shape.proto == r.Intrinsic(IntrinsicArrayPrototype) && r.ArrayProtoPlain()
}

// NewObjectElementsPlain reports whether storing a new element in the plain ordinary object o
// defines it as an own data property without consulting a prototype.
func (r *RealmPart) NewObjectElementsPlain(o *Object) bool {
	if r.protoElemsDirty {
		return false
	}
	return o.shape.proto == r.Intrinsic(IntrinsicObjectPrototype)
}

// elemsComplete reports whether o is an array whose index properties are exactly those in elems
// and whose length is that of elems. There can be holes. It permits reading only.
func (o *Object) elemsComplete() bool {
	return o.kind == KindArray && int64(o.length) == int64(o.ElemCount()) && o.flags&objSparse == 0
}

// elemsChangeable reports whether o is an array whose index properties are exactly those in elems
// and that accepts changes to its elements and its length, which can be greater than that of elems.
func (o *Object) elemsChangeable() bool {
	return o.kind == KindArray && o.flags&(objSparse|objNotExtensible|objFrozenLength) == 0
}

// ElemsResizable is elemsComplete and elemsChangeable.
func (o *Object) ElemsResizable() bool {
	if o.kind != KindArray || o.flags&(objSparse|objNotExtensible|objFrozenLength) != 0 {
		return false
	}
	return int64(o.length) == int64(o.ElemCount())
}

// ElementsPlain reports whether o is an array with an own data property at every index below its length.
func (o *Object) ElementsPlain() bool {
	return o != nil && o.elemsComplete() && !o.hasHole()
}

// isDense reports whether o is an array whose elements are all present in elems
// and that accepts changes to its elements and its length.
func (o *Object) isDense() bool {
	return o.ElemsResizable() && !o.hasHole()
}

// elemsMovable reports whether moving the elements of the array o by index, holes included,
// does what moving them one by one with HasProperty, Set and DeletePropertyOrThrow does, and
// whether o accepts changes to its elements and its length.
func (o *Object) elemsMovable() bool {
	return o.ElemsResizable() && (o.isPacked() || o.InheritsNoIndex() || !o.hasHole())
}

// containsHole reports whether elems has a hole.
func containsHole(elems []Value) bool {
	if ValidateExec && len(elems) > poll.Interval {
		panic("storage: containsHole on oversized slice")
	}
	for i := range elems {
		if elems[i].IsHole() {
			return true
		}
	}
	return false
}

// Element returns the own property of o with the integer index i when reading it
// cannot run any JavaScript. It reports false when that is not known.
func Element(o *Object, i int64) (Value, bool) {
	if o.isPackedInts() {
		ints := *o.ints()
		if uint64(i) < uint64(len(ints)) {
			return Number(float64(ints[i])), true
		}
		return Value{}, false
	}
	if o.isPackedNums() {
		nums := *o.nums()
		if uint64(i) < uint64(len(nums)) {
			return Number(nums[i]), true
		}
		return Value{}, false
	}
	if i >= 0 && i < int64(len(o.elems)) {
		if e := o.elems[i]; !e.IsHole() {
			return e, true
		}
	}
	if o.class == ClassTypedArray && i >= 0 && i <= MaxArrayIndex {
		t := o.ExtState().(*TypedArray)
		if b, ok := t.ElementBytes(uint32(i)); ok {
			return o.shape.realm.ElementFromBytes(t.elemType, b)
		}
	}
	return Value{}, false
}

// SetElement stores v as the own property of o with the integer index i when Element returns
// that property and o is not a typed array, and reports whether it did. It does not store into
// boxed elements that are shared (see [sharedElems]); shared packed elements are copied first. It
// does not store what [Object.ElemOverflows] reports.
func (o *Object) SetElement(i int64, v Value) bool {
	if o.isPacked() {
		if uint64(i) < uint64(len(o.elems)) && (v.o == numberObject || o.elemsFit(int64(len(o.elems)), false)) {
			o.storeElem(uint32(i), v)
			return true
		}
		return false
	}
	if i >= 0 && i < int64(len(o.elems)) && !o.elems[i].IsHole() && o.pinned&sharedElems == 0 {
		o.elems[i] = v
		return true
	}
	return false
}

// SetDenseElements replaces all elements of the plain dense array o with vals followed by
// undefs undefined values when o is still a plain dense array whose length equals
// len(vals)+undefs. It reports false and leaves o unchanged otherwise.
func (r *RealmPart) SetDenseElements(o *Object, vals []Value, undefs int64) bool {
	if undefs < 0 || !o.isDense() || int64(len(vals))+undefs != int64(o.ElemCount()) {
		return false
	}
	p := &r.Poller
	if undefs == 0 {
		if o.isPackedInts() && classifyItems(p, vals) == itemsInts {
			writeInts(p, *o.ints(), vals)
			return true
		}
		if o.isPackedNums() && allNumeric(p, vals) {
			o.ownNums()
			writeNums(p, *o.nums(), vals)
			return true
		}
	}
	if !o.elemsFit(int64(o.ElemCount()), false) {
		return false
	}
	o.ownElems()
	Copy(p, o.elems, vals)
	Clear(p, o.elems[len(vals):])
	return true
}

// ElementCount returns how many elements the array v holds in memory, holes included, or 0
// when v is not an array.
func ElementCount(v Value) int {
	if v.o == nil || v.o.kind != KindArray {
		return 0
	}
	return v.o.ElemCount()
}

// AppendStringElements appends each code point of the string primitive v as a single-code-point
// string to the plain dense array o. It reports false without changing o when the elements of o
// with one more element per code unit of v need boxed storage for more values than
// [MaxValueSliceLen] allows.
func (r *RealmPart) AppendStringElements(o *Object, v Value) bool {
	text := v.String()
	if len(text) == 0 {
		return true
	}
	unitLen := v.StringLength()
	if !o.elemsFit(int64(len(o.elems))+int64(unitLen), false) {
		return false
	}
	o.reserveElems(unitLen)
	if v.IsASCII() {
		for i := 0; i < len(text); i++ {
			r.PollAtIndex(int64(i))
			o.pushElem(Character(text[i]))
		}
		o.length = uint32(len(o.elems))
		return true
	}
	for pos, count := 0, int64(0); pos < len(text); count++ {
		r.PollAtIndex(count)
		if b := text[pos]; b < 0x80 {
			o.pushElem(Character(b))
			pos++
			continue
		}
		_, size := wtf8.DecodeRune(text[pos:])
		o.pushElem(r.NewString(text[pos : pos+size]))
		pos += size
	}
	o.length = uint32(len(o.elems))
	return true
}

// CopyElementList copies the dense elements of o into dst when reading them cannot run any
// JavaScript. It returns the resulting slice and whether the copy succeeded.
func (r *RealmPart) CopyElementList(dst []Value, o *Object) ([]Value, bool) {
	if o == nil || !o.elemsComplete() {
		return nil, false
	}
	n := o.ElemCount()
	if int64(n) > maxDenseValueSliceLen {
		return nil, false
	}
	if o.isPackedInts() {
		ints := *o.ints()
		if n > len(ints) {
			return nil, false
		}
		dst = growValues(&r.Poller, dst[:0], n)[:n]
		boxInts(&r.Poller, dst, ints[:n])
		return dst, true
	}
	if o.isPackedNums() {
		nums := *o.nums()
		if n > len(nums) {
			return nil, false
		}
		dst = growValues(&r.Poller, dst[:0], n)[:n]
		boxNums(&r.Poller, dst, nums[:n])
		return dst, true
	}
	if hasHole(&r.Poller, o.elems) {
		return nil, false
	}
	return appendSlice(&r.Poller, dst[:0], o.elems), true
}

// ElementList returns a copy of the elements of the array o
// when reading them cannot run any JavaScript.
func (o *Object) ElementList() ([]Value, bool) {
	if o == nil || !o.elemsComplete() {
		return nil, false
	}
	if o.isPacked() {
		return o.shape.space.CopyDenseElements(o)
	}
	if int64(len(o.elems)) > maxDenseValueSliceLen {
		return nil, false
	}
	p := &o.shape.space.Poller
	if hasHole(p, o.elems) {
		return nil, false
	}
	return appendSlice(p, nil, o.elems), true
}

type arrayCtorCache struct {
	protoShape  *Shape
	ctorShape   *Shape
	ctorSlot    int32
	speciesSlot int32
}

// ArrayCtorPlain reports whether creating the result of a method for the array o
// makes a plain array, because o has the original constructor.
func (r *RealmPart) ArrayCtorPlain(o *Object) bool {
	if o.shape != r.shapes.array {
		return false
	}
	proto := r.Intrinsic(IntrinsicArrayPrototype)
	ctor := r.Intrinsic(IntrinsicArray)
	if c := &r.arrayCtor; c.protoShape == proto.shape && c.ctorShape == ctor.shape {
		// Values can change without changing either shape.
		return proto.slotAt(int(c.ctorSlot)).o == ctor &&
			ctor.slotAt(int(c.speciesSlot)).Accessor().getter == r.Intrinsic(IntrinsicArraySpeciesGetter)
	}
	c := r.LookupDataSlot(proto, r.Key(KeyConstructor))
	if c.holder == nil || c.Value().o != ctor {
		return false
	}
	p, found := ctor.getOwn(r.WellKnownSymbol(SymbolSpecies))
	if !found || p.flags&FlagAccessor == 0 || ctor.slotAt(int(p.slot)).Accessor().getter != r.Intrinsic(IntrinsicArraySpeciesGetter) {
		return false
	}
	if c.holder == proto {
		r.arrayCtor = arrayCtorCache{
			protoShape:  proto.shape,
			ctorShape:   ctor.shape,
			ctorSlot:    c.slot,
			speciesSlot: p.slot,
		}
	}
	return true
}

// AppendElement adds v at the end of the array o and returns the new length when it can do so directly.
func (r *RealmPart) AppendElement(o *Object, v Value) (uint32, bool) {
	if o.length == MaxArrayIndex+1 || !o.ElemsResizable() || !r.NewElementsPlain(o) || !o.AppendElem(v) {
		return 0, false
	}
	o.length++
	return o.length, true
}

// AppendElements is quiet.Context.AppendElements.
func (r *RealmPart) AppendElements(o *Object, vals []Value) (uint32, bool) {
	if len(vals) == 1 {
		return r.AppendElement(o, vals[0])
	}
	n := int64(o.length) + int64(len(vals))
	if n > MaxArrayIndex+1 || int64(int(n)) != n || !o.ElemsResizable() || !r.NewElementsPlain(o) {
		return 0, false
	}
	if len(vals) == 0 {
		return o.length, true
	}
	if n > maxDenseValueSliceLen && !o.elemsFit(n, allNumeric(&r.Poller, vals)) {
		return 0, false
	}
	o.touchProtoElems()
	if !o.appendNumericValues(&r.Poller, vals) {
		if o.isPacked() {
			var extra int
			if len(vals) <= PollChunk {
				extra = len(vals)
			}
			o.unpackNums(extra)
		}
		if cap(o.elems) == 0 && len(vals) < MinElems {
			o.reserveElems(MinElems)
		}
		old := o.elems
		if len(vals) > PollChunk {
			// A poll during the copy may leave references beyond the visible length.
			o.setElems(appendValues(&r.Poller, old[:len(old):len(old)], vals))
			o.leaveElems(old)
		} else {
			o.setElems(appendValues(&r.Poller, old, vals))
			if cap(o.elems) != cap(old) {
				o.leaveElems(old)
			}
		}
	}
	o.length = uint32(n)
	return o.length, true
}

// PrependElements is quiet.Context.PrependElements.
func (r *RealmPart) PrependElements(o *Object, vals []Value) (uint32, bool) {
	if !o.elemsMovable() || !r.NewElementsPlain(o) {
		return 0, false
	}
	if _, ok := checkedArrayLength(int64(o.length), len(vals)); !ok {
		return 0, false
	}
	k := len(vals)
	if k == 0 {
		return o.length, true
	}
	if total := int64(o.length) + int64(k); total > maxDenseValueSliceLen && !o.elemsFit(total, allNumeric(&r.Poller, vals)) {
		return 0, false
	}
	o.touchProtoElems()
	if o.isPackedInts() {
		switch classifyItems(&r.Poller, vals) {
		case itemsInts:
			r.spliceInts(o, 0, 0, vals)
			return o.length, true
		case itemsNums:
			o.widenIntsToNums()
			r.spliceNums(o, 0, 0, vals)
			return o.length, true
		default:
			o.unpackNums(k)
		}
	} else if o.isPackedNums() {
		if allNumeric(&r.Poller, vals) {
			r.spliceNums(o, 0, 0, vals)
			return o.length, true
		}
		o.unpackNums(k)
	}
	n := len(o.elems)
	if cap(o.elems)-n >= k && o.pinned&sharedElems == 0 && n <= PollChunk && k <= PollChunk {
		o.elems = o.elems[:n+k]
		copy(o.elems[k:], o.elems[:n])
		copy(o.elems, vals)
	} else {
		if n > PollChunk || k > PollChunk {
			r.Poll()
		}
		elems := make([]Value, n+k, valueRoom(n+k, n+k+max((n+k)/2, MinElems)))
		Copy(&r.Poller, elems[k:], o.elems)
		Copy(&r.Poller, elems, vals)
		o.leaveElems(o.elems)
		o.ownTail().elems = elems
	}
	o.length = uint32(len(o.elems))
	return o.length, true
}

// RemoveLastElement removes the last element of the array o and returns it.
// It reports false and does nothing when o needs the generic algorithm.
func (o *Object) RemoveLastElement() (Value, bool) {
	return o.removeLastElement(true)
}

// RemoveLastElementInPlace is RemoveLastElement when the array can keep its storage.
func (o *Object) RemoveLastElementInPlace() (Value, bool) {
	return o.removeLastElement(false)
}

func (o *Object) removeLastElement(resize bool) (Value, bool) {
	if !o.elemsChangeable() {
		return Value{}, false
	}
	if o.length == 0 {
		return Undefined, true
	}
	if o.isPackedInts() {
		ip := o.ints()
		ints := *ip
		if int64(o.length) != int64(len(ints)) {
			return Value{}, false
		}
		n := len(ints) - 1
		oversized := ElemsStorageOversized(n, o.ElemsStorage())
		if oversized && !resize {
			return Value{}, false
		}
		v := Number(float64(ints[n]))
		*ip = ints[:n]
		o.length = uint32(n)
		if oversized {
			o.shape.space.reallocElems(o)
		}
		return v, true
	}
	if o.isPackedNums() {
		np := o.nums()
		nums := *np
		if int64(o.length) != int64(len(nums)) {
			return Value{}, false
		}
		n := len(nums) - 1
		shared := o.pinned&sharedElems != 0
		oversized := !shared && ElemsStorageOversized(n, o.ElemsStorage())
		if !resize && (shared || oversized) {
			return Value{}, false
		}
		v := Number(nums[n])
		if shared {
			o.setSharedNums(appendSlice(&o.shape.space.Poller, nil, nums[:n]))
		} else {
			*np = nums[:n]
		}
		o.length = uint32(n)
		if oversized {
			o.shape.space.reallocElems(o)
		}
		return v, true
	}
	elems := o.elems
	if int64(o.length) != int64(len(elems)) {
		return Value{}, false
	}
	// Holes before the last element stay holes after it is removed.
	n := len(elems) - 1
	v := elems[n]
	if v.IsHole() {
		return Value{}, false
	}
	shared := o.pinned&sharedElems != 0
	oversized := !shared && ElemsStorageOversized(n, o.ElemsStorage())
	if !resize && (shared || oversized) {
		return Value{}, false
	}
	if shared {
		o.replaceElems(appendSlice(&o.shape.space.Poller, nil, elems[:n]))
	} else {
		o.removeLastElem(elems)
	}
	o.length = uint32(n)
	if oversized {
		o.shape.space.reallocElems(o)
	}
	return v, true
}

// RemoveFirstElement removes the first element of the array o and returns it.
// It reports false and does nothing when o needs the generic algorithm.
func (o *Object) RemoveFirstElement() (Value, bool) {
	return o.removeFirstElement(true)
}

// RemoveFirstElementInPlace is RemoveFirstElement when the array can keep its storage and,
// if its elements are boxed, [RealmPart.NewElementsPlain] reports true for it.
func (o *Object) RemoveFirstElementInPlace() (Value, bool) {
	return o.removeFirstElement(false)
}

func (o *Object) removeFirstElement(resize bool) (Value, bool) {
	if !o.elemsChangeable() {
		return Value{}, false
	}
	if o.length == 0 {
		return Undefined, true
	}
	if int64(o.length) != int64(o.ElemCount()) {
		return Value{}, false
	}
	if o.isPackedInts() {
		ip := o.ints()
		ints := *ip
		n := len(ints) - 1
		oversized := ElemsStorageOversized(n, o.ElemsStorage())
		if oversized && !resize {
			return Value{}, false
		}
		v := Number(float64(ints[0]))
		if n < shiftCopyElems {
			copy(ints, ints[1:])
			*ip = ints[:n]
		} else {
			o.recordShift(cap(ints))
			*ip = ints[1:]
		}
		o.length = uint32(n)
		if oversized {
			o.shape.space.reallocElems(o)
		}
		return v, true
	}
	if o.isPackedNums() {
		np := o.nums()
		nums := *np
		n := len(nums) - 1
		shared := o.pinned&sharedElems != 0
		oversized := !shared && ElemsStorageOversized(n, o.ElemsStorage())
		if !resize && (shared || oversized) {
			return Value{}, false
		}
		if shared {
			o.ownNums()
			np = o.nums()
			nums = *np
		}
		v := Number(nums[0])
		if n < shiftCopyElems {
			copy(nums, nums[1:])
			*np = nums[:n]
		} else {
			o.recordShift(cap(nums))
			*np = nums[1:]
		}
		o.length = uint32(n)
		if oversized {
			o.shape.space.reallocElems(o)
		}
		return v, true
	}
	v := o.elems[0]
	if v.IsHole() {
		return Value{}, false
	}
	shared := o.pinned&sharedElems != 0
	n := len(o.elems) - 1
	oversized := !shared && ElemsStorageOversized(n, o.ElemsStorage())
	if !resize {
		if shared || oversized {
			return Value{}, false
		}
		// Avoid walking arbitrary prototype chains or scanning elements for holes in a short kernel.
		if r := o.shape.realm; r == nil || !r.NewElementsPlain(o) {
			return Value{}, false
		}
	} else if !o.HolesAreAbsent() && o.hasHole() {
		// A hole after the first element moves with the elements when no prototype can have
		// an element.
		return Value{}, false
	}
	if shared {
		o.ownElems()
	}
	if n < shiftCopyElems {
		copy(o.elems, o.elems[1:])
		o.elems[n] = Value{}
		o.elems = o.elems[:n]
	} else {
		o.shiftElem()
	}
	o.length = uint32(n)
	if oversized {
		o.shape.space.reallocElems(o)
	}
	return v, true
}

// FillElements is quiet.Context.FillElements.
func (r *RealmPart) FillElements(o *Object, n, start, end int64, v Value) (filled, overflow bool) {
	if !o.elemsChangeable() || int64(o.length) != n {
		return false, false
	}
	// Storing past the stored elements must not skip an index.
	if start < 0 || start > int64(o.ElemCount()) || end > n || !o.HolesAreAbsent() {
		return false, false
	}
	if start >= end {
		return true, false
	}
	if end > int64(denseSliceLimit()) {
		return false, true
	}
	s, e := int(start), int(end)
	if !o.elemsFit(int64(max(e, o.ElemCount())), v.o == numberObject) {
		return false, false
	}
	if e > o.ElemCount() {
		o.touchProtoElems()
	}
	p := &r.Poller
	if v.o != numberObject {
		o.ownElems()
		r.fillBoxed(o, s, e, v)
		return true, false
	}
	switch {
	case o.isPackedInts():
		if iv, ok := isInt32Val(v.n); ok {
			fillPacked(p, o.ints(), s, e, iv)
			return true, false
		}
		o.widenIntsToNums()
	case o.isPackedNums():
		o.ownNums()
	case r.fillPacking(o, s, e, v.n):
		return true, false
	default:
		o.ownElems()
		r.fillBoxed(o, s, e, v)
		return true, false
	}
	fillPacked(p, o.nums(), s, e, v.n)
	return true, false
}

// fillPacking packs the elements of the boxed array o, as FillElements is about to store the number
// x at the indices from start up to end, when they are numbers afterwards and there are enough of
// them. Then it stores x at those indices too. It reports whether it did.
func (r *RealmPart) fillPacking(o *Object, start, end int, x float64) bool {
	elems := o.elems
	if end <= packElemsThreshold || end < len(elems) || o.flags != 0 {
		return false
	}
	p := &r.Poller
	kind := classifyItems(p, elems[:start])
	if kind == itemsBoxed {
		return false
	}
	// The new storage replaces elems only when it has every element of elems, so that an
	// interruption leaves the elements of o as they were or as the fill makes them.
	n := len(elems)
	room := filledRoom(0, max(n, min(start+poll.Interval, end)), end)
	if iv, ok := isInt32Val(x); ok && kind == itemsInts && end >= packedIntThreshold {
		ints := make([]int32, n, room)
		writeInts(p, ints, elems[:start])
		fillPacked(p, &ints, start, n, iv)
		o.packInts(ints)
		fillPacked(p, o.ints(), n, end, iv)
		return true
	}
	nums := make([]float64, n, room)
	writeNums(p, nums, elems[:start])
	fillPacked(p, &nums, start, n, x)
	o.packNums(nums)
	fillPacked(p, o.nums(), n, end, x)
	return true
}

// filledRoom returns the capacity of new storage for the elements of an array that a fill up to
// end extends, when the storage needs room for next elements and room is its current capacity.
func filledRoom(room, next, end int) int {
	if end <= MaxPresizedElems {
		return end
	}
	// Grow in steps so that an interruption can stop the fill of a long array.
	return max(next, room+min(room, end-room))
}

// fillPacked stores v at the indices from start up to end of the packed elements *s, extending *s
// when end is beyond its length. start must not be beyond the length of *s. It checks for an
// interruption between runs of poll.Interval stores, when *s covers the indices stored so far.
func fillPacked[T int32 | float64](p *Poller, s *[]T, start, end int, v T) {
	for i := start; i < end; {
		if i > start {
			p.Poll()
		}
		next := min(i+poll.Interval, end)
		elems := *s
		if next > len(elems) {
			if next > cap(elems) {
				grown := make([]T, len(elems), filledRoom(cap(elems), next, end))
				Copy(p, grown, elems)
				elems = grown
			}
			elems = elems[:next]
			*s = elems
		}
		run := elems[i:next]
		for k := range run {
			run[k] = v
		}
		i = next
	}
}

// fillBoxed is fillPacked for the boxed elements of o, which are its own.
func (r *RealmPart) fillBoxed(o *Object, start, end int, v Value) {
	for i := start; i < end; {
		if i > start {
			r.Poll()
		}
		next := min(i+poll.Interval, end)
		elems := o.elems
		if next > len(elems) {
			if next > cap(elems) {
				grown := make([]Value, len(elems), filledRoom(cap(elems), next, end))
				Copy(&r.Poller, grown, elems)
				o.setElems(grown)
				o.leaveElems(elems)
				elems = grown
			}
			elems = elems[:next]
			o.setElems(elems)
		}
		run := elems[i:next]
		for k := range run {
			run[k] = v
		}
		i = next
	}
}

func hasHole(p *Poller, s []Value) bool {
	if len(s) <= poll.Interval {
		return containsHole(s)
	}
	for base := 0; base < len(s); {
		if base > 0 {
			p.Poll()
		}
		limit := base + min(len(s)-base, poll.Interval)
		if containsHole(s[base:limit]) {
			return true
		}
		base = limit
	}
	return false
}

// CopyElementsWithin is quiet.Context.CopyElementsWithin.
func (r *RealmPart) CopyElementsWithin(o *Object, n, to, from, count int64) bool {
	if o.kind != KindArray || o.flags&objSparse != 0 || int64(o.length) != n {
		return false
	}
	if from < 0 || to < 0 || count < 0 || from+count > n || to+count > n || n > int64(o.ElemCount()) {
		return false
	}
	if count == 0 {
		return true
	}
	t, f, c := int(to), int(from), int(count)
	if o.isPackedInts() {
		if t != f {
			copySliceWithin(&r.Poller, *o.ints(), t, f, c)
		} else if c >= poll.Interval {
			r.Poll()
		}
		return true
	}
	if o.isPackedNums() {
		if t != f {
			o.ownNums()
			copySliceWithin(&r.Poller, *o.nums(), t, f, c)
		} else if c >= poll.Interval {
			r.Poll()
		}
		return true
	}
	if t < f+c && f < t+c {
		if hasHole(&r.Poller, o.elems[min(t, f):max(t, f)+c]) {
			return false
		}
	} else {
		if hasHole(&r.Poller, o.elems[f:f+c]) || hasHole(&r.Poller, o.elems[t:t+c]) {
			return false
		}
	}
	if t != f {
		o.ownElems()
		copySliceWithin(&r.Poller, o.elems, t, f, c)
	} else if c >= poll.Interval {
		r.Poll()
	}
	return true
}

// SearchElements is quiet.Context.SearchElements.
func (r *RealmPart) SearchElements(o *Object, i, end int64, target Value, sameValueZero bool) (found, next int64) {
	if o.isPackedInts() {
		return r.searchInts(*o.ints(), i, end, target)
	}
	if o.isPackedNums() {
		return r.searchNums(*o.nums(), i, end, target, sameValueZero)
	}
	// Only strings and BigInts can take long to compare.
	if t := target.o; t != nil && (t.kind == KindString && len(t.RawString()) > maxQuickCompare || t.kind == KindBigInt) {
		return r.searchElementsSlow(o, i, end, target)
	}
	eq := IsStrictlyEqual
	if sameValueZero {
		eq = SameValueZero
	}
	elems := o.elems
	// The runs between two checks for an interruption end at multiples of poll.Interval, so that
	// the checks keep their pace when the callers resume a search after a hole.
	if end < i {
		for i > end && i < int64(len(elems)) {
			stop := max(end, (i&^(poll.Interval-1))-1)
			for ; i > stop; i-- {
				e := elems[i]
				if e.IsHole() {
					return -1, i
				}
				if eq(e, target) {
					return i, i
				}
			}
			if i > end && i&(poll.Interval-1) == poll.Interval-1 {
				r.Poll()
			}
		}
		return -1, i
	}
	for i < end && i < int64(len(elems)) {
		stop := min(end, int64(len(elems)), (i|(poll.Interval-1))+1)
		for ; i < stop; i++ {
			e := elems[i]
			if e.IsHole() {
				return -1, i
			}
			if eq(e, target) {
				return i, i
			}
		}
		if i < end && i&(poll.Interval-1) == 0 {
			r.Poll()
		}
	}
	return -1, i
}

func clampSearchEnd(length int, i, end int64) int64 {
	if uint64(i) >= uint64(length) || i == end {
		return i
	}
	if end < i {
		return max(end, -1)
	}
	return min(end, int64(length))
}

func (r *RealmPart) searchNums(nums []float64, i, end int64, target Value, sameValueZero bool) (int64, int64) {
	if target.o != numberObject {
		return -1, clampSearchEnd(len(nums), i, end)
	}
	step := int64(1)
	if end < i {
		step = -1
	}
	isNaN := sameValueZero && math.IsNaN(target.n)
	for ; i != end && uint64(i) < uint64(len(nums)); i += step {
		n := nums[i]
		if n == target.n || isNaN && math.IsNaN(n) {
			return i, i
		}
		if (i+step)&(poll.Interval-1) == 0 {
			r.Poll()
		}
	}
	return -1, i
}

// searchElementsSlow is [RealmPart.SearchElements] for a target that can take long to
// compare. The target is not a number, so both comparisons are IsStrictlyEqual.
func (r *RealmPart) searchElementsSlow(o *Object, i, end int64, target Value) (found, next int64) {
	step := int64(1)
	if end < i {
		step = -1
	}
	elems := o.elems
	// Each comparison also counts as reading the element.
	n := max(comparedBytes(target), maxQuickCompare)
	var read int
	for ; i != end && i < int64(len(elems)); i += step {
		e := elems[i]
		if e.IsHole() {
			// A caller that resumes after the hole does not count what was read before it.
			r.Poll()
			return -1, i
		}
		if IsStrictlyEqual(e, target) {
			return i, i
		}
		if read += n; read >= compareBudget {
			read = 0
			r.Poll()
		}
	}
	return -1, i
}

func (r *RealmPart) searchInts(ints []int32, i, end int64, target Value) (int64, int64) {
	if target.o != numberObject {
		return -1, clampSearchEnd(len(ints), i, end)
	}
	iv := int32(target.n)
	if float64(iv) != target.n {
		return -1, clampSearchEnd(len(ints), i, end)
	}
	step := int64(1)
	if end < i {
		step = -1
	}
	for ; i != end && uint64(i) < uint64(len(ints)); i += step {
		if ints[i] == iv {
			return i, i
		}
		if (i+step)&(poll.Interval-1) == 0 {
			r.Poll()
		}
	}
	return -1, i
}

// FastResult reports the outcome of a fast-path array join or serialization.
type FastResult uint8

const (
	// FastDeclined reports that the fast path does not apply and the caller must fall back.
	FastDeclined FastResult = iota
	// FastOK reports that the fast path succeeded.
	FastOK
	// FastOverflow reports that the result would exceed [MaxStringLength] bytes.
	FastOverflow
)

// JoinStrings is quiet.Context.JoinStrings.
func (r *RealmPart) JoinStrings(o *Object, length int64, sep wtf8.String) (Value, FastResult) {
	if o.kind != KindArray || o.flags&objSparse != 0 || int64(o.length) != length || int64(o.ElemCount()) != length {
		return Value{}, FastDeclined
	}
	if !wtf8.IsASCII(sep) {
		if o.isPacked() && o.ElemCount() > 0 {
			sepMin := int64(minJoinedBytes(sep))
			count := int64(o.ElemCount())
			if sepMin*(count-1)+count > MaxStringLength {
				return Value{}, FastOverflow
			}
		}
		return Value{}, FastDeclined
	}
	if o.isPacked() {
		return r.joinPackedNumbers(o, sep)
	}
	if sep == "" && length <= poll.Interval {
		if v, ok := r.concatASCIIParts(Value{}, false, o.elems); ok {
			return v, FastOK
		}
	}
	elems := o.elems
	var n int64
	var short bool
	for i, e := range elems {
		if i > 0 {
			if n += int64(len(sep)); n > MaxStringLength {
				return Value{}, FastOverflow
			}
		}
		if e.o == nil || e.o.kind != KindString {
			return Value{}, FastDeclined
		}
		// The bits of a short string tell whether it is ASCII.
		m := len(e.o.RawString())
		short = short || m <= shortstrings.MaxBytes
		if m <= shortstrings.MaxBytes {
			if !shortstrings.IsASCII(math.Float64bits(e.n)) {
				return Value{}, FastDeclined
			}
		} else if !e.IsASCII() {
			return Value{}, FastDeclined
		}
		if n += int64(m); n > MaxStringLength {
			return Value{}, FastOverflow
		}
		if i&(poll.Interval-1) == poll.Interval-1 {
			r.Poll()
		}
	}
	if short {
		return r.joinShort(elems, sep, n), FastOK
	}
	var b strings.Builder
	b.Grow(int(min(n, poll.Interval)))
	for i, e := range elems {
		if i > 0 {
			b.WriteString(string(sep))
		}
		b.WriteString(string(e.o.String()))
		if i&(poll.Interval-1) == poll.Interval-1 {
			r.Poll()
		}
	}
	return r.NewASCIIBuilderString(&b), FastOK
}

// minJoinedBytes returns a lower bound on the WTF-8 bytes added when appending s to a non-empty
// prefix, accounting for a possible surrogate pair merge at the start of s.
func minJoinedBytes(s wtf8.String) int {
	m := len(s)
	if m >= 3 && s[0] == 0xED && s[1] >= 0xB0 {
		m -= 2
	}
	return m
}

// minJoinedStringBytes returns a lower bound on the WTF-8 bytes added when appending the string
// value v to a non-empty prefix, accounting for a possible surrogate pair merge at the start of v.
func minJoinedStringBytes(v Value) int {
	text := v.o.RawString()
	m := len(text)
	if m < 3 {
		return m
	}
	var b0, b1 byte
	switch {
	case m <= shortstrings.MaxBytes:
		data := math.Float64bits(v.n)
		b0, b1 = byte(data), byte(data>>8)
	case v.o.flags&objReversed != 0:
		b0, b1 = text[m-1], text[m-2]
	default:
		b0, b1 = text[0], text[1]
	}
	if b0 == 0xED && b1 >= 0xB0 {
		m -= 2
	}
	return m
}

// JoinWouldOverflowFrom is quiet.Context.JoinWouldOverflowFrom.
func (r *RealmPart) JoinWouldOverflowFrom(o *Object, length, start, written int64, sep wtf8.String) bool {
	if o.kind != KindArray || o.flags&objSparse != 0 || int64(o.length) != length || int64(o.ElemCount()) != length || o.isPacked() || start < 0 || start >= length {
		return false
	}
	return r.joinWouldOverflowFrom(o, int(start), written, sep)
}

// joinWouldOverflowFrom continues checking whether joining o.elems from index start with running
// lower-bound byte total n (covering elements and separators before start) is guaranteed to exceed
// MaxStringLength without observable side effects.
func (r *RealmPart) joinWouldOverflowFrom(o *Object, start int, n int64, sep wtf8.String) bool {
	elems := o.elems
	sepMin := int64(minJoinedBytes(sep))
	noInherited := o.InheritsNoIndex()
	for i := start; i < len(elems); i++ {
		if i > 0 {
			n += sepMin
			if n > MaxStringLength {
				return true
			}
		}
		e := elems[i]
		switch {
		case e.IsHole():
			if !noInherited {
				return false
			}
		case e.IsNullish():
		case e.IsNumber():
			n++
		case e.o.kind == KindString:
			n += int64(minJoinedStringBytes(e))
		case e.IsBool():
			if e.o == trueObject {
				n += 4
			} else {
				n += 5
			}
		case e.o.kind == KindBigInt:
			n++
		default:
			// Objects may run user code via ToString and Symbols throw TypeError.
			return false
		}
		if n > MaxStringLength {
			return true
		}
		if i&(poll.Interval-1) == poll.Interval-1 {
			r.Poll()
		}
	}
	return false
}

// joinPackedNumbers joins a packed numeric array with the ASCII separator sep when the result
// fits in MaxStringLength bytes.
func (r *RealmPart) joinPackedNumbers(o *Object, sep wtf8.String) (Value, FastResult) {
	n := o.ElemCount()
	if n == 0 {
		return r.NewString(""), FastOK
	}
	sepLen := len(sep)
	sepBytes := int64(sepLen) * int64(n-1)
	if sepBytes+int64(n) > MaxStringLength {
		return Value{}, FastOverflow
	}
	var b strings.Builder
	est := int64(n)*4 + sepBytes
	b.Grow(int(min(est, poll.Interval)))
	var buf [32]byte
	if o.isPackedInts() {
		ints := *o.ints()
		for i, v := range ints {
			if i > 0 {
				if int64(b.Len())+int64(sepLen) > MaxStringLength {
					return Value{}, FastOverflow
				}
				b.WriteString(string(sep))
			}
			s := strconv.AppendInt(buf[:0], int64(v), 10)
			if int64(b.Len())+int64(len(s)) > MaxStringLength {
				return Value{}, FastOverflow
			}
			b.Write(s)
			if i&(poll.Interval-1) == poll.Interval-1 {
				r.Poll()
			}
		}
		return r.NewASCIIBuilderString(&b), FastOK
	}
	nums := *o.nums()
	for i, v := range nums {
		if i > 0 {
			if int64(b.Len())+int64(sepLen) > MaxStringLength {
				return Value{}, FastOverflow
			}
			b.WriteString(string(sep))
		}
		s := numconv.AppendNumber(buf[:0], v)
		if int64(b.Len())+int64(len(s)) > MaxStringLength {
			return Value{}, FastOverflow
		}
		b.Write(s)
		if i&(poll.Interval-1) == poll.Interval-1 {
			r.Poll()
		}
	}
	return r.NewASCIIBuilderString(&b), FastOK
}

// AppendPackedJSONNumbers is quiet.Context.AppendPackedJSONNumbers.
func (r *RealmPart) AppendPackedJSONNumbers(dst []byte, o *Object, n int64) ([]byte, FastResult) {
	return r.appendPackedJSONNumbers(dst, o, n, MaxStringLength)
}

func (r *RealmPart) appendPackedJSONNumbers(dst []byte, o *Object, n int64, maxLen int) ([]byte, FastResult) {
	if !o.isPacked() || int64(o.ElemCount()) != n {
		return dst, FastDeclined
	}
	if n == 0 {
		return dst, FastOK
	}
	if int64(len(dst))+2*n-1 > int64(maxLen) {
		return dst, FastOverflow
	}
	est := n * 4
	if n > PollChunk {
		est = min(est, 65536)
	}
	est = min(est, int64(maxLen)-int64(len(dst))+1)
	if int64(cap(dst)-len(dst)) < est {
		dst = slices.Grow(dst, int(est))
	}
	if o.isPackedInts() {
		ints := *o.ints()
		for i, v := range ints {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = strconv.AppendInt(dst, int64(v), 10)
			if len(dst) > maxLen {
				return dst, FastOverflow
			}
			if i&(poll.Interval-1) == poll.Interval-1 {
				r.Poll()
			}
		}
		return dst, FastOK
	}
	nums := *o.nums()
	for i, v := range nums {
		if i > 0 {
			dst = append(dst, ',')
		}
		if v-v != 0 { // NaN or ±Inf
			dst = append(dst, "null"...)
		} else {
			dst = numconv.AppendNumber(dst, v)
		}
		if len(dst) > maxLen {
			return dst, FastOverflow
		}
		if i&(poll.Interval-1) == poll.Interval-1 {
			r.Poll()
		}
	}
	return dst, FastOK
}

// joinShort is JoinStrings for elements some of which are short strings. n is the byte length
// of the result.
func (r *RealmPart) joinShort(elems []Value, sep wtf8.String, n int64) Value {
	var w joinWriter
	w.sb.Grow(int(n))
	var sepData uint64
	if len(sep) <= shortstrings.MaxBytes {
		sepData = shortstrings.Pack(sep)
	}
	for i, e := range elems {
		if i > 0 && len(sep) > 0 {
			if len(sep) <= shortstrings.MaxBytes {
				w.writePacked(sepData, len(sep))
			} else {
				if w.k > 0 {
					w.flush()
				}
				w.sb.WriteString(string(sep))
			}
		}
		if m := len(e.o.RawString()); m <= shortstrings.MaxBytes {
			w.writePacked(math.Float64bits(e.n), m)
		} else {
			if w.k > 0 {
				w.flush()
			}
			w.sb.WriteString(string(e.o.String()))
		}
		if i&(poll.Interval-1) == poll.Interval-1 {
			r.Poll()
		}
	}
	w.flush()
	return r.NewASCIIBuilderString(&w.sb)
}

// joinChunk is the number of bytes of packed strings that a joinWriter collects before it
// writes them to its builder.
const joinChunk = 128

// joinWriter writes the parts of a join to sb, collecting packed strings in chunk. A longer part
// goes to sb after a flush of chunk.
type joinWriter struct {
	sb strings.Builder

	// k is the number of bytes in chunk. It stays below joinChunk between writes, so that a
	// packed string's eight bytes always fit.
	k     int
	chunk [joinChunk + shortstrings.MaxBytes]byte
}

// writePacked writes the packed string data whose byte length is n.
func (w *joinWriter) writePacked(data uint64, n int) {
	binary.LittleEndian.PutUint64(w.chunk[w.k:], data)
	w.k += n
	if w.k >= joinChunk {
		w.flush()
	}
}

// flush writes the collected bytes to sb.
func (w *joinWriter) flush() {
	w.sb.Write(w.chunk[:w.k])
	w.k = 0
}

// ReverseElements is quiet.Context.ReverseElements.
func (r *RealmPart) ReverseElements(o *Object) bool {
	if !o.isDense() {
		return false
	}
	if o.isPackedInts() {
		ints := *o.ints()
		for i, j := 0, len(ints)-1; i < j; i, j = i+1, j-1 {
			r.PollAtIndex(int64(i))
			ints[i], ints[j] = ints[j], ints[i]
		}
		return true
	}
	if o.isPackedNums() {
		if len(*o.nums()) > 1 {
			o.ownNums()
		}
		nums := *o.nums()
		for i, j := 0, len(nums)-1; i < j; i, j = i+1, j-1 {
			r.PollAtIndex(int64(i))
			nums[i], nums[j] = nums[j], nums[i]
		}
		return true
	}
	o.ownElems()
	for i, j := 0, len(o.elems)-1; i < j; i, j = i+1, j-1 {
		r.PollAtIndex(int64(i))
		o.elems[i], o.elems[j] = o.elems[j], o.elems[i]
	}
	return true
}

// CopyElementRange is quiet.Context.CopyElementRange.
func (r *RealmPart) CopyElementRange(o *Object, start, end int64) (*Object, bool) {
	if !o.elemsComplete() || start < 0 || end > int64(o.ElemCount()) || !r.ArrayCtorPlain(o) {
		return nil, false
	}
	if start >= end {
		return r.NewArray(nil), true
	}
	if o.isPackedInts() {
		src := (*o.ints())[start:end]
		if len(src) <= MaxInlineObjectValues && int64(len(src)) <= maxDenseValueSliceLen {
			a := r.NewArrayWithRoom(len(src), 0)
			boxInts(&r.Poller, a.elems, src)
			return a, true
		}
		return r.newPackedIntArray(appendSlice(&r.Poller, nil, src)), true
	}
	if o.isPackedNums() {
		src := (*o.nums())[start:end]
		if len(src) <= MaxInlineObjectValues && int64(len(src)) <= maxDenseValueSliceLen {
			a := r.NewArrayWithRoom(len(src), 0)
			boxNums(&r.Poller, a.elems, src)
			return a, true
		}
		return r.newPackedNumArray(appendSlice(&r.Poller, nil, src)), true
	}
	elems := o.elems[start:end]
	if hasHole(&r.Poller, elems) {
		return nil, false
	}
	if len(elems) <= MaxInlineObjectValues {
		return r.NewArrayCopy(elems), true
	}
	return r.NewArray(appendSlice(&r.Poller, nil, elems)), true
}

// CopyElementsReversed is quiet.Context.CopyElementsReversed.
func (r *RealmPart) CopyElementsReversed(o *Object) (*Object, bool) {
	if !o.elemsComplete() {
		return nil, false
	}
	n := o.ElemCount()
	if n == 0 {
		return r.NewArray(nil), true
	}
	if o.isPackedInts() {
		ints := *o.ints()
		if n <= MaxInlineObjectValues && int64(n) <= maxDenseValueSliceLen {
			a := r.NewArrayWithRoom(n, 0)
			dst := a.elems
			for i := range dst {
				dst[i] = Number(float64(ints[n-1-i]))
			}
			return a, true
		}
		return r.newPackedIntArray(reversed(&r.Poller, ints)), true
	}
	if o.isPackedNums() {
		nums := *o.nums()
		if n <= MaxInlineObjectValues && int64(n) <= maxDenseValueSliceLen {
			a := r.NewArrayWithRoom(n, 0)
			dst := a.elems
			for i := range dst {
				dst[i] = Number(nums[n-1-i])
			}
			return a, true
		}
		return r.newPackedNumArray(reversed(&r.Poller, nums)), true
	}
	if n <= MaxInlineObjectValues {
		elems := o.elems
		if containsHole(elems) {
			return nil, false
		}
		a := r.NewArrayWithRoom(n, 0)
		dst := a.elems
		for i := range dst {
			dst[i] = elems[n-1-i]
		}
		return a, true
	}
	return nil, false
}

// reversedPolled returns a copy of s in reverse order, checking for an interruption while it
// copies many elements.
func reversed[T int32 | float64](p *Poller, s []T) []T {
	n := len(s)
	dst := make([]T, n)
	for base := 0; base < n; base += poll.Interval {
		if base > 0 {
			p.Poll()
		}
		run := dst[base:min(base+poll.Interval, n)]
		for i := range run {
			run[i] = s[n-1-base-i]
		}
	}
	return dst
}

// CopyElementsSpliced is quiet.Context.CopyElementsSpliced.
func (r *RealmPart) CopyElementsSpliced(o *Object, n, start, skip int64, items []Value) (*Object, bool) {
	if !o.elemsComplete() || int64(o.length) != n || start < 0 || skip < 0 || start+skip > n {
		return nil, false
	}
	newLen := n - skip + int64(len(items))
	if newLen < 0 || newLen > int64(denseSliceLimit()) {
		return nil, false
	}
	if newLen == 0 {
		return r.NewArray(nil), true
	}
	p := &r.Poller
	if newLen <= MaxInlineObjectValues && newLen <= maxDenseValueSliceLen {
		s, rest := int(start), int(start+skip)
		if o.isPackedInts() {
			src := *o.ints()
			a := r.NewArrayWithRoom(int(newLen), 0)
			dst := a.elems
			boxInts(p, dst[:s], src[:s])
			copy(dst[s:], items)
			boxInts(p, dst[s+len(items):], src[rest:])
			return a, true
		}
		if o.isPackedNums() {
			src := *o.nums()
			a := r.NewArrayWithRoom(int(newLen), 0)
			dst := a.elems
			boxNums(p, dst[:s], src[:s])
			copy(dst[s:], items)
			boxNums(p, dst[s+len(items):], src[rest:])
			return a, true
		}
		elems := o.elems
		if containsHole(elems[:s]) || containsHole(elems[rest:]) {
			return nil, false
		}
		a := r.NewArrayWithRoom(int(newLen), 0)
		dst := a.elems
		copy(dst[:s], elems[:s])
		copy(dst[s:], items)
		copy(dst[s+len(items):], elems[rest:])
		return a, true
	}
	if !o.isPacked() {
		return nil, false
	}
	kind := classifyItems(p, items)
	if kind == itemsBoxed {
		return nil, false
	}
	if n >= poll.Interval || newLen >= poll.Interval {
		p.Poll()
	}
	s, rest := int(start), int(start+skip)
	if o.isPackedInts() {
		src := *o.ints()
		if kind == itemsInts {
			ints := make([]int32, newLen)
			Copy(p, ints, src[:s])
			writeInts(p, ints[s:], items)
			Copy(p, ints[s+len(items):], src[rest:])
			return r.newPackedIntArray(ints), true
		}
		nums := make([]float64, newLen)
		widenInts(p, nums, src[:s])
		writeNums(p, nums[s:], items)
		widenInts(p, nums[s+len(items):], src[rest:])
		return r.newPackedNumArray(nums), true
	}
	src := *o.nums()
	nums := make([]float64, newLen)
	Copy(p, nums, src[:s])
	writeNums(p, nums[s:], items)
	Copy(p, nums[s+len(items):], src[rest:])
	return r.newPackedNumArray(nums), true
}

// SpliceElements is quiet.Context.SpliceElements.
func (r *RealmPart) SpliceElements(o *Object, length, start, del int64, items []Value) (*Object, bool) {
	if length != int64(o.ElemCount()) || start < 0 || start > length || del < 0 || del > length-start {
		return nil, false
	}
	n := length - del + int64(len(items))
	if n > MaxArrayIndex+1 || int64(int(n)) != n {
		return nil, false
	}
	if !o.elemsMovable() || !r.ArrayCtorPlain(o) || !r.ArrayProtoPlain() {
		return nil, false
	}
	// Boxing the elements holds the old ones and then the new ones.
	if m := max(n, length); m > maxDenseValueSliceLen && !o.elemsFit(m, allNumeric(&r.Poller, items)) {
		return nil, false
	}
	if len(items) != 0 {
		o.touchProtoElems()
	}
	if o.isPackedInts() {
		kind := classifyItems(&r.Poller, items)
		var removed *Object
		switch {
		case del == 0:
			removed = r.NewArray(nil)
		case del <= MaxInlineObjectValues:
			removed = r.NewArrayWithRoom(int(del), 0)
			boxInts(&r.Poller, removed.elems, (*o.ints())[start:start+del])
		default:
			removed = r.newPackedIntArray(appendSlice(&r.Poller, nil, (*o.ints())[start:start+del]))
		}
		switch kind {
		case itemsInts:
			r.spliceInts(o, int(start), int(del), items)
		case itemsNums:
			o.widenIntsToNums()
			r.spliceNums(o, int(start), int(del), items)
		default:
			o.unpackNums(max(len(items)-int(del), 0))
			r.spliceBoxed(o, int(start), int(del), items)
		}
		return removed, true
	}
	if o.isPackedNums() {
		numeric := allNumeric(&r.Poller, items)
		var removed *Object
		switch {
		case del == 0:
			removed = r.NewArray(nil)
		case del <= MaxInlineObjectValues:
			removed = r.NewArrayWithRoom(int(del), 0)
			boxNums(&r.Poller, removed.elems, (*o.nums())[start:start+del])
		default:
			removed = r.newPackedNumArray(appendSlice(&r.Poller, nil, (*o.nums())[start:start+del]))
		}
		if numeric {
			r.spliceNums(o, int(start), int(del), items)
		} else {
			o.unpackNums(max(len(items)-int(del), 0))
			r.spliceBoxed(o, int(start), int(del), items)
		}
		return removed, true
	}
	var removed *Object
	switch {
	case del == 0:
		removed = r.NewArray(nil)
	case del <= MaxInlineObjectValues:
		removed = r.NewArrayCopy(o.elems[start : start+del])
	default:
		removed = r.NewArray(appendSlice(&r.Poller, nil, o.elems[start:start+del]))
	}
	r.spliceBoxed(o, int(start), int(del), items)
	return removed, true
}

func (r *RealmPart) spliceInts(o *Object, start, del int, items []Value) {
	ip := o.ints()
	ints := *ip
	end, newEnd := start+del, start+len(items)
	tail := ints[end:]
	newLen := newEnd + len(tail)
	// Stage long edits in separate storage so a poll cannot interrupt an in-place move.
	if newLen > cap(ints) || (end != newEnd && len(tail) > PollChunk) || len(items) > poll.Interval {
		room := cap(ints)
		if newLen > room {
			room += room / 4
		}
		if ElemsStorageOversized(newLen, room) {
			room = max(2*newLen, MinElems)
		}
		grown := make([]int32, newLen, min(denseSliceLimit(), max(newLen, room)))
		Copy(&r.Poller, grown[:start], ints[:start])
		Copy(&r.Poller, grown[newEnd:], tail)
		writeInts(&r.Poller, grown[start:newEnd], items)
		ints = grown
		o.clearShiftedElems()
	} else {
		ints = ints[:max(len(ints), newLen)]
		if end != newEnd {
			copy(ints[newEnd:], tail)
		}
		writeInts(&r.Poller, ints[start:newEnd], items)
	}
	*ip = ints[:newLen]
	o.length = uint32(newLen)
	if o.elemsOversized() {
		r.reallocElems(o)
	}
}

func (r *RealmPart) spliceNums(o *Object, start, del int, items []Value) {
	o.ownNums()
	np := o.nums()
	nums := *np
	end, newEnd := start+del, start+len(items)
	tail := nums[end:]
	newLen := newEnd + len(tail)
	// Stage long edits in separate storage so a poll cannot interrupt an in-place move.
	if newLen > cap(nums) || (end != newEnd && len(tail) > PollChunk) || len(items) > poll.Interval {
		room := cap(nums)
		if newLen > room {
			room += room / 4
		}
		if ElemsStorageOversized(newLen, room) {
			room = max(2*newLen, MinElems)
		}
		grown := make([]float64, newLen, min(denseSliceLimit(), max(newLen, room)))
		Copy(&r.Poller, grown[:start], nums[:start])
		Copy(&r.Poller, grown[newEnd:], tail)
		writeNums(&r.Poller, grown[start:newEnd], items)
		nums = grown
		o.clearShiftedElems()
	} else {
		nums = nums[:max(len(nums), newLen)]
		if end != newEnd {
			copy(nums[newEnd:], tail)
		}
		writeNums(&r.Poller, nums[start:newEnd], items)
	}
	*np = nums[:newLen]
	o.length = uint32(newLen)
	if o.elemsOversized() {
		r.reallocElems(o)
	}
}

func (r *RealmPart) spliceBoxed(o *Object, start, del int, items []Value) {
	n, k := len(o.elems), len(items)
	newLen := n - del + k
	o.ownElems()
	elems := o.elems
	// Stage long edits in separate storage so a poll cannot interrupt an in-place move.
	if newLen > cap(elems) || (del != k && n-start-del > PollChunk) || k > PollChunk {
		room := cap(elems)
		if newLen > room {
			room += room / 4
		}
		if ElemsStorageOversized(newLen, room) {
			room = max(2*newLen, MinElems)
		}
		grown := make([]Value, newLen, valueRoom(newLen, max(newLen, room)))
		Copy(&r.Poller, grown[:start], elems[:start])
		Copy(&r.Poller, grown[start+k:], elems[start+del:n])
		Copy(&r.Poller, grown[start:start+k], items)
		o.setElems(grown)
		o.leaveElems(elems)
	} else {
		elems = elems[:max(n, newLen)]
		copy(elems[start+k:], elems[start+del:n])
		copy(elems[start:], items)
		// The storage that the elements keep still holds the values past the new length.
		if tail := elems[newLen:]; len(tail) == 1 {
			clearLeft(&tail[0])
		} else {
			Clear(&r.Poller, tail)
		}
		o.elems = elems[:newLen]
	}
	o.length = uint32(newLen)
	if o.elemsOversized() {
		r.reallocElems(o)
	}
}

// ReserveElementsForIteration gives dst room to collect the elements of src, unless the elements
// of dst are packed.
func (r *RealmPart) ReserveElementsForIteration(dst, src *Object) {
	if dst.isPacked() {
		// Appending grows the numeric storage or unpacks it according to the values read.
		return
	}
	// The elements cannot use room past MaxValueSliceLen.
	if n := valueRoom(dst.ElemCount(), dst.ElemCount()+src.ElemCount()) - dst.ElemCount(); n > 0 {
		dst.reserveElems(n)
	}
}

// AppendElementsOf is quiet.Context.AppendElementsOf.
func (r *RealmPart) AppendElementsOf(dst *Object, n int64, src *Object) bool {
	if !dst.ElemsResizable() || int64(dst.length) != n || dst.shape != r.shapes.array {
		return false
	}
	if src.isPackedInts() && src.elemsComplete() {
		ints := *src.ints()
		total, ok := checkedArrayLength(n, len(ints))
		if !ok {
			return false
		}
		if len(ints) == 0 {
			return true
		}
		dst.touchProtoElems()
		if dst.isPackedInts() {
			dp := dst.ints()
			*dp = appendSlice(&r.Poller, *dp, ints)
			dst.length = total
			return true
		}
		if dst.isPackedNums() {
			dst.ownNums()
			dp := dst.nums()
			*dp = appendIntsToNums(&r.Poller, *dp, ints)
			dst.length = total
			return true
		}
		if dst.flags == 0 && dst.pinned&sharedElems == 0 {
			if n == 0 {
				dst.packInts(appendSlice(&r.Poller, nil, ints))
				dst.length = total
				return true
			}
			elems := dst.elems
			switch classifyItems(&r.Poller, elems) {
			case itemsInts:
				if int(total) >= packedIntThreshold {
					packed := make([]int32, int(total))
					writeInts(&r.Poller, packed, elems)
					Copy(&r.Poller, packed[len(elems):], ints)
					dst.packInts(packed)
					dst.length = total
					return true
				}
				packed := newPackedNums(int(total))
				writeNums(&r.Poller, packed, elems)
				widenInts(&r.Poller, packed[len(elems):], ints)
				dst.packNums(packed)
				dst.length = total
				return true
			case itemsNums:
				packed := newPackedNums(int(total))
				writeNums(&r.Poller, packed, elems)
				widenInts(&r.Poller, packed[len(elems):], ints)
				dst.packNums(packed)
				dst.length = total
				return true
			}
		}
		if int64(total) > maxDenseValueSliceLen {
			return false
		}
		old := dst.elems
		oldLen := len(old)
		reallocated := int(total) > cap(old) || dst.pinned&sharedElems != 0
		var elems []Value
		if reallocated {
			room := valueRoom(int(total), max(cap(old)+cap(old)/4, MinElems))
			elems = make([]Value, int(total), room)
			Copy(&r.Poller, elems, old)
			boxInts(&r.Poller, elems[oldLen:], ints)
		} else {
			elems = old[:int(total)]
			spare := spareWrite{
				elems: old,
			}
			defer spare.release()
			boxInts(&r.Poller, elems[oldLen:], ints)
			spare.done = true
		}
		dst.setElems(elems)
		if reallocated {
			dst.leaveElems(old)
		}
		dst.length = total
		return true
	}
	if src.isPackedNums() && src.elemsComplete() {
		nums := *src.nums()
		total, ok := checkedArrayLength(n, len(nums))
		if !ok {
			return false
		}
		if len(nums) == 0 {
			return true
		}
		dst.touchProtoElems()
		if dst.isPackedInts() {
			dst.widenIntsToNums()
		}
		if dst.isPackedNums() {
			dst.ownNums()
			dp := dst.nums()
			*dp = appendSlice(&r.Poller, *dp, nums)
			dst.length = total
			return true
		}
		if dst.flags == 0 && dst.pinned&sharedElems == 0 {
			if n == 0 {
				dst.packNums(appendSlice(&r.Poller, nil, nums))
				dst.length = total
				return true
			}
			elems := dst.elems
			if allNumeric(&r.Poller, elems) {
				packed := newPackedNums(int(total))
				writeNums(&r.Poller, packed, elems)
				Copy(&r.Poller, packed[len(elems):], nums)
				dst.packNums(packed)
				dst.length = total
				return true
			}
		}
		if int64(total) > maxDenseValueSliceLen {
			return false
		}
		old := dst.elems
		oldLen := len(old)
		reallocated := int(total) > cap(old) || dst.pinned&sharedElems != 0
		var elems []Value
		if reallocated {
			room := valueRoom(int(total), max(cap(old)+cap(old)/4, MinElems))
			elems = make([]Value, int(total), room)
			Copy(&r.Poller, elems, old)
			boxNums(&r.Poller, elems[oldLen:], nums)
		} else {
			elems = old[:int(total)]
			spare := spareWrite{
				elems: old,
			}
			defer spare.release()
			boxNums(&r.Poller, elems[oldLen:], nums)
			spare.done = true
		}
		dst.setElems(elems)
		if reallocated {
			dst.leaveElems(old)
		}
		dst.length = total
		return true
	}
	if !src.elemsComplete() || src.isPacked() {
		return false
	}
	elems := src.elems
	if hasHole(&r.Poller, elems) {
		return false
	}
	total, ok := checkedArrayLength(n, len(elems))
	if !ok {
		return false
	}
	if len(elems) == 0 {
		return true
	}
	dst.touchProtoElems()
	if dst.isPacked() && dst.appendNumericValues(&r.Poller, elems) {
		dst.length = total
		return true
	}
	if int64(total) > maxDenseValueSliceLen {
		return false
	}
	dst.ensureUnpacked()
	old := dst.elems
	spare := spareWrite{
		elems: old,
	}
	defer spare.release()
	dst.ownTail().elems = appendValues(&r.Poller, old, elems)
	spare.done = true
	if cap(dst.elems) != cap(old) {
		dst.leaveElems(old)
	}
	dst.length = total
	return true
}

// spareWrite guards a write into the storage of elems past its length.
type spareWrite struct {
	elems []Value

	// done reports whether the write has finished.
	done bool
}

// release zeroes the storage past the length of the elements unless the write has finished, so
// that an interruption leaves no values there.
func (w *spareWrite) release() {
	if !w.done {
		clear(w.elems[len(w.elems):cap(w.elems)])
	}
}

// SkipHoles is quiet.Context.SkipHoles.
func (r *RealmPart) SkipHoles(o *Object, i, end int64) int64 {
	if i < 0 || i >= end {
		return i
	}
	if o.isPacked() {
		if i < int64(len(o.elems)) {
			return i
		}
	} else if i < int64(len(o.elems)) && !o.elems[i].IsHole() {
		return i
	}
	// The callers check for an interruption only at some of the elements, which holes may separate,
	// and the prototype chain can be long.
	if r.interruptFlag.Load() {
		r.Poll()
	}
	if !o.HolesAreAbsent() {
		return i
	}
	if o.flags&objSparse != 0 {
		// The elements are looked at only up to the next index in the shape, so that a walk over
		// those indices looks at each element once.
		idxs := r.sparseIndices.list(o)
		if p, _ := slices.BinarySearch(idxs, uint32(i)); p < len(idxs) {
			end = min(end, int64(idxs[p]))
		}
	}
	if o.isPacked() {
		return end
	}
	elems := o.elems
	j, n := end, min(end, int64(len(elems)))
	if stop := i + poll.Interval; n > stop {
		// The caller continues from there.
		j, n = stop, stop
	}
	for k := i; k < n; k++ {
		if !elems[k].IsHole() {
			return k
		}
	}
	return j
}

// SkipHolesBackward is quiet.Context.SkipHolesBackward.
func (r *RealmPart) SkipHolesBackward(o *Object, i, end int64) int64 {
	if i <= end || i < 0 || i > MaxArrayIndex {
		return i
	}
	if o.isPacked() {
		if i < int64(len(o.elems)) {
			return i
		}
	} else if i < int64(len(o.elems)) && !o.elems[i].IsHole() {
		return i
	}
	// See [RealmPart.SkipHoles].
	if r.interruptFlag.Load() {
		r.Poll()
	}
	if !o.HolesAreAbsent() {
		return i
	}
	if o.flags&objSparse != 0 {
		// The elements are looked at only down to the next index in the shape, as in SkipHoles.
		idxs := r.sparseIndices.list(o)
		p, found := slices.BinarySearch(idxs, uint32(i))
		if found {
			p++
		}
		if p > 0 {
			end = max(end, int64(idxs[p-1]))
		}
	}
	if o.isPacked() {
		return max(end, int64(len(o.elems))-1)
	}
	elems := o.elems
	k := min(i, int64(len(elems))-1)
	j := max(end, k-poll.Interval, -1)
	for ; k > j; k-- {
		if !elems[k].IsHole() {
			return k
		}
	}
	return j
}

// ElemCount returns how many elements o holds in memory, holes included.
func (o *Object) ElemCount() int {
	return len(o.elems)
}

// ElemRoom returns how many elements the storage of the elements of o has room for.
func (o *Object) ElemRoom() int {
	return cap(o.elems)
}

// ElementAt returns the element i of o, and reports whether o holds it.
func (o *Object) ElementAt(i uint32) (Value, bool) {
	if o.isPackedInts() {
		ints := *o.ints()
		if uint(i) < uint(len(ints)) {
			return Number(float64(ints[i])), true
		}
		return Value{}, false
	}
	if o.isPackedNums() {
		nums := *o.nums()
		if uint(i) < uint(len(nums)) {
			return Number(nums[i]), true
		}
		return Value{}, false
	}
	if int64(i) < int64(len(o.elems)) {
		if e := o.elems[i]; !e.IsHole() {
			return e, true
		}
	}
	return Value{}, false
}

// HasElementAt reports whether o, which must have property storage, holds the element i.
func (o *Object) HasElementAt(i uint32) bool {
	if o.isPacked() {
		return uint(i) < uint(len(o.elems))
	}
	return int64(i) < int64(len(o.elems)) && !o.elems[i].IsHole()
}

// StoreElement stores v, which can be a hole, as the element i of o. HasElementAt must report true
// for i.
func (o *Object) StoreElement(i uint32, v Value) {
	if ValidateExec && !o.HasElementAt(i) {
		panic("storage: StoreElement of an element that does not exist")
	}
	o.storeElem(i, v)
}

func (o *Object) storeElem(i uint32, v Value) {
	if o.isPackedInts() && v.o == numberObject {
		if iv, ok := isInt32Val(v.n); ok {
			(*o.ints())[i] = iv
			return
		}
		o.widenIntsToNums()
		(*o.nums())[i] = v.n
		return
	}
	if o.isPackedNums() && v.o == numberObject {
		o.ownNums()
		(*o.nums())[i] = v.n
		return
	}
	o.ownElems()
	o.elems[i] = v
}

// HasElement reports whether o holds an element, checking for an interruption while it looks at
// many.
func (o *Object) HasElement() bool {
	if o.isPacked() {
		return len(o.elems) != 0
	}
	for i, e := range o.elems {
		if !e.IsHole() {
			return true
		}
		if i%poll.Interval == poll.Interval-1 {
			o.shape.space.Poll()
		}
	}
	return false
}

// hasHole reports whether one of the elements of o is a hole.
func (o *Object) hasHole() bool {
	if o.isPacked() {
		return false
	}
	if len(o.elems) <= poll.Interval {
		return containsHole(o.elems)
	}
	return hasHole(&o.shape.space.Poller, o.elems)
}

// PushElement appends v to the elements of the array o, whose length must be the number of its
// elements, and sets its length. It reports false without changing o when the length is already
// the largest array length or the elements need boxed storage for more values than
// [MaxValueSliceLen] allows.
func (o *Object) PushElement(v Value) bool {
	if o.length > MaxArrayIndex || !o.AppendElem(v) {
		return false
	}
	o.length = uint32(o.ElemCount())
	return true
}

// CopyDenseElements returns a copy of the elements of the array o when none of them is missing.
func (p *Poller) CopyDenseElements(o *Object) ([]Value, bool) {
	if int64(o.length) > maxDenseValueSliceLen {
		return nil, false
	}
	if o.isPackedInts() {
		ints := *o.ints()
		if uint64(o.length) <= uint64(len(ints)) {
			elems := make([]Value, o.length)
			boxInts(p, elems, ints[:o.length])
			return elems, true
		}
		return nil, false
	}
	if o.isPackedNums() {
		nums := *o.nums()
		if uint64(o.length) <= uint64(len(nums)) {
			elems := make([]Value, o.length)
			boxNums(p, elems, nums[:o.length])
			return elems, true
		}
		return nil, false
	}
	if n := o.length; uint64(n) <= uint64(len(o.elems)) && !hasHole(p, o.elems[:n]) {
		return appendSlice(p, nil, o.elems[:n]), true
	}
	return nil, false
}

// CopyElementsTo copies the elements of o into dst, which must have room for all of them.
func (p *Poller) CopyElementsTo(dst []Value, o *Object) {
	if o.isPackedInts() {
		boxInts(p, dst, *o.ints())
	} else if o.isPackedNums() {
		boxNums(p, dst, *o.nums())
	} else {
		Copy(p, dst, o.elems)
	}
}

// TruncateElements removes the elements of the array o from n on and sets its length to n.
func (p *Poller) TruncateElements(o *Object, n uint32) {
	if o.isPackedInts() {
		ip := o.ints()
		ints := *ip
		if uint64(n) < uint64(len(ints)) {
			removed := len(ints) - int(n)
			if removed >= PollChunk {
				p.Poll()
			}
			*ip = ints[:n]
			o.length = n
			if o.elemsOversized() {
				p.reallocElems(o)
			} else if removed > PollChunk {
				o.clipElems()
			}
		}
		o.length = n
		return
	}
	if o.isPackedNums() {
		np := o.nums()
		nums := *np
		if uint64(n) < uint64(len(nums)) {
			removed := len(nums) - int(n)
			if removed >= PollChunk {
				p.Poll()
			}
			if o.pinned&sharedElems != 0 {
				o.setSharedNums(appendSlice(p, nil, nums[:n]))
				o.length = n
				return
			}
			*np = nums[:n]
			o.length = n
			if o.elemsOversized() {
				p.reallocElems(o)
			} else if removed > PollChunk {
				o.clipElems()
			}
		}
		o.length = n
		return
	}
	if int64(n) < int64(len(o.elems)) {
		o.ownElems()
		tail := o.elems[n:]
		o.elems = o.elems[:n]
		oversized := o.elemsOversized()
		if len(tail) > PollChunk {
			// The tail, which may be left uncleared, stays out of reach of later growth.
			o.clipElems()
		}
		o.length = n
		if oversized {
			// The tail goes away with the storage.
			p.reallocElems(o)
		} else if len(tail) == 1 {
			clearLeft(&tail[0])
		} else {
			Clear(p, tail)
		}
	}
	o.length = n
}

// AddMappedElement adds the element i of the arguments object o, which it holds, as an index
// property that maps to a parameter.
func (r *RealmPart) AddMappedElement(o *Object, i uint32) {
	// A mapped property stays out of elems, so that every access to it takes a path that consults the map.
	r.Add(o, r.IndexName(i), Undefined, FlagsData)
	o.elems[i] = Hole
	o.flags |= objSparse
}

// NewArrayCopy returns a new array with a copy of elems as its elements.
func (r *RealmPart) NewArrayCopy(elems []Value) *Object {
	if len(elems) <= MaxInlineObjectValues {
		return r.NewArrayCopyOfLength(elems, uint32(len(elems)))
	}
	if len(elems) > packElemsThreshold && elems[0].o == numberObject && allNumeric(&r.Poller, elems) {
		return r.newPackedFromValues(elems)
	}
	return newArray(r.shapes.array, appendSlice(&r.Poller, nil, elems))
}

// NewArrayCopyOfLength returns a new array of the length n whose first elements are a copy of elems.
// n must not be less than len(elems).
func (r *RealmPart) NewArrayCopyOfLength(elems []Value, n uint32) *Object {
	a, values := newTailObjectWithStorage(int(n))
	a.kind = KindArray
	a.class = ClassArray
	a.shape = r.shapes.array
	a.elems = values[:copy(values, elems)]
	a.length = n
	return a
}

// NewArraySlice returns a new array with a copy of the dense suffix of a plain array.
func (r *RealmPart) NewArraySlice(o *Object, from uint32) (*Object, bool) {
	end := o.length
	if from >= end {
		return r.NewArray(nil), true
	}
	if o.kind != KindArray || o.shape != r.shapes.array || o.flags != 0 || !r.ArrayProtoPlain() {
		return nil, false
	}
	if o.isPackedInts() {
		ints := *o.ints()
		if uint64(end) > uint64(len(ints)) {
			return nil, false
		}
		suffix := ints[from:end]
		if len(suffix) <= MaxInlineObjectValues && int64(len(suffix)) <= maxDenseValueSliceLen {
			a := r.NewArrayWithRoom(len(suffix), 0)
			boxInts(&r.Poller, a.elems, suffix)
			return a, true
		}
		if len(suffix) >= poll.Interval {
			r.Poll()
		}
		return r.newPackedIntArray(appendSlice(&r.Poller, nil, suffix)), true
	}
	if o.isPackedNums() {
		nums := *o.nums()
		if uint64(end) > uint64(len(nums)) {
			return nil, false
		}
		suffix := nums[from:end]
		if len(suffix) <= MaxInlineObjectValues && int64(len(suffix)) <= maxDenseValueSliceLen {
			a := r.NewArrayWithRoom(len(suffix), 0)
			boxNums(&r.Poller, a.elems, suffix)
			return a, true
		}
		if len(suffix) >= poll.Interval {
			r.Poll()
		}
		return r.newPackedNumArray(appendSlice(&r.Poller, nil, suffix)), true
	}
	if uint64(end) > uint64(len(o.elems)) {
		return nil, false
	}
	suffix := o.elems[from:end]
	for base := 0; base < len(suffix); {
		if base > 0 {
			r.Poll()
		}
		limit := base + min(len(suffix)-base, poll.Interval)
		if containsHole(suffix[base:limit]) {
			return nil, false
		}
		base = limit
	}
	if len(suffix) <= MaxInlineObjectValues {
		return r.NewArrayCopy(suffix), true
	}
	return r.NewArray(appendSlice(&r.Poller, nil, suffix)), true
}

// NewArrayOfConstants returns a new array of the constants in run, the linked constants of an
// array literal, which no other code uses. The first call stores an array of them in run[0] and
// clears the rest of run. The returned arrays share its elements until their own change.
func (r *RealmPart) NewArrayOfConstants(run []Value) *Object {
	// A constant is never an array.
	t := run[0].o
	if t == nil || t.kind != KindArray {
		// The arrays keep only t and its elements reachable, not all the constants of the
		// function.
		if len(run) > 0 && allNumeric(&r.Poller, run) {
			nums := make([]float64, len(run))
			writeNums(&r.Poller, nums, run)
			t = r.newPackedNumArray(nums)
		} else {
			t = r.NewArrayCopy(run)
		}
		t.clipElems()
		run[0] = Value{o: t}
		Clear(&r.Poller, run[1:])
	}
	return &Object{
		kind:       KindArray,
		class:      ClassArray,
		pinned:     sharedElems | sharedTail | (t.pinned & packedNums),
		length:     t.length,
		shape:      r.shapes.array,
		objectTail: t.objectTail,
	}
}

// NewEmptyArrayWithRoom returns a new empty array with room for n elements.
func (r *RealmPart) NewEmptyArrayWithRoom(n int) *Object {
	a, values := newTailObjectWithStorage(n)
	a.kind = KindArray
	a.class = ClassArray
	a.shape = r.shapes.array
	a.initElems(values[:0])
	return a
}

// NewArrayWithRoom returns an array of length undefined elements with room for n named properties.
func (r *RealmPart) NewArrayWithRoom(length, n int) *Object {
	var a *Object
	var values []Value
	if length+n <= MaxInlineObjectValues {
		a, values = newTailObjectWithStorage(length + n)
		a.initElems(values[:length:length])
		values = values[length:]
	} else {
		// Keep the named properties with the object so they cannot retain the elements
		// after the array shrinks.
		a, values = newTailObjectWithStorage(n)
		a.initElems(make([]Value, length))
		a.pinned &^= pinnedElems
	}
	a.kind = KindArray
	a.class = ClassArray
	a.shape = r.shapes.array
	a.length = uint32(length)
	if n > 0 {
		a.initArraySlotRoom(values[:0:n])
	}
	return a
}

// NewObjectFromProperties returns a new ordinary object whose prototype is Object.prototype,
// with the data properties keys[i]: vals[i] created in order as CreateDataProperty creates them.
// A repeated key keeps its first position and takes the last value. It does not keep the slices.
func (r *RealmPart) NewObjectFromProperties(keys []PropKey, vals []Value) *Object {
	o, slots := newObjectWithStorage(len(vals))
	o.kind = KindObject
	o.shape = r.shapes.object
	o.initSlots(slots[:0])
	for i, k := range keys {
		r.PollAtIndex(int64(i))
		v := vals[i]
		if k.key == nil {
			if o.HasElementAt(k.idx) {
				o.storeElem(k.idx, v)
				continue
			}
			if o.flags&objSparse != 0 {
				if key := r.IndexKey(k.idx); key != nil {
					if _, ok := o.shape.Lookup(key); ok {
						r.Define(o, key, v, FlagsData)
						continue
					}
				}
			}
			r.AddIndex(o, k.idx, v, FlagsData)
			continue
		}
		// A transition exists only for a key that the shape does not have.
		if s := o.shape; !s.private {
			if t := s.transitions.get(shapeKey{
				key:   k.key,
				flags: FlagsData,
			}); t != nil {
				o.shape = t
				o.appendSlot(v)
				continue
			}
		}
		r.Define(o, k.key, v, FlagsData)
	}
	return o
}

// NewObjectFromPropertiesUnpolled is [RealmPart.NewObjectFromProperties] without polling for
// interruptions. It is intended for host APIs that do not take a context.Context and must remain
// statically poll-free.
func (r *RealmPart) NewObjectFromPropertiesUnpolled(keys []PropKey, vals []Value) *Object {
	// Separate from NewObjectFromProperties so unpolled host APIs cannot statically reach r.Poller.
	o, slots := newObjectWithStorage(len(vals))
	o.kind = KindObject
	o.shape = r.shapes.object
	o.initSlots(slots[:0])
	for i, k := range keys {
		v := vals[i]
		if k.key == nil {
			if o.flags&objSparse != 0 {
				if key := r.IndexKey(k.idx); key != nil {
					if _, ok := o.shape.Lookup(key); ok {
						r.Define(o, key, v, FlagsData)
						continue
					}
				}
			}
			if uint(k.idx) < uint(len(o.elems)) {
				o.elems[k.idx] = v
				continue
			}
			if growElems(o.elems, k.idx) {
				elems := o.elems
				for uint32(len(elems)) < k.idx {
					elems = append(elems, Hole)
				}
				elems = append(elems, v)
				o.setElems(elems)
				continue
			}
			o.flags |= objSparse
			r.Define(o, r.IndexName(k.idx), v, FlagsData)
			continue
		}
		if s := o.shape; !s.private {
			if t := s.transitions.get(shapeKey{
				key:   k.key,
				flags: FlagsData,
			}); t != nil {
				o.shape = t
				o.appendSlot(v)
				continue
			}
		}
		r.Define(o, k.key, v, FlagsData)
	}
	return o
}
