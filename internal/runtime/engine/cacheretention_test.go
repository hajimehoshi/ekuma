// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func waitForWeakShapeNil(t *testing.T, wp weak.Pointer[heap.Shape], label string) {
	t.Helper()
	for range 20 {
		runtime.GC()
		if wp.Value() == nil {
			return
		}
	}
	t.Errorf("%s was still retained after GC", label)
}

func TestGlobalCacheClearsOnNonCacheableMiss(t *testing.T) {
	tests := []struct {
		name   string
		prime  string
		mutate string
		miss   string
	}{
		{
			name: "GetGlobalAbsentTypeof",
			prime: `
				globalThis.g = 1;
				function readG() { return typeof g; }
				if (readG() !== "number") throw new Error("prime failed");
			`,
			mutate: `delete globalThis.g;`,
			miss: `
				if (readG() !== "undefined") throw new Error("miss failed");
			`,
		},
		{
			name: "GetGlobalAccessor",
			prime: `
				globalThis.g = 1;
				function readG() { return g; }
				if (readG() !== 1) throw new Error("prime failed");
			`,
			mutate: `
				delete globalThis.g;
				Object.defineProperty(globalThis, "g", { get() { return 2; }, configurable: true });
			`,
			miss: `
				if (readG() !== 2) throw new Error("miss failed");
			`,
		},
		{
			name: "GetGlobalInherited",
			prime: `
				globalThis.g = 1;
				function readG() { return g; }
				if (readG() !== 1) throw new Error("prime failed");
			`,
			mutate: `
				delete globalThis.g;
				Object.getPrototypeOf(globalThis).g = 3;
			`,
			miss: `
				if (readG() !== 3) throw new Error("miss failed");
			`,
		},
		{
			name: "SetGlobalReadOnly",
			prime: `
				globalThis.g = 1;
				function writeG(v) { g = v; }
				writeG(2);
			`,
			mutate: `
				delete globalThis.g;
				Object.defineProperty(globalThis, "g", { value: 2, writable: false, configurable: true });
			`,
			miss: `
				writeG(3);
				if (globalThis.g !== 2) throw new Error("miss failed");
			`,
		},
		{
			name: "PutGlobalStrictDeleted",
			prime: `
				globalThis.g = 1;
				function writeG(v) { "use strict"; g = v; }
				writeG(2);
			`,
			mutate: `delete globalThis.g;`,
			miss: `
				let threw = false;
				try { writeG(3); } catch (e) { threw = e instanceof ReferenceError; }
				if (!threw) throw new Error("expected ReferenceError");
			`,
		},
		{
			name: "SetGlobalConstThrow",
			prime: `
				globalThis.g = 1;
				function writeG(v) { g = v; }
				writeG(2);
			`,
			mutate: `
				delete globalThis.g;
			`,
			miss: `
				const g = 10;
				let threw = false;
				try { writeG(3); } catch (e) { threw = e instanceof TypeError; }
				if (!threw) throw new Error("expected TypeError");
			`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			evalHelperTestScript(t, cx, "prime.js", tc.prime)
			oldShape := weak.Make(heap.ObjectShape(cx.GlobalObject().Object()))
			evalHelperTestScript(t, cx, "mutate.js", tc.mutate)
			evalHelperTestScript(t, cx, "miss.js", tc.miss)
			waitForWeakShapeNil(t, oldShape, tc.name+" old global shape")
		})
	}
}

func TestDefineFieldKClearsStalePropCache(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fallback string
	}{
		{
			name:     "ExistingKey",
			fallback: `new Sub({ f: 0 });`,
		},
		{
			name:     "ProxyTarget",
			fallback: `new Sub(new Proxy({}, {}));`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			var trackedProto weak.Pointer[heap.Object]
			cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
				if len(args) > 0 && args[0].IsObject() {
					trackedProto = weak.Make(args[0].Object())
				}
				return args[0]
			}), heap.FlagsData)

			evalHelperTestScript(t, cx, "definefield.js", `
				class Base {
					constructor(x) { return x; }
				}
				class Sub extends Base {
					f = 1;
				}
				(function() {
					let p = track({ marker: 1 });
					let o = new Sub(Object.create(p));
					if (o.f !== 1) throw new Error("prime failed");
				})();
			`)
			evalHelperTestScript(t, cx, "fallback.js", tc.fallback)
			waitForWeakNil(t, trackedProto, tc.name+" old field prototype")
		})
	}
}

func TestManyPrivateAccessors(t *testing.T) {
	const count = 200
	var plainSrc strings.Builder
	plainSrc.WriteString("class Plain {\n")
	for i := range count {
		fmt.Fprintf(&plainSrc, "\t#v%d = %d;\n", i, i)
		fmt.Fprintf(&plainSrc, "\tget #a%d() { return this.#v%d; }\n", i, i)
	}
	for i := range count {
		fmt.Fprintf(&plainSrc, "\tset #a%d(x) { this.#v%d = x; }\n", i, i)
	}
	plainSrc.WriteString("\tcheck() {\n\t\tlet sum = 0;\n")
	for i := range count {
		fmt.Fprintf(&plainSrc, "\t\tthis.#a%d = this.#a%d + 1;\n\t\tsum += this.#a%d;\n", i, i, i)
	}
	plainSrc.WriteString("\t\treturn sum;\n\t}\n}\n")
	fmt.Fprintf(&plainSrc, "if (new Plain().check() !== %d) throw new Error('plain mismatch');\n", count*(count+1)/2)

	var decSrc strings.Builder
	decSrc.WriteString("function id(v) { return v; }\n@id class Dec {\n")
	for i := range count {
		fmt.Fprintf(&decSrc, "\t#v%d = %d;\n", i, i)
		fmt.Fprintf(&decSrc, "\tget #a%d() { return this.#v%d; }\n", i, i)
	}
	for i := range count {
		fmt.Fprintf(&decSrc, "\tset #a%d(x) { this.#v%d = x; }\n", i, i)
	}
	decSrc.WriteString("\tcheck() {\n\t\tlet sum = 0;\n")
	for i := range count {
		fmt.Fprintf(&decSrc, "\t\tthis.#a%d = this.#a%d + 1;\n\t\tsum += this.#a%d;\n", i, i, i)
	}
	decSrc.WriteString("\t\treturn sum;\n\t}\n}\n")
	fmt.Fprintf(&decSrc, "if (new Dec().check() !== %d) throw new Error('decorated mismatch');\n", count*(count+1)/2)

	for _, tc := range []struct {
		name string
		src  string
	}{
		{name: "PlainClass", src: plainSrc.String()},
		{name: "DecoratedClass", src: decSrc.String()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			evalHelperTestScript(t, cx, tc.name+".js", tc.src)
		})
	}
}

func TestCopyDataPropertiesManyExcluded(t *testing.T) {
	const excluded = 200
	const total = 250
	var src strings.Builder
	src.WriteString("const symSkip = Symbol('skip');\nconst symKeep = Symbol('keep');\n")
	src.WriteString("const obj = { [symSkip]: -1, [symKeep]: 999, 0: 100, 1: 101 };\n")
	for i := range total {
		fmt.Fprintf(&src, "obj.k%d = %d;\n", i, i)
	}
	src.WriteString("const { [symSkip]: _s, 0: _z, ")
	for i := range excluded {
		fmt.Fprintf(&src, "k%d: _k%d, ", i, i)
	}
	src.WriteString("...rest } = obj;\n")
	src.WriteString("if (rest[symSkip] !== undefined || rest[symKeep] !== 999) throw new Error('symbol mismatch');\n")
	src.WriteString("if (rest[0] !== undefined || rest[1] !== 101) throw new Error('index mismatch');\n")
	fmt.Fprintf(&src, "for (let i = 0; i < %d; i++) { if ('k' + i in rest) throw new Error('excluded key kept: ' + i); }\n", excluded)
	fmt.Fprintf(&src, "for (let i = %d; i < %d; i++) { if (rest['k' + i] !== i) throw new Error('kept key mismatch: ' + i); }\n", excluded, total)

	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "rest.js", src.String())
}
