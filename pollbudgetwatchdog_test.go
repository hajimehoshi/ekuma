// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma"
	_ "github.com/hajimehoshi/ekuma/intl"
)

func TestPollBudgetWatchdog(t *testing.T) {
	const (
		// 12 MiB allocation-gap budget catches upfront Grow(len(s)) or unpolled multi-megabyte
		// allocations on 4-16 MiB inputs while allowing normal 1.25x slice doubling.
		defaultMaxGap = 12 << 20
		// Tighter budget for operations that should scan or reject without huge output growth.
		tightMaxGap = 8 << 20
	)

	ctx := context.Background()

	t.Run("ParseAndCompile", func(t *testing.T) {
		deepClobberSrc := "let x = 1; function g() { return 1; } " + strings.Repeat("x - (", 400) + "g()" + strings.Repeat(" + 1", 20000) + strings.Repeat(")", 400) + ";"
		binaryChainSrc := "let a = 1" + strings.Repeat(" + 1", 30000) + ";"
		logicalChainSrc := "let o = {a:1}; let v = o" + strings.Repeat(" && o.a", 25000) + ";"
		if runtime.GOARCH == "wasm" {
			// Split chains across statements to stay within the wasm parser's depth and
			// chain length limits while still exercising parser and compiler polling.
			clobberStmt := strings.Repeat("x - (", 200) + "g()" + strings.Repeat(" + 1", 2000) + strings.Repeat(")", 200) + ";"
			deepClobberSrc = "let x = 1; function g() { return 1; } " + strings.Repeat(clobberStmt, 10)
			binaryChainSrc = "let a = 1; " + strings.Repeat("a = 1"+strings.Repeat(" + 1", 2000)+";", 15)
			logicalChainSrc = "let o = {a:1}; let v = o; " + strings.Repeat("v = o"+strings.Repeat(" && o.a", 1000)+";", 25)
		}

		cases := []struct {
			name     string
			src      string
			minPolls uint64
			maxGap   uint64
			wantErr  bool
		}{
			{
				name:     "deep_clobber_check_expr",
				src:      deepClobberSrc,
				minPolls: 2,
				maxGap:   defaultMaxGap,
			},
			{
				name:     "long_left_skewed_binary_chain",
				src:      binaryChainSrc,
				minPolls: 2,
				maxGap:   defaultMaxGap,
			},
			{
				name:     "long_logical_and_member_chain",
				src:      logicalChainSrc,
				minPolls: 2,
				maxGap:   defaultMaxGap,
			},
			{
				name:     "large_string_literal",
				src:      `let s = "` + strings.Repeat("a", 4<<20) + `";`,
				minPolls: 10,
				maxGap:   defaultMaxGap,
			},
			{
				name:     "large_bigint_literal",
				src:      "let b = 0x" + strings.Repeat("f", 200000) + "n;",
				minPolls: 5,
				maxGap:   defaultMaxGap,
			},
			{
				name:     "long_line_syntax_error_position",
				src:      "let a = " + strings.Repeat(" ", 4<<20) + "1 + @;",
				minPolls: 10,
				maxGap:   tightMaxGap,
				wantErr:  true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var err error
				polls, maxGap := ekuma.MeasureParsePoll(0, func(pctx context.Context) {
					_, err = ekuma.ParseUnboundScript(pctx, tc.name+".js", tc.src)
				})
				if tc.wantErr && err == nil {
					t.Errorf("expected parse error, got nil")
				}
				if !tc.wantErr && err != nil {
					t.Errorf("unexpected parse error: %v", err)
				}
				if polls < tc.minPolls {
					t.Errorf("polls = %d, want >= %d", polls, tc.minPolls)
				}
				if !raceEnabled && maxGap > tc.maxGap {
					t.Errorf("maxAllocGap = %d MiB (%d), want <= %d MiB", maxGap>>20, maxGap, tc.maxGap>>20)
				}
			})
		}

		t.Run("error_stack_long_line_position", func(t *testing.T) {
			vm := new(ekuma.VM)
			src := "function f() { " + strings.Repeat(" ", 4<<20) + "return new Error('boom').stack; } f();"
			script, err := vm.ParseScript(ctx, "longline.js", src)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			polls, maxGap := ekuma.MeasureVMPoll(vm, 0, func() {
				_, err = script.Evaluate(ctx)
			})
			if err != nil {
				t.Errorf("Evaluate: %v", err)
			}
			if polls < 10 {
				t.Errorf("polls = %d, want >= 10", polls)
			}
			if !raceEnabled && maxGap > tightMaxGap {
				t.Errorf("maxAllocGap = %d MiB (%d), want <= %d MiB", maxGap>>20, maxGap, tightMaxGap>>20)
			}
		})
	})

	t.Run("GoToJSValueOf", func(t *testing.T) {
		t.Run("wide_slice", func(t *testing.T) {
			vm := new(ekuma.VM)
			wide := make([]any, 200000)
			for i := range wide {
				wide[i] = i
			}
			polls, maxGap := ekuma.MeasureVMPoll(vm, 0, func() {
				if err := vm.Global().Set(ctx, "wide", wide); err != nil {
					t.Errorf("Set: %v", err)
				}
			})
			if polls < 2 {
				t.Errorf("polls = %d, want >= 2", polls)
			}
			if !raceEnabled && maxGap > defaultMaxGap {
				t.Errorf("maxAllocGap = %d MiB (%d), want <= %d MiB", maxGap>>20, maxGap, defaultMaxGap>>20)
			}
		})

		t.Run("wide_map", func(t *testing.T) {
			vm := new(ekuma.VM)
			m := make(map[string]any, 100000)
			for i := range 100000 {
				m["k"+strconv.Itoa(i)] = i
			}
			polls, maxGap := ekuma.MeasureVMPoll(vm, 0, func() {
				if err := vm.Global().Set(ctx, "wide", m); err != nil {
					t.Errorf("Set: %v", err)
				}
			})
			if polls < 1 {
				t.Errorf("polls = %d, want >= 1", polls)
			}
			if !raceEnabled && maxGap > defaultMaxGap {
				t.Errorf("maxAllocGap = %d MiB (%d), want <= %d MiB", maxGap>>20, maxGap, defaultMaxGap>>20)
			}
		})

		t.Run("shared_reference_binary_dag_budget_stop", func(t *testing.T) {
			vm := new(ekuma.VM)
			var node any = 1
			for range 24 {
				node = []any{node, node}
			}
			fn := vm.ValueOf(ekuma.Func(func(ctx context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
				return node, nil
			}))
			if err := vm.Global().Set(ctx, "makeDAG", fn); err != nil {
				t.Fatalf("Set: %v", err)
			}
			script, err := vm.ParseScript(ctx, "dag.js", "makeDAG()")
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			var evalErr error
			polls, maxGap := ekuma.MeasureVMPoll(vm, 5, func() {
				_, evalErr = script.Evaluate(ctx)
			})
			if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("Evaluate error = %v, want ErrPollBudgetExceeded", evalErr)
			}
			if polls < 5 {
				t.Errorf("polls = %d, want >= 5", polls)
			}
			if !raceEnabled && maxGap > tightMaxGap {
				t.Errorf("maxAllocGap = %d MiB (%d), want <= %d MiB", maxGap>>20, maxGap, tightMaxGap>>20)
			}
		})
	})

	// Shared VM with pre-built large string fixtures so setup cost is paid once.
	vm := new(ekuma.VM)
	evalSetup := func(name, src string) {
		t.Helper()
		sc, err := vm.ParseScript(ctx, name, src)
		if err != nil {
			t.Fatalf("ParseScript %s: %v", name, err)
		}
		if _, err := sc.Evaluate(ctx); err != nil {
			t.Fatalf("Evaluate %s: %v", name, err)
		}
	}
	setupScript := `
		const S_ASCII = "a".repeat(4 << 20);
		const S_ASCII_UPPER = "A".repeat(4 << 20);
		const S_HANGUL = "한".repeat(2 << 20); // ~6 MiB, 0xED-heavy
		const S_SURROGATE = "\uD800".repeat(2 << 20); // ~6 MiB of lone surrogates
		const S_WS = "\u3000".repeat(2 << 20) + "x"; // ~6 MiB non-ASCII whitespace
		const S_WS_END = "x" + "\u3000".repeat(2 << 20); // ~6 MiB trailing non-ASCII whitespace
		const S_COMBINING = "a" + "\u0344".repeat(512 << 10); // combining non-starters
		const S_NFKC = "\uFDFA".repeat(200000); // NFKC-expanding
		const S_PERCENT = "a".repeat(4 << 20);
		const S_ENCODE = "a".repeat(4 << 20) + " ";
		const S_ESCAPE_BIG = "a".repeat(4 << 20);
		const S_QUOTE = "a".repeat(4 << 20) + '"';
	`
	evalSetup("setup.js", setupScript)

	runJS := func(t *testing.T, name, code string, minPolls, maxGap uint64, wantErr bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			script, err := vm.ParseScript(ctx, name+".js", code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			var evalErr error
			polls, gap := ekuma.MeasureVMPoll(vm, 0, func() {
				_, evalErr = script.Evaluate(ctx)
			})
			if tcWantErr := wantErr; tcWantErr && evalErr == nil {
				t.Errorf("expected error, got nil")
			} else if !tcWantErr && evalErr != nil {
				t.Errorf("unexpected error: %v", evalErr)
			}
			if polls < minPolls {
				t.Errorf("polls = %d, want >= %d", polls, minPolls)
			}
			if !raceEnabled && gap > maxGap {
				t.Errorf("maxAllocGap = %d MiB (%d), want <= %d MiB", gap>>20, gap, maxGap>>20)
			}
		})
	}

	t.Run("LongScans", func(t *testing.T) {
		evalSetup("scans.js", `
			const suffix = S_ASCII.slice(1);
			S_ASCII.length + suffix.length;
			const unicode = "😀".repeat(1 << 19);
			const malformed = '"' + "é".repeat(1 << 19) + '"!';
			const captures = new RegExp("()".repeat(400), "g");
			const input = "x".repeat(4096);
			input.length;
		`)
		runJS(t, "length", "unicode.length", 20, tightMaxGap, false)
		runJS(t, "checkpoints", "unicode.charCodeAt(500001)", 20, tightMaxGap, false)
		runJS(t, "prefix", "S_ASCII.startsWith(suffix)", 40, tightMaxGap, false)
		runJS(t, "suffix", "S_ASCII.endsWith(suffix)", 40, tightMaxGap, false)
		runJS(t, "replace_tail", "S_ASCII.replace('a','b')", 40, defaultMaxGap, false)
		runJS(t, "regexp_tail", "S_ASCII.replace(/a/,'b')", 40, defaultMaxGap, false)
		// The first callback sees all pending captures and stops the replacement.
		runJS(t, "pending_captures", `input.replace(captures, () => { throw 1; })`, 20, tightMaxGap, true)
		runJS(t, "regexp_template", "'x'.replace(/x/, S_ASCII)", 40, defaultMaxGap, false)
		// Both scanning the token and locating the error traverse the 1 MiB prefix.
		runJS(t, "json_position", "JSON.parse(malformed)", 30, tightMaxGap, true)
		runJS(t, "raw_position", "JSON.rawJSON(malformed)", 30, tightMaxGap, true)
	})

	t.Run("KeyComparisons", func(t *testing.T) {
		evalSetup("keys.js", `
			const prefix = "x".repeat(1 << 20);
			const aKey = prefix + "a", bKey = prefix + "b";
			const words = Array(8).fill(aKey);
			const block = prefix.slice(0, 4096);
			const medium = Array(256).fill(block + "a");
			const near = block + "b";
			const high = 1n << 2097152n;
			const middle = Array.from({length: 8}, (_, i) => high + (BigInt(i + 1) << 1024n));
			const keys = new Set(middle), other = new Set(middle.map(k => k + (1n << 512n)));
			const mapping = new Map(middle.map(k => [k, 1]));
			mapping.set(aKey, 2);
		`)
		runJS(t, "map_key", "mapping.has(bKey)", 12, tightMaxGap, false)
		runJS(t, "map_bigint", "mapping.get(middle[4]+0n)", 3, tightMaxGap, false)
		runJS(t, "set_middle_words", "keys.isDisjointFrom(other)", 24, tightMaxGap, false)
		runJS(t, "accumulated_bytes", "medium.values().includes(near)", 12, tightMaxGap, false)
		runJS(t, "iterator", "words.values().includes(bKey)", 96, tightMaxGap, false)
	})

	t.Run("Strings", func(t *testing.T) {
		runJS(t, "isWellFormed_hangul", "S_HANGUL.isWellFormed()", 10, tightMaxGap, false)
		runJS(t, "toWellFormed_surrogate", "S_SURROGATE.toWellFormed().length", 10, defaultMaxGap, false)
		runJS(t, "normalize_NFC_combining", "S_COMBINING.normalize('NFC').length", 10, defaultMaxGap, false)
		runJS(t, "normalize_NFD_combining", "S_COMBINING.normalize('NFD').length", 10, defaultMaxGap, false)
		runJS(t, "normalize_NFKC_expanding", "S_NFKC.normalize('NFKC').length", 10, defaultMaxGap, false)
		runJS(t, "normalize_NFKD_expanding", "S_NFKC.normalize('NFKD').length", 10, defaultMaxGap, false)
		runJS(t, "toLowerCase_ascii", "S_ASCII_UPPER.toLowerCase().length", 10, defaultMaxGap, false)
		runJS(t, "toUpperCase_ascii", "S_ASCII.toUpperCase().length", 10, defaultMaxGap, false)
		runJS(t, "toLocaleLowerCase_tr", "S_ASCII_UPPER.toLocaleLowerCase('tr').length", 10, defaultMaxGap, false)
		runJS(t, "toLocaleUpperCase_tr", "S_ASCII.toLocaleUpperCase('tr').length", 10, defaultMaxGap, false)
		runJS(t, "trim_non_ascii_ws", "S_WS.trim().length", 10, tightMaxGap, false)
		runJS(t, "trimStart_non_ascii_ws", "S_WS.trimStart().length", 10, tightMaxGap, false)
		runJS(t, "trimEnd_non_ascii_ws", "S_WS_END.trimEnd().length", 10, tightMaxGap, false)
		runJS(t, "split_hangul", "S_HANGUL.split('z').length", 10, tightMaxGap, false)
		runJS(t, "replace_string", "S_HANGUL.replace('z', 'y').length", 2, tightMaxGap, false)
		runJS(t, "replaceAll_string", "S_HANGUL.replaceAll('z', 'y').length", 2, tightMaxGap, false)
		runJS(t, "replace_regexp", "S_ASCII.replace(/z/g, 'y').length", 2, tightMaxGap, false)
		runJS(t, "replaceAll_regexp", "S_ASCII.replaceAll(/z/g, 'y').length", 2, tightMaxGap, false)
		runJS(t, "localeCompare", "S_ASCII.localeCompare(S_ASCII + 'b')", 10, tightMaxGap, false)
		runJS(t, "anchor", "'x'.anchor(S_QUOTE).length", 10, defaultMaxGap, false)
		runJS(t, "link", "'x'.link(S_QUOTE).length", 10, defaultMaxGap, false)
		runJS(t, "RegExp_escape", "RegExp.escape(S_ESCAPE_BIG).length", 10, defaultMaxGap, false)
		runJS(t, "encodeURI", "encodeURI(S_ENCODE).length", 10, defaultMaxGap, false)
		runJS(t, "decodeURI", "decodeURI(S_PERCENT).length", 10, tightMaxGap, false)
		runJS(t, "encodeURIComponent", "encodeURIComponent(S_ENCODE).length", 10, defaultMaxGap, false)
		runJS(t, "decodeURIComponent", "decodeURIComponent(S_PERCENT).length", 10, tightMaxGap, false)
		runJS(t, "escape", "escape(S_ESCAPE_BIG).length", 10, defaultMaxGap, false)
		runJS(t, "unescape", "unescape(S_PERCENT).length", 10, tightMaxGap, false)
		runJS(t, "JSON_stringify", "JSON.stringify(S_ASCII).length", 2, defaultMaxGap, false)
		runJS(t, "JSON_parse", "JSON.parse('\"' + S_ASCII + '\"').length", 10, defaultMaxGap, false)
		runJS(t, "Error_stack_surrogate", "new Error(S_SURROGATE).stack.length", 10, defaultMaxGap, false)
		runJS(t, "RegExp_folded", `new RegExp(S_ASCII, "i").test(S_ASCII_UPPER)`, 10, defaultMaxGap, false)
		runJS(t, "index_long_needle", `S_ASCII.indexOf(S_ASCII.slice(32) + "b")`, 10, defaultMaxGap, false)
		runJS(t, "index_surrogate", `S_SURROGATE.indexOf(S_SURROGATE.slice(1))`, 10, defaultMaxGap, false)
		runJS(t, "JSON_indent", `(() => {
			let v = [0];
			for (let i = 0; i < 440; i++) v = [v];
			return JSON.stringify(v, null, "\uFFFF".repeat(10)).length;
		})()`, 5, defaultMaxGap, false)
	})

	t.Run("ArraysTypedArraysBigInts", func(t *testing.T) {
		setupColl := `
			const ARR = new Array(200000);
			for (let i = 0; i < ARR.length; i++) ARR[i] = i;
			const ARR_NESTED = new Array(100000);
			for (let i = 0; i < ARR_NESTED.length; i++) ARR_NESTED[i] = [i];
			const TA = new Int32Array(400000);
			for (let i = 0; i < TA.length; i++) TA[i] = TA.length - i;
			const TA_APPLY = new Uint8Array(300000);
			TA_APPLY.fill(65);
			const BIG = (1n << 500000n) + 12345n;
			const BIG_5M = (1n << 5000000n) + 12345n;
		`
		evalSetup("setup_coll.js", setupColl)

		runJS(t, "Array_join", "ARR.join(',').length", 2, defaultMaxGap, false)
		runJS(t, "Array_toSorted", "ARR.toSorted((a, b) => a - b).length", 2, defaultMaxGap, false)
		runJS(t, "Array_toReversed", "ARR.toReversed().length", 2, defaultMaxGap, false)
		runJS(t, "Array_toSpliced", "ARR.toSpliced(0, 1, 99).length", 1, defaultMaxGap, false)
		runJS(t, "Array_flat", "ARR_NESTED.flat().length", 2, defaultMaxGap, false)
		runJS(t, "TypedArray_sort", "TA.slice().sort().length", 2, defaultMaxGap, false)
		runJS(t, "TypedArray_toSorted", "TA.toSorted().length", 2, defaultMaxGap, false)
		runJS(t, "TypedArray_reverse", "TA.slice().reverse().length", 2, defaultMaxGap, false)
		runJS(t, "TypedArray_join", "TA.join(',').length", 5, defaultMaxGap, false)
		runJS(t, "apply_Math_hypot", "Math.hypot.apply(null, TA_APPLY)", 2, defaultMaxGap, false)
		runJS(t, "apply_Math_max", "Math.max.apply(null, TA_APPLY)", 2, defaultMaxGap, false)
		runJS(t, "apply_String_fromCharCode", "String.fromCharCode.apply(null, TA_APPLY).length", 2, defaultMaxGap, false)
		runJS(t, "BigInt_asIntN", "BigInt.asIntN(4500000, BIG_5M) > 0n", 1, tightMaxGap, false)
		runJS(t, "BigInt_asUintN", "BigInt.asUintN(4500000, BIG_5M) > 0n", 1, tightMaxGap, false)
		runJS(t, "BigInt_toString", "BIG.toString(10).length", 2, defaultMaxGap, false)
		runJS(t, "BigInt_arith", "(BIG ** 8n) > 0n", 1, defaultMaxGap, false)
		runJS(t, "NumberFormat_format_BigInt", "new Intl.NumberFormat('en').format(BIG).length", 2, defaultMaxGap, false)
		runJS(t, "NumberFormat_formatToParts_BigInt", "new Intl.NumberFormat('en').formatToParts(BIG).length", 2, defaultMaxGap, false)
		runJS(t, "NumberFormat_formatRange_BigInt", "new Intl.NumberFormat('en').formatRange(BIG, BIG + 1n).length", 2, defaultMaxGap, false)
		runJS(t, "BigInt_toLocaleString_mathbold", "BIG.toLocaleString('en-u-nu-mathbold').length", 2, defaultMaxGap, false)
	})

	t.Run("IntlAndTemporal", func(t *testing.T) {
		setupIntl := `
			let vars = [];
			for (let i = 0; i < 70000; i++) {
				vars.push("v" + String(i).padStart(5, "0"));
			}
			const LOC_STR = "en-" + vars.join("-");
			const LOC = new Intl.Locale(LOC_STR);
			const LOC_LIST = new Array(70000).fill("en-US");
			const LIST_ITEMS = new Array(100000).fill("a");
			const LIST_LARGE_STR = new Array(8).fill("a".repeat(1 << 20));
			const LONG_ZEROS = "0".repeat(500000) + "1";
			const LONG_RU = "а".repeat(500000);
			const SEG_STR = "a".repeat(1 << 20);
		`
		evalSetup("setup_intl.js", setupIntl)

		runJS(t, "Locale_baseName", "LOC.baseName.length", 2, defaultMaxGap, false)
		runJS(t, "Locale_variants", "LOC.variants.length", 1, defaultMaxGap, false)
		runJS(t, "Locale_getCollations", "LOC.getCollations().length", 0, tightMaxGap, false)
		runJS(t, "Locale_getNumberingSystems", "LOC.getNumberingSystems().length", 2, tightMaxGap, false)
		runJS(t, "NumberFormat_supportedLocalesOf", "Intl.NumberFormat.supportedLocalesOf(LOC_LIST).length", 1, defaultMaxGap, false)
		runJS(t, "DisplayNames_of_long_calendar", "new Intl.DisplayNames('en', {type:'calendar'}).of('a'.repeat(1 << 20))", 5, tightMaxGap, true)
		runJS(t, "ListFormat_format", "new Intl.ListFormat('en').format(LIST_ITEMS).length", 5, defaultMaxGap, false)
		runJS(t, "ListFormat_format_large_strings", "new Intl.ListFormat('en').format(LIST_LARGE_STR).length", 5, defaultMaxGap, false)
		runJS(t, "ListFormat_formatToParts", "new Intl.ListFormat('en').formatToParts(LIST_ITEMS).length", 5, defaultMaxGap, false)
		runJS(t, "Collator_compare_numeric_zeros", "new Intl.Collator('en', {numeric:true}).compare(LONG_ZEROS, LONG_ZEROS + '0')", 5, defaultMaxGap, false)
		runJS(t, "Collator_compare_ru", "new Intl.Collator('ru').compare(LONG_RU, LONG_RU + 'б')", 5, defaultMaxGap, false)
		runJS(t, "Segmenter_containing", "new Intl.Segmenter('en', {granularity:'word'}).segment(SEG_STR).containing(0).segment.length", 5, defaultMaxGap, false)
		runJS(t, "Segmenter_iterator_next", "new Intl.Segmenter('en', {granularity:'word'}).segment(SEG_STR)[Symbol.iterator]().next().value.segment.length", 5, defaultMaxGap, false)
		runJS(t, "Temporal_PlainDate_from_surrogate", "Temporal.PlainDate.from(S_SURROGATE)", 10, defaultMaxGap, true)
		runJS(t, "Temporal_Duration_from_surrogate", "Temporal.Duration.from(S_SURROGATE)", 10, defaultMaxGap, true)
		runJS(t, "Temporal_Instant_from_surrogate", "Temporal.Instant.from(S_SURROGATE)", 10, defaultMaxGap, true)
	})
}

func TestFirstPollBudget(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		setup string
		code  string
	}{
		{
			setup: `const text = "x".repeat(1 << 20); text.length`,
			code:  `text.split("")`,
		},
		{
			setup: `const big = 1n << 16777216n`,
			code:  `big.toString(2)`,
		},
		{
			setup: `const data = new Uint8Array(8 << 20)`,
			code:  `data.toHex()`,
		},
		{
			setup: `const data = new Uint8Array(8 << 20)`,
			code:  `data.toBase64()`,
		},
		{
			code: `"x".padStart(16 << 20)`,
		},
		{
			code: `"x".padEnd(8 << 20, "é")`,
		},
		{
			code: `"x".repeat(16 << 20)`,
		},
		{
			setup: `const composed = "é".repeat(4 << 20)`,
			code:  `composed.normalize("NFD")`,
		},
		{
			setup: `const text = "x".repeat(1 << 18), groups = new RegExp("()".repeat(400), "g"); text.length`,
			code:  `text.replace(groups, () => "")`,
		},
		{
			setup: `const text = "x".repeat(1 << 20); text.length`,
			code:  `text.replaceAll("", () => "")`,
		},
		{
			setup: `const buf = new ArrayBuffer(32 << 20)`,
			code:  `buf.slice()`,
		},
	} {
		t.Run(tc.code, func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup", tc.setup); err != nil {
				t.Fatal(err)
			}
			script, err := vm.ParseScript(ctx, "budget", tc.code)
			if err != nil {
				t.Fatal(err)
			}
			_, gap := ekuma.MeasureVMPoll(&vm, 1, func() { _, err = script.Evaluate(ctx) })
			if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v, want poll budget exceeded", err)
			}
			if gap > 4<<20 {
				t.Errorf("allocated %d bytes before first poll, want <= 4 MiB", gap)
			}
		})
	}
}

func TestBufferCopyPolls(t *testing.T) {
	ctx := t.Context()
	for _, code := range []string{
		"buf.slice()", "shared.slice()", "a.slice()", "a.with(0, 42)", `a.copyWithin(1, 0); if (a[n - (1 << 20)] !== 7) throw new Error("overlap")`,
		"buf.transfer(n+1)", "buf.transferToFixedLength(n+1)", "buf.transferToImmutable(n+1)",
		"a.set(new Int8Array(buf))", "a.set(new Int8Array(shared))",
	} {
		t.Run(code, func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup", `
				const n = 32 << 20;
				const buf = new ArrayBuffer(n), a = new Uint8Array(buf);
				const shared = new SharedArrayBuffer(n);
				a[n - (1 << 20) - 1] = 7;
			`); err != nil {
				t.Fatal(err)
			}
			script, err := vm.ParseScript(ctx, "copy", code)
			if err != nil {
				t.Fatal(err)
			}
			polls, _ := ekuma.MeasureVMPoll(&vm, 0, func() { _, err = script.Evaluate(ctx) })
			if err != nil {
				t.Error(err)
			}
			if polls < 31 {
				t.Errorf("polls = %d, want >= 31", polls)
			}
		})
	}
}

func TestPrivateShapeAndSparseArrayPolling(t *testing.T) {
	ctx := t.Context()

	t.Run("ForInLargePrivateShapePolls", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			const obj = {};
			for (let i = 0; i < 70000; i++) {
				obj["k" + i] = i;
			}
			globalThis.obj = obj;
		`); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "forin.js", `for (let k in obj) { break; }`)
		if err != nil {
			t.Fatal(err)
		}
		ekuma.MeasureVMPoll(&vm, 1, func() {
			_, err = script.Evaluate(ctx)
		})
		if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("for-in error = %v, want %v", err, ekuma.ErrPollBudgetExceeded)
		}
		checkUnusable(t, func() {
			_, _ = runScript(ctx, &vm, "after.js", "1")
		})
	})

	t.Run("SetPrototypeOfPrivateShapeHandOver", func(t *testing.T) {
		var vm ekuma.VM
		v, err := runScript(ctx, &vm, "setproto.js", `
			const obj = {};
			for (let i = 0; i < 2000; i++) {
				obj["p" + i] = i;
			}
			const proto = { inherited: 42 };
			Object.setPrototypeOf(obj, proto);
			obj.p0 + ":" + obj.p1999 + ":" + obj.inherited;
		`)
		if err != nil {
			t.Fatalf("setPrototypeOf script: %v", err)
		}
		if got := v.String(); got != "0:1999:42" {
			t.Errorf("got %q, want %q", got, "0:1999:42")
		}
	})

	t.Run("SparseArrayLengthZeroPolls", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			const arr = [];
			for (let i = 0; i < 70000; i++) {
				arr[1000000 + i] = i;
			}
			globalThis.arr = arr;
		`); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "truncate.js", `arr.length = 0;`)
		if err != nil {
			t.Fatal(err)
		}
		ekuma.MeasureVMPoll(&vm, 1, func() {
			_, err = script.Evaluate(ctx)
		})
		if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("arr.length = 0 error = %v, want %v", err, ekuma.ErrPollBudgetExceeded)
		}
		checkUnusable(t, func() {
			_, _ = runScript(ctx, &vm, "after.js", "1")
		})
	})
}
