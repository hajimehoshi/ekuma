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

// maxEvalCacheBytes is the maximum total source byte length retained by evalCache.
const maxEvalCacheBytes = 256 << 10

// maxEvalCacheSource is the maximum source byte length cached in evalCache.
const maxEvalCacheSource = 128 << 10

func funcProtoHasTemplates(fp *storage.FuncProto) bool {
	if len(fp.Templates()) > 0 {
		return true
	}
	return slices.ContainsFunc(fp.Protos(), funcProtoHasTemplates)
}

// maxFuncCache is the number of compiled dynamic functions that funcCache keeps.
const maxFuncCache = 256

// maxFuncCacheBytes is the maximum total source byte length retained by funcCache.
const maxFuncCacheBytes = 256 << 10

// maxFuncCacheSource is the maximum combined byte length of params and body cached in funcCache.
const maxFuncCacheSource = 128 << 10

type sizedCacheEntry[K comparable] struct {
	key  K
	size int
}

// sizedCache is a FIFO cache bounded by both entry count and total key byte size.
type sizedCache[K comparable, V any] struct {
	entries map[K]V
	order   []sizedCacheEntry[K]
	head    int
	bytes   int
}

func (c *sizedCache[K, V]) get(k K) (V, bool) {
	v, ok := c.entries[k]
	return v, ok
}

func (c *sizedCache[K, V]) len() int {
	return len(c.entries)
}

func (c *sizedCache[K, V]) add(k K, v V, size, maxEntries, maxBytes int) {
	if size > maxBytes {
		return
	}
	if c.entries == nil {
		c.entries = map[K]V{}
	}
	if _, ok := c.entries[k]; ok {
		return
	}
	for c.head < len(c.order) && (len(c.entries) >= maxEntries || c.bytes+size > maxBytes) {
		old := c.order[c.head]
		c.order[c.head] = sizedCacheEntry[K]{}
		c.head++
		c.bytes -= old.size
		delete(c.entries, old.key)
	}
	if c.head > 0 && (c.head == len(c.order) || (c.head >= 16 && c.head >= len(c.order)/2)) {
		n := copy(c.order, c.order[c.head:])
		clear(c.order[n:])
		c.order = c.order[:n]
		c.head = 0
	}
	c.entries[k] = v
	c.order = append(c.order, sizedCacheEntry[K]{
		key:  k,
		size: size,
	})
	c.bytes += size
}

func (c *sizedCache[K, V]) deleteFunc(match func(K) bool) {
	if len(c.entries) == 0 {
		return
	}
	w := c.head
	for i := c.head; i < len(c.order); i++ {
		e := c.order[i]
		if match(e.key) {
			delete(c.entries, e.key)
			c.bytes -= e.size
			continue
		}
		c.order[w] = e
		w++
	}
	clear(c.order[w:])
	c.order = c.order[:w]
	if w == c.head {
		c.order = nil
		c.head = 0
		c.entries = nil
		c.bytes = 0
	}
}

type funcKey struct {
	kind   functionKind
	params wtf8.String
	body   wtf8.String
	script *scriptOrModule
}

type funcCache struct {
	cache sizedCache[funcKey, *storage.FuncProto]
}

func (c *funcCache) get(k funcKey) *storage.FuncProto {
	p, _ := c.cache.get(k)
	return p
}

func (c *funcCache) add(k funcKey, p *storage.FuncProto) {
	c.cache.add(k, p, len(k.params)+len(k.body), maxFuncCache, maxFuncCacheBytes)
}

func (c *funcCache) deleteScript(script *scriptOrModule) {
	c.cache.deleteFunc(func(k funcKey) bool {
		return k.script == script
	})
}

// evalKey identifies the eval code of an indirect eval or ShadowRealm.prototype.evaluate
// whose referrer is script.
type evalKey struct {
	src    wtf8.String
	script *scriptOrModule
}

// evalCache holds the compiled code of indirect evals and of ShadowRealm.prototype.evaluate.
type evalCache struct {
	cache sizedCache[evalKey, *storage.FuncProto]
}

func (c *evalCache) get(k evalKey) *storage.FuncProto {
	p, _ := c.cache.get(k)
	return p
}

func (c *evalCache) add(k evalKey, p *storage.FuncProto) {
	c.cache.add(k, p, len(k.src), maxEvalCache, maxEvalCacheBytes)
}

func (c *evalCache) deleteScript(script *scriptOrModule) {
	c.cache.deleteFunc(func(k evalKey) bool {
		return k.script == script
	})
}

// directEvalKey identifies the eval code of a source text at a call site of a direct eval
// inside its enclosing FuncProto.
type directEvalKey struct {
	site int
	src  wtf8.String
}

type directEvalCache struct {
	cache sizedCache[directEvalKey, *storage.FuncProto]
}

func (c *directEvalCache) get(k directEvalKey) *storage.FuncProto {
	p, _ := c.cache.get(k)
	return p
}

func (c *directEvalCache) add(k directEvalKey, p *storage.FuncProto) {
	c.cache.add(k, p, len(k.src), maxEvalCache, maxEvalCacheBytes)
}

// evalCacheFor returns the indirect-eval cache for script, or nil when caching would
// retain a foreign realm or dynamically loaded modules of a script.
func (cx *ExecutionContext) evalCacheFor(script *scriptOrModule) *evalCache {
	if script.realm != cx.realm {
		return nil
	}
	if script.module != nil {
		return &script.module.evals
	}
	if script != cx.realm.referrer && len(script.loaded) > 0 {
		return nil
	}
	return &cx.realm.evals
}

// funcCacheFor returns the dynamic-function cache for script, or nil when caching would
// retain a foreign realm or dynamically loaded modules of a script.
func (cx *ExecutionContext) funcCacheFor(script *scriptOrModule) *funcCache {
	if script.realm != cx.realm {
		return nil
	}
	if script.module != nil {
		return &script.module.funcs
	}
	if script != cx.realm.referrer && len(script.loaded) > 0 {
		return nil
	}
	return &cx.realm.funcs
}

// evalArg returns the first argument of a direct eval: args holds the argc arguments, or the
// array of the arguments when argc is negative.
func evalArg(args []storage.Value, argc int) storage.Value {
	switch {
	case argc > 0:
		return args[0]
	case argc < 0:
		if v, ok := args[0].RawObject().ElementAt(0); ok {
			return v
		}
	}
	return storage.Undefined
}

// callEval performs the call instruction i of a function named eval as a direct eval with the
// call site site, when the callee is the eval function, and reports whether it did. argc is as
// for evalArg. The registers may move when it returns.
func (cx *ExecutionContext) callEval(regs []storage.Value, i *bytecode.Instr, site, argc int) (storage.Value, bool) {
	if argc < 0 && regs[i.B+2].RawObject().ElemCount() > MaxCallArgs {
		cx.ThrowRangeError("too many arguments")
	}
	if regs[i.B].RawObject() != cx.Intrinsic(storage.IntrinsicEval) {
		return storage.Undefined, false
	}
	return cx.directEval(evalArg(regs[i.B+2:], argc), site), true
}

// directEval implements PerformEval for a direct eval of x by the running function at its
// call site site.
func (cx *ExecutionContext) directEval(x storage.Value, site int) storage.Value {
	if cx.Interrupted() {
		cx.Poll()
	}
	if !x.IsString() {
		return x
	}
	fr := &cx.frames[len(cx.frames)-1]
	p := cx.evalCode(fr.fp, site, x.String())
	if es := &fr.fp.EvalScopes[site]; es.LazyArguments {
		cx.createLazyArguments(fr, es, p)
	}

	// The eval code is a closure of the calling function, made at the call.
	var upvals []*storage.Upvalue
	if n := len(p.Upvals); n > 0 {
		upvals = make([]*storage.Upvalue, n)
		for j, d := range p.Upvals {
			cx.PollAt(int64(j))
			if d.Local {
				upvals[j] = cx.captureRegister(fr, int(d.Index))
			} else {
				upvals[j] = fr.cl.Fn().Upvals()[d.Index]
			}
		}
	}
	return cx.Call(storage.NewScriptFunction(cx.realm.FunctionShape(), p, upvals, cx.openScopes(fr.cl)), storage.Undefined)
}

// PerformEval implements PerformEval for an indirect eval.
func (cx *ExecutionContext) PerformEval(x storage.Value) storage.Value {
	if !x.IsString() {
		return x
	}
	return cx.Call(cx.newScriptFunction(cx.evalCode(nil, 0, x.String())), storage.RawObjectValue(cx.realm.GlobalThis()))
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
	for i, d := range p.Upvals {
		cx.PollAt(int64(i))
		if !d.Local || d.Index != reg {
			continue
		}
		regs := cx.frameRegs(fr)
		if regs[reg].RawObject() == tdzObject {
			regs[reg] = storage.RawObjectValue(cx.newArguments(fr, true))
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
	if fp != nil {
		script := scriptOrModuleOf(fp)
		cacheable := len(src) <= maxEvalCacheSource
		var k directEvalKey
		if cacheable {
			k = directEvalKey{
				site: site,
				src:  src,
			}
			if dc, ok := fp.DirectEvals().(*directEvalCache); ok {
				if p := dc.get(k); p != nil {
					return p
				}
			}
		}
		// Clone before compiling so neither the cache key nor bytecode.Func.Source pins a
		// larger backing string.
		src = wtf8.Clone(cx, src)
		if cacheable {
			k.src = src
		}
		bc := cx.compileEval(fp, site, src)
		p := cx.link(cx, bc, script)
		// Every evaluation of a tagged template in new eval code has template objects of its own.
		if cacheable && !hasTemplates(bc) {
			dc, ok := fp.DirectEvals().(*directEvalCache)
			if !ok {
				dc = &directEvalCache{}
				fp.SetDirectEvals(dc)
			}
			dc.add(k, p)
		}
		return p
	}
	script := cx.activeScriptOrModule()
	cache := cx.evalCacheFor(script)
	cacheable := cache != nil && len(src) <= maxEvalCacheSource
	var k evalKey
	if cacheable {
		k = evalKey{
			src:    src,
			script: script,
		}
		if p := cache.get(k); p != nil {
			return p
		}
	}
	// Clone before compiling so neither the cache key nor bytecode.Func.Source pins a
	// larger backing string.
	src = wtf8.Clone(cx, src)
	if cacheable {
		k.src = src
	}
	bc := cx.compileEval(nil, 0, src)
	p := cx.link(cx, bc, script)
	// Every evaluation of a tagged template in new eval code has template objects of its own.
	if cacheable && !hasTemplates(bc) {
		cache.add(k, p)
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
	if s.RawObject().Class() == storage.ClassEvalScope {
		return storage.Undefined
	}
	return s
}

// declareEvalVar declares the variable key of eval code in the depth-th innermost dynamic
// scope of the running function cl. With fn not -1, the variable is a function, which the
// register fn of regs holds.
func (cx *ExecutionContext) declareEvalVar(cl *storage.Object, key *storage.Object, depth int, regs []storage.Value, fn int) {
	var o *storage.Object
	for _, scopes := range [...][]*storage.Object{cx.frames[len(cx.frames)-1].scopes, cl.Fn().CapturedScopes()} {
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
		cx.setProp(o, k, regs[fn], storage.RawObjectValue(o))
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
func (cx *ExecutionContext) CreateDynamicFunction(kind functionKind, args []storage.Value) storage.Value {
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
			b := wtf8.LimitedBuilder{Limit: storage.MaxStringLength}
			for i, a := range args[:len(args)-1] {
				cx.PollAt(int64(i))
				if i > 0 {
					if !b.TryWriteString(cx, ",") {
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
	script := cx.activeScriptOrModule()
	cache := cx.funcCacheFor(script)
	cacheable := cache != nil && len(params) <= maxFuncCacheSource && len(body) <= maxFuncCacheSource-len(params)
	var k funcKey
	if cacheable {
		k = funcKey{
			kind:   kind,
			params: params,
			body:   body,
			script: script,
		}
		fp = cache.get(k)
	}
	if fp != nil {
		if cx.Interrupted() {
			cx.Poll()
		}
	} else {
		params = wtf8.Clone(cx, params)
		body = wtf8.Clone(cx, body)
		if cacheable {
			k.params = params
			k.body = body
		}
		var err error
		fp, err = cx.compileFunction("<anonymous>", params, body, pkind, script)
		if err != nil {
			cx.throwCompileError("<anonymous>", err)
		}
		if cacheable && !funcProtoHasTemplates(fp) {
			cache.add(k, fp)
		}
	}
	proto := cx.GetPrototypeFromConstructor(newTarget, fallback)
	f := cx.Call(cx.newScriptFunction(fp), storage.RawObjectValue(cx.realm.GlobalThis()))
	if proto != cx.Intrinsic(fallback) {
		cx.SetPrototypeOf(f.RawObject(), proto)
	}
	return f
}
