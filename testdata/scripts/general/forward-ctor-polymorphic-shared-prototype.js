// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Polymorphic new sites with ForwardCtor constructors sharing a prototype dispatch to the right method"
---*/

function initA(v) { this.a = v; }
function initB(v) { this.b = v; }
const proto = { initA, initB };

function C1() { var m = this.initA; m.apply(this, arguments); }
function C2() { var m = this.initB; m.apply(this, arguments); }
C1.prototype = proto;
C2.prototype = proto;

function make(C, v) { return new C(v); }

assert.sameValue(
	JSON.stringify([make(C1, 1), make(C2, 2), make(C1, 3), make(C2, 4)]),
	'[{"a":1},{"b":2},{"a":3},{"b":4}]'
);

// Overwriting the method slot on the shared prototype invalidates the cached target.
proto.initA = function (v) { this.a2 = v * 10; };
assert.sameValue(
	JSON.stringify([make(C1, 5), make(C2, 6)]),
	'[{"a2":50},{"b":6}]'
);
