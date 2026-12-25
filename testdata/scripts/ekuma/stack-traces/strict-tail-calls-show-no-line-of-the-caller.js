// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "the stack trace and the caller of code that a strict tail call runs leave out the function that made the call"
flags: [noStrict]
---*/

// .stack and .caller during tail-call Function.prototype.apply argument getter.
{
	let seenStack, seenCaller, seenDirectCaller;
	function noop(x) { return x; }
	function sloppyHelper() {
		seenStack = new Error().stack;
		seenCaller = sloppyHelper.caller;
		return 42;
	}
	function directGetter() {
		seenDirectCaller = directGetter.caller;
		return 99;
	}
	function strictTailApply() {
		"use strict";
		return noop.apply(null, {
			length: 1,
			get 0() { return sloppyHelper(); },
		});
	}
	function strictTailApplyDirect() {
		"use strict";
		return noop.apply(null, Object.defineProperty({ length: 1 }, 0, { get: directGetter }));
	}
	function sloppyOuter() {
		const a = strictTailApply();
		const b = strictTailApplyDirect();
		return a + b;
	}
	assert.sameValue(sloppyOuter(), 141, "tail apply result");
	assert.sameValue(seenStack.includes("strictTailApply"), false, "tail apply stack omits strictTailApply: " + seenStack);
	assert.sameValue(seenStack.includes("sloppyOuter"), true, "tail apply stack includes sloppyOuter: " + seenStack);
	assert.sameValue(seenDirectCaller, sloppyOuter, "directGetter.caller is sloppyOuter");
	// Because get 0() is strict and tail-calls sloppyHelper(), its frame is also popped,
	// so sloppyHelper.caller is sloppyOuter as well.
	assert.sameValue(seenCaller, sloppyOuter, "sloppyHelper tail-called from strict getter sees sloppyOuter");
}

// .stack and .caller when the argument getter is a sloppy ordinary function.
{
	let seenGetterCaller, seenStack;
	function noop(x) { return x; }
	function makeArgObj() {
		return Object.defineProperty({ length: 1 }, 0, {
			get: function sloppyGetter() {
				seenGetterCaller = sloppyGetter.caller;
				seenStack = new Error().stack;
				return 7;
			},
		});
	}
	function strictTailApplyObj(obj) {
		"use strict";
		return noop.apply(null, obj);
	}
	function strictTailReflectObj(obj) {
		"use strict";
		return Reflect.apply(noop, null, obj);
	}
	function sloppyOuterApply() {
		return strictTailApplyObj(makeArgObj());
	}
	function sloppyOuterReflect() {
		return strictTailReflectObj(makeArgObj());
	}
	assert.sameValue(sloppyOuterApply(), 7, "sloppy getter apply result");
	assert.sameValue(seenGetterCaller, sloppyOuterApply, "apply getter.caller === sloppyOuterApply");
	assert.sameValue(seenStack.includes("strictTailApplyObj"), false, "apply getter stack omits strictTailApplyObj");
	assert.sameValue(seenStack.includes("sloppyOuterApply"), true, "apply getter stack includes sloppyOuterApply");

	seenGetterCaller = null;
	seenStack = "";
	assert.sameValue(sloppyOuterReflect(), 7, "sloppy getter Reflect.apply result");
	assert.sameValue(seenGetterCaller, sloppyOuterReflect, "Reflect.apply getter.caller === sloppyOuterReflect");
	assert.sameValue(seenStack.includes("strictTailReflectObj"), false, "Reflect.apply getter stack omits strictTailReflectObj");
	assert.sameValue(seenStack.includes("sloppyOuterReflect"), true, "Reflect.apply getter stack includes sloppyOuterReflect");
}

// .stack and .caller during tail-call Proxy get trap lookup.
{
	let seenTrapStack, seenTrapCaller;
	function getTrap(t, prop) {
		if (prop === "apply") {
			seenTrapStack = new Error().stack;
			seenTrapCaller = getTrap.caller;
		}
		return undefined;
	}
	const handler = new Proxy({}, { get: getTrap });
	const p = new Proxy(function(x) { return x + 1; }, handler);
	function strictTailProxy() {
		"use strict";
		return p(10);
	}
	function sloppyOuterProxy() {
		return strictTailProxy();
	}
	assert.sameValue(sloppyOuterProxy(), 11, "tail proxy result");
	assert.sameValue(seenTrapStack.includes("strictTailProxy"), false, "proxy get trap stack omits strictTailProxy: " + seenTrapStack);
	assert.sameValue(seenTrapStack.includes("sloppyOuterProxy"), true, "proxy get trap stack includes sloppyOuterProxy: " + seenTrapStack);
	assert.sameValue(seenTrapCaller, sloppyOuterProxy, "proxy get trap caller === sloppyOuterProxy");
}

// Tail-recursing through a Proxy whose get trap runs JS inspecting "apply"
// reuses the frame (constant stack depth and > maxFrames iterations).
{
	let depthAtStart = -1;
	let depthAtMid = -1;
	let step = 0;
	const handler = new Proxy({}, {
		get(t, prop) {
			if (prop === "apply") {
				step++;
				if (step === 2) {
					depthAtStart = new Error().stack.split("\n").length;
				} else if (step === 50) {
					depthAtMid = new Error().stack.split("\n").length;
				}
				return function(target, thisArg, args) {
					"use strict";
					return args[0] <= 0 ? "OK" : pRec(args[0] - 1);
				};
			}
			return undefined;
		},
	});
	const pRec = new Proxy(function() {}, handler);
	assert.sameValue(pRec(12000), "OK", "deep tail recursion through Proxy with get trap");
	assert.sameValue(depthAtMid, depthAtStart, "proxy get trap stack depth stayed constant");
}

// Tail-calling a non-callable value still includes the tail caller in the stack trace
// (EvaluateCall step 6 throws before PrepareForTailCall).
{
	function strictBadCallee(x) {
		"use strict";
		return x();
	}
	let stack = "";
	try {
		strictBadCallee(123);
	} catch (e) {
		stack = e.stack;
	}
	assert.sameValue(stack.includes("strictBadCallee"), true, "non-callable tail call keeps strictBadCallee: " + stack);
}

// Tail-calling a native function omits the strict tail-calling frame.
{
	function strictTailError() {
		"use strict";
		return Error("native-tail");
	}
	function outerNative() {
		return strictTailError();
	}
	const err = outerNative();
	assert.sameValue(err.stack.includes("strictTailError"), false, "native tail call omits strictTailError: " + err.stack);
	assert.sameValue(err.stack.includes("outerNative"), true, "native tail call includes outerNative: " + err.stack);
}
