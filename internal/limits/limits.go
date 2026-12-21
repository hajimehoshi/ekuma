// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package limits defines target-dependent memory and recursion ceilings shared across Ekuma.
package limits

import "sync/atomic"

// SmallAddressSpace reports whether the target has a 32-bit or WebAssembly address space.
const SmallAddressSpace = largeAddressSpace == 0

// Address-space and memory ceilings.
const (
	// DefaultMaxStackSlots is the default ceiling on the VM value stack in slots.
	DefaultMaxStackSlots = 1 << (23 + 2*largeAddressSpace)

	// MaxBufferLength is the largest length of an ArrayBuffer in bytes.
	MaxBufferLength = min(1<<32-1, (1<<30)<<(2*largeAddressSpace))

	// MaxStringLength is the largest length of a JavaScript string in bytes.
	MaxStringLength = 1<<(27+3*largeAddressSpace) - 1

	// MinDetachBackingBytes is the minimum backing buffer size in bytes at which small
	// sub-slices are detached to avoid retaining oversized backing storage.
	MinDetachBackingBytes = 4096
)

var (
	activeBufferLength atomic.Int64
	activeStringLength atomic.Int32
)

func init() {
	activeBufferLength.Store(MaxBufferLength)
	activeStringLength.Store(MaxStringLength)
}

// BufferLength returns the active maximum ArrayBuffer length in bytes.
func BufferLength() int64 {
	return activeBufferLength.Load()
}

// SetBufferLength overrides the active maximum ArrayBuffer length for testing and returns
// the previous value. Values outside [0, MaxBufferLength] are clamped.
func SetBufferLength(n int64) int64 {
	if n < 0 {
		n = 0
	}
	if n > MaxBufferLength {
		n = MaxBufferLength
	}
	return activeBufferLength.Swap(n)
}

// StringLength returns the active maximum JavaScript string length in bytes.
func StringLength() int {
	return int(activeStringLength.Load())
}

// SetStringLength overrides the active maximum JavaScript string length for testing and
// returns the previous value. Values outside [0, MaxStringLength] are clamped.
func SetStringLength(n int) int {
	if n < 0 {
		n = 0
	}
	if n > MaxStringLength {
		n = MaxStringLength
	}
	return int(activeStringLength.Swap(int32(n)))
}

// ShouldDetach reports whether a sub-slice of subLen bytes should be detached from a backing
// buffer of backingLen bytes.
func ShouldDetach(subLen, backingLen int) bool {
	return backingLen >= MinDetachBackingBytes && subLen < backingLen && (subLen <= MinDetachBackingBytes || subLen <= backingLen/4)
}

// NarrowInt converts n to int.
// Callers must ensure n fits in [math.MinInt, math.MaxInt].
func NarrowInt[T ~int64 | ~uint64 | ~uint32](n T) int {
	checkNarrowInt(n)
	return int(n)
}

// ClampInt clamps n to [lo, hi] and converts it to int.
// Requires lo <= hi.
func ClampInt(n int64, lo, hi int) int {
	checkClampBounds(lo, hi)
	if n <= int64(lo) {
		return lo
	}
	if n >= int64(hi) {
		return hi
	}
	return int(n)
}
