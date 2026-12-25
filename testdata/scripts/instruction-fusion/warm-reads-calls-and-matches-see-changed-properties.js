// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a constructor, a property and an element that change to a new prototype or an accessor after warm accesses are seen by the next access"
---*/

const results = (() => {
	const out = [];
	const log = [];

	function Box(v) {
		this.v = v;
	}
	Box.prototype.kind = "initial";

	function makeAndCheck(C, v) {
		const inst = new C(v);
		return [inst.v, inst.kind, inst instanceof C];
	}
	function readWriteAdd(o, d) {
		const before = o.x;
		o.x += d;
		const mid = o.x;
		o.x = mid + 1;
		return [before, mid, o.x];
	}
	function idxAdd(a, d) {
		const before = a[1];
		a[1] += d;
		return [before, a[1], a.length];
	}
	function reRun(s) {
		const r = /([a-z]+)(\d+)/g;
		return [s.match(r), s.replace(r, "$2-$1"), r.test(s)];
	}

	const obj = { x: 1 };
	const arr = [10, 20, 30];
	const firstInst = new Box(1);

	for (let iter = 0; iter < 8; iter++) {
		if (iter === 4) {
			Box.prototype = { kind: "replaced" };
			let backing = obj.x;
			Object.defineProperty(obj, "x", {
				get() {
					log.push("getX");
					return backing;
				},
				set(v) {
					log.push("setX:" + v);
					backing = v * 2;
				},
				enumerable: true,
				configurable: true,
			});
			let elem = arr[1];
			Object.defineProperty(arr, 1, {
				get() {
					log.push("get1");
					return elem;
				},
				set(v) {
					log.push("set1:" + v);
					elem = v + 100;
				},
				enumerable: true,
				configurable: true,
			});
		}
		out.push(makeAndCheck(Box, iter));
		out.push(firstInst instanceof Box);
		out.push(readWriteAdd(obj, 3));
		out.push(idxAdd(arr, 5));
		out.push(reRun("a1 b22 c333"));
	}

	const ta = new Int32Array([1, 2, 3, 4, 5]);
	out.push(Array.from(ta.slice(1, 4)));
	ta.constructor = {
		[Symbol.species]: function(n) {
			log.push("species:" + n);
			return new Float64Array(n);
		},
	};
	out.push(Array.from(ta.slice(1, 4)));

	return [out, log];
})();

assert.compareArray(results.flat(Infinity), [
	0, "initial", true, true, 1, 4, 5, 20, 25, 3, "a1", "b22", "c333", "1-a 22-b 333-c", true, 1,
	"initial", true, true, 5, 8, 9, 25, 30, 3, "a1", "b22", "c333", "1-a 22-b 333-c", true, 2, "initial",
	true, true, 9, 12, 13, 30, 35, 3, "a1", "b22", "c333", "1-a 22-b 333-c", true, 3, "initial", true,
	true, 13, 16, 17, 35, 40, 3, "a1", "b22", "c333", "1-a 22-b 333-c", true, 4, "replaced", true, false,
	17, 40, 82, 40, 145, 3, "a1", "b22", "c333", "1-a 22-b 333-c", true, 5, "replaced", true, false, 82,
	170, 342, 145, 250, 3, "a1", "b22", "c333", "1-a 22-b 333-c", true, 6, "replaced", true, false, 342,
	690, 1382, 250, 355, 3, "a1", "b22", "c333", "1-a 22-b 333-c", true, 7, "replaced", true, false, 1382,
	2770, 5542, 355, 460, 3, "a1", "b22", "c333", "1-a 22-b 333-c", true, 2, 3, 4, 2, 3, 4,
	"getX", "getX", "setX:20", "getX", "setX:41", "getX", "get1", "get1", "set1:45", "get1", "getX",
	"getX", "setX:85", "getX", "setX:171", "getX", "get1", "get1", "set1:150", "get1", "getX", "getX",
	"setX:345", "getX", "setX:691", "getX", "get1", "get1", "set1:255", "get1", "getX", "getX",
	"setX:1385", "getX", "setX:2771", "getX", "get1", "get1", "set1:360", "get1", "species:3",
]);
