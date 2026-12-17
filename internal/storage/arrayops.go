// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"math"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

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
			s := *o.ints()
			copySliceWithin(&r.Poller, s[t:t+c], s[f:f+c], t > f)
		} else if c >= poll.Interval {
			r.Poll()
		}
		return true
	}
	if o.isPackedNums() {
		if t != f {
			o.ownNums()
			s := *o.nums()
			copySliceWithin(&r.Poller, s[t:t+c], s[f:f+c], t > f)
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
		copySliceWithin(&r.Poller, o.elems[t:t+c], o.elems[f:f+c], t > f)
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
		if len(src) <= MaxInlineObjectValues && int64(len(src)) <= maxDenseValueSliceLen.Load() {
			a := r.NewArrayWithRoom(len(src), 0)
			boxInts(&r.Poller, a.elems, src)
			return a, true
		}
		return r.newPackedIntArray(appendSlice(&r.Poller, nil, src)), true
	}
	if o.isPackedNums() {
		src := (*o.nums())[start:end]
		if len(src) <= MaxInlineObjectValues && int64(len(src)) <= maxDenseValueSliceLen.Load() {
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
		if n <= MaxInlineObjectValues && int64(n) <= maxDenseValueSliceLen.Load() {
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
		if n <= MaxInlineObjectValues && int64(n) <= maxDenseValueSliceLen.Load() {
			a := r.NewArrayWithRoom(n, 0)
			dst := a.elems
			for i := range dst {
				dst[i] = Number(nums[n-1-i])
			}
			return a, true
		}
		return r.newPackedNumArray(reversed(&r.Poller, nums)), true
	}
	elems := o.elems
	if n <= MaxInlineObjectValues {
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
	if hasHole(&r.Poller, elems) {
		return nil, false
	}
	dst, ok := MakeValues(int64(n))
	if !ok {
		return nil, false
	}
	reverseCopy(&r.Poller, dst, elems)
	return newArray(r.shapes.array, dst), true
}

// reversed returns a copy of s in reverse order, polling between chunks.
func reversed[T int32 | float64](p *Poller, s []T) []T {
	dst := make([]T, len(s))
	reverseCopy(p, dst, s)
	return dst
}

// reverseCopy copies s into dst in reverse order, polling between chunks.
func reverseCopy[T int32 | float64 | Value](p *Poller, dst, s []T) {
	n := len(s)
	for base := 0; base < n; base += poll.Interval {
		if base > 0 {
			p.Poll()
		}
		run := dst[base:min(base+poll.Interval, n)]
		for i := range run {
			run[i] = s[n-1-base-i]
		}
	}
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
	if newLen <= MaxInlineObjectValues && newLen <= maxDenseValueSliceLen.Load() {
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
	if m := max(n, length); m > maxDenseValueSliceLen.Load() && !o.elemsFit(m, allNumeric(&r.Poller, items)) {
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
			splicePacked(r, o, o.ints(), int(start), int(del), items)
		case itemsNums:
			o.widenIntsToNums()
			o.ownNums()
			splicePacked(r, o, o.nums(), int(start), int(del), items)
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
			o.ownNums()
			splicePacked(r, o, o.nums(), int(start), int(del), items)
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

func splicePacked[T int32 | float64](r *RealmPart, o *Object, sp *[]T, start, del int, items []Value) {
	elems := *sp
	end, newEnd := start+del, start+len(items)
	tail := elems[end:]
	newLen := newEnd + len(tail)
	// Stage long edits in separate storage so a poll cannot interrupt an in-place move.
	if newLen > cap(elems) || (end != newEnd && len(tail) > PollChunk) || len(items) > poll.Interval {
		room := cap(elems)
		if newLen > room {
			room += room / 4
		}
		if ElemsStorageOversized(newLen, room) {
			room = max(2*newLen, MinElems)
		}
		grown := make([]T, newLen, min(denseSliceLimit(), max(newLen, room)))
		Copy(&r.Poller, grown[:start], elems[:start])
		Copy(&r.Poller, grown[newEnd:], tail)
		writePacked(&r.Poller, grown[start:newEnd], items)
		elems = grown
		o.clearShiftedElems()
	} else {
		elems = elems[:max(len(elems), newLen)]
		if end != newEnd {
			copy(elems[newEnd:], tail)
		}
		writePacked(&r.Poller, elems[start:newEnd], items)
	}
	*sp = elems[:newLen]
	o.length = uint32(newLen)
	if o.elemsOversized() {
		r.reallocElems(o)
	}
}

func writePacked[T int32 | float64](p *Poller, dst []T, vals []Value) {
	for i, v := range vals {
		if i > 0 && i%poll.Interval == 0 {
			p.Poll()
		}
		dst[i] = T(v.n)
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
		if int64(total) > maxDenseValueSliceLen.Load() {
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
		if int64(total) > maxDenseValueSliceLen.Load() {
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
	if int64(total) > maxDenseValueSliceLen.Load() {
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
	if i < 0 || i >= end || i > MaxArrayIndex {
		return i
	}
	if end > MaxArrayIndex+1 {
		end = MaxArrayIndex + 1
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
