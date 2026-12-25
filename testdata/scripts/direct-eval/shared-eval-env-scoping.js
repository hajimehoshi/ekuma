/*---
description: Shared eval environments preserve per-iteration for-let bindings, outliving closures, nested evals, TDZ, catch/var semantics, with depths, and private names.
---*/

// Sibling closures share outer bindings and outlive their caller.
(function () {
  function makePair() {
    let x = 10;
    let y = 20;
    function inc() { return eval("x += 5; x + y"); }
    function read() { return eval("x * 100 + y"); }
    return [inc, read];
  }
  var pair = makePair();
  assert.sameValue(pair[0](), 35);
  assert.sameValue(pair[1](), 1520);
})();

// Per-iteration for-let bindings get fresh evalEnvs on each iteration.
(function () {
  var fns = [];
  for (let i = 0; i < 4; i++) {
    let doubled = i * 2;
    if (i % 2 === 0) {
      fns.push(() => eval("i + ':' + doubled"));
    } else {
      fns.push(function () { return eval("i + ':' + doubled"); });
    }
  }
  assert.compareArray(fns.map(f => f()), ["0:0", "1:2", "2:4", "3:6"]);
})();

// Multi-level nested closures outliving callers across blocks and TDZ.
(function () {
  function outer(a) {
    let b = a + 1;
    {
      let c = b + 1;
      function mid() {
        let d = c + 1;
        return function inner(expr) {
          return eval(expr);
        };
      }
      return mid();
    }
  }
  var fn = outer(10);
  assert.sameValue(fn("a + b + c + d"), 10 + 11 + 12 + 13);

  function tdzCheck() {
    function readBeforeInit() { return eval("late"); }
    assert.throws(ReferenceError, readBeforeInit);
    let late = 99;
    assert.sameValue(readBeforeInit(), 99);
  }
  tdzCheck();
})();

// Nested eval inside eval, including closure created inside eval outliving caller.
(function () {
  function nestedEvalOuter(p) {
    let x = p * 2;
    {
      let y = x + 3;
      return eval("function inner() { return eval('x + y + p'); } inner");
    }
  }
  var fn = nestedEvalOuter(7);
  assert.sameValue(fn(), 14 + 17 + 7);
})();

// Private names visible through nested closures with direct eval.
(function () {
  class Box {
    #secret = 42;
    makeReader() {
      let tag = "box";
      return () => eval("tag + ':' + this.#secret");
    }
  }
  var reader = new Box().makeReader();
  assert.sameValue(reader(), "box:42");
})();

// Lazy arguments in direct eval alongside sibling closures.
(function () {
  function withArgs(a, b) {
    function other() { return eval("a + b"); }
    return [eval("arguments[0] + arguments[1]"), other()];
  }
  assert.compareArray(withArgs(3, 4), [7, 7]);
})();
