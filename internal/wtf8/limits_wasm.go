// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package wtf8

// MaxBytes is the largest length a JavaScript string may have, in bytes.
// WebAssembly linear memory is limited to 4 GiB.
const MaxBytes = 1<<27 - 1
