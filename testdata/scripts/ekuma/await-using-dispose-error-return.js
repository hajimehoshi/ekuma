/*---
description: await using preserves return value on clean disposal and rejects with disposal error or SuppressedError on sync throw or async rejection.
flags: [async]
---*/

async function run() {
  // 1. Clean disposal preserves return value.
  {
    const log = [];
    async function cleanReturn() {
      await using a = {
        async [Symbol.asyncDispose]() {
          await Promise.resolve();
          log.push("a");
        },
      };
      await using b = {
        async [Symbol.asyncDispose]() {
          await Promise.resolve();
          log.push("b");
        },
      };
      return "ok";
    }
    assert.sameValue(await cleanReturn(), "ok");
    assert.compareArray(log, ["b", "a"]);
  }

  // 2. Async rejection during disposal overrides return value and still disposes earlier resources.
  {
    const log = [];
    const errB = new Error("reject-b");
    async function rejectDispose() {
      await using a = {
        async [Symbol.asyncDispose]() {
          await Promise.resolve();
          log.push("a");
        },
      };
      await using b = {
        async [Symbol.asyncDispose]() {
          log.push("b");
          throw errB;
        },
      };
      return "ignored";
    }
    let caught;
    try {
      await rejectDispose();
    } catch (e) {
      caught = e;
    }
    assert.sameValue(caught, errB);
    assert.compareArray(log, ["b", "a"]);
  }

  // 3. Sync throw during disposal overrides return value and suppresses later rejection.
  {
    const log = [];
    const errB = new Error("sync-b");
    const errA = new Error("async-a");
    async function syncThrowDispose() {
      await using a = {
        async [Symbol.asyncDispose]() {
          await Promise.resolve();
          log.push("a");
          throw errA;
        },
      };
      await using b = {
        [Symbol.asyncDispose]() {
          log.push("b");
          throw errB;
        },
      };
      return "ignored";
    }
    let caught;
    try {
      await syncThrowDispose();
    } catch (e) {
      caught = e;
    }
    assert.sameValue(caught instanceof SuppressedError, true);
    assert.sameValue(caught.suppressed, errB);
    assert.sameValue(caught.error, errA);
    assert.compareArray(log, ["b", "a"]);
  }

  // 4. Async generator it.return(v) with failing disposal.
  {
    const log = [];
    const err = new Error("gen-dispose");
    async function* gen() {
      await using a = {
        async [Symbol.asyncDispose]() {
          await Promise.resolve();
          log.push("a");
        },
      };
      await using b = {
        [Symbol.asyncDispose]() {
          log.push("b");
          throw err;
        },
      };
      yield 1;
    }
    const g = gen();
    assert.sameValue((await g.next()).value, 1);
    let caught;
    try {
      await g.return("ignored");
    } catch (e) {
      caught = e;
    }
    assert.sameValue(caught, err);
    assert.compareArray(log, ["b", "a"]);
  }
}

run().then($DONE, $DONE);
