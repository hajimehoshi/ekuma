// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

// maxDepth is the limit of the nesting depth of a pattern.
// The host WebAssembly call stack limits recursion.
const maxDepth = 400

// maxNodes is the maximum number of AST nodes allocated while parsing a pattern.
const maxNodes = 250_000

// maxInsts is the maximum number of bytecode instructions emitted while compiling a pattern.
const maxInsts = 450_000
