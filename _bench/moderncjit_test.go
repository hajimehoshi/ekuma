// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build (linux && !android && (amd64 || arm64)) || (darwin && !ios && arm64)

package bench_test

import "modernc.org/jit/js"

func newModerncJITVM() (vm, error) {
	m, err := js.NewVM()
	if err != nil {
		return nil, err
	}
	return &moderncJITVM{
		vm: m,
	}, nil
}

type moderncJITVM struct {
	vm *js.VM
}

func (v *moderncJITVM) eval(name, src string) error {
	result, err := v.vm.EvalValue(src, js.EvalGlobal)
	if err != nil {
		return err
	}
	result.Free()
	return nil
}

func (v *moderncJITVM) close() {
	v.vm.Close()
}
