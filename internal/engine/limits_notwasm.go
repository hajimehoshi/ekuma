// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !wasm

package engine

// maxDepth is the number of nested interpreter loops at which a RangeError is thrown.
const maxDepth = 400

// maxNatives is the number of nested calls of native functions at which a RangeError is thrown.
const maxNatives = 10000

// is64Bit is 1 on 64-bit architectures and 0 on 32-bit architectures.
const is64Bit = int(^uint(0) >> 63)

// defaultMaxStackSlots is the default ceiling on the VM value stack in slots.
// 32-bit architectures are capped at 1<<23 to match WebAssembly's address-space limits.
const defaultMaxStackSlots = 1 << (23 + 2*is64Bit)

// MaxBufferLength is the largest length of an ArrayBuffer in bytes. It keeps every valid
// integer index of a typed array an array index, and every length an int.
// 32-bit architectures are capped at 1 GiB (matching WebAssembly).
const MaxBufferLength = min(1<<32-1, (1<<30)<<(2*is64Bit))
