// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Annex B block-level function declarations named arguments assign to the outer arguments binding unless blocked by a formal parameter or lexical conflict"
flags: [noStrict]
---*/

// Basic sloppy block function replaces the implicit arguments binding when executed,
// for simple, named, and rest parameters.
(function() {
	assert.sameValue(arguments.toString(), "[object Arguments]");
	{
		assert.sameValue(arguments(), "simple");
		function arguments() { return "simple"; }
		assert.sameValue(arguments(), "simple");
	}
	assert.sameValue(typeof arguments, "function");
	assert.sameValue(arguments(), "simple");
})();

(function(x) {
	assert.sameValue(arguments[0], 7);
	{
		function arguments() { return "named"; }
	}
	assert.sameValue(arguments(), "named");
})(7);

(function(..._) {
	assert.sameValue(arguments.toString(), "[object Arguments]");
	{
		function arguments() { return "rest"; }
	}
	assert.sameValue(arguments(), "rest");
})(1, 2);

// Unexecuted branch preserves the implicit arguments object.
(function() {
	if (false) {
		function arguments() { return "unexecuted"; }
	}
	assert.sameValue(arguments.toString(), "[object Arguments]");
})();

// Formal parameter named arguments suppresses the assignment.
(function(arguments) {
	{
		function arguments() { return "blocked"; }
	}
	assert.sameValue(arguments, 42);
})(42);

(function(arguments = 42) {
	{
		function arguments() { return "blocked"; }
	}
	assert.sameValue(arguments, 42);
})();

(function({arguments}) {
	{
		function arguments() { return "blocked"; }
	}
	assert.sameValue(arguments, 42);
})({arguments: 42});

// Lexical conflicts suppress the assignment; a simple catch parameter does not.
(function() {
	let arguments = 1;
	{
		function arguments() { return "blocked"; }
	}
	assert.sameValue(arguments, 1);
})();

(function() {
	{
		let arguments = 1;
		{
			function arguments() { return "blocked"; }
		}
		assert.sameValue(arguments, 1);
	}
	assert.sameValue(arguments.toString(), "[object Arguments]");
})();

(function() {
	try {
		throw {arguments: 1};
	} catch ({arguments}) {
		{
			function arguments() { return "blocked"; }
		}
		assert.sameValue(arguments, 1);
	}
	assert.sameValue(arguments.toString(), "[object Arguments]");
})();

(function() {
	try {
		throw 1;
	} catch (arguments) {
		{
			function arguments() { return "simple-catch"; }
		}
		assert.sameValue(arguments, 1);
	}
	assert.sameValue(arguments(), "simple-catch");
})();

// Parameter expressions: body var scope starts with the arguments object while
// parameter-scope closures keep their own binding.
(function(a = () => typeof arguments) {
	var before = typeof arguments;
	{
		function arguments() { return "param-expr"; }
	}
	assert.sameValue(a(), "object");
	assert.sameValue(before, "object");
	assert.sameValue(arguments(), "param-expr");
})();

(function(a = 0) {
	if (false) {
		function arguments() { return "unexecuted"; }
	}
	assert.sameValue(typeof arguments, "object");
})();

(function(a = 0) {
	let g = () => arguments;
	assert.sameValue(typeof g(), "object");
	{
		function arguments() { return "captured-param-expr"; }
	}
	assert.sameValue(g()(), "captured-param-expr");
})();

// Captured arguments without parameter expressions sees the update.
(function() {
	let g = () => arguments;
	assert.sameValue(typeof g(), "object");
	{
		function arguments() { return "captured"; }
	}
	assert.sameValue(g()(), "captured");
})();

// Direct eval with lazy arguments (no direct reference to arguments outside the block).
(function() {
	{
		function arguments() { return "eval-after"; }
	}
	assert.sameValue(eval("typeof arguments"), "function");
	assert.sameValue(eval("arguments()"), "eval-after");
})();

(function() {
	if (false) {
		function arguments() { return "eval-unexecuted"; }
	}
	assert.sameValue(eval("typeof arguments"), "object");
})();

(function(a = 0) {
	{
		function arguments() { return "eval-param-expr"; }
	}
	assert.sameValue(eval("arguments()"), "eval-param-expr");
})();

// Arrow function hoists into its own var scope without overwriting outer arguments.
(function() {
	var arrow = () => {
		var before = typeof arguments;
		{
			function arguments() { return "arrow"; }
		}
		return before + "," + arguments();
	};
	assert.sameValue(arrow(), "undefined,arrow");
	assert.sameValue(arguments.toString(), "[object Arguments]");
})();
