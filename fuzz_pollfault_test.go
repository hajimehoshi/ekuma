// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma"
)

func FuzzPollFaultInjection(f *testing.F) {
	seeds := [][]byte{
		{0, 1, 2, 3, 4, 5},
		{1, 5, 2, 6, 3, 7},
		{2, 0, 4, 1, 6, 2},
		{3, 3, 3, 3, 3, 3},
		{4, 7, 1, 8, 2, 9},
		{5, 2, 7, 4, 1, 6},
		{6, 8, 0, 5, 3, 1},
		{7, 4, 2, 0, 6, 8},
	}
	for _, s := range seeds {
		f.Add(s)
	}

	const maxAllocGapBudget = 12 << 20

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 {
			return
		}
		if len(data) > 32 {
			data = data[:32]
		}

		ctx := context.Background()
		src := buildPollFaultScript(data)

		// Baseline run to measure total poll count N and allocation gap.
		var baseVM ekuma.VM
		baseScript, err := baseVM.ParseScript(ctx, "pollfault.js", src)
		if err != nil {
			t.Fatalf("ParseScript failed: %v\nsource:\n%s", err, src)
		}
		var baseErr error
		totalPolls, baseGap := ekuma.MeasureVMPoll(&baseVM, 0, func() {
			_, baseErr = baseScript.Evaluate(ctx)
		})
		if baseErr != nil {
			if _, ok := errors.AsType[*ekuma.ScriptError](baseErr); !ok {
				t.Fatalf("unexpected baseline error %T: %v\nsource:\n%s", baseErr, baseErr, src)
			}
		}
		if !raceEnabled && !validateEnabled && baseGap > maxAllocGapBudget {
			t.Errorf("baseline maxAllocGap = %d MiB (%d), want <= %d MiB", baseGap>>20, baseGap, maxAllocGapBudget>>20)
		}
		if totalPolls == 0 {
			return
		}

		// Deterministically interrupt at k in {1, 2, N/4, N/2, N-1, N}.
		candidates := []uint64{
			1,
			2,
			totalPolls / 4,
			totalPolls / 2,
			totalPolls - 1,
			totalPolls,
		}
		var targets []uint64
		for _, k := range candidates {
			if k < 1 || k > totalPolls {
				continue
			}
			if !slices.Contains(targets, k) {
				targets = append(targets, k)
			}
		}

		for _, k := range targets {
			var vm ekuma.VM
			script, err := vm.ParseScript(ctx, "pollfault.js", src)
			if err != nil {
				t.Fatalf("ParseScript(k=%d): %v", k, err)
			}
			var evalErr error
			polls, gap := ekuma.MeasureVMPoll(&vm, k, func() {
				_, evalErr = script.Evaluate(ctx)
			})
			// GC timing can vary poll counts across runs (for example, relinking a
			// collected dynamic code cache entry), so a run near the baseline count
			// may finish before reaching k.
			if polls >= k {
				if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
					t.Errorf("interrupt at k=%d/%d (polls=%d): err = %v, want ErrPollBudgetExceeded (JS try/catch must not swallow interrupts)\nsource:\n%s",
						k, totalPolls, polls, evalErr, src)
				}
				checkUnusable(t, func() {
					_ = vm.Global()
				})
			} else if evalErr != nil {
				if _, ok := errors.AsType[*ekuma.ScriptError](evalErr); !ok {
					t.Errorf("k=%d/%d completed before budget (polls=%d): unexpected error %T: %v\nsource:\n%s",
						k, totalPolls, polls, evalErr, evalErr, src)
				}
			}
			if !raceEnabled && !validateEnabled && gap > maxAllocGapBudget {
				t.Errorf("interrupt at k=%d/%d: maxAllocGap = %d MiB (%d), want <= %d MiB",
					k, totalPolls, gap>>20, gap, maxAllocGapBudget>>20)
			}
		}
	})
}

func buildPollFaultScript(data []byte) string {
	var b strings.Builder
	b.WriteString("let __acc = 0;\n")
	b.WriteString("let __caught = 0;\n")
	b.WriteString("try {\n")

	steps := min(len(data), 6)
	for i := range steps {
		op := data[i] % 9
		arg := int(data[(i+1)%len(data)])
		b.WriteString("  try {\n")
		switch op {
		case 0:
			// Tight loop with arithmetic.
			iters := 600 + (arg%8)*200
			fmt.Fprintf(&b, "    for (let i = 0; i < %d; i++) { __acc = (__acc + i) | 0; }\n", iters)
		case 1:
			// Array construction, map, filter, sort, join.
			n := 120 + (arg%5)*40
			fmt.Fprintf(&b, "    const a = []; for (let i = 0; i < %d; i++) a.push((i * 17) %% 97);\n", n)
			b.WriteString("    a.sort((x, y) => x - y);\n")
			b.WriteString("    __acc += a.map(x => x + 1).join(',').length;\n")
		case 2:
			// String repeat, split, replaceAll.
			rep := 200 + (arg%6)*100
			fmt.Fprintf(&b, "    const s = 'ab12-'.repeat(%d);\n", rep)
			b.WriteString("    __acc += s.split('-').length + s.replaceAll('ab', 'cd').length;\n")
		case 3:
			// RegExp global match and replace.
			rep := 150 + (arg%5)*80
			fmt.Fprintf(&b, "    const s = 'a1 b22 c333 '.repeat(%d);\n", rep)
			b.WriteString("    const m = s.match(/([a-z]+)(\\d+)/g);\n")
			b.WriteString("    __acc += (m ? m.length : 0) + s.replace(/(\\d+)/g, '[$1]').length;\n")
		case 4:
			// TypedArray copyWithin, sort, slice, join.
			n := 256 + (arg%4)*128
			fmt.Fprintf(&b, "    const ta = new Int32Array(%d);\n", n)
			b.WriteString("    for (let i = 0; i < ta.length; i++) ta[i] = (i * 31) ^ 0x55;\n")
			b.WriteString("    ta.copyWithin(8, 0, ta.length - 8);\n")
			b.WriteString("    ta.sort();\n")
			b.WriteString("    __acc += ta.slice(0, 64).join(':').length;\n")
		case 5:
			// JSON stringify and parse.
			n := 80 + (arg%4)*40
			fmt.Fprintf(&b, "    const arr = []; for (let i = 0; i < %d; i++) arr.push({ k: i, v: 'x' + i });\n", n)
			b.WriteString("    const j = JSON.stringify(arr);\n")
			b.WriteString("    __acc += JSON.parse(j).length;\n")
		case 6:
			// Dynamic eval and Function.
			iters := 10 + (arg % 15)
			fmt.Fprintf(&b, "    for (let i = 0; i < %d; i++) { __acc += eval('i + 1') + new Function('x', 'return x + 2')(i); }\n", iters)
		case 7:
			// Bounded recursive calls.
			depth := 6 + (arg % 5)
			fmt.Fprintf(&b, "    function rec(d) { return d <= 0 ? 1 : rec(d - 1) + rec(d - 1); }\n    __acc += rec(%d);\n", depth)
		case 8:
			// Promise microtask chain.
			n := 20 + (arg % 30)
			fmt.Fprintf(&b, "    let p = Promise.resolve(1); for (let i = 0; i < %d; i++) p = p.then(v => v + 1);\n", n)
			b.WriteString("    p.then(v => { __acc += v; });\n")
		}
		b.WriteString("  } catch (e) { __caught++; } finally { __acc++; }\n")
	}

	b.WriteString("} catch (e) { __caught++; } finally { __acc++; }\n")
	b.WriteString("__acc;\n")
	return b.String()
}
