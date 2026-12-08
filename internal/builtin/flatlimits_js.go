// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin

// maxFlatDepth is the nesting depth at which Array.prototype.flat throws a RangeError.
// It is lower than elsewhere, as the stack of WebAssembly in browsers is smaller.
const maxFlatDepth = 400
