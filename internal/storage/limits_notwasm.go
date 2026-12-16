// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !wasm

package storage

import "github.com/hajimehoshi/ekuma/internal/wtf8"

// MaxStringLength is the largest length a string may have, in bytes.
const MaxStringLength = wtf8.MaxBytes
