/*---
description: arguments.length in generators and async functions works without materializing arguments and stays spec-compliant with shadowing, eval, and apply.
flags: [async, noStrict]
---*/

async function run() {
  // 1. Strict and sloppy generators reading arguments.length across yield.
  function* genSloppy(a) {
    const before = arguments.length;
    yield before;
    return arguments.length;
  }
  function* genStrict(a) {
    "use strict";
    const before = arguments["length"];
    yield before;
    const alias = arguments;
    return alias.length;
  }

  for (const [args, want] of [[[], 0], [[10], 1], [[10, 20, 30], 3]]) {
    const g1 = genSloppy(...args);
    assert.sameValue(g1.next().value, want);
    const r1 = g1.next();
    assert.sameValue(r1.done, true);
    assert.sameValue(r1.value, want);

    const g2 = genStrict(...args);
    assert.sameValue(g2.next().value, want);
    const r2 = g2.next();
    assert.sameValue(r2.done, true);
    assert.sameValue(r2.value, want);
  }

  // 2. Async functions and async generators reading arguments.length across await/yield.
  async function asyncFn(a) {
    const before = arguments.length;
    await Promise.resolve();
    return [before, arguments["length"]];
  }
  assert.compareArray(await asyncFn(), [0, 0]);
  assert.compareArray(await asyncFn(1, 2, 3, 4), [4, 4]);

  async function* asyncGen(a) {
    const args = arguments;
    yield args.length;
    await Promise.resolve();
    return arguments.length;
  }
  const ag = asyncGen("x", "y");
  assert.sameValue((await ag.next()).value, 2);
  const agEnd = await ag.next();
  assert.sameValue(agEnd.done, true);
  assert.sameValue(agEnd.value, 2);

  // 3. Shadowed arguments binding and parameter named arguments.
  async function shadowedLet(a) {
    let arguments = { length: 99 };
    await Promise.resolve();
    return arguments.length;
  }
  assert.sameValue(await shadowedLet(1, 2), 99);

  function* paramNamedArguments(arguments) {
    yield arguments.length;
    return arguments.length;
  }
  const gp = paramNamedArguments({ length: 77 });
  assert.sameValue(gp.next().value, 77);
  assert.sameValue(gp.next().value, 77);

  // 4. Direct eval can mutate arguments.length.
  async function withEval(a) {
    eval("arguments.length = 42;");
    await Promise.resolve();
    return arguments.length;
  }
  assert.sameValue(await withEval(1), 42);

  // 5. Overwritten .apply that mutates the materialized arguments.length.
  const customTarget = {
    apply(_thisArg, args) {
      args.length = 123;
    },
  };
  async function withCustomApply(a) {
    customTarget.apply(this, arguments);
    await Promise.resolve();
    return arguments.length;
  }
  assert.sameValue(await withCustomApply(1, 2), 123);
}

run().then($DONE, $DONE);
