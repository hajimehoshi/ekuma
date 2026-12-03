// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestUint8ArrayBase64Options(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	s, err := cx.ParseScript("base64_options.js", wtf8.String(`
		const results = [];

		// Default / undefined / {} results match.
		const u8 = new Uint8Array([72, 101, 108, 108, 111, 251, 255]);
		const b64 = u8.toBase64();
		if (u8.toBase64(undefined) !== b64 || u8.toBase64({}) !== b64) {
			throw new Error("toBase64 mismatch");
		}
		const decoded = Uint8Array.fromBase64(b64);
		const decodedUndef = Uint8Array.fromBase64(b64, undefined);
		const decodedEmpty = Uint8Array.fromBase64(b64, {});
		if (decoded.toBase64() !== b64 || decodedUndef.toBase64() !== b64 || decodedEmpty.toBase64() !== b64) {
			throw new Error("fromBase64 mismatch");
		}
		const target = new Uint8Array(u8.length);
		const r1 = target.setFromBase64(b64);
		const r2 = target.setFromBase64(b64, undefined);
		const r3 = target.setFromBase64(b64, {});
		if (r1.read !== r2.read || r1.written !== r2.written || r1.read !== r3.read || r1.written !== r3.written) {
			throw new Error("setFromBase64 mismatch");
		}

		// Object.prototype accessors must not fire when options is omitted or undefined,
		// but must fire when options is {}.
		let protoHits = 0;
		const desc = {
			configurable: true,
			get() { protoHits++; return undefined; },
		};
		Object.defineProperty(Object.prototype, "alphabet", desc);
		Object.defineProperty(Object.prototype, "omitPadding", desc);
		Object.defineProperty(Object.prototype, "lastChunkHandling", desc);
		try {
			u8.toBase64();
			u8.toBase64(undefined);
			Uint8Array.fromBase64(b64);
			Uint8Array.fromBase64(b64, undefined);
			target.setFromBase64(b64);
			target.setFromBase64(b64, undefined);
			results.push("undefHits=" + protoHits);

			u8.toBase64({});
			Uint8Array.fromBase64(b64, {});
			target.setFromBase64(b64, {});
			results.push("emptyHits=" + protoHits);
		} finally {
			delete Object.prototype.alphabet;
			delete Object.prototype.omitPadding;
			delete Object.prototype.lastChunkHandling;
		}

		// Property access order on non-nil options objects.
		function recordOrder(fn) {
			const seen = [];
			const opts = new Proxy({}, {
				get(target, prop, receiver) {
					seen.push(String(prop));
					return Reflect.get(target, prop, receiver);
				},
			});
			fn(opts);
			return seen.join(",");
		}
		results.push("to=" + recordOrder(o => u8.toBase64(o)));
		results.push("from=" + recordOrder(o => Uint8Array.fromBase64(b64, o)));
		results.push("set=" + recordOrder(o => target.setFromBase64(b64, o)));

		// Invalid non-object options throw TypeError.
		for (const bad of [null, true, 123, "base64", Symbol()]) {
			for (const fn of [
				() => u8.toBase64(bad),
				() => Uint8Array.fromBase64(b64, bad),
				() => target.setFromBase64(b64, bad),
			]) {
				let ok = false;
				try {
					fn();
				} catch (e) {
					ok = e instanceof TypeError;
				}
				if (!ok) {
					throw new Error("expected TypeError for non-object options");
				}
			}
		}

		// Invalid option values throw TypeError.
		for (const fn of [
			() => u8.toBase64({alphabet: "invalid"}),
			() => Uint8Array.fromBase64(b64, {alphabet: "invalid"}),
			() => Uint8Array.fromBase64(b64, {lastChunkHandling: "invalid"}),
			() => target.setFromBase64(b64, {lastChunkHandling: "invalid"}),
		]) {
			let ok = false;
			try {
				fn();
			} catch (e) {
				ok = e instanceof TypeError;
			}
			if (!ok) {
				throw new Error("expected TypeError for invalid option value");
			}
		}

		results.join("|");
	`))
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := s.ScriptEvaluation()
	if err != nil {
		t.Fatal(err)
	}
	want := "undefHits=0|emptyHits=6|to=alphabet,omitPadding|from=alphabet,lastChunkHandling|set=alphabet,lastChunkHandling"
	if got := string(v.Str()); got != want {
		t.Errorf("base64 options:\ngot  %q\nwant %q", got, want)
	}
}

func BenchmarkUint8ArrayBase64(b *testing.B) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "ToBase64/OmittedOptions",
			src:  `u8.toBase64()`,
		},
		{
			name: "ToBase64/EmptyOptions",
			src:  `u8.toBase64(emptyOpts)`,
		},
		{
			name: "FromBase64/OmittedOptions",
			src:  `Uint8Array.fromBase64(encoded)`,
		},
		{
			name: "FromBase64/EmptyOptions",
			src:  `Uint8Array.fromBase64(encoded, emptyOpts)`,
		},
		{
			name: "SetFromBase64/OmittedOptions",
			src:  `dst.setFromBase64(encoded)`,
		},
		{
			name: "SetFromBase64/EmptyOptions",
			src:  `dst.setFromBase64(encoded, emptyOpts)`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript("setup.js", wtf8.String(`
				var u8 = new Uint8Array([72, 101, 108, 108, 111, 44, 32, 87, 111, 114, 108, 100, 33, 0, 1, 2]);
				var encoded = u8.toBase64();
				var dst = new Uint8Array(u8.length);
				var emptyOpts = {};
			`))
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				b.Fatal(err)
			}
			fnScript, err := cx.ParseScript("bench.js", wtf8.String(`(function() { return `+tc.src+`; })`))
			if err != nil {
				b.Fatal(err)
			}
			fnVal, _, err := fnScript.ScriptEvaluation()
			if err != nil {
				b.Fatal(err)
			}
			fnObj := fnVal.Object()
			b.ReportAllocs()
			for b.Loop() {
				_ = cx.Call(fnObj, storage.Undefined)
			}
		})
	}
}
