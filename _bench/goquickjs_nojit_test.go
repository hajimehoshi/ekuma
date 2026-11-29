// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !quickjs_jit || android || ios || !((linux && (amd64 || arm64)) || (darwin && arm64) || (windows && amd64))

package bench_test

import "errors"

func newGoQuickJSJITVM() (vm, error) {
	return nil, errors.New("go-quickjs JIT requires -tags quickjs_jit on linux/amd64, linux/arm64, darwin/arm64, or windows/amd64")
}
