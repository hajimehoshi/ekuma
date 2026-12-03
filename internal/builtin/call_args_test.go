// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func evalTestScript(t *testing.T, cx *engine.ExecutionContext, name, src string) storage.Value {
	t.Helper()
	s, err := cx.ParseScript(name, wtf8.String(src))
	if err != nil {
		t.Fatalf("ParseScript(%s): %v", name, err)
	}
	v, _, err := s.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation(%s): %v", name, err)
	}
	return v
}

func TestMaxCallArgsFastPaths(t *testing.T) {
	cx, host := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	other := host.CreateRealm(builtin.Install)
	if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("other"), other.GlobalObject()); err != nil {
		t.Fatal(err)
	}

	// Build one packed dense array of length (1 << 24) + 1 (~64 MiB int32) and one of
	// length 1 << 24 (~64 MiB int32) and reuse them across all subcases.
	evalTestScript(t, cx, "setup.js", `
		const LIMIT = 1 << 24;
		const big = new Array(LIMIT + 1).fill(0);
		const atLimit = new Array(LIMIT).fill(0);
		let called = 0;
		function target() { called++; return arguments.length; }
		class Base { constructor() { called++; } }
		class Sub extends Base {
			constructor(mode) {
				if (mode === "single") {
					super(...big);
				} else {
					super(1, ...big);
				}
			}
		}

		function assertTooMany(name, fn, expectedRangeError = RangeError) {
			let caught = null;
			try {
				fn();
			} catch (e) {
				caught = e;
			}
			if (!(caught instanceof expectedRangeError)) {
				throw new Error(name + ": expected RangeError, got " + caught);
			}
			if (caught.message !== "too many arguments") {
				throw new Error(name + ": expected 'too many arguments', got " + JSON.stringify(caught.message));
			}
		}
	`)

	evalTestScript(t, cx, "cases.js", `
		assertTooMany("Function.prototype.apply", () => target.apply(null, big));
		assertTooMany("Reflect.apply", () => Reflect.apply(target, null, big));
		assertTooMany("Reflect.construct", () => Reflect.construct(Base, big));

		assertTooMany("tail Function.prototype.apply", () => {
			return (function() { "use strict"; return target.apply(null, big); })();
		});
		assertTooMany("cross-realm tail Function.prototype.apply", () => {
			return (function() { "use strict"; return other.Function.prototype.apply.call(target, null, big); })();
		}, other.RangeError);

		assertTooMany("tail Reflect.apply", () => {
			return (function() { "use strict"; return Reflect.apply(target, null, big); })();
		});
		assertTooMany("cross-realm tail Reflect.apply", () => {
			return (function() { "use strict"; return other.Reflect.apply(target, null, big); })();
		}, other.RangeError);

		assertTooMany("OpCallSpread single", () => target(...big));
		assertTooMany("OpCallSpread multi", () => target(1, ...big));
		assertTooMany("OpCallSpread push past limit", () => target(...atLimit, 1));
		assertTooMany("OpNewSpread single", () => new Base(...big));
		assertTooMany("OpNewSpread multi", () => new Base(1, ...big));
		assertTooMany("OpSuperSpread single", () => new Sub("single"));
		assertTooMany("OpSuperSpread multi", () => new Sub("multi"));
		assertTooMany("OpTailCallSpread single", () => {
			return (function() { "use strict"; return target(...big); })();
		});
		assertTooMany("OpTailCallSpread multi", () => {
			return (function() { "use strict"; return target(1, ...big); })();
		});
		assertTooMany("OpCallEvalSpread", () => eval(...big));
		assertTooMany("OpTailCallEvalSpread", () => {
			return (function() { "use strict"; return eval(...big); })();
		});
		assertTooMany("forward spread with custom arguments iterator", () => {
			function fwd() {
				arguments[Symbol.iterator] = function() {
					return big[Symbol.iterator]();
				};
				return target(...arguments);
			}
			return fwd();
		});

		// Incremental limit check on an infinite generator must throw on the first
		// element past LIMIT and close the iterator.
		let yielded = 0;
		let closed = false;
		function* inf() {
			try {
				while (true) {
					yielded++;
					yield 1;
				}
			} finally {
				closed = true;
			}
		}
		assertTooMany("incremental generator spread", () => target(...atLimit, ...inf()));
		if (yielded !== 1 || !closed) {
			throw new Error("generator state: yielded=" + yielded + " closed=" + closed);
		}

		// Array literal spreads are not restricted by MaxCallArgs.
		const lit = [...big];
		if (lit.length !== LIMIT + 1) {
			throw new Error("array literal length = " + lit.length);
		}

		if (called !== 0) {
			throw new Error("target/constructor was called " + called + " times");
		}
	`)
}
