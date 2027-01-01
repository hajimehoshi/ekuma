// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package poll defines the cooperative interruption polling interface used by
// long-running operations across Ekuma.
package poll

import (
	"cmp"
	"iter"
	"maps"
	"slices"
	"unsafe"
)

// Mode is a compile-time polling capability.
// Concrete pollers embed [Token] or wrap a [Poller] with [Active]; [Noop] disables polling.
type Mode interface {
	Poll()
	isPollMode()
}

// Token may be embedded by concrete pollers to satisfy [Mode].
type Token struct{}

func (Token) isPollMode() {}

// Noop is a zero-size [Mode] that never polls.
type Noop struct{}

func (Noop) Poll()       {}
func (Noop) isPollMode() {}

type boundedPoller struct{}

// Bounded is a no-op [Poller] for operations whose input size is statically bounded.
var Bounded Poller = boundedPoller{}

// Span is a slice bounded to at most [ChunkFor] elements.
type Span[T any] []T

// NewSpan wraps s as a bounded [Span].
// Callers must ensure len(s) <= [ChunkFor][T]().
func NewSpan[T any](s []T) Span[T] {
	checkSpan(s)
	return Span[T](s)
}

// Active wraps a [Poller] to satisfy [Mode]. A nil Poller is a no-op.
type Active struct {
	Poller Poller
}

// Poll calls a.Poller.Poll when a.Poller is non-nil.
func (a Active) Poll() {
	if a.Poller != nil {
		a.Poller.Poll()
	}
}

// ChargeAlloc forwards cumulative allocation bytes to a.Poller when supported.
func (a Active) ChargeAlloc(bytes int) {
	if bp, ok := a.Poller.(AllocCharger); ok {
		bp.ChargeAlloc(bytes)
	}
}

func (Active) isPollMode() {}

// AllocCharger is an optional interface implemented by pollers that track
// cumulative allocation bytes across calls.
type AllocCharger interface {
	ChargeAlloc(bytes int)
}

// Enabled reports whether polling is enabled for mode P.
func Enabled[P Mode]() bool {
	var zero P
	_, noop := any(zero).(Noop)
	return !noop
}

// Poller checks whether a long-running operation should stop.
// Poll may panic with an interruption signal.
type Poller interface {
	Poll()
}

// Func adapts a function to [Poller]. A nil Func is a no-op.
type Func func()

// Poll calls f when f is non-nil.
func (f Func) Poll() {
	if f != nil {
		f()
	}
}

// Interval is the number of steps between two polls of a [Pacer].
const Interval = 1 << 16

// Chunk is the number of elements that a bulk copy or clear processes between two polls
// for 1-byte element types.
const Chunk = 1 << 20

// maxChunkBytes caps the bytes processed between polls for wider element types.
const maxChunkBytes = 4 << 20

// WorkThreshold is the minimum element or byte count before bulk helpers charge cumulative work.
const WorkThreshold = 1 << 10

// ChunkFor returns the number of elements of type T to process between polls.
func ChunkFor[T any]() int {
	var zero T
	size := int(unsafe.Sizeof(zero))
	if size <= 1 {
		return Chunk
	}
	return min(Chunk, max(1, maxChunkBytes/size))
}

// BeforeAllocBytes polls before reserving bytes bytes.
// A nil poller is ignored.
func BeforeAllocBytes(p Poller, bytes int64) {
	if p != nil {
		chargeAllocBytes(p, bytes)
	}
}

// Work accounts for bytes of linear work and polls when cumulative work reaches [Interval].
// A nil poller is ignored.
func Work(p Poller, bytes int) {
	if p != nil && bytes > 0 {
		chargeWork(p, bytes)
	}
}

//go:noinline
func chargeWork(p Poller, bytes int) {
	if p == Bounded {
		checkBoundedWork(bytes)
		return
	}
	if bytes > Interval {
		p.Poll()
		return
	}
	if bp, ok := p.(AllocCharger); ok {
		bp.ChargeAlloc(bytes)
	}
}

// BeforeAllocFor polls before reserving n elements of type T.
// A nil poller is ignored.
func BeforeAllocFor[T any, N ~int | ~int64 | ~uint32](p Poller, n N) {
	if p != nil {
		chargeAllocElems(p, int64(n), int(unsafe.Sizeof(*new(T))))
	}
}

// AllocLimit returns the largest element count of type T that needs no allocation poll.
func AllocLimit[T any]() int {
	// Divide to avoid overflow. Zero-sized elements keep the entry-count limit.
	return Interval / max(1, int(unsafe.Sizeof(*new(T))))
}

// Keep the allocation fast path inlineable.
//
//go:noinline
func chargeAllocBytes(p Poller, bytes int64) {
	if p == Bounded {
		checkBoundedAllocBytes(bytes)
		return
	}
	if bytes <= 0 {
		return
	}
	if bytes > Interval {
		p.Poll()
		return
	}
	if bp, ok := p.(AllocCharger); ok {
		bp.ChargeAlloc(int(bytes))
	}
}

//go:noinline
func chargeAllocElems(p Poller, n int64, elemSize int) {
	if p == Bounded {
		checkBoundedAllocElems(n, elemSize)
		return
	}
	if n <= 0 {
		return
	}
	if elemSize < 1 {
		elemSize = 1
	}
	if n > int64(Interval/elemSize) {
		p.Poll()
		return
	}
	if bp, ok := p.(AllocCharger); ok {
		bp.ChargeAlloc(int(n) * elemSize)
	}
}

// MakeSlice allocates n elements, polling before large allocations.
func MakeSlice[T any, N ~int | ~int64 | ~uint32](p Poller, n N) []T {
	BeforeAllocFor[T](p, n)
	return make([]T, n)
}

// MakeSliceCap allocates n elements with room for capacity, polling before large allocations.
func MakeSliceCap[T any, N ~int | ~int64 | ~uint32](p Poller, n int, capacity N) []T {
	BeforeAllocFor[T](p, capacity)
	return make([]T, n, capacity)
}

// Append appends v to s, polling before growing s's backing array.
func Append[T any](p Poller, s []T, v T) []T {
	if len(s) == cap(s) {
		s = growSlice(p, s, 0)
	}
	return append(s, v)
}

// AppendCap appends v to s, polling before growing s's backing array up to maxCap when maxCap > 0.
func AppendCap[T any](p Poller, s []T, v T, maxCap int) []T {
	if len(s) == cap(s) {
		s = growSlice(p, s, maxCap)
	}
	return append(s, v)
}

// AppendSlice appends elems to s, polling before reallocation growth.
func AppendSlice[T any](p Poller, s []T, elems ...T) []T {
	if len(elems) > cap(s)-len(s) {
		BeforeAllocFor[T](p, max(len(s)+len(elems), cap(s)*2))
	}
	return append(s, elems...)
}

// AppendString appends str to s, polling before reallocation growth.
func AppendString[S ~string](p Poller, s []byte, str S) []byte {
	if len(str) > cap(s)-len(s) {
		BeforeAllocFor[byte](p, max(len(s)+len(str), cap(s)*2))
	}
	return append(s, str...)
}

//go:noinline
func growSlice[T any](p Poller, s []T, maxCap int) []T {
	var newCap int
	switch {
	case cap(s) == 0:
		newCap = 1
	case cap(s) < 8:
		newCap = cap(s) * 2
	default:
		newCap = cap(s) + cap(s)/2
	}
	if maxCap > 0 && newCap > maxCap {
		newCap = max(len(s)+1, maxCap)
	}
	grown := MakeSliceCap[T](p, len(s), newCap)
	Copy(p, grown, s)
	return grown
}

// ShrinkSlice releases empty slices and trims slices using at most a quarter
// of a capacity greater than minCap.
func ShrinkSlice[T any](p Poller, s []T, minCap int) []T {
	if len(s) == 0 {
		return nil
	}
	if cap(s) <= minCap || len(s) > cap(s)/4 {
		return s
	}
	dst := MakeSlice[T](p, len(s))
	Copy(p, dst, s)
	return dst
}

// maxMapInitBytes caps the target initial size of a map allocated by MakeMap so
// a single allocation stays well below the per-poll allocation budget.
const maxMapInitBytes = 1 << 20

func mapInitHint[K comparable, V any](n int) int {
	if n <= 0 {
		return 0
	}
	entrySize := max(int(unsafe.Sizeof(struct {
		key   K
		value V
	}{})), int(unsafe.Sizeof(uintptr(0))))
	return min(n, max(1, maxMapInitBytes/entrySize))
}

// MakeMap allocates a map with room for n entries, polling before large allocations.
func MakeMap[K comparable, V any](p Poller, n int) map[K]V {
	hint := mapInitHint[K, V](n)
	BeforeAllocFor[struct {
		key   K
		value V
	}](p, hint)
	return make(map[K]V, hint)
}

// ShouldShrinkMap reports whether ShrinkMap will release or rebuild a map of size n.
func ShouldShrinkMap(n, peak, minCap int) bool {
	return n == 0 || peak > minCap && n <= (peak-1)/4
}

// ShrinkMap returns nil for an empty map and rebuilds a map below a quarter
// of a peak greater than minCap.
func ShrinkMap[K comparable, V any](p Poller, m map[K]V, peak, minCap int) map[K]V {
	if len(m) == 0 {
		return nil
	}
	if !ShouldShrinkMap(len(m), peak, minCap) {
		return m
	}
	dst := MakeMap[K, V](p, len(m))
	var pacer Pacer
	for k, v := range m {
		pacer.Step(p)
		dst[k] = v
	}
	pacer.Flush(p)
	return dst
}

// ShrinkMapMode is [ShrinkMap] parameterized by [Mode].
func ShrinkMapMode[K comparable, V any, P Mode](p P, m map[K]V, peak, minCap int) map[K]V {
	if len(m) == 0 {
		return nil
	}
	if !ShouldShrinkMap(len(m), peak, minCap) {
		return m
	}
	if !Enabled[P]() {
		dst := make(map[K]V, len(m))
		maps.Copy(dst, m)
		return dst
	}
	return ShrinkMap(p, m, peak, minCap)
}

// Copy is copy for non-overlapping slices, polling poller every [ChunkFor] elements.
// A nil poller is ignored.
func Copy[T any](poller Poller, dst, src []T) int {
	// This conservative bound keeps the common case within the inlining budget.
	if len(src) < WorkThreshold && unsafe.Sizeof(src[0]) <= maxChunkBytes/Interval {
		return copy(dst, src)
	}
	return copySlow(poller, dst, src)
}

//go:noinline
func copySlow[T any](poller Poller, dst, src []T) int {
	n := min(len(dst), len(src))
	if poller == nil {
		return copy(dst, src)
	}
	if poller == Bounded {
		checkBoundedChunk(n, ChunkFor[T]())
		return copy(dst, src)
	}
	chunk := ChunkFor[T]()
	if n <= chunk {
		if n >= WorkThreshold {
			chargeWork(poller, n)
		}
		return copy(dst, src)
	}
	for len(src) > chunk && len(dst) > chunk {
		copy(dst, src[:chunk])
		dst, src = dst[chunk:], src[chunk:]
		poller.Poll()
	}
	copy(dst, src)
	return n
}

// CopyString copies bytes from src into dst, polling poller every [Chunk] bytes.
// A nil poller is ignored.
func CopyString[S ~string](poller Poller, dst []byte, src S) int {
	if len(src) < WorkThreshold {
		return copy(dst, src)
	}
	return copyStringSlow(poller, dst, src)
}

//go:noinline
func copyStringSlow[S ~string](poller Poller, dst []byte, src S) int {
	n := min(len(dst), len(src))
	if poller == nil {
		return copy(dst, src)
	}
	if poller == Bounded {
		checkBoundedChunk(n, Chunk)
		return copy(dst, src)
	}
	if n <= Chunk {
		if n >= WorkThreshold {
			chargeWork(poller, n)
		}
		return copy(dst, src)
	}
	for len(src) > Chunk && len(dst) > Chunk {
		copy(dst, src[:Chunk])
		dst, src = dst[Chunk:], src[Chunk:]
		poller.Poll()
	}
	copy(dst, src)
	return n
}

// CompareString compares a and b lexicographically by byte, polling poller along a long
// common prefix. A nil poller skips polling.
func CompareString[S ~string](poller Poller, a, b S) int {
	if poller == nil || min(len(a), len(b)) < WorkThreshold {
		return cmp.Compare(a, b)
	}
	return compareStringSlow(poller, a, b)
}

//go:noinline
func compareStringSlow[S ~string](poller Poller, a, b S) int {
	if poller == Bounded {
		checkBoundedStringCompare(min(len(a), len(b)))
		return cmp.Compare(a, b)
	}
	polled := false
	for min(len(a), len(b)) > Interval {
		if a[:Interval] != b[:Interval] {
			if !polled {
				chargeWork(poller, Interval)
			}
			return cmp.Compare(a[:Interval], b[:Interval])
		}
		a, b = a[Interval:], b[Interval:]
		poller.Poll()
		polled = true
	}
	if !polled {
		if rem := min(len(a), len(b)); rem >= WorkThreshold {
			chargeWork(poller, rem)
		}
	}
	return cmp.Compare(a, b)
}

// EqualString reports whether a and b have identical bytes, polling poller along a long
// common prefix. A nil poller skips polling.
func EqualString[S ~string](poller Poller, a, b S) bool {
	if len(a) != len(b) {
		return false
	}
	if poller == nil || len(a) < WorkThreshold {
		return a == b
	}
	return equalStringSlow(poller, a, b)
}

//go:noinline
func equalStringSlow[S ~string](poller Poller, a, b S) bool {
	if poller == Bounded {
		checkBoundedStringCompare(len(a))
		return a == b
	}
	if len(a) <= Interval {
		chargeWork(poller, len(a))
		return a == b
	}
	polled := false
	for len(a) > Interval {
		if a[:Interval] != b[:Interval] {
			if !polled {
				chargeWork(poller, Interval)
			}
			return false
		}
		a, b = a[Interval:], b[Interval:]
		poller.Poll()
		polled = true
	}
	return a == b
}

func chunkEnd(i, chunk, n int) int {
	return i + min(chunk, n-i)
}

// Ranges yields [start, end) index ranges covering [0, n) in steps of at most chunk,
// calling p.Poll() between chunks when p is non-nil.
// When iteration ends after the first chunk of at least [WorkThreshold] elements,
// including on early exit, Ranges charges that chunk's work to p.
func Ranges(p Poller, n, chunk int) iter.Seq2[int, int] {
	return func(yield func(int, int) bool) {
		if chunk <= 0 {
			chunk = 1
		}
		for start := 0; start < n; {
			if start > 0 && p != nil {
				p.Poll()
			}
			rem := n - start
			step := min(rem, chunk)
			end := start + step
			cont := yield(start, end)
			if start == 0 && (!cont || end == n) && step >= WorkThreshold && p != nil {
				chargeWork(p, step)
			}
			if !cont {
				return
			}
			start = end
		}
	}
}

// ScanRanges calls fn(start, end) for [start, end) index ranges covering [0, n) in steps of at
// most chunk, calling p.Poll() between chunks when p is non-nil.
// fn returns the number of elements processed before stopping and whether to stop early.
// On chunk-0 early exit, ScanRanges charges worked (when at least [WorkThreshold]) to p instead
// of the full chunk; on complete chunk-0 exhaustion (end == n), it charges step.
func ScanRanges(p Poller, n, chunk int, fn func(start, end int) (worked int, done bool)) {
	if chunk <= 0 {
		chunk = 1
	}
	for start := 0; start < n; {
		if start > 0 && p != nil {
			p.Poll()
		}
		rem := n - start
		step := min(rem, chunk)
		end := start + step
		worked, done := fn(start, end)
		if start == 0 && p != nil {
			if done {
				if worked >= WorkThreshold {
					chargeWork(p, worked)
				}
			} else if end == n && step >= WorkThreshold {
				chargeWork(p, step)
			}
		}
		if done {
			return
		}
		start = end
	}
}

// Clear is clear, polling poller every [ChunkFor] elements.
// A nil poller is ignored.
func Clear[T any](poller Poller, s []T) {
	if len(s) < WorkThreshold && unsafe.Sizeof(s[0]) <= maxChunkBytes/Interval {
		clear(s)
		return
	}
	clearSlow(poller, s)
}

// ClearMode is [Clear] parameterized by a polling mode.
func ClearMode[P Mode, T any](p P, s []T) {
	if !Enabled[P]() {
		clear(s)
		return
	}
	Clear(p, s)
}

// Reverse reverses the elements of s in place, polling poller periodically for long slices.
// A nil poller skips polling.
func Reverse[S ~[]E, E any](poller Poller, s S) {
	if len(s) < WorkThreshold {
		slices.Reverse(s)
		return
	}
	reverseSlow(poller, s)
}

//go:noinline
func reverseSlow[S ~[]E, E any](poller Poller, s S) {
	if poller == nil {
		slices.Reverse(s)
		return
	}
	if poller == Bounded {
		checkBoundedChunk(len(s), Interval)
		slices.Reverse(s)
		return
	}
	n := len(s)
	half := n / 2
	if half <= Interval {
		chargeWork(poller, n)
		slices.Reverse(s)
		return
	}
	for i := 0; i < half; {
		if i > 0 {
			poller.Poll()
		}
		end := chunkEnd(i, Interval, half)
		for j := i; j < end; j++ {
			s[j], s[n-1-j] = s[n-1-j], s[j]
		}
		i = end
	}
}

//go:noinline
func clearSlow[T any](poller Poller, s []T) {
	if poller == nil {
		clear(s)
		return
	}
	if poller == Bounded {
		checkBoundedChunk(len(s), ChunkFor[T]())
		clear(s)
		return
	}
	chunk := ChunkFor[T]()
	if len(s) <= chunk {
		if len(s) >= WorkThreshold {
			chargeWork(poller, len(s))
		}
		clear(s)
		return
	}
	for i := 0; i < len(s); {
		if i > 0 {
			poller.Poll()
		}
		end := chunkEnd(i, chunk, len(s))
		clear(s[i:end])
		i = end
	}
}

// Pacer counts steps of a loop and polls every [Interval] steps.
// The zero value is ready to use.
type Pacer struct {
	steps int
}

// Step counts one step on pacer and polls p when a check is due.
func Step[P Mode](pacer *Pacer, p P) {
	pacer.steps++
	if pacer.steps >= Interval {
		pacer.steps = 0
		p.Poll()
	}
}

// Steps counts n steps on pacer and polls p when a check is due.
func Steps[P Mode](pacer *Pacer, p P, n int) {
	if n <= 0 {
		return
	}
	if n >= Interval-pacer.steps {
		pacer.steps = 0
		p.Poll()
		return
	}
	pacer.steps += n
}

// Flush charges any steps accumulated on pacer since the last poll to p and resets pacer.
func Flush[P Mode](pacer *Pacer, p P) {
	steps := pacer.steps
	pacer.steps = 0
	if !Enabled[P]() || steps <= 0 {
		return
	}
	Work(p, steps)
}

// Step counts one step and polls poller when a check is due.
// A nil poller is ignored.
func (p *Pacer) Step(poller Poller) {
	p.steps++
	if p.steps >= Interval {
		p.steps = 0
		if poller != nil {
			poller.Poll()
		}
	}
}

// Steps counts n steps and polls poller when a check is due.
// A nil poller is ignored.
func (p *Pacer) Steps(poller Poller, n int) {
	if n <= 0 {
		return
	}
	if n >= Interval-p.steps {
		p.steps = 0
		if poller != nil {
			poller.Poll()
		}
		return
	}
	p.steps += n
}

// Flush charges any steps accumulated since the last poll to poller and resets p.
// A nil poller resets p without polling.
func (p *Pacer) Flush(poller Poller) {
	steps := p.steps
	p.steps = 0
	if steps > 0 {
		Work(poller, steps)
	}
}
