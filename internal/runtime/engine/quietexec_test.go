// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"math/bits"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
)

func TestQuietBigIntAccumulation(t *testing.T) {
	if !engine.ValidateExec {
		t.Skip("requires instruction tracing")
	}
	cx := newTestContext(t)
	f, err := runScript(cx, "quiet-bigint.js", `
		function accumulate(initial) {
			let term = initial, sum = 1n << 64n;
			for (let i = 0; i < 8; i++) {
				sum += term * term;
				term += 1n;
			}
			return sum;
		}
		accumulate;
	`)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	engine.TraceQuietMultiplications(f, &count)
	if _, err := runScript(cx, "quiet-bigint-calls.js", `
		accumulate(1n << 27n);
		accumulate(1n << 123n);
	`); err != nil {
		t.Fatal(err)
	}
	want := 14
	if bits.UintSize == 64 {
		// On 64-bit targets, 1..2-word exclusive BigInt multiply-add stays in execFast after the
		// first iteration allocates the exclusive accumulator in execQuiet.
		want = 8
	}
	if got := count; got != want {
		t.Errorf("annotated multiplies in execQuiet: got %d, want %d", got, want)
	}
}

type tierTransitionCase struct {
	name     string
	setup    string
	call     string
	want     string
	wantFast bool
	maxFast  int
	maxQuiet int
	minFast  int
	minQuiet int
}

func tierTransitionCases() []tierTransitionCase {
	return []tierTransitionCase{
		{
			name: "for_of_plain_array_recovery",
			setup: `
				Array.prototype[Symbol.iterator];
				function target(a) {
					let sum = Math.sin(0);
					for (const v of a) {
						sum += v;
					}
					return sum;
				}
				target;
			`,
			call:     `String(target([1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16]))`,
			want:     "136",
			wantFast: true,
			minFast:  40,
			minQuiet: 1,
			maxQuiet: 16,
		},
		{
			name: "array_destructuring_recovery",
			setup: `
				Array.prototype[Symbol.iterator];
				function target(a) {
					let sum = Math.sin(0);
					let i = 0;
					do {
						var [, v, ,] = a;
						sum += v;
					} while (++i < 32);
					return sum;
				}
				target;
			`,
			call:     `String(target([1, 2]))`,
			want:     "64",
			wantFast: true,
			minFast:  100,
			minQuiet: 1,
			maxQuiet: 32,
		},
		{
			name: "quiet_loop_non_ascii_length",
			setup: `
				function target(s) {
					let sum = 0;
					for (let i = 0; i < 32; i++) {
						sum += s.length;
					}
					return sum;
				}
				target;
			`,
			call:     `String(target("こんにちは"))`,
			want:     "160",
			maxFast:  16,
			minQuiet: 60,
		},
		{
			name: "numeric_loop_const_bound_recovery",
			setup: `
				function target() {
					let s = Math.sin(0);
					for (let i = 0; i < 32; i++) {
						s += i;
					}
					return s;
				}
				target;
			`,
			call:     `String(target())`,
			want:     "496",
			wantFast: true,
			minFast:  60,
			maxQuiet: 16,
		},
		{
			name: "numeric_loop_var_bound_recovery",
			setup: `
				function target(n) {
					let s = Math.sin(0);
					for (let i = 0; i < n; i++) {
						s += i;
					}
					return s;
				}
				target;
			`,
			call:     `String(target(32))`,
			want:     "496",
			wantFast: true,
			minFast:  60,
			maxQuiet: 16,
		},
		{
			name: "numeric_loop_unfused_var_bound_recovery",
			setup: `
				function target(n) {
					let s = Math.sin(0);
					for (let i = 0; i < n; i += 2) {
						s += i;
					}
					return s;
				}
				target;
			`,
			call:     `String(target(64))`,
			want:     "992",
			wantFast: true,
			minFast:  60,
			maxQuiet: 16,
		},
		{
			name: "quiet_loop_math_sin",
			setup: `
				function target(n) {
					let s = 0;
					for (let i = 0; i < n; i++) {
						s += Math.sin(i) * 0 + 1;
					}
					return s;
				}
				target;
			`,
			call:     `String(target(32))`,
			want:     "32",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_date_now",
			setup: `
				function target(n) {
					let t = 0;
					for (let i = 0; i < n; i++) {
						t = Date.now();
					}
					return t > 0 ? 1 : 0;
				}
				target;
			`,
			call:     `String(target(32))`,
			want:     "1",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_sub_num_string",
			setup: `
				function target(n, s) {
					let sum = 0;
					for (let i = 0; i < n; i++) {
						sum += 100 - s;
					}
					return sum;
				}
				target;
			`,
			call:     `String(target(32, "42"))`,
			want:     "1856",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_unary_plus_string",
			setup: `
				function target(n, s) {
					let sum = 0;
					for (let i = 0; i < n; i++) {
						sum += +s;
					}
					return sum;
				}
				target;
			`,
			call:     `String(target(32, "7"))`,
			want:     "224",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_bitor_k_decimal_string",
			setup: `
				function target(n, s) {
					let sum = 0;
					for (let i = 0; i < n; i++) {
						sum += (s | 1);
					}
					return sum;
				}
				target;
			`,
			call:     `String(target(32, "6"))`,
			want:     "224",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_bitor_k_float_string",
			setup: `
				function target(n, s) {
					let sum = 0;
					for (let i = 0; i < n; i++) {
						sum += (s | 1);
					}
					return sum;
				}
				target;
			`,
			call:     `String(target(32, "6.5"))`,
			want:     "224",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_bitor_num_string",
			setup: `
				function target(n, m, s) {
					let sum = 0;
					for (let i = 0; i < n; i++) {
						sum += (m | s);
					}
					return sum;
				}
				target;
			`,
			call:     `String(target(32, 1, "6"))`,
			want:     "224",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_bigint64_neg_in_numeric_loop",
			setup: `
				function target(n, x) {
					let y = 0n;
					for (let i = 0; i < n; i++) {
						y = -x;
					}
					return y;
				}
				target;
			`,
			call:     `String(target(32, 7n))`,
			want:     "-7",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_bigint64_bitnot_in_numeric_loop",
			setup: `
				function target(n, x) {
					let y = 0n;
					for (let i = 0; i < n; i++) {
						y = ~x;
					}
					return y;
				}
				target;
			`,
			call:     `String(target(32, 7n))`,
			want:     "-8",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_bigint64_cmp_in_numeric_loop",
			setup: `
				function target(n, x, y) {
					let c = false;
					for (let i = 0; i < n; i++) {
						c = x < y;
					}
					return c;
				}
				target;
			`,
			call:     `String(target(32, 3n, 7n))`,
			want:     "true",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_bigint64_inc_in_numeric_loop",
			setup: `
				function target(n, x) {
					for (let i = 0; i < n; i++) {
						x++;
					}
					return x;
				}
				target;
			`,
			call:     `String(target(32, 0n))`,
			want:     "32",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_bigint64_for_ops",
			setup: `
				function target(n) {
					let sum = 0n;
					let a = 0n;
					let b = 0n;
					let c = false;
					for (let i = 0n; i < n; i++) {
						a = -i;
						b = ~i;
						c = b < a;
						if (c) {
							sum += 1n;
						}
					}
					return sum;
				}
				target;
			`,
			call:     `String(target(32n))`,
			want:     "32",
			maxFast:  20,
			minQuiet: 60,
		},
		{
			name: "quiet_loop_bigint64_while_add",
			setup: `
				function target(n) {
					let i = 0n;
					let sum = 0n;
					while (i < n) {
						sum += i;
						i += 1n;
					}
					return sum;
				}
				target;
			`,
			call:     `String(target(32n))`,
			want:     "496",
			maxFast:  20,
			minQuiet: 60,
		},
	}
}

func TestQuietTierTransitions(t *testing.T) {
	if !engine.ValidateExec {
		t.Skip("requires instruction tracing")
	}
	for _, tc := range tierTransitionCases() {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			f, err := runScript(cx, tc.name+"_setup.js", tc.setup)
			if err != nil {
				t.Fatalf("setup: %v", err)
			}
			// Warm up inline caches before counting tier steps.
			if _, err := runScript(cx, tc.name+"_warmup.js", tc.call); err != nil {
				t.Fatalf("warmup: %v", err)
			}
			var counts engine.TierStepCounts
			engine.TraceTierSteps(f, &counts)
			v, err := runScript(cx, tc.name+"_run.js", tc.call)
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if !v.IsString() || string(v.String()) != tc.want {
				t.Errorf("result: got %v, want %q", v, tc.want)
			}
			if counts.Slow != 0 {
				t.Errorf("exec slow-loop steps: got %d, want 0 (counts=%+v)", counts.Slow, counts)
			}
			if counts.Quiet < tc.minQuiet {
				t.Errorf("execQuiet steps: got %d, want >= %d (counts=%+v)", counts.Quiet, tc.minQuiet, counts)
			}
			if tc.wantFast {
				if counts.Fast < tc.minFast {
					t.Errorf("execFast steps: got %d, want >= %d (counts=%+v)", counts.Fast, tc.minFast, counts)
				}
				if counts.Quiet > tc.maxQuiet {
					t.Errorf("execQuiet steps: got %d, want <= %d (counts=%+v)", counts.Quiet, tc.maxQuiet, counts)
				}
			} else {
				if counts.Fast > tc.maxFast {
					t.Errorf("execFast steps: got %d, want <= %d (counts=%+v)", counts.Fast, tc.maxFast, counts)
				}
			}
		})
	}
}

func TestQuietTierTransitionCorrectness(t *testing.T) {
	tiers := []struct {
		name string
		tier uint8
	}{
		{
			name: "default",
			tier: engine.ExecTierDefault,
		},
		{
			name: "quiet",
			tier: engine.ExecTierQuiet,
		},
		{
			name: "slow",
			tier: engine.ExecTierSlow,
		},
	}
	for _, tc := range tierTransitionCases() {
		t.Run(tc.name, func(t *testing.T) {
			for _, tier := range tiers {
				t.Run(tier.name, func(t *testing.T) {
					cx := newTestContext(t)
					engine.SetExecTier(cx, tier.tier)
					if _, err := runScript(cx, tc.name+"_setup.js", tc.setup); err != nil {
						t.Fatalf("setup: %v", err)
					}
					v, err := runScript(cx, tc.name+"_run.js", tc.call)
					if err != nil {
						t.Fatalf("run: %v", err)
					}
					if !v.IsString() || string(v.String()) != tc.want {
						t.Errorf("tier %s: got %v, want %q", tier.name, v, tc.want)
					}
				})
			}
		})
	}
}

func TestQuietRetrySkipsExecFast(t *testing.T) {
	if !engine.ValidateExec {
		t.Skip("requires instruction tracing")
	}
	cx := newTestContext(t)
	f, err := runScript(cx, "quiet_retry_setup.js", `
		function target(o) {
			let sum = 0;
			for (let i = 0; i < 16; i++) {
				sum += Math.sin(0);
				delete o.missing;
				// Calling a JS function inside execQuiet bails out via retry:.
				sum += o.f();
			}
			return sum;
		}
		target;
	`)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	const call = `String(target({ f() { return 1; } }))`
	if _, err := runScript(cx, "quiet_retry_warmup.js", call); err != nil {
		t.Fatalf("warmup: %v", err)
	}
	var counts engine.TierStepCounts
	engine.TraceTierSteps(f, &counts)
	v, err := runScript(cx, "quiet_retry_run.js", call)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !v.IsString() || string(v.String()) != "16" {
		t.Errorf("result: got %v, want %q", v, "16")
	}
	// Each iteration enters execQuiet on Math.sin(0) and bails on o.f() via retry:,
	// which must dispatch directly in exec (Slow >= 16) rather than bouncing through execFast.
	if counts.Slow < 16 {
		t.Errorf("exec slow-loop steps: got %d, want >= 16 (counts=%+v)", counts.Slow, counts)
	}
	if counts.Quiet < 32 {
		t.Errorf("execQuiet steps: got %d, want >= 32 (counts=%+v)", counts.Quiet, counts)
	}
}

func TestExecQuietPollerPCSync(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "OpNewObject_and_OpCopyProps",
			src: `(function() {
				const src = { a: 1, b: 2, c: 3 };
				let sum = 0;
				for (let i = 0; i < 16; i++) {
					const empty = {};
					const literal = { x: i, y: i + 1 };
					const cloned = { ...src };
					const copied = { z: 4, ...src };
					sum += empty.x === undefined ? 1 : 0;
					sum += literal.y + cloned.b + copied.c;
				}
				return String(sum);
			})()`,
			want: "232",
		},
		{
			name: "OpGetLength_and_OpGetIndex_nonASCII",
			src: `(function() {
				const base = "あ".repeat(120);
				let sum = 0;
				for (let i = 0; i < 16; i++) {
					const s = base.slice(i, i + 100);
					sum += s.length;
					sum += s[0].length + s[i].length;
				}
				return String(sum);
			})()`,
			want: "1632",
		},
		{
			name: "OpAdd_and_OpConcatK_tail_builder",
			src: `(function() {
				let s = "aaaaaaaa";
				for (let i = 0; i < 32; i++) {
					s = s + "bbbbbbbb";
					const t = "cccc";
					s = s + t;
				}
				return String(s.length);
			})()`,
			want: "392",
		},
		{
			name: "OpDeleteProp",
			src: `(function() {
				let count = 0;
				for (let i = 0; i < 16; i++) {
					const o = { a: 1, b: 2 };
					const arr = [1, 2, 3, 4];
					if (delete o.a) count++;
					if (delete arr[2]) count++;
				}
				return String(count);
			})()`,
			want: "32",
		},
		{
			name: "OpNewArrayK",
			src: `(function() {
				let sum = 0;
				for (let i = 0; i < 16; i++) {
					const a = [1, 2, 3, 4, 5, 6, 7, 8];
					sum += a.length;
				}
				return String(sum);
			})()`,
			want: "128",
		},
		{
			name: "OpIterRest_small_slice",
			src: `(function() {
				const src = [1, 2, 3, 4];
				let sum = 0;
				for (let i = 0; i < 16; i++) {
					const [head, ...rest] = src;
					sum += head + rest.length;
				}
				return String(sum);
			})()`,
			want: "64",
		},
		{
			name: "OpRegExpMethod_and_OpRegExpArg",
			src: `(function() {
				let count = 0;
				for (let i = 0; i < 16; i++) {
					if (/abc/.test("xyzabc")) count++;
					if ("abc".replace(/a/, "b") === "bbc") count++;
				}
				return String(count);
			})()`,
			want: "32",
		},
		{
			name: "OpGetIterator",
			src: `(function() {
				const arr = [1, 2, 3, 4];
				let sum = 0;
				for (let i = 0; i < 8; i++) {
					for (const x of arr) {
						sum += x;
					}
				}
				return String(sum);
			})()`,
			want: "80",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			engine.SetExecTier(cx, engine.ExecTierQuiet)
			// Pre-charge allocDebt to the threshold so even a 1-byte ChargeAlloc triggers Poll.
			engine.PollerOf(cx).ChargeAlloc(poll.Interval - 1)
			v, err := runScript(cx, tc.name+".js", tc.src)
			if err != nil {
				t.Fatalf("runScript: %v", err)
			}
			if !v.IsString() || string(v.String()) != tc.want {
				t.Errorf("got %v, want %q", v, tc.want)
			}
		})
	}
}

func TestQuietCallSyncsCrossRealmProtoEpoch(t *testing.T) {
	cx := newTestContext(t)
	engine.SetExecTier(cx, engine.ExecTierQuiet)
	v, err := runScript(cx, "quiet_call_epoch.js", `
		var globalMarker = 7;
		const holder = { p: 3 };
		const hop = Object.prototype.hasOwnProperty;
		function step(lazyProto, obj) {
			const has = hop.call(lazyProto, "name");
			return (has ? 1 : 0) + obj.p + globalMarker;
		}
		// Warm up caches on step before materializing a prototyped lazy function inside quietCall.
		const plain = {};
		let sum = 0;
		for (let i = 0; i < 4; i++) {
			sum += step(plain, holder);
		}
		const lazyProto = () => {};
		Object.create(lazyProto);
		sum += step(lazyProto, holder);
		String(sum);
	`)
	if err != nil {
		t.Fatalf("runScript: %v", err)
	}
	if !v.IsString() || string(v.String()) != "51" {
		t.Errorf("got %v, want %q", v, "51")
	}
}
