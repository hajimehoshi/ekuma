// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"slices"
	"strings"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const (
	// maxEvalCacheSource is the maximum source byte length cached for eval.
	maxEvalCacheSource = 128 << 10

	// maxFuncCacheSource is the maximum combined byte length of params and body cached for Function.
	maxFuncCacheSource = 128 << 10

	// maxCodeCacheGenEntries is the maximum number of entries in one generation of agentCodeCache.
	maxCodeCacheGenEntries = 256

	// maxCodeCacheGenBytes is the maximum source byte budget of one generation of agentCodeCache.
	maxCodeCacheGenBytes = 160 << 10
)

type codeCacheKind uint8

const (
	codeCacheDirectEval codeCacheKind = iota
	codeCacheIndirectEval
	codeCacheDynamicFunc
)

type codeCacheKey struct {
	kind     codeCacheKind
	funcKind functionKind
	site     int
	realm    weak.Pointer[realm]
	script   weak.Pointer[scriptOrModule]
	encloser weak.Pointer[heap.FuncProto]
	params   wtf8.String
	body     wtf8.String
}

type codeCacheEntry struct {
	key  codeCacheKey
	fp   *heap.FuncProto
	size int
}

// agentCodeCache is a bounded two-generation cache of compiled dynamic code owned by an agent.
type agentCodeCache struct {
	hot       map[codeCacheKey]codeCacheEntry
	cold      map[codeCacheKey]codeCacheEntry
	hotBytes  int
	coldBytes int
	epoch     uint32
}

func (c *agentCodeCache) hasEntries() bool {
	return len(c.hot) > 0 || len(c.cold) > 0
}

func (c *agentCodeCache) len() int {
	return len(c.hot) + len(c.cold)
}

func (c *agentCodeCache) bytes() int {
	return c.hotBytes + c.coldBytes
}

func (c *agentCodeCache) rotate() {
	c.cold = c.hot
	c.coldBytes = c.hotBytes
	c.hot = nil
	c.hotBytes = 0
}

func (c *agentCodeCache) insertHot(e codeCacheEntry) {
	if len(c.hot) >= maxCodeCacheGenEntries || c.hotBytes+e.size > maxCodeCacheGenBytes {
		c.rotate()
	}
	if c.hot == nil {
		c.hot = make(map[codeCacheKey]codeCacheEntry)
	}
	c.hot[e.key] = e
	c.hotBytes += e.size
}

func (c *agentCodeCache) get(k codeCacheKey) *heap.FuncProto {
	if e, ok := c.hot[k]; ok {
		return e.fp
	}
	if e, ok := c.cold[k]; ok {
		delete(c.cold, k)
		c.coldBytes -= e.size
		if len(c.cold) == 0 {
			c.cold = nil
			c.coldBytes = 0
		}
		c.insertHot(e)
		return e.fp
	}
	return nil
}

func (c *agentCodeCache) add(k codeCacheKey, fp *heap.FuncProto, size int) {
	if size > maxCodeCacheGenBytes {
		return
	}
	if _, ok := c.hot[k]; ok {
		return
	}
	if e, ok := c.cold[k]; ok {
		delete(c.cold, k)
		c.coldBytes -= e.size
		if len(c.cold) == 0 {
			c.cold = nil
			c.coldBytes = 0
		}
		c.insertHot(e)
		return
	}
	if !c.hasEntries() {
		c.epoch = heap.CurrentGCEpoch()
	}
	c.insertHot(codeCacheEntry{
		key:  k,
		fp:   fp,
		size: size,
	})
}

func (ag *agent) sweepCodeCache(poller poll.Poller, epoch uint32) {
	c := &ag.codeCache
	c.cold = nil
	c.coldBytes = 0
	var pacer poll.Pacer
	var work []*heap.FuncProto
	for k, e := range c.hot {
		pacer.Step(poller)
		if k.realm.Value() == nil ||
			(k.script != (weak.Pointer[scriptOrModule]{}) && k.script.Value() == nil) ||
			(k.encloser != (weak.Pointer[heap.FuncProto]{}) && k.encloser.Value() == nil) {
			delete(c.hot, k)
			c.hotBytes -= e.size
			continue
		}
		work = append(work[:0], e.fp)
		for len(work) > 0 {
			pacer.Step(poller)
			p := work[len(work)-1]
			work = work[:len(work)-1]
			p.ClearInlineCaches(poller)
			work = append(work, p.Protos()...)
		}
	}
	if len(c.hot) > 0 {
		c.cold = c.hot
		c.coldBytes = c.hotBytes
		c.hot = nil
		c.hotBytes = 0
	} else {
		c.hot = nil
		c.hotBytes = 0
	}
	c.epoch = epoch
}

func funcProtoHasTemplates(fp *heap.FuncProto) bool {
	if len(fp.Templates()) > 0 {
		return true
	}
	return slices.ContainsFunc(fp.Protos(), funcProtoHasTemplates)
}

func (cx *ExecutionContext) canCacheScript(script *scriptOrModule) bool {
	return script.realm == cx.realm && (script.module != nil || script == cx.realm.referrer || len(script.loaded) == 0)
}

// evalArg returns the first argument of a direct eval: args holds the argc arguments, or the
// array of the arguments when argc is negative.
func evalArg(args []heap.Value, argc int) heap.Value {
	switch {
	case argc > 0:
		return args[0]
	case argc < 0:
		if v, ok := heap.ObjectElementAt(heap.ValueRawObject(args[0]), 0); ok {
			return v
		}
	}
	return heap.Undefined
}

// callEval performs the call instruction i of a function named eval as a direct eval with the
// call site site, when the callee is the eval function, and reports whether it did. argc is as
// for evalArg. The registers may move when it returns.
func (cx *ExecutionContext) callEval(regs []heap.Value, i *bytecode.Instr, site, argc int) (heap.Value, bool) {
	if argc < 0 && heap.ObjectElemCount(heap.ValueRawObject(regs[i.B+2])) > MaxCallArgs {
		cx.ThrowRangeError("too many arguments")
	}
	if heap.ValueRawObject(regs[i.B]) != cx.Intrinsic(heap.IntrinsicEval) {
		return heap.Undefined, false
	}
	return cx.directEval(evalArg(regs[i.B+2:], argc), site), true
}

// directEval implements PerformEval for a direct eval of x by the running function at its
// call site site.
func (cx *ExecutionContext) directEval(x heap.Value, site int) heap.Value {
	if heap.PollerInterrupted(&cx.space.Poller) {
		cx.Poll()
	}
	if !x.IsString() {
		return x
	}
	fr := cx.frames.top()
	p := cx.evalCode(fr.fp, cx.frameScriptOrModule(fr), site, x)
	if es := &fr.fp.EvalScopes[site]; es.LazyArguments {
		cx.createLazyArguments(fr, es, p)
	}

	// The eval code is a closure of the calling function, made at the call.
	var upvals []*heap.Upvalue
	if n := len(p.Upvals); n > 0 {
		upvals = poll.MakeSlice[*heap.Upvalue](cx, n)
		for j, d := range p.Upvals {
			cx.PollAt(int64(j))
			if d.Local {
				upvals[j] = cx.captureRegister(fr, int(d.Index))
			} else {
				upvals[j] = heap.ObjectFn(fr.cl).Upvals()[d.Index]
			}
		}
	}
	return cx.Call(heap.NewScriptFunction(heap.RealmFunctionShape(&cx.realm.realmPart), p, upvals, cx.openScopes(fr.cl)), heap.Undefined)
}

// PerformEval implements PerformEval for an indirect eval.
func (cx *ExecutionContext) PerformEval(x heap.Value) heap.Value {
	if !x.IsString() {
		return x
	}
	return cx.Call(cx.newScriptFunction(cx.evalCode(nil, nil, 0, x)), heap.RawObjectValue(heap.RealmGlobalThis(&cx.realm.realmPart)))
}

// createLazyArguments creates the arguments object of the frame fr, whose direct eval at the
// call site es runs the eval code p, when p refers to the register that waits for it.
func (cx *ExecutionContext) createLazyArguments(fr *frame, es *bytecode.EvalScope, p *heap.FuncProto) {
	i, ok := slices.BinarySearchFunc(es.Vars, "arguments", func(v bytecode.EvalVar, name string) int {
		return strings.Compare(v.Name, name)
	})
	if !ok || !es.Vars[i].Local {
		return
	}
	reg := es.Vars[i].Index
	for i, d := range p.Upvals {
		cx.PollAt(int64(i))
		if !d.Local || d.Index != reg {
			continue
		}
		regs := cx.frameRegs(fr)
		if heap.ValueRawObject(regs[reg]) == tdzObject {
			regs[reg] = heap.RawObjectValue(cx.newArguments(fr, true))
		}
		return
	}
}

// indirectEvalScope is what the eval code of an indirect eval sees.
var indirectEvalScope bytecode.EvalScope

// evalCode returns the compiled code of the eval code x at the call site site of fp,
// or of an indirect eval when fp is nil.
func (cx *ExecutionContext) evalCode(fp *heap.FuncProto, script *scriptOrModule, site int, x heap.Value) *heap.FuncProto {
	src := x.String()
	// The eval code has the ScriptOrModule of the code that calls eval: the caller of a direct
	// eval, and the active one for an indirect eval.
	if fp != nil {
		cacheable := len(src) <= maxEvalCacheSource && cx.canCacheScript(script)
		var k codeCacheKey
		if cacheable {
			k = codeCacheKey{
				kind:     codeCacheDirectEval,
				site:     site,
				realm:    weak.Make(cx.realm),
				script:   weak.Make(script),
				encloser: weak.Make(fp),
				body:     src,
			}
			if p := cx.codeCache.get(k); p != nil {
				return p
			}
		}
		bc, owned := cx.compileEval(fp, site, src)
		p := cx.link(cx, bc, script)
		// Every evaluation of a tagged template in new eval code has template objects of its own.
		if cacheable && !funcProtoHasTemplates(p) {
			k.body = owned
			cx.codeCache.add(k, p, len(owned)+len(script.file))
		}
		return p
	}
	script = cx.activeScriptOrModule()
	cacheable := len(src) <= maxEvalCacheSource && cx.canCacheScript(script)
	var k codeCacheKey
	if cacheable {
		k = codeCacheKey{
			kind:   codeCacheIndirectEval,
			realm:  weak.Make(cx.realm),
			script: weak.Make(script),
			body:   src,
		}
		if p := cx.codeCache.get(k); p != nil {
			return p
		}
	}
	bc, owned := cx.compileEval(nil, 0, src)
	p := cx.link(cx, bc, script)
	// Every evaluation of a tagged template in new eval code has template objects of its own.
	if cacheable && !funcProtoHasTemplates(p) {
		k.body = owned
		cx.codeCache.add(k, p, len(owned)+len(script.file))
	}
	return p
}

// compileEval compiles the eval code src of the call site site of fp, or of an indirect eval
// when fp is nil. It throws a SyntaxError when src is not valid.
func (cx *ExecutionContext) compileEval(fp *heap.FuncProto, site int, src wtf8.String) (*bytecode.Func, wtf8.String) {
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
		Poll:               cx,
	}
	for i, v := range es.Vars {
		cx.PollAt(int64(i))
		if name, ok := strings.CutPrefix(v.Name, "#"); ok {
			opts.PrivateNames = append(opts.PrivateNames, name)
		}
	}
	prog, err := parser.ParseScript(src, opts)
	if err != nil {
		cx.throwCompileError("<eval>", err)
	}
	bc, err := compiler.CompileEval(cx, prog, "<eval>", es)
	if err != nil {
		cx.throwCompileError("<eval>", err)
	}
	// Cache keys share the root source table's detached copy.
	//ekuma:bounded-wtf8 canonical WTF-8 source slice from srcpos.Table
	return bc, wtf8.String(bc.Lines.Slice(cx, 0, int32(len(src))).Str)
}

// pushEvalScope opens a new scope for the variables that direct evals declare in the running function.
func (cx *ExecutionContext) pushEvalScope() {
	o := heap.NewObjectWithState(heap.RealmShapeFor(cx.realmPart, nil), heap.ClassEvalScope, nil)
	cur := cx.frames.top()
	cur.pushScope(o)
}

// scopeThis returns the this value of a call of a function found in the dynamic scope s.
func scopeThis(s heap.Value) heap.Value {
	if heap.ObjectClass(heap.ValueRawObject(s)) == heap.ClassEvalScope {
		return heap.Undefined
	}
	return s
}

// declareEvalVar declares the variable key of eval code in the depth-th innermost dynamic
// scope of the running function cl. With fn not -1, the variable is a function, which the
// register fn of regs holds.
func (cx *ExecutionContext) declareEvalVar(cl *heap.Object, key *heap.Object, depth int, regs []heap.Value, fn int) {
	var o *heap.Object
	for _, scopes := range [...][]*heap.Object{cx.frames.top().scopes, heap.ObjectFn(cl).CapturedScopes()} {
		if depth <= len(scopes) {
			o = scopes[len(scopes)-depth]
			break
		}
		depth -= len(scopes)
	}
	k := heap.NamedKey(key)
	switch {
	case !cx.HasOwnProperty(o, k):
		v := heap.Undefined
		if fn >= 0 {
			v = regs[fn]
		}
		cx.DefinePropertyOrThrow(o, k, heap.DataDesc(v, heap.FlagsData))
	case fn >= 0:
		cx.setProp(o, k, regs[fn], heap.RawObjectValue(o))
	}
}

// functionKind is the kind of function that CreateDynamicFunction creates.
type functionKind uint8

const (
	NormalFunction functionKind = iota
	GeneratorFunction
	AsyncFunction
	AsyncGeneratorFunction
)

// CreateDynamicFunction implements CreateDynamicFunction for the running native constructor.
// The last of args is the body.
func (cx *ExecutionContext) CreateDynamicFunction(kind functionKind, args []heap.Value) heap.Value {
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
			b := wtf8.LimitedBuilder{Limit: limits.MaxStringLength}
			for i, a := range args[:len(args)-1] {
				cx.PollAt(int64(i))
				if i > 0 {
					if !b.TryWriteByte(cx, ',') {
						cx.ThrowRangeError("invalid string length")
					}
				}
				p := cx.ToString(a)
				if !b.TryWriteString(cx, p) {
					cx.ThrowRangeError("invalid string length")
				}
			}
			params, _ = b.OwnString(cx)
			body = cx.ToString(args[len(args)-1])
		}
	}

	var pkind parser.FunctionKind
	fallback := heap.IntrinsicFunctionPrototype
	switch kind {
	case GeneratorFunction:
		pkind = parser.GeneratorFunction
		fallback = heap.IntrinsicGeneratorFunctionPrototype
	case AsyncFunction:
		pkind = parser.AsyncFunction
		fallback = heap.IntrinsicAsyncFunctionPrototype
	case AsyncGeneratorFunction:
		pkind = parser.AsyncGeneratorFunction
		fallback = heap.IntrinsicAsyncGeneratorFunctionPrototype
	}
	var fp *heap.FuncProto
	script := cx.activeScriptOrModule()
	cacheable := len(params) <= maxFuncCacheSource && len(body) <= maxFuncCacheSource-len(params) && cx.canCacheScript(script)
	var k codeCacheKey
	if cacheable {
		k = codeCacheKey{
			kind:     codeCacheDynamicFunc,
			funcKind: kind,
			realm:    weak.Make(cx.realm),
			script:   weak.Make(script),
			params:   params,
			body:     body,
		}
		fp = cx.codeCache.get(k)
	}
	if fp != nil {
		if heap.PollerInterrupted(&cx.space.Poller) {
			cx.Poll()
		}
	} else {
		var err error
		fp, err = cx.compileFunction("<anonymous>", params, body, pkind, script)
		if err != nil {
			cx.throwCompileError("<anonymous>", err)
		}
		if cacheable && !funcProtoHasTemplates(fp) {
			k.params = wtf8.Clone(cx, k.params)
			k.body = wtf8.Clone(cx, k.body)
			cx.codeCache.add(k, fp, len(k.params)+len(k.body)+len(script.file))
		}
	}
	proto := cx.GetPrototypeFromConstructor(newTarget, fallback)
	if len(fp.Protos()) == 1 {
		inner := fp.Protos()[0]
		if len(inner.Upvals) == 0 && inner.Realm() == cx.realmPart {
			o := cx.newClosure(inner, nil)
			if proto != cx.Intrinsic(fallback) {
				cx.SetPrototypeOf(o, proto)
			}
			return heap.RawObjectValue(o)
		}
	}
	f := cx.Call(cx.newScriptFunction(fp), heap.RawObjectValue(heap.RealmGlobalThis(&cx.realm.realmPart)))
	if proto != cx.Intrinsic(fallback) {
		cx.SetPrototypeOf(heap.ValueRawObject(f), proto)
	}
	return f
}
