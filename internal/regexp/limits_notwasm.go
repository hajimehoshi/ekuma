// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !wasm

package regexp

// maxDepth is the limit of the nesting depth of a pattern.
const maxDepth = 3000

// maxNodes is the maximum number of AST nodes allocated while parsing a pattern.
const maxNodes = 500_000

// maxInsts is the maximum number of bytecode instructions emitted while compiling a pattern.
const maxInsts = 500_000
