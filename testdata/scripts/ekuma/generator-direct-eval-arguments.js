/*---
description: Generator and async function suspension with direct eval preserves mapped vs. unmapped arguments, dynamic captures, and exact arguments.length with surplus arguments.
flags: [async, noStrict]
---*/

async function run() {
  // 1. Sloppy generator with non-capturing direct eval before yield and no post-yield eval.
  function* sloppyNonCapturing(a, b) {
    const sum = a + b;
    eval("1 + 1");
    yield sum;
    return sum * 2;
  }
  const g1 = sloppyNonCapturing(3, 4, 5, 6);
  assert.sameValue(g1.next().value, 7);
  assert.sameValue(g1.next().value, 14);

  // 2. Sloppy generator where direct eval materializes mapped arguments and exposes it across yield.
  let exposedArgs;
  function* sloppyMappedEval(a, b) {
    eval("exposedArgs = arguments");
    yield exposedArgs[0];
    a = 99;
    return [exposedArgs[0], exposedArgs[1], exposedArgs[2], exposedArgs.length];
  }
  const g2 = sloppyMappedEval(10, 20, 30);
  assert.sameValue(g2.next().value, 10);
  exposedArgs[1] = 200;
  assert.compareArray(g2.next().value, [99, 200, 30, 3]);

  // 3. Strict generator where direct eval sees unmapped arguments (parameter mutation does not alias).
  let strictExposed;
  function* strictUnmappedEval(a) {
    "use strict";
    eval("strictExposed = arguments");
    yield strictExposed[0];
    a = 50;
    return [a, strictExposed[0], strictExposed[1], strictExposed.length];
  }
  const g3 = strictUnmappedEval(1, 2);
  assert.sameValue(g3.next().value, 1);
  assert.compareArray(g3.next().value, [50, 1, 2, 2]);

  // 4. Duplicate parameters in sloppy generator: only the last parameter is mapped to arguments.
  function* duplicateParams(a, a) {
    const args = arguments;
    yield [args[0], args[1], a];
    a = 42;
    return [args[0], args[1], a];
  }
  const g4 = duplicateParams("first", "second");
  assert.compareArray(g4.next().value, ["first", "second", "second"]);
  assert.compareArray(g4.next().value, ["first", 42, 42]);

  // 5. Async function with surplus arguments reading only arguments.length across multiple awaits.
  async function asyncSurplusLen(a) {
    const before = arguments.length;
    await Promise.resolve();
    const mid = arguments["length"];
    await Promise.resolve();
    return [a, before, mid, arguments.length];
  }
  assert.compareArray(await asyncSurplusLen("p", 1, 2, 3, 4, 5), ["p", 6, 6, 6]);

  // 6. Async function with capturing direct eval before await preserves captured bindings.
  async function asyncCapturingEval(a) {
    const getter = eval("() => [a, arguments[1]]");
    await Promise.resolve();
    a = "updated";
    return getter();
  }
  assert.compareArray(await asyncCapturingEval("init", "extra"), ["updated", "extra"]);
}

run().then($DONE, $DONE);
