// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"
	"weak"

	"github.com/hajimehoshi/ekuma"
)

func waitWeakCollected[T any](t *testing.T, wp weak.Pointer[T], label string) {
	t.Helper()
	for range 30 {
		runtime.GC()
		if wp.Value() == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Errorf("%s: value was not garbage-collected", label)
}

func TestDatetimeLoadedZonesNoRetention(t *testing.T) {
	ctx := t.Context()
	var wp weak.Pointer[ekuma.VM]
	func() {
		vm := new(ekuma.VM)
		wp = weak.Make(vm)
		if _, err := runScript(ctx, vm, "tz.js", `
			const tz = ("asia" + "/" + "tokyo");
			Temporal.Now.zonedDateTimeISO(tz);
			const huge = "x".repeat(2 * 1024 * 1024) + "2024-01-01T00:00:00+09:00[Asia/Tokyo]";
			Temporal.ZonedDateTime.from(huge.slice(2 * 1024 * 1024));
		`); err != nil {
			t.Fatal(err)
		}
	}()
	waitWeakCollected(t, wp, "datetime.loadedZones")
}

func TestIntlCachesNoRetention(t *testing.T) {
	ctx := t.Context()
	var wp weak.Pointer[ekuma.VM]
	func() {
		vm := new(ekuma.VM)
		wp = weak.Make(vm)
		if _, err := runScript(ctx, vm, "intl.js", `
			const pad = "x".repeat(1024 * 1024);
			const loc = (pad + "en-US-u-ca-gregory-nu-latn").slice(pad.length);
			const style = ("long" + "Offset").slice(0, 10);
			const narrowSym = ("narrow" + "Symbol").slice(0, 12);
			const scientific = ("scien" + "tific").slice(0, 10);
			const currency = (pad + "USD").slice(pad.length);

			new Intl.DateTimeFormat(loc, {
				year: "numeric",
				month: ("nume" + "ric").slice(0, 7),
				day: ("2-di" + "git").slice(0, 7),
				timeZoneName: style,
				timeZone: (pad + "Asia/Tokyo").slice(pad.length),
			}).format(0);
			new Intl.DateTimeFormat(loc, {
				dateStyle: ("medi" + "um").slice(0, 6),
				timeStyle: ("medi" + "um").slice(0, 6),
			}).format(0);
			new Intl.NumberFormat(loc, {
				style: ("curr" + "ency").slice(0, 8),
				currency: currency,
				currencyDisplay: narrowSym,
				notation: scientific,
			}).format(12345.67);
			new Intl.RelativeTimeFormat(loc, {
				style: ("narr" + "ow").slice(0, 6),
				numeric: ("alwa" + "ys").slice(0, 6),
			}).format(-1, "day");
			new Intl.ListFormat(loc, {
				type: ("conj" + "unction").slice(0, 11),
				style: ("narr" + "ow").slice(0, 6),
			}).format(["a", "b"]);
			new Intl.PluralRules(loc, {
				type: ("ordi" + "nal").slice(0, 7),
			}).select(3);
			new Intl.Collator(loc, {
				usage: ("sear" + "ch").slice(0, 6),
				sensitivity: ("vari" + "ant").slice(0, 7),
			}).compare("a", "b");
			new Intl.DisplayNames(loc, {
				type: ("lang" + "uage").slice(0, 8),
				style: ("narr" + "ow").slice(0, 6),
			}).of("en");
			new Intl.DurationFormat(loc, {
				style: ("digi" + "tal").slice(0, 7),
			}).format({ hours: 1, minutes: 2 });
		`); err != nil {
			t.Fatal(err)
		}
	}()
	waitWeakCollected(t, wp, "Intl process-wide caches")
}

func TestRegExpPropertyCacheNoRetention(t *testing.T) {
	ctx := t.Context()
	var wp weak.Pointer[ekuma.VM]
	func() {
		vm := new(ekuma.VM)
		wp = weak.Make(vm)
		src := "/* " + strings.Repeat("a", 1024*1024) + " */\n" +
			`/\p{Basic_Emoji}/v.test("😀"); /\p{General_Category=Letter}/u.test("A");`
		if _, err := runScript(ctx, vm, "props.js", src); err != nil {
			t.Fatal(err)
		}
	}()
	waitWeakCollected(t, wp, "regexp property caches")
}

func TestIndexStringsNoRealmRetention(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	var refs []weak.Pointer[ekuma.Realm]
	for batch := range 4 {
		func() {
			r := vm.NewRealm()
			refs = append(refs, weak.Make(r))
			start := 10 + batch*256
			end := min(1024, start+256)
			src := fmt.Sprintf(`
				const obj = {};
				for (let i = %d; i < %d; i++) obj[i] = 1;
				Object.keys(obj).length;
			`, start, end)
			if _, err := runScriptInRealm(ctx, r, "idx.js", src); err != nil {
				t.Fatal(err)
			}
		}()
	}
	for i, wp := range refs {
		waitWeakCollected(t, wp, fmt.Sprintf("Space.indexStrings realm %d", i))
	}
	runtime.KeepAlive(&vm)
}

func TestCrossRealmSliceNoRetention(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	r1 := vm.NewRealm()
	var wp weak.Pointer[ekuma.Realm]
	var sliced ekuma.Value
	func() {
		r2 := vm.NewRealm()
		wp = weak.Make(r2)
		v, err := runScriptInRealm(ctx, r2, "r2.js", `"a".repeat(100) + "b".repeat(100)`)
		if err != nil {
			t.Fatal(err)
		}
		if err := r1.Global().Set(ctx, "foreignStr", v); err != nil {
			t.Fatal(err)
		}
		sliced, err = runScriptInRealm(ctx, r1, "r1.js", `
			const res = foreignStr.slice(1, 101);
			foreignStr = null;
			res;
		`)
		if err != nil {
			t.Fatal(err)
		}
	}()
	waitWeakCollected(t, wp, "cross-realm slice")
	if got := sliced.String(); len(got) != 100 {
		t.Errorf("len(sliced) = %d, want 100", len(got))
	}
	runtime.KeepAlive(r1)
	runtime.KeepAlive(sliced)
}

func TestMatchResultShapesNoRealmRetention(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	var wp weak.Pointer[ekuma.Realm]
	func() {
		r := vm.NewRealm()
		wp = weak.Make(r)
		if _, err := runScriptInRealm(ctx, r, "exec.js", `
			/(a)(b)/.exec("ab");
			/(a)(b)/d.exec("ab");
		`); err != nil {
			t.Fatal(err)
		}
	}()
	waitWeakCollected(t, wp, "RealmPart.matchResultShapes")
	runtime.KeepAlive(&vm)
}

func TestModuleSourceAndHostNamesNoRetention(t *testing.T) {
	ctx := t.Context()

	t.Run("EvaluatedModule", func(t *testing.T) {
		var vm ekuma.VM
		vm.SetModuleLoader(func(_ context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
			return vm.NewSyntheticModule(req.Specifier, map[string]ekuma.Value{
				"depVal": vm.ValueOf(1),
			}), nil
		})
		var wp weak.Pointer[byte]
		var exportedFn, ns ekuma.Value
		func() {
			src := `import { depVal } from "dep.mjs" with { type: "js" };
export { depVal as reexported };
export const x = depVal + 1;
export function small() { return x; }
// ` + strings.Repeat("a", 2<<20)
			wp = weak.Make(unsafe.StringData(src))
			m, err := vm.ParseModule(ctx, "big.mjs", src)
			if err != nil {
				t.Fatalf("ParseModule: %v", err)
			}
			if _, err := m.Evaluate(ctx); err != nil {
				t.Fatalf("Evaluate: %v", err)
			}
			var err2 error
			ns, err2 = m.Namespace(ctx)
			if err2 != nil {
				t.Fatalf("Namespace: %v", err2)
			}
			exportedFn, err2 = ns.Get(ctx, "small")
			if err2 != nil {
				t.Fatalf("Get(small): %v", err2)
			}
		}()
		waitWeakCollected(t, wp, "evaluated Module source buffer")
		got, err := exportedFn.Invoke(ctx)
		if err != nil || got.Int() != 2 {
			t.Errorf("small() = (%v, %v), want (2, nil)", got, err)
		}
		runtime.KeepAlive(&vm)
		runtime.KeepAlive(ns)
		runtime.KeepAlive(exportedFn)
	})

	t.Run("UnboundModule", func(t *testing.T) {
		var vm ekuma.VM
		var wp weak.Pointer[byte]
		var ns ekuma.Value
		func() {
			src := `export const answer = 42;
export function getAnswer() { return answer; }
// ` + strings.Repeat("b", 2<<20)
			wp = weak.Make(unsafe.StringData(src))
			u, err := ekuma.ParseUnboundModule(ctx, "unbound.mjs", src)
			if err != nil {
				t.Fatalf("ParseUnboundModule: %v", err)
			}
			m := vm.BindModule(u)
			if _, err := m.Evaluate(ctx); err != nil {
				t.Fatalf("Evaluate: %v", err)
			}
			ns, err = m.Namespace(ctx)
			if err != nil {
				t.Fatalf("Namespace: %v", err)
			}
		}()
		waitWeakCollected(t, wp, "UnboundModule source buffer after evaluation")
		got, err := ns.Get(ctx, "answer")
		if err != nil || got.Int() != 42 {
			t.Errorf("answer = (%v, %v), want (42, nil)", got, err)
		}
		runtime.KeepAlive(&vm)
		runtime.KeepAlive(ns)
	})

	t.Run("HostNames", func(t *testing.T) {
		var vm ekuma.VM
		var weaks []weak.Pointer[byte]
		makeSlicedName := func(prefix string) string {
			big := prefix + strings.Repeat("z", 64<<10)
			weaks = append(weaks, weak.Make(unsafe.StringData(big)))
			return big[:len(prefix)]
		}

		var keepScript *ekuma.Script
		var keepUnboundScript *ekuma.UnboundScript
		var keepMod, keepJSONMod, keepSynthMod, keepDefSynthMod *ekuma.Module
		var keepUnboundMod *ekuma.UnboundModule
		var keepFn ekuma.Value
		func() {
			var err error
			keepScript, err = vm.ParseScript(ctx, makeSlicedName("script.js"), "1 + 1")
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			keepUnboundScript, err = ekuma.ParseUnboundScript(ctx, makeSlicedName("unbound.js"), "1 + 1")
			if err != nil {
				t.Fatalf("ParseUnboundScript: %v", err)
			}
			keepMod, err = vm.ParseModule(ctx, makeSlicedName("mod.mjs"), "export const v = 1;")
			if err != nil {
				t.Fatalf("ParseModule: %v", err)
			}
			keepUnboundMod, err = ekuma.ParseUnboundModule(ctx, makeSlicedName("umod.mjs"), "export const v = 1;")
			if err != nil {
				t.Fatalf("ParseUnboundModule: %v", err)
			}
			keepJSONMod, err = vm.ParseJSONModule(ctx, makeSlicedName("data.json"), `{"a":1}`)
			if err != nil {
				t.Fatalf("ParseJSONModule: %v", err)
			}
			keepSynthMod = vm.NewSyntheticModule(makeSlicedName("synth.mjs"), map[string]ekuma.Value{
				makeSlicedName("exp"): vm.ValueOf(7),
			})
			keepDefSynthMod = vm.NewDefaultExportSyntheticModule(makeSlicedName("def.mjs"), vm.ValueOf(8))
			keepFn = vm.FuncOf(makeSlicedName("myFn"), func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				return nil, nil
			})
		}()

		for i, wp := range weaks {
			waitWeakCollected(t, wp, fmt.Sprintf("host name buffer %d", i))
		}
		runtime.KeepAlive(&vm)
		runtime.KeepAlive(keepScript)
		runtime.KeepAlive(keepUnboundScript)
		runtime.KeepAlive(keepMod)
		runtime.KeepAlive(keepUnboundMod)
		runtime.KeepAlive(keepJSONMod)
		runtime.KeepAlive(keepSynthMod)
		runtime.KeepAlive(keepDefSynthMod)
		runtime.KeepAlive(keepFn)
	})
}

func TestIntlLocaleNoRetention(t *testing.T) {
	ctx := t.Context()

	t.Run("ForeignRealmTag", func(t *testing.T) {
		var vm ekuma.VM
		r1 := vm.NewRealm()
		var wp weak.Pointer[ekuma.Realm]
		var loc ekuma.Value
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			tag, err := runScriptInRealm(ctx, r2, "tag.js", `("0en-us-u-ca-gregory").slice(1)`)
			if err != nil {
				t.Fatal(err)
			}
			if err := r1.Global().Set(ctx, "foreignTag", tag); err != nil {
				t.Fatal(err)
			}
			loc, err = runScriptInRealm(ctx, r1, "loc.js", `
				const l = new Intl.Locale(foreignTag);
				foreignTag = null;
				l;
			`)
			if err != nil {
				t.Fatal(err)
			}
		}()
		waitWeakCollected(t, wp, "Intl.Locale foreign realm tag")
		got, err := loc.Call(ctx, "toString")
		if err != nil || got.String() != "en-US-u-ca-gregory" {
			t.Errorf("loc.toString() = (%q, %v), want (%q, nil)", got.String(), err, "en-US-u-ca-gregory")
		}
		runtime.KeepAlive(r1)
		runtime.KeepAlive(loc)
	})

	t.Run("OversizedBackingBuffer", func(t *testing.T) {
		var vm ekuma.VM
		var wpSlice, wpOverridden weak.Pointer[byte]
		var locSlice, locOverridden ekuma.Value
		func() {
			huge := "en-us-u-ca-gregory" + strings.Repeat("x", 2<<20)
			wpSlice = weak.Make(unsafe.StringData(huge))
			if err := vm.Global().Set(ctx, "slicedTag", vm.ValueOf(huge[:18])); err != nil {
				t.Fatal(err)
			}
			var err error
			locSlice, err = runScript(ctx, &vm, "slice.js", `(() => {
				const l = new Intl.Locale(slicedTag);
				slicedTag = null;
				return l;
			})()`)
			if err != nil {
				t.Fatal(err)
			}

			// Huge extension value overridden via options: canonical tag is tiny.
			hugeExt := "en-us-u-ca-" + strings.Repeat("aaaaaaaa-", 16<<10) + "aaaaaaaa"
			wpOverridden = weak.Make(unsafe.StringData(hugeExt))
			if err := vm.Global().Set(ctx, "hugeExtTag", vm.ValueOf(hugeExt)); err != nil {
				t.Fatal(err)
			}
			locOverridden, err = runScript(ctx, &vm, "override.js", `(() => {
				const l = new Intl.Locale(hugeExtTag, { calendar: "gregory" });
				hugeExtTag = null;
				return l;
			})()`)
			if err != nil {
				t.Fatal(err)
			}
		}()
		waitWeakCollected(t, wpSlice, "Intl.Locale sliced Go string buffer")
		waitWeakCollected(t, wpOverridden, "Intl.Locale overridden extension buffer")
		if got, err := locSlice.Call(ctx, "toString"); err != nil || got.String() != "en-US-u-ca-gregory" {
			t.Errorf("locSlice.toString() = (%q, %v), want (%q, nil)", got.String(), err, "en-US-u-ca-gregory")
		}
		if got, err := locOverridden.Call(ctx, "toString"); err != nil || got.String() != "en-US-u-ca-gregory" {
			t.Errorf("locOverridden.toString() = (%q, %v), want (%q, nil)", got.String(), err, "en-US-u-ca-gregory")
		}
		runtime.KeepAlive(&vm)
		runtime.KeepAlive(locSlice)
		runtime.KeepAlive(locOverridden)
	})

	t.Run("KeywordGettersNoRetention", func(t *testing.T) {
		var vm ekuma.VM
		var wpTag weak.Pointer[byte]
		var cal, cals0 ekuma.Value
		func() {
			res, err := runScript(ctx, &vm, "kw.js", `(() => {
				const tag = "en-u-ca-islamic-civil-x-" + "aaaaaaaa-".repeat(32 * 1024) + "aaaaaaaa";
				const loc = new Intl.Locale(tag);
				return [loc.toString(), loc.calendar, loc.getCalendars()[0]];
			})()`)
			if err != nil {
				t.Fatal(err)
			}
			tagVal, err := res.Get(ctx, "0")
			if err != nil {
				t.Fatal(err)
			}
			cal, err = res.Get(ctx, "1")
			if err != nil {
				t.Fatal(err)
			}
			cals0, err = res.Get(ctx, "2")
			if err != nil {
				t.Fatal(err)
			}
			wpTag = weak.Make(ekuma.RawStringData(tagVal))
			runtime.KeepAlive(tagVal)
		}()
		waitWeakCollected(t, wpTag, "Intl.Locale canonical tag retained by keyword getter")
		if got := cal.String(); got != "islamic-civil" {
			t.Errorf("calendar = %q, want %q", got, "islamic-civil")
		}
		if got := cals0.String(); got != "islamic-civil" {
			t.Errorf("getCalendars()[0] = %q, want %q", got, "islamic-civil")
		}
		runtime.KeepAlive(&vm)
		runtime.KeepAlive(cal)
		runtime.KeepAlive(cals0)
	})
}

func TestPropCacheForeignPrototypeChainsNoRetention(t *testing.T) {
	var vm ekuma.VM
	ctx := t.Context()

	if _, err := runScript(ctx, &vm, "setup.js", `
		function readOwn(o) { return o.x; }
		function readAbsent(o) { return o.missing; }
		function writeOwn(o, v) { o.x = v; }
		function addProp(o, v) { o.added = v; }
		function Simple(a) { this.a = a; }
		function makeSimple(proto) {
			Simple.prototype = proto;
			return new Simple(7);
		}
		function Forward() { this.init.apply(this, arguments); }
		function initMethod(a) { this.a = a; }
		function makeForward(proto) {
			Forward.prototype = proto;
			return new Forward(9);
		}
	`); err != nil {
		t.Fatal(err)
	}
	readOwn, err := vm.Global().Get(ctx, "readOwn")
	if err != nil {
		t.Fatal(err)
	}
	readAbsent, err := vm.Global().Get(ctx, "readAbsent")
	if err != nil {
		t.Fatal(err)
	}
	writeOwn, err := vm.Global().Get(ctx, "writeOwn")
	if err != nil {
		t.Fatal(err)
	}
	addProp, err := vm.Global().Get(ctx, "addProp")
	if err != nil {
		t.Fatal(err)
	}
	makeSimple, err := vm.Global().Get(ctx, "makeSimple")
	if err != nil {
		t.Fatal(err)
	}
	makeForward, err := vm.Global().Get(ctx, "makeForward")
	if err != nil {
		t.Fatal(err)
	}
	initMethod, err := vm.Global().Get(ctx, "initMethod")
	if err != nil {
		t.Fatal(err)
	}

	const numRealms = 4
	var weaks []weak.Pointer[byte]
	func() {
		for _, hops := range []int{1, 2} {
			for i := range numRealms {
				r2 := vm.NewRealm()
				buf := make([]byte, 64<<10)
				weaks = append(weaks, weak.Make(&buf[0]))
				if err := r2.Global().Set(ctx, "sentinel", r2.NewArrayBuffer(buf)); err != nil {
					t.Fatal(err)
				}
				if err := r2.Global().Set(ctx, "initMethod", initMethod); err != nil {
					t.Fatal(err)
				}
				foreignProto, err := runScriptInRealm(ctx, r2, "proto.js", `({ init: initMethod })`)
				if err != nil {
					t.Fatal(err)
				}
				if err := vm.Global().Set(ctx, "fp", foreignProto); err != nil {
					t.Fatal(err)
				}
				var obj, proto ekuma.Value
				if hops == 1 {
					obj, err = runScript(ctx, &vm, "one_hop.js", `Object.assign(Object.create(fp), { x: 10 })`)
					proto = foreignProto
				} else {
					proto, err = runScript(ctx, &vm, "two_hop_proto.js", `Object.create(fp)`)
					if err == nil {
						if err = vm.Global().Set(ctx, "mp", proto); err != nil {
							t.Fatal(err)
						}
						obj, err = runScript(ctx, &vm, "two_hop.js", `Object.assign(Object.create(mp), { x: 10 })`)
					}
				}
				if err != nil {
					t.Fatalf("hops=%d realm=%d setup: %v", hops, i, err)
				}
				got, err := readOwn.Invoke(ctx, obj)
				if err != nil || got.Int() != 10 {
					t.Fatalf("readOwn(hops=%d, realm=%d) = (%v, %v), want (10, nil)", hops, i, got, err)
				}
				if _, err := readAbsent.Invoke(ctx, obj); err != nil {
					t.Fatalf("readAbsent: %v", err)
				}
				if _, err := writeOwn.Invoke(ctx, obj, 20); err != nil {
					t.Fatalf("writeOwn: %v", err)
				}
				if _, err := addProp.Invoke(ctx, obj, 30); err != nil {
					t.Fatalf("addProp: %v", err)
				}
				sInst, err := makeSimple.Invoke(ctx, proto)
				if err != nil {
					t.Fatalf("makeSimple: %v", err)
				}
				if a, err := sInst.Get(ctx, "a"); err != nil || a.Int() != 7 {
					t.Fatalf("Simple.a = (%v, %v), want (7, nil)", a, err)
				}
				fInst, err := makeForward.Invoke(ctx, proto)
				if err != nil {
					t.Fatalf("makeForward: %v", err)
				}
				if a, err := fInst.Get(ctx, "a"); err != nil || a.Int() != 9 {
					t.Fatalf("Forward.a = (%v, %v), want (9, nil)", a, err)
				}
			}
		}
		if _, err := runScript(ctx, &vm, "cleanup.js", `
			fp = null;
			mp = null;
			Simple.prototype = {};
			Forward.prototype = {};
		`); err != nil {
			t.Fatal(err)
		}
	}()

	for i, wp := range weaks {
		waitWeakCollected(t, wp, fmt.Sprintf("foreign prototype chain realm %d", i))
	}
	runtime.KeepAlive(&vm)
	runtime.KeepAlive(readOwn)
	runtime.KeepAlive(readAbsent)
	runtime.KeepAlive(writeOwn)
	runtime.KeepAlive(addProp)
	runtime.KeepAlive(makeSimple)
	runtime.KeepAlive(makeForward)
	runtime.KeepAlive(initMethod)
}

func TestRegExpSplitFlagsBackingLenPreserved(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	var wpBig weak.Pointer[byte]
	var kept ekuma.Value
	func() {
		res, err := runScript(ctx, &vm, "split_flags.js", `(() => {
			const big = "y" + "a".repeat((1 << 20) - 1);
			// 300 KiB > 25% of 1 MiB, so flags stays shared with backingLen = 1 MiB in stringMeta.
			const flags = big.slice(0, 300 * 1024);
			let captured;
			const rx = {
				constructor: {
					[Symbol.species]: function(_r, f) {
						// 100 KiB * 4 > 300 KiB, so slicing only detaches if backingLen = 1 MiB was preserved.
						captured = f.slice(0, 100 * 1024);
						return { exec() { return null; } };
					},
				},
				get flags() { return flags; },
			};
			RegExp.prototype[Symbol.split].call(rx, "hello");
			return [big, captured];
		})()`)
		if err != nil {
			t.Fatal(err)
		}
		bigVal, err := res.Get(ctx, "0")
		if err != nil {
			t.Fatal(err)
		}
		kept, err = res.Get(ctx, "1")
		if err != nil {
			t.Fatal(err)
		}
		wpBig = weak.Make(ekuma.RawStringData(bigVal))
		runtime.KeepAlive(bigVal)
	}()
	waitWeakCollected(t, wpBig, "big string retained via RegExp[Symbol.split] flags slice")
	if got := len(kept.String()); got != 100*1024 {
		t.Errorf("len(captured) = %d, want %d", got, 100*1024)
	}
	runtime.KeepAlive(&vm)
	runtime.KeepAlive(kept)
}

func TestFunctionNameNoSourceRetention(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		module bool
	}{
		{
			name:   "ClassDeclaration",
			source: `class LongFunctionName { /*%s*/ } LongFunctionName.name`,
		},
		{
			name:   "ClassExpression",
			source: `(class LongFunctionName { constructor() { /*%s*/ } }).name`,
		},
		{
			name:   "FunctionDeclaration",
			source: `export function LongFunctionName() { /*%s*/ } globalThis.result = LongFunctionName.name`,
			module: true,
		},
		{
			name:   "FunctionExpression",
			source: `(function LongFunctionName() { /*%s*/ }).name`,
		},
		{
			name:   "LocalArrow",
			source: `(() => { const LongFunctionName = () => { /*%s*/ }; return LongFunctionName.name })()`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, name := func() (weak.Pointer[byte], string) {
				ctx := t.Context()
				var vm ekuma.VM
				src := fmt.Sprintf(tc.source, strings.Repeat("x", 2<<20))
				wp := weak.Make(unsafe.StringData(src))
				if tc.module {
					m, err := vm.ParseModule(ctx, "name.mjs", src)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := m.Evaluate(ctx); err != nil {
						t.Fatal(err)
					}
					src = "result"
				}
				v, err := runScript(ctx, &vm, "name.js", src)
				if err != nil {
					t.Fatal(err)
				}
				return wp, v.String()
			}()
			waitWeakCollected(t, source, "source retained by function name")
			if name != "LongFunctionName" {
				t.Errorf("name = %q, want LongFunctionName", name)
			}
			runtime.KeepAlive(name)
		})
	}
}

func TestFunctionToStringNoScriptRetention(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	var wpSrc weak.Pointer[byte]
	var kept ekuma.Value
	func() {
		fnBody := "function bigFn() { return `" + strings.Repeat("b", 100*1024) + "`; }"
		src := fnBody + "\n// " + strings.Repeat("x", 400*1024) + "\nbigFn.toString();"
		wpSrc = weak.Make(unsafe.StringData(src))
		var err error
		kept, err = runScript(ctx, &vm, "fn_tostring.js", src)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := runScript(ctx, &vm, "clear_fn.js", `bigFn = null;`); err != nil {
			t.Fatal(err)
		}
	}()
	waitWeakCollected(t, wpSrc, "parent script source retained by Function.prototype.toString()")
	if !strings.HasPrefix(kept.String(), "function bigFn()") {
		t.Errorf("unexpected Function.prototype.toString() prefix: %q", kept.String()[:min(32, len(kept.String()))])
	}
	runtime.KeepAlive(&vm)
	runtime.KeepAlive(kept)
}

func TestUint8ArrayFromBase64ShrinksOversizedBuffer(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM

	emptyBuf, err := runScript(ctx, &vm, "b64_empty.js", `Uint8Array.fromBase64(" ".repeat(128 * 1024)).buffer`)
	if err != nil {
		t.Fatal(err)
	}
	if b := ekuma.ArrayBufferBytes(emptyBuf); len(b) != 0 || cap(b) != 0 {
		t.Errorf("whitespace-only fromBase64: len=%d cap=%d, want 0, 0", len(b), cap(b))
	}

	smallBuf, err := runScript(ctx, &vm, "b64_small.js", `Uint8Array.fromBase64(" ".repeat(128 * 1024) + "AQID").buffer`)
	if err != nil {
		t.Fatal(err)
	}
	if b := ekuma.ArrayBufferBytes(smallBuf); len(b) != 3 || cap(b) > 16 {
		t.Errorf("whitespace-heavy fromBase64: len=%d cap=%d, want len=3 cap<=16", len(b), cap(b))
	}
}

func TestDefaultClassConstructorToStringNoScriptRetention(t *testing.T) {
	t.Run("LargeDefaultClass", func(t *testing.T) {
		ctx := t.Context()
		var vm ekuma.VM
		var wpSrc weak.Pointer[byte]
		var kept ekuma.Value
		func() {
			cls := "class BigC { m() { return `" + strings.Repeat("c", 100*1024) + "`; } }"
			src := cls + "\n// " + strings.Repeat("x", 400*1024) + "\nBigC.toString();"
			wpSrc = weak.Make(unsafe.StringData(src))
			var err error
			kept, err = runScript(ctx, &vm, "big_class.js", src)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "clear.js", `BigC = null;`); err != nil {
				t.Fatal(err)
			}
		}()
		waitWeakCollected(t, wpSrc, "parent script retained by large default class constructor toString()")
		if !strings.HasPrefix(kept.String(), "class BigC") {
			t.Errorf("unexpected prefix: %q", kept.String()[:min(32, len(kept.String()))])
		}
		runtime.KeepAlive(&vm)
		runtime.KeepAlive(kept)
	})

	t.Run("SmallDefaultClassAfterBudgetExhaustion", func(t *testing.T) {
		ctx := t.Context()
		var vm ekuma.VM
		var wpSrc weak.Pointer[byte]
		var kept ekuma.Value
		func() {
			var sb strings.Builder
			for i := range 3 {
				sb.WriteString("function pad")
				sb.WriteString(strconv.Itoa(i))
				sb.WriteString("() { return `")
				sb.WriteString(strings.Repeat("p", 200*1024))
				sb.WriteString("`; }\n")
			}
			sb.WriteString("class SmallC {}\nSmallC.toString();")
			src := sb.String()
			wpSrc = weak.Make(unsafe.StringData(src))
			var err error
			kept, err = runScript(ctx, &vm, "small_class.js", src)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "clear.js", `pad0 = pad1 = pad2 = SmallC = null;`); err != nil {
				t.Fatal(err)
			}
		}()
		waitWeakCollected(t, wpSrc, "parent script retained by small default class constructor toString()")
		if got := kept.String(); got != "class SmallC {}" {
			t.Errorf("SmallC.toString() = %q, want %q", got, "class SmallC {}")
		}
		runtime.KeepAlive(&vm)
		runtime.KeepAlive(kept)
	})
}

func TestErrorCaptureClipsFrameNames(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	var wpName weak.Pointer[byte]
	var keptErr ekuma.Value
	func() {
		res, err := runScript(ctx, &vm, "err_clip.js", `(() => {
			const bigName = "N".repeat(256 * 1024);
			const obj = { [Symbol.toStringTag]: bigName };
			obj[bigName] = function f(n) {
				if (n <= 0) {
					return new Error("boom");
				}
				return this[bigName](n - 1);
			};
			const e = obj[bigName](15);
			return [bigName, e];
		})()`)
		if err != nil {
			t.Fatal(err)
		}
		bigVal, err := res.Get(ctx, "0")
		if err != nil {
			t.Fatal(err)
		}
		keptErr, err = res.Get(ctx, "1")
		if err != nil {
			t.Fatal(err)
		}
		wpName = weak.Make(ekuma.RawStringData(bigVal))
		runtime.KeepAlive(bigVal)
	}()
	waitWeakCollected(t, wpName, "huge frame name/recv retained by Error before .stack read")
	runtime.KeepAlive(&vm)
	runtime.KeepAlive(keptErr)
}

func TestIntlResolveLocaleNoTagRetention(t *testing.T) {
	cases := []struct {
		name string
		code string
	}{
		{
			name: "DateTimeFormat",
			code: `const tag = "en-US-u-ca-islamic-civil-hc-h23-x" + "-aaaaaaaa".repeat(32 * 1024);
				const fmt = new Intl.DateTimeFormat(tag);
				return [tag, fmt];`,
		},
		{
			name: "Collator",
			code: `const tag = "en-US-u-kf-upper-x" + "-aaaaaaaa".repeat(32 * 1024);
				const fmt = new Intl.Collator(tag);
				return [tag, fmt];`,
		},
		{
			name: "NumberFormat",
			code: `const tag = "en-US-u-nu-arab-x" + "-aaaaaaaa".repeat(32 * 1024);
				const fmt = new Intl.NumberFormat(tag);
				return [tag, fmt];`,
		},
		{
			name: "RelativeTimeFormat",
			code: `const tag = "en-US-u-nu-arab-x" + "-aaaaaaaa".repeat(32 * 1024);
				const fmt = new Intl.RelativeTimeFormat(tag);
				return [tag, fmt];`,
		},
		{
			name: "DurationFormat",
			code: `const tag = "en-US-u-nu-arab-x" + "-aaaaaaaa".repeat(32 * 1024);
				const fmt = new Intl.DurationFormat(tag);
				return [tag, fmt];`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			var vm ekuma.VM
			var wpTag weak.Pointer[byte]
			var kept ekuma.Value
			func() {
				res, err := runScript(ctx, &vm, "resolve_ret.js", "(() => {"+tc.code+"})()")
				if err != nil {
					t.Fatal(err)
				}
				tagVal, err := res.Get(ctx, "0")
				if err != nil {
					t.Fatal(err)
				}
				kept, err = res.Get(ctx, "1")
				if err != nil {
					t.Fatal(err)
				}
				wpTag = weak.Make(ekuma.RawStringData(tagVal))
				runtime.KeepAlive(tagVal)
			}()
			waitWeakCollected(t, wpTag, tc.name+" retained huge requested locale tag")
			runtime.KeepAlive(&vm)
			runtime.KeepAlive(kept)
		})
	}
}

func TestBestAvailableLocaleNoRetention(t *testing.T) {
	t.Run("HugeVariants", func(t *testing.T) {
		ctx := t.Context()
		var vm ekuma.VM
		var wpTag weak.Pointer[byte]
		var kept ekuma.Value
		func() {
			res, err := runScript(ctx, &vm, "variants.js", `(() => {
				let variants = [];
				for (let i = 0; i < 4000; i++) {
					variants.push("var" + String(i).padStart(4, "0"));
				}
				const tag = "sr-Latn-RS-" + variants.join("-");
				const nf = new Intl.NumberFormat(tag);
				return [tag, nf, nf.resolvedOptions().locale];
			})()`)
			if err != nil {
				t.Fatal(err)
			}
			tagVal, err := res.Get(ctx, "0")
			if err != nil {
				t.Fatal(err)
			}
			kept, err = res.Get(ctx, "1")
			if err != nil {
				t.Fatal(err)
			}
			wpTag = weak.Make(ekuma.RawStringData(tagVal))
			runtime.KeepAlive(tagVal)
		}()
		waitWeakCollected(t, wpTag, "Intl.NumberFormat retained huge variant locale tag")
		runtime.KeepAlive(&vm)
		runtime.KeepAlive(kept)
	})

	t.Run("VMSetLocaleCache", func(t *testing.T) {
		ctx := t.Context()
		var vm ekuma.VM
		var wpTag weak.Pointer[byte]
		func() {
			huge := "en-US-x" + strings.Repeat("-zzzzzzzz", 32*1024)
			wpTag = weak.Make(unsafe.StringData(huge))
			if err := vm.SetLocale(huge); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "loc1.js", `(1).toLocaleString()`); err != nil {
				t.Fatal(err)
			}
			if err := vm.SetLocale("en-US"); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "loc2.js", `(1).toLocaleString()`); err != nil {
				t.Fatal(err)
			}
		}()
		waitWeakCollected(t, wpTag, "realmLocaleCache retained previous VM.SetLocale tag")
		runtime.KeepAlive(&vm)
	})
}

func TestCrossRealmBuiltinsNoRealmRetention(t *testing.T) {
	cases := []struct {
		name   string
		setup  string
		invoke string
	}{
		{
			name:   "LiteralRegExpExec",
			setup:  `globalThis.rx = /ab/;`,
			invoke: `RegExp.prototype.exec.call(other.rx, "ab")[0]`,
		},
		{
			name:   "RegExpSplitFlags",
			setup:  `globalThis.f = "gy";`,
			invoke: `(() => { let cap; const rx = { constructor: { [Symbol.species]: function(r, fl) { cap = fl; return { exec() { return null; } }; } }, get flags() { return other.f; } }; RegExp.prototype[Symbol.split].call(rx, "hi"); return cap; })()`,
		},
		{
			name:   "RegExpMatchAll",
			setup:  `globalThis.s = "ab";`,
			invoke: `/a/g[Symbol.matchAll](other.s)`,
		},
		{
			name:   "JSONRawJSON",
			setup:  `globalThis.s = "123";`,
			invoke: `JSON.rawJSON(other.s)`,
		},
		{
			name:   "NewString",
			setup:  `globalThis.s = "ab";`,
			invoke: `new String(other.s)`,
		},
		{
			name:   "MapASCIICaseUnchanged",
			setup:  `globalThis.s = "abc";`,
			invoke: `String.prototype.toLowerCase.call(other.s)`,
		},
		{
			name:   "ToLocaleLowerCaseUnchanged",
			setup:  `globalThis.s = "abc";`,
			invoke: `String.prototype.toLocaleLowerCase.call(other.s)`,
		},
		{
			name:   "NormalizeUnchanged",
			setup:  `globalThis.s = "abc";`,
			invoke: `String.prototype.normalize.call(other.s)`,
		},
		{
			name:   "ToWellFormedUnchanged",
			setup:  `globalThis.s = "abc";`,
			invoke: `String.prototype.toWellFormed.call(other.s)`,
		},
		{
			name:   "RegExpEscapeUnchanged",
			setup:  `globalThis.s = "_ab";`,
			invoke: `RegExp.escape(other.s)`,
		},
		{
			name:   "EncodeURIUnchanged",
			setup:  `globalThis.s = "abc";`,
			invoke: `encodeURI(other.s)`,
		},
		{
			name:   "DecodeURIUnchanged",
			setup:  `globalThis.s = "abc";`,
			invoke: `decodeURI(other.s)`,
		},
		{
			name:   "UnescapeUnchanged",
			setup:  `globalThis.s = "abc";`,
			invoke: `unescape(other.s)`,
		},
		{
			name:   "IntlSegmenterSegment",
			setup:  `globalThis.s = "ab";`,
			invoke: `new Intl.Segmenter("en").segment(other.s)`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			var vm ekuma.VM
			var wpRealm weak.Pointer[ekuma.Realm]
			var kept ekuma.Value
			func() {
				r2 := vm.NewRealm()
				wpRealm = weak.Make(r2)
				s, err := r2.ParseScript(ctx, "setup.js", tc.setup)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.Evaluate(ctx); err != nil {
					t.Fatal(err)
				}
				if err := vm.Global().Set(ctx, "other", r2.Global()); err != nil {
					t.Fatal(err)
				}
				kept, err = runScript(ctx, &vm, "invoke.js", tc.invoke)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := runScript(ctx, &vm, "clear.js", `delete globalThis.other;`); err != nil {
					t.Fatal(err)
				}
			}()
			waitWeakCollected(t, wpRealm, tc.name+" pinned source realm")
			runtime.KeepAlive(&vm)
			runtime.KeepAlive(kept)
		})
	}
}

func TestLocaleBackingAfterOverride(t *testing.T) {
	var vm ekuma.VM
	ctx := t.Context()
	result, err := runScript(ctx, &vm, "locale.js", `(() => {
		const original = new Intl.Locale("en-u-ca-" + "abcdefgh-".repeat(512) + "gregory-x-" + "abcdefgh-".repeat(512) + "last");
		const changed = new Intl.Locale(original, {calendar: "gregory"});
		const part = original.getCalendars()[0].slice(0, 1800);
		return [original.toString(), changed, part];
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	text, err := result.Get(ctx, "0")
	if err != nil {
		t.Fatal(err)
	}
	changed, err := result.Get(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	part, err := result.Get(ctx, "2")
	if err != nil {
		t.Fatal(err)
	}
	waitWeakCollected(t, weak.Make(ekuma.RawStringData(text)), "overridden locale or sliced calendar")
	runtime.KeepAlive(changed)
	runtime.KeepAlive(part)
}

func TestNumberPartsReleasePaddedInput(t *testing.T) {
	var vm ekuma.VM
	ctx := t.Context()
	result, err := runScript(ctx, &vm, "number.js", `(() => {
		const input = "0".repeat(6000) + "12345678901234567891";
		const nf = new Intl.NumberFormat("en", {useGrouping: false});
		return [input, nf.formatToParts(input.slice(-2200))[0].value];
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	input, err := result.Get(ctx, "0")
	if err != nil {
		t.Fatal(err)
	}
	part, err := result.Get(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if got := part.String(); got != "12345678901234567891" {
		t.Errorf("integer = %q", got)
	}
	if ekuma.StringsAlias(input, part) {
		t.Error("integer part retained the padded string")
	}
}

func TestStringBackingAcrossFunctionAndHost(t *testing.T) {
	var vm ekuma.VM
	ctx := t.Context()
	src := "(function f(){/*" + strings.Repeat("a", 5000) + "*/}).toString()//" + strings.Repeat("b", 4000)
	text, err := runScript(ctx, &vm, "slice.js", src)
	if err != nil {
		t.Fatal(err)
	}
	if err := vm.Global().Set(ctx, "text", text); err != nil {
		t.Fatal(err)
	}
	sub, err := runScript(ctx, &vm, "sub.js", "text.slice(0, 2000)")
	if err != nil {
		t.Fatal(err)
	}
	if ekuma.StringsAlias(text, sub) {
		t.Error("function source slice retained the original script")
	}
	if unsafe.StringData(text.String()) == ekuma.RawStringData(text) {
		t.Error("Go string retained a view into a large script")
	}
	for _, n := range []int{512, 8192} {
		v := vm.ValueOf(strings.Repeat("x", n))
		if unsafe.StringData(v.String()) != ekuma.RawStringData(v) {
			t.Errorf("Value.String copied %d bytes of unsliced ASCII", n)
		}
	}
}

func TestIteratorWindowReleasesOldestOnYield(t *testing.T) {
	var vm ekuma.VM
	ctx := t.Context()
	buf := make([]byte, 4096)
	wp := weak.Make(&buf[0])
	if err := vm.Global().Set(ctx, "first", vm.NewArrayBuffer(buf)); err != nil {
		t.Fatal(err)
	}
	if _, err := runScript(ctx, &vm, "window.js", `
		const windows = Iterator.from({
			next() {
				const value = first;
				first = null;
				return {value, done: false};
			}
		}).windows(2);
		windows.next();
		0;
	`); err != nil {
		t.Fatal(err)
	}
	waitWeakCollected(t, wp, "oldest item in suspended window")
	runtime.KeepAlive(&vm)
}

func TestDetachedFunctionLiterals(t *testing.T) {
	ctx := t.Context()
	for name, expr := range map[string]string{
		"script":          "/a/",
		"module":          "/a/",
		"eval":            "/a/",
		"Function":        "/a/",
		"unboundString":   "''",
		"unboundKey":      "({'': 1})",
		"unboundTemplate": "t``",
	} {
		t.Run(name, func(t *testing.T) {
			var vm ekuma.VM
			source, fn := func() (weak.Pointer[byte], ekuma.Value) {
				// The larger sibling spans most of the actual compiled source, including
				// the private copies made by eval and the Function constructor.
				src := "[(() => { /*" + strings.Repeat("x", 160<<10) + "*/ }).toString(), () => " + expr + "]"
				var pair ekuma.Value
				var err error
				switch name {
				case "module":
					m, err := vm.ParseModule(ctx, "fn.mjs", "globalThis.pair = "+src)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := m.Evaluate(ctx); err != nil {
						t.Fatal(err)
					}
					pair, err = runScript(ctx, &vm, "get.js", "(() => { const p = pair; delete globalThis.pair; return p })()")
				case "eval":
					pair, err = runScript(ctx, &vm, "eval.js", fmt.Sprintf("eval(%q)", src))
				case "Function":
					pair, err = runScript(ctx, &vm, "function.js", fmt.Sprintf("new Function(%q)()", "return "+src))
				case "script":
					pair, err = runScript(ctx, &vm, "fn.js", src)
				default:
					u, err := ekuma.ParseUnboundScript(ctx, "fn.js", src)
					if err != nil {
						t.Fatal(err)
					}
					pair, err = vm.BindScript(u).Evaluate(ctx)
				}
				if err != nil {
					t.Fatal(err)
				}
				text, err := pair.Get(ctx, "0")
				if err != nil {
					t.Fatal(err)
				}
				fn, err := pair.Get(ctx, "1")
				if err != nil {
					t.Fatal(err)
				}
				return weak.Make(ekuma.RawStringData(text)), fn
			}()
			waitWeakCollected(t, source, "parent source retained by "+expr)
			runtime.KeepAlive(fn)
		})
	}
}

func TestDetachedFunctionSourceBudget(t *testing.T) {
	for name, literal := range map[string]string{
		"string": "'%s'",
		"tagged": "t`%s`",
	} {
		t.Run(name, func(t *testing.T) {
			var vm ekuma.VM
			count := 3
			if name == "tagged" {
				count = 2
			}
			src := "[" + strings.Repeat("() => "+fmt.Sprintf(literal, strings.Repeat("x", 512<<10))+",\n", count) + "() => 1][" + strconv.Itoa(count) + "]"
			fn, err := runScript(t.Context(), &vm, "budget.js", src)
			if err != nil {
				t.Fatal(err)
			}
			waitWeakCollected(t, weak.Make(unsafe.StringData(src)), "parent source retained by trailing arrow")
			runtime.KeepAlive(fn)
		})
	}
}

func TestLocaleSliceLifetime(t *testing.T) {
	for name, result := range map[string]string{
		"toString":     "l.toString()",
		"calendar":     "l.calendar",
		"getCalendars": "l.getCalendars()[0]",
		"canonical":    "Intl.getCanonicalLocales(l)[0]",
		"supported":    "Intl.NumberFormat.supportedLocalesOf(l)[0]",
		"single":       "l.calendar",
	} {
		t.Run(name, func(t *testing.T) {
			var vm ekuma.VM
			ctx := t.Context()
			// A 4095-byte tag just misses the one-quarter cutoff for 16379 bytes.
			const prefix = "en-u-ca-abcd-efgh-x"
			original := prefix + strings.Repeat("-abc", 4090)
			rounds := 5
			if name == "single" {
				rounds = 1
			}
			pair, err := runScript(ctx, &vm, "locale.js", fmt.Sprintf(`(() => {
				const original = %q;
				let s = original, l;
				const rounds = %d;
				for (let i = 0; i < rounds; i++) {
					const length = rounds === 1 ? 4095 : %d + 4 * (2048 >> i);
					l = new Intl.Locale(s.slice(0, length));
					s = l.toString();
				}
				return [original, %s];
			})()`, original, rounds, len(prefix), result))
			if err != nil {
				t.Fatal(err)
			}
			input, err := pair.Get(ctx, "0")
			if err != nil {
				t.Fatal(err)
			}
			part, err := pair.Get(ctx, "1")
			if err != nil {
				t.Fatal(err)
			}
			waitWeakCollected(t, weak.Make(ekuma.RawStringData(input)), "locale slice retained its input")
			if got := part.String(); got != "abcd-efgh" && !strings.HasPrefix(got, prefix) {
				t.Errorf("unexpected part %q", part.String())
			}
		})
	}
}

func TestMethodWithoutSuperReleasesHomeObject(t *testing.T) {
	ctx := t.Context()

	t.Run("objectMethod", func(t *testing.T) {
		var vm ekuma.VM
		buf := make([]byte, 4096)
		wp := weak.Make(&buf[0])
		if err := vm.Global().Set(ctx, "big", vm.NewArrayBuffer(buf)); err != nil {
			t.Fatal(err)
		}
		buf = nil
		m, err := runScript(ctx, &vm, "objmethod.js", `(() => {
			const m = ({ big, m() { return 1; } }).m;
			big = null;
			return m;
		})()`)
		if err != nil {
			t.Fatal(err)
		}
		waitWeakCollected(t, wp, "object literal retained by extracted method without super")
		got, err := m.Invoke(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got.Int() != 1 {
			t.Errorf("m() = %v, want 1", got)
		}
	})

	t.Run("objectGetter", func(t *testing.T) {
		var vm ekuma.VM
		buf := make([]byte, 4096)
		wp := weak.Make(&buf[0])
		if err := vm.Global().Set(ctx, "big", vm.NewArrayBuffer(buf)); err != nil {
			t.Fatal(err)
		}
		buf = nil
		g, err := runScript(ctx, &vm, "objgetter.js", `(() => {
			const g = Object.getOwnPropertyDescriptor({ big, get g() { return 2; } }, "g").get;
			big = null;
			return g;
		})()`)
		if err != nil {
			t.Fatal(err)
		}
		waitWeakCollected(t, wp, "object literal retained by extracted getter without super")
		got, err := g.Invoke(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got.Int() != 2 {
			t.Errorf("g() = %v, want 2", got)
		}
	})

	t.Run("classMethod", func(t *testing.T) {
		var vm ekuma.VM
		buf := make([]byte, 4096)
		wpBuf := weak.Make(&buf[0])
		if err := vm.Global().Set(ctx, "big", vm.NewArrayBuffer(buf)); err != nil {
			t.Fatal(err)
		}
		buf = nil
		src := "(() => { class C { /*" + strings.Repeat("x", 64<<10) + "*/ m() { return 3; } } C.big = big; big = null; return C.prototype.m; })()"
		wpSrc := weak.Make(unsafe.StringData(src))
		m, err := runScript(ctx, &vm, "classmethod.js", src)
		if err != nil {
			t.Fatal(err)
		}
		src = ""
		waitWeakCollected(t, wpBuf, "class retained by extracted prototype method without super")
		waitWeakCollected(t, wpSrc, "class source retained by extracted prototype method without super")
		got, err := m.Invoke(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got.Int() != 3 {
			t.Errorf("m() = %v, want 3", got)
		}
	})

	t.Run("classGetter", func(t *testing.T) {
		var vm ekuma.VM
		buf := make([]byte, 4096)
		wp := weak.Make(&buf[0])
		if err := vm.Global().Set(ctx, "big", vm.NewArrayBuffer(buf)); err != nil {
			t.Fatal(err)
		}
		buf = nil
		g, err := runScript(ctx, &vm, "classgetter.js", `(() => {
			class C { get g() { return 4; } }
			C.big = big;
			big = null;
			return Object.getOwnPropertyDescriptor(C.prototype, "g").get;
		})()`)
		if err != nil {
			t.Fatal(err)
		}
		waitWeakCollected(t, wp, "class retained by extracted prototype getter without super")
		got, err := g.Invoke(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got.Int() != 4 {
			t.Errorf("g() = %v, want 4", got)
		}
	})
}

func TestProxyRevocableReleasesProxy(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	buf := make([]byte, 4096)
	wp := weak.Make(&buf[0])
	if err := vm.Global().Set(ctx, "target", vm.NewArrayBuffer(buf)); err != nil {
		t.Fatal(err)
	}
	buf = nil
	revoke, err := runScript(ctx, &vm, "revocable.js", `(() => {
		const { proxy, revoke } = Proxy.revocable(target, {});
		void proxy;
		target = null;
		return revoke;
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	waitWeakCollected(t, wp, "revocable proxy target retained by revoke function")
	for range 2 {
		got, err := revoke.Invoke(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !got.IsUndefined() {
			t.Errorf("revoke() = %v, want undefined", got)
		}
	}
}

func TestHostStringCopyOnEscape(t *testing.T) {
	var vm ekuma.VM
	for _, subLen := range []int{100, 4096} {
		var wp weak.Pointer[byte]
		var kept ekuma.Value
		func() {
			big := strings.Repeat("a", 1<<20)
			wp = weak.Make(unsafe.StringData(big))
			kept = vm.ValueOf(big[:subLen])
		}()
		waitWeakCollected(t, wp, fmt.Sprintf("1 MiB host string retained via ValueOf(big[:%d])", subLen))
		if got := len(kept.String()); got != subLen {
			t.Errorf("len(ValueOf(big[:%d])) = %d, want %d", subLen, got, subLen)
		}
		runtime.KeepAlive(kept)
	}
	runtime.KeepAlive(&vm)
}

func TestHostInvalidUTF8NoBackingRetention(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM

	// Unpolled path (VM.ValueOf) and polled path (Global().Set, > 64 KiB) with invalid UTF-8
	// that collapses into a > 4096 B repaired string.
	for _, tc := range []struct {
		name  string
		input string
		via   string
	}{
		{
			name:  "ValueOf/collapsed-large",
			input: strings.Repeat("a", 5000) + strings.Repeat("\xff", 128*1024),
			via:   "valueOf",
		},
		{
			name:  "ValueOf/small-slack",
			input: strings.Repeat("a", 5000) + "\xff",
			via:   "valueOf",
		},
		{
			name:  "GlobalSet/polled-collapsed",
			input: strings.Repeat("a", 5000) + strings.Repeat("\xff", 128*1024),
			via:   "globalSet",
		},
		{
			name:  "GlobalSet/polled-small-slack",
			input: strings.Repeat("a", 70000) + "\xff",
			via:   "globalSet",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v ekuma.Value
			if tc.via == "valueOf" {
				v = vm.ValueOf(tc.input)
				if err := vm.Global().Set(ctx, "s", v); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := vm.Global().Set(ctx, "s", tc.input); err != nil {
					t.Fatal(err)
				}
				var err error
				v, err = vm.Global().Get(ctx, "s")
				if err != nil {
					t.Fatal(err)
				}
			}
			ekuma.CheckStringInvariants(v)
			sub, err := runScript(ctx, &vm, "slice.js", "s.slice(0, 2000)")
			if err != nil {
				t.Fatal(err)
			}
			if ekuma.StringsAlias(v, sub) {
				t.Errorf("%s: s.slice(0, 2000) aliased oversized backing buffer", tc.name)
			}
			// When the repaired string had slack builder capacity (> len), Value.String() must clone
			// so Go callers do not retain the spare builder capacity.
			if strings.HasSuffix(tc.name, "small-slack") {
				if unsafe.StringData(v.String()) == ekuma.RawStringData(v) {
					t.Errorf("%s: Value.String() aliased string with oversized builder backing", tc.name)
				}
			}
		})
	}
}

func TestNonExclusiveConcatPreservesBacking(t *testing.T) {
	ctx := t.Context()

	t.Run("StringBuf/small-detached-on-fork", func(t *testing.T) {
		var vm ekuma.VM
		// Grow a StringBuf past 4096 B capacity while keeping prev <= 4096 B (3332 B in a >= 4608 B buf).
		if _, err := runScript(ctx, &vm, "small_sb.js", `
			var s = "a".repeat(32);
			for (let i = 0; i < 6; i++) s += "b".repeat(550);
			var prev = s;
			var next = s + "z";
		`); err != nil {
			t.Fatal(err)
		}
		prev, err := vm.Global().Get(ctx, "prev")
		if err != nil {
			t.Fatal(err)
		}
		next, err := vm.Global().Get(ctx, "next")
		if err != nil {
			t.Fatal(err)
		}
		ekuma.CheckStringInvariants(prev)
		ekuma.CheckStringInvariants(next)
		if ekuma.StringsAlias(next, prev) {
			t.Error("small prev still aliased oversized StringBuf after non-exclusive concat")
		}
	})

	t.Run("StringBuf/large-no-realloc-and-realloc", func(t *testing.T) {
		for _, suffixLen := range []int{1, 65536} {
			var vm ekuma.VM
			src := fmt.Sprintf(`
				var s = "a".repeat(32);
				for (let i = 0; i < 10; i++) s += "b".repeat(500);
				var prev = s;
				var next = s + "z".repeat(%d);
				var sub = prev.slice(0, 2000);
			`, suffixLen)
			if _, err := runScript(ctx, &vm, "large_sb.js", src); err != nil {
				t.Fatal(err)
			}
			prev, err := vm.Global().Get(ctx, "prev")
			if err != nil {
				t.Fatal(err)
			}
			sub, err := vm.Global().Get(ctx, "sub")
			if err != nil {
				t.Fatal(err)
			}
			ekuma.CheckStringInvariants(prev)
			if ekuma.StringsAlias(prev, sub) {
				t.Errorf("suffixLen=%d: prev.slice(0, 2000) aliased prev backing", suffixLen)
			}
			if unsafe.StringData(prev.String()) == ekuma.RawStringData(prev) {
				t.Errorf("suffixLen=%d: prev.String() aliased oversized StringBuf backing", suffixLen)
			}
		}
	})

	t.Run("DequeBuf/prepend-and-template", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			code string
		}{
			{
				name: "prepend-small",
				code: `
					var s = "a".repeat(32);
					for (let i = 0; i < 6; i++) s = "b".repeat(550) + s;
					var prev = s;
					var next = "z" + s;
					var sub = prev.slice(0, 1000);
				`,
			},
			{
				name: "prepend-large",
				code: `
					var s = "a".repeat(32);
					for (let i = 0; i < 10; i++) s = "b".repeat(500) + s;
					var prev = s;
					var next = "z" + s;
					var sub = prev.slice(0, 2000);
				`,
			},
			{
				name: "prepend-large-realloc",
				code: `
					var s = "a".repeat(32);
					for (let i = 0; i < 10; i++) s = "b".repeat(500) + s;
					var prev = s;
					var next = "z".repeat(65536) + s;
					var sub = prev.slice(0, 2000);
				`,
			},
			{
				name: "template-large",
				code: `
					var s = "a".repeat(32);
					for (let i = 0; i < 10; i++) s = "b".repeat(250) + s + "c".repeat(250);
					var prev = s;
					var next = ` + "`pre${s}suf`" + `;
					var sub = prev.slice(0, 2000);
				`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var vm ekuma.VM
				if _, err := runScript(ctx, &vm, tc.name+".js", tc.code); err != nil {
					t.Fatal(err)
				}
				prev, err := vm.Global().Get(ctx, "prev")
				if err != nil {
					t.Fatal(err)
				}
				next, err := vm.Global().Get(ctx, "next")
				if err != nil {
					t.Fatal(err)
				}
				sub, err := vm.Global().Get(ctx, "sub")
				if err != nil {
					t.Fatal(err)
				}
				ekuma.CheckStringInvariants(prev)
				ekuma.CheckStringInvariants(next)
				if strings.Contains(tc.name, "small") {
					if ekuma.StringsAlias(next, prev) {
						t.Errorf("%s: small prev still aliased DequeBuf", tc.name)
					}
				} else {
					if ekuma.StringsAlias(prev, sub) {
						t.Errorf("%s: prev.slice() aliased prev backing", tc.name)
					}
					if unsafe.StringData(prev.String()) == ekuma.RawStringData(prev) {
						t.Errorf("%s: prev.String() aliased oversized DequeBuf backing", tc.name)
					}
				}
			})
		}
	})
}

func TestBuilderStringProducersNoBackingRetention(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM

	// Register a Go function with a > 4096 B name to exercise functionSourceTextLimited.
	longFn := vm.FuncOf(strings.Repeat("f", 5000), func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		return ekuma.Undefined(), nil
	})
	if err := vm.Global().Set(ctx, "longFn", longFn); err != nil {
		t.Fatal(err)
	}

	// Build a valid BCP 47 locale with > 4096 B of distinct 8-char variants.
	var variantParts []string
	for i := range 600 {
		variantParts = append(variantParts, fmt.Sprintf("var%05d", i))
	}
	if err := vm.Global().Set(ctx, "longLocale", "en-"+strings.Join(variantParts, "-")); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name        string
		expr        string
		expectClone bool
	}{
		{
			name:        "RegExp.prototype.source",
			expr:        `new RegExp("a".repeat(5000) + "/").source`,
			expectClone: true,
		},
		{
			name:        "RegExp.escape",
			expr:        `RegExp.escape("a".repeat(5000) + ".")`,
			expectClone: true,
		},
		{
			name:        "Error.prototype.stack",
			expr:        `new Error("a".repeat(5000)).stack`,
			expectClone: true,
		},
		{
			name:        "String.prototype.toUpperCase",
			expr:        `("é" + "a".repeat(5000)).toUpperCase()`,
			expectClone: true,
		},
		{
			name:        "String.prototype.toLowerCase",
			expr:        `("É" + "A".repeat(5000)).toLowerCase()`,
			expectClone: true,
		},
		{
			name:        "String.prototype.toLocaleUpperCase",
			expr:        `("i" + "a".repeat(5000)).toLocaleUpperCase("tr")`,
			expectClone: true,
		},
		{
			name:        "String.prototype.toLocaleLowerCase",
			expr:        `("I" + "A".repeat(5000)).toLocaleLowerCase("tr")`,
			expectClone: true,
		},
		{
			name: "String.prototype.normalize",
			expr: `("e\u0301".repeat(3000)).normalize("NFC")`,
		},
		{
			name:        "Function.prototype.toString",
			expr:        `longFn.toString()`,
			expectClone: true,
		},
		{
			name:        "BigInt.prototype.toString/dec",
			expr:        `((1n << 40000n) + 1n).toString(10)`,
			expectClone: true,
		},
		{
			name:        "BigInt.prototype.toString/hex",
			expr:        `((1n << 40000n) + 1n).toString(16)`,
			expectClone: true,
		},
		{
			name:        "BigInt/empty-plus-bigint",
			expr:        `"" + ((1n << 40000n) + 1n)`,
			expectClone: true,
		},
		{
			name:        "BigInt/bigint-plus-empty",
			expr:        `((1n << 40000n) + 1n) + ""`,
			expectClone: true,
		},
		{
			name:        "Intl.NumberFormat.prototype.format",
			expr:        `new Intl.NumberFormat("en-US").format((1n << 40000n) + 1n)`,
			expectClone: true,
		},
		{
			name:        "Intl.NumberFormat.prototype.formatToParts/useGrouping-false",
			expr:        `new Intl.NumberFormat("en-US", { useGrouping: false, minimumFractionDigits: 1 }).formatToParts((1n << 240000n) + 1n).find(p => p.type === "integer").value`,
			expectClone: true,
		},
		{
			name:        "Intl.NumberFormat.prototype.formatRangeToParts/useGrouping-false",
			expr:        `new Intl.NumberFormat("en-US", { useGrouping: false, minimumFractionDigits: 1 }).formatRangeToParts((1n << 240000n) + 1n, (1n << 240000n) + 2n).find(p => p.type === "integer").value`,
			expectClone: true,
		},
		{
			name:        "Intl.DisplayNames.prototype.of/calendar-fallback-code",
			expr:        `new Intl.DisplayNames("en", { type: "calendar", fallback: "code" }).of("AAAA-" + "aaaa-".repeat(14000) + "aaaa")`,
			expectClone: true,
		},
		{
			name:        "Intl.Locale.prototype.variants",
			expr:        `new Intl.Locale(longLocale).variants`,
			expectClone: true,
		},
		{
			name: "Intl.Locale.prototype.baseName",
			expr: `new Intl.Locale(longLocale).baseName`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := runScript(ctx, &vm, "producer.js", "globalThis.__v = ("+tc.expr+"); globalThis.__v")
			if err != nil {
				t.Fatal(err)
			}
			ekuma.CheckStringInvariants(v)
			sub, err := runScript(ctx, &vm, "slice.js", "globalThis.__v.slice(0, 2000)")
			if err != nil {
				t.Fatal(err)
			}
			if ekuma.StringsAlias(v, sub) {
				t.Errorf("%s: slice(0, 2000) aliased oversized backing buffer", tc.name)
			}
			if tc.expectClone && unsafe.StringData(v.String()) == ekuma.RawStringData(v) {
				t.Errorf("%s: Value.String() aliased string with oversized builder backing", tc.name)
			}
		})
	}
}

func TestHostErrorMessageNoBackingRetention(t *testing.T) {
	ctx := t.Context()

	errCases := []struct {
		name string
		err  error
	}{
		{
			name: "errors.Join",
			err:  errors.Join(errors.New(strings.Repeat("a", 5000)), errors.New("b")),
		},
		{
			name: "invalid-UTF8",
			err:  errors.New(strings.Repeat("a", 5000) + "\xff"),
		},
	}

	checkMessage := func(t *testing.T, vm *ekuma.VM, label string, msg ekuma.Value) {
		t.Helper()
		ekuma.CheckStringInvariants(msg)
		if err := vm.Global().Set(ctx, "__msg", msg); err != nil {
			t.Fatal(err)
		}
		sub, err := runScript(ctx, vm, "slice.js", "__msg.slice(0, 1000)")
		if err != nil {
			t.Fatal(err)
		}
		if ekuma.StringsAlias(msg, sub) {
			t.Errorf("%s: message.slice(0, 1000) aliased oversized backing buffer", label)
		}
		if unsafe.StringData(msg.String()) == ekuma.RawStringData(msg) {
			t.Errorf("%s: message.String() aliased string with oversized builder backing", label)
		}
	}

	for _, tc := range errCases {
		t.Run("FuncOf/"+tc.name, func(t *testing.T) {
			var vm ekuma.VM
			fn := vm.FuncOf("fail", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, tc.err
			})
			if err := vm.Global().Set(ctx, "fail", fn); err != nil {
				t.Fatal(err)
			}
			msg, err := runScript(ctx, &vm, "func.js", `(() => { try { fail(); } catch (e) { return e.message; } })()`)
			if err != nil {
				t.Fatal(err)
			}
			checkMessage(t, &vm, "FuncOf/"+tc.name, msg)
		})

		t.Run("SetModuleLoader/"+tc.name, func(t *testing.T) {
			var vm ekuma.VM
			vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
				return nil, tc.err
			})
			if _, err := runScript(ctx, &vm, "mod.js", `
				var caught;
				import("missing.mjs").catch(e => { caught = e.message; });
			`); err != nil {
				t.Fatal(err)
			}
			msg, err := vm.Global().Get(ctx, "caught")
			if err != nil {
				t.Fatal(err)
			}
			checkMessage(t, &vm, "SetModuleLoader/"+tc.name, msg)
		})

		t.Run("PromiseResolver.Reject/"+tc.name, func(t *testing.T) {
			var vm ekuma.VM
			p, res := vm.NewPromise()
			if err := vm.Global().Set(ctx, "p", p); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "promise.js", `
				var caught;
				p.catch(e => { caught = e.message; });
			`); err != nil {
				t.Fatal(err)
			}
			if err := res.Reject(ctx, tc.err); err != nil {
				t.Fatal(err)
			}
			msg, err := vm.Global().Get(ctx, "caught")
			if err != nil {
				t.Fatal(err)
			}
			checkMessage(t, &vm, "PromiseResolver.Reject/"+tc.name, msg)
		})
	}
}

func TestParseInvalidUTF8NoBackingRetention(t *testing.T) {
	ctx := t.Context()

	t.Run("ParseJSONModule", func(t *testing.T) {
		var vm ekuma.VM
		src := `"` + strings.Repeat("a", 70000) + "\xff" + `"`
		m, err := vm.ParseJSONModule(ctx, "bad.json", src)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Evaluate(ctx); err != nil {
			t.Fatal(err)
		}
		ns, err := m.Namespace(ctx)
		if err != nil {
			t.Fatal(err)
		}
		v, err := ns.Get(ctx, "default")
		if err != nil {
			t.Fatal(err)
		}
		ekuma.CheckStringInvariants(v)
		if err := vm.Global().Set(ctx, "__jsonStr", v); err != nil {
			t.Fatal(err)
		}
		sub, err := runScript(ctx, &vm, "slice.js", "__jsonStr.slice(0, 2000)")
		if err != nil {
			t.Fatal(err)
		}
		if ekuma.StringsAlias(v, sub) {
			t.Error("ParseJSONModule: slice(0, 2000) aliased oversized builder backing")
		}
		if unsafe.StringData(v.String()) == ekuma.RawStringData(v) {
			t.Error("ParseJSONModule: Value.String() aliased string with oversized builder backing")
		}
	})

	t.Run("ParseScript/FunctionToString", func(t *testing.T) {
		var vm ekuma.VM
		src := `function f() { return "` + strings.Repeat("a", 70000) + "\xff" + `"; } f.toString();`
		v, err := runScript(ctx, &vm, "bad.js", src)
		if err != nil {
			t.Fatal(err)
		}
		ekuma.CheckStringInvariants(v)
		if err := vm.Global().Set(ctx, "__fnStr", v); err != nil {
			t.Fatal(err)
		}
		sub, err := runScript(ctx, &vm, "slice.js", "__fnStr.slice(0, 2000)")
		if err != nil {
			t.Fatal(err)
		}
		if ekuma.StringsAlias(v, sub) {
			t.Error("ParseScript: f.toString().slice(0, 2000) aliased oversized backing")
		}
	})

	t.Run("ParseUnboundScript/FunctionToString", func(t *testing.T) {
		var vm ekuma.VM
		src := `function f() { return "` + strings.Repeat("a", 70000) + "\xff" + `"; } f.toString();`
		u, err := ekuma.ParseUnboundScript(ctx, "bad_unbound.js", src)
		if err != nil {
			t.Fatal(err)
		}
		v, err := vm.BindScript(u).Evaluate(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ekuma.CheckStringInvariants(v)
		if err := vm.Global().Set(ctx, "__fnStr", v); err != nil {
			t.Fatal(err)
		}
		sub, err := runScript(ctx, &vm, "slice.js", "__fnStr.slice(0, 2000)")
		if err != nil {
			t.Fatal(err)
		}
		if ekuma.StringsAlias(v, sub) {
			t.Error("ParseUnboundScript: f.toString().slice(0, 2000) aliased oversized backing")
		}
	})
}

func TestInstanceofICDoesNotRetainForeignRealmOrDeadConstructors(t *testing.T) {
	ctx := t.Context()

	t.Run("ForeignPrototypeWithPrimitiveLHS", func(t *testing.T) {
		var vm ekuma.VM
		checkFn, err := runScript(ctx, &vm, "check.js", `function check(x, c) { return x instanceof c; } check;`)
		if err != nil {
			t.Fatal(err)
		}
		var wp weak.Pointer[ekuma.Realm]
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			foreignProto, err := runScriptInRealm(ctx, r2, "r2.js", "({})")
			if err != nil {
				t.Fatal(err)
			}
			ctor, err := runScript(ctx, &vm, "ctor.js", `(function Ctor() {})`)
			if err != nil {
				t.Fatal(err)
			}
			if err := ctor.Set(ctx, "prototype", foreignProto); err != nil {
				t.Fatal(err)
			}
			if _, err := checkFn.Invoke(ctx, vm.ValueOf(1), ctor); err != nil {
				t.Fatal(err)
			}
			obj, err := runScript(ctx, &vm, "obj.js", `({})`)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := checkFn.Invoke(ctx, obj, ctor); err != nil {
				t.Fatal(err)
			}
		}()
		waitWeakCollected(t, wp, "foreign realm retained by instanceof inline cache")
		runtime.KeepAlive(checkFn)
		runtime.KeepAlive(&vm)
	})

	t.Run("DeadConstructorsNotRotated", func(t *testing.T) {
		var vm ekuma.VM
		checkFn, err := runScript(ctx, &vm, "check.js", `function check(x, c) { return x instanceof c; } check;`)
		if err != nil {
			t.Fatal(err)
		}
		var wp weak.Pointer[byte]
		func() {
			buf := make([]byte, 1<<20)
			wp = weak.Make(&buf[0])
			if err := vm.Global().Set(ctx, "tmpBuf", vm.NewArrayBuffer(buf)); err != nil {
				t.Fatal(err)
			}
			buf = nil
			ctor1, err := runScript(ctx, &vm, "ctor1.js", `(() => { const b = tmpBuf; tmpBuf = null; return function C1() { return b; }; })()`)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := checkFn.Invoke(ctx, vm.ValueOf(1), ctor1); err != nil {
				t.Fatal(err)
			}
		}()
		ctor2, err := runScript(ctx, &vm, "ctor2.js", `(() => { function C2() {} C2.extra = 1; return C2; })()`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := checkFn.Invoke(ctx, vm.ValueOf(1), ctor2); err != nil {
			t.Fatal(err)
		}
		waitWeakCollected(t, wp, "previous constructor retained by instanceof inline cache")
		runtime.KeepAlive(checkFn)
		runtime.KeepAlive(ctor2)
		runtime.KeepAlive(&vm)
	})
}

func TestOpNewICDoesNotRetainObsoletePrototypesOrConstructors(t *testing.T) {
	ctx := t.Context()

	t.Run("DistinctShapeConstructorsDoNotRotatePrototypes", func(t *testing.T) {
		var vm ekuma.VM
		makeFn, err := runScript(ctx, &vm, "make.js", `function make(C) { return new C(); } make;`)
		if err != nil {
			t.Fatal(err)
		}
		var weaks []weak.Pointer[byte]
		for i := range 6 {
			func() {
				buf := make([]byte, 1<<20)
				weaks = append(weaks, weak.Make(&buf[0]))
				if err := vm.Global().Set(ctx, "tmpBuf", vm.NewArrayBuffer(buf)); err != nil {
					t.Fatal(err)
				}
				buf = nil
				src := fmt.Sprintf(`(() => {
					function C() {}
					C.k%d = 1;
					C.prototype.payload = tmpBuf;
					tmpBuf = null;
					return C;
				})()`, i)
				ctor, err := runScript(ctx, &vm, fmt.Sprintf("ctor%d.js", i), src)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := makeFn.Invoke(ctx, ctor); err != nil {
					t.Fatal(err)
				}
			}()
		}
		finalCtor, err := runScript(ctx, &vm, "final.js", `(() => { function Final() {} Final.finalProp = 1; return Final; })()`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := makeFn.Invoke(ctx, finalCtor); err != nil {
			t.Fatal(err)
		}
		for i, wp := range weaks {
			waitWeakCollected(t, wp, fmt.Sprintf("obsolete constructor %d prototype retained by OpNew inline cache", i))
		}
		runtime.KeepAlive(makeFn)
		runtime.KeepAlive(finalCtor)
		runtime.KeepAlive(&vm)
	})

	t.Run("SimpleCtorClearedOnSwitch", func(t *testing.T) {
		cases := []struct {
			name        string
			setupShared bool
			foreign     bool
			switchSrc   string
		}{
			{
				name:        "same_shape_same_proto_non_simple",
				setupShared: true,
				switchSrc: `(() => {
					function D(x) { this.x = x; if (x < 0) return {}; }
					D.prototype = sharedProto;
					D.tag = null;
					return D;
				})()`,
			},
			{
				name:    "same_shape_foreign_proto",
				foreign: true,
				switchSrc: `(() => {
					function D(x) { this.x = x; }
					D.prototype = foreignProto;
					D.tag = null;
					return D;
				})()`,
			},
			{
				name:      "native_Object",
				switchSrc: `Object`,
			},
			{
				name:      "derived_class",
				switchSrc: `(() => { class Base {} class Derived extends Base { constructor(x) { super(); this.x = x; } } return Derived; })()`,
			},
			{
				name:      "proxy_ctor",
				switchSrc: `new Proxy(function(x) { this.x = x; }, {})`,
			},
			{
				name:      "bound_ctor",
				switchSrc: `(function(x) { this.x = x; }).bind(null)`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var vm ekuma.VM
				makeFn, err := runScript(ctx, &vm, "make.js", `function make(C, x) { return new C(x); } make;`)
				if err != nil {
					t.Fatal(err)
				}
				if tc.setupShared {
					if _, err := runScript(ctx, &vm, "shared.js", `var sharedProto = {};`); err != nil {
						t.Fatal(err)
					}
				}
				if tc.foreign {
					r2 := vm.NewRealm()
					fp, err := runScriptInRealm(ctx, r2, "fp.js", `({})`)
					if err != nil {
						t.Fatal(err)
					}
					if err := vm.Global().Set(ctx, "foreignProto", fp); err != nil {
						t.Fatal(err)
					}
				}
				var wp weak.Pointer[byte]
				func() {
					buf := make([]byte, 1<<20)
					wp = weak.Make(&buf[0])
					if err := vm.Global().Set(ctx, "tmpBuf", vm.NewArrayBuffer(buf)); err != nil {
						t.Fatal(err)
					}
					buf = nil
					ctorSrc := `(() => {
						const b = tmpBuf;
						tmpBuf = null;
						function C1(x) { this.x = x; }
						C1.tag = b;
						return C1;
					})()`
					if tc.setupShared {
						ctorSrc = `(() => {
							const b = tmpBuf;
							tmpBuf = null;
							function C1(x) { this.x = x; }
							C1.prototype = sharedProto;
							C1.tag = b;
							return C1;
						})()`
					}
					// Warm C1 into CacheSimpleCtor (two calls ensure both prototype and simple ctor caches populate).
					ctor1, err := runScript(ctx, &vm, "ctor1.js", ctorSrc)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := makeFn.Invoke(ctx, ctor1, vm.ValueOf(1)); err != nil {
						t.Fatal(err)
					}
					if _, err := makeFn.Invoke(ctx, ctor1, vm.ValueOf(2)); err != nil {
						t.Fatal(err)
					}
				}()
				switchCtor, err := runScript(ctx, &vm, "switch.js", tc.switchSrc)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := makeFn.Invoke(ctx, switchCtor, vm.ValueOf(3)); err != nil {
					t.Fatal(err)
				}
				waitWeakCollected(t, wp, tc.name+": previous simple constructor retained by OpNew inline cache")
				runtime.KeepAlive(makeFn)
				runtime.KeepAlive(switchCtor)
				runtime.KeepAlive(&vm)
			})
		}
	})
}

func TestSimpleCtorClearsStaleCacheOnInvalidation(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	if _, err := runScript(ctx, &vm, "ctor.js", `function C(a) { this.a = a; }`); err != nil {
		t.Fatal(err)
	}

	var wp weak.Pointer[byte]
	func() {
		buf := make([]byte, 1<<20)
		wp = weak.Make(&buf[0])
		if err := vm.Global().Set(ctx, "tmpBuf", vm.NewArrayBuffer(buf)); err != nil {
			t.Fatal(err)
		}
		buf = nil
		if _, err := runScript(ctx, &vm, "warm.js", `
			C.prototype = { tag: tmpBuf };
			tmpBuf = null;
			new C(1);
			new C(2);
		`); err != nil {
			t.Fatal(err)
		}
	}()

	// Replace C.prototype with one whose own setter for "a" causes ResolveSimpleCtor to return nil.
	if _, err := runScript(ctx, &vm, "invalidate.js", `
		C.prototype = Object.defineProperty({}, "a", {
			set() {},
			configurable: true,
		});
		new C(3);
	`); err != nil {
		t.Fatal(err)
	}

	waitWeakCollected(t, wp, "simpleCtor retained old prototype after invalidation")
	runtime.KeepAlive(&vm)
}

func TestForwardCtorClearsStaleEntriesOnEpochChange(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	if _, err := runScript(ctx, &vm, "fctor.js", `
		function F() { this.init.apply(this, arguments); }
		var protoBumper = {};
		var protoChild = Object.create(protoBumper);
	`); err != nil {
		t.Fatal(err)
	}

	var wp weak.Pointer[byte]
	func() {
		buf := make([]byte, 1<<20)
		wp = weak.Make(&buf[0])
		if err := vm.Global().Set(ctx, "tmpBuf", vm.NewArrayBuffer(buf)); err != nil {
			t.Fatal(err)
		}
		buf = nil
		if _, err := runScript(ctx, &vm, "warm.js", `
			(() => {
				const captured = tmpBuf;
				tmpBuf = null;
				F.prototype = {
					init(x) { this.x = x; this._c = captured ? 1 : 0; },
				};
			})();
			new F(1);
			new F(2);
		`); err != nil {
			t.Fatal(err)
		}
	}()

	// Advance protoEpoch and replace F.prototype with a new prototype/method.
	if _, err := runScript(ctx, &vm, "replace.js", `
		protoBumper.bump = 1;
		F.prototype = { init(x) { this.x = x; } };
		new F(3);
	`); err != nil {
		t.Fatal(err)
	}

	waitWeakCollected(t, wp, "forwardCtor retained stale-epoch prototype and closure")
	runtime.KeepAlive(&vm)
}

func TestPropCacheWriteFirstDropsStaleProtoEntries(t *testing.T) {
	ctx := t.Context()

	cases := []struct {
		name     string
		setupSrc string
		seedSrc  string
		freshSrc string
	}{
		{
			name:     "CacheProto",
			setupSrc: `function read(o) { return o.x; }`,
			seedSrc: `
				(() => {
					const b = tmpBuf; tmpBuf = null;
					const p1 = { x: 1, tag: b };
					const p2 = { x: 2, tag: b };
					const p3 = { x: 3, tag: b };
					read(Object.create(p1));
					read(Object.create(p2));
					read(Object.create(p3));
				})();
			`,
			freshSrc: `read(Object.create({ x: 4 }));`,
		},
		{
			name:     "CacheGetter",
			setupSrc: `function read(o) { return o.x; }`,
			seedSrc: `
				(() => {
					const b = tmpBuf; tmpBuf = null;
					const p1 = { get x() { return b ? 1 : 0; } };
					const p2 = { get x() { return b ? 2 : 0; } };
					const p3 = { get x() { return b ? 3 : 0; } };
					read(Object.create(p1));
					read(Object.create(p2));
					read(Object.create(p3));
				})();
			`,
			freshSrc: `read(Object.create({ get x() { return 4; } }));`,
		},
		{
			name:     "CacheSetter",
			setupSrc: `function write(o, v) { o.x = v; }`,
			seedSrc: `
				(() => {
					const b = tmpBuf; tmpBuf = null;
					const p1 = { set x(v) { if (b) this._v = v; } };
					const p2 = { set x(v) { if (b) this._v = v; } };
					const p3 = { set x(v) { if (b) this._v = v; } };
					write(Object.create(p1), 1);
					write(Object.create(p2), 2);
					write(Object.create(p3), 3);
				})();
			`,
			freshSrc: `write(Object.create({ set x(v) { this._v = v; } }), 4);`,
		},
		{
			name:     "CacheAdd",
			setupSrc: `function add(o, v) { o.x = v; }`,
			seedSrc: `
				(() => {
					const b = tmpBuf; tmpBuf = null;
					const p1 = { tag: b };
					const p2 = { tag: b };
					const p3 = { tag: b };
					add(Object.create(p1), 1);
					add(Object.create(p2), 2);
					add(Object.create(p3), 3);
				})();
			`,
			freshSrc: `add(Object.create({}), 4);`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", tc.setupSrc+`
				var protoBumper = {};
				var protoChild = Object.create(protoBumper);
			`); err != nil {
				t.Fatal(err)
			}

			var wp weak.Pointer[byte]
			func() {
				buf := make([]byte, 1<<20)
				wp = weak.Make(&buf[0])
				if err := vm.Global().Set(ctx, "tmpBuf", vm.NewArrayBuffer(buf)); err != nil {
					t.Fatal(err)
				}
				buf = nil
				if _, err := runScript(ctx, &vm, "seed.js", tc.seedSrc); err != nil {
					t.Fatal(err)
				}
			}()

			if _, err := runScript(ctx, &vm, "fresh.js", `
				protoBumper.bump = 1;
				`+tc.freshSrc); err != nil {
				t.Fatal(err)
			}

			waitWeakCollected(t, wp, tc.name+": stale PropCache entries retained dead prototype/closure")
			runtime.KeepAlive(&vm)
		})
	}
}

func TestCrossRealmInlineCacheMutatedProtoNoRetention(t *testing.T) {
	ctx := t.Context()

	t.Run("CacheOwnMutatedToForeignRealm", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			function readX(o) { return o.x; }
			var p = {};
			var o = Object.create(p);
			o.x = 42;
			readX(o);
			readX(o);
		`); err != nil {
			t.Fatal(err)
		}

		var wp weak.Pointer[ekuma.Realm]
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			r2Obj, err := runScriptInRealm(ctx, r2, "r2.js", `({ tag: 1 })`)
			if err != nil {
				t.Fatal(err)
			}
			if err := vm.Global().Set(ctx, "r2Obj", r2Obj); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "mutate.js", `
				Object.setPrototypeOf(p, r2Obj);
				r2Obj = null;
				// Miss with the mutated object (rejected by canCacheEntry) and then a fresh local object.
				readX(o);
				readX({ y: 1, x: 7 });
				p = null;
				o = null;
			`); err != nil {
				t.Fatal(err)
			}
		}()

		waitWeakCollected(t, wp, "CacheOwn mutated to foreign realm retained r2")
		runtime.KeepAlive(&vm)
	})

	t.Run("OpInstanceofForeignBoundAndCustom", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			function check(x, C) { return x instanceof C; }
			function Local() {}
			var inst = new Local();
			check(inst, Local);
			check(inst, Local);
		`); err != nil {
			t.Fatal(err)
		}

		var wp weak.Pointer[ekuma.Realm]
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			r2Ctor, err := runScriptInRealm(ctx, r2, "r2.js", `(function Foreign() {})`)
			if err != nil {
				t.Fatal(err)
			}
			if err := vm.Global().Set(ctx, "r2Ctor", r2Ctor); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "run.js", `
				// Mutate Local's prototype chain to reach r2, then miss with foreign/bound/custom RHS.
				var lp = {};
				Object.setPrototypeOf(Local, lp);
				Object.setPrototypeOf(lp, r2Ctor);
				check(inst, r2Ctor);
				check(inst, Local.bind(null));
				check(inst, { [Symbol.hasInstance]() { return false; } });
				r2Ctor = null;
				lp = null;
				Local = null;
				inst = null;
			`); err != nil {
				t.Fatal(err)
			}
		}()

		waitWeakCollected(t, wp, "OpInstanceof retained foreign realm r2")
		runtime.KeepAlive(&vm)
	})

	t.Run("OpNewMutatedCtorProto", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			function make(C) { return new C(1); }
			var cp = {};
			function Ctor(a) { this.a = a; }
			Object.setPrototypeOf(Ctor, cp);
			make(Ctor);
			make(Ctor);
		`); err != nil {
			t.Fatal(err)
		}

		var wp weak.Pointer[ekuma.Realm]
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			r2Obj, err := runScriptInRealm(ctx, r2, "r2.js", `({})`)
			if err != nil {
				t.Fatal(err)
			}
			if err := vm.Global().Set(ctx, "r2Obj", r2Obj); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "mutate.js", `
				Object.setPrototypeOf(cp, r2Obj);
				Ctor.prototype = r2Obj;
				r2Obj = null;
				make(Ctor);
				function Fresh(a) { this.a = a; }
				make(Fresh);
				cp = null;
				Ctor = null;
			`); err != nil {
				t.Fatal(err)
			}
		}()

		waitWeakCollected(t, wp, "OpNew mutated constructor prototype retained r2")
		runtime.KeepAlive(&vm)
	})

	t.Run("CacheOwnHitAfterProtoEpochEvictsForeignSecond", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			function readX(o) { return o.x; }
			function writeX(o, v) { o.x = v; }
			var p = {};
			var o = Object.create(p);
			o.x = 1;
			var local = { y: 1, x: 2 };
			readX(o);
			readX(local);
			writeX(o, 10);
			writeX(local, 20);
		`); err != nil {
			t.Fatal(err)
		}

		var wp weak.Pointer[ekuma.Realm]
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			r2Obj, err := runScriptInRealm(ctx, r2, "r2.js", `({ tag: 1 })`)
			if err != nil {
				t.Fatal(err)
			}
			if err := vm.Global().Set(ctx, "r2Obj", r2Obj); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "mutate.js", `
				Object.setPrototypeOf(p, r2Obj);
				r2Obj = null;
				p = null;
				o = null;
				// Hitting local's CacheOwn entry after protoEpoch bump must prune the foreign second entry.
				if (readX(local) !== 20) throw new Error("readX mismatch");
				writeX(local, 30);
				if (readX(local) !== 30) throw new Error("writeX mismatch");
			`); err != nil {
				t.Fatal(err)
			}
		}()

		waitWeakCollected(t, wp, "CacheOwn hit after protoEpoch retained foreign second entry")
		runtime.KeepAlive(&vm)
	})

	t.Run("GetAndSetNamedEarlyReturnPrunesForeignCache", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			function readX(o) { return o.x; }
			function writeX(o, v) { o.x = v; }
			var p = {};
			var o = Object.create(p);
			o.x = 1;
			readX(o);
			writeX(o, 2);
		`); err != nil {
			t.Fatal(err)
		}

		var wp weak.Pointer[ekuma.Realm]
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			r2Obj, err := runScriptInRealm(ctx, r2, "r2.js", `({})`)
			if err != nil {
				t.Fatal(err)
			}
			if err := vm.Global().Set(ctx, "r2Obj", r2Obj); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "mutate.js", `
				Object.setPrototypeOf(p, r2Obj);
				r2Obj = null;
				p = null;
				o = null;
				// Proxy early return in getNamed and frozen-object early return in setNamed must prune.
				readX(new Proxy({ x: 9 }, {}));
				writeX(Object.freeze({}), 3);
			`); err != nil {
				t.Fatal(err)
			}
		}()

		waitWeakCollected(t, wp, "getNamed/setNamed early return retained foreign realm")
		runtime.KeepAlive(&vm)
	})

	t.Run("ForwardCtorClearReleasesInitSimpleCtor", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			function F() { this.init.apply(this, arguments); }
			function initFn(a) { this.a = a; }
			var p = {};
			var oldProto = Object.create(p);
			oldProto.init = initFn;
			F.prototype = oldProto;
			new F(1);
			new F(2);
		`); err != nil {
			t.Fatal(err)
		}

		var wp weak.Pointer[ekuma.Realm]
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			r2Obj, err := runScriptInRealm(ctx, r2, "r2.js", `({})`)
			if err != nil {
				t.Fatal(err)
			}
			if err := vm.Global().Set(ctx, "r2Obj", r2Obj); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "mutate.js", `
				Object.setPrototypeOf(p, r2Obj);
				r2Obj = null;
				p = null;
				oldProto = null;
				// Replace F.prototype with a non-matching prototype so forwardCtor.clearStale runs
				// while initFn stays alive.
				F.prototype = {};
				try { new F(3); } catch (e) {}
			`); err != nil {
				t.Fatal(err)
			}
		}()

		waitWeakCollected(t, wp, "forwardCtor clearing retained foreign realm via initFn.simpleCtor")
		runtime.KeepAlive(&vm)
	})

	t.Run("OpDefineFieldKAndDefinePublicFieldEpochCheck", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			const k = "f";
			class Base { constructor(x) { return x; } }
			class SubStatic extends Base { f = 1; }
			class SubComputed extends Base { [k] = 1; }
			var p = {};
			new SubStatic(Object.create(p));
			new SubStatic(Object.create(p));
			new SubComputed(Object.create(p));
			new SubComputed(Object.create(p));
		`); err != nil {
			t.Fatal(err)
		}

		var wp weak.Pointer[ekuma.Realm]
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			r2Obj, err := runScriptInRealm(ctx, r2, "r2.js", `({})`)
			if err != nil {
				t.Fatal(err)
			}
			if err := vm.Global().Set(ctx, "r2Obj", r2Obj); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "mutate.js", `
				Object.setPrototypeOf(p, r2Obj);
				r2Obj = null;
				// Re-run with the same shape after protoEpoch advanced: must miss and evict.
				new SubStatic(Object.create(p));
				new SubComputed(Object.create(p));
				p = null;
			`); err != nil {
				t.Fatal(err)
			}
		}()

		waitWeakCollected(t, wp, "OpDefineFieldK/definePublicField retained foreign realm after epoch bump")
		runtime.KeepAlive(&vm)
	})

	t.Run("OpNewNonSimpleCtorEpochCheck", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			function make(C) { return new C(); }
			function NonSimple() {
				if (Math.random() < 0) return {};
				this.a = 1;
			}
			var p = {};
			NonSimple.prototype = Object.create(p);
			make(NonSimple);
			make(NonSimple);
		`); err != nil {
			t.Fatal(err)
		}

		var wp weak.Pointer[ekuma.Realm]
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			r2Obj, err := runScriptInRealm(ctx, r2, "r2.js", `({})`)
			if err != nil {
				t.Fatal(err)
			}
			if err := vm.Global().Set(ctx, "r2Obj", r2Obj); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "mutate.js", `
				Object.setPrototypeOf(p, r2Obj);
				r2Obj = null;
				// Re-run with NonSimple after protoEpoch advanced: must miss and prune foreign InstanceProto/InstanceShape.
				make(NonSimple);
				NonSimple = null;
				p = null;
			`); err != nil {
				t.Fatal(err)
			}
		}()

		waitWeakCollected(t, wp, "non-simpleCtor OpNew retained foreign realm after epoch bump")
		runtime.KeepAlive(&vm)
	})

	t.Run("ArrayCtorCacheAndArrayIterCacheNoForeignRetention", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			[1, 2].slice(0);
			for (const x of [1, 2]) {}
		`); err != nil {
			t.Fatal(err)
		}

		var wp weak.Pointer[ekuma.Realm]
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			r2Obj, err := runScriptInRealm(ctx, r2, "r2.js", `({})`)
			if err != nil {
				t.Fatal(err)
			}
			if err := vm.Global().Set(ctx, "r2Obj", r2Obj); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "mutate.js", `
				const origIter = Array.prototype[Symbol.iterator];
				r2Obj[Symbol.iterator] = origIter;
				delete Array.prototype[Symbol.iterator];
				Object.setPrototypeOf(Array.prototype, r2Obj);
				// Exercise both RealmArrayCtorPlain and SpaceArrayIterationUnmodified with foreign proto/holder.
				[1, 2].slice(0);
				for (const x of [1, 2]) {}
				// Restore Array.prototype without re-running slice/for-of; caches must not retain r2Obj.
				Object.setPrototypeOf(Array.prototype, Object.prototype);
				Array.prototype[Symbol.iterator] = origIter;
				r2Obj = null;
			`); err != nil {
				t.Fatal(err)
			}
		}()

		waitWeakCollected(t, wp, "arrayCtorCache/arrayIterCache retained foreign realm")
		runtime.KeepAlive(&vm)
	})

	t.Run("RegExpOriginalsDataClearNoRetention", func(t *testing.T) {
		var vm ekuma.VM
		var wp weak.Pointer[ekuma.Realm]
		func() {
			r2 := vm.NewRealm()
			wp = weak.Make(r2)
			r2Obj, err := runScriptInRealm(ctx, r2, "r2.js", `({})`)
			if err != nil {
				t.Fatal(err)
			}
			if err := vm.Global().Set(ctx, "r2Obj", r2Obj); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "mutate.js", `
				// Store r2Obj in RegExp.prototype's slots slice, then populate regExpOriginals.data.
				RegExp.prototype.extra = r2Obj;
				r2Obj = null;
				if (!/a/.test("a")) throw new Error("prime failed");
				// Invalidate regExpOriginals by deleting exec, and grow RegExp.prototype slots
				// so the old slots slice (still holding r2Obj) is only reachable if regExpOriginals.data retains it.
				const savedExec = RegExp.prototype.exec;
				delete RegExp.prototype.exec;
				for (let i = 0; i < 64; i++) {
					RegExp.prototype["pad" + i] = i;
				}
				RegExp.prototype.extra = null;
				// Re-check regExpOriginals: must clear rec.data before reslicing to :0.
				try { /a/.test("a"); } catch (e) {}
				RegExp.prototype.exec = savedExec;
			`); err != nil {
				t.Fatal(err)
			}
		}()

		waitWeakCollected(t, wp, "regExpOriginals.data retained old RegExp.prototype slots slice")
		runtime.KeepAlive(&vm)
	})
}

func TestRealmFuncOfCrossRealmICRetention(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	parent := vm.NewRealm()

	warmup, err := runScriptInRealm(ctx, parent, "warmup.js", `(() => {
		function readV(o) { return o.v; }
		return function exercise(goFn) {
			const p = {};
			Object.defineProperty(p, "v", { get: goFn, configurable: true });
			const o = Object.create(p);
			for (let i = 0; i < 6; i++) {
				readV(o);
			}
		};
	})()`)
	if err != nil {
		t.Fatal(err)
	}

	var wp weak.Pointer[ekuma.Realm]
	func() {
		child := vm.NewRealm()
		wp = weak.Make(child)
		childObj, err := runScriptInRealm(ctx, child, "child.js", `({ tag: "child" })`)
		if err != nil {
			t.Fatal(err)
		}
		goFn := parent.FuncOf("captureChild", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			return childObj, nil
		})
		if _, err := warmup.Invoke(ctx, goFn); err != nil {
			t.Fatal(err)
		}
	}()

	if _, err := runScriptInRealm(ctx, parent, "clear.js", "0"); err != nil {
		t.Fatal(err)
	}

	waitWeakCollected(t, wp, "Realm.FuncOf closure captured child realm in parent IC")
	runtime.KeepAlive(&vm)
	runtime.KeepAlive(parent)
	runtime.KeepAlive(warmup)
}

func TestSuspendDeadObjectGC(t *testing.T) {
	t.Run("RegExpArgAcrossAwait", func(t *testing.T) {
		ctx := t.Context()
		var vm ekuma.VM
		var wp weak.Pointer[byte]
		var resolve ekuma.Value

		func() {
			big := strings.Repeat("a", 256*1024)
			wp = weak.Make(unsafe.StringData(big))
			if err := vm.Global().Set(ctx, "bigPayload", big); err != nil {
				t.Fatal(err)
			}
			res, err := runScript(ctx, &vm, "regexp_arg_await.js", `
				let resolve;
				const p = new Promise(r => { resolve = r; });
				async function run() {
					let s = "";
					for (let i = 0; i < 4; i++) {
						s += "a";
					}
					{
						let dead = bigPayload;
						bigPayload = null;
						if (dead.length === 0) return "";
					}
					const replaced = s.replace(/a/, "b");
					await p;
					return replaced;
				}
				globalThis.pending = run();
				resolve;
			`)
			if err != nil {
				t.Fatal(err)
			}
			resolve = res
		}()

		waitWeakCollected(t, wp, "dead payload retained across await after OpRegExpArg")
		if _, err := resolve.Invoke(ctx); err != nil {
			t.Fatal(err)
		}
		runtime.KeepAlive(&vm)
	})

	t.Run("ForAwaitDeadValue", func(t *testing.T) {
		ctx := t.Context()
		var vm ekuma.VM
		var wp weak.Pointer[byte]
		var resolveNext ekuma.Value

		func() {
			big := strings.Repeat("b", 256*1024)
			wp = weak.Make(unsafe.StringData(big))
			if err := vm.Global().Set(ctx, "bigItem", big); err != nil {
				t.Fatal(err)
			}
			res, err := runScript(ctx, &vm, "for_await_dead.js", `
				let resolveSecond;
				let step = 0;
				const iter = {
					[Symbol.asyncIterator]() { return this; },
					next() {
						step++;
						if (step === 1) {
							const v = bigItem;
							bigItem = null;
							return Promise.resolve({ value: v, done: false });
						}
						return new Promise(r => { resolveSecond = r; });
					}
				};
				async function run() {
					let len = 0;
					for await (const x of iter) {
						len += x.length;
					}
					return len;
				}
				globalThis.pending = run();
				resolveSecond;
			`)
			if err != nil {
				t.Fatal(err)
			}
			resolveNext, err = runScript(ctx, &vm, "get_resolve.js", `resolveSecond`)
			if err != nil {
				t.Fatal(err)
			}
			_ = res
		}()

		waitWeakCollected(t, wp, "previous for-await iteration value retained across next await")
		if _, err := runScript(ctx, &vm, "finish_for_await.js", `resolveSecond({ value: undefined, done: true });`); err != nil {
			t.Fatal(err)
		}
		runtime.KeepAlive(&vm)
		runtime.KeepAlive(resolveNext)
	})

	t.Run("YieldStarDeadValue", func(t *testing.T) {
		ctx := t.Context()
		var vm ekuma.VM
		var wp weak.Pointer[byte]

		func() {
			big := strings.Repeat("c", 256*1024)
			wp = weak.Make(unsafe.StringData(big))
			if err := vm.Global().Set(ctx, "bigYield", big); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(ctx, &vm, "yield_star_dead.js", `
				function* inner() {
					yield 1;
					const v = bigYield;
					bigYield = null;
					return v;
				}
				function* outer() {
					let r = yield* inner();
					const n = r.length;
					r = yield* inner();
					return n + r.length;
				}
				globalThis.gen = outer();
				gen.next();
				gen.next();
			`); err != nil {
				t.Fatal(err)
			}
		}()

		waitWeakCollected(t, wp, "previous yield* result retained across next yield* suspension")
		runtime.KeepAlive(&vm)
	})
}

type slicedBackingHostError struct {
	n  int
	wp *weak.Pointer[byte]
}

func (e *slicedBackingHostError) Error() string {
	big := strings.Repeat("a", 2<<20)
	*e.wp = weak.Make(unsafe.StringData(big))
	return big[:e.n]
}

func TestHostErrorShortSliceNoRetention(t *testing.T) {
	ctx := t.Context()
	for _, n := range []int{4, 32} {
		t.Run(fmt.Sprintf("len=%d", n), func(t *testing.T) {
			var vm ekuma.VM
			var wp weak.Pointer[byte]
			var se *ekuma.ScriptError
			func() {
				fn := vm.FuncOf("fail", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					return nil, &slicedBackingHostError{
						n:  n,
						wp: &wp,
					}
				})
				_, err := fn.Invoke(ctx)
				var ok bool
				se, ok = errors.AsType[*ekuma.ScriptError](err)
				if !ok {
					t.Fatalf("Invoke returned %T (%v), want *ScriptError", err, err)
				}
			}()
			waitWeakCollected(t, wp, fmt.Sprintf("host error %d-byte slice backing buffer", n))
			msg, err := se.Value.Get(ctx, "message")
			if err != nil {
				t.Fatalf("Get message: %v", err)
			}
			if got, want := msg.String(), strings.Repeat("a", n); got != want {
				t.Errorf("message = %q, want %q", got, want)
			}
			runtime.KeepAlive(se)
			runtime.KeepAlive(&vm)
		})
	}
}

func TestSymbolValueNoRealmRetention(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	var wp weak.Pointer[ekuma.Realm]
	var sym ekuma.Value
	func() {
		r := vm.NewRealm()
		wp = weak.Make(r)
		var err error
		sym, err = runScriptInRealm(ctx, r, "sym.js", `Symbol("desc")`)
		if err != nil {
			t.Fatal(err)
		}
	}()
	waitWeakCollected(t, wp, "secondary realm retained by Symbol Value")
	if sym.Type() != ekuma.TypeSymbol {
		t.Errorf("sym.Type() = %v, want TypeSymbol", sym.Type())
	}
	if sym.String() != "<symbol>" {
		t.Errorf("sym.String() = %q, want %q", sym.String(), "<symbol>")
	}
	if !sym.Equal(sym) || !vm.ValueOf(sym).Equal(sym) {
		t.Error("Symbol Value identity did not survive realm collection")
	}
	obj := vm.ValueOf(map[string]any{})
	if err := obj.SetWithValueKey(ctx, sym, 42); err != nil {
		t.Fatalf("SetWithValueKey: %v", err)
	}
	got, err := obj.GetWithValueKey(ctx, sym)
	if err != nil {
		t.Fatalf("GetWithValueKey: %v", err)
	}
	if got.Int() != 42 {
		t.Errorf("obj[sym] = %d, want 42", got.Int())
	}
	runtime.KeepAlive(sym)
	runtime.KeepAlive(&vm)
}

func TestTransCacheReleasedAcrossCallHost(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM

	var wpRealm weak.Pointer[ekuma.Realm]
	var wpKey weak.Pointer[byte]
	var checkedInCallback bool

	var makeRealmFn ekuma.Value
	makeRealmFn = vm.FuncOf("makeRealmFn", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
		r := vm.NewRealm()
		wpRealm = weak.Make(r)
		// Create a large property key string whose backing is tracked via weak.Pointer.
		bigKey := strings.Repeat("k", 16*1024)
		wpKey = weak.Make(unsafe.StringData(bigKey))
		if err := r.Global().Set(ctx, "bigKey", bigKey); err != nil {
			return nil, err
		}
		// Return a function in r that populates Space.transCache with r's shapes and bigKey
		// by creating two objects with the same property transition.
		return runScriptInRealm(ctx, r, "populate.js", `
			(function() {
				const k = globalThis.bigKey;
				const a = {};
				a[k] = 1;
				const b = {};
				b[k] = 2;
				globalThis.bigKey = null;
				return a[k] + b[k];
			})
		`)
	})

	checkCollected := vm.FuncOf("checkCollected", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
		checkedInCallback = true
		waitWeakCollected(t, wpRealm, "discarded realm retained in Space.transCache during callHost")
		waitWeakCollected(t, wpKey, "large property key retained in Space.transCache during callHost")
		return nil, nil
	})

	if err := vm.Global().Set(ctx, "makeRealmFn", makeRealmFn); err != nil {
		t.Fatal(err)
	}
	if err := vm.Global().Set(ctx, "checkCollected", checkCollected); err != nil {
		t.Fatal(err)
	}

	if _, err := runScriptInRealm(ctx, vm.InitialRealm(), "driver.js", `
		function scrub(a, b, c, d, e, f, g, h) {
			return a + b + c + d + e + f + g + h;
		}
		(function() {
			let fn = makeRealmFn();
			fn();
			fn = null;
			scrub(0, 0, 0, 0, 0, 0, 0, 0);
			checkCollected();
		})();
	`); err != nil {
		t.Fatalf("driver.js: %v", err)
	}
	if !checkedInCallback {
		t.Error("checkCollected callback did not run")
	}
	runtime.KeepAlive(&vm)
}

func TestTransCacheNotPinnedByIdleVMAPIs(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM

	t.Run("ValueOf", func(t *testing.T) {
		var wpRealm weak.Pointer[ekuma.Realm]
		var wpKey weak.Pointer[byte]
		func() {
			r := vm.NewRealm()
			wpRealm = weak.Make(r)
			bigKey := strings.Repeat("v", 16*1024)
			wpKey = weak.Make(unsafe.StringData(bigKey))
			// Converting two maps with the same key hits the shape transition table
			// without entering enterBoundary.
			_ = r.ValueOf([]any{
				map[string]any{bigKey: 1},
				map[string]any{bigKey: 2},
			})
		}()
		waitWeakCollected(t, wpRealm, "discarded realm retained in Space.transCache after ValueOf")
		waitWeakCollected(t, wpKey, "large key retained in Space.transCache after ValueOf")
	})

	t.Run("ParseAndBind", func(t *testing.T) {
		unboundScript, err := ekuma.ParseUnboundScript(ctx, "u.js", `const a = { x: 1 }; const b = { x: 2 };`)
		if err != nil {
			t.Fatal(err)
		}
		unboundMod, err := ekuma.ParseUnboundModule(ctx, "u.mjs", `export const a = { x: 1 }; export const b = { x: 2 };`)
		if err != nil {
			t.Fatal(err)
		}
		var wpRealm weak.Pointer[ekuma.Realm]
		func() {
			r := vm.NewRealm()
			wpRealm = weak.Make(r)
			if _, err := r.ParseScript(ctx, "s.js", `const a = { y: 1 }; const b = { y: 2 };`); err != nil {
				t.Fatal(err)
			}
			_ = r.BindScript(unboundScript)
			if _, err := r.ParseModule(ctx, "m.mjs", `export const a = { z: 1 }; export const b = { z: 2 };`); err != nil {
				t.Fatal(err)
			}
			_ = r.BindModule(unboundMod)
		}()
		waitWeakCollected(t, wpRealm, "discarded realm retained in Space.transCache after Parse/Bind")
		runtime.KeepAlive(unboundScript)
		runtime.KeepAlive(unboundMod)
	})

	runtime.KeepAlive(&vm)
}
