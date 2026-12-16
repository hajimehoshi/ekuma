// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

// MaxStringLength is the largest length a string may have, in bytes.
// WebAssembly linear memory is limited to 4 GiB.
const MaxStringLength = 1<<27 - 1
