// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build quickjs_jit && !android && !ios && ((linux && (amd64 || arm64)) || (darwin && arm64) || (windows && amd64))

package bench_test

import goquickjs "github.com/go-quickjs/go-quickjs"

func newGoQuickJSJITVM() (vm, error) {
	return &goQuickJSVM{
		rt: goquickjs.New(goquickjs.WithJIT()),
	}, nil
}
