// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !wasm

package ekuma

// maxValueDepth is the limit of container nesting depth in [VM.ValueOf].
const maxValueDepth = 3000
