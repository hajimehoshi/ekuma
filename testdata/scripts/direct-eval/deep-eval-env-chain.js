/*---
description: Chained direct eval closures exceeding 65,535 evalEnv hops resolve outer bindings without wrapping or corrupting inner const bindings.
flags: [onlyStrict, noRepeat]
noRepeatReason: Constructing a >65,535-hop evalEnv chain once per test run avoids redundant repetition.
---*/

(function () {
  let outer = 10;
  const outerConst = 99;

  // Each eval adds 360 nested lexical evalEnv links (within wasm MaxParserDepth = 400).
  // 183 iterations * 360 = 65,880 links, exceeding uint16 max (65,535).
  const blockDepth = 360;
  const rounds = 183;
  const stepSrc =
    "{ let b = 0; ".repeat(blockDepth) +
    "(function(s) { return eval(s); })" +
    " }".repeat(blockDepth);

  let fn = function (s) {
    return eval(s);
  };
  for (let i = 0; i < rounds; i++) {
    fn = fn(stepSrc);
  }

  fn = fn("const innerConst = 7; (function(s) { return eval(s); })");

  assert.sameValue(fn("outer"), 10);
  assert.sameValue(fn("outerConst"), 99);
  assert.sameValue(fn("innerConst"), 7);

  fn("outer = 42");
  assert.sameValue(outer, 42);
  assert.sameValue(fn("outer"), 42);
  assert.sameValue(fn("innerConst"), 7);

  assert.throws(TypeError, function () {
    fn("outerConst = 1");
  });
  assert.throws(TypeError, function () {
    fn("innerConst = 1");
  });
  assert.sameValue(outerConst, 99);
  assert.sameValue(fn("innerConst"), 7);
})();
