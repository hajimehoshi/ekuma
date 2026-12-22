// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"
	"weak"

	"github.com/hajimehoshi/ekuma"
	"github.com/hajimehoshi/ekuma/internal/limits"
	_ "github.com/hajimehoshi/ekuma/intl"
)

func TestDateTimeFormatRejectsPosixrules(t *testing.T) {
	dir := t.TempDir()
	// A TZif v1 file with one UTC time type and no transitions.
	data := make([]byte, 50)
	copy(data, "TZif")
	data[39] = 1 // Number of local time types.
	data[43] = 4 // Number of bytes in the abbreviation table.
	data = append(data, "UTC\x00"...)
	if err := os.WriteFile(filepath.Join(dir, "posixrules"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZONEINFO", dir)

	var vm ekuma.VM
	got := evalLocale(t, vm.InitialRealm(), `
		try {
			new Intl.DateTimeFormat("en", {timeZone: "posixrules"}).resolvedOptions().timeZone;
		} catch (e) {
			String(e instanceof RangeError);
		}
	`)
	if got != "true" {
		t.Errorf("DateTimeFormat with posixrules: got %s, want RangeError", got)
	}
}

func TestParseLocalizedDateString(t *testing.T) {
	var vm ekuma.VM
	if err := vm.SetLocale("wo"); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	vm.SetTimeZone(loc)
	// Wolof's daylight name contains an unmatched opening parenthesis.
	got := evalLocale(t, vm.InitialRealm(), `
		const date = new Date(Date.UTC(2020, 6, 1));
		new Date(Date.parse(date.toString())).toUTCString();
	`)
	if want := "Wed, 01 Jul 2020 00:00:00 GMT"; got != want {
		t.Errorf("parsing the localized Date string: got %q, want %q", got, want)
	}
}

func TestDateStringWithClosingParenthesis(t *testing.T) {
	var vm ekuma.VM
	vm.SetTimeZone(time.FixedZone("Office)", 0))
	got := evalLocale(t, vm.InitialRealm(), `
		const s = new Date(0).toString();
		[s, Date.parse(s)].join();
	`)
	if want := "Thu Jan 01 1970 00:00:00 GMT+0000 (Office)),0"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDateStringWithCustomLocalZone(t *testing.T) {
	t.Setenv("TZ", "UTC")
	original := time.Local
	t.Cleanup(func() { time.Local = original })
	var vm ekuma.VM
	for _, tc := range []struct {
		name   string
		offset int
		want   string
	}{
		{
			name: "Office",
			want: "00:00:00 GMT+0000 (Office)",
		},
		{
			name:   "Europe/Berlin",
			offset: 3 * 60 * 60,
			want:   "03:00:00 GMT+0300 (Europe/Berlin)",
		},
	} {
		time.Local = time.FixedZone(tc.name, tc.offset)
		vm.SetTimeZone(time.Local)
		got := evalLocale(t, vm.InitialRealm(), `new Date(0).toTimeString()`)
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestCancelFormatting checks that a context stops formatting or mapping a long value or a long
// list.
func TestCancelFormatting(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "BigInt.prototype.toLocaleString",
			src:  `((1n << (1n << 23n)) - 1n).toLocaleString()`,
		},
		{
			name: "Intl.NumberFormat.prototype.format with a BigInt",
			src:  `new Intl.NumberFormat().format((1n << (1n << 23n)) - 1n)`,
		},
		{
			name: "a list of locales without elements",
			src:  `Intl.getCanonicalLocales({length: 2 ** 53})`,
		},
		{
			// A Proxy prototype prevents SkipHoles from short-circuiting the huge sparse length.
			name: "Array.prototype.toLocaleString of holes",
			src:  `var a = Object.create(new Proxy({}, {})); a.length = 2 ** 32 - 1; Array.prototype.toLocaleString.call(a)`,
		},
		{
			name: "Greek uppercasing",
			src:  `"I\u0300a".repeat(2 ** 23).toLocaleUpperCase("el")`,
		},
		{
			name: "Lithuanian lowercasing",
			src:  `"I\u0300a".repeat(2 ** 23).toLocaleLowerCase("lt")`,
		},
		{
			// The marks have no boundary of a normalization form between them.
			name: "Lithuanian uppercasing of a run of marks",
			src:  `("a" + "\u0327\u0328\u0301".repeat(2 ** 22)).toLocaleUpperCase("lt")`,
		},
		{
			name: "Greek uppercasing of a run of marks",
			src:  `("\u03b1" + "\u0301\u0308".repeat(2 ** 24)).toLocaleUpperCase("el")`,
		},
		{
			name: "collation of a run of marks",
			src:  `new Intl.Collator().compare("a" + "\u0327\u0328\u0301".repeat(2 ** 22), "b")`,
		},
	} {
		var vm ekuma.VM
		s, err := vm.ParseScript(t.Context(), "test.js", tc.src)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		if _, err := s.Evaluate(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: got %v, want context.DeadlineExceeded", tc.name, err)
		}
		cancel()
	}
}

// TestCancelElementLookups checks that a loop over the elements of an array-like object stops at the
// next element when its context is done.
func TestCancelElementLookups(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "locales",
			src:  `Intl.getCanonicalLocales({ get 0() { cancel(); return "en"; }, 1: "en", length: 2 });`,
		},
		{
			name: "toLocaleString",
			src:  `Array.prototype.toLocaleString.call({ get 0() { cancel(); }, length: 2 });`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var vm ekuma.VM
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if err := vm.Global().Set(t.Context(), "cancel", vm.FuncOf("cancel", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					cancel()
					// Wait until the VM has received the cancellation.
					synctest.Wait()
					return nil, nil
				})); err != nil {
					t.Fatal(err)
				}
				s, err := vm.ParseScript(t.Context(), "test.js", tc.src)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.Evaluate(ctx); !errors.Is(err, context.Canceled) {
					t.Errorf("got %v, want context.Canceled", err)
				}
			})
		})
	}
}

func BenchmarkIntlDurationFormat(b *testing.B) {
	var vm ekuma.VM
	ctx := b.Context()
	initScript, err := vm.ParseScript(b.Context(), "init.js", `
		const dfLong = new Intl.DurationFormat("en-US", { style: "long" });
		const dfDigital = new Intl.DurationFormat("en-US", { style: "digital" });
		const dur = { days: 1, hours: 2, minutes: 3, seconds: 4, milliseconds: 500 };
	`)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := initScript.Evaluate(ctx); err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		src  string
	}{
		{name: "Long", src: `dfLong.format(dur)`},
		{name: "Digital", src: `dfDigital.format(dur)`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s, err := vm.ParseScript(b.Context(), "bench.js", tc.src)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.Evaluate(ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkIntlOptimizations(b *testing.B) {
	var vm ekuma.VM
	ctx := b.Context()
	initScript, err := vm.ParseScript(b.Context(), "init.js", `
		const sparseArr = new Array(2000);
		sparseArr[0] = "start";
		sparseArr[1999] = "end";
		const seg = new Intl.Segmenter("en", { granularity: "word" });
		const text = "The quick brown fox jumps over the lazy dog. ".repeat(20);
		const prCompact = new Intl.PluralRules("en", { notation: "compact" });
	`)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := initScript.Evaluate(ctx); err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		src  string
	}{
		{name: "ArrayToLocaleStringSparse", src: `sparseArr.toLocaleString("en-US")`},
		{name: "SegmenterWordIterate", src: `{ let c = 0; for (const s of seg.segment(text)) c += s.segment.length; c }`},
		{name: "PluralRulesCompactSelect", src: `{ let c = 0; for (let i = 0; i < 200; i++) if (prCompact.select(123456 + i) === "other") c++; c }`},
		{name: "NumberToLocaleString", src: `(1234.5).toLocaleString("en-US")`},
		{name: "NewNumberFormat", src: `new Intl.NumberFormat("en-US")`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s, err := vm.ParseScript(b.Context(), "bench.js", tc.src)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.Evaluate(ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestDateToLocaleStringHostTimeZoneChange(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("the host time zone is the JavaScript host's on js, which time.Local does not change")
	}
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	original := time.Local
	t.Cleanup(func() { time.Local = original })

	var vm ekuma.VM
	realm := vm.InitialRealm()

	time.Local = tokyo
	gotTokyo := evalLocale(t, realm, `
		[new Date(0).toLocaleString("en-US"), new Date(0).toLocaleDateString("en-US"), new Date(0).toLocaleTimeString("en-US")].join("|");
	`)
	if want := "1/1/1970, 9:00:00 AM|1/1/1970|9:00:00 AM"; gotTokyo != want {
		t.Errorf("Asia/Tokyo: got %q, want %q", gotTokyo, want)
	}

	time.Local = newYork
	gotNY := evalLocale(t, realm, `
		[new Date(0).toLocaleString("en-US"), new Date(0).toLocaleDateString("en-US"), new Date(0).toLocaleTimeString("en-US")].join("|");
	`)
	if want := "12/31/1969, 7:00:00 PM|12/31/1969|7:00:00 PM"; gotNY != want {
		t.Errorf("America/New_York: got %q, want %q", gotNY, want)
	}
}

func TestArrayToLocaleStringCancel(t *testing.T) {
	var vm ekuma.VM
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var calls int
	cancelFn := vm.FuncOf("cancelNow", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		cancel()
		return nil, nil
	})
	countFn := vm.FuncOf("recordCall", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		calls++
		return nil, nil
	})
	if err := vm.Global().Set(ctx, "cancelNow", cancelFn); err != nil {
		t.Fatal(err)
	}
	if err := vm.Global().Set(ctx, "recordCall", countFn); err != nil {
		t.Fatal(err)
	}

	s, err := vm.ParseScript(ctx, "cancel.js", `
		const big = "a".repeat(1 << 20);
		let n = 0;
		const elem = {
			toLocaleString() {
				recordCall();
				if (++n === 2) {
					cancelNow();
				}
				return big;
			}
		};
		new Array(128).fill(elem).toLocaleString();
	`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Evaluate(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Evaluate error = %v, want context.Canceled", err)
	}
	if calls > 3 {
		t.Errorf("toLocaleString called %d times after cancellation, want <= 3", calls)
	}
}

func TestNumberPartLifetime(t *testing.T) {
	for _, tc := range []struct {
		name, input, options, kind, want string
	}{
		{
			name:    "trimmed",
			input:   strconv.Quote(strings.Repeat(" ", 12278) + "123456789" + strings.Repeat("1", 4086) + "e-4086"),
			options: "maximumFractionDigits:0, useGrouping:false",
			kind:    "integer",
			want:    "123456789",
		},
		{
			name:    "fraction",
			input:   `"1." + "1".repeat(1500000) + "e0"`,
			options: "minimumFractionDigits:20",
			kind:    "fraction",
			want:    "11111111111111111111",
		},
		{
			name:    "integer",
			input:   `"12345678901234567890." + "1".repeat(1500000)`,
			options: "maximumFractionDigits:0, useGrouping:false",
			kind:    "integer",
			want:    "12345678901234567890",
		},
		{
			name:    "grouped",
			input:   `10n ** 1500000n`,
			options: `minimumFractionDigits:20, useGrouping:"auto"`,
			kind:    "fraction",
			want:    "00000000000000000000",
		},
	} {
		for _, method := range []string{"formatToParts", "formatRangeToParts"} {
			t.Run(tc.name+"/"+method, func(t *testing.T) {
				if tc.name == "grouped" && (testing.Short() || limits.SmallAddressSpace) {
					t.Skip("materializes a million part records")
				}
				var vm ekuma.VM
				var part ekuma.Value
				var ref weak.Pointer[byte]
				func() {
					// The input is observable here. The temporary decimal and
					// formatted buffers are checked in the number package.
					s, err := vm.ParseScript(t.Context(), "parts.js", `
						(() => {
							const x = `+tc.input+`;
							const f = new Intl.NumberFormat("en", {`+tc.options+`});
							const parts = f.`+method+`(x, 2);
							return [x, parts.find(p => p.type === "`+tc.kind+`").value];
						})()`)
					if err != nil {
						t.Fatal(err)
					}
					result, err := s.Evaluate(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					part, err = result.Get(t.Context(), "1")
					if err != nil {
						t.Fatal(err)
					}
					if tc.name != "grouped" {
						input, err := result.Get(t.Context(), "0")
						if err != nil {
							t.Fatal(err)
						}
						ref = weak.Make(unsafe.StringData(input.String()))
						runtime.KeepAlive(input)
					}
				}()
				runtime.GC()
				runtime.GC()
				if ref.Value() != nil {
					t.Error("part retained the input string")
				}
				if got := part.String(); got != tc.want {
					t.Errorf("got %q, want %q", got, tc.want)
				}
			})
		}
	}
}
