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
	"github.com/hajimehoshi/ekuma/internal/srcpos"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const (
	// maxEvalCacheSource is the maximum source byte length cached for eval.
	maxEvalCacheSource = 128 << 10

	// maxFuncCacheSource is the maximum combined byte length of params and body cached for Function.
	maxFuncCacheSource = 128 << 10

	// maxCodeCacheGenEntries is the maximum number of entries in one generation of agentCodeCache.
	maxCodeCacheGenEntries = 256

	// maxCodeCacheGenBytes is the maximum byte budget of one generation of agentCodeCache.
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
	key codeCacheKey

	// bc is the compiled code. It refers to nothing of the runtime.
	bc *bytecode.Func

	// fp is the code that bc was last linked to. The functions that run it keep it alive.
	fp   weak.Pointer[heap.FuncProto]
	size int
}

// agentCodeCache is a bounded two-generation cache of compiled dynamic code owned by an agent.
type agentCodeCache struct {
	hot        map[codeCacheKey]codeCacheEntry
	cold       map[codeCacheKey]codeCacheEntry
	hotBytes   int
	coldBytes  int
	epoch      uint32
	pruneEpoch uint32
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

// codeCacheEntryDead reports whether no lookup can find e again.
func (ag *agent) codeCacheEntryDead(e codeCacheEntry) bool {
	k := e.key
	return k.realm.Value() == nil ||
		(k.script != (weak.Pointer[scriptOrModule]{}) && k.script.Value() == nil) ||
		(k.encloser != (weak.Pointer[heap.FuncProto]{}) && k.encloser.Value() == nil)
}

func (ag *agent) pruneHotCodeCache(poller poll.Poller) {
	c := &ag.codeCache
	var pacer poll.Pacer
	for k, e := range c.hot {
		pacer.Step(poller)
		if ag.codeCacheEntryDead(e) {
			delete(c.hot, k)
			c.hotBytes -= e.size
		}
	}
	pacer.Flush(poller)
}

// rotateCodeCache drops the cold generation and makes the hot one cold.
func (ag *agent) rotateCodeCache() {
	c := &ag.codeCache
	c.cold, c.coldBytes = nil, 0
	if len(c.hot) > 0 {
		c.cold, c.coldBytes = c.hot, c.hotBytes
	}
	c.hot, c.hotBytes = nil, 0
}

func (ag *agent) insertHotCodeCache(poller poll.Poller, e codeCacheEntry) {
	c := &ag.codeCache
	if c.pruneEpoch == 0 {
		c.pruneEpoch = heap.CurrentGCEpoch()
	}
	if old, ok := c.hot[e.key]; ok {
		c.hotBytes -= old.size
		c.hot[e.key] = e
		c.hotBytes += e.size
		return
	}
	if len(c.hot) >= maxCodeCacheGenEntries || c.hotBytes+e.size > maxCodeCacheGenBytes {
		if ep, ok := heap.GCCyclesElapsed(c.pruneEpoch); ok {
			ag.pruneHotCodeCache(poller)
			c.pruneEpoch = ep
		}
		if len(c.hot) >= maxCodeCacheGenEntries || c.hotBytes+e.size > maxCodeCacheGenBytes {
			ag.rotateCodeCache()
		}
	}
	if c.hot == nil {
		c.hot = make(map[codeCacheKey]codeCacheEntry)
	}
	c.hot[e.key] = e
	c.hotBytes += e.size
}

// getCodeCache returns the code cached for k linked with script, or nil when there is none.
// cx must be the context of the realm of k, and script the ScriptOrModule of k.
func (cx *ExecutionContext) getCodeCache(k codeCacheKey, script *scriptOrModule) *heap.FuncProto {
	c := &cx.codeCache
	if !c.hasEntries() {
		return nil
	}
	n := len(k.params) + len(k.body)
	if n >= poll.WorkThreshold {
		poll.Work(cx, n)
	}
	e, ok := c.hot[k]
	if !ok {
		if len(c.cold) == 0 {
			return nil
		}
		if n >= poll.WorkThreshold {
			poll.Work(cx, n)
		}
		if e, ok = c.cold[k]; !ok {
			return nil
		}
		delete(c.cold, k)
		c.coldBytes -= e.size
		if len(c.cold) == 0 {
			c.cold = nil
		}
		cx.insertHotCodeCache(cx, e)
	}
	if fp := e.fp.Value(); fp != nil {
		return fp
	}
	fp := cx.linkFunc(cx, e.bc, script, false)
	e.fp = weak.Make(fp)
	// The strings of e.key are detached copies, while those of k can share a larger buffer.
	c.hot[e.key] = e
	return fp
}

func funcShortcutsSize(sc *bytecode.FuncShortcuts) int64 {
	total := int64(48)
	if sc.Leaf != nil {
		total += 160
	}
	total += int64(len(sc.SimpleCtor)) * 24
	if sc.ForwardCtor != nil {
		total += 48
	}
	if sc.SimpleNewWrapper != nil {
		total += 48 + int64(len(sc.SimpleNewWrapper.Params))*4
	}
	return total
}

// codeCacheEntrySize returns an estimated byte footprint for caching k and bc,
// capped at maxCodeCacheGenBytes+1 as soon as the budget is exceeded.
func codeCacheEntrySize(poller poll.Poller, k codeCacheKey, bc *bytecode.Func, script *scriptOrModule) int {
	total := int64(len(k.params)) + int64(len(k.body)) + int64(len(script.file))
	if total > maxCodeCacheGenBytes {
		return maxCodeCacheGenBytes + 1
	}
	var pacer poll.Pacer
	defer pacer.Flush(poller)
	var seenBindings map[*bytecode.EvalBindings]struct{}
	var seenLines map[*srcpos.Table]struct{}
	work := []*bytecode.Func{bc}
	for len(work) > 0 {
		pacer.Step(poller)
		f := work[len(work)-1]
		work = work[:len(work)-1]
		total += 256 +
			int64(len(f.Name)) +
			int64(len(f.Code))*16 +
			int64(len(f.Consts))*48 +
			int64(len(f.Handlers))*24 +
			int64(len(f.HandlerSpans))*16 +
			int64(len(f.Upvals))*16 +
			int64(len(f.Protos))*8 +
			int64(len(f.SuspendPCs))*4 +
			int64(len(f.SuspendLive))*8 +
			int64(len(f.Keys))*16 +
			int64(len(f.Templates))*72 +
			int64(len(f.ObjectLits))*24 +
			int64(len(f.RegExps))*32 +
			int64(len(f.EvalScopes))*64 +
			int64(len(f.EvalEnvs))*32 +
			int64(len(f.Positions))*8 +
			int64(len(f.ShadowedParams))
		if !poll.EqualString(poller, f.File, script.file) {
			total += int64(len(f.File))
		}
		if f.Lines != nil {
			if _, ok := seenLines[f.Lines]; !ok {
				if seenLines == nil {
					seenLines = make(map[*srcpos.Table]struct{})
				}
				seenLines[f.Lines] = struct{}{}
				// For eval, bc.Lines shares its backing string with k.body; Function
				// constructors and detached sub-tables hold distinct source buffers.
				includeSrc := k.kind == codeCacheDynamicFunc || f.Lines != bc.Lines
				total += f.Lines.MemoryBytes(includeSrc)
			}
		} else if len(f.Source) > 0 && !(f == bc && k.kind != codeCacheDynamicFunc && len(f.Source) == len(k.body)) {
			total += int64(len(f.Source))
		}
		if f.Shortcuts != nil {
			total += funcShortcutsSize(f.Shortcuts)
		}
		if total > maxCodeCacheGenBytes {
			return maxCodeCacheGenBytes + 1
		}
		for _, c := range f.Consts {
			pacer.Step(poller)
			total += int64(len(c.Str)) + int64(len(c.Bytes))
			if total > maxCodeCacheGenBytes {
				return maxCodeCacheGenBytes + 1
			}
		}
		for _, key := range f.Keys {
			pacer.Step(poller)
			total += int64(len(key))
			if total > maxCodeCacheGenBytes {
				return maxCodeCacheGenBytes + 1
			}
		}
		for i := range f.Templates {
			pacer.Step(poller)
			tmpl := &f.Templates[i]
			total += int64(len(tmpl.Cooked))*16 + int64(len(tmpl.HasCooked)) + int64(len(tmpl.Raw))*16
			if total > maxCodeCacheGenBytes {
				return maxCodeCacheGenBytes + 1
			}
			for _, s := range tmpl.Cooked {
				pacer.Step(poller)
				total += int64(len(s))
				if total > maxCodeCacheGenBytes {
					return maxCodeCacheGenBytes + 1
				}
			}
			for _, s := range tmpl.Raw {
				pacer.Step(poller)
				total += int64(len(s))
				if total > maxCodeCacheGenBytes {
					return maxCodeCacheGenBytes + 1
				}
			}
		}
		for _, lit := range f.ObjectLits {
			pacer.Step(poller)
			total += int64(len(lit)) * 4
			if total > maxCodeCacheGenBytes {
				return maxCodeCacheGenBytes + 1
			}
		}
		for _, re := range f.RegExps {
			pacer.Step(poller)
			total += int64(len(re.Pattern)) + int64(len(re.Flags))
			if total > maxCodeCacheGenBytes {
				return maxCodeCacheGenBytes + 1
			}
		}
		for i := range f.EvalScopes {
			pacer.Step(poller)
			es := &f.EvalScopes[i]
			total += int64(len(es.Vars)) * 48
			if total > maxCodeCacheGenBytes {
				return maxCodeCacheGenBytes + 1
			}
			for j := range es.Vars {
				pacer.Step(poller)
				total += int64(len(es.Vars[j].Name))
				if total > maxCodeCacheGenBytes {
					return maxCodeCacheGenBytes + 1
				}
			}
			for node := es.Bindings; node != nil; node = node.Parent {
				pacer.Step(poller)
				if _, ok := seenBindings[node]; ok {
					break
				}
				if seenBindings == nil {
					seenBindings = make(map[*bytecode.EvalBindings]struct{})
				}
				seenBindings[node] = struct{}{}
				total += 48 + int64(len(node.Vars))*48
				if total > maxCodeCacheGenBytes {
					return maxCodeCacheGenBytes + 1
				}
				for j := range node.Vars {
					pacer.Step(poller)
					total += int64(len(node.Vars[j].Name))
					if total > maxCodeCacheGenBytes {
						return maxCodeCacheGenBytes + 1
					}
				}
			}
		}
		for i := range f.EvalEnvs {
			pacer.Step(poller)
			total += int64(len(f.EvalEnvs[i].Regs)) * 4
			if total > maxCodeCacheGenBytes {
				return maxCodeCacheGenBytes + 1
			}
		}
		work = poll.AppendSlice(poller, work, f.Protos...)
	}
	return limits.NarrowInt(total)
}

// linkDynamicCode links bc, the code compiled for k, with script. With cacheable, it also caches
// bc for k, which must not be cached yet and whose strings must be detached.
func (cx *ExecutionContext) linkDynamicCode(k codeCacheKey, bc *bytecode.Func, script *scriptOrModule, cacheable bool) *heap.FuncProto {
	// Every evaluation of a tagged template in new dynamic code has template objects of its own.
	if !cacheable || bytecodeFuncHasTemplates(cx, bc) {
		return cx.link(cx, bc, script)
	}
	size := codeCacheEntrySize(cx, k, bc, script)
	if size > maxCodeCacheGenBytes {
		return cx.link(cx, bc, script)
	}
	fp := cx.linkFunc(cx, bc, script, false)
	c := &cx.codeCache
	if !c.hasEntries() {
		ep := heap.CurrentGCEpoch()
		c.epoch = ep
		c.pruneEpoch = ep
	}
	cx.insertHotCodeCache(cx, codeCacheEntry{
		key:  k,
		bc:   bc,
		fp:   weak.Make(fp),
		size: size,
	})
	return fp
}

func (ag *agent) sweepCodeCache(poller poll.Poller, epoch uint32) {
	c := &ag.codeCache
	c.cold, c.coldBytes = nil, 0
	ag.pruneHotCodeCache(poller)
	var pacer poll.Pacer
	var work []*heap.FuncProto
	for _, e := range c.hot {
		pacer.Step(poller)
		fp := e.fp.Value()
		if fp == nil {
			continue
		}
		work = poll.Append(poller, work[:0], fp)
		for len(work) > 0 {
			pacer.Step(poller)
			p := work[len(work)-1]
			work = work[:len(work)-1]
			p.ClearInlineCaches(poller)
			work = poll.AppendSlice(poller, work, p.Protos()...)
		}
	}
	pacer.Flush(poller)
	ag.rotateCodeCache()
	c.epoch = epoch
	c.pruneEpoch = epoch
}

func bytecodeFuncHasTemplates(poller poll.Poller, bc *bytecode.Func) bool {
	if len(bc.Templates) > 0 {
		return true
	}
	if len(bc.Protos) == 0 {
		return false
	}
	var pacer poll.Pacer
	stack := poll.MakeSliceCap[*bytecode.Func](poller, 0, len(bc.Protos))
	stack = poll.AppendSlice(poller, stack, bc.Protos...)
	for len(stack) > 0 {
		pacer.Step(poller)
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(cur.Templates) > 0 {
			pacer.Flush(poller)
			return true
		}
		for _, child := range cur.Protos {
			pacer.Step(poller)
			stack = poll.Append(poller, stack, child)
		}
	}
	pacer.Flush(poller)
	return false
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
		var maxEnvDepth uint32
		for j, d := range p.Upvals {
			cx.PollAt(int64(j))
			if d.EnvDepth > maxEnvDepth && d.Index >= 0 {
				maxEnvDepth = d.EnvDepth
			}
		}
		cx.FinishPollAt(int64(n))

		var envs []*evalEnv
		if maxEnvDepth > 1 {
			envs = poll.MakeSlice[*evalEnv](cx, limits.NarrowInt(maxEnvDepth))
			env := evalEnvHead
			var steps int64
			for step := uint32(0); step < maxEnvDepth && env != nil; step++ {
				cx.PollAt(steps)
				steps++
				envs[step] = env
				env = env.parent
			}
			cx.FinishPollAt(steps)
		}

		upvals = poll.MakeSlice[*heap.Upvalue](cx, n)
		var captures []localCapture
		var base int
		if fr.gen == nil {
			base = fr.base
		}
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
				var env *evalEnv
				if maxEnvDepth == 1 {
					env = evalEnvHead
				} else {
					env = envs[d.EnvDepth-1]
				}
				upvals[j] = env.upvals[d.Index]
			case d.Local:
				if n <= evalCaptureBatchThreshold {
					upvals[j] = cx.captureRegister(fr, int(d.Index))
				} else {
					if captures == nil {
						captures = poll.MakeSliceCap[localCapture](cx, 0, n-j)
					}
					captures = append(captures, localCapture{
						index: base + int(d.Index),
						slot:  j,
					})
				}
			default:
				upvals[j] = heap.ObjectFn(fr.cl).Upvals()[d.Index]
			}
		}
		cx.FinishPollAt(int64(n))
		if len(captures) > 0 {
			cx.captureLocalBatch(cx, fr, cx.frameRegs(fr), captures, upvals)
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
			return poll.CompareString(cx, v.Name, name)
		})
		if !ok || !es.Vars[i].Local {
			return
		}
		reg = es.Vars[i].Index
	}
	regs := cx.frameRegs(fr)
	if heap.ValueRawObject(regs[reg]) != tdzObject {
		if fr.gen != nil {
			fr.gen.extra = nil
		}
		return
	}
	for i, d := range p.Upvals {
		cx.PollAt(int64(i))
		if !(d.EnvDepth == 0 && d.Local && d.Index == reg || d.EnvDepth == 1 && d.Index < 0) {
			continue
		}
		cx.FinishPollAt(int64(i + 1))
		regs[reg] = heap.RawObjectValue(cx.newArguments(fr, true))
		if fr.gen != nil {
			fr.gen.extra = nil
		}
		return
	}
	cx.FinishPollAt(int64(len(p.Upvals)))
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
			if p := cx.getCodeCache(k, script); p != nil {
				return p
			}
		}
		bc, owned := cx.compileEval(fp, site, src)
		k.body = owned
		return cx.linkDynamicCode(k, bc, script, cacheable)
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
		if p := cx.getCodeCache(k, script); p != nil {
			return p
		}
	}
	bc, owned := cx.compileEval(nil, 0, src)
	k.body = owned
	return cx.linkDynamicCode(k, bc, script, cacheable)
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
		var seenPriv poll.StringSet[string]
		var pacer poll.Pacer
		for node := es.Bindings; node != nil; node = node.Parent {
			pacer.Step(cx)
			for _, v := range node.Vars {
				pacer.Step(cx)
				if name, ok := strings.CutPrefix(v.Name, "#"); ok {
					if seenPriv.Add(cx, &pacer, name) {
						opts.PrivateNames = poll.Append(cx, opts.PrivateNames, name)
					}
				}
			}
		}
		pacer.Flush(cx)
	} else {
		for i, v := range es.Vars {
			cx.PollAt(int64(i))
			if name, ok := strings.CutPrefix(v.Name, "#"); ok {
				opts.PrivateNames = poll.Append(cx, opts.PrivateNames, name)
			}
		}
		cx.FinishPollAt(int64(len(es.Vars)))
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

const evalCaptureBatchThreshold = 8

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
	if len(desc.Regs) <= evalCaptureBatchThreshold {
		for j, reg := range desc.Regs {
			cx.PollAt(int64(j))
			upvals[j] = ag.captureRegister(curFr, int(reg))
		}
		cx.FinishPollAt(int64(len(desc.Regs)))
	} else {
		var base int
		if curFr.gen == nil {
			base = curFr.base
		}
		captures := poll.MakeSlice[localCapture](cx, len(desc.Regs))
		for j, reg := range desc.Regs {
			cx.PollAt(int64(j))
			captures[j] = localCapture{
				index: base + int(reg),
				slot:  j,
			}
		}
		cx.FinishPollAt(int64(len(desc.Regs)))
		ag.captureLocalBatch(cx, curFr, regs, captures, upvals)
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
			locals = poll.Append(cx, locals, node)
		}
		if node.CrossFunc {
			break
		}
	}
	cur := evalEnvHead
	var base int
	var regs []heap.Value
	if fr.gen == nil {
		base = fr.base
	}
	for _, node := range slices.Backward(locals) {
		cx.PollAt(steps)
		steps++
		upvals := poll.MakeSlice[*heap.Upvalue](cx, len(node.Vars))
		if len(node.Vars) <= evalCaptureBatchThreshold {
			for j, v := range node.Vars {
				cx.PollAt(steps)
				steps++
				if v.Local {
					upvals[j] = cx.captureRegister(fr, int(v.Index))
				} else {
					upvals[j] = heap.ObjectFn(fr.cl).Upvals()[v.Index]
				}
			}
		} else {
			var captures []localCapture
			parentUpvals := heap.ObjectFn(fr.cl).Upvals()
			for j, v := range node.Vars {
				cx.PollAt(steps)
				steps++
				if v.Local {
					if captures == nil {
						captures = poll.MakeSliceCap[localCapture](cx, 0, len(node.Vars)-j)
					}
					captures = append(captures, localCapture{
						index: base + int(v.Index),
						slot:  j,
					})
				} else {
					upvals[j] = parentUpvals[v.Index]
				}
			}
			if len(captures) > 0 {
				if regs == nil {
					regs = cx.frameRegs(fr)
				}
				cx.captureLocalBatch(cx, fr, regs, captures, upvals)
			}
		}
		poll.BeforeAllocFor[evalEnv](cx, 1)
		cur = &evalEnv{
			descIdx: -1,
			parent:  cur,
			upvals:  upvals,
		}
	}
	cx.FinishPollAt(steps)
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
			b := wtf8.LimitedBuilder{Limit: limits.StringLength()}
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
			cx.FinishPollAt(int64(len(args) - 1))
			//ekuma:bounded-wtf8 canonical WTF-8 from LimitedBuilder.BackedString
			params = wtf8.String(b.BackedString(cx).Str)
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
		fp = cx.getCodeCache(k, script)
	}
	if heap.PollerInterrupted(&cx.space.Poller) {
		cx.Poll()
	}
	if fp == nil {
		bc, err := cx.compileFunction("<anonymous>", params, body, pkind)
		if err != nil {
			cx.throwCompileError("<anonymous>", err)
		}
		if cacheable {
			k.params = wtf8.Clone(cx, k.params)
			k.body = wtf8.Clone(cx, k.body)
		}
		// The function has the active ScriptOrModule of its creation.
		fp = cx.linkDynamicCode(k, bc, script, cacheable)
	}
	proto := cx.GetPrototypeFromConstructor(newTarget, fallback)
	var f *heap.Object
	if fp.IsScript {
		f = heap.ValueRawObject(cx.Call(cx.newScriptFunction(fp), heap.RawObjectValue(heap.RealmGlobalThis(&cx.realm.realmPart))))
	} else {
		f = cx.newClosure(fp, nil)
	}
	if proto != cx.Intrinsic(fallback) {
		cx.SetPrototypeOf(f, proto)
	}
	return heap.RawObjectValue(f)
}
