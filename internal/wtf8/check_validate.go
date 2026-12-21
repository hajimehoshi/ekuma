// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ekumavalidate

package wtf8

import "fmt"

func checkCanonical(s String) {
	if !IsCanonical(s) {
		panic(fmt.Sprintf("wtf8: non-canonical WTF-8 string (%d bytes)", len(s)))
	}
}

func checkCanonicalBytes(p []byte) {
	if !isCanonical(p) {
		panic(fmt.Sprintf("wtf8: non-canonical WTF-8 byte slice (%d bytes)", len(p)))
	}
}

func checkASCII(s string) {
	for i := range len(s) {
		if s[i] >= 0x80 {
			panic(fmt.Sprintf("wtf8: non-ASCII byte 0x%02x at offset %d", s[i], i))
		}
	}
}

func checkChunk(s String) {
	if len(s) > pollChunk {
		panic(fmt.Sprintf("wtf8: chunk length %d exceeds %d", len(s), pollChunk))
	}
}
