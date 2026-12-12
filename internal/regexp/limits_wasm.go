// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

// maxDepth is the limit of the nesting depth of a pattern.
// The host WebAssembly call stack limits recursion.
const maxDepth = 400
