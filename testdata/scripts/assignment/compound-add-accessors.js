// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "compound property/index add handles tail-calling, generator, and throwing accessors"
---*/

// 1. Tail-calling getter and generator getter.
(function() {
	"use strict";
	function tailTarget() { return 10; }
	var stored = 0;
	var o = {
		get x() { return tailTarget(); },
		set x(v) { stored = v; }
	};
	var d = 5;
	o.x += d;
	assert.sameValue(stored, 15);

	var genStored = "";
	var og = {
		get x() { return (function*() {})(); },
		set x(v) { genStored = v; }
	};
	var suf = "!";
	og.x += suf;
	assert.sameValue(genStored, "[object Generator]!");
})();

// 2. Getter and setter throws propagate from compound add.
(function() {
	var d = 1;
	var k = "x";
	var oGet = {
		get x() { throw new Error("boom-get"); },
		set x(v) {}
	};
	var oSet = {
		get x() { return 1; },
		set x(v) { throw new Error("boom-set"); }
	};
	var caught = [];
	try { oGet.x += d; } catch (e) { caught.push(e.message); }
	try { oSet.x += d; } catch (e) { caught.push(e.message); }
	try { oGet[k] += d; } catch (e) { caught.push(e.message); }
	try { oSet[k] += d; } catch (e) { caught.push(e.message); }
	assert.compareArray(caught, ["boom-get", "boom-set", "boom-get", "boom-set"]);
})();
