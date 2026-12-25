/*---
description: Nested direct eval preserves empty CrossFunc boundaries and dynamic scope depths across zero-binding functions and evals.
flags: [noStrict]
---*/

// Nested direct eval inside zero-binding arrow and regular functions:
// var and function shadow outer let/const without spurious SyntaxError.
(function () {
  let x = 1;
  const y = 10;
  assert.sameValue((() => eval('eval("var x = 2; x")'))(), 2);
  assert.sameValue(x, 1);
  assert.sameValue((function () { return eval('eval("var y = 20; y")'); })(), 20);
  assert.sameValue(y, 10);
  assert.sameValue((() => eval('eval("function x() { return 3; } x()")'))(), 3);
  assert.sameValue(x, 1);
})();

// Nested direct eval inside zero-binding functions must not clobber outer var or catch parameter.
(function () {
  var v = 100;
  assert.sameValue((() => eval('eval("var v = 200; v")'))(), 200);
  assert.sameValue(v, 100);
  assert.sameValue((function () { return eval('eval("var v = 300; v")'); })(), 300);
  assert.sameValue(v, 100);

  try {
    throw "caught";
  } catch (e) {
    assert.sameValue((() => eval('eval("var e = 42; e")'))(), 42);
    assert.sameValue(e, "caught");
    assert.sameValue((function () { return eval('eval("var e = 43; e")'); })(), 43);
    assert.sameValue(e, "caught");
  }
})();

// Nested direct eval inside zero-binding functions respects enclosing with scopes.
(function () {
  let a = "outer-let";
  with ({ a: "with-a", b: "with-b" }) {
    assert.sameValue((() => eval('eval("a + \':\' + b")'))(), "with-a:with-b");
    assert.sameValue((function () { return eval('eval("a + \':\' + b")'); })(), "with-a:with-b");
  }
})();

// Direct eval across empty-binding functions and evals with with, OpEvalScope, and inner let/const/TDZ.
(function () {
  let outer = "outer";
  with ({ w1: "from-w1", shadowed: "from-w1" }) {
    with ({ w2: "from-w2", shadowed: "from-w2" }) {
      const inner = "from-const";
      const makeMid = () => {
        return function () {
          let shadowed = "from-inner-let";
          return eval("outer + '|' + w1 + '|' + w2 + '|' + inner + '|' + shadowed");
        };
      };
      assert.sameValue(makeMid()(), "outer|from-w1|from-w2|from-const|from-inner-let");
    }
  }

  // Empty-binding outer/middle function with inner TDZ must throw ReferenceError rather than
  // scanning past the TDZ binding into enclosing with scopes.
  with ({ tdzVar: "from-with" }) {
    with ({ tdzVar2: "from-with2" }) {
      let anchor = 1;
      const run = () => {
        return () => {
          assert.throws(ReferenceError, function () {
            eval("tdzVar");
          });
          let tdzVar = "local-let";
          assert.sameValue(eval("tdzVar + ':' + tdzVar2 + ':' + anchor"), "local-let:from-with2:1");
        };
      };
      run()();
    }
  }

  // Empty-binding function/eval across OpEvalScope and with.
  function withEvalScope() {
    eval("var dyn = 'from-eval-scope'");
    let keep = "keep";
    with ({ prop: "from-with" }) {
      return (() => eval("(() => eval('dyn + \":\" + prop + \":\" + keep'))()"))();
    }
  }
  assert.sameValue(withEvalScope(), "from-eval-scope:from-with:keep");
})();
