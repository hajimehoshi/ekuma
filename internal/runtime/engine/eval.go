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
	fp   weak.Pointer[heap.FuncProto]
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

func pinCodeCacheEntry(script *scriptOrModule, fp *heap.FuncProto) {
	if script.cachedCode == nil {
		script.cachedCode = make(map[*heap.FuncProto]struct{})
	}
	script.cachedCode[fp] = struct{}{}
}

func (ag *agent) unpinCodeCacheEntry(e codeCacheEntry) {
	if s := e.key.script.Value(); s != nil {
		if fp := e.fp.Value(); fp != nil {
			delete(s.cachedCode, fp)
			if len(s.cachedCode) == 0 {
				s.cachedCode = nil
			}
		}
	}
}

func (ag *agent) codeCacheEntryDead(e codeCacheEntry) bool {
	k := e.key
	return k.realm.Value() == nil ||
		(k.script != (weak.Pointer[scriptOrModule]{}) && k.script.Value() == nil) ||
		(k.encloser != (weak.Pointer[heap.FuncProto]{}) && k.encloser.Value() == nil) ||
		e.fp.Value() == nil
}

func (ag *agent) dropColdCodeCache(poller poll.Poller) {
	c := &ag.codeCache
	var pacer poll.Pacer
	for _, e := range c.cold {
		pacer.Step(poller)
		ag.unpinCodeCacheEntry(e)
	}
	c.cold = nil
	c.coldBytes = 0
}

func (ag *agent) pruneHotCodeCache(poller poll.Poller) {
	c := &ag.codeCache
	var pacer poll.Pacer
	for k, e := range c.hot {
		pacer.Step(poller)
		if ag.codeCacheEntryDead(e) {
			ag.unpinCodeCacheEntry(e)
			delete(c.hot, k)
			c.hotBytes -= e.size
		}
	}
	if len(c.hot) == 0 {
		c.hot = nil
		c.hotBytes = 0
	}
}

func (ag *agent) rotateCodeCache(poller poll.Poller) {
	c := &ag.codeCache
	ag.dropColdCodeCache(poller)
	c.cold = c.hot
	c.coldBytes = c.hotBytes
	c.hot = nil
	c.hotBytes = 0
}

func (ag *agent) insertHotCodeCache(poller poll.Poller, e codeCacheEntry) {
	c := &ag.codeCache
	if len(c.hot) >= maxCodeCacheGenEntries || c.hotBytes+e.size > maxCodeCacheGenBytes {
		ag.pruneHotCodeCache(poller)
		if len(c.hot) >= maxCodeCacheGenEntries || c.hotBytes+e.size > maxCodeCacheGenBytes {
			ag.rotateCodeCache(poller)
		}
	}
	if c.hot == nil {
		c.hot = make(map[codeCacheKey]codeCacheEntry)
	}
	c.hot[e.key] = e
	c.hotBytes += e.size
}

func (ag *agent) getCodeCache(poller poll.Poller, k codeCacheKey) *heap.FuncProto {
	c := &ag.codeCache
	if e, ok := c.hot[k]; ok {
		if fp := e.fp.Value(); fp != nil {
			return fp
		}
		delete(c.hot, k)
		c.hotBytes -= e.size
		if len(c.hot) == 0 {
			c.hot = nil
			c.hotBytes = 0
		}
		return nil
	}
	if e, ok := c.cold[k]; ok {
		delete(c.cold, k)
		c.coldBytes -= e.size
		if len(c.cold) == 0 {
			c.cold = nil
			c.coldBytes = 0
		}
		if fp := e.fp.Value(); fp != nil {
			ag.insertHotCodeCache(poller, e)
			return fp
		}
		return nil
	}
	return nil
}

func (ag *agent) addCodeCache(poller poll.Poller, script *scriptOrModule, k codeCacheKey, fp *heap.FuncProto, size int) {
	c := &ag.codeCache
	if size > maxCodeCacheGenBytes {
		return
	}
	if e, ok := c.hot[k]; ok {
		if e.fp.Value() != nil {
			return
		}
		delete(c.hot, k)
		c.hotBytes -= e.size
	}
	if e, ok := c.cold[k]; ok {
		delete(c.cold, k)
		c.coldBytes -= e.size
		if len(c.cold) == 0 {
			c.cold = nil
			c.coldBytes = 0
		}
		if e.fp.Value() != nil {
			ag.insertHotCodeCache(poller, e)
			return
		}
	}
	if !c.hasEntries() {
		c.epoch = heap.CurrentGCEpoch()
	}
	ag.insertHotCodeCache(poller, codeCacheEntry{
		key:  k,
		fp:   weak.Make(fp),
		size: size,
	})
	pinCodeCacheEntry(script, fp)
}

func (ag *agent) sweepCodeCache(poller poll.Poller, epoch uint32) {
	c := &ag.codeCache
	ag.dropColdCodeCache(poller)
	var pacer poll.Pacer
	var work []*heap.FuncProto
	for k, e := range c.hot {
		pacer.Step(poller)
		if ag.codeCacheEntryDead(e) {
			ag.unpinCodeCacheEntry(e)
			delete(c.hot, k)
			c.hotBytes -= e.size
			continue
		}
		fp := e.fp.Value()
		if fp == nil {
			delete(c.hot, k)
			c.hotBytes -= e.size
			continue
		}
		work = append(work[:0], fp)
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
	p := cx.evalCode(fr.fp, frameScriptOrModule(fr), site, x)
	if es := &fr.fp.EvalScopes[site]; es.LazyArguments {
		cx.createLazyArguments(fr, es, p)
	}

	// The eval code is a closure of the calling function, made at the call.
	es := &fr.fp.EvalScopes[site]
	var evalEnvHead *evalEnv
	if es.HasEvalEnv {
		if eo := heap.ValueRawObject(heap.ObjectFn(fr.cl).Upvals()[es.EvalEnvUpval].Get()); eo != nil && heap.ObjectClass(eo) == heap.ClassEvalEnv {
			evalEnvHead = heap.ObjectExtState(eo).(*evalEnv)
		}
	}
	var upvals []*heap.Upvalue
	if n := len(p.Upvals); n > 0 {
		upvals = poll.MakeSlice[*heap.Upvalue](cx, n)
		for j, d := range p.Upvals {
			cx.PollAt(int64(j))
			switch {
			case d.EnvDepth == 1 && d.Index < 0:
				wrapped := cx.buildCallerEvalEnv(fr, es, evalEnvHead)
				if wrapped != nil {
					upvals[j] = heap.NewClosedUpvalue(heap.RawObjectValue(heap.NewObjectWithState(nil, heap.ClassEvalEnv, wrapped)))
				} else {
					upvals[j] = heap.NewClosedUpvalue(heap.Undefined)
				}
			case d.EnvDepth > 0:
				env := evalEnvHead
				//ekuma:bounded-loop walks enclosing evalEnv chain bounded by parser maxDepth
				for step := uint16(1); step < d.EnvDepth; step++ {
					env = env.parent
				}
				upvals[j] = env.upvals[d.Index]
			case d.Local:
				upvals[j] = cx.captureRegister(fr, int(d.Index))
			default:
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
	var reg int32
	if es.Bindings != nil {
		reg = es.LazyArgsReg
	} else {
		i, ok := slices.BinarySearchFunc(es.Vars, "arguments", func(v bytecode.EvalVar, name string) int {
			return strings.Compare(v.Name, name)
		})
		if !ok || !es.Vars[i].Local {
			return
		}
		reg = es.Vars[i].Index
	}
	for i, d := range p.Upvals {
		cx.PollAt(int64(i))
		if !(d.EnvDepth == 0 && d.Local && d.Index == reg || d.EnvDepth == 1 && d.Index < 0) {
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
			if p := cx.getCodeCache(cx, k); p != nil {
				return p
			}
		}
		bc, owned := cx.compileEval(fp, site, src)
		p := cx.link(cx, bc, script)
		// Every evaluation of a tagged template in new eval code has template objects of its own.
		if cacheable && !funcProtoHasTemplates(p) {
			k.body = owned
			cx.addCodeCache(cx, script, k, p, len(owned)+len(script.file))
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
		if p := cx.getCodeCache(cx, k); p != nil {
			return p
		}
	}
	bc, owned := cx.compileEval(nil, 0, src)
	p := cx.link(cx, bc, script)
	// Every evaluation of a tagged template in new eval code has template objects of its own.
	if cacheable && !funcProtoHasTemplates(p) {
		k.body = owned
		cx.addCodeCache(cx, script, k, p, len(owned)+len(script.file))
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
		UnicodeVersion:     cx.unicodeVersion,
		HasUnicodeVersion:  true,
	}
	if es.Bindings != nil {
		var seenPriv map[string]struct{}
		var steps int64
		for node := es.Bindings; node != nil; node = node.Parent {
			cx.PollAt(steps)
			steps++
			for _, v := range node.Vars {
				cx.PollAt(steps)
				steps++
				if name, ok := strings.CutPrefix(v.Name, "#"); ok {
					if seenPriv == nil {
						seenPriv = map[string]struct{}{}
					}
					if _, dup := seenPriv[name]; !dup {
						seenPriv[name] = struct{}{}
						opts.PrivateNames = append(opts.PrivateNames, name)
					}
				}
			}
		}
	} else {
		for i, v := range es.Vars {
			cx.PollAt(int64(i))
			if name, ok := strings.CutPrefix(v.Name, "#"); ok {
				opts.PrivateNames = append(opts.PrivateNames, name)
			}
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

// evalEnv is the state of a ClassEvalEnv object: one lexical scope's captured upvalues,
// linked to its enclosing scope's evalEnv.
type evalEnv struct {
	fp      weak.Pointer[heap.FuncProto]
	descIdx int
	parent  *evalEnv
	//ekuma:retention-policy fixed-size captured lexical upvalue slice sized at direct-eval scope creation
	upvals []*heap.Upvalue
}

// execEvalEnv ensures regs[i.A] holds a shared captured evalEnv for fp.EvalEnvs[i.B]
// linked to the optional parent evalEnv in regs[i.C].
func (ag *agent) execEvalEnv(cx *ExecutionContext, fp *heap.FuncProto, i *bytecode.Instr, regs []heap.Value) {
	descIdx := int(i.B)
	desc := &fp.EvalEnvs[descIdx]
	var parent *evalEnv
	if i.C >= 0 {
		if po := heap.ValueRawObject(regs[i.C]); po != nil && heap.ObjectClass(po) == heap.ClassEvalEnv {
			parent = heap.ObjectExtState(po).(*evalEnv)
		}
	}
	if cur := heap.ValueRawObject(regs[i.A]); cur != nil && heap.ObjectClass(cur) == heap.ClassEvalEnv {
		env := heap.ObjectExtState(cur).(*evalEnv)
		if env.fp.Value() == fp && env.descIdx == descIdx && env.parent == parent &&
			(len(desc.Regs) == 0 || env.upvals[0].Ref() == &regs[desc.Regs[0]]) {
			return
		}
	}
	curFr := ag.frames.top()
	upvals := poll.MakeSlice[*heap.Upvalue](cx, len(desc.Regs))
	for j, reg := range desc.Regs {
		cx.PollAt(int64(j))
		upvals[j] = ag.captureRegister(curFr, int(reg))
	}
	env := &evalEnv{
		fp:      weak.Make(fp),
		descIdx: descIdx,
		parent:  parent,
		upvals:  upvals,
	}
	regs[i.A] = heap.RawObjectValue(heap.NewObjectWithState(nil, heap.ClassEvalEnv, env))
}

// buildCallerEvalEnv wraps each local (non-EnvLink) EvalBindings node of es.Bindings into an
// evalEnv chained onto evalEnvHead, for nested direct evals inside eval code.
func (cx *ExecutionContext) buildCallerEvalEnv(fr *frame, es *bytecode.EvalScope, evalEnvHead *evalEnv) *evalEnv {
	var locals []*bytecode.EvalBindings
	var steps int64
	for node := es.Bindings; node != nil && !node.EnvLink; node = node.Parent {
		cx.PollAt(steps)
		steps++
		if len(node.Vars) > 0 {
			locals = append(locals, node)
		}
		if node.CrossFunc {
			break
		}
	}
	cur := evalEnvHead
	for _, node := range slices.Backward(locals) {
		cx.PollAt(steps)
		steps++
		upvals := poll.MakeSlice[*heap.Upvalue](cx, len(node.Vars))
		for j, v := range node.Vars {
			cx.PollAt(int64(j))
			if v.Local {
				upvals[j] = cx.captureRegister(fr, int(v.Index))
			} else {
				upvals[j] = heap.ObjectFn(fr.cl).Upvals()[v.Index]
			}
		}
		cur = &evalEnv{
			descIdx: -1,
			parent:  cur,
			upvals:  upvals,
		}
	}
	return cur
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
			params = b.String()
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
		fp = cx.getCodeCache(cx, k)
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
			cx.addCodeCache(cx, script, k, fp, len(k.params)+len(k.body)+len(script.file))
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
