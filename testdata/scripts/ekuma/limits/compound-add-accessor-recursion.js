// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "compound property/index add super-instructions run getters and setters on the JS frame stack"
---*/

var depth = 500;
var step = 1;

// 1. Named getter recursion: o.x += step
(function() {
	var rem = depth;
	var o = {
		get x() {
			if (rem > 0) {
				rem--;
				o.x += step;
			}
			return 1;
		},
		set x(v) {}
	};
	o.x += step;
	assert.sameValue(rem, 0);
})();

// 2. Named setter recursion: o.x += step
(function() {
	var rem = depth;
	var last = 0;
	var o = {
		get x() { return 1; },
		set x(v) {
			last = v;
			if (rem > 0) {
				rem--;
				o.x += step;
			}
		}
	};
	o.x += step;
	assert.sameValue(rem, 0);
	assert.sameValue(last, 2);
})();

// 3. Integer index getter recursion: o[0] += step
(function() {
	var rem = depth;
	var o = {};
	Object.defineProperty(o, 0, {
		get() {
			if (rem > 0) {
				rem--;
				o[0] += step;
			}
			return 1;
		},
		set(v) {}
	});
	o[0] += step;
	assert.sameValue(rem, 0);
})();

// 4. Computed string property getter recursion: o[k] += step
(function() {
	var rem = depth;
	var k = "prop";
	var o = {
		get prop() {
			if (rem > 0) {
				rem--;
				o[k] += step;
			}
			return 1;
		},
		set prop(v) {}
	};
	o[k] += step;
	assert.sameValue(rem, 0);
})();

// 5. Computed non-index string property setter recursion: o[k] += step
(function() {
	var rem = depth;
	var k = "prop";
	var last = 0;
	var o = {
		get prop() { return 1; },
		set prop(v) {
			last = v;
			if (rem > 0) {
				rem--;
				o[k] += step;
			}
		}
	};
	o[k] += step;
	assert.sameValue(rem, 0);
	assert.sameValue(last, 2);
})();

// 6. Computed symbol property getter and setter recursion: o[sym] += step
(function() {
	var sym = Symbol("s");
	var remGet = depth;
	var og = {};
	Object.defineProperty(og, sym, {
		get() {
			if (remGet > 0) {
				remGet--;
				og[sym] += step;
			}
			return 1;
		},
		set(v) {}
	});
	og[sym] += step;
	assert.sameValue(remGet, 0);

	var remSet = depth;
	var last = 0;
	var os = {};
	Object.defineProperty(os, sym, {
		get() { return 1; },
		set(v) {
			last = v;
			if (remSet > 0) {
				remSet--;
				os[sym] += step;
			}
		}
	});
	os[sym] += step;
	assert.sameValue(remSet, 0);
	assert.sameValue(last, 2);
})();
