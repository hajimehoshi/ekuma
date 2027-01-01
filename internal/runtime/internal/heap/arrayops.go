// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"math"

	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
)

// RealmFillElements is quiet.Context.FillElements.
func RealmFillElements(r *RealmPart, o *Object, n, start, end int64, v Value) (filled, overflow bool) {
	if !o.elemsChangeable() || int64(o.length) != n {
		return false, false
	}
	// Storing past the stored elements must not skip an index.
	if start < 0 || start > int64(ObjectElemCount(o)) || end > n || !ObjectHolesAreAbsent(o) {
		return false, false
	}
	if start >= end {
		return true, false
	}
	if end > int64(denseSliceLimit()) {
		return false, true
	}
	//ekuma:bounded-narrow start bounded by o.ElemCount() and end by denseSliceLimit
	s, e := int(start), int(end)
	if !o.elemsFit(int64(max(e, ObjectElemCount(o))), v.o == numberObject) {
		if v.o != numberObject || o.flags != 0 || e <= packElemsThreshold || e < ObjectElemCount(o) {
			return false, true
		}
		return false, false
	}
	if e > ObjectElemCount(o) {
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
			fillPacked(p, o, o.int32Elems(), s, e, iv)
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
	fillPacked(p, o, o.float64Elems(), s, e, v.n)
	return true, false
}

// fillPacking packs the elements of the boxed array o, as [RealmFillElements] is about to store the number
// x at the indices from start up to end, when they are numbers afterwards and there are enough of
// them. Then it stores x at those indices too. It reports whether it did.
func (r *RealmPart) fillPacking(o *Object, start, end int, x float64) bool {
	elems := o.valueElems()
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
	room := filledRoom(0, max(n, start+min(poll.Interval, end-start)), end)
	if iv, ok := isInt32Val(x); ok && kind == itemsInts && end >= packedIntThreshold {
		ints := poll.MakeSliceCap[int32](p, n, room)
		writeInts(p, ints, elems[:start])
		fillPacked(p, nil, ints, start, n, iv)
		o.packInts(ints)
		fillPacked(p, o, o.int32Elems(), n, end, iv)
		return true
	}
	nums := poll.MakeSliceCap[float64](p, n, room)
	writeNums(p, nums, elems[:start])
	fillPacked(p, nil, nums, start, n, x)
	o.packNums(nums)
	fillPacked(p, o, o.float64Elems(), n, end, x)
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

// fillPacked stores v at the indices from start up to end of the packed elements elems, extending
// elems and updating o when end is beyond its length. start must not be beyond the length of elems.
// It checks for an interruption between runs of poll.Interval stores, when o covers the indices
// stored so far.
func fillPacked[T int32 | float64](p *Poller, o *Object, elems []T, start, end int, v T) {
	p.ChargeWork(end - start)
	for i := start; i < end; {
		if i > start {
			p.Poll()
		}
		next := i + min(poll.Interval, end-i)
		if next > len(elems) {
			if next > cap(elems) {
				grown := poll.MakeSliceCap[T](p, len(elems), filledRoom(cap(elems), next, end))
				Copy(p, grown, elems)
				elems = grown
			}
			elems = elems[:next]
			setPackedElems(o, elems)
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
	r.ChargeWork(end - start)
	for i := start; i < end; {
		if i > start {
			r.Poll()
		}
		next := i + min(poll.Interval, end-i)
		elems := o.valueElems()
		if next > len(elems) {
			if next > cap(elems) {
				grown := poll.MakeSliceCap[Value](&r.Poller, len(elems), filledRoom(cap(elems), next, end))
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
		p.ChargeWork(len(s))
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

// RealmCopyElementsWithin is quiet.Context.CopyElementsWithin.
func RealmCopyElementsWithin(r *RealmPart, o *Object, n, to, from, count int64) bool {
	if o.kind != KindArray || o.flags&objSparse != 0 || int64(o.length) != n {
		return false
	}
	if from < 0 || to < 0 || count < 0 || from+count > n || to+count > n || n > int64(ObjectElemCount(o)) {
		return false
	}
	if count == 0 {
		return true
	}
	//ekuma:bounded-narrow checked to, from, count against int64(o.ElemCount()) (an int)
	t, f, c := int(to), int(from), int(count)
	if o.isPackedInts() {
		if t != f {
			s := o.int32Elems()
			copySliceWithin(&r.Poller, s[t:t+c], s[f:f+c], t > f)
		} else {
			r.ChargeWork(c)
		}
		return true
	}
	if o.isPackedNums() {
		if t != f {
			o.ownNums()
			s := o.float64Elems()
			copySliceWithin(&r.Poller, s[t:t+c], s[f:f+c], t > f)
		} else {
			r.ChargeWork(c)
		}
		return true
	}
	elems := o.valueElems()
	if t < f+c && f < t+c {
		if hasHole(&r.Poller, elems[min(t, f):max(t, f)+c]) {
			return false
		}
	} else {
		if hasHole(&r.Poller, elems[f:f+c]) || hasHole(&r.Poller, elems[t:t+c]) {
			return false
		}
	}
	if t != f {
		o.ownElems()
		elems = o.valueElems()
		copySliceWithin(&r.Poller, elems[t:t+c], elems[f:f+c], t > f)
	} else {
		r.ChargeWork(c)
	}
	return true
}

// RealmSearchElements is quiet.Context.SearchElements.
func RealmSearchElements(r *RealmPart, o *Object, i, end int64, target Value, sameValueZero bool) (found, next int64) {
	if o.isPackedInts() {
		return r.searchInts(o.int32Elems(), i, end, target)
	}
	if o.isPackedNums() {
		return r.searchNums(o.float64Elems(), i, end, target, sameValueZero)
	}
	// Only strings and BigInts can take long to compare.
	if t := target.o; t != nil && (t.kind == KindString && len(ObjectRawString(t)) > maxQuickCompare || t.kind == KindBigInt) {
		return r.searchElementsSlow(o, i, end, target)
	}
	eq := IsStrictlyEqual
	if sameValueZero {
		eq = SameValueZero
	}
	elems := o.valueElems()
	start := i
	// The runs between two checks for an interruption end at multiples of poll.Interval, so that
	// the checks keep their pace when the callers resume a search after a hole.
	if end < i {
		for i > end && i < int64(len(elems)) {
			stop := max(end, (i&^(poll.Interval-1))-1)
			//ekuma:bounded-chunk inner loops are chunked to <= poll.Interval with r.Poll() in the outer loop
			for ; i > stop; i-- {
				e := elems[i]
				if e.IsHole() {
					r.ChargeWork(searchWork(start - i + 1))
					return -1, i
				}
				if eq(&r.Poller, e, target) {
					r.ChargeWork(searchWork(start - i + 1))
					return i, i
				}
			}
			if i > end && i&(poll.Interval-1) == poll.Interval-1 {
				r.Poll()
			}
		}
		r.ChargeWork(searchWork(start - i))
		return -1, i
	}
	for i < end && i < int64(len(elems)) {
		stop := min(end, int64(len(elems)), (i|(poll.Interval-1))+1)
		//ekuma:bounded-chunk inner loops are chunked to <= poll.Interval with r.Poll() in the outer loop
		for ; i < stop; i++ {
			e := elems[i]
			if e.IsHole() {
				r.ChargeWork(searchWork(i - start + 1))
				return -1, i
			}
			if eq(&r.Poller, e, target) {
				r.ChargeWork(searchWork(i - start + 1))
				return i, i
			}
		}
		if i < end && i&(poll.Interval-1) == 0 {
			r.Poll()
		}
	}
	r.ChargeWork(searchWork(i - start))
	return -1, i
}

func searchWork(n int64) int {
	if n <= 0 {
		return 0
	}
	if n >= poll.Interval {
		return poll.Interval
	}
	return int(n)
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
	start := i
	isNaN := sameValueZero && math.IsNaN(target.n)
	if end < i {
		for i > end && uint64(i) < uint64(len(nums)) {
			stop := max(end, (i&^(poll.Interval-1))-1)
			//ekuma:bounded-chunk inner loops are chunked to <= poll.Interval with r.Poll() in the outer loop
			for ; i > stop; i-- {
				n := nums[i]
				if n == target.n || isNaN && math.IsNaN(n) {
					r.ChargeWork(searchWork(start - i + 1))
					return i, i
				}
			}
			if i > end && i&(poll.Interval-1) == poll.Interval-1 {
				r.Poll()
			}
		}
		r.ChargeWork(searchWork(start - i))
		return -1, i
	}
	for i < end && uint64(i) < uint64(len(nums)) {
		stop := min(end, int64(len(nums)), (i|(poll.Interval-1))+1)
		//ekuma:bounded-chunk inner loops are chunked to <= poll.Interval with r.Poll() in the outer loop
		for ; i < stop; i++ {
			n := nums[i]
			if n == target.n || isNaN && math.IsNaN(n) {
				r.ChargeWork(searchWork(i - start + 1))
				return i, i
			}
		}
		if i < end && i&(poll.Interval-1) == 0 {
			r.Poll()
		}
	}
	r.ChargeWork(searchWork(i - start))
	return -1, i
}

// searchElementsSlow is [RealmSearchElements] for a target that can take long to
// compare. The target is not a number, so both comparisons are IsStrictlyEqual.
func (r *RealmPart) searchElementsSlow(o *Object, i, end int64, target Value) (found, next int64) {
	step := int64(1)
	if end < i {
		step = -1
	}
	elems := o.valueElems()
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
		if IsStrictlyEqual(&r.Poller, e, target) {
			r.ChargeWork(max(1, (read+n)/maxQuickCompare))
			return i, i
		}
		if read += n; read >= compareBudget {
			read = 0
			r.Poll()
		}
	}
	if read > 0 {
		r.ChargeWork(max(1, read/maxQuickCompare))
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
	start := i
	if end < i {
		for i > end && uint64(i) < uint64(len(ints)) {
			stop := max(end, (i&^(poll.Interval-1))-1)
			//ekuma:bounded-chunk inner loops are chunked to <= poll.Interval with r.Poll() in the outer loop
			for ; i > stop; i-- {
				if ints[i] == iv {
					r.ChargeWork(searchWork(start - i + 1))
					return i, i
				}
			}
			if i > end && i&(poll.Interval-1) == poll.Interval-1 {
				r.Poll()
			}
		}
		r.ChargeWork(searchWork(start - i))
		return -1, i
	}
	for i < end && uint64(i) < uint64(len(ints)) {
		stop := min(end, int64(len(ints)), (i|(poll.Interval-1))+1)
		//ekuma:bounded-chunk inner loops are chunked to <= poll.Interval with r.Poll() in the outer loop
		for ; i < stop; i++ {
			if ints[i] == iv {
				r.ChargeWork(searchWork(i - start + 1))
				return i, i
			}
		}
		if i < end && i&(poll.Interval-1) == 0 {
			r.Poll()
		}
	}
	r.ChargeWork(searchWork(i - start))
	return -1, i
}

// RealmReverseElements is quiet.Context.ReverseElements.
func RealmReverseElements(r *RealmPart, o *Object) bool {
	if !o.isDense() {
		return false
	}
	if o.isPackedInts() {
		ints := o.int32Elems()
		for i, j := 0, len(ints)-1; i < j; i, j = i+1, j-1 {
			PollerPollAtIndex(&r.Space.Poller, int64(i))
			ints[i], ints[j] = ints[j], ints[i]
		}
		r.ChargeWork(len(ints))
		return true
	}
	if o.isPackedNums() {
		if o.elemsLen > 1 {
			o.ownNums()
		}
		nums := o.float64Elems()
		for i, j := 0, len(nums)-1; i < j; i, j = i+1, j-1 {
			PollerPollAtIndex(&r.Space.Poller, int64(i))
			nums[i], nums[j] = nums[j], nums[i]
		}
		r.ChargeWork(len(nums))
		return true
	}
	o.ownElems()
	elems := o.valueElems()
	for i, j := 0, len(elems)-1; i < j; i, j = i+1, j-1 {
		PollerPollAtIndex(&r.Space.Poller, int64(i))
		elems[i], elems[j] = elems[j], elems[i]
	}
	r.ChargeWork(len(elems))
	return true
}

// ArraySliceShortLimit caps the PaceShort slice fast path so copying stays
// within a short non-polling chunk.
const ArraySliceShortLimit = poll.WorkThreshold

func newInlineArray(r *RealmPart, n int) (*Object, []Value) {
	a, values := newTailObjectWithStorage(n)
	a.kind = KindArray
	a.class = ClassArray
	a.shape = r.shapes.array
	a.initElems(values[:n:n])
	a.length = uint32(n)
	return a, values[:n]
}

func realmArrayCtorPlainShort(r *RealmPart, o *Object) bool {
	if o.shape != r.shapes.array {
		return false
	}
	proto := RealmIntrinsic(r, IntrinsicArrayPrototype)
	ctor := RealmIntrinsic(r, IntrinsicArray)
	if c := &r.arrayCtor; c.epoch == r.protoEpoch && c.protoShape == proto.shape && c.ctorShape == ctor.shape {
		if proto.slotAt(int(c.ctorSlot)).o == ctor &&
			ValueAccessor(*ctor.slotAt(int(c.speciesSlot))).getter == RealmIntrinsic(r, IntrinsicArraySpeciesGetter) {
			return true
		}
		r.arrayCtor = arrayCtorCache{}
		return false
	}
	cp, found := proto.getOwn(r.Key(KeyConstructor))
	if !found || cp.flags&FlagAccessor != 0 || proto.slotAt(int(cp.slot)).o != ctor {
		return false
	}
	sp, found := ctor.getOwn(r.WellKnownSymbol(SymbolSpecies))
	if !found || sp.flags&FlagAccessor == 0 || ValueAccessor(*ctor.slotAt(int(sp.slot))).getter != RealmIntrinsic(r, IntrinsicArraySpeciesGetter) {
		return false
	}
	return true
}

// RealmCopyElementRangeShort is quiet.Context.CopyElementRangeShort.
func RealmCopyElementRangeShort(r *RealmPart, o *Object, start, end int64) (*Object, bool) {
	if !o.elemsComplete() || start < 0 || end > int64(ObjectElemCount(o)) || !realmArrayCtorPlainShort(r, o) {
		return nil, false
	}
	if start >= end {
		return newArray(r.shapes.array, nil), true
	}
	if end-start > ArraySliceShortLimit {
		return nil, false
	}
	if o.isPackedInts() {
		src := o.int32Elems()[start:end]
		if len(src) <= MaxInlineObjectValues && int64(len(src)) <= maxDenseValueSliceLen.Load() {
			a, dst := newInlineArray(r, len(src))
			for i, v := range src {
				dst[i] = Number(float64(v))
			}
			return a, true
		}
		r.ChargeAlloc(len(src) * 4)
		//ekuma:bounded-alloc length <= ArraySliceShortLimit (1024)
		return r.newPackedIntArray(append([]int32(nil), src...)), true
	}
	if o.isPackedNums() {
		src := o.float64Elems()[start:end]
		if len(src) <= MaxInlineObjectValues && int64(len(src)) <= maxDenseValueSliceLen.Load() {
			a, dst := newInlineArray(r, len(src))
			for i, v := range src {
				dst[i] = Number(v)
			}
			return a, true
		}
		r.ChargeAlloc(len(src) * 8)
		//ekuma:bounded-alloc length <= ArraySliceShortLimit (1024)
		return r.newPackedNumArray(append([]float64(nil), src...)), true
	}
	elems := o.valueElems()[start:end]
	r.ChargeWork(len(elems))
	if containsHole(elems) {
		return nil, false
	}
	if len(elems) <= MaxInlineObjectValues {
		return RealmNewArrayCopyOfLength(r, elems, uint32(len(elems))), true
	}
	r.ChargeAlloc(len(elems) * 16)
	//ekuma:bounded-alloc length <= ArraySliceShortLimit (1024)
	return newArray(r.shapes.array, append([]Value(nil), elems...)), true
}

// RealmCopyElementRange is quiet.Context.CopyElementRange.
func RealmCopyElementRange(r *RealmPart, o *Object, start, end int64) (*Object, bool) {
	if !o.elemsComplete() || start < 0 || end > int64(ObjectElemCount(o)) || !RealmArrayCtorPlain(r, o) {
		return nil, false
	}
	if start >= end {
		return newArray(r.shapes.array, nil), true
	}
	if o.isPackedInts() {
		src := o.int32Elems()[start:end]
		if len(src) <= MaxInlineObjectValues && int64(len(src)) <= maxDenseValueSliceLen.Load() {
			a := r.NewArrayWithRoom(len(src), 0)
			boxInts(&r.Poller, a.valueElems(), src)
			return a, true
		}
		return r.newPackedIntArray(appendSlice(&r.Poller, nil, src)), true
	}
	if o.isPackedNums() {
		src := o.float64Elems()[start:end]
		if len(src) <= MaxInlineObjectValues && int64(len(src)) <= maxDenseValueSliceLen.Load() {
			a := r.NewArrayWithRoom(len(src), 0)
			boxNums(&r.Poller, a.valueElems(), src)
			return a, true
		}
		return r.newPackedNumArray(appendSlice(&r.Poller, nil, src)), true
	}
	elems := o.valueElems()[start:end]
	if hasHole(&r.Poller, elems) {
		if !ObjectHolesAreAbsent(o) {
			return nil, false
		}
		if len(elems) <= MaxInlineObjectValues {
			return r.NewArrayCopy(elems), true
		}
		if len(elems) >= minSparsifyElems {
			return r.newArrayFromHoleyValues(elems, false), true
		}
		return newArray(r.shapes.array, appendSlice(&r.Poller, nil, elems)), true
	}
	if len(elems) <= MaxInlineObjectValues {
		return r.NewArrayCopy(elems), true
	}
	return r.NewArray(appendSlice(&r.Poller, nil, elems)), true
}

// newArrayFromHoleyValues builds a new array from elems (len >= minSparsifyElems), keeping
// all-hole or ultra-sparse slices out of dense backing storage.
func (r *RealmPart) newArrayFromHoleyValues(elems []Value, packDense bool) *Object {
	threshold := len(elems) / sparsifyFactor
	live := 0
	for i, e := range elems {
		PollerPollAtIndex(&r.Poller, int64(i))
		if !e.IsHole() {
			live++
			if live > threshold {
				PollerFinishPollAt(&r.Poller, int64(i+1))
				if packDense {
					return r.NewArray(appendSlice(&r.Poller, nil, elems))
				}
				return newArray(r.shapes.array, appendSlice(&r.Poller, nil, elems))
			}
		}
	}
	PollerFinishPollAt(&r.Poller, int64(len(elems)))
	a := newArray(r.shapes.array, nil)
	a.length = uint32(len(elems))
	if live > 0 {
		r.Space.populateSparseElems(a, elems, live)
	}
	return a
}

// RealmCopyElementsReversed is quiet.Context.CopyElementsReversed.
func RealmCopyElementsReversed(r *RealmPart, o *Object) (*Object, bool) {
	if !o.elemsComplete() {
		return nil, false
	}
	n := ObjectElemCount(o)
	if n == 0 {
		return r.NewArray(nil), true
	}
	if o.isPackedInts() {
		ints := o.int32Elems()
		if n <= MaxInlineObjectValues && int64(n) <= maxDenseValueSliceLen.Load() {
			a := r.NewArrayWithRoom(n, 0)
			dst := a.valueElems()
			//ekuma:bounded-loop all loops guarded by n <= MaxInlineObjectValues; larger arrays use reversed/reverseCopy
			for i := range dst {
				dst[i] = Number(float64(ints[n-1-i]))
			}
			return a, true
		}
		return r.newPackedIntArray(reversed(&r.Poller, ints)), true
	}
	if o.isPackedNums() {
		nums := o.float64Elems()
		if n <= MaxInlineObjectValues && int64(n) <= maxDenseValueSliceLen.Load() {
			a := r.NewArrayWithRoom(n, 0)
			dst := a.valueElems()
			//ekuma:bounded-loop all loops guarded by n <= MaxInlineObjectValues; larger arrays use reversed/reverseCopy
			for i := range dst {
				dst[i] = Number(nums[n-1-i])
			}
			return a, true
		}
		return r.newPackedNumArray(reversed(&r.Poller, nums)), true
	}
	elems := o.valueElems()
	if n <= MaxInlineObjectValues {
		if containsHole(elems) {
			return nil, false
		}
		a := r.NewArrayWithRoom(n, 0)
		dst := a.valueElems()
		//ekuma:bounded-loop all loops guarded by n <= MaxInlineObjectValues; larger arrays use reversed/reverseCopy
		for i := range dst {
			dst[i] = elems[n-1-i]
		}
		return a, true
	}
	if hasHole(&r.Poller, elems) {
		return nil, false
	}
	if int64(n) > maxDenseValueSliceLen.Load() {
		return nil, false
	}
	return newArray(r.shapes.array, reversed(&r.Poller, elems)), true
}

// reversed returns a copy of s in reverse order, polling between chunks.
func reversed[T int32 | float64 | Value](p *Poller, s []T) []T {
	dst := poll.MakeSlice[T](p, len(s))
	reverseCopy(p, dst, s)
	return dst
}

// reverseCopy copies s into dst in reverse order, polling between chunks.
func reverseCopy[T int32 | float64 | Value](p *Poller, dst, s []T) {
	n := len(s)
	p.ChargeWork(n)
	for base := 0; base < n; {
		if base > 0 {
			p.Poll()
		}
		end := base + min(poll.Interval, n-base)
		run := dst[base:end]
		for i := range run {
			run[i] = s[n-1-base-i]
		}
		base = end
	}
}

// RealmCopyElementsSpliced is quiet.Context.CopyElementsSpliced.
func RealmCopyElementsSpliced(r *RealmPart, o *Object, n, start, skip int64, items []Value) (*Object, bool) {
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
		//ekuma:bounded-narrow newLen bounded by denseSliceLimit and start+skip <= n == len(elems)
		s, rest := int(start), int(start+skip)
		if o.isPackedInts() {
			src := o.int32Elems()
			a := r.NewArrayWithRoom(int(newLen), 0)
			dst := a.valueElems()
			boxInts(p, dst[:s], src[:s])
			//ekuma:bounded-bulk guarded by newLen <= MaxInlineObjectValues
			copy(dst[s:], items)
			boxInts(p, dst[s+len(items):], src[rest:])
			return a, true
		}
		if o.isPackedNums() {
			src := o.float64Elems()
			a := r.NewArrayWithRoom(int(newLen), 0)
			dst := a.valueElems()
			boxNums(p, dst[:s], src[:s])
			//ekuma:bounded-bulk guarded by newLen <= MaxInlineObjectValues
			copy(dst[s:], items)
			boxNums(p, dst[s+len(items):], src[rest:])
			return a, true
		}
		elems := o.valueElems()
		if containsHole(elems[:s]) || containsHole(elems[rest:]) {
			return nil, false
		}
		a := r.NewArrayWithRoom(int(newLen), 0)
		dst := a.valueElems()
		//ekuma:bounded-bulk guarded by newLen <= MaxInlineObjectValues
		copy(dst[:s], elems[:s])
		//ekuma:bounded-bulk guarded by newLen <= MaxInlineObjectValues
		copy(dst[s:], items)
		//ekuma:bounded-bulk guarded by newLen <= MaxInlineObjectValues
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
	if n >= poll.Interval && newLen <= poll.Interval {
		p.Poll()
	}
	//ekuma:bounded-narrow newLen bounded by denseSliceLimit and start+skip <= n == len(elems)
	s, rest := int(start), int(start+skip)
	if o.isPackedInts() {
		src := o.int32Elems()
		if kind == itemsInts {
			ints := poll.MakeSlice[int32](p, newLen)
			Copy(p, ints, src[:s])
			writeInts(p, ints[s:], items)
			Copy(p, ints[s+len(items):], src[rest:])
			return r.newPackedIntArray(ints), true
		}
		nums := poll.MakeSlice[float64](p, newLen)
		widenInts(p, nums, src[:s])
		writeNums(p, nums[s:], items)
		widenInts(p, nums[s+len(items):], src[rest:])
		return r.newPackedNumArray(nums), true
	}
	src := o.float64Elems()
	nums := poll.MakeSlice[float64](p, newLen)
	Copy(p, nums, src[:s])
	writeNums(p, nums[s:], items)
	Copy(p, nums[s+len(items):], src[rest:])
	return r.newPackedNumArray(nums), true
}

// RealmSpliceElements is quiet.Context.SpliceElements.
func RealmSpliceElements(r *RealmPart, o *Object, length, start, del int64, items []Value) (*Object, bool) {
	if length != int64(ObjectElemCount(o)) || start < 0 || start > length || del < 0 || del > length-start {
		return nil, false
	}
	n := length - del + int64(len(items))
	//ekuma:bounded-narrow checked int64(int(n)) == n and start+del <= length == o.ElemCount()
	if n > MaxArrayIndex+1 || int64(int(n)) != n {
		return nil, false
	}
	if !o.elemsMovable() || !RealmArrayCtorPlain(r, o) || !RealmArrayProtoPlain(r) {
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
		ints := o.int32Elems()
		var removed *Object
		switch {
		case del == 0:
			removed = r.NewArray(nil)
		case del <= MaxInlineObjectValues:
			//ekuma:bounded-narrow checked int64(int(n)) == n and start+del <= length == o.ElemCount()
			removed = r.NewArrayWithRoom(int(del), 0)
			boxInts(&r.Poller, removed.valueElems(), ints[start:start+del])
		default:
			removed = r.newPackedIntArray(appendSlice(&r.Poller, nil, ints[start:start+del]))
		}
		switch kind {
		case itemsInts:
			//ekuma:bounded-narrow checked int64(int(n)) == n and start+del <= length == o.ElemCount()
			splicePacked(r, o, ints, int(start), int(del), items)
		case itemsNums:
			o.widenIntsToNums()
			o.ownNums()
			//ekuma:bounded-narrow checked int64(int(n)) == n and start+del <= length == o.ElemCount()
			splicePacked(r, o, o.float64Elems(), int(start), int(del), items)
		default:
			//ekuma:bounded-narrow checked int64(int(n)) == n and start+del <= length == o.ElemCount()
			o.unpackNums(max(len(items)-int(del), 0))
			//ekuma:bounded-narrow checked int64(int(n)) == n and start+del <= length == o.ElemCount()
			r.spliceBoxed(o, int(start), int(del), items)
		}
		return removed, true
	}
	if o.isPackedNums() {
		numeric := allNumeric(&r.Poller, items)
		nums := o.float64Elems()
		var removed *Object
		switch {
		case del == 0:
			removed = r.NewArray(nil)
		case del <= MaxInlineObjectValues:
			//ekuma:bounded-narrow checked int64(int(n)) == n and start+del <= length == o.ElemCount()
			removed = r.NewArrayWithRoom(int(del), 0)
			boxNums(&r.Poller, removed.valueElems(), nums[start:start+del])
		default:
			removed = r.newPackedNumArray(appendSlice(&r.Poller, nil, nums[start:start+del]))
		}
		if numeric {
			o.ownNums()
			//ekuma:bounded-narrow checked int64(int(n)) == n and start+del <= length == o.ElemCount()
			splicePacked(r, o, o.float64Elems(), int(start), int(del), items)
		} else {
			//ekuma:bounded-narrow checked int64(int(n)) == n and start+del <= length == o.ElemCount()
			o.unpackNums(max(len(items)-int(del), 0))
			//ekuma:bounded-narrow checked int64(int(n)) == n and start+del <= length == o.ElemCount()
			r.spliceBoxed(o, int(start), int(del), items)
		}
		return removed, true
	}
	elems := o.valueElems()
	var removed *Object
	switch {
	case del == 0:
		removed = r.NewArray(nil)
	case del <= MaxInlineObjectValues:
		removed = r.NewArrayCopy(elems[start : start+del])
	case del >= minSparsifyElems:
		removed = r.newArrayFromHoleyValues(elems[start:start+del], true)
	default:
		removed = r.NewArray(appendSlice(&r.Poller, nil, elems[start:start+del]))
	}
	//ekuma:bounded-narrow checked int64(int(n)) == n and start+del <= length == o.ElemCount()
	r.spliceBoxed(o, int(start), int(del), items)
	return removed, true
}

func splicePacked[T int32 | float64](r *RealmPart, o *Object, elems []T, start, del int, items []Value) {
	end, newEnd := start+del, start+len(items)
	tail := elems[end:]
	newLen := newEnd + len(tail)
	if newLen > cap(elems) {
		room := cap(elems)
		if newLen > room {
			room += room / 4
		}
		if ElemsStorageOversized(newLen, room) {
			room = max(2*newLen, MinElems)
		}
		grown := poll.MakeSliceCap[T](&r.Poller, newLen, min(denseSliceLimit(), max(newLen, room)))
		Copy(&r.Poller, grown[:start], elems[:start])
		Copy(&r.Poller, grown[newEnd:], tail)
		writePacked(&r.Poller, grown[start:newEnd], items)
		elems = grown
		o.clearShiftedElems()
	} else {
		r.ChargeWork(len(items))
		elems = elems[:max(len(elems), newLen)]
		if end != newEnd {
			copySliceWithin(&r.Poller, elems[newEnd:newLen], tail, newEnd > end)
		}
		writePacked(&r.Poller, elems[start:newEnd], items)
	}
	setPackedElems(o, elems[:newLen])
	o.length = uint32(newLen)
	if o.elemsOversized() {
		r.reallocElems(o)
	}
}

func writePacked[T int32 | float64](p *Poller, dst []T, vals []Value) {
	for i, v := range vals {
		PollerPollAtIndex(p, int64(i))
		dst[i] = T(v.n)
	}
	PollerFinishPollAt(p, int64(len(vals)))
}

func (r *RealmPart) spliceBoxed(o *Object, start, del int, items []Value) {
	n, k := o.elemsLen, len(items)
	newLen := n - del + k
	o.ownElems()
	elems := o.valueElems()
	if newLen > cap(elems) {
		room := cap(elems)
		if newLen > room {
			room += room / 4
		}
		if ElemsStorageOversized(newLen, room) {
			room = max(2*newLen, MinElems)
		}
		grown := poll.MakeSliceCap[Value](&r.Poller, newLen, valueRoom(newLen, max(newLen, room)))
		Copy(&r.Poller, grown[:start], elems[:start])
		Copy(&r.Poller, grown[start+k:], elems[start+del:n])
		Copy(&r.Poller, grown[start:start+k], items)
		o.setElems(grown)
		o.leaveElems(elems)
	} else {
		elems = elems[:max(n, newLen)]
		if del != k {
			copySliceWithin(&r.Poller, elems[start+k:newLen], elems[start+del:n], k > del)
		}
		Copy(&r.Poller, elems[start:start+k], items)
		// The storage that the elements keep still holds the values past the new length.
		if tail := elems[newLen:]; len(tail) == 1 {
			clearLeft(&tail[0])
		} else {
			Clear(&r.Poller, tail)
		}
		o.elemsLen = newLen
	}
	o.length = uint32(newLen)
	if del > 0 && o.elemsLen >= minSparsifyElems {
		if o.elemsOversized() || del >= o.elemsLen/sparsifyFactor {
			if r.Space.sparsifyElems(o) {
				return
			}
		} else if o.meta() != nil && r.Space.maybeSparsifyElemsBy(o, uint32(del)) {
			return
		}
	}
	if o.elemsOversized() {
		r.reallocElems(o)
	}
}

// RealmReserveElementsForIteration gives dst room to collect up to count elements, unless the
// elements of dst are packed.
func RealmReserveElementsForIteration(r *RealmPart, dst *Object, count int) {
	if dst.isPacked() || count <= 0 {
		// Appending grows the numeric storage or unpacks it according to the values read.
		return
	}
	// The elements cannot use room past MaxValueSliceLen.
	if n := valueRoom(ObjectElemCount(dst), ObjectElemCount(dst)+count) - ObjectElemCount(dst); n > 0 {
		dst.reserveElems(n)
	}
}

// RealmConcatOverflows reports whether concatenating o and args into the empty plain array dst
// would overflow dense array storage before any observable side effect.
func RealmConcatOverflows(r *RealmPart, dst, o *Object, args []Value) bool {
	if !ObjectElemsResizable(dst) || dst.length != 0 || dst.shape != r.shapes.array {
		return false
	}
	if !o.elemsComplete() || o.shape != r.shapes.array {
		return false
	}
	denseLimit := int64(denseSliceLimit())
	valueLimit := maxDenseValueSliceLen.Load()
	total := int64(o.length)
	stop := -1
	nonNumeric := false
	for i, arg := range args {
		PollerPollAtIndex(&r.Poller, int64(i))
		if !arg.IsObject() {
			total++
			if !arg.IsNumber() {
				nonNumeric = true
			}
			continue
		}
		s := arg.Object()
		if s.shape != r.shapes.array || !s.elemsComplete() {
			PollerFinishPollAt(&r.Poller, int64(i+1))
			return false
		}
		total += int64(s.length)
		if total > numconv.MaxSafeInteger {
			PollerFinishPollAt(&r.Poller, int64(i+1))
			return false
		}
		if total > valueLimit {
			stop = i
			break
		}
	}
	if stop < 0 {
		PollerFinishPollAt(&r.Poller, int64(len(args)))
		return false
	}
	PollerFinishPollAt(&r.Poller, int64(stop+1))
	arrayProto := RealmIntrinsic(r, IntrinsicArrayPrototype)
	if arrayProto == nil || RealmLookup(r, arrayProto, r.WellKnownSymbol(SymbolIsConcatSpreadable)).kind != LookupAbsent {
		return false
	}
	needNonNumeric := total <= denseLimit
	var prevChecked *Object
	checkArray := func(s *Object) bool {
		if s.isPacked() || s == prevChecked {
			return true
		}
		elems := s.valueElems()
		if hasHole(&r.Poller, elems) {
			return false
		}
		if needNonNumeric && !nonNumeric && !allNumeric(&r.Poller, elems) {
			nonNumeric = true
		}
		prevChecked = s
		return true
	}
	if !checkArray(o) {
		return false
	}
	for i, arg := range args[:stop+1] {
		PollerPollAtIndex(&r.Poller, int64(i))
		if !arg.IsObject() {
			continue
		}
		if !checkArray(arg.Object()) {
			PollerFinishPollAt(&r.Poller, int64(i+1))
			return false
		}
	}
	PollerFinishPollAt(&r.Poller, int64(stop+1))
	return total > denseLimit || nonNumeric
}

// RealmAppendElementsOf is quiet.Context.AppendElementsOf.
func RealmAppendElementsOf(r *RealmPart, dst *Object, n int64, src *Object) FastResult {
	if !ObjectElemsResizable(dst) || int64(dst.length) != n || dst.shape != r.shapes.array {
		return FastDeclined
	}
	if src.isPackedInts() && src.elemsComplete() {
		ints := src.int32Elems()
		if len(ints) == 0 {
			return FastOK
		}
		total, ok := checkedArrayLength(n, len(ints))
		if !ok {
			return FastOverflow
		}
		if dst.isPackedInts() {
			dst.touchProtoElems()
			dst.setInt32Elems(appendSlice(&r.Poller, dst.int32Elems(), ints))
			dst.length = total
			return FastOK
		}
		if dst.isPackedNums() {
			dst.touchProtoElems()
			dst.ownNums()
			dst.setFloat64Elems(appendIntsToNums(&r.Poller, dst.float64Elems(), ints))
			dst.length = total
			return FastOK
		}
		if dst.flags == 0 && dst.pinned&sharedElems == 0 {
			if n == 0 {
				dst.touchProtoElems()
				dst.packInts(appendSlice(&r.Poller, nil, ints))
				dst.length = total
				return FastOK
			}
			elems := dst.valueElems()
			switch classifyItems(&r.Poller, elems) {
			case itemsInts:
				dst.touchProtoElems()
				//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
				if int(total) >= packedIntThreshold {
					//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
					packed := poll.MakeSlice[int32](&r.Poller, int(total))
					writeInts(&r.Poller, packed, elems)
					Copy(&r.Poller, packed[len(elems):], ints)
					dst.packInts(packed)
					dst.length = total
					return FastOK
				}
				//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
				packed := newPackedNums(&r.Poller, int(total))
				writeNums(&r.Poller, packed, elems)
				widenInts(&r.Poller, packed[len(elems):], ints)
				dst.packNums(packed)
				dst.length = total
				return FastOK
			case itemsNums:
				dst.touchProtoElems()
				//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
				packed := newPackedNums(&r.Poller, int(total))
				writeNums(&r.Poller, packed, elems)
				widenInts(&r.Poller, packed[len(elems):], ints)
				dst.packNums(packed)
				dst.length = total
				return FastOK
			}
		}
		if int64(total) > maxDenseValueSliceLen.Load() {
			return FastOverflow
		}
		dst.touchProtoElems()
		old := dst.valueElems()
		oldLen := len(old)
		//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
		reallocated := int(total) > cap(old) || dst.pinned&sharedElems != 0
		var elems []Value
		if reallocated {
			//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
			room := valueRoom(int(total), max(cap(old)+cap(old)/4, MinElems))
			//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
			elems = poll.MakeSliceCap[Value](&r.Poller, int(total), room)
			Copy(&r.Poller, elems, old)
		} else {
			//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
			elems = old[:int(total)]
		}
		boxInts(&r.Poller, elems[oldLen:], ints)
		dst.setElems(elems)
		if reallocated {
			dst.leaveElems(old)
		}
		dst.length = total
		return FastOK
	}
	if src.isPackedNums() && src.elemsComplete() {
		nums := src.float64Elems()
		if len(nums) == 0 {
			return FastOK
		}
		total, ok := checkedArrayLength(n, len(nums))
		if !ok {
			return FastOverflow
		}
		if dst.isPackedInts() {
			dst.touchProtoElems()
			dst.widenIntsToNums()
		}
		if dst.isPackedNums() {
			dst.touchProtoElems()
			dst.ownNums()
			dst.setFloat64Elems(appendSlice(&r.Poller, dst.float64Elems(), nums))
			dst.length = total
			return FastOK
		}
		if dst.flags == 0 && dst.pinned&sharedElems == 0 {
			if n == 0 {
				dst.touchProtoElems()
				dst.packNums(appendSlice(&r.Poller, nil, nums))
				dst.length = total
				return FastOK
			}
			elems := dst.valueElems()
			if allNumeric(&r.Poller, elems) {
				dst.touchProtoElems()
				//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
				packed := newPackedNums(&r.Poller, int(total))
				writeNums(&r.Poller, packed, elems)
				Copy(&r.Poller, packed[len(elems):], nums)
				dst.packNums(packed)
				dst.length = total
				return FastOK
			}
		}
		if int64(total) > maxDenseValueSliceLen.Load() {
			return FastOverflow
		}
		dst.touchProtoElems()
		old := dst.valueElems()
		oldLen := len(old)
		//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
		reallocated := int(total) > cap(old) || dst.pinned&sharedElems != 0
		var elems []Value
		if reallocated {
			//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
			room := valueRoom(int(total), max(cap(old)+cap(old)/4, MinElems))
			//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
			elems = poll.MakeSliceCap[Value](&r.Poller, int(total), room)
			Copy(&r.Poller, elems, old)
		} else {
			//ekuma:bounded-narrow total validated by checkedArrayLength (<= math.MaxInt)
			elems = old[:int(total)]
		}
		boxNums(&r.Poller, elems[oldLen:], nums)
		dst.setElems(elems)
		if reallocated {
			dst.leaveElems(old)
		}
		dst.length = total
		return FastOK
	}
	if !src.elemsComplete() || src.isPacked() {
		return FastDeclined
	}
	elems := src.valueElems()
	if hasHole(&r.Poller, elems) {
		return FastDeclined
	}
	if len(elems) == 0 {
		return FastOK
	}
	total, ok := checkedArrayLength(n, len(elems))
	if !ok {
		return FastOverflow
	}
	if dst.isPacked() && dst.appendNumericValues(&r.Poller, elems) {
		dst.touchProtoElems()
		dst.length = total
		return FastOK
	}
	if int64(total) > maxDenseValueSliceLen.Load() {
		return FastOverflow
	}
	dst.touchProtoElems()
	dst.ensureUnpacked()
	old := dst.valueElems()
	dst.ownTail().setValueElems(appendValues(&r.Poller, old, elems))
	if dst.elemsCap != cap(old) {
		dst.leaveElems(old)
	}
	dst.length = total
	return FastOK
}

// isPlainIndexObject reports whether o's own array-index properties are stored solely in its
// elements and shape, with no exotic index interception.
func isPlainIndexObject(o *Object) bool {
	if o.flags&objExotic != 0 && !ObjectIsLazyPrototype(o) {
		return false
	}
	switch o.class {
	case ClassString, ClassTypedArray, ClassProxy, ClassModuleNamespace, ClassArguments, ClassLazy:
		return false
	}
	return true
}

// nextDenseIndex returns the smallest index in [i, end) present in h's dense elements, or a
// capped upper bound in (i, end] when no present element is found within poll.Interval steps.
func nextDenseIndex(r *RealmPart, h *Object, i, end int64) int64 {
	if h.isPacked() {
		if i < int64(h.elemsLen) {
			return i
		}
		return end
	}
	elems := h.valueElems()
	j, n := end, min(end, int64(len(elems)))
	if stop := i + poll.Interval; n > stop {
		// The caller continues from there.
		j, n = stop, stop
	}
	//ekuma:bounded-chunk bounded by poll.Interval per call; caller polls between calls
	for k := i; k < n; k++ {
		if !elems[k].IsHole() {
			r.ChargeWork(searchWork(k - i + 1))
			return k
		}
	}
	if n > i {
		r.ChargeWork(searchWork(n - i))
	}
	return j
}

// prevDenseIndex returns the largest index in (end, i] present in h's dense elements, or a
// capped lower bound in [end, i) when no present element is found within poll.Interval steps.
func prevDenseIndex(r *RealmPart, h *Object, i, end int64) int64 {
	if h.isPacked() {
		if i < int64(h.elemsLen) {
			return i
		}
		return max(end, int64(h.elemsLen)-1)
	}
	elems := h.valueElems()
	if len(elems) == 0 {
		return end
	}
	k := min(i, int64(len(elems))-1)
	if k <= end {
		return end
	}
	start := k
	j := max(end, k-poll.Interval, -1)
	//ekuma:bounded-chunk bounded by poll.Interval per call; caller polls between calls
	for ; k > j; k-- {
		if !elems[k].IsHole() {
			r.ChargeWork(searchWork(start - k + 1))
			return k
		}
	}
	r.ChargeWork(searchWork(start - j))
	return j
}

// RealmSkipHoles is quiet.Context.SkipHoles.
func RealmSkipHoles(r *RealmPart, o *Object, i, end int64) int64 {
	if i < 0 || i >= end || i > maxLargeIndex {
		return i
	}
	if end > maxLargeIndex+1 {
		end = maxLargeIndex + 1
	}
	if i <= MaxArrayIndex {
		if o.isPacked() {
			if i < int64(o.elemsLen) {
				return i
			}
		} else if i < int64(ObjectElemCount(o)) && !o.valueElems()[i].IsHole() {
			return i
		}
	}
	// The callers check for an interruption only at some of the elements, which holes may separate,
	// and the prototype chain can be long.
	if PollerInterrupted(&r.Poller) {
		r.Poll()
	}
	if !isPlainIndexObject(o) {
		return i
	}
	wantLarge := end > minLargeIndex
	arrayEnd := min(end, minLargeIndex)
	var depth int64
	for h := o.shape.proto; h != nil; depth, h = depth+1, h.shape.proto {
		PollerPollAtIndex(&r.Poller, depth)
		if !isPlainIndexObject(h) {
			PollerFinishPollAt(&r.Poller, depth+1)
			return i
		}
		if i < arrayEnd {
			if h.flags&objSparse != 0 {
				if next, ok := r.sparseIndices.nextGE(h, uint32(i)); ok && int64(next) < end {
					end = int64(next)
					arrayEnd = end
					wantLarge = false
					if end == i {
						PollerFinishPollAt(&r.Poller, depth+1)
						return i
					}
				}
			}
			if ObjectElemCount(h) != 0 {
				if next := nextDenseIndex(r, h, i, arrayEnd); next < arrayEnd {
					end = next
					arrayEnd = end
					wantLarge = false
					if end == i {
						PollerFinishPollAt(&r.Poller, depth+1)
						return i
					}
				}
			}
		}
		if wantLarge {
			if next, ok := r.largeIndices.nextGE(h, max(i, minLargeIndex)); ok && next < end {
				end = next
				if end == i {
					PollerFinishPollAt(&r.Poller, depth+1)
					return i
				}
			}
		}
	}
	PollerFinishPollAt(&r.Poller, depth)
	if i < arrayEnd {
		if o.flags&objSparse != 0 {
			// The elements are looked at only up to the next index in the shape, so that a walk over
			// those indices looks at each element once.
			if next, ok := r.sparseIndices.nextGE(o, uint32(i)); ok && int64(next) < end {
				end = int64(next)
				arrayEnd = end
				wantLarge = false
				if end == i {
					return i
				}
			}
		}
		if ObjectElemCount(o) != 0 {
			if next := nextDenseIndex(r, o, i, arrayEnd); next < arrayEnd {
				return next
			}
		}
	}
	if wantLarge {
		if next, ok := r.largeIndices.nextGE(o, max(i, minLargeIndex)); ok && next < end {
			end = next
		}
	}
	return end
}

// RealmSkipHolesBackward is quiet.Context.SkipHolesBackward.
func RealmSkipHolesBackward(r *RealmPart, o *Object, i, end int64) int64 {
	if i <= end || i < 0 || i > maxLargeIndex {
		return i
	}
	if i <= MaxArrayIndex {
		if o.isPacked() {
			if i < int64(o.elemsLen) {
				return i
			}
		} else if i < int64(ObjectElemCount(o)) && !o.valueElems()[i].IsHole() {
			return i
		}
	}
	// See [RealmSkipHoles].
	if PollerInterrupted(&r.Poller) {
		r.Poll()
	}
	if !isPlainIndexObject(o) {
		return i
	}
	wantLarge := i >= minLargeIndex
	arrayI := min(i, MaxArrayIndex)
	var depth int64
	for h := o.shape.proto; h != nil; depth, h = depth+1, h.shape.proto {
		PollerPollAtIndex(&r.Poller, depth)
		if !isPlainIndexObject(h) {
			PollerFinishPollAt(&r.Poller, depth+1)
			return i
		}
		if wantLarge {
			if prev, ok := r.largeIndices.prevLE(h, i); ok && prev > end {
				end = prev
				if end == i {
					PollerFinishPollAt(&r.Poller, depth+1)
					return i
				}
			}
		}
		if end < arrayI {
			if h.flags&objSparse != 0 {
				if prev, ok := r.sparseIndices.prevLE(h, uint32(arrayI)); ok && int64(prev) > end {
					end = int64(prev)
					if end == i {
						PollerFinishPollAt(&r.Poller, depth+1)
						return i
					}
				}
			}
			if ObjectElemCount(h) != 0 {
				if prev := prevDenseIndex(r, h, arrayI, end); prev > end {
					end = prev
					if end == i {
						PollerFinishPollAt(&r.Poller, depth+1)
						return i
					}
				}
			}
		}
	}
	PollerFinishPollAt(&r.Poller, depth)
	if wantLarge {
		if prev, ok := r.largeIndices.prevLE(o, i); ok && prev > end {
			end = prev
			if end == i {
				return i
			}
		}
	}
	if end < arrayI {
		if o.flags&objSparse != 0 {
			// The elements are looked at only down to the next index in the shape, as in [RealmSkipHoles].
			if prev, ok := r.sparseIndices.prevLE(o, uint32(arrayI)); ok && int64(prev) > end {
				end = int64(prev)
				if end == i {
					return i
				}
			}
		}
		if ObjectElemCount(o) != 0 {
			return prevDenseIndex(r, o, arrayI, end)
		}
	}
	return end
}
