// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package nointl_test tests a program that does not import package intl, in a test binary of
// its own.
package nointl_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma"
)

// runScript parses src as a script of vm and evaluates it.
func runScript(vm *ekuma.VM, src string) (ekuma.Value, error) {
	s, err := vm.ParseScript(context.Background(), "test.js", src)
	if err != nil {
		return ekuma.Undefined, err
	}
	return s.Evaluate(context.Background())
}

func TestNoIntl(t *testing.T) {
	var vm ekuma.VM
	if err := vm.SetLocale("ja-JP"); err != nil {
		t.Fatal(err)
	}
	v, err := runScript(&vm, `"Intl" in globalThis`)
	if err != nil {
		t.Fatal(err)
	}
	if v.Bool() {
		t.Error("Intl is defined without package intl")
	}
}

func TestToLocaleStringWithoutIntl(t *testing.T) {
	var vm ekuma.VM
	v, err := runScript(&vm, `(1234.5).toLocaleString("de") + " " + (12345n).toLocaleString("de")`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v.String(), "1234.5 12345"; got != want {
		t.Errorf("toLocaleString: got %q, want %q", got, want)
	}
}

func TestArrayToLocaleStringCallsJoinWithoutIntl(t *testing.T) {
	var vm ekuma.VM
	v, err := runScript(&vm, `
		const element = {
			toLocaleString() { return array; },
			toString() { return "element"; }
		};
		const array = [element];
		array.toLocaleString();
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v.String(), "element"; got != want {
		t.Errorf("array.toLocaleString() = %q, want %q", got, want)
	}
}

func TestDateAndTemporalToLocaleStringWithoutIntl(t *testing.T) {
	var vm ekuma.VM
	vm.SetTimeZone(time.UTC)
	v, err := runScript(&vm, `new Date(0).toLocaleString("de") + " " + new Temporal.PlainDate(2024, 3, 1).toLocaleString("de")`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v.String(), "1/1/1970, 12:00:00 AM 2024-03-01"; got != want {
		t.Errorf("toLocaleString: got %q, want %q", got, want)
	}
}

func TestStringLocaleMethodsWithoutIntl(t *testing.T) {
	var vm ekuma.VM
	// Without Intl, localeCompare compares code units after NFC, and the case mappings
	// ignore the locales.
	v, err := runScript(&vm, `["a".localeCompare("B"), "ö".localeCompare("ö"), "i".toLocaleUpperCase("tr"), [1234.5].toLocaleString("de")].join(" ")`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v.String(), "1 0 I 1234.5"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestCrossRealmJoinCycleWithoutIntl(t *testing.T) {
	var vm ekuma.VM
	r1 := vm.NewRealm()
	r2 := vm.NewRealm()
	if err := vm.Global().Set(t.Context(), "r1", r1.Global()); err != nil {
		t.Fatal(err)
	}
	if err := vm.Global().Set(t.Context(), "r2", r2.Global()); err != nil {
		t.Fatal(err)
	}

	v, err := runScript(&vm, `
		const a = [null, "x"];
		a[0] = a;
		Object.setPrototypeOf(a, r2.Array.prototype);

		if (r1.Array.prototype.join.call(a) !== ",x") {
			throw new Error("join: " + r1.Array.prototype.join.call(a));
		}
		if (r1.Array.prototype.toLocaleString.call(a) !== ",x") {
			throw new Error("toLocaleString: " + r1.Array.prototype.toLocaleString.call(a));
		}

		// TypedArray.prototype.toLocaleString re-entering a cyclic array in another realm.
		const ta = new r1.Uint8Array([1, 2]);
		const cyc = [ta, "end"];
		Object.setPrototypeOf(cyc, r2.Array.prototype);
		r1.Number.prototype.toLocaleString = function () {
			if (this.valueOf() === 1) {
				return r2.Array.prototype.toLocaleString.call(cyc);
			}
			return "two";
		};
		if (r1.Array.prototype.toLocaleString.call(cyc) !== ",two,end") {
			throw new Error("typedarray toLocaleString: " + r1.Array.prototype.toLocaleString.call(cyc));
		}

		// Exception during cross-realm cyclic join/toLocaleString unwinds active guards.
		let shouldThrow = true;
		const bomb = {
			toString() {
				if (shouldThrow) throw new Error("boom-join");
				return "ok";
			},
			toLocaleString() {
				if (shouldThrow) throw new Error("boom-locale");
				return "ok-locale";
			},
		};
		const outer = [null, "z"];
		const inner = [outer, bomb];
		outer[0] = inner;
		Object.setPrototypeOf(outer, r1.Array.prototype);
		Object.setPrototypeOf(inner, r2.Array.prototype);

		let threw = false;
		try {
			r1.Array.prototype.join.call(outer);
		} catch (e) {
			threw = e.message === "boom-join";
		}
		if (!threw) throw new Error("expected boom-join");
		shouldThrow = false;
		if (r1.Array.prototype.join.call(outer) !== ",ok,z") {
			throw new Error("join after throw: " + r1.Array.prototype.join.call(outer));
		}

		shouldThrow = true;
		threw = false;
		try {
			r1.Array.prototype.toLocaleString.call(outer);
		} catch (e) {
			threw = e.message === "boom-locale";
		}
		if (!threw) throw new Error("expected boom-locale");
		shouldThrow = false;
		if (r1.Array.prototype.toLocaleString.call(outer) !== ",ok-locale,z") {
			throw new Error("toLocaleString after throw: " + r1.Array.prototype.toLocaleString.call(outer));
		}

		"ok";
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got := v.String(); got != "ok" {
		t.Fatalf("got %q, want ok", got)
	}

	// Interruption during a cross-realm cyclic join unwinds active guards.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := vm.Global().Set(t.Context(), "cancelNow", vm.FuncOf("cancelNow", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		cancel()
		return nil, nil
	})); err != nil {
		t.Fatal(err)
	}
	if _, err := runScript(&vm, `
		var interruptMode = true;
		var arr = [null, {
			toString() {
				if (interruptMode) {
					cancelNow();
					for (;;) {}
				}
				return "after";
			},
			toLocaleString() {
				if (interruptMode) {
					cancelNow();
					for (;;) {}
				}
				return "after-locale";
			},
		}];
		arr[0] = arr;
		Object.setPrototypeOf(arr, r2.Array.prototype);
	`); err != nil {
		t.Fatal(err)
	}
	s, err := vm.ParseScript(t.Context(), "interrupt-join.js", `r1.Array.prototype.join.call(arr)`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Evaluate(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted join: got %v, want context.Canceled", err)
	}

	ctx2, cancel2 := context.WithCancel(t.Context())
	defer cancel2()
	if err := vm.Global().Set(t.Context(), "cancelNow", vm.FuncOf("cancelNow", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		cancel2()
		return nil, nil
	})); err != nil {
		t.Fatal(err)
	}
	s2, err := vm.ParseScript(t.Context(), "interrupt-locale.js", `r1.Array.prototype.toLocaleString.call(arr)`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Evaluate(ctx2); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted toLocaleString: got %v, want context.Canceled", err)
	}

	v, err = runScript(&vm, `
		interruptMode = false;
		r1.Array.prototype.join.call(arr) + "|" + r1.Array.prototype.toLocaleString.call(arr);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v.String(), ",after|,after-locale"; got != want {
		t.Errorf("after interruption: got %q, want %q", got, want)
	}
}

func TestTypedArrayToLocaleStringCycleWithoutIntl(t *testing.T) {
	var vm ekuma.VM
	v, err := runScript(&vm, `
		const ta = new Uint8Array([1, 2]);
		const orig = Number.prototype.toLocaleString;
		let throwOnce = false;
		Number.prototype.toLocaleString = function () {
			if (throwOnce) {
				throwOnce = false;
				throw new Error("boom");
			}
			if (this.valueOf() === 1) {
				return ta.toLocaleString();
			}
			return "two";
		};
		try {
			const first = ta.toLocaleString();
			throwOnce = true;
			let threw = false;
			try {
				ta.toLocaleString();
			} catch (e) {
				threw = e.message === "boom";
			}
			if (!threw) {
				throw new Error("expected throw");
			}
			const second = ta.toLocaleString();
			first + "|" + second;
		} finally {
			Number.prototype.toLocaleString = orig;
		}
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v.String(), ",two|,two"; got != want {
		t.Errorf("direct cyclic TypedArray.prototype.toLocaleString = %q, want %q", got, want)
	}
}
