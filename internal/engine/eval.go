// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"slices"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// maxEvalCache is the number of compiled eval codes that evalCache keeps.
const maxEvalCache = 256

// maxEvalCacheSource is the maximum source byte length cached in evalCache.
const maxEvalCacheSource = 4096

func funcProtoHasTemplates(fp *storage.FuncProto) bool {
	if len(fp.Templates) > 0 {
		return true
	}
	return slices.ContainsFunc(fp.Protos, funcProtoHasTemplates)
}

// maxFuncCache is the number of compiled dynamic functions that funcCache keeps.
const maxFuncCache = 256

// maxFuncCacheSource is the maximum combined byte length of params and body cached in funcCache.
const maxFuncCacheSource = 4096

type funcKey struct {
	kind   FunctionKind
	params wtf8.String
	body   wtf8.String
	script *scriptOrModule
}

type funcCache struct {
	codes map[funcKey]*storage.FuncProto
	order []funcKey
	next  int
}

func (c *funcCache) get(k funcKey) *storage.FuncProto {
	return c.codes[k]
}

func (c *funcCache) add(k funcKey, p *storage.FuncProto) {
	if c.codes == nil {
		c.codes = map[funcKey]*storage.FuncProto{}
	}
	k.params = wtf8.String(strings.Clone(string(k.params)))
	k.body = wtf8.String(strings.Clone(string(k.body)))
	if len(c.order) < maxFuncCache {
		c.order = append(c.order, k)
	} else {
		delete(c.codes, c.order[c.next])
		c.order[c.next] = k
		c.next = (c.next + 1) % maxFuncCache
	}
	c.codes[k] = p
}

// evalKey identifies the eval code of a source text at a call site of a direct eval, or of
// an indirect eval or ShadowRealm.prototype.evaluate whose referrer is script.
type evalKey struct {
	fp     *storage.FuncProto
	site   int
	src    wtf8.String
	script *scriptOrModule
}

// evalCache holds the compiled code of direct and indirect evals and of
// ShadowRealm.prototype.evaluate. The code depends only on its evalKey, because the call site of
// a direct eval fixes the scope that the code sees, and the other code sees the global scope.
type evalCache struct {
	codes map[evalKey]*storage.FuncProto

	// order holds the keys of codes, used as a ring: next is the oldest entry once it is full.
	order []evalKey
	next  int
}

func (c *evalCache) get(k evalKey) *storage.FuncProto {
	return c.codes[k]
}

func (c *evalCache) add(k evalKey, p *storage.FuncProto) {
	if c.codes == nil {
		c.codes = map[evalKey]*storage.FuncProto{}
	}
	k.src = wtf8.String(strings.Clone(string(k.src)))
	if len(c.order) < maxEvalCache {
		c.order = append(c.order, k)
	} else {
		delete(c.codes, c.order[c.next])
		c.order[c.next] = k
		c.next = (c.next + 1) % maxEvalCache
	}
	c.codes[k] = p
}

// evalArg returns the first argument of a direct eval: args holds the argc arguments, or the
// array of the arguments when argc is negative.
func evalArg(args []storage.Value, argc int) storage.Value {
	switch {
	case argc > 0:
		return args[0]
	case argc < 0:
		if v, ok := args[0].O.ElementAt(0); ok {
			return v
		}
	}
	return storage.Undefined
}

// callEval performs the call instruction i of a function named eval as a direct eval with the
// call site site, when the callee is the eval function, and reports whether it did. argc is as
// for evalArg. The registers may move when it returns.
func (cx *ExecutionContext) callEval(regs []storage.Value, i *bytecode.Instr, site, argc int) (storage.Value, bool) {
	if argc < 0 && regs[i.B+2].O.ElemCount() > MaxCallArgs {
		cx.ThrowRangeError("too many arguments")
	}
	if regs[i.B].O != cx.Intrinsic(storage.IntrinsicEval) {
		return storage.Undefined, false
	}
	return cx.directEval(evalArg(regs[i.B+2:], argc), site), true
}

// directEval implements PerformEval for a direct eval of x by the running function at its
// call site site.
func (cx *ExecutionContext) directEval(x storage.Value, site int) storage.Value {
	if cx.InterruptFlag.Load() {
		cx.Poll()
	}
	if !x.IsString() {
		return x
	}
	fr := &cx.frames[len(cx.frames)-1]
	p := cx.evalCode(fr.fp, site, x.Str())
	if es := &fr.fp.EvalScopes[site]; es.LazyArguments {
		cx.createLazyArguments(fr, es, p)
	}

	// The eval code is a closure of the calling function, made at the call.
	fn := &storage.Function{Code: p}
	if n := len(p.Upvals); n > 0 {
		fn.Upvals = make([]*storage.Upvalue, n)
		for j, d := range p.Upvals {
			if d.Local {
				fn.Upvals[j] = cx.captureRegister(fr, int(d.Index))
			} else {
				fn.Upvals[j] = fr.cl.Fn.Upvals[d.Index]
			}
		}
	}
	fn.Scopes = cx.openScopes(fr.cl)
	return cx.Call(storage.NewFunctionObject(cx.realm.Shapes.Function, fn), storage.Undefined)
}

// PerformEval implements PerformEval for an indirect eval.
func (cx *ExecutionContext) PerformEval(x storage.Value) storage.Value {
	if !x.IsString() {
		return x
	}
	return cx.Call(cx.newScriptFunction(cx.evalCode(nil, 0, x.Str())), storage.Value{O: cx.realm.GlobalThis})
}

// createLazyArguments creates the arguments object of the frame fr, whose direct eval at the
// call site es runs the eval code p, when p refers to the register that waits for it.
func (cx *ExecutionContext) createLazyArguments(fr *frame, es *bytecode.EvalScope, p *storage.FuncProto) {
	i, ok := slices.BinarySearchFunc(es.Vars, "arguments", func(v bytecode.EvalVar, name string) int {
		return strings.Compare(v.Name, name)
	})
	if !ok || !es.Vars[i].Local {
		return
	}
	reg := es.Vars[i].Index
	for _, d := range p.Upvals {
		if !d.Local || d.Index != reg {
			continue
		}
		regs := cx.frameRegs(fr)
		if regs[reg].O == tdzObject {
			regs[reg] = storage.Value{O: cx.newArguments(fr, true)}
		}
		return
	}
}

// indirectEvalScope is what the eval code of an indirect eval sees.
var indirectEvalScope bytecode.EvalScope

// evalCode returns the compiled code of the eval code src at the call site site of fp,
// or of an indirect eval when fp is nil.
func (cx *ExecutionContext) evalCode(fp *storage.FuncProto, site int, src wtf8.String) *storage.FuncProto {
	// The eval code has the ScriptOrModule of the code that calls eval: the caller of a direct
	// eval, and the active one for an indirect eval.
	var script *scriptOrModule
	if fp != nil {
		script = scriptOrModuleOf(fp)
	} else {
		script = cx.activeScriptOrModule()
	}
	cacheable := len(src) <= maxEvalCacheSource
	var k evalKey
	if cacheable {
		k = evalKey{
			fp:     fp,
			site:   site,
			src:    src,
			script: script,
		}
		if p := cx.realm.evals.get(k); p != nil {
			return p
		}
	}
	bc := cx.compileEval(fp, site, src)
	p := cx.link(bc, script, cx.Poll)
	// Every evaluation of a tagged template in new eval code has template objects of its own.
	if cacheable && !hasTemplates(bc) {
		cx.realm.evals.add(k, p)
	}
	return p
}

// compileEval compiles the eval code src of the call site site of fp, or of an indirect eval
// when fp is nil. It throws a SyntaxError when src is not valid.
func (cx *ExecutionContext) compileEval(fp *storage.FuncProto, site int, src wtf8.String) *bytecode.Func {
	es := &indirectEvalScope
	if fp != nil {
		es = &fp.EvalScopes[site]
	}
	opts := parser.Options{
		Strict:             es.Strict,
		AllowNewTarget:     es.NewTarget,
		AllowSuperProperty: es.SuperProperty,
		AllowSuperCall:     es.SuperCall,
		InClassFieldInit:   es.InFieldInit,
		Poll:               cx.Poll,
	}
	for _, v := range es.Vars {
		if name, ok := strings.CutPrefix(v.Name, "#"); ok {
			opts.PrivateNames = append(opts.PrivateNames, name)
		}
	}
	prog, err := parser.ParseScript(src, opts)
	if err != nil {
		cx.throwCompileError("<eval>", err)
	}
	bc, err := compiler.CompileEval(prog, "<eval>", es, cx.Poll)
	if err != nil {
		cx.throwCompileError("<eval>", err)
	}
	return bc
}

// hasTemplates reports whether f or a function nested in it has a tagged template.
func hasTemplates(f *bytecode.Func) bool {
	if len(f.Templates) > 0 {
		return true
	}
	return slices.ContainsFunc(f.Protos, hasTemplates)
}

// pushEvalScope opens a new scope for the variables that direct evals declare in the running function.
func (cx *ExecutionContext) pushEvalScope() {
	o := storage.NewObjectWithState(cx.ShapeFor(nil), storage.ClassEvalScope, nil)
	cur := &cx.frames[len(cx.frames)-1]
	cur.pushScope(o)
}

// scopeThis returns the this value of a call of a function found in the dynamic scope s.
func scopeThis(s storage.Value) storage.Value {
	if s.O.Class == storage.ClassEvalScope {
		return storage.Undefined
	}
	return s
}

// declareEvalVar declares the variable key of eval code in the depth-th innermost dynamic
// scope of the running function cl. With fn not -1, the variable is a function, which the
// register fn of regs holds.
func (cx *ExecutionContext) declareEvalVar(cl *storage.Object, key *storage.Object, depth int, regs []storage.Value, fn int) {
	var o *storage.Object
	for _, scopes := range [...][]*storage.Object{cx.frames[len(cx.frames)-1].scopes, cl.Fn.CapturedScopes()} {
		if depth <= len(scopes) {
			o = scopes[len(scopes)-depth]
			break
		}
		depth -= len(scopes)
	}
	k := storage.NamedKey(key)
	switch {
	case !cx.HasOwnProperty(o, k):
		v := storage.Undefined
		if fn >= 0 {
			v = regs[fn]
		}
		cx.DefinePropertyOrThrow(o, k, storage.DataDesc(v, storage.FlagsData))
	case fn >= 0:
		cx.setProp(o, k, regs[fn], storage.Value{O: o})
	}
}

// FunctionKind is the kind of function that CreateDynamicFunction creates.
type FunctionKind uint8

const (
	NormalFunction FunctionKind = iota
	GeneratorFunction
	AsyncFunction
	AsyncGeneratorFunction
)

// CreateDynamicFunction implements CreateDynamicFunction for the running native constructor.
// The last of args is the body.
func (cx *ExecutionContext) CreateDynamicFunction(kind FunctionKind, args []storage.Value) storage.Value {
	newTarget := cx.GetNewTarget()
	if newTarget == nil {
		newTarget = cx.activeNative()
	}
	var params, body wtf8.String
	if len(args) > 0 {
		switch len(args) {
		case 1:
			body = cx.ToString(args[0])
		case 2:
			params = cx.ToString(args[0])
			body = cx.ToString(args[1])
		default:
			var sb []byte
			for i, a := range args[:len(args)-1] {
				cx.PollAt(int64(i))
				if i > 0 {
					sb = append(sb, ',')
				}
				p := cx.ToString(a)
				if len(sb)+len(p) > storage.MaxStringLength {
					cx.ThrowRangeError("invalid string length")
				}
				sb = append(sb, p...)
			}
			params = wtf8.String(sb)
			body = cx.ToString(args[len(args)-1])
		}
	}

	var pkind parser.FunctionKind
	fallback := storage.IntrinsicFunctionPrototype
	switch kind {
	case GeneratorFunction:
		pkind = parser.GeneratorFunction
		fallback = storage.IntrinsicGeneratorFunctionPrototype
	case AsyncFunction:
		pkind = parser.AsyncFunction
		fallback = storage.IntrinsicAsyncFunctionPrototype
	case AsyncGeneratorFunction:
		pkind = parser.AsyncGeneratorFunction
		fallback = storage.IntrinsicAsyncGeneratorFunctionPrototype
	}
	var fp *storage.FuncProto
	cacheable := len(params)+len(body) <= maxFuncCacheSource
	var k funcKey
	if cacheable {
		k = funcKey{
			kind:   kind,
			params: params,
			body:   body,
			script: cx.activeScriptOrModule(),
		}
		fp = cx.realm.funcs.get(k)
	}
	if fp != nil {
		if cx.InterruptFlag.Load() {
			cx.Poll()
		}
	} else {
		var err error
		fp, err = cx.compileFunction("<anonymous>", params, body, pkind)
		if err != nil {
			cx.throwCompileError("<anonymous>", err)
		}
		if cacheable && !funcProtoHasTemplates(fp) {
			cx.realm.funcs.add(k, fp)
		}
	}
	proto := cx.GetPrototypeFromConstructor(newTarget, fallback)
	f := cx.Call(cx.newScriptFunction(fp), storage.Value{O: cx.realm.GlobalThis})
	if proto != cx.Intrinsic(fallback) {
		cx.SetPrototypeOf(f.O, proto)
	}
	return f
}
