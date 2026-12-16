// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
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
