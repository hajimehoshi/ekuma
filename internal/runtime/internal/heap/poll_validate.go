// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ekumavalidate

package heap

type pollerValidateHook struct {
	fn func()
}

func (p *Poller) checkValidateHook() {
	if p.validateHook.fn != nil {
		p.validateHook.fn()
	}
}

// PollerSetValidateHook installs fn to run before polling or charging work on p.
func PollerSetValidateHook(p *Poller, fn func()) {
	p.validateHook.fn = fn
}
