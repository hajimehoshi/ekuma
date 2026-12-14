// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package engine implements the JavaScript virtual machine: the three-tier bytecode interpreter,
// realms, call frames, promise jobs, module loading/linking/evaluation, and ECMAScript abstract
// operations. Values and objects live in internal/storage, non-reentrant kernels live in
// internal/quiet, and standard library objects live in internal/builtin.
//
// Key invariants:
//   - Bytecode execution splits across three tiers: execFast (strictly call-free to prevent Go
//     register spills, verified via DWARF/objdump in fastpath_test.go), execQuiet (non-reentering
//     helpers that avoid frame-slice reloads), and exec (general slow-path dispatch).
//   - Context cancellation, internal errors, or panics/runtime.Goexit from host callbacks unwind
//     to the outermost host boundary and permanently poison the agent so execution cannot resume
//     on inconsistent state.
//   - Static AST and type-checker tests (safetyboundary_test.go, quietboundary_test.go,
//     contextboundary_test.go, storageborder_test.go, intlboundary_test.go) enforce effect,
//     polling, context, and storage-visibility boundaries across the engine and built-ins.
package engine
