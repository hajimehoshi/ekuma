// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma"
)

func TestReentrantRunAfterFuncDeduplicationAndCancellation(t *testing.T) {
	vm := &ekuma.VM{}
	cancelCause := errors.New("cancelled")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)

	if err := vm.Global().Set(ctx, "reenter", vm.FuncOf("reenter", func(c context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
		n := int(args[0].Float())
		if n == 0 {
			cancel(cancelCause)
			_, err := evalScript(c, vm, `for (let i = 0; i < 1e7; i++) {}`)
			return nil, err
		}
		_, err := evalScript(c, vm, `reenter(`+strings.Repeat("1+", n-1)+`0)`)
		return nil, err
	})); err != nil {
		t.Fatal(err)
	}

	_, err := evalScript(ctx, vm, `reenter(4)`)
	if !errors.Is(err, cancelCause) {
		t.Errorf("reentrant cancellation err = %v, want %v", err, cancelCause)
	}
}

func TestDeepValueOfCycleDetection(t *testing.T) {
	vm := &ekuma.VM{}

	// Deep non-cyclic chain (> 32 depth) of maps and slices.
	var node any = 42
	for i := range 60 {
		if i%2 == 0 {
			node = []any{node}
		} else {
			node = map[string]any{"next": node}
		}
	}
	v := vm.ValueOf(node)
	if v.Type() != ekuma.TypeObject {
		t.Fatal("expected deep ValueOf to return an object")
	}

	// Deep cyclic map (> 32 depth).
	rootMap := map[string]any{}
	curMap := rootMap
	for range 40 {
		next := map[string]any{}
		curMap["next"] = next
		curMap = next
	}
	curMap["cycle"] = rootMap
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		_ = vm.ValueOf(rootMap)
	}()
	if !panicked {
		t.Error("expected deep cyclic map to panic")
	}

	// Deep cyclic slice (> 32 depth).
	rootSlice := make([]any, 1)
	curSlice := rootSlice
	for range 40 {
		next := make([]any, 1)
		curSlice[0] = next
		curSlice = next
	}
	curSlice[0] = rootSlice
	panicked = false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		_ = vm.ValueOf(rootSlice)
	}()
	if !panicked {
		t.Error("expected deep cyclic slice to panic")
	}
}
