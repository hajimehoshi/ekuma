// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"
	"weak"

	"github.com/hajimehoshi/ekuma"
)

func TestShortIdentifierSourceLifetime(t *testing.T) {
	var vm ekuma.VM
	source := func() weak.Pointer[byte] {
		src := "({qz: 1, zqxname: 2})" + strings.Repeat(" ", 16<<20)
		if _, err := vm.ParseScript(t.Context(), "keys", src); err != nil {
			t.Fatal(err)
		}
		return weak.Make(unsafe.StringData(src))
	}()
	runtime.GC()
	if source.Value() != nil {
		t.Error("interned identifiers retained the script source")
	}
	runtime.KeepAlive(&vm)
}
