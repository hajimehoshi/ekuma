// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestBigIntBitwiseSizeLimit(t *testing.T) {
	const bits = 128
	cx := engine.NewExecutionContextWithBigIntResultLimit(bits)
	builtin.Install(cx)
	setup := fmt.Sprintf(`
		const x = BigInt.asUintN(%d, -1n);
		function throwsRangeError(f) {
			try { f(); } catch (e) { return e instanceof RangeError; }
			return false;
		}
	`, bits)
	if _, err := runScript(cx, "setup", setup); err != nil {
		t.Fatal(err)
	}
	for _, expr := range []string{
		`throwsRangeError(() => ~x)`,
		`throwsRangeError(() => x ^ -1n)`,
		`throwsRangeError(() => -x & -2n)`,
		`(-x | x) === -1n`,
	} {
		got, err := runScript(cx, "bitwise", expr)
		if err != nil {
			t.Errorf("%s: %v", expr, err)
		} else if !storage.ToBoolean(got) {
			t.Errorf("%s is false", expr)
		}
	}
}

func TestBigIntArithmeticSizeLimit(t *testing.T) {
	cx := engine.NewExecutionContextWithBigIntResultLimit(128)
	builtin.Install(cx)
	if _, err := runScript(cx, "setup", `
		const max = BigInt.asUintN(128, -1n);
		const half = BigInt.asUintN(64, -1n);
		function throwsRangeError(f) {
			try { f(); } catch (e) { return e instanceof RangeError; }
			return false;
		}
	`); err != nil {
		t.Fatal(err)
	}
	for _, expr := range []string{
		`throwsRangeError(() => max + 1n)`,
		`throwsRangeError(() => -max - 1n)`,
		`throwsRangeError(() => max * 2n)`,
		`(half + 1n) * half === max - half`,
	} {
		got, err := runScript(cx, "arithmetic", expr)
		if err != nil {
			t.Errorf("%s: %v", expr, err)
		} else if !storage.ToBoolean(got) {
			t.Errorf("%s is false", expr)
		}
	}
}

func TestBigIntAsUintNSizeLimit(t *testing.T) {
	cx := engine.NewExecutionContextWithBigIntResultLimit(128)
	builtin.Install(cx)
	if _, err := runScript(cx, "setup", `
		function throwsRangeError(f) {
			try { f(); } catch (e) { return e instanceof RangeError; }
			return false;
		}
	`); err != nil {
		t.Fatal(err)
	}
	for _, expr := range []string{
		`BigInt.asUintN(128, -1n) === ((1n << 127n) - 1n) * 2n + 1n`,
		`throwsRangeError(() => BigInt.asUintN(129, -1n))`,
		`throwsRangeError(() => BigInt.asUintN(200, -5n))`,
		`BigInt.asUintN(129, 0n) === 0n`,
		`BigInt.asUintN(129, 1n) === 1n`,
		`BigInt.asIntN(128, -1n) === -1n`,
	} {
		got, err := runScript(cx, "asUintN-128", expr)
		if err != nil {
			t.Errorf("%s: %v", expr, err)
		} else if !storage.ToBoolean(got) {
			t.Errorf("%s is false", expr)
		}
	}

	// Also verify sub-64-bit limits on both int64 and multi-word negative inputs.
	if _, err := runScript(cx, "setup-big-neg", `const bigNeg = -(1n << 100n) - 1n;`); err != nil {
		t.Fatal(err)
	}
	cx.MaxBigIntResultBits = 32
	for _, expr := range []string{
		`BigInt.asUintN(32, -1n) === 0xffffffffn`,
		`throwsRangeError(() => BigInt.asUintN(33, -1n))`,
		`throwsRangeError(() => BigInt.asUintN(64, -1n))`,
		`throwsRangeError(() => BigInt.asUintN(65, -1n))`,
		`BigInt.asUintN(32, bigNeg) === 0xffffffffn`,
		`throwsRangeError(() => BigInt.asUintN(33, bigNeg))`,
		`BigInt.asUintN(64, 1n) === 1n`,
	} {
		got, err := runScript(cx, "asUintN-32", expr)
		if err != nil {
			t.Errorf("%s: %v", expr, err)
		} else if !storage.ToBoolean(got) {
			t.Errorf("%s is false", expr)
		}
	}
}

func TestBigIntNumberConversionSizeLimit(t *testing.T) {
	cx := engine.NewExecutionContextWithBigIntResultLimit(128)
	builtin.Install(cx)
	if _, err := runScript(cx, "setup", `
		function throwsRangeError(f) {
			try { f(); } catch (e) { return e instanceof RangeError; }
			return false;
		}
	`); err != nil {
		t.Fatal(err)
	}
	for _, expr := range []string{
		`throwsRangeError(() => BigInt(1e100))`,
		`throwsRangeError(() => BigInt(-1e100))`,
		`throwsRangeError(() => BigInt(2 ** 128))`,
		`BigInt(2 ** 127) === (1n << 127n)`,
		`BigInt(-(2 ** 127)) === -(1n << 127n)`,
		`BigInt.asIntN(200, -(1n << 100n)) === -(1n << 100n)`,
		`BigInt.asIntN(128, -(1n << 127n)) === -(1n << 127n)`,
	} {
		got, err := runScript(cx, "number-to-bigint", expr)
		if err != nil {
			t.Errorf("%s: %v", expr, err)
		} else if !storage.ToBoolean(got) {
			t.Errorf("%s is false", expr)
		}
	}

	if _, err := runScript(cx, "setup-big", `const big = 1n << 100n;`); err != nil {
		t.Fatal(err)
	}
	cx.MaxBigIntResultBits = 32
	for _, expr := range []string{
		`BigInt(0xffffffff) === 0xffffffffn`,
		`throwsRangeError(() => BigInt(0x100000000))`,
		`throwsRangeError(() => BigInt(-0x100000000))`,
		`throwsRangeError(() => BigInt(1e100))`,
		`throwsRangeError(() => BigInt.asIntN(80, big))`,
		`BigInt.asIntN(200, big) === big`,
	} {
		got, err := runScript(cx, "number-to-bigint-32", expr)
		if err != nil {
			t.Errorf("%s: %v", expr, err)
		} else if !storage.ToBoolean(got) {
			t.Errorf("%s is false", expr)
		}
	}
}

func TestBigIntResultStorageSize(t *testing.T) {
	cx := newTestContext(t)
	if _, err := runScript(cx, "setup", `var x = 1n << 65536n;`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		expr string
		want *big.Int
	}{
		{
			expr: `(x + (1n << 64n) + 5n) - x`,
			want: new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(5)),
		},
		{
			expr: `x - (x + (1n << 1280n))`,
			want: new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 1280)),
		},
	} {
		got, err := runScript(cx, "difference", tc.expr)
		if err != nil {
			t.Errorf("%s: %v", tc.expr, err)
			continue
		}
		i := got.BigInt()
		if i.Cmp(tc.want) != 0 {
			t.Errorf("%s = %v, want %v", tc.expr, i, tc.want)
		}
		// The difference must not keep storage sized for its operands.
		if words := i.Bits(); cap(words) > 4*len(words) {
			t.Errorf("%s: a magnitude of %d words has a capacity of %d words", tc.expr, len(words), cap(words))
		}
	}
}

func TestBigIntMultiplyAddErrorPositions(t *testing.T) {
	cx := engine.NewExecutionContextWithBigIntResultLimit(128)
	builtin.Install(cx)
	const src = `(function(a, b, c) { return c + a * b; })`
	fn, err := runScript(cx, "multiply-add.js", src)
	if err != nil {
		t.Fatal(err)
	}
	code := fn.O.Fn.Code
	pc := slices.IndexFunc(code.Code, func(i bytecode.Instr) bool { return i.Op == bytecode.OpMulAdd })
	if pc < 0 {
		t.Fatal("expected a multiply followed by an add")
	}
	// Give each instruction a distinct source position so the reporter identifies its PC.
	mulPos, addPos := strings.IndexByte(src, '*'), strings.IndexByte(src, '+')
	code.Positions = []bytecode.Pos{
		{
			PC:     int32(pc),
			Offset: int32(mulPos),
		},
		{
			PC:     int32(pc + 1),
			Offset: int32(addPos),
		},
	}

	var loc engine.ExceptionLocation
	cx.SetExceptionReporter(func(thrown storage.Value, site engine.ExceptionLocation) {
		loc = site
		if cx.ProtoOf(thrown.O) != cx.Intrinsic(storage.IntrinsicRangeErrorPrototype) {
			t.Error("expected a RangeError")
		}
	})
	max, err := runScript(cx, "max.js", `BigInt.asUintN(128, -1n)`)
	if err != nil {
		t.Fatal(err)
	}
	minusMax, err := runScript(cx, "min.js", `-BigInt.asUintN(128, -1n)`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		limit  int64
		left   storage.Value
		factor int64
		addend storage.Value
		pos    int
	}{
		{
			name:   "product exceeds the limit even though the sum would fit",
			limit:  128,
			left:   max,
			factor: 2,
			addend: minusMax,
			pos:    mulPos,
		},
		{
			name:   "only the sum exceeds the limit",
			limit:  128,
			left:   max,
			factor: 1,
			addend: storage.BigIntFromInt64(1),
			pos:    addPos,
		},
		{
			name:   "int64 product exceeds a reduced limit",
			limit:  63,
			left:   storage.BigIntFromInt64(-1 << 62),
			factor: 2,
			addend: storage.BigIntFromInt64(1),
			pos:    mulPos,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loc = engine.ExceptionLocation{}
			cx.MaxBigIntResultBits = tc.limit
			args := []storage.Value{tc.left, storage.BigIntFromInt64(tc.factor), tc.addend}
			if _, err := cx.HostCall(fn, storage.Undefined, args); err == nil {
				t.Error("expected a RangeError")
			}
			if loc.File != "multiply-add.js" || loc.Line != 1 || loc.Column != tc.pos+1 {
				t.Errorf("got throw site %+v, want multiply-add.js:1:%d", loc, tc.pos+1)
			}
		})
	}
}

func TestBigIntMultiplyAddInterrupt(t *testing.T) {
	cx := newTestContext(t)
	fn, err := runScript(cx, "multiply-add", `(function(interrupt, a, b, c) {
		interrupt();
		return a * b + c;
	})`)
	if err != nil {
		t.Fatal(err)
	}
	cause := errors.New("stop before multiplication")
	interrupt := cx.NewFunction("interrupt", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
		cx.Interrupt(cause)
		return storage.Undefined
	})
	args := []storage.Value{
		interrupt,
		storage.BigIntFromInt64(4_000_000_000),
		storage.BigIntFromInt64(5_000_000_000),
		storage.BigIntFromInt64(1),
	}
	if _, err := cx.HostCall(fn, storage.Undefined, args); !errors.Is(err, cause) {
		t.Errorf("got %v, want %v", err, cause)
	}
}

func TestBigIntAccumulationLimits(t *testing.T) {
	cx := engine.NewExecutionContextWithBigIntResultLimit(128)
	builtin.Install(cx)
	v, err := runScript(cx, "accumulation limits", `
		function cancel(max, half) {
			let sum = -max + 1n;
			for (let i = 0; i < 1; i++) {
				sum += -1n;
				try {
					sum += max * 2n;
					return "expected product overflow";
				} catch (e) {
					if (!(e instanceof RangeError) || sum !== -max) return "product overflow";
				}
				try {
					sum += -half * half;
					return "expected sum overflow";
				} catch (e) {
					if (!(e instanceof RangeError) || sum !== -max) return "sum overflow";
				}
				sum += max - half;
			}
			return sum;
		}
		cancel(BigInt.asUintN(128, -1n), 1n << 63n);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := v.BigInt64(); !ok || got != -1<<63 {
		t.Errorf("got %s, want an inline -9223372036854775808n", cx.ToString(v))
	}
}

func TestCompareBigFloatFastPaths(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "compare-big-float", `
		const checks = [
			[0n == 0, true],
			[0n == -0, true],
			[0n < 0, false],
			[0n > 0, false],
			[0n < 1e-320, true],
			[0n > -1e-320, true],
			[1n > 0, true],
			[1n > 0.5, true],
			[1n > 0.9999999999999999, true],
			[1n < 1.5, true],
			[-1n < 0, true],
			[-1n < -0.5, true],
			[-1n > -1.5, true],
			[(1n << 1024n) > Number.MAX_VALUE, true],
			[(1n << 1024n) == Number.MAX_VALUE, false],
			[-(1n << 1024n) < -Number.MAX_VALUE, true],
			[((1n << 1024n) - 1n) > Number.MAX_VALUE, true],
			[(1n << 100n) == 2 ** 100, true],
			[(1n << 100n) > 2 ** 99, true],
			[(1n << 100n) < 2 ** 101, true],
			[-(1n << 100n) < -(2 ** 99), true],
			[-(1n << 100n) > -(2 ** 101), true],
			[(1n << 2000n) > -1.5, true],
			[-(1n << 2000n) < 1.5, true],
			[(1n << 2000n) < Infinity, true],
			[-(1n << 2000n) > -Infinity, true],
			[(1n << 2000n) < NaN, false],
			[(1n << 2000n) > NaN, false],
			[(1n << 2000n) == NaN, false],
		];
		let bad = -1;
		for (let i = 0; i < checks.length; i++) {
			if (checks[i][0] !== checks[i][1]) { bad = i; break; }
		}
		bad;
	`)
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsNumber() || v.Number() != -1 {
		t.Fatalf("check %v failed", v)
	}
}

func BenchmarkCompareBigFloat(b *testing.B) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	fn, err := runScript(cx, "cmp-bench", `(function(big, f) {
		let c = 0;
		for (let i = 0; i < 1000; i++) {
			if (big > f) c++;
		}
		return c;
	})`)
	if err != nil {
		b.Fatal(err)
	}
	huge, err := runScript(cx, "huge", `1n << 2000n`)
	if err != nil {
		b.Fatal(err)
	}
	cases := []struct {
		name string
		f    float64
	}{
		{"huge_vs_float", 1.5},
		{"huge_vs_neg", -1.5},
		{"huge_vs_frac", 0.25},
		{"huge_vs_max", 1.7976931348623157e+308},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			args := []storage.Value{huge, storage.Number(tc.f)}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := cx.HostCall(fn, storage.Undefined, args); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
