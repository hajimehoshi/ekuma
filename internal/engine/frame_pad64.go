// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build amd64 || arm64 || loong64 || mips64 || mips64le || ppc64 || ppc64le || riscv64 || s390x

package engine

// framePad pads frame to 128 bytes on 64-bit builds so frame indexing compiles to a shift.
type framePad [16]byte
