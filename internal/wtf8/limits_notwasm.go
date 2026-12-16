// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !wasm

package wtf8

import "strconv"

// MaxBytes is the largest length a JavaScript string may have, in bytes.
// It is smaller where an int has 32 bits.
const MaxBytes = 1<<(27+3*(strconv.IntSize/64)) - 1
