// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestTypedArrayStoreAtInterrupt(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	cause := errors.New("storeat-stop")
	stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
		cx.Interrupt(cause)
		return storage.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("stop"), stop); err != nil {
		t.Fatal(err)
	}

	// Interrupt on the final element yielded by the iterable so iteration completes and only the
	// storeAt loop runs while interrupted.
	n := 2 * storage.PollInterval
	src := fmt.Sprintf(`
		const n = %d;
		const iter = {
			[Symbol.iterator]() {
				let i = 0;
				return {
					next() {
						if (i >= n) return { done: true, value: undefined };
						const v = BigInt(i++);
						if (i === n) stop();
						return { done: false, value: v };
					}
				};
			}
		};
		new BigInt64Array(iter);
	`, n)
	script, err := cx.ParseScript("storeat_interrupt.js", wtf8.String(src), nil)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	_, _, err = script.ScriptEvaluation()
	if !errors.Is(err, cause) {
		t.Errorf("new BigInt64Array(iter) error = %v, want %v", err, cause)
	}
}

func TestObjectGroupByInterrupt(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	cause := errors.New("groupby-stop")
	stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
		cx.Interrupt(cause)
		return storage.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("stop"), stop); err != nil {
		t.Fatal(err)
	}

	// Interrupt on the final callback invocation so groupBy finishes and only the result-object
	// property definition loop runs while interrupted.
	n := 2 * storage.PollInterval
	src := fmt.Sprintf(`
		const n = %d;
		const arr = new Array(n);
		for (let i = 0; i < n; i++) arr[i] = i;
		Object.groupBy(arr, (v, i) => {
			if (i === n - 1) stop();
			return "k" + i;
		});
	`, n)
	script, err := cx.ParseScript("groupby_interrupt.js", wtf8.String(src), nil)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	_, _, err = script.ScriptEvaluation()
	if !errors.Is(err, cause) {
		t.Errorf("Object.groupBy error = %v, want %v", err, cause)
	}
}
