// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	intlbuiltin "github.com/hajimehoshi/ekuma/internal/builtin/intl"
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/intl/calendar"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/temporal"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func newDiffContext(tb testing.TB) *engine.ExecutionContext {
	tb.Helper()
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	return cx
}

func newDiffContextTier(tb testing.TB, tier uint8) *engine.ExecutionContext {
	tb.Helper()
	cx := newDiffContext(tb)
	engine.SetExecTier(cx, tier)
	return cx
}

// snapshotOutcome converts the result or error of evaluating a script in cx into a canonical
// string comparing primitive types, -0 vs +0, NaN, array holes, TypedArray elements, plain object
// properties, and thrown JS error types.
func snapshotOutcome(cx *engine.ExecutionContext, v heap.Value, err error) string {
	return snapshotOutcomeMode(cx, v, err, false)
}

func snapshotOutcomeWithStack(cx *engine.ExecutionContext, v heap.Value, err error) string {
	return snapshotOutcomeMode(cx, v, err, true)
}

func snapshotOutcomeMode(cx *engine.ExecutionContext, v heap.Value, err error, includeStack bool) string {
	var out string
	cx.Run(func() {
		if err != nil {
			if ex, ok := errors.AsType[*heap.Error](err); ok {
				out = "THROW:" + snapshotErrorMode(cx, ex.Value, includeStack)
				return
			}
			out = "ERR:" + err.Error()
			return
		}
		out = "OK:" + snapshotValue(cx, v, map[*heap.Object]int{}, 0)
	})
	return out
}

var stackLocPattern = regexp.MustCompile(`:\d+:\d+`)

func snapshotError(cx *engine.ExecutionContext, v heap.Value) string {
	return snapshotErrorMode(cx, v, false)
}

func snapshotErrorMode(cx *engine.ExecutionContext, v heap.Value, includeStack bool) string {
	if v.IsObject() {
		o := v.Object()
		lookupString := func(prop string) (string, bool) {
			key := heap.NamedKey(cx.Intern(wtf8.String(prop)))
			// Walk prototype chain without invoking JS getters.
			for cur := o; cur != nil; cur = cx.ProtoOf(cur) {
				if d, ok := cx.GetOwnProperty(cur, key); ok && !d.IsAccessor() && d.Value().IsString() {
					return string(d.Value().String()), true
				}
			}
			return "", false
		}
		name, hasName := lookupString("name")
		if !hasName {
			return "Object"
		}
		if !includeStack {
			return name
		}
		msg, _ := lookupString("message")
		var locs []string
		if stack, ok := cx.ErrorStack(v); ok {
			locs = stackLocPattern.FindAllString(stack.Str, -1)
		}
		return fmt.Sprintf("%s:%q@%s", name, msg, strings.Join(locs, ","))
	}
	return snapshotValue(cx, v, map[*heap.Object]int{}, 0)
}

func snapshotValue(cx *engine.ExecutionContext, v heap.Value, seen map[*heap.Object]int, depth int) string {
	switch {
	case v.IsUndefined():
		return "undefined"
	case v.IsNull():
		return "null"
	case v.IsBool():
		if heap.ToBoolean(v) {
			return "true"
		}
		return "false"
	case v.IsNumber():
		n := v.Number()
		if math.IsNaN(n) {
			return "NaN"
		}
		if n == 0 {
			if math.Signbit(n) {
				return "-0"
			}
			return "0"
		}
		return strconv.FormatFloat(n, 'g', -1, 64)
	case v.IsString():
		return strconv.Quote(string(v.String()))
	case v.IsBigInt():
		return v.BigInt().String() + "n"
	case v.IsSymbol():
		return "Symbol"
	case !v.IsObject():
		return fmt.Sprintf("<%v>", v)
	}

	o := v.Object()
	if id, ok := seen[o]; ok {
		return fmt.Sprintf("<ref#%d>", id)
	}
	if depth >= 8 {
		return "<depth>"
	}
	seen[o] = len(seen)

	if heap.ObjectFn(o) != nil {
		return "Function"
	}

	var b strings.Builder
	switch heap.ObjectClass(o) {
	case heap.ClassArray:
		b.WriteByte('[')
		n := heap.ObjectLength(o)
		limit := min(n, uint32(64))
		for idx := range limit {
			if idx > 0 {
				b.WriteByte(',')
			}
			if d, ok := cx.GetOwnProperty(o, heap.IndexKey(idx)); ok {
				if d.IsAccessor() {
					b.WriteString("<acc>")
				} else {
					b.WriteString(snapshotValue(cx, d.Value(), seen, depth+1))
				}
			} else {
				b.WriteString("<hole>")
			}
		}
		if n > limit {
			fmt.Fprintf(&b, ",...(%d)", n)
		}
		b.WriteByte(']')
	case heap.ClassTypedArray:
		b.WriteString("TA[")
		keys := cx.OwnKeys(o)
		limit := min(len(keys), 64)
		for idx := range limit {
			if idx > 0 {
				b.WriteByte(',')
			}
			if d, ok := cx.GetOwnProperty(o, keys[idx]); ok {
				b.WriteString(snapshotValue(cx, d.Value(), seen, depth+1))
			}
		}
		if len(keys) > limit {
			fmt.Fprintf(&b, ",...(%d)", len(keys))
		}
		b.WriteByte(']')
	default:
		b.WriteByte('{')
		keys := cx.OwnKeys(o)
		for idx, k := range keys {
			if idx > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.Quote(string(cx.KeyString(k))))
			b.WriteByte(':')
			if d, ok := cx.GetOwnProperty(o, k); ok {
				if d.IsAccessor() {
					b.WriteString("<acc>")
				} else {
					b.WriteString(snapshotValue(cx, d.Value(), seen, depth+1))
				}
			} else {
				b.WriteString("<missing>")
			}
		}
		b.WriteByte('}')
	}
	return b.String()
}

func newSlowRefContext(tb testing.TB) *engine.ExecutionContext {
	tb.Helper()
	cx := newDiffContextTier(tb, engine.ExecTierSlow)
	engine.SetBypassAllFastPaths(cx, true)
	return cx
}

func assertFusionDiff(tb testing.TB, cxFast, cxQuiet, cxRef, cxUnopt *engine.ExecutionContext, src string) {
	tb.Helper()
	u, err := engine.ParseUnboundScript(nil, unicodeversion.Default(), "fusion_diff.js", src)
	if err != nil {
		tb.Fatalf("ParseUnboundScript failed: %v\nsource:\n%s", err, src)
	}
	fastScript := cxFast.BindScript(u)
	quietScript := cxQuiet.BindScript(u)
	refScript, err := engine.BindUnfusedScript(cxRef, u)
	if err != nil {
		tb.Fatalf("BindUnfusedScript failed: %v\nsource:\n%s", err, src)
	}
	unoptScript, err := engine.ParseUnoptimizedScript(cxUnopt, "fusion_diff.js", wtf8.FromValidUTF8(nil, src))
	if err != nil {
		tb.Fatalf("ParseUnoptimizedScript failed: %v\nsource:\n%s", err, src)
	}
	fastVal, _, fastErr := fastScript.ScriptEvaluation()
	quietVal, _, quietErr := quietScript.ScriptEvaluation()
	refVal, _, refErr := refScript.ScriptEvaluation()
	unoptVal, _, unoptErr := unoptScript.ScriptEvaluation()

	gotFast := snapshotOutcomeWithStack(cxFast, fastVal, fastErr)
	gotQuiet := snapshotOutcomeWithStack(cxQuiet, quietVal, quietErr)
	gotRef := snapshotOutcomeWithStack(cxRef, refVal, refErr)
	gotUnopt := snapshotOutcomeWithStack(cxUnopt, unoptVal, unoptErr)
	if gotFast != gotRef {
		tb.Errorf("fast vs slow-unfused mismatch:\n  fast: %s\n  ref:  %s\nsource:\n%s", gotFast, gotRef, src)
	}
	if gotQuiet != gotRef {
		tb.Errorf("quiet vs slow-unfused mismatch:\n  quiet: %s\n  ref:   %s\nsource:\n%s", gotQuiet, gotRef, src)
	}
	if gotUnopt != gotRef {
		tb.Errorf("slow-unoptimized vs slow-unfused mismatch:\n  unopt: %s\n  ref:   %s\nsource:\n%s", gotUnopt, gotRef, src)
	}
}

func TestFusionDifferential(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "CompoundAddAccessorRecursion",
			src: `(function() {
				const depth = 500;
				const step = 1;

				let rem1 = depth;
				const o1 = {
					get x() {
						if (rem1 > 0) {
							rem1--;
							o1.x += step;
						}
						return 1;
					},
					set x(v) {}
				};
				o1.x += step;

				let rem2 = depth;
				let last2 = 0;
				const o2 = {
					get x() { return 1; },
					set x(v) {
						last2 = v;
						if (rem2 > 0) {
							rem2--;
							o2.x += step;
						}
					}
				};
				o2.x += step;

				let rem3 = depth;
				const o3 = {};
				Object.defineProperty(o3, 0, {
					get() {
						if (rem3 > 0) {
							rem3--;
							o3[0] += step;
						}
						return 1;
					},
					set(v) {}
				});
				o3[0] += step;

				let rem4 = depth;
				const k4 = "prop";
				const o4 = {
					get prop() {
						if (rem4 > 0) {
							rem4--;
							o4[k4] += step;
						}
						return 1;
					},
					set prop(v) {}
				};
				o4[k4] += step;

				let rem5 = depth;
				let last5 = 0;
				const k5 = "prop";
				const o5 = {
					get prop() { return 1; },
					set prop(v) {
						last5 = v;
						if (rem5 > 0) {
							rem5--;
							o5[k5] += step;
						}
					}
				};
				o5[k5] += step;

				const sym = Symbol("s");
				let rem6g = depth;
				const o6g = {};
				Object.defineProperty(o6g, sym, {
					get() {
						if (rem6g > 0) {
							rem6g--;
							o6g[sym] += step;
						}
						return 1;
					},
					set(v) {}
				});
				o6g[sym] += step;

				let rem6s = depth;
				let last6s = 0;
				const o6s = {};
				Object.defineProperty(o6s, sym, {
					get() { return 1; },
					set(v) {
						last6s = v;
						if (rem6s > 0) {
							rem6s--;
							o6s[sym] += step;
						}
					}
				});
				o6s[sym] += step;

				return [rem1, rem2, last2, rem3, rem4, rem5, last5, rem6g, rem6s, last6s];
			})()`,
		},
		{
			name: "DirectSingleArgCallErrorMessages",
			src: `(function() {
				const out = [];

				// 1. Untaken if branch must not leak property name into OpCall1 TypeError.
				(function() {
					const o = { secretName: 999 };
					function run(cond) {
						let f = 123;
						if (cond) {
							f = o.secretName;
						}
						f(1);
					}
					try {
						run(false);
					} catch (e) {
						out.push([e instanceof TypeError, e.message]);
					}
				})();

				// 2. Aborted try block must not leak property name into OpCall1 TypeError.
				(function() {
					const o = { hiddenProp: 999 };
					function run() {
						let f = 456;
						try {
							throw new Error("abort");
							f = o.hiddenProp;
						} catch (e) {}
						f(1);
					}
					try {
						run();
					} catch (e) {
						out.push([e instanceof TypeError, e.message]);
					}
				})();

				// 3. Copied global into a local variable must report the value, not the global name.
				(function() {
					globalThis.copiedGlobalNotFn = 789;
					try {
						function run() {
							let f = copiedGlobalNotFn;
							f(1);
						}
						try {
							run();
						} catch (e) {
							out.push([e instanceof TypeError, e.message]);
						}
					} finally {
						delete globalThis.copiedGlobalNotFn;
					}
				})();

				// 4. OpCallGlobal1 preserves the global name in its TypeError message.
				(function() {
					globalThis.directGlobalNotFn = 123;
					try {
						function run() {
							directGlobalNotFn(1);
						}
						try {
							run();
						} catch (e) {
							out.push([e instanceof TypeError, e.message]);
						}
					} finally {
						delete globalThis.directGlobalNotFn;
					}
				})();

				return out;
			})()`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cxFast := newDiffContextTier(t, engine.ExecTierDefault)
			cxQuiet := newDiffContextTier(t, engine.ExecTierQuiet)
			cxRef := newSlowRefContext(t)
			cxUnopt := newSlowRefContext(t)
			assertFusionDiff(t, cxFast, cxQuiet, cxRef, cxUnopt, tc.src)
		})
	}
}

// The compiler normally follows OpGetGlobalOrUndef with typeof.
func TestFusionDifferentialGlobalOrUndef(t *testing.T) {
	prog, err := parser.ParseScript(`{ let sum = 1; sum += Infinity; sum; }`, parser.Options{})
	if err != nil {
		t.Fatal(err)
	}
	f, err := compiler.CompileScript(nil, prog, "global.js")
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for pc, in := range f.Code {
		if in.Op == bytecode.OpGetGlobal && in.FuseNext() {
			f.Code[pc].Op = bytecode.OpGetGlobalOrUndef
			found = true
		}
	}
	if !found {
		t.Fatal("missing fused global read")
	}
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	run := func(cx *engine.ExecutionContext, fn *bytecode.Func) string {
		v, _, err := engine.BindScriptFunc(cx, fn).ScriptEvaluation()
		return snapshotOutcomeWithStack(cx, v, err)
	}
	want := run(newSlowRefContext(t), engine.UnfuseFunc(f))
	for _, tier := range []uint8{engine.ExecTierDefault, engine.ExecTierQuiet} {
		if got := run(newDiffContextTier(t, tier), f); got != want {
			t.Errorf("tier %d: got %s, want %s", tier, got, want)
		}
	}
}

func TestUnfuseFuncStripsFusionsAndShortcuts(t *testing.T) {
	src := `
		function unroll(a, i, j, k, s) { s += a[++i]; s += a[++j]; s += a[++k]; return s; }
		function post(a, i) { return a[i++] & 7; }
		function chain(o) { return o.a.b; }
		function propAdd(o, x) { o.x += x; return o.x; }
		function mulAdd(a, b, c) { return a * b + c; }
		function mulSub(a, b, c) { return c - a * b; }
		function clone(a) { return { ...a }; }
		function leaf(a, b) { return a + b; }
		function retProp() { return this.x; }
		function Simple(x, y) { this.x = x; this.y = y; }
		function Fwd() { this.init.apply(this, arguments); }
		Fwd.prototype.init = function(x) { this.x = x; };
		({ unroll, post, chain, propAdd, mulAdd, mulSub, clone, leaf, retProp, Simple, Fwd });
	`
	u, err := engine.ParseUnboundScript(nil, unicodeversion.Default(), "strip.js", src)
	if err != nil {
		t.Fatal(err)
	}
	cxFast := newDiffContext(t)
	cxRef := newDiffContext(t)
	sFast := cxFast.BindScript(u)
	sRef, err := engine.BindUnfusedScript(cxRef, u)
	if err != nil {
		t.Fatal(err)
	}
	vFast, _, err := sFast.ScriptEvaluation()
	if err != nil {
		t.Fatal(err)
	}
	vRef, _, err := sRef.ScriptEvaluation()
	if err != nil {
		t.Fatal(err)
	}

	// Verify the reference functions have no fusion flags, fused opcodes, or FuncProto shortcuts.
	cxRef.Run(func() {
		o := vRef.Object()
		for _, name := range []string{"unroll", "post", "chain", "propAdd", "mulAdd", "mulSub", "clone", "leaf", "retProp", "Simple", "Fwd"} {
			fv := cxRef.Get(o, heap.NamedKey(cxRef.Intern(wtf8.String(name))))
			fp := heap.ObjectFn(fv.Object()).Code()
			if err := fp.Func.Validate(); err != nil {
				t.Errorf("%s: unfused Validate failed: %v", name, err)
			}
			for pc, in := range fp.Code() {
				if in.FuseNext() || in.FuseCompound() || in.Flags&bytecode.FlagUnrollIncGetIndex != 0 {
					t.Errorf("%s[%d]: fusion flag remained set: %+v", name, pc, in)
				}
				switch in.Op {
				case bytecode.OpGetPropChain, bytecode.OpGetPropAdd:
					t.Errorf("%s[%d]: fused opcode %v was not demoted", name, pc, in.Op)
				}
			}
			if fp.LeafKind() != heap.LeafNone || fp.ReturnedProperty() != nil || fp.SimpleCtor() != nil || fp.ForwardCtor() != nil || fp.SimpleNewWrapper() != nil {
				t.Errorf("%s: shortcuts remained enabled: LeafKind=%v ReturnedProperty=%v SimpleCtor=%v ForwardCtor=%v SimpleNewWrapper=%v",
					name, fp.LeafKind(), fp.ReturnedProperty() != nil, fp.SimpleCtor() != nil, fp.ForwardCtor() != nil, fp.SimpleNewWrapper() != nil)
			}
		}
	})

	// Verify the normal build actually has the expected shortcuts so the differential is meaningful.
	cxFast.Run(func() {
		o := vFast.Object()
		getFP := func(name string) *heap.FuncProto {
			fp := heap.ObjectFn(cxFast.Get(o, heap.NamedKey(cxFast.Intern(wtf8.String(name)))).Object()).Code()
			fp.Prepare()
			return fp
		}
		if getFP("leaf").LeafKind() == heap.LeafNone {
			t.Error("expected leaf to have LeafKind != LeafNone")
		}
		if getFP("retProp").ReturnedProperty() == nil {
			t.Error("expected retProp to have ReturnedProperty != nil")
		}
		if getFP("Simple").SimpleCtor() == nil {
			t.Error("expected Simple to have SimpleCtor != nil")
		}
		if getFP("Fwd").ForwardCtor() == nil {
			t.Error("expected Fwd to have ForwardCtor != nil")
		}
		var hasCloneFuse, hasUnrollFlag bool
		for _, in := range getFP("clone").Code() {
			if in.Op == bytecode.OpNewObject && in.FuseNext() {
				hasCloneFuse = true
			}
		}
		if !hasCloneFuse {
			t.Error("expected clone to have OpNewObject with FuseNext=true")
		}
		for _, in := range getFP("unroll").Code() {
			if in.Op == bytecode.OpIncGetIndexAdd && in.Flags&bytecode.FlagUnrollIncGetIndex != 0 {
				hasUnrollFlag = true
			}
		}
		if !hasUnrollFlag {
			t.Error("expected unroll to have OpIncGetIndexAdd with FlagUnrollIncGetIndex set")
		}
		var hasMulSub bool
		for _, in := range getFP("mulSub").Code() {
			if in.Op == bytecode.OpMulSub {
				hasMulSub = true
			}
		}
		if !hasMulSub {
			t.Error("expected mulSub to have OpMulSub")
		}
	})
}

const fusionTemplates = 29

// buildFuzzedFusionProgram deterministically synthesizes a small JS test program from data
// using a tiny 4-variable pool (a, b, i, s) so registers aggressively alias receivers, keys,
// accumulators, and assignment targets across all storage kinds and fusion/shortcut patterns.
func buildFuzzedFusionProgram(data []byte) string {
	pos := 0
	nextByte := func() byte {
		if len(data) == 0 {
			return 0
		}
		b := data[pos%len(data)]
		pos++
		return b
	}
	vars := [4]string{"a", "b", "i", "s"}
	pickVar := func() string { return vars[nextByte()&3] }
	pickInit := func(kind byte) string {
		switch kind % 10 {
		case 0:
			return `[0.5, 1.5, 2.5, 3.5, 4.5, 5.5, 6.5, 7.5]` // PackedNums
		case 1:
			return `[0, 1, 2, 3, 4, 5, 6, 7]` // PackedInts
		case 2:
			return `[1, "2", { x: 3 }, , 5, 6, 7, 8]` // Unpacked + hole
		case 3:
			return `new Float64Array([0.5, 1.5, 2.5, 3.5, 4.5, 5.5])` // TypedArray float
		case 4:
			return `new Int32Array([0, 1, 2, 3, 4, 5])` // TypedArray int
		case 5:
			return `{ x: 1, y: 2, next: { x: 3, y: 4, next: { x: 5, y: 6 } } }` // Plain nested object
		case 6:
			return `Object.assign(Object.create(proto), { y: 2 })` // Prototype-inheriting object
		case 8:
			return `{ valueOf() { return 5; } }`
		case 9:
			return `"str"`
		default:
			return `2` // Number (triggers non-object fallback / aliasing)
		}
	}

	var body strings.Builder
	nStmts := 2 + int(nextByte()%6)
	for range nStmts {
		op := nextByte() % fusionTemplates
		v0, v1, v2, v3 := pickVar(), pickVar(), pickVar(), pickVar()
		switch op {
		case 0:
			// 3x OpIncGetIndex + OpGetIndex + OpAdd candidate with arbitrary aliasing.
			fmt.Fprintf(&body, "  %s = %s + %s[++%s] + %s[++%s] + %s[++%s];\n",
				v0, v1, v2, v3, v2, pickVar(), v2, pickVar())
		case 1:
			// Receiver overwritten right before 3x OpIncGetIndex chain.
			fmt.Fprintf(&body, "  %s = %s[++%s];\n  %s = %s + %s + %s[++%s] + %s[++%s];\n",
				v0, v0, v1, v2, v3, v0, v0, pickVar(), v0, pickVar())
		case 2:
			// Prefix / postfix increment index reads with bitwise ops.
			fmt.Fprintf(&body, "  %s = (%s[%s++] & 7) + (%s[++%s] >> 1);\n",
				v0, v1, v2, v1, v3)
		case 3:
			// Compound index update (variable key).
			fmt.Fprintf(&body, "  %s = (%s[%s] += %s);\n", v0, v1, v2, v3)
		case 4:
			// Compound index update (constant key + ++).
			fmt.Fprintf(&body, "  %s[0] += %s; ++%s[1];\n", v0, v1, v0)
		case 5:
			// PostInc + BitAndK + SetIndex triple.
			fmt.Fprintf(&body, "  %s[%s++] = %s & 255;\n", v0, v1, v2)
		case 6:
			// BitAndK + ShlK + Add pair.
			fmt.Fprintf(&body, "  %s = ((%s[%s] & 15) << 1) + %s;\n", v0, v1, v2, v3)
		case 7:
			// OpGetPropChain.
			fmt.Fprintf(&body, "  %s = %s.next.x;\n", v0, v1)
		case 8:
			// OpGetPropAdd.
			fmt.Fprintf(&body, "  %s = (%s.x += %s); %s.x++;\n", v0, v1, v2, v1)
		case 9:
			// OpNewObject + OpCopyProps (including self-cloning a = { ...a }).
			fmt.Fprintf(&body, "  %s = { ...%s };\n", v0, v1)
		case 10:
			// OpMulAdd.
			fmt.Fprintf(&body, "  %s = %s * %s + %s;\n", v0, v1, v2, v3)
		case 11:
			// LeafKind + ReturnedProperty calls.
			fmt.Fprintf(&body, "  %s = leafAdd(%s, %s); %s = retX.call(%s);\n", v0, v1, v2, v3, v1)
		case 12:
			// SimpleCtor + ForwardCtor + afterSimpleNew.
			fmt.Fprintf(&body, "  %s = new Pair(new Pt(%s, %s), new Fwd(%s, %s));\n", v0, v1, v2, v2, v3)
		case 13:
			// Quiet exec entry followed by object clone spread.
			fmt.Fprintf(&body, "  %s = qMap.get(%s); %s = { ...%s };\n", v0, v1, v2, v3)
		case 14:
			fmt.Fprintf(&body, "  %s += (%s & 7) << 1;\n", v0, v1)
		case 15:
			fmt.Fprintf(&body, "  %s &= 7; %s = %s << 1; %s += %s;\n", v0, v1, v0, v2, v1)
		case 16:
			fmt.Fprintf(&body, "  %s &= 7; %s += %s << 1;\n", v0, v1, v0)
		case 17:
			fmt.Fprintf(&body, "  %s = (%s >> 1) + (%s >> 2);\n", v0, v1, v2)
		case 18:
			fmt.Fprintf(&body, "  %s[%s] = (%s * %s + %s) * %s;\n", v0, v1, v2, v3, pickVar(), pickVar())
		case 19:
			fmt.Fprintf(&body, "  %s[%s] = %s - %s * %s;\n", v0, v1, v2, v3, pickVar())
		case 20:
			fmt.Fprintf(&body, "  %s[0] = %s; %s[1] = %s;\n", v0, v1, v0, v2)
		case 21:
			fmt.Fprintf(&body, "  if (!(%s instanceof Pt)) %s = new Pt(%s, %s);\n", v0, v1, v2, v3)
		case 22:
			fmt.Fprintf(&body, "  %s += %s.valueOf(); %s += leafAdd(%s, %s);\n", v0, v1, v2, v3, pickVar())
		case 23:
			fmt.Fprintf(&body, "  %s[%s] -= %s; %s[1] -= 2; --%s[0];\n", v0, v1, v2, v3, v0)
		case 24:
			fmt.Fprintf(&body, "  %s += %s[%s + %s]; %s += %s.length;\n", v0, v1, v2, v3, v2, v1)
		case 25:
			fmt.Fprintf(&body, "  %s[%s] = %s * %s; %s[%s] = %s & 7;\n", v0, v1, v2, v3, v0, v1, v2)
		case 26:
			fmt.Fprintf(&body, "  %s += arguments[%s]; %s += arguments.length; %s += arguments[1];\n", v0, v1, v2, v3)
		case 27:
			fmt.Fprintf(&body, "  %s += %s * 3; %s += %s & 7; %s += %s >> 1;\n", v0, v1, v2, v3, v0, v2)
		case 28:
			fmt.Fprintf(&body, "  %s += bounded(%s);\n", v0, v1)
		}
	}

	initA := pickInit(nextByte())
	initB := pickInit(nextByte())
	initI := int(nextByte() % 4)
	initS := int(nextByte()%5) - 1

	return fmt.Sprintf(`(function() {
  const proto = { x: 11, y: 22, next: { x: 33, y: 44 } };
  const qMap = new Map([[0, 10], [1, 20], [2, 30]]);
  function leafAdd(x, y) { return x + y; }
  function retX() { return this.x; }
  function Pt(x, y) { this.x = x; this.y = y; }
  function Pair(a, b) { this.a = a; this.b = b; }
  function Fwd() { this.init.apply(this, arguments); }
  Fwd.prototype.init = function(x, y) { this.x = x; this.y = y; };
  const bounded = (function() {
    const limit = 3;
    return function(x) {
      let sum = limit;
      for (let j = 0; j < limit; j++) {
        sum += x;
        if (false) { with ({}) {} }
      }
      return sum;
    };
  })();
  function target(a, b, i, s) {
    try {
%s      return ["ok", a, b, i, s];
    } catch (e) {
      return ["err", e && e.name ? e.name : String(e), a, b, i, s];
    }
  }
  const results = [];
  for (let iter = 0; iter < 4; iter++) {
    const a0 = %s;
    const b0 = %s;
    results.push([target(a0, b0, %d + (iter & 1), %d + iter), a0, b0]);
  }
  return results;
})()`, body.String(), initA, initB, initI, initS)
}

func TestForwardCtorReturnThisStackPosition(t *testing.T) {
	const src = `
function F() {
	this.init.apply(this, arguments);
	return this;
}
F.prototype.init = function(shouldThrow) {
	if (shouldThrow) {
		throw new Error("boom");
	}
	this.stack = new Error("trace").stack;
};
function capture(fn) {
	try {
		return fn().stack;
	} catch (e) {
		return e.stack;
	}
}
function fFrame(stack) {
	for (const line of stack.split("\n")) {
		if (line.includes("new F ") || line.includes("at F ")) {
			return line.trim();
		}
	}
	return "";
}
// Warm the ForwardCtor cache, then compare cached new F() against Reflect.construct.
new F(false);
const cachedCapture = fFrame(capture(() => new F(false)));
const reflectCapture = fFrame(capture(() => Reflect.construct(F, [false])));
const cachedThrow = fFrame(capture(() => new F(true)));
const reflectThrow = fFrame(capture(() => Reflect.construct(F, [true])));
({
	F,
	cachedCapture,
	reflectCapture,
	cachedThrow,
	reflectThrow,
	captureEq: cachedCapture !== "" && cachedCapture === reflectCapture,
	throwEq: cachedThrow !== "" && cachedThrow === reflectThrow,
})
`
	for _, tc := range []struct {
		name     string
		trailing bool
		wantLen  int
	}{
		{
			name:    "6InstrReturnThis",
			wantLen: 6,
		},
		{
			name:     "7InstrTrailingReturnUndef",
			trailing: true,
			wantLen:  7,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eval := func(cx *engine.ExecutionContext) (heap.Value, error) {
				if !tc.trailing {
					return runScript(cx, "forward_ctor.js", src)
				}
				s, err := engine.ParseScriptWithTrailingReturnUndef(cx, "forward_ctor.js", wtf8.FromValidUTF8(nil, src), "F")
				if err != nil {
					return heap.Undefined, err
				}
				v, _, err := s.ScriptEvaluation()
				return v, err
			}

			cxFast := newDiffContextTier(t, engine.ExecTierDefault)
			cxQuiet := newDiffContextTier(t, engine.ExecTierQuiet)
			cxRef := newDiffContextTier(t, engine.ExecTierSlow)

			vFast, err := eval(cxFast)
			if err != nil {
				t.Fatalf("ExecTierDefault: %v", err)
			}
			vQuiet, err := eval(cxQuiet)
			if err != nil {
				t.Fatalf("ExecTierQuiet: %v", err)
			}
			vRef, err := eval(cxRef)
			if err != nil {
				t.Fatalf("ExecTierSlow: %v", err)
			}

			cxFast.Run(func() {
				o := vFast.Object()
				fp := heap.ObjectFn(cxFast.Get(o, heap.NamedKey(cxFast.Intern(wtf8.String("F")))).Object()).Code()
				fp.Prepare()
				if got := len(fp.Code()); got != tc.wantLen {
					t.Errorf("len(F.Code()) = %d, want %d", got, tc.wantLen)
				}
				if fp.Code()[5].Op != bytecode.OpReturn {
					t.Errorf("F.Code()[5].Op = %v, want OpReturn", fp.Code()[5].Op)
				}
				if tc.trailing && fp.Code()[6].Op != bytecode.OpReturnUndef {
					t.Errorf("F.Code()[6].Op = %v, want OpReturnUndef", fp.Code()[6].Op)
				}
				if fp.ForwardCtor() == nil {
					t.Error("expected F to have ForwardCtor != nil")
				}
				for _, key := range []string{"captureEq", "throwEq"} {
					got := cxFast.Get(o, heap.NamedKey(cxFast.Intern(wtf8.String(key))))
					if !heap.ToBoolean(got) {
						t.Errorf("%s = false, want true (cachedCapture=%q reflectCapture=%q cachedThrow=%q reflectThrow=%q)",
							key,
							cxFast.Get(o, heap.NamedKey(cxFast.Intern(wtf8.String("cachedCapture")))).String(),
							cxFast.Get(o, heap.NamedKey(cxFast.Intern(wtf8.String("reflectCapture")))).String(),
							cxFast.Get(o, heap.NamedKey(cxFast.Intern(wtf8.String("cachedThrow")))).String(),
							cxFast.Get(o, heap.NamedKey(cxFast.Intern(wtf8.String("reflectThrow")))).String(),
						)
					}
				}
			})

			snapFast := snapshotOutcome(cxFast, vFast, nil)
			snapQuiet := snapshotOutcome(cxQuiet, vQuiet, nil)
			snapRef := snapshotOutcome(cxRef, vRef, nil)
			if snapFast != snapRef {
				t.Errorf("ExecTierDefault != ExecTierSlow:\ndefault: %s\nslow:    %s", snapFast, snapRef)
			}
			if snapQuiet != snapRef {
				t.Errorf("ExecTierQuiet != ExecTierSlow:\nquiet: %s\nslow:  %s", snapQuiet, snapRef)
			}
		})
	}
}

func FuzzFusionDifferential(f *testing.F) {
	// Seed corpus covering each fusion template and aliasing pattern.
	seeds := [][]byte{
		{0, 0, 1, 2, 3, 0, 1, 2, 0, 1, 0, 0},
		{1, 0, 1, 2, 3, 0, 1, 2, 0, 0, 1, 0},
		{2, 0, 1, 2, 3, 1, 2, 3, 0, 1, 2, 1},
		{3, 0, 1, 2, 3, 4, 0, 1, 2, 3, 1, 2},
		{5, 0, 1, 2, 3, 6, 0, 1, 2, 3, 3, 4},
		{7, 0, 1, 2, 3, 8, 0, 1, 2, 3, 5, 6},
		{9, 0, 0, 0, 0, 13, 0, 0, 0, 0, 5, 5},
		{10, 0, 1, 2, 3, 11, 0, 1, 2, 3, 5, 6},
		{12, 0, 1, 2, 3, 12, 1, 2, 3, 0, 0, 1},
	}
	for op := byte(14); op < fusionTemplates; op++ {
		f.Add([]byte{0, op, 0, 2, 1, 3, 14, 3, 1, 0, 2, 1, 8, 0, 3})
	}
	for _, s := range seeds {
		f.Add(s)
	}

	cxFast := newDiffContextTier(f, engine.ExecTierDefault)
	cxQuiet := newDiffContextTier(f, engine.ExecTierQuiet)
	cxRef := newSlowRefContext(f)
	cxUnopt := newSlowRefContext(f)

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64 {
			data = data[:64]
		}
		src := buildFuzzedFusionProgram(data)
		assertFusionDiff(t, cxFast, cxQuiet, cxRef, cxUnopt, src)
	})
}

const diffScriptAssertPrelude = `
function assert(cond, msg) {
	if (!cond) throw new Error(msg || "assertion failed");
}
assert.sameValue = function(actual, expected, msg) {
	if (!Object.is(actual, expected)) throw new Error(msg || ("got " + String(actual) + ", want " + String(expected)));
};
assert.notSameValue = function(actual, unexpected, msg) {
	if (Object.is(actual, unexpected)) throw new Error(msg || ("unexpected " + String(actual)));
};
assert.throws = function(expectedCtor, fn, msg) {
	let threw = false;
	try { fn(); } catch (e) {
		threw = true;
		if (!(e instanceof expectedCtor)) throw new Error(msg || ("wrong error: " + e));
	}
	if (!threw) throw new Error(msg || "expected throw");
};
assert.compareArray = function(actual, expected, msg) {
	if (actual.length !== expected.length) throw new Error(msg || "length mismatch");
	for (let i = 0; i < expected.length; i++) assert.sameValue(actual[i], expected[i], msg);
};
`

func TestFusionDifferentialScripts(t *testing.T) {
	// Register Intl hooks and Temporal calendars only for the duration of this test so
	// other tests in package engine_test (such as TestLocaleComparePollsWithoutIntl) keep
	// observing the default no-Intl configuration.
	temporal.SetCalendars(calendar.Temporal)
	builtin.SetIntlHooks(builtin.IntlHooks{
		InitNamespace:            intlbuiltin.InstallNamespace,
		NumberToLocaleString:     intlbuiltin.NumberToLocaleString,
		BigIntToLocaleString:     intlbuiltin.BigIntToLocaleString,
		ArrayToLocaleString:      intlbuiltin.ArrayToLocaleString,
		TypedArrayToLocaleString: intlbuiltin.TypedArrayToLocaleString,
		DateToLocaleString:       intlbuiltin.DateToLocaleString,
		DateToLocaleDateString:   intlbuiltin.DateToLocaleDateString,
		DateToLocaleTimeString:   intlbuiltin.DateToLocaleTimeString,
		DateTimeZoneName:         intlbuiltin.DateTimeZoneName,
		InitStringLocale:         intlbuiltin.InitStringLocale,
		InitTemporalLocale:       intlbuiltin.InitTemporalToLocaleString,
	})
	defer func() {
		builtin.SetIntlHooks(builtin.IntlHooks{})
		temporal.SetCalendars(nil)
	}()

	scriptsRoot := filepath.Join("..", "..", "..", "testdata", "scripts")
	dirEntries, err := os.ReadDir(scriptsRoot)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", scriptsRoot, err)
	}
	var dirs []string
	for _, de := range dirEntries {
		if !de.IsDir() || de.Name() == "ekuma" {
			continue
		}
		dirs = append(dirs, de.Name())
	}
	if len(dirs) == 0 {
		t.Fatal("no script directories discovered")
	}

	shortMode := testing.Short()
	for _, dir := range dirs {
		root := filepath.Join(scriptsRoot, dir)
		entries, err := os.ReadDir(root)
		if err != nil {
			t.Fatalf("ReadDir(%s): %v", root, err)
		}
		var ranInDir int
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".js") {
				continue
			}
			path := filepath.Join(root, e.Name())
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile(%s): %v", path, err)
			}
			src := string(data)
			// Skip module-only, async, parse-negative, or cross-realm harness fixtures.
			if strings.Contains(src, "flags: [module") || strings.Contains(src, "flags: [async") ||
				strings.Contains(src, "negative:") || strings.Contains(src, "$262") ||
				strings.Contains(src, "includes: [realm-assertions.js]") {
				continue
			}
			// Each script of instruction-fusion covers other fused instructions.
			if shortMode && ranInDir >= 2 && dir != "instruction-fusion" {
				break
			}
			ranInDir++
			if strings.Contains(src, "onlyStrict") {
				src = "\"use strict\";\n" + src
			}
			t.Run(dir+"/"+e.Name(), func(t *testing.T) {
				cxFast := newDiffContextTier(t, engine.ExecTierDefault)
				cxQuiet := newDiffContextTier(t, engine.ExecTierQuiet)
				cxRef := newSlowRefContext(t)
				cxUnopt := newSlowRefContext(t)
				for _, cx := range []*engine.ExecutionContext{cxFast, cxQuiet, cxRef, cxUnopt} {
					if _, err := runScript(cx, "assert.js", diffScriptAssertPrelude); err != nil {
						t.Fatalf("assert prelude failed: %v", err)
					}
				}
				assertFusionDiff(t, cxFast, cxQuiet, cxRef, cxUnopt, src)
			})
		}
	}
}

func TestModuleScopeResolutionLoopHoistDifferential(t *testing.T) {
	// Module top-level const hoisting and TDZ preservation.
	modules := []struct {
		name string
		src  string
	}{
		{
			name: "module_const_loop_and_closure",
			src: `
				const K = 13;
				let total = 0;
				for (let i = 0; i < 5; i++) {
					total += K + i;
				}
				const addK = (n) => {
					let s = 0;
					for (let i = 0; i < n; i++) s += K;
					return s;
				};
				globalThis.__modResult = total + addK(3);
			`,
		},
		{
			name: "module_hoisted_fn_tdz_zero_iters",
			src: `
				function run(n) {
					let s = 0;
					for (let i = 0; i < n; i++) s += K;
					return s;
				}
				const before = run(0);
				const K = 5;
				globalThis.__modResult = before * 100 + run(4);
			`,
		},
		{
			name: "module_hoisted_fn_tdz_throws",
			src: `
				function run() {
					let s = 0;
					for (let i = 0; i < K; i++) s += i;
					return s;
				}
				let caught = false;
				try { run(); } catch (e) { caught = e instanceof ReferenceError; }
				const K = 4;
				globalThis.__modResult = (caught ? 100 : 0) + run();
			`,
		},
	}
	for _, tc := range modules {
		t.Run(tc.name, func(t *testing.T) {
			runMod := func(tier uint8) string {
				cx := newDiffContextTier(t, tier)
				mod, err := cx.ParseModule(nil, "mod.mjs", tc.src, nil)
				if err != nil {
					return "ERR:" + err.Error()
				}
				if err := mod.Link(); err != nil {
					return "ERR:" + err.Error()
				}
				if _, err := mod.Evaluate(); err != nil {
					return snapshotOutcome(cx, heap.Undefined, err)
				}
				for {
					ran, err := cx.RunJobs()
					if err != nil {
						return snapshotOutcome(cx, heap.Undefined, err)
					}
					if !ran {
						break
					}
				}
				var res heap.Value
				cx.Run(func() {
					if d, ok := cx.GetOwnProperty(heap.RealmGlobal(engine.RealmPartOf(cx)), heap.NamedKey(cx.Intern("__modResult"))); ok {
						res = d.Value()
					}
				})
				return snapshotOutcome(cx, res, nil)
			}
			gotFast := runMod(engine.ExecTierDefault)
			gotQuiet := runMod(engine.ExecTierQuiet)
			gotSlow := runMod(engine.ExecTierSlow)
			if gotFast != gotQuiet || gotFast != gotSlow {
				t.Errorf("module %s diverged: default=%s quiet=%s slow=%s", tc.name, gotFast, gotQuiet, gotSlow)
			}
		})
	}
}
