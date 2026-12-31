// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Coroutine suspension liveness interacts cleanly with default await before rest, lazy eval arguments after closure capture, with scopes, nested try/finally, and await using"
flags: [async, noStrict]
---*/

(async () => {
	// 1. Async function with rest parameter preserves rest args across await while earlier param is dead.
	{
		async function f(a, ...rest) {
			const v = await Promise.resolve(10);
			return v + ":" + rest.join(",");
		}
		assert.sameValue(await f("unused", "x", "y"), "10:x,y");
	}

	// 2. Lazy eval("arguments") after closures captured parameters and locals across yield.
	{
		function* gen(a, b) {
			let local = 5;
			const readAll = () => [a, b, local];
			const args = eval("arguments");
			yield readAll().join(",");
			args[0] = 100;
			b = 200;
			local = 300;
			return readAll().join(",") + "|" + args[0] + "," + args[1] + "," + args[2];
		}
		const g = gen(1, 2, 3);
		assert.sameValue(g.next().value, "1,2,5");
		const end = g.next();
		assert.sameValue(end.done, true);
		assert.sameValue(end.value, "100,200,300|100,200,3");
	}

	// 3. Exiting with-scope and nested try/finally across yield and .return().
	{
		const log = [];
		function* gen(outerObj) {
			let acc = 1;
			try {
				with (outerObj) {
					acc += v;
					yield acc;
				}
				try {
					yield acc + 10;
				} finally {
					log.push("inner:" + acc);
				}
			} finally {
				log.push("outer:" + acc);
			}
		}
		const g = gen({ v: 4 });
		assert.sameValue(g.next().value, 5);
		assert.sameValue(g.next().value, 15);
		const ret = g.return("stopped");
		assert.sameValue(ret.done, true);
		assert.sameValue(ret.value, "stopped");
		assert.compareArray(log, ["inner:5", "outer:5"]);
	}

	// 4. await using with disposal error during async generator .return().
	{
		const disposed = [];
		const disposeErr = new Error("dispose-fail");
		async function* gen() {
			await using a = {
				async [Symbol.asyncDispose]() {
					disposed.push("a");
				}
			};
			await using b = {
				async [Symbol.asyncDispose]() {
					disposed.push("b");
					throw disposeErr;
				}
			};
			yield "ready";
		}
		const g = gen();
		const first = await g.next();
		assert.sameValue(first.value, "ready");
		assert.sameValue(first.done, false);
		let caught;
		try {
			await g.return("ignored");
		} catch (e) {
			caught = e;
		}
		assert.sameValue(caught, disposeErr);
		assert.compareArray(disposed, ["b", "a"]);
		const after = await g.next();
		assert.sameValue(after.done, true);
		assert.sameValue(after.value, undefined);
	}
})().then($DONE, $DONE);
