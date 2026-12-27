// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma"
	_ "github.com/hajimehoshi/ekuma/intl"
)

func FuzzRetentionAndShrink(f *testing.F) {
	seeds := [][]byte{
		{0},
		{1},
		{2},
		{3},
		{4},
		{5},
		{6},
		{0, 1, 2, 3, 4, 5, 6, 7},
		{4, 6, 0, 2, 4, 1, 3, 5},
		{8, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6},
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 {
			return
		}
		if len(data) > 32 {
			data = data[:32]
		}

		ctx := context.Background()
		var vm ekuma.VM

		// Run a sequence of retention-sensitive operations in a temporary realm and
		// check string-backing detachment before dropping all references to the realm.
		var wpRealm weak.Pointer[ekuma.Realm]

		func() {
			r := vm.NewRealm()
			wpRealm = weak.Make(r)

			src, hasAliasCheck := buildRetentionScript(data)

			res, err := runScriptInRealm(ctx, r, "retention.js", src)
			if err != nil {
				t.Fatalf("retention script failed: %v\nsource:\n%s", err, src)
			}
			if hasAliasCheck {
				bigStr, err := res.Get(ctx, "big")
				if err != nil {
					t.Fatalf("get big: %v", err)
				}
				detachedStr, err := res.Get(ctx, "small")
				if err != nil {
					t.Fatalf("get small: %v", err)
				}
				ekuma.CheckStringInvariants(bigStr)
				ekuma.CheckStringInvariants(detachedStr)
				if ekuma.StringsAlias(bigStr, detachedStr) {
					t.Errorf("detached string aliases oversized backing string (len=%d)", len(detachedStr.String()))
				}
			}
		}()

		// Verify host argument buffers are cleared and bounded when idle.
		if _, _, cleared := ekuma.ArgumentStorage(&vm); !cleared {
			t.Errorf("VM argument storage retained non-undefined values while idle")
		}

		// Run deterministic weak-pointer GC reclamation checks on seeds and sampled inputs.
		// Tick vm on each GC cycle so epoch-based caches (such as agentCodeCache) sweep.
		if len(data) == 1 || data[0]%4 == 0 {
			reclaimed := false
			for range 25 {
				runtime.GC()
				if wpRealm.Value() == nil {
					reclaimed = true
					break
				}
				if _, err := runScript(ctx, &vm, "tick.js", "0"); err != nil {
					t.Fatalf("tick script failed: %v", err)
				}
				runtime.Gosched()
			}
			if !reclaimed {
				t.Errorf("temporary realm was not garbage-collected after retention sequence")
			}
		}
		runtime.KeepAlive(&vm)

		// Also check standalone VM reclamation on eval/Function and RegExp cache paths.
		if data[0]%8 == 0 {
			var wpVM weak.Pointer[ekuma.VM]
			func() {
				tmpVM := new(ekuma.VM)
				wpVM = weak.Make(tmpVM)
				src := fmt.Sprintf(`(() => {
					const pad = "z".repeat(8192);
					const re = new RegExp("([a-z]{2})(\\d{" + %d + "})", "g");
					re.exec(pad + "ab123456" + pad);
					const fn = new Function("x", "return x + " + %d + ";");
					const v = eval("fn(" + %d + ")");
					return v;
				})()`, 1+int(data[0]%4), int(data[0]%17), int(data[len(data)-1]%13))
				if _, err := runScript(ctx, tmpVM, "vm_reclaim.js", src); err != nil {
					t.Fatalf("vm_reclaim script failed: %v", err)
				}
			}()
			reclaimed := false
			for range 25 {
				runtime.GC()
				if wpVM.Value() == nil {
					reclaimed = true
					break
				}
				runtime.Gosched()
			}
			if !reclaimed {
				t.Errorf("temporary VM was not garbage-collected after eval/Function/RegExp sequence")
			}
		}
	})
}

func buildRetentionScript(data []byte) (string, bool) {
	var b strings.Builder
	b.WriteString("(() => {\n")
	b.WriteString("  const big = 'a'.repeat(5000) + 'xy123zw' + 'b'.repeat(5000);\n")
	b.WriteString("  let small = 'ok';\n")
	hasAliasCheck := false

	steps := min(len(data), 10)
	for i := range steps {
		op := data[i] % 7
		arg := int(data[(i+1)%len(data)])
		switch op {
		case 0:
			// String slicing from a >4096-byte backing string.
			start := 4998 + (arg % 8)
			end := start + 1 + (arg % 12)
			fmt.Fprintf(&b, "  small = big.slice(%d, %d);\n", start, end)
			hasAliasCheck = true
		case 1:
			// Multi-capture RegExp match against a >4096-byte string.
			b.WriteString("  {\n")
			b.WriteString("    const m = /([a-z]{2})(\\d+)([a-z]{2})/.exec(big);\n")
			switch arg % 4 {
			case 0:
				b.WriteString("    if (m) small = m[1];\n")
			case 1:
				b.WriteString("    if (m) small = m[2];\n")
			case 2:
				b.WriteString("    small = RegExp.$1;\n")
			default:
				b.WriteString("    small = RegExp.lastMatch;\n")
			}
			b.WriteString("  }\n")
			hasAliasCheck = true
		case 2:
			// Array sparsification and truncation.
			n := 32 + (arg % 64)
			keep := arg % 5
			fmt.Fprintf(&b, "  {\n    const arr = [];\n    for (let i = 0; i < %d; i++) arr.push({ v: i, s: 'k' + i });\n", n)
			switch arg % 3 {
			case 0:
				fmt.Fprintf(&b, "    arr.length = %d;\n", keep)
			case 1:
				fmt.Fprintf(&b, "    for (let i = %d; i < arr.length; i += 2) delete arr[i];\n    arr.splice(0, arr.length - %d);\n", keep, keep)
			default:
				b.WriteString("    while (arr.length > 2) arr.pop();\n    arr.shift();\n")
			}
			b.WriteString("  }\n")
		case 3:
			// Promise combinators with early settlement and pending payloads.
			combinator := []string{"race", "all", "any", "allSettled"}[arg%4]
			b.WriteString("  {\n")
			b.WriteString("    const pending = new Promise(() => {});\n")
			b.WriteString("    const settled = Promise.resolve({ payload: 'p'.repeat(512) });\n")
			b.WriteString("    const rejected = Promise.reject(new Error('r'));\n")
			switch combinator {
			case "race":
				b.WriteString("    Promise.race([settled, pending]).catch(() => {});\n")
			case "all":
				b.WriteString("    Promise.all([rejected, pending]).catch(() => {});\n")
			case "any":
				b.WriteString("    Promise.any([settled, pending]).catch(() => {});\n")
			default:
				b.WriteString("    Promise.allSettled([settled, rejected]).catch(() => {});\n")
			}
			b.WriteString("    rejected.catch(() => {});\n")
			b.WriteString("  }\n")
		case 4:
			// AsyncGenerator payload consumption and early close.
			count := 2 + (arg % 5)
			fmt.Fprintf(&b, "  {\n    async function* gen() {\n      for (let i = 0; i < %d; i++) yield { i, buf: 'g'.repeat(256) };\n    }\n", count)
			b.WriteString("    const g = gen();\n")
			b.WriteString("    g.next().catch(() => {});\n")
			if arg%2 == 0 {
				b.WriteString("    g.return(0).catch(() => {});\n")
			} else {
				b.WriteString("    g.throw(new Error('stop')).catch(() => {});\n")
			}
			b.WriteString("  }\n")
		case 5:
			// Dynamic code via eval and Function.
			k := arg % 31
			fmt.Fprintf(&b, "  {\n    const f = new Function('a', 'return a * 2 + %d;');\n    eval('f(%d)');\n  }\n", k, k+1)
		case 6:
			// WeakMap and FinalizationRegistry registration and cleanup.
			b.WriteString("  {\n")
			b.WriteString("    const wm = new WeakMap();\n")
			b.WriteString("    const fr = new FinalizationRegistry(() => {});\n")
			b.WriteString("    for (let i = 0; i < 8; i++) {\n")
			b.WriteString("      const k = { i };\n")
			b.WriteString("      const tok = { t: i };\n")
			b.WriteString("      wm.set(k, { payload: 'w'.repeat(128) });\n")
			b.WriteString("      fr.register(k, 'held' + i, tok);\n")
			b.WriteString("      if (i % 2 === 0) { wm.delete(k); fr.unregister(tok); }\n")
			b.WriteString("    }\n")
			b.WriteString("  }\n")
		}
	}

	b.WriteString("  return { big, small };\n")
	b.WriteString("})()\n")
	return b.String(), hasAliasCheck
}
