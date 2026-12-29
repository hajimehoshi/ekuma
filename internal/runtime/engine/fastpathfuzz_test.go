// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
)

func FuzzBuiltinFastPathAndLimits(f *testing.F) {
	seeds := [][]byte{
		{0, 1, 2, 3, 4, 5, 6, 7},
		{1, 2, 3, 4, 5, 6, 7, 8},
		{2, 4, 6, 8, 10, 12, 14, 16},
		{3, 0, 1, 0, 2, 0, 3, 0},
		{4, 5, 6, 7, 0, 1, 2, 3},
		{5, 1, 3, 5, 7, 9, 11, 13},
		{6, 7, 8, 9, 10, 11, 12, 13},
		{7, 15, 23, 31, 39, 47, 55, 63},
		{6, 0, 6, 1, 6, 2, 6, 3},
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 2 {
			return
		}
		if len(data) > 32 {
			data = data[:32]
		}

		// Part 1: Differential fast-path oracle (normal vs BypassAllFastPaths).
		src := buildFastPathDiffScript(data)
		gotFast := runFastPathDiff(t, src, false)
		gotBypass := runFastPathDiff(t, src, true)
		if gotFast != gotBypass {
			t.Errorf("builtin fast-path mismatch:\n  fast:   %s\n  bypass: %s\nsource:\n%s", gotFast, gotBypass, src)
		}

		// Part 2: Unified shrunk limits (internal/limits) with index-0 throwing getters
		// verifying spec error ordering (TypeError vs RangeError) across both modes.
		bufLimit := int64(8 + int(data[0]%57))
		strLimit := 4 + int(data[1]%29)
		prevBuf := limits.SetBufferLength(bufLimit)
		defer limits.SetBufferLength(prevBuf)
		prevStr := limits.SetStringLength(strLimit)
		defer limits.SetStringLength(prevStr)

		limitSrc := buildLimitOrderScript(data, bufLimit, strLimit)
		gotLimFast := runFastPathDiff(t, limitSrc, false)
		gotLimBypass := runFastPathDiff(t, limitSrc, true)
		if gotLimFast != gotLimBypass {
			t.Errorf("shrunk-limit fast-path mismatch (bufLimit=%d, strLimit=%d):\n  fast:   %s\n  bypass: %s\nsource:\n%s",
				bufLimit, strLimit, gotLimFast, gotLimBypass, limitSrc)
		}
	})
}

func runFastPathDiff(t *testing.T, src string, bypass bool) string {
	t.Helper()
	cx := newDiffContextTier(t, engine.ExecTierDefault)
	engine.SetBypassAllFastPaths(cx, bypass)
	v, err := runScript(cx, "fastpath_fuzz.js", src)
	return snapshotOutcomeWithStack(cx, v, err)
}

func buildFastPathDiffScript(data []byte) string {
	var b strings.Builder
	b.WriteString("(() => {\n")
	b.WriteString("  const out = [];\n")
	b.WriteString("  const log = [];\n")

	steps := min(len(data), 6)
	for i := range steps {
		op := data[i] % 7
		arg := int(data[(i+1)%len(data)])
		switch op {
		case 0:
			// RegExp operations + legacy RegExp.$1..$9 static properties.
			patterns := []string{
				`/([a-z]+)(\d+)/g`,
				`/(a)(b)(c)(d)(e)(f)(g)(h)(i)/`,
				`/(?<k>[a-z]+)=(?<v>\d+)/g`,
				`/a*/g`,
				`/([a-z]+)(\d*)/y`,
				`/(\w+)/gi`,
			}
			inputs := []string{
				`"a1 b22 c333"`,
				`"0abcdefghij1"`,
				`"x=10 y=20 z=30"`,
				`"bab"`,
				`"foo123bar456"`,
			}
			pat := patterns[arg%len(patterns)]
			inp := inputs[(arg/len(patterns))%len(inputs)]
			fmt.Fprintf(&b, "  {\n    const r = %s;\n    const s = %s;\n", pat, inp)
			switch arg % 6 {
			case 0:
				b.WriteString("    out.push(s.match(r), r.lastIndex);\n")
			case 1:
				b.WriteString("    out.push(s.replace(r, '[$2:$1:$&:$`:$\\':$$]'), r.lastIndex);\n")
			case 2:
				b.WriteString("    if (r.global) out.push(s.replaceAll(r, '<$1|$2>'), r.lastIndex);\n")
				b.WriteString("    else out.push(r.exec(s), r.lastIndex);\n")
			case 3:
				b.WriteString("    out.push(r.exec(s), r.test(s), r.lastIndex);\n")
			case 4:
				b.WriteString("    out.push(s.search(r), s.split(r, 4), r.lastIndex);\n")
			default:
				b.WriteString("    out.push(s.replace(r, (...args) => { log.push(args.length); return String(args[0]); }));\n")
			}
			b.WriteString("    out.push([RegExp.$1, RegExp.$2, RegExp.$3, RegExp.$4, RegExp.$5, RegExp.$6, RegExp.$7, RegExp.$8, RegExp.$9, RegExp.lastMatch, RegExp.leftContext, RegExp.rightContext, RegExp.lastParen]);\n")
			b.WriteString("  }\n")
		case 1:
			// TypedArray overlapping and shared views.
			useSAB := arg%2 == 0
			shift := 1 + (arg % 4)
			ctor := []string{"Uint8Array", "Int16Array", "Int32Array", "Float64Array"}[(arg/2)%4]
			bpe := []int{1, 2, 4, 8}[(arg/2)%4]
			bufCtor := "ArrayBuffer"
			if useSAB {
				bufCtor = "SharedArrayBuffer"
			}
			byteLen := (12 + shift) * bpe
			fmt.Fprintf(&b, "  {\n    const buf = new %s(%d);\n", bufCtor, byteLen)
			fmt.Fprintf(&b, "    const v1 = new %s(buf, 0, 12);\n", ctor)
			fmt.Fprintf(&b, "    const v2 = new %s(buf, %d, 10);\n", ctor, shift*bpe)
			b.WriteString("    for (let i = 0; i < v1.length; i++) v1[i] = (i * 7 - 11);\n")
			switch arg % 5 {
			case 0:
				b.WriteString("    v2.set(v1.subarray(0, 10));\n")
			case 1:
				b.WriteString("    v1.copyWithin(2, 0, 8);\n")
			case 2:
				b.WriteString("    v1.reverse(); v2.sort();\n")
			case 3:
				fmt.Fprintf(&b, "    v1.constructor = { [Symbol.species](n) { return new %s(buf, %d, n); } };\n", ctor, shift*bpe)
				b.WriteString("    out.push(Array.from(v1.slice(0, 10)));\n")
			default:
				b.WriteString("    out.push(v1.join(','), Array.from(v2.toReversed()));\n")
			}
			b.WriteString("    out.push(Array.from(v1), Array.from(v2));\n")
			b.WriteString("  }\n")
		case 2:
			// Array fast paths vs Proxy / getters / sparse holes.
			b.WriteString("  {\n")
			if arg%2 == 0 {
				b.WriteString("    const a = [1, , 3, 4, 5];\n")
				b.WriteString("    Object.defineProperty(a, 1, { get() { log.push('g1'); return 20; }, enumerable: true, configurable: true });\n")
			} else {
				b.WriteString("    const target = [10, 20, 30, 40, 50];\n")
				b.WriteString("    const a = new Proxy(target, { get(t, k, r) { log.push(String(k)); return Reflect.get(t, k, r); } });\n")
			}
			switch arg % 5 {
			case 0:
				b.WriteString("    out.push(Array.prototype.join.call(a, '-'));\n")
			case 1:
				b.WriteString("    out.push(Array.prototype.slice.call(a, 1, 4));\n")
			case 2:
				b.WriteString("    out.push(Array.prototype.concat.call(a, [6, 7]));\n")
			case 3:
				b.WriteString("    out.push(Array.prototype.indexOf.call(a, 30), Array.prototype.includes.call(a, 20));\n")
			default:
				b.WriteString("    out.push(Array.from(a));\n")
			}
			b.WriteString("  }\n")
		case 3:
			// Object.assign / entries / values / freeze / seal with getters & Proxy.
			b.WriteString("  {\n")
			b.WriteString("    const src = { a: 1, get b() { log.push('ob'); return 2; }, c: 3 };\n")
			if arg%2 == 0 {
				b.WriteString("    const p = new Proxy(src, { getOwnPropertyDescriptor(t, k) { log.push('d:' + String(k)); return Reflect.getOwnPropertyDescriptor(t, k); } });\n")
				b.WriteString("    out.push(Object.assign({ a: 0, z: 9 }, p), Object.entries(p), Object.values(p));\n")
			} else {
				b.WriteString("    const o = Object.assign({ x: 1 }, src);\n")
				b.WriteString("    Object.seal(o); Object.freeze(o);\n")
				b.WriteString("    out.push(o, Object.isSealed(o), Object.isFrozen(o), Object.keys(o));\n")
			}
			b.WriteString("  }\n")
		case 4:
			// JSON.stringify / JSON.parse with getters, toJSON, and Proxy.
			b.WriteString("  {\n")
			b.WriteString("    const obj = { a: 1, get b() { log.push('jb'); return [2, 3]; }, c: { toJSON() { log.push('tj'); return 'ok'; } } };\n")
			b.WriteString("    const p = new Proxy(obj, { get(t, k, r) { log.push('jp:' + String(k)); return Reflect.get(t, k, r); } });\n")
			b.WriteString("    const s = JSON.stringify(p);\n")
			b.WriteString("    out.push(s, JSON.parse(s));\n")
			b.WriteString("  }\n")
		case 5:
			// String / Map / Set fast paths.
			b.WriteString("  {\n")
			b.WriteString("    const m = new Map([['a', 1], ['b', 2], ['c', 3]]);\n")
			b.WriteString("    const s = new Set([1, 2, 3, 2]);\n")
			b.WriteString("    const g = Map.groupBy([1, 2, 3, 4, 5], x => x % 2);\n")
			b.WriteString("    out.push(Array.from(new Map(m).entries()), Array.from(new Set(s).values()), Array.from(g.entries()));\n")
			b.WriteString("    out.push('hello-world-test'.split('-').join(':'));\n")
			b.WriteString("  }\n")
		case 6:
			// Post-warmup IC mutations: ctor.prototype reassignment, custom/proxy instanceof,
			// and compound += across data-to-accessor property transitions.
			b.WriteString("  {\n")
			switch arg % 3 {
			case 0:
				b.WriteString("    function C(v) { this.v = v; }\n")
				b.WriteString("    C.prototype.tag = 'old';\n")
				b.WriteString("    function make(v) { return new C(v); }\n")
				b.WriteString("    function check(o) { return o instanceof C; }\n")
				b.WriteString("    const first = make(1);\n")
				b.WriteString("    for (let k = 0; k < 4; k++) {\n")
				b.WriteString("      if (k === 2) C.prototype = { tag: 'new' };\n")
				b.WriteString("      const cur = make(k);\n")
				b.WriteString("      out.push(cur.v, cur.tag, check(cur), check(first));\n")
				b.WriteString("    }\n")
			case 1:
				b.WriteString("    function Base() {}\n")
				b.WriteString("    const pProto = new Proxy(Base.prototype, { getPrototypeOf(t) { log.push('gp'); return Reflect.getPrototypeOf(t); } });\n")
				b.WriteString("    const child = Object.create(pProto);\n")
				b.WriteString("    const custom = { [Symbol.hasInstance](x) { log.push('hi'); return x != null && x.ok === true; } };\n")
				b.WriteString("    function inst(x, c) { return x instanceof c; }\n")
				b.WriteString("    for (let k = 0; k < 4; k++) {\n")
				b.WriteString("      out.push(inst(child, Base), inst({ ok: k % 2 === 0 }, custom), inst(1, Base));\n")
				b.WriteString("    }\n")
			default:
				b.WriteString("    const o = { x: 1 };\n")
				b.WriteString("    const a = [10, 20, 30];\n")
				b.WriteString("    function bump(obj, arr, d) { obj.x += d; arr[1] += d; return [obj.x, arr[1]]; }\n")
				b.WriteString("    for (let k = 0; k < 4; k++) {\n")
				b.WriteString("      if (k === 2) {\n")
				b.WriteString("        let vx = o.x;\n")
				b.WriteString("        Object.defineProperty(o, 'x', { get() { log.push('gx'); return vx; }, set(v) { log.push('sx'); vx = v + 1; }, configurable: true });\n")
				b.WriteString("        let va = a[1];\n")
				b.WriteString("        Object.defineProperty(a, 1, { get() { log.push('g1'); return va; }, set(v) { log.push('s1'); va = v + 2; }, configurable: true });\n")
				b.WriteString("      }\n")
				b.WriteString("      out.push(bump(o, a, k + 1));\n")
				b.WriteString("    }\n")
			}
			b.WriteString("  }\n")
		}
	}

	b.WriteString("  return [out, log];\n")
	b.WriteString("})()\n")
	return b.String()
}

func buildLimitOrderScript(data []byte, bufLimit int64, strLimit int) string {
	var b strings.Builder
	b.WriteString("(() => {\n")
	b.WriteString("  const res = [];\n")
	b.WriteString("  const log = [];\n")
	b.WriteString("  function run(fn) { try { return ['ok', fn()]; } catch (e) { return [e.name]; } }\n")

	sel := data[0] % 4
	// 1. Array.prototype.join with index 0 throwing TypeError vs RangeError overflow.
	elemLen := strLimit + 2
	fmt.Fprintf(&b, `
  res.push(run(() => Array.prototype.join.call({
    length: %d,
    get 0() { log.push('idx0-throw'); throw new TypeError('from-0'); },
    get 1() { log.push('idx1'); return 'x'.repeat(%d); },
  }, ',')));
`, elemLen, strLimit)

	// 2. Array.prototype.join with index 0 returning valid string and overflowing at later index.
	fmt.Fprintf(&b, `
  res.push(run(() => Array.prototype.join.call({
    length: %d,
    get 0() { log.push('idx0-ok'); return 'ab'; },
    get 1() { log.push('idx1-ok'); return 'cd'; },
    get 2() { log.push('idx2-ok'); return 'ef'; },
  }, ',')));
`, strLimit+3)

	// 3. TypedArray constructor buffer-limit (RangeError) vs content-type (TypeError) ordering.
	overCount := int(bufLimit/8) + 2
	underCount := max(1, int(bufLimit/8))
	fmt.Fprintf(&b, "  res.push(run(() => new BigInt64Array(new Uint8Array(%d))));\n", overCount)
	fmt.Fprintf(&b, "  res.push(run(() => new BigInt64Array(new Uint8Array(%d))));\n", underCount)
	fmt.Fprintf(&b, "  res.push(run(() => new ArrayBuffer(%d)));\n", bufLimit+1)

	// 4. String.repeat / concat / TypedArray.join / conversions / short-string += / toWellFormed under shrunk string limit.
	num := []int{5, 42, 500, 12345, 123456789}[int(data[1])%5]
	fmt.Fprintf(&b, "  res.push(run(() => String(%d)));\n", num)
	fmt.Fprintf(&b, "  res.push(run(() => '' + %d));\n", num)
	fmt.Fprintf(&b, "  res.push(run(() => %d + ''));\n", num)
	fmt.Fprintf(&b, "  res.push(run(() => (%d).toString()));\n", num)
	b.WriteString("  res.push(run(() => { let s = 'abc'; const a = s; s += 'defg'; return [a, s]; }));\n")
	b.WriteString("  res.push(run(() => { let s = 'abc'; const a = s; s = 'de' + s; return [a, s]; }));\n")
	b.WriteString("  res.push(run(() => 'ab\\uD800cd'.toWellFormed()));\n")
	switch sel {
	case 0:
		fmt.Fprintf(&b, "  res.push(run(() => 'ab'.repeat(%d)));\n", strLimit+1)
	case 1:
		fmt.Fprintf(&b, "  res.push(run(() => new Uint8Array(%d).join(',')));\n", min(int(bufLimit), strLimit+2))
	case 2:
		fmt.Fprintf(&b, "  res.push(run(() => 'a'.repeat(%d) + 'b'.repeat(%d)));\n", strLimit, 2)
	default:
		fmt.Fprintf(&b, "  res.push(run(() => JSON.stringify('a'.repeat(%d))));\n", strLimit)
	}

	b.WriteString("  return [res, log];\n")
	b.WriteString("})()\n")
	return b.String()
}
