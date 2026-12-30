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

	"github.com/hajimehoshi/ekuma"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	_ "github.com/hajimehoshi/ekuma/intl"
)

// checkAllocGap reports an error if gap exceeds limit when neither the race detector nor
// ekumavalidate is enabled.
func checkAllocGap(t testing.TB, gap, limit uint64) {
	t.Helper()
	if !raceEnabled && !validateEnabled && gap > limit {
		t.Errorf("maxAllocGap = %d MiB (%d), want <= %d MiB", gap>>20, gap, limit>>20)
	}
}

func TestPollBudgetWatchdog(t *testing.T) {
	const (
		// 12 MiB allocation-gap budget catches upfront Grow(len(s)) or unpolled multi-megabyte
		// allocations on 4-16 MiB inputs while allowing normal 1.25x slice doubling.
		defaultMaxGap = 12 << 20
		// Tighter budget for operations that should scan or reject without huge output growth.
		tightMaxGap = 8 << 20
	)

	shortMode := testing.Short() || limits.SmallAddressSpace
	pickSize := func(full, scaled int) int {
		if shortMode {
			return scaled
		}
		return full
	}
	pickLarge := pickSize
	scalePolls := func(n uint64) uint64 {
		if !shortMode || n == 0 {
			return n
		}
		return max(1, n/8)
	}

	ctx := context.Background()

	t.Run("ParseAndCompile", func(t *testing.T) {
		deepClobberSrc := "let x = 1; function g() { return 1; } " + strings.Repeat("x - (", 400) + "g()" + strings.Repeat(" + 1", pickSize(20000, 8000)) + strings.Repeat(")", 400) + ";"
		binaryChainSrc := "let a = 1" + strings.Repeat(" + 1", pickSize(30000, 12000)) + ";"
		logicalChainSrc := "let o = {a:1}; let v = o" + strings.Repeat(" && o.a", pickSize(25000, 10000)) + ";"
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
				minPolls: scalePolls(2),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "long_left_skewed_binary_chain",
				src:      binaryChainSrc,
				minPolls: scalePolls(2),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "long_logical_and_member_chain",
				src:      logicalChainSrc,
				minPolls: scalePolls(2),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "large_string_literal",
				src:      `let s = "` + strings.Repeat("a", pickSize(4<<20, 512<<10)) + `";`,
				minPolls: scalePolls(10),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "large_escaped_string_literal",
				src:      `let s = "\n` + strings.Repeat("a", pickLarge(6<<20, 512<<10)) + `";`,
				minPolls: scalePolls(10),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "large_cr_template_literal",
				src:      "let s = `\r" + strings.Repeat("a", pickLarge(6<<20, 512<<10)) + "`;",
				minPolls: scalePolls(10),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "large_underscore_bigint_literal",
				src:      "let b = 0x" + strings.Repeat("0_", pickLarge(2<<20, 256<<10)) + "1n;",
				minPolls: scalePolls(10),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "large_escaped_identifier",
				src:      `let \u0061` + strings.Repeat("a", pickLarge(6<<20, 512<<10)) + ` = 1;`,
				minPolls: scalePolls(10),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "large_bigint_literal",
				src:      "let b = 0x" + strings.Repeat("f", pickSize(200000, 64000)) + "n;",
				minPolls: scalePolls(5),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "long_line_syntax_error_position",
				src:      "let a = " + strings.Repeat(" ", pickSize(4<<20, 512<<10)) + "1 + @;",
				minPolls: scalePolls(10),
				maxGap:   tightMaxGap,
				wantErr:  true,
			},
			{
				name:     "large_const_array_literal",
				src:      "let a = [" + strings.Repeat("123456,", pickSize(250000, 60000)) + "0];",
				minPolls: scalePolls(10),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "large_nonconst_array_literal",
				src:      "let x = 1; let a = [" + strings.Repeat("x,", pickSize(250000, 60000)) + "x];",
				minPolls: scalePolls(10),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "large_object_literal",
				src:      "let o = {" + strings.Repeat("a:0,", pickSize(200000, 50000)) + "a:0};",
				minPolls: scalePolls(10),
				maxGap:   defaultMaxGap,
			},
			{
				name:     "large_tagged_template",
				src:      "function f(){} f`" + strings.Repeat("aaaaaaaaaaaaaaaa${0}", pickSize(50000, 15000)) + "`;",
				minPolls: scalePolls(10),
				maxGap:   defaultMaxGap,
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
				checkAllocGap(t, maxGap, tc.maxGap)
			})
		}

		t.Run("error_stack_long_line_position", func(t *testing.T) {
			vm := new(ekuma.VM)
			src := "function f() { " + strings.Repeat(" ", pickSize(4<<20, 512<<10)) + "return new Error('boom').stack; } f();"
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
			wantPolls := scalePolls(10)
			if polls < wantPolls {
				t.Errorf("polls = %d, want >= %d", polls, wantPolls)
			}
			checkAllocGap(t, maxGap, tightMaxGap)
		})
	})

	t.Run("GoToJSValueOf", func(t *testing.T) {
		t.Run("wide_slice", func(t *testing.T) {
			vm := new(ekuma.VM)
			wide := make([]any, pickSize(200000, 70000))
			for i := range wide {
				wide[i] = i
			}
			polls, maxGap := ekuma.MeasureVMPoll(vm, 0, func() {
				if err := vm.Global().Set(ctx, "wide", wide); err != nil {
					t.Errorf("Set: %v", err)
				}
			})
			wantPolls := scalePolls(2)
			if polls < wantPolls {
				t.Errorf("polls = %d, want >= %d", polls, wantPolls)
			}
			checkAllocGap(t, maxGap, defaultMaxGap)
		})

		t.Run("wide_map", func(t *testing.T) {
			vm := new(ekuma.VM)
			n := pickSize(100000, 70000)
			m := make(map[string]any, n)
			for i := range n {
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
			checkAllocGap(t, maxGap, defaultMaxGap)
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
			checkAllocGap(t, maxGap, tightMaxGap)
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
	setupScript := fmt.Sprintf(`
		const S_ASCII = "a".repeat(%d);
		const S_ASCII_UPPER = "A".repeat(%d);
		const S_HANGUL = "한".repeat(%d);
		const S_SURROGATE = "\uD800".repeat(%d);
		const S_WS = "\u3000".repeat(%d) + "x";
		const S_WS_END = "x" + "\u3000".repeat(%d);
		const S_COMBINING = "a" + "\u0344".repeat(%d);
		const S_NFKC = "\uFDFA".repeat(%d);
		const S_PERCENT = "a".repeat(%d);
		const S_ENCODE = "a".repeat(%d) + " ";
		const S_ESCAPE_BIG = "a".repeat(%d);
		const S_QUOTE = "a".repeat(%d) + '"';
	`,
		pickSize(4<<20, 1536<<10),
		pickSize(4<<20, 512<<10),
		pickSize(2<<20, 512<<10),
		pickSize(2<<20, 256<<10),
		pickSize(2<<20, 256<<10),
		pickSize(2<<20, 256<<10),
		pickSize(512<<10, 64<<10),
		pickSize(200000, 32000),
		pickSize(4<<20, 512<<10),
		pickSize(4<<20, 512<<10),
		pickSize(4<<20, 512<<10),
		pickSize(4<<20, 512<<10),
	)
	evalSetup("setup.js", setupScript)

	runJS := func(t *testing.T, name, code string, minPolls, maxGap uint64, wantErr bool) {
		t.Helper()
		wantPolls := scalePolls(minPolls)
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
			if polls < wantPolls {
				t.Errorf("polls = %d, want >= %d", polls, wantPolls)
			}
			checkAllocGap(t, gap, maxGap)
		})
	}

	t.Run("LongScans", func(t *testing.T) {
		evalSetup("scans.js", fmt.Sprintf(`
			const suffix = S_ASCII.slice(1);
			S_ASCII.length + suffix.length;
			const unicode = "😀".repeat(%d);
			const malformed = '"' + "é".repeat(%d) + '"!';
			const captures = new RegExp("()".repeat(400), "g");
			const input = "x".repeat(4096);
			input.length;
		`, pickSize(1<<19, 1<<16), pickSize(1<<19, 1<<16)))
		runJS(t, "length", `("😀" + unicode).length`, 20, tightMaxGap, false)
		runJS(t, "checkpoints", fmt.Sprintf("unicode.charCodeAt(%d)", pickSize(500001, 100001)), 20, tightMaxGap, false)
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
		evalSetup("keys.js", fmt.Sprintf(`
			const prefix = "x".repeat(%d);
			const aKey = prefix + "a", bKey = prefix + "b";
			const words = Array(8).fill(aKey);
			const block = prefix.slice(0, 4096);
			const medium = Array(%d).fill(block + "a");
			const near = block + "b";
			const high = 1n << %dn;
			const middle = Array.from({length: 8}, (_, i) => high + (BigInt(i + 1) << 1024n));
			const keys = new Set(middle), other = new Set(middle.map(k => k + (1n << 512n)));
			const mapping = new Map(middle.map(k => [k, 1]));
			mapping.set(aKey, 2);
		`, pickSize(1<<20, 1<<17), pickSize(256, 64), pickSize(2097152, 524288)))
		evalSetup("comparison.js", `
            const largeA = 1n << 8388608n, largeB = largeA + 1n;
            const twin = S_ASCII.slice(1) + "a";
        `)
		runJS(t, "strict_string", "S_ASCII === twin", 4, tightMaxGap, false)
		runJS(t, "same_bigint", "Object.is(largeA, largeB)", 2, tightMaxGap, false)
		runJS(t, "relational_bigint", "largeA < largeB", 2, tightMaxGap, false)
		runJS(t, "map_key", "mapping.has(bKey)", 12, tightMaxGap, false)
		runJS(t, "map_bigint", "mapping.get(middle[4]+0n)", 3, tightMaxGap, false)
		runJS(t, "set_middle_words", "keys.isDisjointFrom(other)", 24, tightMaxGap, false)
		runJS(t, "accumulated_bytes", "medium.values().includes(near)", 12, tightMaxGap, false)
		runJS(t, "iterator", "words.values().includes(bKey)", 96, tightMaxGap, false)
	})

	t.Run("BytePacing", func(t *testing.T) {
		blocks := pickSize(512, 64)
		evalSetup("pacing.js", fmt.Sprintf(`
			const replacementBlock = "a".repeat(65536);
			const matches = "a".repeat(%d);
			const span = "a".repeat(%d) + " ";
		`, blocks, blocks<<16))
		// Allow one backing array growth, but require polls during the writes themselves.
		growthGap := uint64(blocks) * (96 << 10)
		runJS(t, "replaceAll", "matches.replaceAll('a', replacementBlock).length", 900, growthGap, false)
		runJS(t, "substitution", "replacementBlock.replace(/a+/, '$&'.repeat(matches.length)).length", 900, growthGap, false)
		runJS(t, "encodeURIComponent", "encodeURIComponent(span).length", 900, growthGap, false)
		runJS(t, "RegExp_escape", "RegExp.escape(span).length", 1350, growthGap, false)
		runJS(t, "join", "Array(matches.length).fill(replacementBlock).join('').length", 500, growthGap, false)
	})

	t.Run("ArrayPresize", func(t *testing.T) {
		evalSetup("presize.js", fmt.Sprintf(`
			const boxedItems = Array(%d).fill(null);
			function stopAtSecond(v, i) { if (i === 1) throw 0; return true }
		`, pickSize(1000000, 400000)))
		runJS(t, "map", "boxedItems.map(stopAtSecond)", 0, 2<<20, true)
		runJS(t, "filter", "boxedItems.filter(stopAtSecond)", 0, 2<<20, true)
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

		evalSetup("strings_large.js", fmt.Sprintf(`
			const S_DECOMPOSED_BIG = "e\u0301".repeat(%d);
			const S_COMPOSED_BIG = "é".repeat(%d);
			const S_NFKC_BIG = "\uFDFA".repeat(%d);
			const S_SURROGATE_BIG = "\uD800".repeat(%d);
			const S_SLICE_BIG = "a".repeat(%d);
			const S_JSON_ESCAPED_BIG = '"\\n' + "a".repeat(%d) + '"';
			const S_REGEXP_GROUP_NAME_BIG = "(?<" + "a".repeat(%d) + ">x)";
			const S_REGEXP_INVALID_PROP_BIG = "é\\p{" + "a".repeat(%d) + "}";
			const S_REGEXP_VQ_BIG = "[\\q{" + "a".repeat(%d) + "}]";
			const JSON_REPLACER_BIG = Array.from({length: %d}, (_, i) => "k" + i);
		`,
			pickLarge(3<<20, 512<<10),
			pickLarge(3<<20, 512<<10),
			pickLarge(300000, 50000),
			pickLarge(3<<20, 512<<10),
			pickLarge(20<<20, 6<<20),
			pickLarge(6<<20, 1<<20),
			pickLarge(6<<20, 1<<20),
			pickLarge(4<<20, 512<<10),
			pickLarge(2<<20, 256<<10),
			pickLarge(250000, 70000),
		))
		runJS(t, "normalize_NFC_multi_mib", "S_DECOMPOSED_BIG.normalize('NFC').length", 10, defaultMaxGap, false)
		runJS(t, "normalize_NFD_multi_mib", "S_COMPOSED_BIG.normalize('NFD').length", 10, defaultMaxGap, false)
		runJS(t, "normalize_NFKC_multi_mib", "S_NFKC_BIG.normalize('NFKC').length", 10, defaultMaxGap, false)
		runJS(t, "normalize_NFKD_multi_mib", "S_NFKC_BIG.normalize('NFKD').length", 10, defaultMaxGap, false)
		runJS(t, "toWellFormed_multi_mib", "S_SURROGATE_BIG.toWellFormed().length", 10, defaultMaxGap, false)
		runJS(t, "slice_detach_multi_mib", fmt.Sprintf("S_SLICE_BIG.slice(0, %d).length", pickLarge(4<<20, 1536<<10)), 2, defaultMaxGap, false)
		runJS(t, "Error_toString_multi_mib", "Error.prototype.toString.call({name: S_ASCII, message: S_ASCII}).length", 10, defaultMaxGap, false)
		runJS(t, "RegExp_toString_multi_mib", "RegExp.prototype.toString.call({source: S_ASCII, flags: S_ASCII}).length", 10, defaultMaxGap, false)
		runJS(t, "JSON_parse_escaped_multi_mib", "JSON.parse(S_JSON_ESCAPED_BIG).length", 10, defaultMaxGap, false)
		runJS(t, "RegExp_group_name_multi_mib", "new RegExp(S_REGEXP_GROUP_NAME_BIG).source.length", 10, defaultMaxGap, false)
		runJS(t, "RegExp_invalid_property_name_non_ascii", `(() => { try { new RegExp(S_REGEXP_INVALID_PROP_BIG, "u"); } catch {} return 0; })()`, 10, tightMaxGap, false)
		runJS(t, "RegExp_v_q_disjunction_multi_mib", `new RegExp(S_REGEXP_VQ_BIG, "v").test("a")`, 10, defaultMaxGap, false)
		runJS(t, "JSON_stringify_large_replacer", "JSON.stringify({a: 1}, JSON_REPLACER_BIG).length", 10, defaultMaxGap, false)
	})

	t.Run("ArraysTypedArraysBigInts", func(t *testing.T) {
		asBits := pickSize(4500000, 1200000)
		setupColl := fmt.Sprintf(`
			const ARR = new Array(%d);
			for (let i = 0; i < ARR.length; i++) ARR[i] = i;
			const ARR_NESTED = new Array(%d);
			for (let i = 0; i < ARR_NESTED.length; i++) ARR_NESTED[i] = [i];
			const TA = new Int32Array(%d);
			for (let i = 0; i < TA.length; i++) TA[i] = TA.length - i;
			const TA_APPLY = new Uint8Array(%d);
			TA_APPLY.fill(65);
			const TA_NON_ASCII = new Uint16Array(%d);
			TA_NON_ASCII.fill(0x3042);
			const TA_CODEPOINTS = new Int32Array(%d);
			TA_CODEPOINTS.fill(0x1F600);
			const BIG = (1n << %dn) + 12345n;
			const BIG_5M = (1n << %dn) + 12345n;
			const BIG_LARGE = (1n << %dn) + 12345n;
		`,
			pickSize(200000, 70000),
			pickSize(100000, 40000),
			pickSize(400000, 140000),
			pickSize(300000, 70000),
			pickLarge(500000, 100000),
			pickLarge(500000, 100000),
			pickSize(500000, 150000),
			pickSize(5000000, 1500000),
			pickLarge(6000000, 1000000),
		)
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
		runJS(t, "apply_String_fromCharCode_non_ascii", "String.fromCharCode.apply(null, TA_NON_ASCII).length", 10, defaultMaxGap, false)
		runJS(t, "apply_String_fromCodePoint_non_ascii", "String.fromCodePoint.apply(null, TA_CODEPOINTS).length", 10, defaultMaxGap, false)
		runJS(t, "BigInt_asIntN", fmt.Sprintf("BigInt.asIntN(%d, BIG_5M) > 0n", asBits), 1, tightMaxGap, false)
		runJS(t, "BigInt_asUintN", fmt.Sprintf("BigInt.asUintN(%d, BIG_5M) > 0n", asBits), 1, tightMaxGap, false)
		runJS(t, "BigInt_toString", "BIG.toString(10).length", 2, defaultMaxGap, false)
		runJS(t, "BigInt_toString_radix2_large", "BIG_LARGE.toString(2).length", 10, defaultMaxGap, false)
		runJS(t, "BigInt_toString_radix10_large", "BIG_LARGE.toString(10).length", 10, defaultMaxGap, false)
		runJS(t, "BigInt_arith", "(BIG ** 8n) > 0n", 1, defaultMaxGap, false)
		runJS(t, "NumberFormat_format_BigInt", "new Intl.NumberFormat('en').format(BIG).length", 2, defaultMaxGap, false)
		runJS(t, "NumberFormat_format_BigInt_large", "new Intl.NumberFormat('en-US').format(BIG_LARGE).length", 10, defaultMaxGap, false)
		runJS(t, "NumberFormat_formatToParts_BigInt", "new Intl.NumberFormat('en').formatToParts(BIG).length", 2, defaultMaxGap, false)
		runJS(t, "NumberFormat_formatRange_BigInt", "new Intl.NumberFormat('en').formatRange(BIG, BIG + 1n).length", 2, defaultMaxGap, false)
		runJS(t, "BigInt_toLocaleString_mathbold", "BIG.toLocaleString('en-u-nu-mathbold').length", 2, defaultMaxGap, false)
	})

	t.Run("IntlAndTemporal", func(t *testing.T) {
		setupIntl := fmt.Sprintf(`
			let vars = [];
			for (let i = 0; i < 70000; i++) {
				vars.push("v" + String(i).padStart(5, "0"));
			}
			const LOC_STR = "en-" + vars.join("-");
			const LOC = new Intl.Locale(LOC_STR);
			const LOC_UPPER_TAG = "EN-X-" + "A1234567-".repeat(%d) + "A";
			const LOC_LIST = new Array(70000).fill("en-US");
			const LIST_ITEMS = new Array(%d).fill("a");
			const LIST_LARGE_STR = new Array(%d).fill("a".repeat(%d));
			const LONG_ZEROS = "0".repeat(%d) + "1";
			const LONG_RU = "а".repeat(%d);
			const SEG_STR = "a".repeat(%d);
			const SEG_NON_ASCII = "\u0301".repeat(%d);
		`,
			pickLarge(700000, 100000),
			pickSize(100000, 70000),
			pickSize(8, 4),
			pickSize(1<<20, 256<<10),
			pickSize(500000, 100000),
			pickSize(500000, 100000),
			pickSize(1<<20, 128<<10),
			pickSize(1<<19, 64<<10),
		)
		evalSetup("setup_intl.js", setupIntl)
		digits := 1000000
		if testing.Short() || limits.SmallAddressSpace {
			digits = 100000
		}
		evalSetup("digits.js", fmt.Sprintf(`const digits = 10n ** %dn; const nf = new Intl.NumberFormat("en")`, digits))
		runJS(t, "NumberFormat_formatToParts", "nf.formatToParts(digits).length", 16, 32<<20, false)

		evalSetup("long-options.js", `
            const calendar = "abc" + "-ABC".repeat(1 << 19);
            const calendarNames = new Intl.DisplayNames("en",{type:"calendar"});
            const greekSpan = S_ASCII + "ά" + S_ASCII;
        `)
		runJS(t, "calendar_fallback", "calendarNames.of(calendar)", 20, tightMaxGap, false)
		runJS(t, "calendar_option", "new Intl.DateTimeFormat('en',{calendar})", 20, tightMaxGap, false)
		runJS(t, "oversize_currency", "new Intl.NumberFormat('en',{currency:S_ASCII})", 0, 1<<20, true)
		runJS(t, "greek_spans", "greekSpan.toLocaleUpperCase('el')", 10, defaultMaxGap, false)
		runJS(t, "Locale_baseName", "LOC.baseName.length", 2, defaultMaxGap, false)
		runJS(t, "Locale_toString_upper_tag", "new Intl.Locale(LOC_UPPER_TAG).toString().length", 10, defaultMaxGap, false)
		runJS(t, "Locale_variants", "LOC.variants.length", 1, defaultMaxGap, false)
		runJS(t, "Locale_getCollations", "LOC.getCollations().length", 0, tightMaxGap, false)
		runJS(t, "Locale_getNumberingSystems", "LOC.getNumberingSystems().length", 2, tightMaxGap, false)
		runJS(t, "NumberFormat_supportedLocalesOf", "Intl.NumberFormat.supportedLocalesOf(LOC_LIST).length", 1, defaultMaxGap, false)
		runJS(t, "DisplayNames_of_long_calendar", fmt.Sprintf("new Intl.DisplayNames('en', {type:'calendar'}).of('a'.repeat(%d))", pickSize(1<<20, 256<<10)), 5, tightMaxGap, true)
		runJS(t, "ListFormat_format", "new Intl.ListFormat('en').format(LIST_ITEMS).length", 5, defaultMaxGap, false)
		runJS(t, "ListFormat_format_large_strings", "new Intl.ListFormat('en').format(LIST_LARGE_STR).length", 5, defaultMaxGap, false)
		runJS(t, "ListFormat_formatToParts", "new Intl.ListFormat('en').formatToParts(LIST_ITEMS).length", 5, defaultMaxGap, false)
		runJS(t, "Collator_compare_numeric_zeros", "new Intl.Collator('en', {numeric:true}).compare(LONG_ZEROS, LONG_ZEROS + '0')", 5, defaultMaxGap, false)
		runJS(t, "Collator_compare_ru", "new Intl.Collator('ru').compare(LONG_RU, LONG_RU + 'б')", 5, defaultMaxGap, false)
		runJS(t, "Segmenter_containing", "new Intl.Segmenter('en', {granularity:'word'}).segment(SEG_STR).containing(0).segment.length", 5, defaultMaxGap, false)
		runJS(t, "Segmenter_iterator_next", "new Intl.Segmenter('en', {granularity:'word'}).segment(SEG_STR)[Symbol.iterator]().next().value.segment.length", 5, defaultMaxGap, false)
		runJS(t, "Segmenter_containing_non_ascii", "new Intl.Segmenter('en', {granularity:'grapheme'}).segment(SEG_NON_ASCII).containing(0).segment.length", 5, defaultMaxGap, false)
		runJS(t, "Segmenter_iterator_next_non_ascii", "new Intl.Segmenter('en', {granularity:'grapheme'}).segment(SEG_NON_ASCII)[Symbol.iterator]().next().value.segment.length", 5, defaultMaxGap, false)
		evalSetup("temporal.js", `const invalid = "0".repeat((8 << 20) - 3) + "\uD800";`)
		for _, expr := range []string{
			"Temporal.PlainDate.from(invalid)",
			"Temporal.Duration.from(invalid)",
			"Temporal.Instant.from(invalid)",
			"new Temporal.ZonedDateTime(0n, invalid)",
			"new Temporal.Duration(1).total({unit: 'days', relativeTo: invalid})",
		} {
			runJS(t, expr, expr, 10, 1<<20, true)
		}
		for _, expr := range []string{
			"Temporal.PlainDate.from({monthCode: invalid})",
			"Temporal.PlainDate.from({calendar: 'gregory', era: invalid, eraYear: 1, month: 1, day: 1})",
			"Temporal.ZonedDateTime.from({offset: invalid})",
		} {
			runJS(t, expr, expr, 0, 1<<20, true)
		}
	})
}

func TestFirstPollBudget(t *testing.T) {
	ctx := t.Context()
	shortRace := testing.Short() && raceEnabled
	pickSize := func(full, scaled int) int {
		if shortRace || limits.SmallAddressSpace {
			return scaled
		}
		return full
	}
	pickBudget := func(full, scaled int) int {
		if testing.Short() || limits.SmallAddressSpace {
			return scaled
		}
		return full
	}
	weakRemaining := 240000
	if testing.Short() || limits.SmallAddressSpace {
		weakRemaining = 66000
	}
	cacheCount := 50000
	if testing.Short() || limits.SmallAddressSpace {
		cacheCount = 5000
	}
	floats := fmt.Sprintf(`const floats = Array(%d).fill(1.5)`, pickSize(600000, 100000))
	const shape = `
		const obj = {};
		for (let i = 0; i < 20000; i++) obj["k" + i] = i;
		delete obj.k1;
	`
	for _, tc := range []struct {
		setup           string
		code            string
		deferRejections bool
		polls           uint64
	}{
		{
			setup: shape,
			code:  `Object.keys(obj)`,
		},
		{
			setup: shape,
			code:  `Reflect.ownKeys(obj)`,
			// Reserve the output, then collect the names across the deletion hole.
			polls: 2,
		},
		{
			setup: shape,
			code:  `for (const k in obj) break`,
		},
		{
			setup: `
				const registry = new FinalizationRegistry(() => {}), targets = [];
				for (let i = 0; i < 20000; i++) {
					const target = {};
					targets.push(target);
					registry.register(target, i, target);
				}
				for (let i = 5000; i < 20000; i++) registry.unregister(targets[i]);
			`,
			code: `registry.unregister(targets[0])`,
		},
		{
			setup: `
				const view = new Int32Array(new SharedArrayBuffer(4));
				for (let i = 0; i < 68000; i++) Atomics.waitAsync(view, 0, 0);
				Atomics.notify(view, 0, 51000);
			`,
			code: `Atomics.notify(view, 0, 1)`,
		},
		{
			deferRejections: true,
			setup: `
				const rejected = Array.from({length: 40000}, (_, i) => Promise.reject(i));
				for (let i = 0; i < 19999; i++) rejected[i].catch(() => {});
			`,
			code: `rejected[19999].catch(() => {})`,
		},
		{
			setup: fmt.Sprintf(`const ints = Array(%d).fill(1)`, pickSize(1<<20, 1<<17)),
			code:  `JSON.stringify(ints)`,
		},
		{
			setup: `const sym = Symbol("a".repeat(5<<20))`,
			code:  `sym.toString()`,
		},
		{
			setup: `let tail = "a".repeat(5<<20); tail += "x"; tail += "x"; tail += "x"; tail += "x";`,
			code:  `tail + "x"`,
		},
		{
			setup: "function read(o) {" + strings.Repeat("o.x;", cacheCount) + "}",
			code:  `read({})`,
		},
		{
			setup: floats,
			code:  `floats.toReversed()`,
		},
		{
			setup: fmt.Sprintf(`const text = "a".repeat(%d)`, pickSize(9<<20, 2<<20)),
			code:  `JSON.stringify(text)`,
		},
		{
			setup: floats,
			code:  `[...floats]`,
		},
		{
			setup: floats,
			// A mapper forces IteratorToList to box the packed numbers.
			code: `Float64Array.from(floats, x => x)`,
		},
		{
			setup: floats,
			code:  `floats[0] = "x"`,
		},
		{
			setup: fmt.Sprintf(`const boxed = Array(%d).fill(null)`, pickSize(400000, 100000)),
			code:  `boxed.unshift("x")`,
		},
		{
			setup: floats,
			code:  `floats.concat(floats)`,
		},
		{
			setup: `const big="a".repeat(5<<20)`,
			code:  `Error.prototype.toString.call({name:big,message:"x"})`,
		},
		{
			setup: `const big="a".repeat(5<<20)`,
			code:  `RegExp.prototype.toString.call({source:big,flags:"g"})`,
		},
		{
			setup: `const numbers=new Float64Array(600000)`,
			code:  `numbers.sort()`,
		},
		{
			setup: `const items=Array(400000).fill("x")`,
			code:  `items.toSorted()`,
		},
		{
			setup: `const sep = "x".repeat(5<<20)`,
			code:  `["a","b"].join(sep)`,
		},
		{
			setup: `const part = "x".repeat(5<<20)`,
			code:  `["a",part].join("")`,
		},
		{
			setup: `const part = "x".repeat(5<<20)`,
			code:  `["a",part].join(",")`,
		},
		{
			code: `2n ** 40000000n`,
		},
		{
			setup: fmt.Sprintf(`const view = new Uint8Array(%d)`, pickSize(400000, 80000)),
			code:  `Reflect.ownKeys(view)`,
		},
		{
			setup: fmt.Sprintf(`const set = new Set(); for (let i = 0; i < %d; i++) set.add(i)`, pickSize(400000, 80000)),
			code:  `set.difference(set)`,
		},
		{
			// Keep every key alive and use heap values so the last deletion
			// takes the tracked key count just below a quarter of its peak.
			setup: fmt.Sprintf(`
				const map = new WeakMap(), keys = [], n = %d;
				for (let i = 0; i < 4*n; i++) {
					const key = {};
					keys.push(key);
					map.set(key, key);
				}
				for (let i = n; i < 4*n; i++) map.delete(keys[i]);
			`, weakRemaining),
			code: `map.delete(keys[0])`,
		},
		{
			code: `1n << 40000000n`,
		},
		{
			setup: fmt.Sprintf(`const text = "x".repeat(%d); text.length`, pickSize(1<<20, 256<<10)),
			code:  `text.split("")`,
		},
		{
			setup: fmt.Sprintf(`const big = 1n << %dn`, pickSize(16777216, 2097152)),
			code:  `big.toString(2)`,
		},
		{
			setup: fmt.Sprintf(`const data = new Uint8Array(%d)`, pickSize(8<<20, 2<<20)),
			code:  `data.toHex()`,
		},
		{
			setup: fmt.Sprintf(`const data = new Uint8Array(%d)`, pickSize(8<<20, 2<<20)),
			code:  `data.toBase64()`,
		},
		{
			code: fmt.Sprintf(`"x".padStart(%d)`, pickSize(16<<20, 2<<20)),
		},
		{
			code: fmt.Sprintf(`"x".padEnd(%d, "é")`, pickSize(8<<20, 2<<20)),
		},
		{
			code: fmt.Sprintf(`"x".repeat(%d)`, pickSize(16<<20, 2<<20)),
		},
		{
			setup: fmt.Sprintf(`const composed = "é".repeat(%d)`, pickSize(4<<20, 512<<10)),
			code:  `composed.normalize("NFD")`,
		},
		{
			setup: fmt.Sprintf(`const text = "x".repeat(%d), groups = new RegExp("()".repeat(400), "g"); text.length`, pickSize(1<<18, 1<<16)),
			code:  `text.replace(groups, () => "")`,
		},
		{
			setup: fmt.Sprintf(`const text = "x".repeat(%d); text.length`, pickSize(1<<20, 256<<10)),
			code:  `text.replaceAll("", () => "")`,
		},
		{
			setup: fmt.Sprintf(`const buf = new ArrayBuffer(%d)`, pickSize(32<<20, 2<<20)),
			code:  `buf.slice()`,
		},
		{
			setup: fmt.Sprintf(`const big = "x".repeat(%d)`, pickSize(16<<20, 2<<20)),
			code:  `Symbol(big)`,
		},
		{
			setup: fmt.Sprintf(`const big = "x".repeat(%d)`, pickSize(16<<20, 2<<20)),
			code:  `Symbol.for(big)`,
		},
		{
			setup: fmt.Sprintf(`const big = "x".repeat(%d)`, pickSize(16<<20, 2<<20)),
			code:  `new RegExp(big)`,
		},
		{
			setup: fmt.Sprintf(`const big = "x".repeat(%d)`, pickSize(16<<20, 2<<20)),
			code:  `eval(big)`,
		},
		{
			setup: fmt.Sprintf(`const big = "x".repeat(%d)`, pickSize(16<<20, 2<<20)),
			code:  `(0, eval)(big)`,
		},
		{
			setup: fmt.Sprintf(`const big = "x".repeat(%d)`, pickSize(16<<20, 2<<20)),
			code:  `Function(big)`,
		},
		{
			setup: fmt.Sprintf(`const big = "x".repeat(%d)`, pickSize(16<<20, 2<<20)),
			code:  `new ShadowRealm().evaluate(big)`,
		},
		{
			setup: fmt.Sprintf(`const big = "x".repeat(%d)`, pickSize(16<<20, 2<<20)),
			code:  `new Error(big).stack`,
		},
		{
			setup: fmt.Sprintf(`class BigError extends Error {} BigError.prototype.name = "x".repeat(%d)`, pickSize(16<<20, 2<<20)),
			code:  `new BigError("boom").stack`,
		},
		{
			setup: fmt.Sprintf(`const big = "x".repeat(%d)`, pickSize(16<<20, 2<<20)),
			code:  `({})[big] = 1`,
		},
		{
			setup: fmt.Sprintf(`const s = '"\\n' + "a".repeat(%d) + '"'`, pickBudget(8<<20, 1<<20)),
			code:  `JSON.parse(s)`,
		},
		{
			setup: fmt.Sprintf(`const pat = "(?<" + "a".repeat(%d) + ">x)"`, pickBudget(8<<20, 1<<20)),
			code:  `new RegExp(pat)`,
		},
		{
			setup: fmt.Sprintf(`const units = new Uint16Array(%d); units.fill(0x3042)`, pickBudget(1<<20, 256<<10)),
			code:  `String.fromCharCode.apply(null, units)`,
		},
		{
			setup: fmt.Sprintf(`const cps = new Int32Array(%d); cps.fill(0x1F600)`, pickBudget(1<<20, 200000)),
			code:  `String.fromCodePoint.apply(null, cps)`,
		},
		{
			setup: fmt.Sprintf(`const tag = "EN-X-" + "A1234567-".repeat(%d) + "A"`, pickBudget(700000, 100000)),
			code:  `new Intl.Locale(tag).toString()`,
		},
		{
			setup: fmt.Sprintf(`const src = 'let s = "\\n' + "a".repeat(%d) + '";'`, pickBudget(8<<20, 1<<20)),
			code:  `eval(src)`,
		},
		{
			setup: fmt.Sprintf(`const src = "let s = \x60\\r" + "a".repeat(%d) + "\x60;"`, pickBudget(8<<20, 1<<20)),
			code:  `eval(src) /* cr template */`,
		},
		{
			setup: fmt.Sprintf(`const src = "let b = 0x" + "0_".repeat(%d) + "1n;"`, pickBudget(2<<20, 256<<10)),
			code:  `eval(src) /* underscore bigint */`,
		},
		{
			setup: fmt.Sprintf(`const src = "let \\u0061" + "a".repeat(%d) + " = 1;"`, pickBudget(8<<20, 1<<20)),
			code:  `eval(src) /* escaped ident */`,
		},
		{
			setup: fmt.Sprintf(`const big = 1n << %dn`, pickBudget(6000000, 1000000)),
			code:  `big.toString(2)`,
		},
		{
			setup: fmt.Sprintf(`const big = 1n << %dn`, pickBudget(6000000, 1000000)),
			code:  `big.toString(10)`,
		},
		{
			setup: fmt.Sprintf(`const big = 1n << %dn`, pickBudget(6000000, 1000000)),
			code:  `new Intl.NumberFormat('en-US').format(big)`,
		},
		{
			setup: fmt.Sprintf(`const rep = Array.from({length: %d}, (_, i) => "k" + i)`, pickBudget(250000, 70000)),
			code:  `JSON.stringify({a: 1}, rep)`,
		},
	} {
		t.Run(tc.code, func(t *testing.T) {
			var vm ekuma.VM
			if tc.deferRejections {
				ekuma.DeferUnhandledRejections(&vm)
			}
			if _, err := runScript(ctx, &vm, "setup", tc.setup); err != nil {
				t.Fatal(err)
			}
			script, err := vm.ParseScript(ctx, "budget", tc.code)
			if err != nil {
				t.Fatal(err)
			}
			_, gap := ekuma.MeasureVMPoll(&vm, max(1, tc.polls), func() { _, err = script.Evaluate(ctx) })
			if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v, want poll budget exceeded", err)
			}
			checkAllocGap(t, gap, 4<<20)
		})
	}
	t.Run("ProxyApply", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup", `
			const proxy = new Proxy(function(){}, {apply() { throw 1; }});
			const args = Array(200000).fill(null);
		`); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "budget", `Reflect.apply(proxy, null, args)`)
		if err != nil {
			t.Fatal(err)
		}
		// Three hole scans and one stack growth precede the proxy. Stop
		// at the next poll, before the argument copy and trap call.
		_, gap := ekuma.MeasureVMPoll(&vm, 5, func() { _, err = script.Evaluate(ctx) })
		if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("error = %v, want poll budget exceeded", err)
		}
		checkAllocGap(t, gap, 4<<20)
	})
}

func TestBufferCopyPolls(t *testing.T) {
	ctx := t.Context()
	bufSize := 32 << 20
	var minPolls uint64 = 31
	if testing.Short() || limits.SmallAddressSpace {
		bufSize = 4 << 20
		minPolls = 3
	}
	setup := fmt.Sprintf(`
		const n = %d;
		const buf = new ArrayBuffer(n), a = new Uint8Array(buf);
		const shared = new SharedArrayBuffer(n);
		a[n - (1 << 20) - 1] = 7;
	`, bufSize)
	for _, code := range []string{
		"buf.slice()", "shared.slice()", "a.slice()", "a.with(0, 42)", `a.copyWithin(1, 0); if (a[n - (1 << 20)] !== 7) throw new Error("overlap")`,
		"buf.transfer(n+1)", "buf.transferToFixedLength(n+1)", "buf.transferToImmutable(n+1)",
		"a.set(new Int8Array(buf))", "a.set(new Int8Array(shared))",
	} {
		t.Run(code, func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup", setup); err != nil {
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
			if polls < minPolls {
				t.Errorf("polls = %d, want >= %d", polls, minPolls)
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

func TestAllocationPollingCancellation(t *testing.T) {
	ctx := t.Context()
	propKeyPollCount := poll.AllocLimit[value.PropKey]() + 1

	t.Run("DynamicImportNoLoaderSkipsRequestKey", func(t *testing.T) {
		var vm ekuma.VM
		ekuma.DeferUnhandledRejections(&vm)
		size := 16 << 20
		if testing.Short() || limits.SmallAddressSpace {
			size = 2 << 20
		}
		if _, err := runScript(ctx, &vm, "setup.js", fmt.Sprintf(`const big = "x".repeat(%d);`, size)); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "import.js", `let rejected = false; import(big).catch(e => { rejected = e instanceof TypeError; });`)
		if err != nil {
			t.Fatal(err)
		}
		_, gap := ekuma.MeasureVMPoll(&vm, 0, func() {
			if _, err = script.Evaluate(ctx); err != nil {
				return
			}
			_, err = vm.AwaitJobs(ctx)
		})
		if err != nil {
			t.Fatalf("Evaluate/AwaitJobs: %v", err)
		}
		v, err := runScript(ctx, &vm, "check.js", `rejected`)
		if err != nil {
			t.Fatal(err)
		}
		if !v.Bool() {
			t.Errorf("rejected = false, want true")
		}
		checkAllocGap(t, gap, 4<<20)
	})

	t.Run("DynamicImportRequestKeyPolls", func(t *testing.T) {
		var vm ekuma.VM
		ekuma.DeferUnhandledRejections(&vm)
		vm.SetModuleLoader(func(_ context.Context, _ ekuma.ModuleRequest) (*ekuma.Module, error) {
			return nil, errors.New("not found")
		})
		size := 16 << 20
		if testing.Short() || limits.SmallAddressSpace {
			size = 2 << 20
		}
		if _, err := runScript(ctx, &vm, "setup.js", fmt.Sprintf(`const big = "x".repeat(%d);`, size)); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "import.js", `import(big)`)
		if err != nil {
			t.Fatal(err)
		}
		_, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
			_, err = script.Evaluate(ctx)
		})
		if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("error = %v, want %v", err, ekuma.ErrPollBudgetExceeded)
		}
		checkAllocGap(t, gap, 4<<20)
	})

	t.Run("AsyncGeneratorDequeueShrinkPolls", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			let resolve1, resolve2;
			const gate1 = new Promise(r => { resolve1 = r; });
			const gate2 = new Promise(r => { resolve2 = r; });
			async function* gen() {
				await gate1;
				for (let i = 0; i < 7499; i++) {
					yield i;
				}
				await gate2;
				while (true) {
					yield 0;
				}
			}
			const it = gen();
			for (let i = 0; i < 10000; i++) {
				it.next();
			}
			resolve1();
		`); err != nil {
			t.Fatal(err)
		}
		if _, err := vm.AwaitJobs(ctx); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "drain.js", `resolve2();`)
		if err != nil {
			t.Fatal(err)
		}
		_, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
			if _, err = script.Evaluate(ctx); err != nil {
				return
			}
			_, err = vm.AwaitJobs(ctx)
		})
		if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("error = %v, want %v", err, ekuma.ErrPollBudgetExceeded)
		}
		checkAllocGap(t, gap, 4<<20)
	})

	t.Run("ForInVisitReceiverPolls", func(t *testing.T) {
		var vm ekuma.VM
		evalCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		cancelFn := vm.ValueOf(ekuma.Func(func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			cancel()
			return nil, nil
		}))
		if err := vm.Global().Set(ctx, "cancelNow", cancelFn); err != nil {
			t.Fatal(err)
		}
		if _, err := runScript(ctx, &vm, "setup.js", fmt.Sprintf(`
			const obj = Object.create({ inherited: 1 });
			for (let i = 0; i < %d; i++) {
				obj["k" + i] = i;
			}
		`, propKeyPollCount)); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "forin.js", fmt.Sprintf(`
			for (const k in obj) {
				if (k === "k%d") {
					cancelNow();
				}
			}
		`, propKeyPollCount-1))
		if err != nil {
			t.Fatal(err)
		}
		_, err = script.Evaluate(evalCtx)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want %v", err, context.Canceled)
		}
	})

	t.Run("WeakMapPrimitiveKeysPolls", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			const wm0 = new WeakMap();
			const wm = new WeakMap();
			const keys = [];
			for (let i = 0; i < 4096; i++) {
				const k = {};
				keys.push(k);
				wm0.set(k, 1);
				wm.set(k, i);
			}
			const extra = {};
			wm0.set(extra, 1);
		`); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "weakprim.js", `wm.set(extra, 1)`)
		if err != nil {
			t.Fatal(err)
		}
		_, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
			_, err = script.Evaluate(ctx)
		})
		if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("error = %v, want %v", err, ekuma.ErrPollBudgetExceeded)
		}
		checkAllocGap(t, gap, 4<<20)
	})

	t.Run("ModuleNamespaceCreateAndOwnKeysPolls", func(t *testing.T) {
		makeBigModule := func(vm *ekuma.VM) *ekuma.Module {
			exports := make(map[string]ekuma.Value, propKeyPollCount)
			one := vm.ValueOf(1)
			for i := range propKeyPollCount {
				exports["e"+strconv.Itoa(i)] = one
			}
			return vm.NewSyntheticModule("big", exports)
		}

		t.Run("create", func(t *testing.T) {
			var vm ekuma.VM
			big := makeBigModule(&vm)
			vm.SetModuleLoader(func(_ context.Context, _ ekuma.ModuleRequest) (*ekuma.Module, error) {
				return big, nil
			})
			mod, err := vm.ParseModule(ctx, "main.js", `import * as ns from "big"; ns.e0;`)
			if err != nil {
				t.Fatal(err)
			}
			_, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, err = mod.Evaluate(ctx)
			})
			if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v, want %v", err, ekuma.ErrPollBudgetExceeded)
			}
			checkAllocGap(t, gap, 4<<20)
		})

		t.Run("ownKeys", func(t *testing.T) {
			var vm ekuma.VM
			big := makeBigModule(&vm)
			vm.SetModuleLoader(func(_ context.Context, _ ekuma.ModuleRequest) (*ekuma.Module, error) {
				return big, nil
			})
			mod, err := vm.ParseModule(ctx, "main.js", `import * as ns from "big"; globalThis.ns = ns;`)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := mod.Evaluate(ctx); err != nil {
				t.Fatal(err)
			}
			script, err := vm.ParseScript(ctx, "ownkeys.js", `Reflect.ownKeys(ns)`)
			if err != nil {
				t.Fatal(err)
			}
			_, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, err = script.Evaluate(ctx)
			})
			if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v, want %v", err, ekuma.ErrPollBudgetExceeded)
			}
			checkAllocGap(t, gap, 4<<20)
		})
	})

	t.Run("ProxyOwnKeysByteBudgetPolls", func(t *testing.T) {
		var vm ekuma.VM
		evalCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		cancelFn := vm.ValueOf(ekuma.Func(func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			cancel()
			return nil, nil
		}))
		if err := vm.Global().Set(ctx, "cancelNow", cancelFn); err != nil {
			t.Fatal(err)
		}
		if _, err := runScript(ctx, &vm, "setup.js", fmt.Sprintf(`
			const keys = [];
			for (let i = 0; i < %d; i++) {
				keys.push("k" + i);
			}
			const proxy = new Proxy({}, {
				ownKeys() {
					cancelNow();
					return keys;
				},
			});
		`, propKeyPollCount)); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "proxy.js", `Reflect.ownKeys(proxy)`)
		if err != nil {
			t.Fatal(err)
		}
		_, err = script.Evaluate(evalCtx)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want %v", err, context.Canceled)
		}
	})

	t.Run("MapReindexByteBudgetPolls", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			const m = new Map();
			for (let i = 0; i < 12000; i++) {
				m.set("long_string_key_for_map_" + i, i);
			}
			for (let i = 6001; i < 12000; i++) {
				m.delete("long_string_key_for_map_" + i);
			}
		`); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "shrink.js", `m.delete("long_string_key_for_map_6000")`)
		if err != nil {
			t.Fatal(err)
		}
		_, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
			_, err = script.Evaluate(ctx)
		})
		if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("error = %v, want %v", err, ekuma.ErrPollBudgetExceeded)
		}
		checkAllocGap(t, gap, 4<<20)
	})

	t.Run("WeakMapShrinkByteBudgetPolls", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			const wm = new WeakMap();
			const keys = [];
			const n = 9000;
			for (let i = 0; i < 4*n; i++) {
				const k = {};
				keys.push(k);
				wm.set(k, k);
			}
			for (let i = n; i < 4*n; i++) {
				wm.delete(keys[i]);
			}
		`); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "weakshrink.js", `wm.delete(keys[0])`)
		if err != nil {
			t.Fatal(err)
		}
		_, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
			_, err = script.Evaluate(ctx)
		})
		if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("error = %v, want %v", err, ekuma.ErrPollBudgetExceeded)
		}
		checkAllocGap(t, gap, 4<<20)
	})

	t.Run("ClonePackedNumsPolls", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			const l = { a: 1 };
			for (let i = 0; i < 65536; i++) {
				l[i] = i + 0.5;
			}
		`); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(ctx, "clone.js", `({ ...l })`)
		if err != nil {
			t.Fatal(err)
		}
		_, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
			_, err = script.Evaluate(ctx)
		})
		if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("error = %v, want %v", err, ekuma.ErrPollBudgetExceeded)
		}
		checkAllocGap(t, gap, 4<<20)
	})

	for _, op := range []string{"freeze", "seal"} {
		t.Run("Object_"+op+"_PlainPrivateShapePolls", func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", `
				const o = {};
				for (let i = 0; i < 65536; i++) {
					o["p" + i] = i;
				}
			`); err != nil {
				t.Fatal(err)
			}
			script, err := vm.ParseScript(ctx, op+".js", "Object."+op+"(o)")
			if err != nil {
				t.Fatal(err)
			}
			_, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, err = script.Evaluate(ctx)
			})
			if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("Object.%s error = %v, want %v", op, err, ekuma.ErrPollBudgetExceeded)
			}
			checkAllocGap(t, gap, 4<<20)
		})
	}
}

func TestSubChunkChargeWorkPolls(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name  string
		setup string
		run   string
	}{
		{
			name: "SharedArrayBufferAlloc",
			run: `
				let last;
				for (let i = 0; i < 16; i++) {
					last = new SharedArrayBuffer(32768);
				}
				last.byteLength;
			`,
		},
		{
			name: "TypedArrayFill",
			setup: `
				const ta = new Uint8Array(32768);
			`,
			run: `
				for (let i = 0; i < 16; i++) {
					ta.fill(i & 0xff);
				}
			`,
		},
		{
			name: "TypedArraySet",
			setup: `
				const src = new Uint8Array(32768);
				const dst = new Uint8Array(32768);
			`,
			run: `
				for (let i = 0; i < 16; i++) {
					dst.set(src);
				}
			`,
		},
		{
			name: "TypedArrayIndexOf",
			setup: `
				const ta = new Uint8Array(32768);
			`,
			run: `
				let s = 0;
				for (let i = 0; i < 16; i++) {
					s += ta.indexOf(1);
				}
				s;
			`,
		},
		{
			name: "BigIntToStringRadix2OutputGate",
			setup: `
				const b = 1n << 8190n;
			`,
			run: `
				let n = 0;
				for (let i = 0; i < 16; i++) {
					n += b.toString(2).length;
				}
				n;
			`,
		},
		{
			name: "NumberToStringRadix2",
			run: `
				let n = 0;
				for (let i = 0; i < 80; i++) {
					n += Number.MAX_VALUE.toString(2).length;
				}
				n;
			`,
		},
		{
			name: "BigIntAsIntNTrailingZeroBits",
			setup: `
				const width = 1 << 20;
				const neg = -(1n << BigInt(width - 1));
			`,
			run: `
				let ok = true;
				for (let i = 0; i < 8; i++) {
					ok = ok && BigInt.asIntN(width, neg) === neg;
				}
				ok;
			`,
		},
		{
			name: "BigIntExpSubStepBits",
			run: `
				let last = 0n;
				for (let i = 0; i < 16; i++) {
					last = 2n ** 60000n;
				}
				last > 0n;
			`,
		},
		{
			name: "TypedArrayJoinSubThreshold",
			setup: `
				const ta = new Uint8Array(128);
			`,
			run: `
				let s = 0;
				for (let i = 0; i < 256; i++) {
					s += ta.join(",").length;
				}
				s;
			`,
		},
		{
			name: "StringPadStartSubThreshold",
			setup: `
				const s = "x";
			`,
			run: `
				let n = 0;
				for (let i = 0; i < 256; i++) {
					n += s.padStart(512, "ab").length;
				}
				n;
			`,
		},
		{
			name: "StringConcat",
			setup: `
				const piece = "a".repeat(32768);
			`,
			run: `
				let s = "";
				for (let i = 0; i < 16; i++) {
					s += piece;
				}
				s.length;
			`,
		},
		{
			name: "StringEqual",
			setup: `
				const a = "a".repeat(32767) + "b";
				const b = "a".repeat(32767) + "b";
			`,
			run: `
				let ok = true;
				for (let i = 0; i < 16; i++) {
					ok = ok && (a === b);
				}
				ok;
			`,
		},
		{
			name: "StringCompare",
			setup: `
				const a = "a".repeat(32767) + "b";
				const b = "a".repeat(32767) + "c";
			`,
			run: `
				let ok = true;
				for (let i = 0; i < 16; i++) {
					ok = ok && (a < b);
				}
				ok;
			`,
		},
		{
			name: "RegExpEscape",
			setup: `
				const s = "a".repeat(32768);
			`,
			run: `
				let r = "";
				for (let i = 0; i < 16; i++) {
					r = RegExp.escape(s);
				}
				r.length;
			`,
		},
		{
			name: "BigIntAdd",
			setup: `
				const a = 1n << 131072n;
				const b = 1n << 131072n;
			`,
			run: `
				let c = 0n;
				for (let i = 0; i < 16; i++) {
					c = a + b;
				}
				c;
			`,
		},
		{
			name: "BigIntBitOr",
			setup: `
				const a = 1n << 131072n;
				const b = 1n << 131071n;
			`,
			run: `
				let c = 0n;
				for (let i = 0; i < 16; i++) {
					c = a | b;
				}
				c;
			`,
		},
		{
			name: "StringStartsWithEarlyMismatch",
			setup: `
				const s = "a".repeat(30000);
				const sub = "a".repeat(20000) + "b" + "a".repeat(9999);
			`,
			run: `
				let ok = false;
				for (let i = 0; i < 16; i++) {
					ok = ok || s.startsWith(sub);
				}
				ok;
			`,
		},
		{
			name: "TypedArraySortSubInterval",
			setup: `
				const ta = new Int32Array(1000);
				for (let i = 0; i < ta.length; i++) {
					ta[i] = ta.length - i;
				}
			`,
			run: `
				for (let i = 0; i < 64; i++) {
					ta.sort();
				}
			`,
		},
		{
			name: "TypedArrayReverseSubChunk",
			setup: `
				const ta = new Float64Array(2046);
			`,
			run: `
				for (let i = 0; i < 128; i++) {
					ta.reverse();
				}
			`,
		},
		{
			name: "BoxIntsSubInterval",
			setup: `
				const arrs = [];
				for (let i = 0; i < 64; i++) {
					const a = new Array(2048);
					for (let j = 0; j < 2048; j++) {
						a[j] = j;
					}
					arrs.push(a);
				}
			`,
			run: `
				for (let i = 0; i < 64; i++) {
					arrs[i].push("x");
				}
			`,
		},
		{
			name: "BoxNumsSubInterval",
			setup: `
				const arrs = [];
				for (let i = 0; i < 64; i++) {
					const a = new Array(2048);
					for (let j = 0; j < 2048; j++) {
						a[j] = j + 0.5;
					}
					arrs.push(a);
				}
			`,
			run: `
				for (let i = 0; i < 64; i++) {
					arrs[i].push("x");
				}
			`,
		},
		{
			name: "ArrayFlatEmptySubarrays",
			setup: `
				const a = new Array(2000);
				for (let i = 0; i < 2000; i++) {
					a[i] = [];
				}
			`,
			run: strings.Repeat("a.flat(1);\n", 32),
		},
		{
			name: "TypedArrayForEachSubChunk",
			setup: `
				const ta = new Uint8Array(4096);
				const fn = () => {};
			`,
			run: strings.Repeat("ta.forEach(fn);\n", 20),
		},
		{
			name: "SetForEachSubChunk",
			setup: `
				const s = new Set();
				for (let i = 0; i < 4096; i++) {
					s.add(i);
				}
				const fn = () => {};
			`,
			run: strings.Repeat("s.forEach(fn);\n", 20),
		},
		{
			name: "MapForEachSubChunk",
			setup: `
				const m = new Map();
				for (let i = 0; i < 4096; i++) {
					m.set(i, i);
				}
				const fn = () => {};
			`,
			run: strings.Repeat("m.forEach(fn);\n", 20),
		},
		{
			name: "SetIntersectionSubChunk",
			setup: `
				const a = new Set();
				const b = new Set();
				for (let i = 0; i < 4096; i++) {
					a.add(i);
					b.add(i + 4096);
				}
			`,
			run: strings.Repeat("a.intersection(b);\n", 20),
		},
		{
			name: "ProxyArrayIsArraySubChunk",
			setup: `
				let p = [];
				for (let i = 0; i < 4096; i++) {
					p = new Proxy(p, {});
				}
			`,
			run: strings.Repeat("Array.isArray(p);\n", 20),
		},
		{
			name: "DeepProtoChainInSubChunk",
			setup: `
				let o = {};
				for (let i = 0; i < 4096; i++) {
					o = Object.create(o);
				}
			`,
			run: strings.Repeat("'nope' in o;\n", 20),
		},
		{
			name: "SparseArrayShiftSubChunk",
			setup: `
				const a = [];
				for (let i = 0; i < 4096; i++) {
					a[i * 100000] = i;
				}
			`,
			run: strings.Repeat("a.shift();\n", 20),
		},
		{
			name:  "StringFromCharCodeSubChunk",
			setup: `const codes = new Array(4096).fill(65);`,
			run:   strings.Repeat("String.fromCharCode.apply(null, codes);\n", 20),
		},
		{
			name:  "IteratorToArraySubChunk",
			setup: `const a = new Array(4096).fill(1);`,
			run:   strings.Repeat("a.values().toArray();\n", 20),
		},
		{
			name:  "DateParseFractionalZerosSubChunk",
			setup: `const s = "2026-01-01T00:00:00." + "0".repeat(8192) + "Z";`,
			run:   strings.Repeat("Date.parse(s);\n", 16),
		},
		{
			name:  "TemporalDurationZerosSubChunk",
			setup: `const s = "P" + "0".repeat(4096) + "Y";`,
			run:   strings.Repeat("Temporal.Duration.from(s);\n", 24),
		},
		{
			name:  "TemporalPlainDateAnnotationSubChunk",
			setup: `const s = "2026-01-01[x=" + "a".repeat(3500) + "]";`,
			run:   strings.Repeat("Temporal.PlainDate.from(s);\n", 24),
		},
		{
			name:  "TemporalPlainDateInvalidCalendarAnyGoalSubChunk",
			setup: `const cal = "2026-01-01[x=" + "a".repeat(3500) + "!";`,
			run:   strings.Repeat("try { Temporal.PlainDate.from({ year: 2026, month: 1, day: 1, calendar: cal }); } catch {}\n", 16),
		},
		{
			name:  "RegExpSyntaxErrorSubChunk",
			setup: `const pat = "a".repeat(3500) + "(";`,
			run:   strings.Repeat("try { new RegExp(pat); } catch {}\n", 30),
		},
		{
			name:  "RegExpSyntaxErrorNodesSubChunk",
			setup: `const pat = "(a)".repeat(500) + "(";`,
			run:   strings.Repeat("try { new RegExp(pat); } catch {}\n", 30),
		},
		{
			name: "RegExpValidPatternSubChunk",
			setup: `
				const base = "a".repeat(3500);
				const pats = Array.from({ length: 30 }, (_, i) => base + i);
			`,
			run: func() string {
				var b strings.Builder
				for i := range 30 {
					fmt.Fprintf(&b, "new RegExp(pats[%d]);\n", i)
				}
				return b.String()
			}(),
		},
		{
			name: "RegExpCachedPatternSubChunk",
			setup: `
				const pat = "a".repeat(3500);
				new RegExp(pat);
			`,
			run: strings.Repeat("new RegExp(pat);\n", 30),
		},
		{
			name: "IntlCollatorCompareFrenchBackwardsSubChunk",
			setup: `
				const coll = new Intl.Collator("fr");
				const a = "a".repeat(4096) + "\u00e9";
				const b = "a".repeat(4096) + "e";
			`,
			run: strings.Repeat("coll.compare(a, b);\n", 24),
		},
		{
			name:  "IntlLocaleInvalidTailSubChunk",
			setup: `const tag = "en" + "-abcd".repeat(1900) + "-123456789";`,
			run:   strings.Repeat("try { new Intl.Locale(tag); } catch {}\n", 16),
		},
		{
			name: "StringReplaceEmptyCaptureTemplateSubChunk",
			setup: `
				const s = "a";
				const tpl = "$1".repeat(2048);
			`,
			run: strings.Repeat("s.replace(/a/, tpl);\n", 40),
		},
		{
			name: "StringReplaceStringTemplateSubChunk",
			setup: `
				const s = "a";
				const tpl = "$&".repeat(2048);
			`,
			run: strings.Repeat("s.replace('a', tpl);\n", 40),
		},
		{
			name: "RegExpReplaceCustomExecTemplateSubChunk",
			setup: `
				const s = "a";
				const tpl = "$1".repeat(2048);
				const rx = /a/;
				rx.exec = RegExp.prototype.exec;
			`,
			run: strings.Repeat("s.replace(rx, tpl);\n", 40),
		},
		{
			name:  "EvalSubChunkParseAndCompile",
			setup: `const src = "1" + "+1".repeat(1500);`,
			run:   strings.Repeat("eval(src);\n", 25),
		},
		{
			name:  "ToLocaleLowerCaseLtCombiningSubChunk",
			setup: `const s = "I" + "\u0300".repeat(4096);`,
			run:   strings.Repeat("s.toLocaleLowerCase('lt');\n", 16),
		},
		{
			name:  "ToLocaleUpperCaseElCombiningSubChunk",
			setup: `const s = "\u03b1" + "\u0301".repeat(4096);`,
			run:   strings.Repeat("s.toLocaleUpperCase('el');\n", 16),
		},
		{
			name:  "StringConcatSubChunkNonBuffered",
			setup: `const a = "a".repeat(32768); const b = "b".repeat(32768);`,
			run:   strings.Repeat("a + b;\n", 16),
		},
		{
			name:  "StringConcatASCIIBytesSuffixSubChunk",
			setup: `const a = "a".repeat(32768);`,
			run:   strings.Repeat("a + 12345;\n", 16),
		},
		{
			name:  "StringConcatASCIIBytesPrefixSubChunk",
			setup: `const b = "b".repeat(32768);`,
			run:   strings.Repeat("12345 + b;\n", 16),
		},
		{
			name:  "ArrayJoinElementsSubChunk",
			setup: `const o = { length: 4096 }; for (let i = 0; i < 4096; i++) o[i] = "";`,
			run:   strings.Repeat("Array.prototype.join.call(o, '');\n", 20),
		},
		{
			name:  "RegExpReplaceLiteralExpansionSubChunk",
			setup: `const s = "a".repeat(64); const rep = "b".repeat(1024);`,
			run:   strings.Repeat("s.replace(/a/g, rep);\n", 16),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var vm ekuma.VM
			if tc.setup != "" {
				if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
					t.Fatal(err)
				}
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.run)
			if err != nil {
				t.Fatal(err)
			}
			polls, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, err = script.Evaluate(ctx)
			})
			if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("%s: error = %v (polls=%d), want %v", tc.name, err, polls, ekuma.ErrPollBudgetExceeded)
			}
			checkAllocGap(t, gap, 4<<20)
		})
	}
}

func TestExecFastDeepInstanceofAndBoxedSetLengthPoll(t *testing.T) {
	ctx := t.Context()

	t.Run("OpInstanceofDeepChain", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			function C() {}
			globalThis.GlobalC = C;
			let o = {};
			for (let i = 0; i < 200; i++) {
				o = Object.create(o);
			}
			globalThis.deepObj = o;
			// Warm the instanceof caches.
			o instanceof C;
			o instanceof GlobalC;
		`); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name string
			src  string
		}{
			{
				name: "OpInstanceof",
				src:  "(function(o, c) {\n" + strings.Repeat("o instanceof c;\n", 400) + "})(deepObj, GlobalC);",
			},
			{
				name: "OpInstanceofGlobal",
				src:  "(function(o) {\n" + strings.Repeat("o instanceof GlobalC;\n", 400) + "})(deepObj);",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				script, err := vm.ParseScript(ctx, tc.name+".js", tc.src)
				if err != nil {
					t.Fatal(err)
				}
				var evalErr error
				polls, _ := ekuma.MeasureVMPoll(&vm, 0, func() {
					_, evalErr = script.Evaluate(ctx)
				})
				if evalErr != nil {
					t.Fatalf("Evaluate failed: %v", evalErr)
				}
				if polls == 0 {
					t.Errorf("%s: 0 polls for 80,000 prototype hops, want > 0", tc.name)
				}
			})
		}
	})

	t.Run("OpSetLengthBoxedTruncation", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", `
			globalThis.arrs = [];
			for (let k = 0; k < 60; k++) {
				const a = new Array(2000);
				for (let i = 0; i < 2000; i++) {
					a[i] = {};
				}
				arrs.push(a);
			}
		`); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		b.WriteString("(function(arrs) {\n")
		for k := range 60 {
			fmt.Fprintf(&b, "arrs[%d].length = 500;\n", k)
		}
		b.WriteString("})(arrs);")
		script, err := vm.ParseScript(ctx, "setlength.js", b.String())
		if err != nil {
			t.Fatal(err)
		}
		var evalErr error
		polls, _ := ekuma.MeasureVMPoll(&vm, 0, func() {
			_, evalErr = script.Evaluate(ctx)
		})
		if evalErr != nil {
			t.Fatalf("Evaluate failed: %v", evalErr)
		}
		if polls == 0 {
			t.Errorf("OpSetLength boxed truncation: 0 polls for 90,000 cleared boxed elements, want > 0")
		}
	})
}

func TestRegExpQuietKernelPollAccounting(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name     string
		setup    string
		script   string
		want     string
		minPolls uint64
	}{
		{
			name: "StickyLiteralMiss",
			setup: `
				const s = "a".repeat(60000) + "b";
				const r = new RegExp("a".repeat(60000) + "c", "y");
			`,
			script: `
				let ok = true;
				for (let i = 0; i < 4; i++) {
					r.lastIndex = 0;
					if (r.test(s)) ok = false;
				}
				String(ok);
			`,
			want:     "true",
			minPolls: 2,
		},
		{
			name: "NonASCIILiteralSeek",
			setup: `
				const ss = Array.from({length: 4}, (_, i) => "é".repeat(15000) + "z" + "é".repeat(15000) + String(i));
				const r = /z/g;
			`,
			script: `
				let count = 0;
				for (let i = 0; i < 4; i++) {
					r.lastIndex = 14999;
					const m = r.exec(ss[i]);
					if (m && m[0] === "z" && m.index === 15000) count++;
				}
				String(count);
			`,
			want:     "4",
			minPolls: 2,
		},
		{
			name: "StringReplaceEmptySubjectLongTemplate",
			setup: `
				const pat = "a".repeat(60000);
				const rep = "b".repeat(60000);
			`,
			script: `
				let out = "";
				for (let i = 0; i < 4; i++) {
					out = "".replace(pat, rep);
				}
				out;
			`,
			want:     "",
			minPolls: 4,
		},
		{
			name: "RegExpReplaceEmptySubjectLongTemplate",
			setup: `
				const rep = "b".repeat(60000);
				const r = /a/;
			`,
			script: `
				let out = "";
				for (let i = 0; i < 4; i++) {
					out = "".replace(r, rep);
				}
				out;
			`,
			want:     "",
			minPolls: 4,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
				t.Fatal(err)
			}
			script, err := vm.ParseScript(ctx, "test.js", tc.script)
			if err != nil {
				t.Fatal(err)
			}
			var got ekuma.Value
			polls, _ := ekuma.MeasureVMPoll(&vm, 0, func() {
				got, err = script.Evaluate(ctx)
			})
			if err != nil {
				t.Fatalf("Evaluate error = %v", err)
			}
			if got.String() != tc.want {
				t.Errorf("result = %q, want %q", got.String(), tc.want)
			}
			if polls < tc.minPolls {
				t.Errorf("polls = %d, want at least %d", polls, tc.minPolls)
			}
		})
	}
}

func TestGeneratorFrameAllocPollBudget(t *testing.T) {
	ctx := t.Context()

	nregs := 16000
	if testing.Short() || limits.SmallAddressSpace {
		nregs = 8000
	}
	var setup strings.Builder
	setup.WriteString("function* big() {\n")
	for i := range nregs {
		fmt.Fprintf(&setup, "let v%d = %d;\n", i, i)
	}
	setup.WriteString("yield v0;\n}\n")

	const calls = 64
	const runSrc = `
		let n = 0;
		for (let i = 0; i < 64; i++) {
			big();
			n++;
		}
		n;
	`

	t.Run("WatchdogPollsAndGap", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", setup.String()); err != nil {
			t.Fatalf("setup failed: %v", err)
		}
		script, err := vm.ParseScript(ctx, "gen_alloc.js", runSrc)
		if err != nil {
			t.Fatalf("ParseScript: %v", err)
		}
		polls, maxGap := ekuma.MeasureVMPoll(&vm, 0, func() {
			_, err = script.Evaluate(ctx)
		})
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if polls < calls {
			t.Errorf("polls = %d, want >= %d", polls, calls)
		}
		const maxAllocGapBudget = 12 << 20
		checkAllocGap(t, maxGap, maxAllocGapBudget)
	})

	t.Run("PollBudgetStop", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", setup.String()); err != nil {
			t.Fatalf("setup failed: %v", err)
		}
		script, err := vm.ParseScript(ctx, "gen_stop.js", runSrc)
		if err != nil {
			t.Fatalf("ParseScript: %v", err)
		}
		var evalErr error
		polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
			_, evalErr = script.Evaluate(ctx)
		})
		if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("error = %v (polls=%d), want %v", evalErr, polls, ekuma.ErrPollBudgetExceeded)
		}
	})
}

func TestIteratorAndCollectionPollBudget(t *testing.T) {
	ctx := t.Context()

	n := 200000
	if testing.Short() || limits.SmallAddressSpace {
		n = 70000
	}
	const maxAllocGapBudget = 12 << 20

	setup := fmt.Sprintf(`
		const N = %d;
		const mp = new Map();
		const st = new Set();
		const st2 = new Set();
		const stDisjoint = new Set();
		for (let i = 0; i < N; i++) {
			mp.set(i, i);
			st.add(i);
			st2.add(i);
			stDisjoint.add(N + i);
		}
		const mpDeleted = new Map(mp);
		mpDeleted.delete(0);
		const bigStr = "a".repeat(N);
	`, n)

	var vm ekuma.VM
	if _, err := runScript(ctx, &vm, "setup.js", setup); err != nil {
		t.Fatalf("setup failed: %v", err)
	}

	cases := []struct {
		name string
		code string
	}{
		{name: "MapEntriesDrop", code: `mp.entries().drop(N).next().done`},
		{name: "MapEntriesAfterDeletionDrop", code: `mpDeleted.entries().drop(N - 1).next().done`},
		{name: "MapKeysDrop", code: `mp.keys().drop(N).next().done`},
		{name: "MapValuesToArray", code: `mp.values().toArray().length`},
		{name: "MapEntriesForEach", code: `mp.entries().forEach(() => {})`},
		{name: "MapKeysFilter", code: `mp.keys().filter(() => false).next().done`},
		{name: "MapKeysMapTake", code: `mp.keys().map(x => x).take(N).toArray().length`},
		{name: "MapKeysFlatMap", code: `mp.keys().flatMap(() => []).next().done`},
		{name: "MapKeysReduce", code: `mp.keys().reduce((a, b) => a + b, 0)`},
		{name: "MapKeysSome", code: `mp.keys().some(() => false)`},
		{name: "MapKeysEvery", code: `mp.keys().every(() => true)`},
		{name: "MapKeysFind", code: `mp.keys().find(() => false)`},
		{name: "StringIteratorDrop", code: `bigStr[Symbol.iterator]().drop(N).next().done`},
		{name: "SetEntriesDrop", code: `st.entries().drop(N).next().done`},
		{name: "SetValuesDrop", code: `st.values().drop(N).next().done`},
		{name: "MapForEach", code: `mp.forEach(() => {})`},
		{name: "SetForEach", code: `st.forEach(() => {})`},
		{name: "SetUnion", code: `st.union(st2).size`},
		{name: "SetIntersection", code: `st.intersection(st2).size`},
		{name: "SetDifference", code: `st.difference(stDisjoint).size`},
		{name: "SetSymmetricDifference", code: `st.symmetricDifference(st2).size`},
		{name: "SetIsSubsetOf", code: `st.isSubsetOf(st2)`},
		{name: "SetIsSupersetOf", code: `st.isSupersetOf(st2)`},
		{name: "SetIsDisjointFrom", code: `st.isDisjointFrom(stDisjoint)`},
		{name: "NewSetFromString", code: `new Set(bigStr).size`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			polls, maxGap := ekuma.MeasureVMPoll(&vm, 0, func() {
				_, err = script.Evaluate(ctx)
			})
			if err != nil {
				t.Fatalf("Evaluate: %v", err)
			}
			if polls < 1 {
				t.Errorf("polls = %d, want >= 1", polls)
			}
			checkAllocGap(t, maxGap, maxAllocGapBudget)
		})
	}

	// Verify cooperative interruption stops promptly on poll budget = 1.
	for _, tc := range []struct {
		name string
		code string
	}{
		{name: "Interrupt_MapEntriesDrop", code: `mp.entries().drop(N).next()`},
		{name: "Interrupt_StringIteratorDrop", code: `bigStr[Symbol.iterator]().drop(N).next()`},
		{name: "Interrupt_MapForEach", code: `mp.forEach(() => {})`},
		{name: "Interrupt_SetIsSubsetOf", code: `st.isSubsetOf(st2)`},
		{name: "Interrupt_NewSetFromString", code: `new Set(bigStr)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ivm ekuma.VM
			if _, err := runScript(ctx, &ivm, "setup.js", setup); err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			script, err := ivm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			var evalErr error
			polls, _ := ekuma.MeasureVMPoll(&ivm, 1, func() {
				_, evalErr = script.Evaluate(ctx)
			})
			if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d), want %v", evalErr, polls, ekuma.ErrPollBudgetExceeded)
			}
		})
	}
}

func TestContainerAndListFormatPollBudget(t *testing.T) {
	ctx := t.Context()

	n := 100000
	listN := 200000
	longKeyN := 10000
	if testing.Short() || limits.SmallAddressSpace {
		n = 40000
		listN = 70000
		longKeyN = 4000
	}
	const maxAllocGapBudget = 12 << 20

	cases := []struct {
		name  string
		setup string
		code  string
	}{
		{
			name: "PromiseReactionChain",
			setup: fmt.Sprintf(`
				const N = %d;
				const p = new Promise(() => {});
				const f = () => {};
			`, n),
			code: `
				for (let i = 0; i < N; i++) {
					p.then(f);
				}
			`,
		},
		{
			name: "PromiseUnhandledRejections",
			setup: fmt.Sprintf(`
				const N = %d;
			`, n),
			code: `
				for (let i = 0; i < N; i++) {
					Promise.reject(i);
				}
			`,
		},
		{
			name: "PromiseMicrotaskEnqueue",
			setup: fmt.Sprintf(`
				const N = %d;
				const p = Promise.resolve(1);
				const f = () => {};
			`, n),
			code: `
				for (let i = 0; i < N; i++) {
					p.then(f);
				}
			`,
		},
		{
			name: "FinalizationRegistryRegister",
			setup: fmt.Sprintf(`
				const N = %d;
				const fr = new FinalizationRegistry(() => {});
				const tgt = {};
				const tok = {};
			`, n),
			code: `
				for (let i = 0; i < N; i++) {
					fr.register(tgt, i, tok);
				}
			`,
		},
		{
			name: "WeakMapOverflowRest",
			setup: fmt.Sprintf(`
				const N = %d;
				const k = {};
				const v = {};
				const wms = new Array(N);
				for (let i = 0; i < N; i++) {
					wms[i] = new WeakMap();
				}
			`, n),
			code: `
				for (let i = 0; i < N; i++) {
					wms[i].set(k, v);
				}
			`,
		},
		{
			name: "WeakMapSingleKeysGrowth",
			setup: fmt.Sprintf(`
				const N = %d;
				const wm = new WeakMap();
				const keys = new Array(N);
				const v = {};
				for (let i = 0; i < N; i++) {
					keys[i] = {};
				}
			`, n),
			code: `
				for (let i = 0; i < N; i++) {
					wm.set(keys[i], v);
				}
			`,
		},
		{
			name: "WeakSetAddFreshObjects",
			setup: fmt.Sprintf(`
				const N = %d;
				const ws = new WeakSet();
				const keys = new Array(N);
				for (let i = 0; i < N; i++) {
					keys[i] = {};
				}
			`, n),
			code: `
				for (let i = 0; i < N; i++) {
					ws.add(keys[i]);
				}
			`,
		},
		{
			name: "WeakMapSetPrimitiveFreshObjects",
			setup: fmt.Sprintf(`
				const N = %d;
				const wm = new WeakMap();
				const keys = new Array(N);
				for (let i = 0; i < N; i++) {
					keys[i] = {};
				}
			`, n),
			code: `
				for (let i = 0; i < N; i++) {
					wm.set(keys[i], i);
				}
			`,
		},
		{
			name: "SharedShapeSymbolFanOut",
			setup: fmt.Sprintf(`
				const N = %d;
				const syms = new Array(N);
				for (let i = 0; i < N; i++) {
					syms[i] = Symbol();
				}
			`, n),
			code: `
				for (let i = 0; i < N; i++) {
					const o = {};
					o[syms[i]] = i;
				}
			`,
		},
		{
			name: "SharedShapeLongKeyTransitionsAfterGC",
			setup: fmt.Sprintf(`
				const N = %d;
				const prefix = "x".repeat(1200);
				const live = new Array(300);
				for (let i = 0; i < live.length; i++) {
					const o = {};
					o[Symbol("live_" + i)] = i;
					live[i] = o;
				}
				const syms = new Array(N);
				for (let i = 0; i < N; i++) {
					syms[i] = Symbol(prefix + i);
				}
			`, longKeyN),
			code: `
				for (let i = 0; i < N; i++) {
					const o = {};
					o[syms[i]] = i;
				}
			`,
		},
		{
			name: "PrivateShapePropertyGrowth",
			setup: fmt.Sprintf(`
				const N = %d;
				const keys = new Array(N);
				for (let i = 0; i < N; i++) {
					keys[i] = "p" + i;
				}
			`, n),
			code: `
				const o = {};
				for (let i = 0; i < N; i++) {
					o[keys[i]] = i;
				}
			`,
		},
		{
			name: "IntlListFormatLargeList",
			setup: fmt.Sprintf(`
				const items = new Array(%d).fill("a");
				const lf = new Intl.ListFormat("en");
			`, listN),
			code: `lf.format(items).length`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/Watchdog", func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			polls, maxGap := ekuma.MeasureVMPoll(&vm, 0, func() {
				_, err = script.Evaluate(ctx)
			})
			if err != nil {
				t.Errorf("Evaluate: %v", err)
			}
			if polls < 1 {
				t.Errorf("polls = %d, want >= 1", polls)
			}
			checkAllocGap(t, maxGap, maxAllocGapBudget)
		})

		t.Run(tc.name+"/Interrupt", func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			var evalErr error
			polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, evalErr = script.Evaluate(ctx)
			})
			if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d), want %v", evalErr, polls, ekuma.ErrPollBudgetExceeded)
			}
		})
	}
}

func TestMeasurePollIgnoresPreExistingMCacheAllocs(t *testing.T) {
	dirtyMCache := func() [][]byte {
		var keep [][]byte
		for sz := 1024; sz <= 32768; sz += 512 {
			keep = append(keep, make([]byte, sz))
		}
		return keep
	}

	t.Run("VM", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "warmup.js", "1"); err != nil {
			t.Fatalf("warmup: %v", err)
		}
		keep := dirtyMCache()
		_, gap := ekuma.MeasureVMPoll(&vm, 0, func() {
			runtime.GC()
		})
		runtime.KeepAlive(keep)
		checkAllocGap(t, gap, 256<<10)
	})

	t.Run("Parse", func(t *testing.T) {
		keep := dirtyMCache()
		_, gap := ekuma.MeasureParsePoll(0, func(context.Context) {
			runtime.GC()
		})
		runtime.KeepAlive(keep)
		checkAllocGap(t, gap, 256<<10)
	})
}

func TestTypedArrayComparatorSortPollBudget(t *testing.T) {
	ctx := t.Context()

	u8N := 2 << 20
	i32N := 512 << 10
	if testing.Short() || limits.SmallAddressSpace {
		u8N = 256 << 10
		i32N = 128 << 10
	}
	const maxAllocGapBudget = 8 << 20

	cases := []struct {
		name  string
		setup string
		code  string
	}{
		{
			name:  "Uint8ArraySort",
			setup: fmt.Sprintf(`const a = new Uint8Array(%d); const cmp = (x, y) => x - y;`, u8N),
			code:  `a.sort(cmp).length`,
		},
		{
			name:  "Uint8ArrayToSorted",
			setup: fmt.Sprintf(`const a = new Uint8Array(%d); const cmp = (x, y) => x - y;`, u8N),
			code:  `a.toSorted(cmp).length`,
		},
		{
			name:  "Int32ArraySort",
			setup: fmt.Sprintf(`const a = new Int32Array(%d); const cmp = (x, y) => x - y;`, i32N),
			code:  `a.sort(cmp).length`,
		},
		{
			name:  "Int32ArrayToSorted",
			setup: fmt.Sprintf(`const a = new Int32Array(%d); const cmp = (x, y) => x - y;`, i32N),
			code:  `a.toSorted(cmp).length`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/Watchdog", func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			polls, maxGap := ekuma.MeasureVMPoll(&vm, 0, func() {
				_, err = script.Evaluate(ctx)
			})
			if err != nil {
				t.Errorf("Evaluate: %v", err)
			}
			if polls < 1 {
				t.Errorf("polls = %d, want >= 1", polls)
			}
			checkAllocGap(t, maxGap, maxAllocGapBudget)
		})

		t.Run(tc.name+"/Interrupt", func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			var evalErr error
			polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, evalErr = script.Evaluate(ctx)
			})
			if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d), want %v", evalErr, polls, ekuma.ErrPollBudgetExceeded)
			}
		})
	}
}

func TestCollectionEncodingReviverAndValueOfPollBudget(t *testing.T) {
	ctx := t.Context()

	collN := 100000
	listN := 100000
	uriN := 2 << 20
	uriDecodeN := 8 << 20
	regExpSourceN := 4 << 20
	regExpEscapeSpaceN := 2 << 20
	regExpEscapeSurrogateN := 1 << 20
	binN := 3 << 20
	jsonN := 40000
	valN := 120000
	if testing.Short() || limits.SmallAddressSpace {
		collN = 40000
		listN = 40000
		uriN = 512 << 10
		uriDecodeN = 512 << 10
		regExpSourceN = 512 << 10
		regExpEscapeSpaceN = 256 << 10
		regExpEscapeSurrogateN = 128 << 10
		binN = 512 << 10
		jsonN = 15000
		valN = 70000
	}
	const maxAllocGapBudget = 12 << 20

	cases := []struct {
		name  string
		setup string
		code  string
	}{
		{
			name: "MapObjectKeys",
			setup: fmt.Sprintf(`
				const keys = new Array(%d);
				for (let i = 0; i < keys.length; i++) keys[i] = {};
			`, collN),
			code: `
				const m = new Map();
				for (let i = 0; i < keys.length; i++) m.set(keys[i], i);
				m.size;
			`,
		},
		{
			name: "SetObjectKeys",
			setup: fmt.Sprintf(`
				const keys = new Array(%d);
				for (let i = 0; i < keys.length; i++) keys[i] = {};
			`, collN),
			code: `
				const s = new Set();
				for (let i = 0; i < keys.length; i++) s.add(keys[i]);
				s.size;
			`,
		},
		{
			name: "MapSymbolKeys",
			setup: fmt.Sprintf(`
				const keys = new Array(%d);
				for (let i = 0; i < keys.length; i++) keys[i] = Symbol();
			`, collN),
			code: `
				const m = new Map();
				for (let i = 0; i < keys.length; i++) m.set(keys[i], i);
				m.size;
			`,
		},
		{
			name: "SetSymbolKeys",
			setup: fmt.Sprintf(`
				const keys = new Array(%d);
				for (let i = 0; i < keys.length; i++) keys[i] = Symbol();
			`, collN),
			code: `
				const s = new Set();
				for (let i = 0; i < keys.length; i++) s.add(keys[i]);
				s.size;
			`,
		},
		{
			name: "MapMediumStringKeys",
			setup: fmt.Sprintf(`
				const keys = new Array(%d);
				for (let i = 0; i < keys.length; i++) keys[i] = "medium_key_prefix_" + String(i).padStart(10, "0");
			`, collN),
			code: `
				const m = new Map();
				for (let i = 0; i < keys.length; i++) m.set(keys[i], i);
				m.size;
			`,
		},
		{
			name: "SetMediumStringKeys",
			setup: fmt.Sprintf(`
				const keys = new Array(%d);
				for (let i = 0; i < keys.length; i++) keys[i] = "medium_key_prefix_" + String(i).padStart(10, "0");
			`, collN),
			code: `
				const s = new Set();
				for (let i = 0; i < keys.length; i++) s.add(keys[i]);
				s.size;
			`,
		},
		{
			name: "IntlListFormatFormatToParts",
			setup: fmt.Sprintf(`
				const items = new Array(%d).fill("a");
				const lf = new Intl.ListFormat("en");
			`, listN),
			code: `lf.formatToParts(items).length`,
		},
		{
			name:  "EncodeURI",
			setup: fmt.Sprintf(`const s = " ".repeat(%d);`, uriN),
			code:  `encodeURI(s).length`,
		},
		{
			name:  "DecodeURIComponent",
			setup: fmt.Sprintf(`const s = "%%20" + "a".repeat(%d);`, uriDecodeN),
			code:  `decodeURIComponent(s).length`,
		},
		{
			name:  "Escape",
			setup: fmt.Sprintf(`const s = " ".repeat(%d);`, uriN),
			code:  `escape(s).length`,
		},
		{
			name:  "Unescape",
			setup: fmt.Sprintf(`const s = "%%20" + "a".repeat(%d);`, uriDecodeN),
			code:  `unescape(s).length`,
		},
		{
			name: "ArrayFlatDeepStack",
			setup: fmt.Sprintf(`
				let a = [1];
				for (let i = 0; i < %d; i++) {
					a = [a];
				}
			`, limits.MaxFlatDepth-1),
			code: strings.Repeat(fmt.Sprintf("a.flat(%d);\n", limits.MaxFlatDepth), 3) + fmt.Sprintf("a.flat(%d).length", limits.MaxFlatDepth),
		},
		{
			name:  "RegExpSourceLarge",
			setup: fmt.Sprintf(`const re = new RegExp("/".repeat(%d));`, regExpSourceN),
			code:  `re.source.length`,
		},
		{
			name:  "RegExpEscapeLargeSpace",
			setup: fmt.Sprintf(`const s = " ".repeat(%d);`, regExpEscapeSpaceN),
			code:  `RegExp.escape(s).length`,
		},
		{
			name:  "RegExpEscapeLargeSurrogate",
			setup: fmt.Sprintf(`const s = "\uD800".repeat(%d);`, regExpEscapeSurrogateN),
			code:  `RegExp.escape(s).length`,
		},
		{
			name:  "Uint8ArrayToBase64",
			setup: fmt.Sprintf(`const data = new Uint8Array(%d);`, binN),
			code:  `data.toBase64().length`,
		},
		{
			name:  "Uint8ArrayFromBase64",
			setup: fmt.Sprintf(`const s = "AAAA".repeat(%d);`, binN/4),
			code:  `Uint8Array.fromBase64(s).length`,
		},
		{
			name:  "Uint8ArrayToHex",
			setup: fmt.Sprintf(`const data = new Uint8Array(%d);`, binN),
			code:  `data.toHex().length`,
		},
		{
			name:  "Uint8ArrayFromHex",
			setup: fmt.Sprintf(`const s = "00".repeat(%d);`, binN),
			code:  `Uint8Array.fromHex(s).length`,
		},
		{
			name:  "JSONParseReviverArray",
			setup: fmt.Sprintf(`const text = "[" + "1,".repeat(%d) + "1]";`, jsonN),
			code:  `JSON.parse(text, (k, v) => v).length`,
		},
		{
			name: "JSONParseReviverObject",
			setup: fmt.Sprintf(`
				const parts = new Array(%d);
				for (let i = 0; i < parts.length; i++) parts[i] = '"k' + i + '":' + i;
				const text = "{" + parts.join(",") + "}";
			`, jsonN),
			code: `Object.keys(JSON.parse(text, (k, v) => v)).length`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/Watchdog", func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			polls, maxGap := ekuma.MeasureVMPoll(&vm, 0, func() {
				_, err = script.Evaluate(ctx)
			})
			if err != nil {
				t.Errorf("Evaluate: %v", err)
			}
			if polls < 1 {
				t.Errorf("polls = %d, want >= 1", polls)
			}
			checkAllocGap(t, maxGap, maxAllocGapBudget)
		})

		t.Run(tc.name+"/Interrupt", func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			var evalErr error
			polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, evalErr = script.Evaluate(ctx)
			})
			if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d), want %v", evalErr, polls, ekuma.ErrPollBudgetExceeded)
			}
		})
	}

	wideSlice := make([]any, valN)
	for i := range wideSlice {
		wideSlice[i] = i
	}
	wideMap := make(map[string]any, valN)
	for i := range valN {
		wideMap["k"+strconv.Itoa(i)] = i
	}

	for _, tc := range []struct {
		name string
		val  any
	}{
		{
			name: "ValueOfSlice",
			val:  wideSlice,
		},
		{
			name: "ValueOfMap",
			val:  wideMap,
		},
	} {
		t.Run(tc.name+"/Watchdog", func(t *testing.T) {
			var vm ekuma.VM
			var err error
			polls, maxGap := ekuma.MeasureVMPoll(&vm, 0, func() {
				err = vm.Global().Set(ctx, "v", tc.val)
			})
			if err != nil {
				t.Errorf("Set: %v", err)
			}
			if polls < 1 {
				t.Errorf("polls = %d, want >= 1", polls)
			}
			checkAllocGap(t, maxGap, maxAllocGapBudget)
		})

		t.Run(tc.name+"/Interrupt", func(t *testing.T) {
			var vm ekuma.VM
			var err error
			polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
				err = vm.Global().Set(ctx, "v", tc.val)
			})
			if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d), want %v", err, polls, ekuma.ErrPollBudgetExceeded)
			}
		})
	}
}

func TestParsePollAllocCharger(t *testing.T) {
	// Target-independent input: 64 escaped strings of 4 KiB each (~256 KiB total) so every
	// individual string allocation is below poll.Interval (64 KiB) while cumulative charges
	// exceed several poll intervals on all targets including 386 and wasm.
	chunk := `"\n` + strings.Repeat("a", 4096) + `"`
	src := "const a = [" + strings.Repeat(chunk+",", 64) + "];"

	t.Run("ParseUnboundScript", func(t *testing.T) {
		var err error
		polls, maxGap := ekuma.MeasureParsePoll(0, func(pctx context.Context) {
			_, err = ekuma.ParseUnboundScript(pctx, "subchunk.js", src)
		})
		if err != nil {
			t.Errorf("ParseUnboundScript: %v", err)
		}
		if polls < 2 {
			t.Errorf("polls = %d, want >= 2", polls)
		}
		checkAllocGap(t, maxGap, 8<<20)

		polls, _ = ekuma.MeasureParsePoll(1, func(pctx context.Context) {
			_, err = ekuma.ParseUnboundScript(pctx, "subchunk.js", src)
		})
		if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("error = %v (polls=%d), want %v", err, polls, ekuma.ErrPollBudgetExceeded)
		}
	})

	t.Run("NestedParseScriptInRunningVM", func(t *testing.T) {
		var vm ekuma.VM
		ctx := t.Context()
		var innerErr error
		var innerPolls uint64
		fn := vm.ValueOf(ekuma.Func(func(callCtx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			innerPolls, _ = ekuma.MeasureParsePoll(0, func(pctx context.Context) {
				_, innerErr = vm.ParseScript(pctx, "nested.js", src)
			})
			return nil, innerErr
		}))
		if err := vm.Global().Set(ctx, "doParse", fn); err != nil {
			t.Fatalf("Set: %v", err)
		}
		script, err := vm.ParseScript(ctx, "driver.js", "doParse()")
		if err != nil {
			t.Fatalf("ParseScript: %v", err)
		}
		if _, err := script.Evaluate(ctx); err != nil {
			t.Errorf("Evaluate: %v", err)
		}
		if innerPolls < 2 {
			t.Errorf("nested parse polls = %d, want >= 2", innerPolls)
		}
	})
}

func TestPollWatchdogAwaitJobsNoBusySpin(t *testing.T) {
	var vm ekuma.VM
	ctx := t.Context()

	var clockCalls int64
	ekuma.SetUnobservedClock(&vm, func() time.Time {
		clockCalls++
		return time.Now()
	})

	script, err := vm.ParseScript(ctx, "wait.js", `
		const sab = new SharedArrayBuffer(4);
		const ia = new Int32Array(sab);
		const r = Atomics.waitAsync(ia, 0, 0, 20);
		if (!r.async) throw new Error("expected async wait");
		globalThis.done = false;
		r.value.then(v => { globalThis.done = (v === "timed-out"); });
	`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	if _, err := script.Evaluate(ctx); err != nil {
		t.Fatalf("Evaluate: %v", err)
	}

	clockCalls = 0
	var awaitErr error
	polls, _ := ekuma.MeasureVMPoll(&vm, 1000, func() {
		_, awaitErr = vm.AwaitJobs(ctx)
	})
	if awaitErr != nil {
		t.Fatalf("AwaitJobs with poll watchdog limit: %v (polls=%d)", awaitErr, polls)
	}
	if clockCalls > 100 {
		t.Errorf("clockCalls during 20ms AwaitJobs under poll watchdog = %d, want <= 100 (busy-spin regression)", clockCalls)
	}
	done, err := vm.Global().Get(ctx, "done")
	if err != nil {
		t.Fatalf("Get(done): %v", err)
	}
	if !done.Bool() {
		t.Error("waitAsync promise did not resolve to timed-out")
	}
}

func TestShapeDynamicAllocAndResidualPollAccounting(t *testing.T) {
	ctx := t.Context()
	const maxAllocGapBudget = 12 << 20

	ptrLimit := poll.AllocLimit[uintptr]() + 1
	valLimit := poll.AllocLimit[value.Value]() + 1

	cases := []struct {
		name  string
		setup string
		code  string
	}{
		{
			name: "ShapeWithSetPrototypeOf",
			setup: `
				const protos = [];
				for (let i = 0; i < 64; i++) protos.push({});
			`,
			code: `
				for (let i = 0; i < 200; i++) {
					const o = {a: 1, b: 2, c: 3, d: 4, e: 5, f: 6, g: 7, h: 8};
					for (let j = 0; j < protos.length; j++) {
						Object.setPrototypeOf(o, protos[j]);
					}
				}
			`,
		},
		{
			name: "ObjectRenewShapeDefineProperty",
			code: `
				for (let i = 0; i < 400; i++) {
					const o = {a: 1, b: 2, c: 3, d: 4, e: 5, f: 6, g: 7, h: 8};
					Object.defineProperty(o, "a", {writable: false});
				}
			`,
		},
		{
			name: "RegExpAllocCustomNewTarget",
			code: `
				for (let i = 0; i < 1500; i++) {
					function Sub() {}
					Sub.prototype = Object.create(RegExp.prototype);
					Reflect.construct(RegExp, ["a"], Sub);
				}
			`,
		},
		{
			name: "UnbindBoundChainNoArgs",
			setup: `
				let f = function() { return 1; };
				for (let i = 0; i < 100; i++) f = f.bind(null);
				function run() {
					"use strict";
					return f();
				}
			`,
			code: `
				let s = 0;
				for (let i = 0; i < 1000; i++) s += run();
				s
			`,
		},
		{
			name: "MathSumPreciseBigFloatAdd",
			setup: `
				const arr = new Array(1000);
				for (let i = 0; i < arr.length; i++) {
					arr[i] = (i & 1) === 0 ? 1e308 : 1e-308;
				}
			`,
			code: `Math.sumPrecise(arr)`,
		},
		{
			name: "IterateThrowResidualAccounting",
			setup: `
				const bad = new Array(201);
				for (let i = 0; i < 200; i++) bad[i] = 1;
				bad[200] = "not-a-number";
			`,
			code: `
				for (let i = 0; i < 400; i++) {
					try { Math.sumPrecise(bad); } catch {}
				}
			`,
		},
		{
			name: "StringRawResidualAccounting",
			setup: `
				const tpl = {raw: new Array(100).fill("a")};
			`,
			code: `
				let s = "";
				for (let i = 0; i < 800; i++) s = String.raw(tpl);
				s.length
			`,
		},
		{
			name: "DecoratorAddInitializer",
			code: fmt.Sprintf(`
				function dec(v, ctx) {
					const noop = () => {};
					for (let i = 0; i < %d; i++) ctx.addInitializer(noop);
				}
				class C {
					@dec m() {}
				}
				new C();
			`, ptrLimit),
		},
		{
			name: "WeakRefKeptObjects",
			code: fmt.Sprintf(`
				let last;
				for (let i = 0; i < %d; i++) {
					last = new WeakRef({});
				}
				last.deref() !== undefined
			`, ptrLimit),
		},
		{
			name: "FinalizationRegistryCreation",
			code: `
				const cb = () => {};
				let last;
				for (let i = 0; i < 2000; i++) {
					last = new FinalizationRegistry(cb);
				}
				last !== undefined
			`,
		},
		{
			name: "DynamicImportAttributes",
			setup: fmt.Sprintf(`
				const attrs = {};
				for (let i = 0; i < %d; i++) attrs["k" + i] = "v";
			`, valLimit),
			code: `
				import("m", {with: attrs}).catch(() => {});
			`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/Watchdog", func(t *testing.T) {
			var vm ekuma.VM
			if tc.setup != "" {
				if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
					t.Fatalf("setup failed: %v", err)
				}
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			polls, maxGap := ekuma.MeasureVMPoll(&vm, 0, func() {
				_, err = script.Evaluate(ctx)
			})
			if err != nil {
				t.Errorf("Evaluate: %v", err)
			}
			if polls < 1 {
				t.Errorf("polls = %d, want >= 1", polls)
			}
			checkAllocGap(t, maxGap, maxAllocGapBudget)
		})

		t.Run(tc.name+"/Interrupt", func(t *testing.T) {
			var vm ekuma.VM
			if tc.setup != "" {
				if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
					t.Fatalf("setup failed: %v", err)
				}
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			var evalErr error
			polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, evalErr = script.Evaluate(ctx)
			})
			if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d), want %v", evalErr, polls, ekuma.ErrPollBudgetExceeded)
			}
		})
	}

	t.Run("AsyncTransitiveDependencies", func(t *testing.T) {
		const branchSize = 64
		const numBranches = 4
		buildVM := func(t *testing.T) (*ekuma.VM, *ekuma.Module) {
			t.Helper()
			var vm ekuma.VM
			sources := map[string]string{}
			var rootImports strings.Builder
			for b := range numBranches {
				var branchImports strings.Builder
				for i := range branchSize {
					leaf := fmt.Sprintf("leaf_%d_%d", b, i)
					sources[leaf] = "export const v = await 1;"
					fmt.Fprintf(&branchImports, "import {v as v%d} from %q;\n", i, leaf)
				}
				branch := fmt.Sprintf("branch_%d", b)
				sources[branch] = branchImports.String() + "export const ok = 1;"
				fmt.Fprintf(&rootImports, "import {ok as ok%d} from %q;\n", b, branch)
			}
			sources["root"] = rootImports.String() + "export const x = 1;"
			vm.SetModuleLoader(func(loadCtx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
				src, ok := sources[req.Specifier]
				if !ok {
					return nil, fmt.Errorf("unknown module %q", req.Specifier)
				}
				return vm.ParseModule(loadCtx, req.Specifier+".mjs", src)
			})
			entry, err := vm.ParseModule(ctx, "entry.mjs", `import defer * as r from "root"; export const v = r.x;`)
			if err != nil {
				t.Fatalf("ParseModule: %v", err)
			}
			return &vm, entry
		}

		t.Run("Watchdog", func(t *testing.T) {
			vm, entry := buildVM(t)
			var err error
			polls, maxGap := ekuma.MeasureVMPoll(vm, 0, func() {
				_, err = entry.Evaluate(ctx)
			})
			if err != nil {
				t.Errorf("Evaluate: %v", err)
			}
			if polls < 1 {
				t.Errorf("polls = %d, want >= 1", polls)
			}
			checkAllocGap(t, maxGap, maxAllocGapBudget)
		})

		t.Run("Interrupt", func(t *testing.T) {
			vm, entry := buildVM(t)
			var evalErr error
			polls, _ := ekuma.MeasureVMPoll(vm, 1, func() {
				_, evalErr = entry.Evaluate(ctx)
			})
			if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d), want %v", evalErr, polls, ekuma.ErrPollBudgetExceeded)
			}
		})
	})
}

func TestAllocationPollingDebt(t *testing.T) {
	ctx := t.Context()
	const maxAllocGapBudget = 12 << 20

	// Derive all element/entry counts dynamically from poll.AllocLimit so every case
	// crosses poll.Interval on both 64-bit (amd64/arm64/wasm) and 32-bit (386) targets.
	setBlockEntries := (poll.AllocLimit[[128]struct {
		key   value.Value
		value value.Value
	}]() + 2) * 128
	decoratorDefLimit := poll.AllocLimit[struct {
		decorator value.Value
		receiver  value.Value
	}]() + 1
	sparseIdxLimit := poll.AllocLimit[uint32]() + 1
	regexpStrEntryLimit := poll.AllocLimit[struct {
		k string
		v []rune
	}]() + 1
	groupByEntryLimit := poll.AllocLimit[struct {
		key   value.PropKey
		value uintptr
	}]() + 1
	zipPropKeyLimit := poll.AllocLimit[value.PropKey]() + 1
	regexpMatchedLimit := poll.AllocLimit[struct {
		key   string
		value bool
	}]() + 1

	var decPrefix strings.Builder
	for range decoratorDefLimit {
		decPrefix.WriteString("@dec ")
	}
	var qParts strings.Builder
	for i := range regexpStrEntryLimit {
		if i > 0 {
			qParts.WriteByte('|')
		}
		fmt.Fprintf(&qParts, "s%d", i)
	}
	qStr := qParts.String()

	var dupGroups strings.Builder
	dupGroups.WriteString("(?:(?<dup>a)|(?<dup>b))")
	for i := range regexpMatchedLimit {
		fmt.Fprintf(&dupGroups, "(?<g%d>)", i)
	}

	cases := []struct {
		name  string
		setup string
		code  string
	}{
		{
			name: "SetBlockGrowth",
			setup: fmt.Sprintf(`
				const arr = new Array(%d);
				for (let i = 0; i < arr.length; i++) arr[i] = i;
			`, setBlockEntries),
			code: `new Set(arr).size`,
		},
		{
			name: "ClassElementDecorators",
			code: fmt.Sprintf(`
				function dec(v) { return v; }
				class C {
					%s x = 1;
				}
				new C().x
			`, decPrefix.String()),
		},
		{
			name: "SparseArrayLengthTruncate",
			setup: fmt.Sprintf(`
				const arr = [];
				arr[1 << 20] = 1;
				for (let i = 0; i < %d; i++) arr[i * 32] = i;
			`, sparseIdxLimit),
			code: `arr.length = 0`,
		},
		{
			name: "RegExpVFlagSubtract",
			code: fmt.Sprintf(`new RegExp("[\\q{%s}--[\\q{xx}]]", "v").test("s0")`, qStr),
		},
		{
			name: "RegExpVFlagIntersect",
			code: fmt.Sprintf(`new RegExp("[\\q{%s}&&\\q{%s}]", "v").test("s0")`, qStr, qStr),
		},
		{
			name: "ObjectGroupBy",
			setup: fmt.Sprintf(`
				const items = new Array(%d);
				for (let i = 0; i < items.length; i++) items[i] = "k" + i;
			`, groupByEntryLimit),
			code: `Object.groupBy(items, x => x)`,
		},
		{
			name: "IteratorZipKeyed",
			setup: fmt.Sprintf(`
				const obj = {};
				for (let i = 0; i < %d; i++) obj["k" + i] = [];
			`, zipPropKeyLimit),
			code: `Iterator.zipKeyed(obj).next().done`,
		},
		{
			name: "RegExpDuplicateNamedGroups",
			setup: fmt.Sprintf(`
				const re = new RegExp(%q);
			`, dupGroups.String()),
			code: `re.exec("a").groups.dup`,
		},
		{
			name: "SparseIndexCacheEnsure",
			setup: fmt.Sprintf(`
				const arr = [];
				arr[1 << 20] = 1;
				for (let i = 0; i < %d; i++) arr[i * 17] = i;
			`, max(1024, poll.AllocLimit[[64]uint32]()*32)),
			code: `arr.indexOf(-1)`,
		},
		{
			name: "LargeIndexCacheEnsure",
			setup: fmt.Sprintf(`
				const base = 4294967296;
				const obj = { length: base + %d * 17 + 10 };
				for (let i = 0; i < %d; i++) obj[base + i * 17] = i;
			`, max(1024, poll.AllocLimit[[64]int64]()*32), max(1024, poll.AllocLimit[[64]int64]()*32)),
			code: `Array.prototype.indexOf.call(obj, -1)`,
		},
		{
			name: "PackedIntArrayJoinGrowth",
			setup: fmt.Sprintf(`
				const arr = new Array(%d);
				for (let i = 0; i < arr.length; i++) arr[i] = 1000000 + i;
			`, poll.Interval/4),
			code: `arr.join(",").length`,
		},
		{
			name: "ErrorStackGrowth",
			setup: fmt.Sprintf(`
				const msg = "e".repeat(%d);
			`, poll.Interval*2+17),
			code: `new Error(msg).stack.length`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/Watchdog", func(t *testing.T) {
			var vm ekuma.VM
			if tc.setup != "" {
				if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
					t.Fatalf("setup failed: %v", err)
				}
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			polls, maxGap := ekuma.MeasureVMPoll(&vm, 0, func() {
				_, err = script.Evaluate(ctx)
			})
			if err != nil {
				t.Errorf("Evaluate: %v", err)
			}
			if polls < 1 {
				t.Errorf("polls = %d, want >= 1", polls)
			}
			checkAllocGap(t, maxGap, maxAllocGapBudget)
		})

		t.Run(tc.name+"/Interrupt", func(t *testing.T) {
			var vm ekuma.VM
			if tc.setup != "" {
				if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
					t.Fatalf("setup failed: %v", err)
				}
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			var evalErr error
			polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, evalErr = script.Evaluate(ctx)
			})
			if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d), want %v", evalErr, polls, ekuma.ErrPollBudgetExceeded)
			}
		})
	}

	t.Run("ModuleEvaluationList", func(t *testing.T) {
		numImports := max(256, poll.AllocLimit[struct {
			key   uintptr
			value bool
		}]()/8)
		buildVM := func(t *testing.T) (*ekuma.VM, *ekuma.Module) {
			t.Helper()
			var vm ekuma.VM
			sources := make(map[string]string, numImports)
			var entrySrc strings.Builder
			for i := range numImports {
				name := fmt.Sprintf("dep_%d", i)
				sources[name] = "export const v = 1;"
				fmt.Fprintf(&entrySrc, "import {v as v%d} from %q;\n", i, name)
			}
			entrySrc.WriteString("export const ok = v0;\n")
			vm.SetModuleLoader(func(loadCtx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
				src, ok := sources[req.Specifier]
				if !ok {
					return nil, fmt.Errorf("unknown module %q", req.Specifier)
				}
				return vm.ParseModule(loadCtx, req.Specifier+".mjs", src)
			})
			entry, err := vm.ParseModule(ctx, "entry.mjs", entrySrc.String())
			if err != nil {
				t.Fatalf("ParseModule: %v", err)
			}
			return &vm, entry
		}

		t.Run("Watchdog", func(t *testing.T) {
			vm, entry := buildVM(t)
			var err error
			polls, maxGap := ekuma.MeasureVMPoll(vm, 0, func() {
				_, err = entry.Evaluate(ctx)
			})
			if err != nil {
				t.Errorf("Evaluate: %v", err)
			}
			if polls < 1 {
				t.Errorf("polls = %d, want >= 1", polls)
			}
			checkAllocGap(t, maxGap, maxAllocGapBudget)
		})

		t.Run("Interrupt", func(t *testing.T) {
			vm, entry := buildVM(t)
			var evalErr error
			polls, _ := ekuma.MeasureVMPoll(vm, 1, func() {
				_, evalErr = entry.Evaluate(ctx)
			})
			if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d), want %v", evalErr, polls, ekuma.ErrPollBudgetExceeded)
			}
		})
	})
}

func TestPollingCancellationGapsWatchdog(t *testing.T) {
	ctx := context.Background()
	const maxAllocGapBudget = 16 << 20

	t.Run("ParserShortComments", func(t *testing.T) {
		src := strings.Repeat("//\n", (4*poll.Interval)/3) + strings.Repeat("/**/", (4*poll.Interval)/4) + "1;"
		t.Run("Watchdog", func(t *testing.T) {
			var vm ekuma.VM
			var err error
			polls, maxGap := ekuma.MeasureVMPoll(&vm, 0, func() {
				_, err = vm.ParseScript(ctx, "comments.js", src)
			})
			if err != nil {
				t.Errorf("ParseScript: %v", err)
			}
			if polls < 4 {
				t.Errorf("polls = %d, want >= 4", polls)
			}
			checkAllocGap(t, maxGap, maxAllocGapBudget)
		})
		t.Run("Interrupt", func(t *testing.T) {
			var vm ekuma.VM
			var err error
			polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, err = vm.ParseScript(ctx, "comments.js", src)
			})
			if !errors.Is(err, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d), want %v", err, polls, ekuma.ErrPollBudgetExceeded)
			}
		})
	})

	cases := []struct {
		name  string
		setup string
		code  string
	}{
		{
			name: "StringToLowerCaseNonSurrogateED",
			setup: fmt.Sprintf(`var s = (%q + "\uD000").repeat(6);`,
				strings.Repeat("A", poll.Interval-4)),
			code: `s.toLowerCase();`,
		},
		{
			name: "StraightLineLargeStringEqualMismatch",
			setup: fmt.Sprintf(`
				var tail = "a".repeat(%d);
				var a = "x" + tail;
				var b = "y" + tail;
			`, poll.Interval+16),
			code: `var eq = (a === b) || (a === b) || (a === b) || (a === b);`,
		},
		{
			name: "JSONParseNearChunkStrings",
			setup: fmt.Sprintf(`
				var item = '"' + "a".repeat(%d) + '"';
				var txt = "[" + item + "," + item + "," + item + "," + item + "]";
			`, poll.Interval-2),
			code: `JSON.parse(txt);`,
		},
		{
			name: "JSONRawJSONMultiRunNumber",
			setup: fmt.Sprintf(`
				var z = "0".repeat(%d);
				var num = "1" + z + ".1" + z + "e1" + z;
			`, poll.Interval-16),
			code: `JSON.rawJSON(num);`,
		},
		{
			name: "StringConcatJoinedPairLargeTail",
			setup: fmt.Sprintf(`
				var tail = "\uDE00" + "a".repeat(%d);
				var s = "p".repeat(32);
				s = s + "a";
				s = s + "b";
				s = s + "c";
				s = s + "\uD83D";
			`, 3*poll.Interval),
			code: `s = s + tail;`,
		},
		{
			name: "TypedArrayCountingSort16",
			setup: `
				var ta = new Uint16Array(4096);
				for (var i = 0; i < ta.length; i++) ta[i] = ta.length - i;
			`,
			code: `ta.sort();`,
		},
		{
			name:  "StringFromCharCodeASCII",
			setup: fmt.Sprintf(`var args = new Array(%d).fill(65);`, poll.Interval+64),
			code:  `String.fromCharCode.apply(null, args);`,
		},
		{
			name:  "StringFromCharCodeNonASCII",
			setup: fmt.Sprintf(`var args = new Array(%d).fill(65); args[10] = 0x3042;`, poll.Interval+64),
			code:  `String.fromCharCode.apply(null, args);`,
		},
		{
			name:  "StringFromCodePoint",
			setup: fmt.Sprintf(`var args = new Array(%d).fill(0x1F600);`, poll.Interval+64),
			code:  `String.fromCodePoint.apply(null, args);`,
		},
		{
			name: "PromiseAllKeyed",
			setup: fmt.Sprintf(`
				var obj = {};
				for (var i = 0; i < %d; i++) obj["k" + i] = i;
			`, poll.AllocLimit[value.PropKey]()+1),
			code: `Promise.allKeyed(obj);`,
		},
		{
			name: "ArraySortNativeComparator",
			setup: `
				var a = new Array(20000);
				for (var i = 0; i < a.length; i++) a[i] = -(i + 1);
			`,
			code: `a.sort(Math.min);`,
		},
		{
			name: "ArrayToSortedNativeComparator",
			setup: `
				var a = new Array(20000);
				for (var i = 0; i < a.length; i++) a[i] = -(i + 1);
			`,
			code: `a.toSorted(Math.min);`,
		},
		{
			name: "TypedArraySortNativeComparator",
			setup: `
				var ta = new Int32Array(20000);
				for (var i = 0; i < ta.length; i++) ta[i] = -(i + 1);
			`,
			code: `ta.sort(Math.min);`,
		},
		{
			name: "TypedArrayToSortedNativeComparator",
			setup: `
				var ta = new Int32Array(20000);
				for (var i = 0; i < ta.length; i++) ta[i] = -(i + 1);
			`,
			code: `ta.toSorted(Math.min);`,
		},
		{
			name: "DecoratorFieldInitializersNative",
			setup: `
				function dec() { return Math.abs; }
				var src = "class C { " + "@dec ".repeat(1000) + "x = 1; } C;";
				var C = eval(src);
			`,
			code: `for (var i = 0; i < 70; i++) new C();`,
		},
		{
			name: "DecoratorFieldExtraInitializersNative",
			setup: fmt.Sprintf(`
				function dec(_, ctx) {
					for (var i = 0; i < %d; i++) ctx.addInitializer(Math.abs);
				}
				class C { @dec x = 1; }
			`, poll.Interval+64),
			code: `new C();`,
		},
		{
			name:  "ArraySliceShortPacing",
			setup: `var a = new Array(1024).fill(1);`,
			code:  `for (var i = 0; i < 64; i++) a.slice();`,
		},
		{
			name:  "ArraySliceLarge",
			setup: fmt.Sprintf(`var a = new Array(%d).fill(1);`, poll.Interval+1024),
			code:  `a.slice();`,
		},
		{
			name: "ProxyOwnKeysLarge",
			setup: fmt.Sprintf(`
				var keys = new Array(%d);
				for (var i = 0; i < keys.length; i++) keys[i] = "k" + i;
				var p = new Proxy({}, { ownKeys() { return keys; } });
			`, func() int {
				if testing.Short() || limits.SmallAddressSpace {
					return 1 << 17
				}
				return 1 << 19
			}()),
			code: `Reflect.ownKeys(p).length;`,
		},
		{
			name: "ArrayJoinUncachedASCII",
			setup: `
				var arr = new Array(8);
				for (var i = 0; i < arr.length; i++) {
					var b = "x".repeat(32000) + i;
					arr[i] = JSON.parse('"' + b + '"');
				}
			`,
			code: `arr.join(",");`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/Watchdog", func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			polls, maxGap := ekuma.MeasureVMPoll(&vm, 0, func() {
				_, err = script.Evaluate(ctx)
			})
			if err != nil {
				t.Errorf("Evaluate: %v", err)
			}
			if polls < 1 {
				t.Errorf("polls = %d, want >= 1", polls)
			}
			checkAllocGap(t, maxGap, maxAllocGapBudget)
		})

		t.Run(tc.name+"/Interrupt", func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.code)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			var evalErr error
			polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, evalErr = script.Evaluate(ctx)
			})
			if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d), want %v", evalErr, polls, ekuma.ErrPollBudgetExceeded)
			}
		})
	}
}
