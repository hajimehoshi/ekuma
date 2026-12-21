// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Computed field and auto-accessor initializers keep their frame and hide the sloppy caller"
flags: [noStrict]
---*/

function probe() {
	assert.sameValue(probe.caller, null);
	const stack = new Error().stack;
	const start = stack.indexOf("probe");
	const end = stack.indexOf("sloppyCaller");
	assert.sameValue(start >= 0, true);
	assert.sameValue(end > start, true);
	assert.sameValue(stack.slice(start, end).split("\n").length >= 3, true);
	return 1;
}

function sloppyCaller() {
	const key = "x" + "";
	class Instance { [key] = probe(); }
	class Static { static [key] = probe(); }
	class Accessor { accessor [key] = probe(); }
	class StaticAccessor { static accessor [key] = probe(); }
	assert.sameValue(new Instance().x, 1);
	assert.sameValue(Static.x, 1);
	assert.sameValue(new Accessor().x, 1);
	assert.sameValue(StaticAccessor.x, 1);
}
sloppyCaller();
