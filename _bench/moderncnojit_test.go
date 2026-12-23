// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !((linux && !android && (amd64 || arm64)) || (darwin && !ios && arm64))

package bench_test

import "errors"

func newModerncJITVM() (vm, error) {
	return nil, errors.New("modernc.org/jit/js JIT requires linux/amd64, linux/arm64, or darwin/arm64")
}
