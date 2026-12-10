// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hajimehoshi/ekuma"
)

// run runs src in vm and returns the result as a string.
func run(t *testing.T, vm *ekuma.VM, src string) string {
	t.Helper()
	v, err := runScript(t.Context(), vm, "host", src)
	if err != nil {
		t.Fatalf("runScript: %v", err)
	}
	return toString(t, vm, v)
}

func TestRandomSource(t *testing.T) {
	var vm ekuma.VM
	vm.SetRandomSource(rand.NewPCG(1, 2))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 3 {
		got, err := strconv.ParseFloat(run(t, &vm, `Math.random()`), 64)
		if err != nil {
			t.Fatal(err)
		}
		if want := r.Float64(); got != want {
			t.Errorf("call %d: got %v, want %v", i, got, want)
		}
	}
}

// constSource is a [rand.Source] that returns its value.
type constSource uint64

func (s constSource) Uint64() uint64 {
	return uint64(s)
}

func TestRandomSourceBounds(t *testing.T) {
	var vm ekuma.VM
	for _, tc := range []struct {
		src  constSource
		want float64
	}{
		{
			src:  0,
			want: 0,
		},
		{
			src:  math.MaxUint64,
			want: 1 - 0x1p-53,
		},
	} {
		vm.SetRandomSource(tc.src)
		got, err := strconv.ParseFloat(run(t, &vm, `Math.random()`), 64)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("source %#x: got %v, want %v", uint64(tc.src), got, tc.want)
		}
	}
}

func TestRandomSourceNil(t *testing.T) {
	var vm ekuma.VM
	vm.SetRandomSource(constSource(0))
	vm.SetRandomSource(nil)
	// Two zeros in a row from a random source are practically impossible.
	if got := run(t, &vm, `var a = Math.random(), b = Math.random(); 0 <= a && a < 1 && 0 <= b && b < 1 && (a !== 0 || b !== 0)`); got != "true" {
		t.Errorf("got %s, want true", got)
	}
}

func TestTimeZone(t *testing.T) {
	var vm ekuma.VM
	vm.SetTimeZone(time.FixedZone("", 5*3600))
	if got, want := run(t, &vm, `new Date().getTimezoneOffset()`), "-300"; got != want {
		t.Errorf("fixed zone: got %q, want %q", got, want)
	}
	vm.SetTimeZone(nil)
	_, off := time.Now().Zone()
	if got, want := run(t, &vm, `new Date().getTimezoneOffset()`), strconv.Itoa(-off/60); got != want {
		t.Errorf("nil: got %q, want %q", got, want)
	}
}

func TestTimeZoneTemporalOffsetBounds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset int
		wantID string
	}{
		{name: "+24h", offset: 24 * 3600, wantID: "UTC"},
		{name: "+25h", offset: 25 * 3600, wantID: "UTC"},
		{name: "-24h", offset: -24 * 3600, wantID: "UTC"},
		{name: "-25h", offset: -25 * 3600, wantID: "UTC"},
		{name: "+30s", offset: 30, wantID: "UTC"},
		{name: "-30s", offset: -30, wantID: "UTC"},
		{name: "+23h59m", offset: 23*3600 + 59*60, wantID: "+23:59"},
		{name: "-23h59m", offset: -(23*3600 + 59*60), wantID: "-23:59"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var vm ekuma.VM
			vm.SetTimeZone(time.FixedZone("CUSTOM", tc.offset))
			if got := run(t, &vm, `Temporal.Now.timeZoneId()`); got != tc.wantID {
				t.Errorf("Temporal.Now.timeZoneId() = %q, want %q", got, tc.wantID)
			}
			if got := run(t, &vm, `Temporal.ZonedDateTime.from(Temporal.Now.zonedDateTimeISO().toString()).timeZoneId`); got != tc.wantID {
				t.Errorf("round-tripped zonedDateTimeISO().timeZoneId = %q, want %q", got, tc.wantID)
			}
			if got := run(t, &vm, `new Intl.DateTimeFormat("en", { timeZone: Temporal.Now.timeZoneId() }).resolvedOptions().timeZone`); got != tc.wantID {
				t.Errorf("Intl.DateTimeFormat resolvedOptions().timeZone = %q, want %q", got, tc.wantID)
			}
		})
	}
}

func TestDateTimeZoneAfterArgumentConversion(t *testing.T) {
	var vm ekuma.VM
	changeTimeZone := vm.FuncOf("changeTimeZone", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		vm.SetTimeZone(time.FixedZone("", 3600))
		return nil, nil
	})
	if err := vm.Global().Set(t.Context(), "changeTimeZone", changeTimeZone); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{
		`new Date({ valueOf() { changeTimeZone(); return 1970; } }, 0, 1).getTime()`,
		`new Date({ valueOf() { changeTimeZone(); return "1970-01-01T00:00:00"; } }).getTime()`,
	} {
		vm.SetTimeZone(time.UTC)
		if got, want := run(t, &vm, src), "-3600000"; got != want {
			t.Errorf("%s: got %s, want %s", src, got, want)
		}
	}
}

func TestDateTimeZoneAfterClockRead(t *testing.T) {
	var vm ekuma.VM
	vm.SetTimeZone(time.UTC)
	vm.SetClock(func() time.Time {
		vm.SetTimeZone(time.FixedZone("", 3600))
		return time.Unix(0, 0)
	})
	if got, want := run(t, &vm, `Date()`), run(t, &vm, `new Date(0).toString()`); got != want {
		t.Errorf("Date(): got %q, want %q", got, want)
	}
}

// TestTimeZoneName checks that Date, Temporal and Intl agree on a location whose name is a
// known time zone identifier with other rules.
func TestTimeZoneName(t *testing.T) {
	if _, err := time.LoadLocation("Europe/Berlin"); err != nil {
		t.Skipf("no time zone database: %v", err)
	}
	var vm ekuma.VM
	const instant = `var ms = Date.UTC(2026, 6, 1), id = Temporal.Now.timeZoneId();
		[id, new Date(ms).getTimezoneOffset(), Temporal.Instant.fromEpochMilliseconds(ms).toZonedDateTimeISO(id).offset,
			new Intl.DateTimeFormat("en", { timeZoneName: "longOffset" }).formatToParts(ms).find(p => p.type === "timeZoneName").value].join()`
	vm.SetTimeZone(time.FixedZone("Europe/Berlin", 3600))
	if got, want := run(t, &vm, instant), "Europe/Berlin,-120,+02:00,GMT+02:00"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestClock checks that Date and Temporal read the current time from the clock, the time
// value rounded down, and both clamped to the range of Date.
func TestClock(t *testing.T) {
	var vm ekuma.VM
	for _, tc := range []struct {
		now  time.Time
		want string
	}{
		{
			now:  time.Unix(0, -1),
			want: "-1 -1",
		},
		{
			now:  time.Unix(1e13, 0),
			want: "8640000000000000 8640000000000000000000",
		},
		{
			now:  time.Unix(-1e13, 0),
			want: "-8640000000000000 -8640000000000000000000",
		},
	} {
		vm.SetClock(func() time.Time {
			return tc.now
		})
		if got := run(t, &vm, `Date.now() + " " + Temporal.Now.instant().epochNanoseconds`); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.now, got, tc.want)
		}
	}
}

func TestDateNowClockCaller(t *testing.T) {
	var vm ekuma.VM
	var caller ekuma.Value
	vm.SetClock(func() time.Time {
		v, err := vm.Global().Call(t.Context(), "observeCaller")
		if err != nil {
			t.Fatal(err)
		}
		caller = v
		return time.Unix(0, 0)
	})
	run(t, &vm, `
		function observeCaller() { return observeCaller.caller; }
		function readTime() { return Date.now(); }
		readTime();
	`)
	if !caller.IsNull() {
		t.Errorf("caller during Date.now(): got %v, want null", caller)
	}
}

func TestClockNil(t *testing.T) {
	var vm ekuma.VM
	vm.SetClock(func() time.Time {
		return time.Unix(0, 0)
	})
	vm.SetClock(nil)
	before := time.Now().UnixMilli()
	got, err := strconv.ParseFloat(run(t, &vm, `Date.now()`), 64)
	if err != nil {
		t.Fatal(err)
	}
	after := time.Now().UnixMilli()
	if got < float64(before) || got > float64(after) {
		t.Errorf("got %v, want a time in [%d, %d]", got, before, after)
	}
}

// TestClockSystemTimeZone checks that a system time zone without an identifier becomes the
// offset time zone of its offset at the time of the clock.
func TestClockSystemTimeZone(t *testing.T) {
	var vm ekuma.VM
	vm.SetTimeZone(namedDaylightSavingZone(t, "", zoneType{offset: 1 * 3600, abbr: "CET"}, zoneType{offset: 2 * 3600, abbr: "CEST"},
		1616893200, // 2021-03-28T01:00:00Z
		1635642000, // 2021-10-31T01:00:00Z
	))
	for _, tc := range []struct {
		now  time.Time
		want string
	}{
		{
			now:  time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC),
			want: "+01:00",
		},
		{
			now:  time.Date(2021, 7, 1, 0, 0, 0, 0, time.UTC),
			want: "+02:00",
		},
	} {
		vm.SetClock(func() time.Time {
			return tc.now
		})
		if got := run(t, &vm, `Temporal.Now.timeZoneId()`); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.now, got, tc.want)
		}
	}
}

func TestExplicitTimeZoneDoesNotReadClock(t *testing.T) {
	var vm ekuma.VM
	vm.SetTimeZone(time.FixedZone("", 3600))
	var reads int
	vm.SetClock(func() time.Time {
		reads++
		return time.Unix(0, 0)
	})
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{
			name: "Intl.DateTimeFormat",
			src:  `new Intl.DateTimeFormat("en", {timeZone: "UTC"}).resolvedOptions().timeZone`,
			want: "UTC",
		},
		{
			name: "Temporal.ZonedDateTime",
			src:  `new Temporal.ZonedDateTime(0n, "Europe/Berlin").timeZoneId`,
			want: "Europe/Berlin",
		},
		{
			name: "Temporal.Instant.prototype.toZonedDateTimeISO",
			src:  `new Temporal.Instant(0n).toZonedDateTimeISO("Europe/Berlin").timeZoneId`,
			want: "Europe/Berlin",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads = 0
			if got := run(t, &vm, tc.src); got != tc.want {
				t.Errorf("time zone: got %q, want %q", got, tc.want)
			}
			if reads != 0 {
				t.Errorf("clock reads: got %d, want 0", reads)
			}
		})
	}
}

// TestClockReads checks that Temporal.Now reads the clock once when the system time zone has
// an identifier.
func TestClockReads(t *testing.T) {
	var vm ekuma.VM
	vm.SetTimeZone(time.UTC)
	var reads int
	vm.SetClock(func() time.Time {
		reads++
		return time.Unix(0, 0)
	})
	run(t, &vm, `void Temporal.Now.plainDateTimeISO()`)
	if reads != 1 {
		t.Errorf("reads: got %d, want 1", reads)
	}
}

// TestClockAtomicsWait checks that a synchronous wait lasts until the clock passes its
// timeout, however long the real time it takes.
func TestClockAtomicsWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var ms atomic.Int64
		var vm ekuma.VM
		vm.SetCanBlock(true)
		vm.SetClock(func() time.Time {
			return time.UnixMilli(ms.Load())
		})
		start := time.Now()
		go func() {
			time.Sleep(time.Second)
			ms.Store(10)
		}()
		if got, want := run(t, &vm, `Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 10)`), "timed-out"; got != want {
			t.Errorf("Atomics.wait: got %q, want %q", got, want)
		}
		if d := time.Since(start); d < time.Second {
			t.Errorf("Atomics.wait returned after %v, before the clock reached its timeout", d)
		}
	})
}

// TestClockAtomicsWaitAsync checks that the timeout of an asynchronous wait ends when the
// clock passes it, both when the jobs run and in [ekuma.VM.AwaitJobs].
func TestClockAtomicsWaitAsync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var ms atomic.Int64
		var vm ekuma.VM
		vm.SetClock(func() time.Time {
			return time.UnixMilli(ms.Load())
		})
		run(t, &vm, `
			var log = [];
			Atomics.waitAsync(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 10).value.then(r => log.push(r));
		`)
		// The real time passes the timeout, and the clock does not.
		time.Sleep(time.Second)
		if got, want := run(t, &vm, `log.join()`), ""; got != want {
			t.Errorf("log before the clock reached the timeout: got %q, want %q", got, want)
		}
		start := time.Now()
		go func() {
			time.Sleep(time.Second)
			ms.Store(10)
		}()
		if ok, err := vm.AwaitJobs(t.Context()); err != nil || !ok {
			t.Errorf("AwaitJobs: got %t, %v, want true, nil", ok, err)
		}
		if d := time.Since(start); d < time.Second {
			t.Errorf("AwaitJobs returned after %v, before the clock reached the timeout", d)
		}
		if got, want := run(t, &vm, `log.join()`), "timed-out"; got != want {
			t.Errorf("log: got %q, want %q", got, want)
		}
	})
}

func TestShortStringOwnershipAndBigIntAllocs(t *testing.T) {
	var vm, otherVM ekuma.VM
	shortStr, err := runScript(t.Context(), &vm, "short", `"ab" + "cd"`)
	if err != nil {
		t.Fatal(err)
	}
	if got := shortStr.String(); got != "abcd" {
		t.Fatalf("got %q, want %q", got, "abcd")
	}

	// Passing a non-interned short string to ValueOf (acceptValue) must not allocate.
	var boxed any = shortStr
	if allocs := testing.AllocsPerRun(100, func() {
		_ = vm.ValueOf(boxed)
	}); allocs != 0 {
		t.Errorf("VM.ValueOf(shortStr) allocs = %v, want 0", allocs)
	}

	// Passing a short string from another VM must still panic with ownership error.
	func() {
		defer func() {
			r := recover()
			if r == nil {
				t.Fatal("VM.ValueOf with another VM's short string did not panic")
			}
			if _, ok := r.(string); !ok {
				t.Fatalf("panic = %v (%T), want a string", r, r)
			}
		}()
		otherVM.ValueOf(shortStr)
	}()

	// Value.vm on a non-interned short string resolves its owning VM.
	length, err := shortStr.Get(t.Context(), "length")
	if err != nil {
		t.Fatalf("shortStr.Get(length): %v", err)
	}
	if got := length.Int(); got != 4 {
		t.Fatalf("shortStr.length = %d, want 4", got)
	}

	// Inline int64 BigInt returns a fresh *big.Int without allocating a throwaway intermediate copy.
	zeroBI := vm.ValueOf(big.NewInt(0))
	if got := zeroBI.BigInt(); got.Sign() != 0 {
		t.Fatalf("0n.BigInt() = %v, want 0", got)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		_ = zeroBI.BigInt()
	}); allocs > 1 {
		t.Errorf("Value.BigInt() on 0n allocs = %v, want <= 1", allocs)
	}

	bi42 := vm.ValueOf(big.NewInt(42))
	b1 := bi42.BigInt()
	if b1.Int64() != 42 {
		t.Fatalf("42n.BigInt() = %v, want 42", b1)
	}
	b1.SetInt64(99)
	if b2 := bi42.BigInt(); b2.Int64() != 42 {
		t.Fatalf("mutating returned *big.Int affected Value: got %v, want 42", b2)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		_ = bi42.BigInt()
	}); allocs > 2 {
		t.Errorf("Value.BigInt() on 42n allocs = %v, want <= 2", allocs)
	}

	// Heap BigInt still returns an independent copy.
	huge := new(big.Int).Lsh(big.NewInt(1), 100)
	biHuge := vm.ValueOf(huge)
	gotHuge := biHuge.BigInt()
	if gotHuge.Cmp(huge) != 0 {
		t.Fatalf("huge.BigInt() = %v, want %v", gotHuge, huge)
	}
	gotHuge.Add(gotHuge, big.NewInt(1))
	if biHuge.BigInt().Cmp(huge) != 0 {
		t.Fatal("mutating returned heap *big.Int affected Value")
	}
}

func BenchmarkAcceptShortString(b *testing.B) {
	var vm ekuma.VM
	shortStr, err := runScript(b.Context(), &vm, "short", `"ab" + "cd"`)
	if err != nil {
		b.Fatal(err)
	}
	var boxed any = shortStr
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = vm.ValueOf(boxed)
	}
}

func BenchmarkValueBigInt64(b *testing.B) {
	var vm ekuma.VM
	v := vm.ValueOf(big.NewInt(42))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = v.BigInt()
	}
}

func TestSetOperationsEdgeCases(t *testing.T) {
	var vm ekuma.VM
	// difference when this.size <= other.size must snapshot keys before other.has mutates this.
	got := run(t, &vm, `(() => {
		const s = new Set([1, 2, 3]);
		const other = {
			size: 5,
			has(v) {
				if (v === 1) {
					s.delete(2);
					s.add(4);
				}
				return v === 1;
			},
			keys() { throw new Error("unexpected keys()"); }
		};
		return [...s.difference(other)].join(",");
	})()`)
	if got != "2,3" {
		t.Errorf("difference snapshot: got %q, want %q", got, "2,3")
	}

	// symmetricDifference with duplicates in other and mutations of this during iteration.
	got = run(t, &vm, `(() => {
		const a = new Set([1, 2, 3]);
		const other = {
			size: 4,
			has() { throw new Error("unexpected has()"); },
			keys() {
				const seq = [2, 2, 4, 4, 3];
				let i = 0;
				return {
					next() {
						if (i === 4) a.delete(3);
						if (i < seq.length) return { value: seq[i++], done: false };
						return { value: undefined, done: true };
					}
				};
			}
		};
		return [...a.symmetricDifference(other)].join(",");
	})()`)
	if got != "1,3,4" {
		t.Errorf("symmetricDifference: got %q, want %q", got, "1,3,4")
	}
}

func BenchmarkSetDifferenceSmallInLarge(b *testing.B) {
	var vm ekuma.VM
	if _, err := runScript(b.Context(), &vm, "setup", `
		const small = new Set();
		for (let i = 0; i < 1000; i++) small.add(i);
		const large = new Set();
		for (let i = 0; i < 2000; i++) large.add(i);
		function run(n) {
			let sum = 0;
			for (let i = 0; i < n; i++) sum += small.difference(large).size;
			return sum;
		}
	`); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	if _, err := runScript(b.Context(), &vm, "run", fmt.Sprintf("run(%d)", b.N)); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkSetAddNew(b *testing.B) {
	var vm ekuma.VM
	if _, err := runScript(b.Context(), &vm, "setup", `
		function run(n) {
			let sum = 0;
			for (let k = 0; k < n; k++) {
				const s = new Set();
				for (let i = 0; i < 1000; i++) s.add(i);
				sum += s.size;
			}
			return sum;
		}
	`); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	if _, err := runScript(b.Context(), &vm, "run", fmt.Sprintf("run(%d)", b.N)); err != nil {
		b.Fatal(err)
	}
}

func TestFuncOversizedBigInt(t *testing.T) {
	var vm ekuma.VM
	tooLarge := new(big.Int).Lsh(big.NewInt(1), 1<<30)

	// Standalone ValueOf still panics on oversized *big.Int, top-level or nested.
	for _, tc := range []struct {
		name string
		val  any
	}{
		{"direct", tooLarge},
		{"slice", []any{tooLarge}},
		{"map", map[string]any{"k": tooLarge}},
	} {
		if got := recoverHostPanic(func() { vm.ValueOf(tc.val) }); got == nil {
			t.Errorf("ValueOf(%s) with 2^30+1 bit BigInt did not panic", tc.name)
		}
	}

	sliceResult := []any{tooLarge}
	mapResult := map[string]any{"k": tooLarge}
	deepResult := map[string]any{"nested": []any{map[string]any{"big": tooLarge}}}
	for _, tc := range []struct {
		name   string
		result any
	}{
		{"direct", tooLarge},
		{"slice", sliceResult},
		{"map", mapResult},
		{"deep", deepResult},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := vm.Global().Set(t.Context(), "retHuge", vm.FuncOf("retHuge", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return tc.result, nil
			})); err != nil {
				t.Fatal(err)
			}

			// Uncaught call returns *ekuma.ScriptError wrapping a RangeError rather than panicking.
			_, err := runScript(t.Context(), &vm, "uncaught", `retHuge()`)
			var se *ekuma.ScriptError
			if !errors.As(err, &se) {
				t.Fatalf("runScript error = %T (%v), want *ekuma.ScriptError", err, err)
			}
			rangeErrorCtor, err := vm.Global().Get(t.Context(), "RangeError")
			if err != nil {
				t.Fatalf("Global.Get(RangeError): %v", err)
			}
			if ok, err := se.Value.InstanceOf(t.Context(), rangeErrorCtor); err != nil || !ok {
				t.Errorf("ScriptError.Value instanceof RangeError = %v, %v, want true (err = %v)", ok, err, se)
			}

			// Catchable from JavaScript as a RangeError.
			got := run(t, &vm, `(() => {
				try {
					retHuge();
					return "no error";
				} catch (e) {
					return e instanceof RangeError;
				}
			})()`)
			if got != "true" {
				t.Errorf("caught instanceof RangeError = %q, want %q", got, "true")
			}
		})
	}

	// Ensure container cycle-tracking state was unwound cleanly after nested RangeErrors.
	okSlice := []any{1, map[string]any{"ok": big.NewInt(2)}}
	if err := vm.Global().Set(t.Context(), "retOK", vm.FuncOf("retOK", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		return okSlice, nil
	})); err != nil {
		t.Fatal(err)
	}
	if got := run(t, &vm, `const r = retOK(); r[0] + ":" + r[1].ok`); got != "1:2" {
		t.Errorf("after nested RangeError, retOK() = %q, want %q", got, "1:2")
	}
}

func TestDecoratorComputedNumericKeyName(t *testing.T) {
	var vm ekuma.VM
	got := run(t, &vm, `(() => {
		const seen = [];
		const dec = (cls, context) => {
			seen.push([typeof context.name, context.name, cls.name]);
		};
		const obj = {
			[0]: @dec class {},
			0: @dec class {},
			[42]: @dec class {},
			[1.5]: @dec class {},
		};
		void obj;
		class Outer {
			[0] = @dec class {};
		}
		new Outer();
		return JSON.stringify(seen);
	})()`)
	want := `[["string","0","0"],["string","0","0"],["string","42","42"],["string","1.5","1.5"],["string","0","0"]]`
	if got != want {
		t.Errorf("decorator context.name = %s, want %s", got, want)
	}
}

func TestTypedNilError(t *testing.T) {
	ctx := t.Context()

	t.Run("FuncScriptError", func(t *testing.T) {
		var vm ekuma.VM
		if err := vm.Global().Set(ctx, "fail", vm.FuncOf("fail", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			var se *ekuma.ScriptError
			return nil, se
		})); err != nil {
			t.Fatal(err)
		}
		_, err := runScript(ctx, &vm, "typednil.js", "fail()")
		var se *ekuma.ScriptError
		if !errors.As(err, &se) {
			t.Fatalf("got %T (%v), want *ekuma.ScriptError", err, err)
		}
		errorCtor, err := vm.Global().Get(ctx, "Error")
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := se.Value.InstanceOf(ctx, errorCtor); err != nil || !ok {
			t.Errorf("se.Value instanceof Error = %v, %v, want true, nil", ok, err)
		}
	})

	t.Run("LoaderScriptError", func(t *testing.T) {
		var vm ekuma.VM
		vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
			var se *ekuma.ScriptError
			return nil, se
		})
		m, err := vm.ParseModule(ctx, "a", "import 'b';")
		if err != nil {
			t.Fatal(err)
		}
		err = m.LoadRequestedModules(ctx)
		if _, ok := errors.AsType[*ekuma.ScriptError](err); !ok {
			t.Fatalf("got %T (%v), want *ekuma.ScriptError", err, err)
		}
	})

	t.Run("LoaderSyntaxError", func(t *testing.T) {
		var vm ekuma.VM
		vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
			var syn *ekuma.SyntaxError
			return nil, syn
		})
		m, err := vm.ParseModule(ctx, "a", "import 'b';")
		if err != nil {
			t.Fatal(err)
		}
		err = m.LoadRequestedModules(ctx)
		if _, ok := errors.AsType[*ekuma.ScriptError](err); !ok {
			t.Fatalf("got %T (%v), want *ekuma.ScriptError", err, err)
		}
	})
}

func TestValueOfDepthLimit(t *testing.T) {
	const overLimit = 3001
	var deepSlice any = 1
	for range overLimit {
		deepSlice = []any{deepSlice}
	}
	var deepMap any = 1
	for range overLimit {
		deepMap = map[string]any{"a": deepMap}
	}

	var vm ekuma.VM
	for _, tc := range []struct {
		name string
		val  any
	}{
		{name: "slice", val: deepSlice},
		{name: "map", val: deepMap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := recoverHostPanic(func() { vm.ValueOf(tc.val) }); got == nil {
				t.Errorf("ValueOf(%s) did not panic, want panic", tc.name)
			}

			if err := vm.Global().Set(t.Context(), "retDeep", vm.FuncOf("retDeep", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return tc.val, nil
			})); err != nil {
				t.Fatal(err)
			}
			_, err := runScript(t.Context(), &vm, "deep.js", "retDeep()")
			var se *ekuma.ScriptError
			if !errors.As(err, &se) {
				t.Fatalf("runScript error = %T (%v), want *ekuma.ScriptError", err, err)
			}
			rangeErrorCtor, err := vm.Global().Get(t.Context(), "RangeError")
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := se.Value.InstanceOf(t.Context(), rangeErrorCtor); err != nil || !ok {
				t.Errorf("se.Value instanceof RangeError = %v, %v, want true, nil", ok, err)
			}
		})
	}

	// Ensure vm.valuePath was unwound cleanly after hitting the depth limit.
	okVal := vm.ValueOf([]any{map[string]any{"ok": 42}})
	if okVal.Type() != ekuma.TypeObject {
		t.Errorf("ValueOf after depth limit = %v, want object", okVal.Type())
	}
}

type funcRandSource func() uint64

func (f funcRandSource) Uint64() uint64 { return f() }

func TestClockAndRandomSourceInterruption(t *testing.T) {
	t.Run("RandomSourceCancelInLoopFreeScript", func(t *testing.T) {
		var vm ekuma.VM
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		wantCause := errors.New("stop-random")
		vm.SetRandomSource(funcRandSource(func() uint64 {
			cancel(wantCause)
			return 1
		}))
		_, err := runScript(ctx, &vm, "rand.js", `
			globalThis.after = false;
			Math.random();
			globalThis.after = true;
		`)
		if !errors.Is(err, wantCause) {
			t.Errorf("err = %v, want %v", err, wantCause)
		}
		if got := run(t, &vm, `after`); got != "false" {
			t.Errorf("after = %q, want false", got)
		}
	})

	t.Run("ClockCancelInLoopFreeScript", func(t *testing.T) {
		var vm ekuma.VM
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		wantCause := errors.New("stop-clock")
		vm.SetClock(func() time.Time {
			cancel(wantCause)
			return time.Unix(0, 0)
		})
		_, err := runScript(ctx, &vm, "clock.js", `
			globalThis.after = false;
			Date.now();
			globalThis.after = true;
		`)
		if !errors.Is(err, wantCause) {
			t.Errorf("err = %v, want %v", err, wantCause)
		}
		if got := run(t, &vm, `after`); got != "false" {
			t.Errorf("after = %q, want false", got)
		}
	})

	t.Run("RandomSourceRecoveredReentrantStop", func(t *testing.T) {
		var vm ekuma.VM
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		wantCause := errors.New("reentrant-random")
		var once atomic.Bool
		vm.SetRandomSource(funcRandSource(func() uint64 {
			if once.CompareAndSwap(false, true) {
				cancel(wantCause)
				_, _ = runScript(t.Context(), &vm, "inner.js", `1`)
			}
			return 1
		}))
		_, err := runScript(ctx, &vm, "outer.js", `
			globalThis.after = false;
			Math.random();
			globalThis.after = true;
		`)
		if !errors.Is(err, wantCause) {
			t.Errorf("err = %v, want %v", err, wantCause)
		}
		if got := run(t, &vm, `after`); got != "false" {
			t.Errorf("after = %q, want false", got)
		}
	})
}

func TestValueOfDAGCancellation(t *testing.T) {
	var vm ekuma.VM
	node := []any{1, 2}
	for range 35 {
		node = []any{node, node}
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	wantCause := errors.New("cancel-dag")
	getDAG := vm.FuncOf("getDAG", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		cancel(wantCause)
		return node, nil
	})
	if err := vm.Global().Set(t.Context(), "getDAG", getDAG); err != nil {
		t.Fatal(err)
	}
	_, err := runScript(ctx, &vm, "dag.js", `getDAG()`)
	if !errors.Is(err, wantCause) {
		t.Errorf("err = %v, want %v", err, wantCause)
	}
}

func TestAtomicsWaitAsyncFIFOOnInterrupt(t *testing.T) {
	var vm ekuma.VM
	sabVal, err := runScript(t.Context(), &vm, "sab.js", `new SharedArrayBuffer(16)`)
	if err != nil {
		t.Fatal(err)
	}
	sab := sabVal.SharedDataBlock()
	if err := vm.Global().Set(t.Context(), "sab", sab); err != nil {
		t.Fatal(err)
	}
	var notifier ekuma.VM
	if err := notifier.Global().Set(t.Context(), "sab", sab); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	wantCause := errors.New("interrupt-microtask")

	interruptAndNotify := vm.FuncOf("interruptAndNotify", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		// Notify the second waiter while the first waiter's job is still queued, then cancel.
		if _, err := runScript(t.Context(), &notifier, "notify2.js", `Atomics.notify(new Int32Array(sab), 0, 1)`); err != nil {
			return nil, err
		}
		cancel(wantCause)
		return nil, nil
	})
	if err := vm.Global().Set(t.Context(), "interruptAndNotify", interruptAndNotify); err != nil {
		t.Fatal(err)
	}

	// Register two async waiters at index 0.
	run(t, &vm, `
		globalThis.order = [];
		const i32 = new Int32Array(sab);
		const w1 = Atomics.waitAsync(i32, 0, 0);
		const w2 = Atomics.waitAsync(i32, 0, 0);
		w1.value.then(v => order.push("w1:" + v));
		w2.value.then(v => order.push("w2:" + v));
	`)

	// Notify w1 first from another VM so w1 enters vm's mailbox.
	run(t, &notifier, `Atomics.notify(new Int32Array(sab), 0, 1)`)

	// Queue a microtask that runs before w1's resolve job, notifies w2, and interrupts vm.
	_, err = runScript(ctx, &vm, "interrupt.js", `
		Promise.resolve().then(() => {
			interruptAndNotify();
		});
	`)
	if !errors.Is(err, wantCause) {
		t.Fatalf("err = %v, want %v", err, wantCause)
	}

	// Drain remaining jobs and verify w1 still resolves before w2.
	if _, err := vm.AwaitJobs(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := run(t, &vm, `order.join(",")`)
	if got != "w1:ok,w2:ok" {
		t.Errorf("order = %q, want %q", got, "w1:ok,w2:ok")
	}
}

func TestAtomicsWaitCancelForwardsNotification(t *testing.T) {
	var vm1, vm2, notifier ekuma.VM
	vm1.SetCanBlock(true)
	vm2.SetCanBlock(true)
	sabVal, err := runScript(t.Context(), &notifier, "sab.js", `new SharedArrayBuffer(16)`)
	if err != nil {
		t.Fatal(err)
	}
	sab := sabVal.SharedDataBlock()
	for _, vm := range []*ekuma.VM{&vm1, &vm2, &notifier} {
		if err := vm.Global().Set(t.Context(), "sab", sab); err != nil {
			t.Fatal(err)
		}
	}

	for range 20 {
		ctx1, cancel1 := context.WithCancel(t.Context())
		ctx2, cancel2 := context.WithTimeout(t.Context(), 5*time.Second)

		err1Ch := make(chan error, 1)
		res2Ch := make(chan string, 1)
		err2Ch := make(chan error, 1)

		go func() {
			_, err := runScript(ctx1, &vm1, "w1.js", `Atomics.wait(new Int32Array(sab), 0, 0)`)
			err1Ch <- err
		}()
		// Give vm1 a moment to enqueue first, then start vm2.
		time.Sleep(time.Millisecond)
		go func() {
			v, err := runScript(ctx2, &vm2, "w2.js", `Atomics.wait(new Int32Array(sab), 0, 0)`)
			if err != nil {
				err2Ch <- err
				return
			}
			res2Ch <- v.String()
		}()
		time.Sleep(2 * time.Millisecond)

		// Race cancelling vm1 against notifying 1 waiter.
		go cancel1()
		notified := run(t, &notifier, `Atomics.notify(new Int32Array(sab), 0, 1)`)

		err1 := <-err1Ch
		cancel1()
		if err1 == nil {
			// vm1 consumed the notification cleanly; wake vm2 so the iteration finishes.
			run(t, &notifier, `Atomics.notify(new Int32Array(sab), 0, 1)`)
		} else if notified == "0" {
			// Neither was waiting yet; wake vm2 if needed.
			run(t, &notifier, `Atomics.notify(new Int32Array(sab), 0, 1)`)
		}

		select {
		case res2 := <-res2Ch:
			if res2 != "ok" {
				t.Errorf("vm2 result = %q, want ok", res2)
			}
		case err2 := <-err2Ch:
			t.Errorf("vm2 failed (notification lost?): %v", err2)
		}
		cancel2()
	}
}
