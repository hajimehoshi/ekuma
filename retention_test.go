// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"fmt"
	"runtime"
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
			tagStr := tagVal.String()
			wpTag = weak.Make(unsafe.StringData(tagStr))
			runtime.KeepAlive(tagStr)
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
			// 300 KiB > 25% of 1 MiB, so flags stays a sliceText with backingLen = 1 MiB.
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
		bigStr := bigVal.String()
		wpBig = weak.Make(unsafe.StringData(bigStr))
		runtime.KeepAlive(bigStr)
	}()
	waitWeakCollected(t, wpBig, "big string retained via RegExp[Symbol.split] flags slice")
	if got := len(kept.String()); got != 100*1024 {
		t.Errorf("len(captured) = %d, want %d", got, 100*1024)
	}
	runtime.KeepAlive(&vm)
	runtime.KeepAlive(kept)
}

func TestFunctionToStringNoScriptRetention(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	var wpSrc weak.Pointer[byte]
	var kept ekuma.Value
	func() {
		// Make the function > 50% of the script so compile-time attachSource keeps the parent
		// line table, while the trailing comment adds > 4 KiB of extra script source.
		fnBody := "function bigFn() { return `" + strings.Repeat("b", 600*1024) + "`; }"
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
