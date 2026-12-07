// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

// maxValueDepth is the limit of container nesting depth in [VM.ValueOf].
// It is lower than elsewhere, as the stack of WebAssembly in browsers is smaller.
const maxValueDepth = 400
