// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl_test

import (
	"testing"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/builtin/intl"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	_ "github.com/hajimehoshi/ekuma/intl"
)

func evalRangeError(t *testing.T, cx *engine.ExecutionContext, src string) {
	t.Helper()
	script, err := cx.ParseScript(nil, "test.js", wtf8.String("(() => { try { "+src+"; return 'no error'; } catch (e) { return e instanceof RangeError ? 'ok' : String(e); } })()"))
	if err != nil {
		t.Fatalf("ParseScript(%s): %v", src, err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation(%s): %v", src, err)
	}
	if !v.IsString() || v.String() != "ok" {
		t.Errorf("%s got %s, want RangeError", src, value.DisplayString(v))
	}
}

func TestBigIntLocaleShortOutput(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	defer intl.SetMaxStringLengthForTest(8)()
	script, err := cx.ParseScript(nil, "bigint.js", `
		const x = 10n ** 40000n;
		const options = {notation: "scientific"};
		const nf = new Intl.NumberFormat("en", options);
		nf.format(x) === "1E40000" && x.toLocaleString("en", options) === "1E40000";
	`)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := script.ScriptEvaluation()
	if err != nil || !value.ToBoolean(got) {
		t.Errorf("short scientific output = %v, %v, want true, nil", got, err)
	}
}

func TestBigIntPrecheckAndEvaluationOrder(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	defer intl.SetMaxStringLengthForTest(1000)()

	for _, src := range []string{
		`new Intl.NumberFormat("en").format(1n << 200000n)`,
		`new Intl.NumberFormat("en").formatToParts(1n << 200000n)`,
		`new Intl.NumberFormat("en").formatRange(1n << 200000n, 1n << 200001n)`,
		`new Intl.NumberFormat("en").formatRangeToParts(1n << 200000n, 1n << 200001n)`,
		`new Intl.NumberFormat("en", { notation: "compact" }).format(1n << 200000n)`,
		`(1n << 200000n).toLocaleString("en")`,
	} {
		evalRangeError(t, cx, src)
	}

	// Scientific, engineering, compact (within compact range), and PluralRules.select still work.
	script, err := cx.ParseScript(nil, "bigint_ok.js", `
		const x = 1n << 20000n;
		const sci = new Intl.NumberFormat("en", { notation: "scientific" }).format(x);
		const eng = new Intl.NumberFormat("en", { notation: "engineering" }).format(x);
		const cmp = new Intl.NumberFormat("en", { notation: "compact" }).format(10n ** 15n);
		const pr = new Intl.PluralRules("en").select(x);
		sci.includes("E") && eng.includes("E") && cmp.length > 0 && pr === "other";
	`)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := script.ScriptEvaluation()
	if err != nil || !value.ToBoolean(got) {
		t.Errorf("non-standard notation / PluralRules = %v, %v, want true, nil", got, err)
	}

	// formatRange and formatRangeToParts must run ToPrimitive on both endpoints before
	// throwing RangeError for string length overflow.
	orderScript, err := cx.ParseScript(nil, "bigint_range_order.js", `
		const nf = new Intl.NumberFormat("en");
		const huge = 1n << 200000n;
		const results = [];
		for (const method of ["formatRange", "formatRangeToParts"]) {
			let endCalled = false;
			let errName = "";
			try {
				nf[method](huge, {
					valueOf() {
						endCalled = true;
						throw new TypeError("end boom");
					},
				});
			} catch (e) {
				errName = e.name;
			}
			results.push(endCalled && errName === "TypeError");

			let endCalled2 = false;
			let errName2 = "";
			try {
				nf[method](huge, {
					valueOf() {
						endCalled2 = true;
						return 1;
					},
				});
			} catch (e) {
				errName2 = e.name;
			}
			results.push(endCalled2 && errName2 === "RangeError");
		}
		results.every(Boolean);
	`)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err = orderScript.ScriptEvaluation()
	if err != nil || !value.ToBoolean(got) {
		t.Errorf("formatRange evaluation order = %v, %v, want true, nil", got, err)
	}
}

func TestLocaleCaseFinalLength(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	for _, tc := range []struct {
		src   wtf8.String
		limit int
		want  wtf8.String
	}{
		{
			src:   `"iı".toLocaleUpperCase("tr")`,
			limit: 3,
			want:  "İI",
		},
		{
			src:   `"KIΣ".toLocaleLowerCase("az")`,
			limit: 6,
			want:  "kıς",
		},
		{
			src:   `"ÌKK".toLocaleLowerCase("lt")`,
			limit: 8,
			want:  "i\u0307\u0300kk",
		},
		{
			src:   `"ևſſ".toLocaleUpperCase("hy")`,
			limit: 6,
			want:  "ԵՎSS",
		},
		{
			src:   `"ᾳſ".toLocaleUpperCase("el")`,
			limit: 5,
			want:  "ΑΙS",
		},
	} {
		t.Run(string(tc.src), func(t *testing.T) {
			defer intl.SetMaxStringLengthForTest(tc.limit)()
			script, err := cx.ParseScript(nil, "case.js", tc.src)
			if err != nil {
				t.Fatal(err)
			}
			got, _, err := script.ScriptEvaluation()
			if err != nil || !got.IsString() || got.String() != tc.want {
				t.Errorf("got %v, %v, want %q, nil", value.DisplayString(got), err, tc.want)
			}
		})
	}
}

func TestMaxStringLengthEnforcement(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	t.Run("locale case expansion exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(4)()
		evalRangeError(t, cx, `"iﬃ".toLocaleUpperCase("tr")`)
	})

	t.Run("Intl.Locale options exceed limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(24)()
		evalRangeError(t, cx, `new Intl.Locale("en", { calendar: "gregory", collation: "unicode", numberingSystem: "latn" })`)
	})

	t.Run("Intl.Locale maximize exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(5)()
		evalRangeError(t, cx, `new Intl.Locale("en").maximize()`)
	})

	t.Run("Intl.getCanonicalLocales alias growth exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(18)()
		evalRangeError(t, cx, `Intl.getCanonicalLocales("en-u-ca-islamicc")`)
	})

	t.Run("Intl.DisplayNames.prototype.of exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(5)()
		evalRangeError(t, cx, `new Intl.DisplayNames("en", { type: "language" }).of("en")`)
	})

	t.Run("Intl.NumberFormat.prototype.format exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(16)()
		evalRangeError(t, cx, `new Intl.NumberFormat("en", { useGrouping: false }).format(12345678901234567890n)`)
	})

	t.Run("Intl.NumberFormat.prototype.formatRange exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(16)()
		evalRangeError(t, cx, `new Intl.NumberFormat("en", { useGrouping: false }).formatRange(123456789n, 987654321n)`)
	})

	t.Run("Intl.NumberFormat.prototype.formatRangeToParts exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(16)()
		evalRangeError(t, cx, `new Intl.NumberFormat("en", { useGrouping: false }).formatRangeToParts(123456789n, 987654321n)`)
	})

	t.Run("Intl.NumberFormat.prototype.formatToParts exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(16)()
		evalRangeError(t, cx, `new Intl.NumberFormat("en", { useGrouping: false }).formatToParts(12345678901234567890n)`)
	})

	t.Run("Number.prototype.toLocaleString exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(8)()
		evalRangeError(t, cx, `(123456789).toLocaleString("en")`)
		evalRangeError(t, cx, `(123456789).toLocaleString("en")`)
		evalRangeError(t, cx, `(123456789).toLocaleString("en", { useGrouping: false })`)
	})

	t.Run("BigInt.prototype.toLocaleString exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(16)()
		evalRangeError(t, cx, `(12345678901234567890n).toLocaleString("en-u-nu-mathbold")`)
		evalRangeError(t, cx, `(12345678901234567890n).toLocaleString("en-u-nu-mathbold")`)
		evalRangeError(t, cx, `(12345678901234567890n).toLocaleString("en-u-nu-mathbold", { useGrouping: true })`)
	})

	t.Run("Intl.ListFormat.prototype.format exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(8)()
		evalRangeError(t, cx, `new Intl.ListFormat("en").format(["abcdef", "ghijkl"])`)
	})

	t.Run("Intl.RelativeTimeFormat.prototype.format exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(8)()
		evalRangeError(t, cx, `new Intl.RelativeTimeFormat("en").format(12345, "second")`)
	})
}

func TestListFormatElementLimit(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	t.Run("zero-width separator exceeds element limit", func(t *testing.T) {
		evalRangeError(t, cx, `new Intl.ListFormat("ja", { type: "unit", style: "narrow" }).format(new Array((1 << 19) + 1).fill(""))`)
		evalRangeError(t, cx, `new Intl.ListFormat("ja", { type: "unit", style: "narrow" }).formatToParts(new Array((1 << 19) + 1).fill(""))`)
	})

	t.Run("iterator closed on element limit and type error preserved", func(t *testing.T) {
		src := `(() => {
			let closed = false;
			const limit = 1 << 19;
			const makeIter = (lastVal) => ({
				[Symbol.iterator]() {
					let i = 0;
					return {
						next() {
							if (i < limit) {
								i++;
								return { value: "", done: false };
							}
							if (i === limit) {
								i++;
								return { value: lastVal, done: false };
							}
							return { value: undefined, done: true };
						},
						return() {
							closed = true;
							return { done: true };
						},
					};
				},
			});
			const lf = new Intl.ListFormat("ja", { type: "unit", style: "narrow" });
			let err1;
			try { lf.format(makeIter("")); } catch (e) { err1 = e; }
			const closed1 = closed;
			closed = false;
			let err2;
			try { lf.format(makeIter(123)); } catch (e) { err2 = e; }
			const closed2 = closed;
			return (err1 instanceof RangeError) && closed1 && (err2 instanceof TypeError) && closed2;
		})()`
		script, err := cx.ParseScript(nil, "listlimit.js", wtf8.String(src))
		if err != nil {
			t.Fatalf("ParseScript: %v", err)
		}
		v, _, err := script.ScriptEvaluation()
		if err != nil {
			t.Fatalf("ScriptEvaluation: %v", err)
		}
		if !v.IsBool() || !value.ToBoolean(v) {
			t.Errorf("got %s, want true", value.DisplayString(v))
		}
	})

	t.Run("chunked multi-byte and surrogate formatting", func(t *testing.T) {
		src := `(() => {
			const big = "あ".repeat(30000);
			const lf = new Intl.ListFormat("ja", { type: "unit", style: "narrow" });
			const out = lf.format([big + "\uD800", "\uDC00" + big]);
			return out === big + "\uD800\uDC00" + big;
		})()`
		script, err := cx.ParseScript(nil, "listchunk.js", wtf8.String(src))
		if err != nil {
			t.Fatalf("ParseScript: %v", err)
		}
		v, _, err := script.ScriptEvaluation()
		if err != nil {
			t.Fatalf("ScriptEvaluation: %v", err)
		}
		if !v.IsBool() || !value.ToBoolean(v) {
			t.Errorf("got %s, want true", value.DisplayString(v))
		}
	})
}

func TestListFormatSub4KOwned(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	src := `(() => { const s = new Intl.ListFormat('en').format(['a'.repeat(500), 'b'.repeat(500)]); return [s, s.slice(10, 160)]; })()`
	script, err := cx.ParseScript(nil, "listformat_owned.js", wtf8.String(src))
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	var parent, child value.Value
	cx.Run(func() {
		arr := v.Object()
		parent = cx.Get(arr, value.IndexKey(0))
		child = cx.Get(arr, value.IndexKey(1))
	})
	ps, cs := parent.String(), child.String()
	pBase := uintptr(unsafe.Pointer(unsafe.StringData(string(ps))))
	cBase := uintptr(unsafe.Pointer(unsafe.StringData(string(cs))))
	if !(len(ps) > 0 && len(cs) > 0 && cBase >= pBase && cBase+uintptr(len(cs)) <= pBase+uintptr(len(ps))) {
		t.Errorf("sub-4K ListFormat result did not share backing with slice (parent len=%d, child len=%d)", len(ps), len(cs))
	}
}

func TestNumberFormatToPartsPreservesBacking(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	src := `(() => {
		const nf = new Intl.NumberFormat('en', { useGrouping: false, minimumFractionDigits: 100 });
		const n1 = BigInt('9'.repeat(5000));
		const n2 = BigInt('8'.repeat(5000));
		const parts = nf.formatToParts(n1);
		const rangeParts = nf.formatRangeToParts(n1, n2);
		return [parts[0].value, rangeParts[0].value];
	})()`
	script, err := cx.ParseScript(nil, "numberformat_backing.js", wtf8.String(src))
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	var partVal, rangeVal value.Value
	cx.Run(func() {
		arr := v.Object()
		partVal = cx.Get(arr, value.IndexKey(0))
		rangeVal = cx.Get(arr, value.IndexKey(1))
	})
	const wantBacking = 5000 + 1 + 100
	for name, val := range map[string]value.Value{"formatToParts": partVal, "formatRangeToParts": rangeVal} {
		text, backing := value.StringWithBacking(val)
		if len(text) != 5000 {
			t.Errorf("%s integer part len = %d, want 5000", name, len(text))
		}
		if backing < wantBacking {
			t.Errorf("%s integer part backing = %d, want >= %d", name, backing, wantBacking)
		}
	}
}
