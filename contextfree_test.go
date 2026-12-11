// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hajimehoshi/ekuma"
)

const deepFunctionProtoScript = `
	let p = Object.prototype;
	for (let i = 0; i < 66000; i++) {
		p = Object.create(p);
	}
	Object.setPrototypeOf(Function.prototype, p);
`

func TestContextFreeLazyBinaryInitDeepFunctionProto(t *testing.T) {
	// Produce a SharedDataBlock from a separate VM so target VMs keep FamilyBinary uninitialized.
	var srcVM ekuma.VM
	sabVal, err := runScript(t.Context(), &srcVM, "sab", `new SharedArrayBuffer(16)`)
	if err != nil {
		t.Fatalf("create SharedArrayBuffer: %v", err)
	}
	sharedBlock := sabVal.SharedDataBlock()

	cases := []struct {
		name string
		call func(vm *ekuma.VM, r *ekuma.Realm) ekuma.Value
	}{
		{
			name: "VM.NewArrayBuffer",
			call: func(vm *ekuma.VM, _ *ekuma.Realm) ekuma.Value {
				return vm.NewArrayBuffer(make([]byte, 16))
			},
		},
		{
			name: "Realm.NewArrayBuffer",
			call: func(_ *ekuma.VM, r *ekuma.Realm) ekuma.Value {
				return r.NewArrayBuffer(make([]byte, 16))
			},
		},
		{
			name: "VM.ValueOf_SharedDataBlock",
			call: func(vm *ekuma.VM, _ *ekuma.Realm) ekuma.Value {
				return vm.ValueOf(sharedBlock)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/MeasureVMPoll_and_InterruptVM", func(t *testing.T) {
			var vm ekuma.VM
			r := vm.NewRealm()
			// Install deep prototype chain on Function.prototype before FamilyBinary initializes.
			for _, target := range []*ekuma.Realm{vm.InitialRealm(), r} {
				sc, err := target.ParseScript(t.Context(), "deep-proto.js", deepFunctionProtoScript)
				if err != nil {
					t.Fatalf("ParseScript: %v", err)
				}
				if _, err := sc.Evaluate(t.Context()); err != nil {
					t.Fatalf("Evaluate deep proto: %v", err)
				}
			}

			cause := errors.New("pending interrupt")
			ekuma.InterruptVM(&vm, cause)
			var got ekuma.Value
			polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
				got = tc.call(&vm, r)
			})
			if polls != 0 {
				t.Errorf("%s pollCount = %d, want 0", tc.name, polls)
			}
			if got.Type() != ekuma.TypeObject {
				t.Errorf("%s type = %v, want TypeObject", tc.name, got.Type())
			}
		})

		t.Run(tc.name+"/canceled_callback", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var vm ekuma.VM
				r := vm.NewRealm()
				for _, target := range []*ekuma.Realm{vm.InitialRealm(), r} {
					sc, err := target.ParseScript(t.Context(), "deep-proto.js", deepFunctionProtoScript)
					if err != nil {
						t.Fatalf("ParseScript: %v", err)
					}
					if _, err := sc.Evaluate(t.Context()); err != nil {
						t.Fatalf("Evaluate deep proto: %v", err)
					}
				}

				cause := errors.New("canceled inside callback")
				ctx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil)

				var gotType ekuma.Type
				var polls uint64
				cb := vm.FuncOf("trigger", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					cancel(cause)
					synctest.Wait()
					var v ekuma.Value
					polls, _ = ekuma.MeasureVMPoll(&vm, 0, func() {
						v = tc.call(&vm, r)
					})
					gotType = v.Type()
					return nil, nil
				})
				if err := vm.Global().Set(t.Context(), "trigger", cb); err != nil {
					t.Fatalf("Set trigger: %v", err)
				}

				_, err := runScript(ctx, &vm, "call-trigger.js", `try { trigger(); } catch (e) { "caught"; }`)
				if !errors.Is(err, cause) {
					t.Errorf("Evaluate err = %v, want %v", err, cause)
				}
				if polls != 0 {
					t.Errorf("%s inside canceled callback pollCount = %d, want 0", tc.name, polls)
				}
				if gotType != ekuma.TypeObject {
					t.Errorf("%s inside canceled callback type = %v, want TypeObject", tc.name, gotType)
				}
			})
		})
	}
}

func TestContextFreeAPIsNoPollUnderPendingInterrupt(t *testing.T) {
	var srcVM ekuma.VM
	sabVal, err := runScript(t.Context(), &srcVM, "sab", `new SharedArrayBuffer(8)`)
	if err != nil {
		t.Fatalf("create SharedArrayBuffer: %v", err)
	}
	sharedBlock := sabVal.SharedDataBlock()

	unboundScript, err := ekuma.ParseUnboundScript(t.Context(), "u.js", `1 + 2`)
	if err != nil {
		t.Fatalf("ParseUnboundScript: %v", err)
	}
	unboundModule, err := ekuma.ParseUnboundModule(t.Context(), "u.mjs", `export const x = 42;`)
	if err != nil {
		t.Fatalf("ParseUnboundModule: %v", err)
	}

	var vm ekuma.VM
	uint8Arr, err := runScript(t.Context(), &vm, "u8.js", `new Uint8Array(16)`)
	if err != nil {
		t.Fatalf("create Uint8Array: %v", err)
	}

	// Capture an unformatted thrown Error so ScriptError.Error exercises lazy stack formatting.
	_, thrownErr := runScript(t.Context(), &vm, "throw.js", `function boom() { throw new Error("kaboom"); } boom();`)
	scriptErr, ok := errors.AsType[*ekuma.ScriptError](thrownErr)
	if !ok || scriptErr == nil {
		t.Fatalf("expected *ScriptError, got %T (%v)", thrownErr, thrownErr)
	}

	// Build a nested slice and a map exercising array indices, named keys, __proto__, and colliding invalid UTF-8 keys.
	nestedSlice := make([]any, 256)
	for i := range nestedSlice {
		nestedSlice[i] = []any{i, "item-" + strconv.Itoa(i)}
	}
	testMap := map[string]any{
		"0":            "zero",
		"1":            1,
		"2":            2,
		"100000":       "sparse",
		"named":        "val",
		"__proto__":    "own-proto",
		"\x80":         "first",
		"\x81":         "second",
		"nested":       nestedSlice,
		"big":          new(big.Int).Lsh(big.NewInt(1), 200),
		"long":         strings.Repeat("a\xff", 40<<10),
		"sharedBuffer": sharedBlock,
	}

	var (
		mapVal       ekuma.Value
		realmVal     ekuma.Value
		vmPromise    ekuma.Value
		realmPromise ekuma.Value
		vmBuf        ekuma.Value
		realmBuf     ekuma.Value
		boundScript  *ekuma.Script
		boundModule  *ekuma.Module
		synthMod     *ekuma.Module
		defaultMod   *ekuma.Module
		strOut       string
		equalOut     bool
		copiedToJS   int
		copiedToGo   int
		errText      string
		promiseState ekuma.PromiseState
		valType      ekuma.Type
		setLocaleErr error
		r            *ekuma.Realm
	)

	cause := errors.New("pending interrupt")
	ekuma.InterruptVM(&vm, cause)
	polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
		mapVal = vm.ValueOf(testMap)
		r = vm.NewRealm()
		realmVal = r.ValueOf(map[string]any{
			"a": 1,
			"0": 2,
		})
		vmPromise, _ = vm.NewPromise()
		realmPromise, _ = r.NewPromise()
		vmBuf = vm.NewArrayBuffer(make([]byte, 16))
		realmBuf = r.NewArrayBuffer(make([]byte, 16))
		copiedToJS = ekuma.CopyBytesToJS(uint8Arr, []byte{1, 2, 3, 4})
		dst := make([]byte, 4)
		copiedToGo = ekuma.CopyBytesToGo(dst, uint8Arr)
		vm.DetachArrayBuffer(vmBuf)
		boundScript = vm.BindScript(unboundScript)
		_ = r.BindScript(unboundScript)
		boundModule = vm.BindModule(unboundModule)
		_ = r.BindModule(unboundModule)
		synthMod = vm.NewSyntheticModule("synth", map[string]ekuma.Value{
			"a": vm.ValueOf(1),
		})
		defaultMod = r.NewDefaultExportSyntheticModule("def", r.ValueOf(2))
		setLocaleErr = vm.SetLocale("en-US")
		vm.SetTimeZone(time.UTC)
		strOut = mapVal.String()
		equalOut = mapVal.Equal(mapVal)
		valType = mapVal.Type()
		promiseState, _ = vmPromise.PromiseState()
		_ = promiseState.String()
		_ = valType.String()
		_ = realmPromise.Type()
		_ = realmBuf.Type()
		_ = realmVal.Type()
		errText = scriptErr.Error()
	})

	if polls != 0 {
		t.Errorf("context-free APIs recorded %d polls, want 0", polls)
	}
	if setLocaleErr != nil {
		t.Errorf("SetLocale: %v", setLocaleErr)
	}
	if copiedToJS != 4 || copiedToGo != 4 {
		t.Errorf("CopyBytesToJS=%d CopyBytesToGo=%d, want 4 and 4", copiedToJS, copiedToGo)
	}
	if !equalOut || strOut == "" || errText == "" {
		t.Errorf("Equal=%v String=%q ScriptError.Error=%q", equalOut, strOut, errText)
	}
	if promiseState != ekuma.PromisePending {
		t.Errorf("PromiseState = %v, want PromisePending", promiseState)
	}
	if boundScript == nil || boundModule == nil || synthMod == nil || defaultMod == nil {
		t.Errorf("expected non-nil bound/synthetic script and modules")
	}

	// Verify map conversion semantics on the resulting JS object.
	if err := vm.Global().Set(t.Context(), "m", mapVal); err != nil {
		t.Fatalf("Set m: %v", err)
	}
	check, err := runScript(t.Context(), &vm, "check-map.js", `
		(() => {
			if (Object.getPrototypeOf(m) !== Object.prototype) return "proto";
			if (!Object.hasOwn(m, "__proto__")) return "hasOwn(__proto__)";
			if (m["__proto__"] !== "own-proto") return "__proto__=" + m["__proto__"];
			if (m[0] !== "zero") return "m[0]=" + m[0];
			if (m[1] !== 1) return "m[1]=" + m[1];
			if (m[2] !== 2) return "m[2]=" + m[2];
			if (m[100000] !== "sparse") return "m[100000]=" + m[100000];
			if (m.named !== "val") return "m.named=" + m.named;
			if (m["\uFFFD"] !== "second") return "m[FFFD]=" + m["\uFFFD"];
			if (m.nested.length !== 256) return "nested.length=" + m.nested.length;
			if (m.nested[255][1] !== "item-255") return "nested[255]=" + m.nested[255][1];
			if (!(m.sharedBuffer instanceof SharedArrayBuffer)) return "sharedBuffer";
			return "ok";
		})()
	`)
	if err != nil {
		t.Fatalf("check-map.js: %v", err)
	}
	if got := check.String(); got != "ok" {
		t.Errorf("map conversion semantics check = %q, want ok", got)
	}
}
