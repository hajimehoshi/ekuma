// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

// maxValueDepth is the limit of container nesting depth in [VM.ValueOf].
// The host WebAssembly call stack limits recursion.
const maxValueDepth = 400
