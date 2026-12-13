// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"unsafe"
	"weak"

	"github.com/hajimehoshi/ekuma"
)

func TestModuleNamespaceRealm(t *testing.T) {
	var vm ekuma.VM
	ctx := t.Context()
	m, err := vm.ParseModule(ctx, "dep", `export const name = "length"`)
	if err != nil {
		t.Fatal(err)
	}
	vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
		return m, nil
	})
	importer := func() weak.Pointer[ekuma.Realm] {
		r := vm.NewRealm()
		for _, src := range []string{`import.defer("dep")`, `import("dep")`} {
			p, err := runScriptInRealm(ctx, r, "import", src)
			if err != nil {
				t.Fatal(err)
			}
			state, ns := p.PromiseState()
			if state != ekuma.PromiseFulfilled {
				t.Fatalf("%s: %v, %v", src, state, ns)
			}
			if ekuma.ObjectCreationRealm(ns) != vm.InitialRealm() {
				t.Errorf("%s returned a namespace outside the module realm", src)
			}
		}
		return weak.Make(r)
	}()
	runtime.GC()
	if importer.Value() != nil {
		t.Error("cached namespaces retained the importing realm")
	}
	ns, err := m.Namespace(ctx)
	if err != nil {
		t.Fatal(err)
	}
	name, err := ns.Get(ctx, "name")
	if err != nil {
		t.Fatal(err)
	}
	if ekuma.ObjectCreationRealm(name) != vm.InitialRealm() {
		t.Error("namespace export was localized outside the module realm")
	}
}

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
