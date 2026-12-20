/*---
description: Methods, accessors, field initializers, static blocks, nested arrows, and decorated classes preserve [[HomeObject]] for super property accesses and direct eval.
---*/

// 1. Object literal method, getter, and setter with direct eval and nested arrows.
var objProto = { x: 10, setVal: 0 };
var obj = {
  __proto__: objProto,
  mEval() {
    return eval("super.x");
  },
  mArrowSuper() {
    return (() => super.x)();
  },
  mArrowEval() {
    return (() => () => eval("super.x"))()();
  },
  get gEval() {
    return eval("super.x");
  },
  get gArrow() {
    return (() => super.x)();
  },
  set sEval(v) {
    this.gotEval = eval("super.x") + v;
  },
  set sArrow(v) {
    this.gotArrow = (() => super.x)() + v;
  },
  plain() {
    return 1;
  },
};

assert.sameValue(obj.mEval(), 10);
assert.sameValue(obj.mArrowSuper(), 10);
assert.sameValue(obj.mArrowEval(), 10);
assert.sameValue(obj.gEval, 10);
assert.sameValue(obj.gArrow, 10);
obj.sEval = 5;
assert.sameValue(obj.gotEval, 15);
obj.sArrow = 7;
assert.sameValue(obj.gotArrow, 17);
assert.sameValue(obj.plain(), 1);

// 2. Class methods, accessors, private methods, field initializers, and static blocks.
class Base {
  x() {
    return 20;
  }
  static sx() {
    return 30;
  }
}

class Derived extends Base {
  fSuper = (() => super.x())();
  fEval = (() => eval("super.x()"))();
  fPlain = 99;

  static sBlockSuper;
  static sBlockEval;
  static {
    this.sBlockSuper = (() => super.sx())();
  }
  static {
    this.sBlockEval = (() => eval("super.sx()"))();
  }

  mEval() {
    return eval("super.x()");
  }
  mArrow() {
    return (() => super.x())();
  }
  get gEval() {
    return eval("super.x()");
  }
  set sEval(v) {
    this.last = eval("super.x()") + v;
  }
  #privSuper() {
    return (() => super.x())();
  }
  #privEval() {
    return eval("super.x()");
  }
  callPriv() {
    return this.#privSuper() + this.#privEval();
  }
  static smEval() {
    return eval("super.sx()");
  }
  static #sPrivEval() {
    return (() => eval("super.sx()"))();
  }
  static callSPriv() {
    return this.#sPrivEval();
  }
  plain() {
    return 2;
  }
}

var d = new Derived();
assert.sameValue(d.fSuper, 20);
assert.sameValue(d.fEval, 20);
assert.sameValue(d.fPlain, 99);
assert.sameValue(Derived.sBlockSuper, 30);
assert.sameValue(Derived.sBlockEval, 30);
assert.sameValue(d.mEval(), 20);
assert.sameValue(d.mArrow(), 20);
assert.sameValue(d.gEval, 20);
d.sEval = 4;
assert.sameValue(d.last, 24);
assert.sameValue(d.callPriv(), 40);
assert.sameValue(Derived.smEval(), 30);
assert.sameValue(Derived.callSPriv(), 30);
assert.sameValue(d.plain(), 2);

// 3. Decorated class without super in constructor, plus decorated methods/accessors.
var seenClass = false;
function trackClass(value, context) {
  seenClass = context.kind === "class";
  return value;
}
function id(value) {
  return value;
}

@trackClass
class Decorated extends Base {
  @id
  plain() {
    return 3;
  }
  @id
  withSuper() {
    return super.x();
  }
  @id
  get gSuper() {
    return (() => super.x())();
  }
  @id
  get gPlain() {
    return 4;
  }
}

assert.sameValue(seenClass, true);
var dec = new Decorated();
assert.sameValue(dec.plain(), 3);
assert.sameValue(dec.withSuper(), 20);
assert.sameValue(dec.gSuper, 20);
assert.sameValue(dec.gPlain, 4);

// 4. Proxy.revocable revokes a reachable proxy and is idempotent.
var { proxy, revoke } = Proxy.revocable({ k: 42 }, {});
assert.sameValue(proxy.k, 42);
assert.sameValue(revoke(), undefined);
assert.sameValue(revoke(), undefined);
var threw = false;
try {
  void proxy.k;
} catch (e) {
  threw = e instanceof TypeError;
}
assert.sameValue(threw, true);
