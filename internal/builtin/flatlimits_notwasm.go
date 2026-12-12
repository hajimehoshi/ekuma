// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !wasm

package builtin

// maxFlatDepth is the nesting depth at which Array.prototype.flat throws a RangeError.
const maxFlatDepth = 3000
