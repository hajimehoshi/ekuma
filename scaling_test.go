// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"fmt"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma"
	"github.com/hajimehoshi/ekuma/internal/limits"
)

type scalingCase struct {
	name          string
	n             int
	shortN        int
	setup         func(n int) string
	build         func(n int) string
	measureParse  bool
	maxPollRatio  float64
	maxAllocRatio float64
}

func heapAllocsBytes() uint64 {
	var samples [1]metrics.Sample
	samples[0].Name = "/gc/heap/allocs:bytes"
	metrics.Read(samples[:])
	if samples[0].Value.Kind() == metrics.KindUint64 {
		return samples[0].Value.Uint64()
	}
	return 0
}

func measureScalingRun(t *testing.T, tc scalingCase, size int) (polls, allocBytes uint64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), linearTimeDeadline())
	defer cancel()

	src := tc.build(size)
	if tc.measureParse {
		var err error
		var allocBefore, allocAfter uint64
		polls, _ = ekuma.MeasureParsePoll(0, func(pctx context.Context) {
			parseCtx, parseCancel := context.WithTimeout(pctx, linearTimeDeadline())
			defer parseCancel()
			allocBefore = heapAllocsBytes()
			_, err = ekuma.ParseUnboundScript(parseCtx, tc.name+".js", src)
			allocAfter = heapAllocsBytes()
		})
		if err != nil {
			t.Fatalf("ParseUnboundScript(n=%d): %v", size, err)
		}
		if allocAfter > allocBefore {
			allocBytes = allocAfter - allocBefore
		}
		return polls, allocBytes
	}

	var vm ekuma.VM
	if tc.setup != nil {
		if _, err := runScript(ctx, &vm, tc.name+"-setup.js", tc.setup(size)); err != nil {
			t.Fatalf("setup(n=%d): %v", size, err)
		}
	}
	script, err := vm.ParseScript(ctx, tc.name+".js", src)
	if err != nil {
		t.Fatalf("ParseScript(n=%d): %v", size, err)
	}
	var evalErr error
	var allocBefore, allocAfter uint64
	polls, _ = ekuma.MeasureVMPoll(&vm, 0, func() {
		allocBefore = heapAllocsBytes()
		_, evalErr = script.Evaluate(ctx)
		allocAfter = heapAllocsBytes()
	})
	if evalErr != nil {
		t.Fatalf("Evaluate(n=%d): %v", size, evalErr)
	}
	if allocAfter > allocBefore {
		allocBytes = allocAfter - allocBefore
	}
	return polls, allocBytes
}

func assertLinearScaling(t *testing.T, tc scalingCase) {
	t.Helper()
	n := tc.n
	if (testing.Short() || runtime.GOARCH == "wasm" || limits.SmallAddressSpace) && tc.shortN > 0 {
		n = tc.shortN
	}

	pollsN, allocN := measureScalingRun(t, tc, n)
	polls4N, alloc4N := measureScalingRun(t, tc, 4*n)

	var pollRatio float64
	if pollsN > 0 {
		pollRatio = float64(polls4N) / float64(pollsN)
	}
	var allocRatio float64
	if allocN > 0 {
		allocRatio = float64(alloc4N) / float64(allocN)
	}
	t.Logf("n=%d -> 4n=%d: polls=%d -> %d (%.2fx), alloc=%d -> %d (%.2fx)",
		n, 4*n, pollsN, polls4N, pollRatio, allocN, alloc4N, allocRatio)

	if tc.maxPollRatio > 0 {
		const minBasePolls = 4
		if pollsN < minBasePolls {
			t.Errorf("polls(n=%d) = %d, want >= %d to avoid quantization noise", n, pollsN, minBasePolls)
		} else if pollRatio > tc.maxPollRatio {
			t.Errorf("poll scaling ratio polls(%d)/polls(%d) = %d/%d = %.2f, want <= %.2f",
				4*n, n, polls4N, pollsN, pollRatio, tc.maxPollRatio)
		}
	}
	if tc.maxAllocRatio > 0 && !raceEnabled && !validateEnabled {
		if allocN == 0 {
			t.Errorf("allocBytes(n=%d) = 0, want > 0", n)
		} else if allocRatio > tc.maxAllocRatio {
			t.Errorf("alloc scaling ratio alloc(%d)/alloc(%d) = %d/%d = %.2f, want <= %.2f",
				4*n, n, alloc4N, allocN, allocRatio, tc.maxAllocRatio)
		}
	}
}

func TestDeterministicScaling(t *testing.T) {
	cases := []scalingCase{
		{
			name:   "sparse_array_moves",
			n:      2000,
			shortN: 500,
			setup: func(n int) string {
				return fmt.Sprintf(`
					function makeSparse(n) {
						var a = [];
						for (var i = 0; i < n; i++) a[i * 1000] = i + 1;
						return a;
					}
					var a = makeSparse(%d);
					var b = makeSparse(%d);
					var c = makeSparse(%d);
					var d = makeSparse(%d);
				`, n, n, n, n)
			},
			build: func(n int) string {
				return fmt.Sprintf(`
					if (a.shift() !== 1 || a[999] !== 2) throw new Error("shift");
					if (b.unshift(0) !== %d || b[0] !== 0 || b[1] !== 1) throw new Error("unshift");
					if (c.splice(0, 1)[0] !== 1 || c[999] !== 2) throw new Error("splice");
					d.copyWithin(0, 1);
					if (0 in d || d[999] !== 2) throw new Error("copyWithin");
				`, (n-1)*1000+2)
			},
			maxPollRatio:  8.0,
			maxAllocRatio: 8.0,
		},
		{
			name:   "direct_eval_blocks",
			n:      1000,
			shortN: 600,
			build: func(n int) string {
				var sb strings.Builder
				sb.WriteString("let sum = 0;\n")
				for i := range n {
					sb.WriteString("let a")
					sb.WriteString(strconv.Itoa(i))
					sb.WriteString("=")
					sb.WriteString(strconv.Itoa(i))
					sb.WriteString(";")
				}
				for i := range n {
					s := strconv.Itoa(i)
					sb.WriteString("{let b=")
					sb.WriteString(s)
					sb.WriteString(";if(b===0)sum+=eval('a'+b+'+b');}")
				}
				return sb.String()
			},
			measureParse:  true,
			maxPollRatio:  6.5,
			maxAllocRatio: 6.5,
		},
		{
			name:   "direct_eval_functions",
			n:      1000,
			shortN: 600,
			build: func(n int) string {
				var sb strings.Builder
				for i := range n {
					s := strconv.Itoa(i)
					sb.WriteString("let a")
					sb.WriteString(s)
					sb.WriteString("=")
					sb.WriteString(s)
					sb.WriteString(";")
				}
				for i := range n {
					s := strconv.Itoa(i)
					sb.WriteString("function f")
					sb.WriteString(s)
					sb.WriteString("(){return eval('a")
					sb.WriteString(s)
					sb.WriteString("');}")
				}
				return sb.String()
			},
			measureParse:  true,
			maxPollRatio:  6.5,
			maxAllocRatio: 6.5,
		},
		{
			name:   "regexp_compile_unicode_property_iu",
			n:      500,
			shortN: 150,
			setup: func(n int) string {
				return fmt.Sprintf(`const pat = "\\p{Lu}\\p{Ll}[\\p{L}][^\\p{Lu}]".repeat(%d);`, n)
			},
			build: func(n int) string {
				return `const re = new RegExp(pat, "iu"); re.test("a");`
			},
			maxPollRatio:  6.5,
			maxAllocRatio: 6.5,
		},
		{
			name:   "regexp_compile_nested_alternations",
			n:      4,
			shortN: 2,
			setup: func(n int) string {
				body := `(?<=` + strings.Repeat(`(?:a|\p{RGI_Emoji})`, limits.MaxRegExpInsts/17000) +
					strings.Repeat(`(?:a|(\u00e9))`, 2360) + `)`
				pat := strings.Repeat(`(?:a|b*c|c1|d|e|f|g|h`, n) + body + strings.Repeat(`)`, n)
				return fmt.Sprintf("const pat = %q;", pat)
			},
			build: func(n int) string {
				return `const re = new RegExp(pat, "v"); re.test("a");`
			},
			maxPollRatio:  6.5,
			maxAllocRatio: 6.5,
		},
		{
			name:   "regexp_match_multi_first_byte",
			n:      40000,
			shortN: 30000,
			setup: func(n int) string {
				return fmt.Sprintf(`const text = "x".repeat(%d);`, n)
			},
			build: func(n int) string {
				return fmt.Sprintf(`
					const re = /[acex]/g;
					let count = 0;
					for (let r = 0; r < 2; r++) {
						re.lastIndex = 0;
						while (re.exec(text) !== null) count++;
					}
					if (count !== %d) throw new Error("count " + count);
				`, 2*n)
			},
			maxPollRatio:  6.5,
			maxAllocRatio: 6.5,
		},
		{
			name:   "dense_array_unshift_splice",
			n:      80000,
			shortN: 20000,
			setup: func(n int) string {
				return fmt.Sprintf(`
					const nums = [];
					const objs = [];
					for (let i = 0; i < %d; i++) {
						nums.push(i);
						objs.push({v: i});
					}
					for (let i = 0; i < 32; i++) {
						nums.pop();
						objs.pop();
					}
				`, n)
			},
			build: func(n int) string {
				return `
					for (let i = 0; i < 8; i++) {
						nums.unshift(-i);
						objs.unshift({v: -i});
						nums.splice(1, 0, i);
						objs.splice(1, 0, {v: i});
					}
					if (nums[0] !== -7 || objs[0].v !== -7) throw new Error("dense");
				`
			},
			maxPollRatio:  6.5,
			maxAllocRatio: 6.5,
		},
		{
			name:   "object_property_churn",
			n:      12000,
			shortN: 10000,
			build: func(n int) string {
				return fmt.Sprintf(`
					for (let r = 0; r < 4; r++) {
						const obj = {};
						for (let i = 0; i < %d; i++) {
							obj["k" + i] = i;
						}
						for (let i = 0; i < %d; i += 2) {
							delete obj["k" + i];
						}
						for (let i = 0; i < %d; i += 2) {
							obj["m" + i] = i;
						}
						if (Object.keys(obj).length !== %d) throw new Error("churn");
					}
				`, n, n, n, n)
			},
			maxPollRatio:  6.5,
			maxAllocRatio: 6.5,
		},
		{
			name:   "json_stringify_flat",
			n:      30000,
			shortN: 15000,
			setup: func(n int) string {
				return fmt.Sprintf(`
					const arr = [];
					const obj = {};
					for (let i = 0; i < %d; i++) {
						arr.push(i);
						obj["k" + i] = i;
					}
				`, n)
			},
			build: func(n int) string {
				return `
					const s1 = JSON.stringify(arr);
					const s2 = JSON.stringify(obj);
					if (s1.length === 0 || s2.length === 0) throw new Error("json");
				`
			},
			maxPollRatio:  6.5,
			maxAllocRatio: 6.5,
		},
		{
			name:   "bigint_decimal_format",
			n:      131072,
			shortN: 131072,
			setup: func(n int) string {
				return fmt.Sprintf(`const x = (1n << %dn) + 123456789n;`, n)
			},
			build: func(n int) string {
				return `
					const dec = x.toString(10);
					const sum = x + x;
					if (dec.length === 0 || sum <= x) throw new Error("bigint");
				`
			},
			// math/big's Karatsuba scratch scales as O(N^1.585) and uses sync.Pool,
			// so only the deterministic poll ratio is asserted here.
			maxPollRatio: 8.0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertLinearScaling(t, tc)
		})
	}
}
