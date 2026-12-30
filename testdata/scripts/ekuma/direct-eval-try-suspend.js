/*---
description: Direct eval throwing out of try into catch/finally preserves open upvalues across yield and await in generators, async functions, and async generators.
flags: [async]
---*/

// 1. Sync generator: direct eval at end of try, mid-try, spread eval(...args), nested try/finally,
//    outer let/const, TDZ let declared after try, this, arguments, and named function self-binding.
{
  let readBindings;
  let readTdz;
  let readSelf;
  let readSpread;
  let readNested;

  const genFn = function* selfName(arg0) {
    let outerLet = "let-init";
    const outerConst = "const-val";

    // End-of-try direct eval that captures outer bindings + uninitialized TDZ let and throws.
    try {
      eval(`
        readBindings = () => [outerLet, outerConst, this.tag, arguments[0], arguments[1]];
        readTdz = () => tdzAfter;
        readSelf = () => selfName;
        throw new Error("end-of-try");
      `);
    } catch (e) {
      assert.sameValue(e.message, "end-of-try");
      yield "in-catch-1";
      assert.compareArray(readBindings(), ["let-init", "const-val", "this-obj", "a0", "a1"]);
      assert.throws(ReferenceError, () => readTdz());
      assert.sameValue(readSelf(), genFn);
    }

    // Spread eval(...args) at end of try + mid-try eval + nested try/finally.
    try {
      try {
        const evalArgs = [`
          readSpread = () => [outerLet, this.tag, arguments.length];
          throw new Error("spread-eval");
        `];
        eval(...evalArgs);
      } finally {
        yield "in-inner-finally";
        assert.compareArray(readSpread(), ["let-init", "this-obj", 2]);
      }
    } catch (e) {
      assert.sameValue(e.message, "spread-eval");
      try {
        eval(`readNested = () => outerLet; throw new Error("mid-try");`);
        outerLet = "unreachable";
      } catch (e2) {
        assert.sameValue(e2.message, "mid-try");
        yield "in-mid-catch";
        outerLet = "let-updated";
        assert.sameValue(readNested(), "let-updated");
        assert.sameValue(readBindings()[0], "let-updated");
      }
    }

    let tdzAfter = "tdz-initialized";
    yield "after-tdz";
    assert.sameValue(readTdz(), "tdz-initialized");
    return "gen-done";
  };

  const g = genFn.call({ tag: "this-obj" }, "a0", "a1");
  assert.sameValue(g.next().value, "in-catch-1");
  assert.sameValue(g.next().value, "in-inner-finally");
  assert.sameValue(g.next().value, "in-mid-catch");
  assert.sameValue(g.next().value, "after-tdz");
  const end = g.next();
  assert.sameValue(end.done, true);
  assert.sameValue(end.value, "gen-done");
}

// 2. Class method generator with super (%home) and private field/method captured by throwing direct eval.
{
  let readPrivateAndSuper;
  class Base {
    baseVal() {
      return "from-base";
    }
  }
  class Derived extends Base {
    #secret = 41;
    #bump() {
      return this.#secret + 1;
    }
    *run() {
      try {
        eval(`
          readPrivateAndSuper = () => [super.baseVal(), this.#secret, this.#bump()];
          throw new Error("class-eval");
        `);
      } catch (e) {
        assert.sameValue(e.message, "class-eval");
        yield "class-catch";
        assert.compareArray(readPrivateAndSuper(), ["from-base", 41, 42]);
      }
      return "class-done";
    }
  }
  const d = new Derived();
  const g = d.run();
  assert.sameValue(g.next().value, "class-catch");
  const end = g.next();
  assert.sameValue(end.done, true);
  assert.sameValue(end.value, "class-done");
}

// 3. Async function and async generator with throwing direct eval in try + await/yield in catch/finally.
(async () => {
  let readAsync;
  let readAsyncTdz;
  const asyncFn = async function asyncSelf(p) {
    let x = "async-let";
    const c = "async-const";
    try {
      eval(`
        readAsync = () => [x, c, this.name, arguments[0], asyncSelf];
        readAsyncTdz = () => lateBinding;
        throw new Error("async-throw");
      `);
    } catch (e) {
      assert.sameValue(e.message, "async-throw");
      await Promise.resolve();
      const vals = readAsync();
      assert.sameValue(vals[0], "async-let");
      assert.sameValue(vals[1], "async-const");
      assert.sameValue(vals[2], "async-this");
      assert.sameValue(vals[3], "param-1");
      assert.sameValue(vals[4], asyncFn);
      assert.throws(ReferenceError, () => readAsyncTdz());
    }
    let lateBinding = "async-tdz-ok";
    await Promise.resolve();
    assert.sameValue(readAsyncTdz(), "async-tdz-ok");
    return "async-ok";
  };
  assert.sameValue(await asyncFn.call({ name: "async-this" }, "param-1"), "async-ok");

  let readAsyncGen;
  class BaseAsync {
    label() {
      return "super-async-gen";
    }
  }
  class SubAsync extends BaseAsync {
    #priv = "priv-async-gen";
    async *stream(tag) {
      let state = "s0";
      try {
        try {
          const args = [`
            readAsyncGen = () => [state, super.label(), this.#priv, arguments[0]];
            throw new Error("ag-throw");
          `];
          eval(...args);
        } finally {
          await Promise.resolve();
          yield "ag-finally";
          assert.compareArray(readAsyncGen(), ["s0", "super-async-gen", "priv-async-gen", "t0"]);
        }
      } catch (e) {
        assert.sameValue(e.message, "ag-throw");
        state = "s1";
        yield "ag-catch";
        assert.compareArray(readAsyncGen(), ["s1", "super-async-gen", "priv-async-gen", "t0"]);
      }
      return "ag-done";
    }
  }
  const ag = new SubAsync().stream("t0");
  assert.sameValue((await ag.next()).value, "ag-finally");
  assert.sameValue((await ag.next()).value, "ag-catch");
  const agEnd = await ag.next();
  assert.sameValue(agEnd.done, true);
  assert.sameValue(agEnd.value, "ag-done");
})().then($DONE, $DONE);
