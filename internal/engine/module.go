// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/modulegraph"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// scriptOrModule is what a Script Record or a Module Record is as the referrer of an import,
// and what the realm is for code that has no ScriptOrModule.
type scriptOrModule struct {
	// file names the script or source text module, and is empty for a synthetic module and for
	// the realm.
	file string

	// module is the Module Record, or nil for a script and for the realm.
	module *Module

	// realm is the [[Realm]] of the script or module, or the realm itself.
	realm *realm

	// loaded is the [[LoadedModules]], by requestKey.
	loaded map[string]*Module
}

// ModuleRequest is a ModuleRequest Record. [ModuleRequest.Attributes] are sorted by key.
type ModuleRequest struct {
	Specifier  wtf8.String
	Attributes []bytecode.ImportAttribute
}

// requestKey returns the key of r in [[LoadedModules]]: requests are equal when their keys are.
func requestKey(r ModuleRequest) string {
	var b strings.Builder
	add := func(s wtf8.String) {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(string(s))
	}
	add(r.Specifier)
	for _, a := range r.Attributes {
		add(a.Key)
		add(a.Value)
	}
	return b.String()
}

// hostLoadImportedModuleFunc implements HostLoadImportedModule synchronously: it returns the
// module that the request req of the referrer resolves to. cx is the executing context.
// referrerContext is the context of the importing script, module, or realm. referrer is the
// importing module, or nil for a script or realm. file is the name of the script or module,
// or empty. The engine calls the loader at most once per successfully resolved request
// for a given referrer.
//
// The error is an [*storage.Error] for a thrown value, a [*SyntaxError], or any other error, which is
// thrown as an Error with its message.
type hostLoadImportedModuleFunc func(cx *ExecutionContext, referrer *Module, file string, referrerContext *ExecutionContext, req ModuleRequest) (*Module, error)

// hostGetImportMetaPropertiesFunc implements HostGetImportMetaProperties: it returns the
// properties of the object import.meta of the module m, which is created then.
type hostGetImportMetaPropertiesFunc func(cx *ExecutionContext, m *Module) (keys []storage.PropKey, values []storage.Value)

// moduleHost holds the host functions of the agent for modules.
type moduleHost struct {
	load hostLoadImportedModuleFunc
	meta hostGetImportMetaPropertiesFunc
}

// SetHostLoadImportedModule sets the implementation of HostLoadImportedModule. Without one,
// every import fails with a TypeError.
func (ag *agent) SetHostLoadImportedModule(f hostLoadImportedModuleFunc) {
	ag.modules.load = f
}

// SetHostGetImportMetaProperties sets the implementation of HostGetImportMetaProperties.
// Without one, import.meta has no properties.
func (ag *agent) SetHostGetImportMetaProperties(f hostGetImportMetaPropertiesFunc) {
	ag.modules.meta = f
}

// asyncDepsCache memoizes asyncTransitiveDependencies results for acyclic linked
// non-TLA modules during a downward evaluation walk.
type asyncDepsCache struct {
	rootIndex int
	entries   map[*Module][]*Module
}

// moduleEvaluations tracks the evaluation order of the modules of an agent.
type moduleEvaluations struct {
	// Nested evaluations share the discovery order until the outermost one returns.
	dfsIndex int

	// nestedRoots records the discovery index of the traversal that entered
	// each module during reentry, even after it has left the stack.
	nestedRoots map[*Module]int

	// joinedAsync maps members of a joined component to its async entry.
	joinedAsync map[*Module]*Module

	// asyncDeps caches acyclic asyncTransitiveDependencies results during a downward
	// evaluation walk and is cleared before any module executes or finishes.
	asyncDeps *asyncDepsCache

	// asyncOrder is the last [[AsyncEvaluationOrder]] that was given out.
	asyncOrder int
}

// nextAsyncOrder returns a new [[AsyncEvaluationOrder]], greater than all the earlier ones.
func (e *moduleEvaluations) nextAsyncOrder() int {
	e.asyncOrder++
	return e.asyncOrder
}

type moduleStatus uint8

const (
	moduleNew moduleStatus = iota
	moduleUnlinked
	moduleLinking
	moduleLinked
	moduleEvaluating
	moduleEvaluatingAsync
	moduleEvaluated
)

// The special values of Module.asyncOrder besides the positive orders.
const (
	asyncOrderUnset = 0
	asyncOrderDone  = -1
)

// Module is a Source Text Module Record or a Synthetic Module Record.
type Module struct {
	ref         scriptOrModule
	hostDefined any

	// node is the node of m in the graph of modules. Its Code() describes a source text module, and
	// is nil for a synthetic module.
	node modulegraph.Node[*Module]

	body *storage.FuncProto

	// env holds the bindings of the top level, in the order of node.Code().Bindings or
	// node.SyntheticExportNames(). An import shares the exporting module's binding.
	env []*storage.Upvalue
	fn  *storage.Object

	status moduleStatus

	// loading reports whether a walk of loadModuleGraph has visited m and not finished.
	loading bool

	// evalError is the [[EvaluationError]] when hasError is set.
	evalError storage.Value
	hasError  bool

	dfsIndex         int
	dfsAncestorIndex int
	scc              *moduleSCC

	// evalStack points to the active innerModuleEvaluation stack while status == moduleEvaluating.
	evalStack *[]*Module

	// evalList fixes the dependencies at entry. Reentry can change which modules
	// a deferred import would collect.
	evalList []*Module

	// asyncOrder is the [[AsyncEvaluationOrder]]: asyncOrderUnset, asyncOrderDone or a positive order.
	asyncOrder int

	asyncParents     []*Module
	pendingAsyncDeps int

	// evalEnv is the job envelope captured when evaluation begins.
	evalEnv jobEnvelope

	namespace         *storage.Object
	deferredNamespace *storage.Object
	meta              *storage.Object

	// source is the [[ModuleSource]], or nil when m has none.
	source *storage.Object
}

// HostDefined returns the [[HostDefined]] of m.
func (m *Module) HostDefined() any {
	return m.hostDefined
}

// newCell returns a binding that holds v and refers to no register.
func newCell(v storage.Value) *storage.Upvalue {
	return storage.NewClosedUpvalue(v)
}

// UnboundModule is a compiled source text module that can be bound by multiple agents.
type UnboundModule struct {
	body *bytecode.Func
	code *bytecode.Module
}

// ParseModule implements ParseModule for the source text src. file names the module in error
// messages and stack traces, and hostDefined is the [[HostDefined]]. The error is a [*SyntaxError]
// when src is not a valid module. poller is called now and then during a long parse, and may stop
// it by panicking. While JavaScript is running, an interruption also stops the parse.
func (cx *ExecutionContext) ParseModule(poller poll.Poller, file, src string, hostDefined any) (*Module, error) {
	p := cx.parsePoll(poller)
	u, err := compileModuleCode(p, file, src)
	if err != nil {
		return nil, err
	}
	return cx.newSourceTextModule(p, u, hostDefined, true), nil
}

// ParseUnboundModule parses src as a source text module for no particular agent. poller, when not
// nil, is called now and then during a long parse, and may stop it by panicking.
func ParseUnboundModule(poller poll.Poller, file, src string) (*UnboundModule, error) {
	u, err := compileModuleCode(poller, file, src)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// BindModule creates a fresh module record of u in the current realm.
func (cx *ExecutionContext) BindModule(u *UnboundModule, hostDefined any) *Module {
	return cx.newSourceTextModule(nil, *u, hostDefined, false)
}

// compileModuleCode parses and compiles the module src. The error is a [*SyntaxError] when src
// is not a valid module. poller, when not nil, is called now and then during a long parse or
// compilation, and may stop it by panicking.
func compileModuleCode(poller poll.Poller, file, src string) (UnboundModule, error) {
	prog, err := parser.ParseModule(wtf8.FromValidUTF8(poller, src), parser.Options{
		Poll: poller,
	})
	if err != nil {
		return UnboundModule{}, toSyntaxError(file, err)
	}
	bc, code, err := compiler.CompileModule(poller, prog, file)
	if err != nil {
		return UnboundModule{}, toSyntaxError(file, err)
	}
	return UnboundModule{
		body: bc,
		code: code,
	}, nil
}

func (cx *ExecutionContext) newSourceTextModule(poller poll.Poller, u UnboundModule, hostDefined any, consume bool) *Module {
	m := &Module{
		hostDefined: hostDefined,
		env:         make([]*storage.Upvalue, len(u.code.Bindings)),
	}
	m.node = modulegraph.NewSourceNode(m, u.code)
	m.ref = scriptOrModule{
		file:   u.body.File,
		module: m,
		realm:  cx.realm,
	}
	m.body = cx.linkFunc(poller, u.body, &m.ref, consume)
	var pacer poll.Pacer
	for i := range m.env {
		pacer.Step(poller)
		m.env[i] = newCell(tdz)
	}
	return m
}

// SyntheticExport is an export name and its value in a synthetic module.
type SyntheticExport struct {
	Name  string
	Value storage.Value
}

// CreateSyntheticModule returns a synthetic module with the given exports and [[HostDefined]].
// The export names must be unique. It may reorder exports.
func (cx *ExecutionContext) CreateSyntheticModule(exports []SyntheticExport, hostDefined any) *Module {
	m := &Module{
		hostDefined: hostDefined,
		env:         make([]*storage.Upvalue, len(exports)),
		status:      moduleEvaluated,
	}
	exportNames := make([]string, len(exports))
	slices.SortFunc(exports, func(a, b SyntheticExport) int {
		return strings.Compare(a.Name, b.Name)
	})
	for binding, e := range exports {
		exportNames[binding] = e.Name
		m.env[binding] = newCell(e.Value)
	}
	m.node = modulegraph.NewSyntheticNode(m, exportNames)
	m.ref = scriptOrModule{
		module: m,
		realm:  cx.realm,
	}
	return m
}

// CreateDefaultExportSyntheticModule returns a synthetic module whose only export is default.
func (cx *ExecutionContext) CreateDefaultExportSyntheticModule(v storage.Value, hostDefined any) *Module {
	return cx.CreateSyntheticModule([]SyntheticExport{
		{
			Name:  "default",
			Value: v,
		},
	}, hostDefined)
}

// SetModuleSource makes source, a module source object, the [[ModuleSource]] of m, which
// source phase imports of m give. m must not be a source text module.
func (m *Module) SetModuleSource(source *storage.Object) {
	if m.isCyclic() {
		panic("engine: a source text module cannot have a module source")
	}
	m.source = source
}

// getModuleSource implements GetModuleSource. ok is false when m has no module source, and
// the result is the error to throw then.
func (cx *ExecutionContext) getModuleSource(m *Module) (storage.Value, bool) {
	if m.source == nil {
		return cx.NewError(ErrorKindSyntax, "a source phase import is not available for this module"), false
	}
	return storage.RawObjectValue(m.source), true
}

// isCyclic reports whether m is a Cyclic Module Record.
func (m *Module) isCyclic() bool {
	return m.node.Code() != nil
}

// LoadRequestedModules implements LoadRequestedModules for a host whose loading completes
// synchronously: it loads the modules that m and its dependencies request. Once it has
// completed for m, it does nothing. A thrown exception is reported as an [*storage.Error].
func (m *Module) LoadRequestedModules() error {
	cx := &m.ref.realm.context
	_, err := cx.enter(func() storage.Value {
		if e, ok := cx.loadModuleGraph(m); !ok {
			cx.Throw(e)
		}
		return storage.Undefined
	})
	return err
}

// Link implements Link, after [Module.LoadRequestedModules] when m is not loaded. Once m is
// linked, it does nothing. A thrown exception is reported as an [*storage.Error].
func (m *Module) Link() error {
	cx := &m.ref.realm.context
	_, err := cx.enter(func() storage.Value {
		cx.loadAndLink(m)
		return storage.Undefined
	})
	return err
}

// loadAndLink loads and links m unless that is done, and throws the error of a failure.
func (cx *ExecutionContext) loadAndLink(m *Module) {
	if e, ok := cx.loadModuleGraph(m); !ok {
		cx.Throw(e)
	}
	if e, ok := cx.linkModule(m); !ok {
		cx.Throw(e)
	}
}

// Evaluate implements Evaluate, after [Module.Link] when m is not linked. It returns the promise of the evaluation. A failure to load or
// link, which comes before any module code runs, is reported as an [*storage.Error].
func (m *Module) Evaluate() (storage.Value, error) {
	cx := &m.ref.realm.context
	return cx.enter(func() storage.Value {
		cx.loadAndLink(m)
		return cx.evaluateModule(m)
	})
}

// GetModuleNamespace implements GetModuleNamespace for the evaluation phase, after [Module.Link]
// when m is not linked. A thrown exception is reported as an [*storage.Error].
func (m *Module) GetModuleNamespace() (storage.Value, error) {
	cx := &m.ref.realm.context
	return cx.enter(func() storage.Value {
		cx.loadAndLink(m)
		return storage.RawObjectValue(m.getNamespace())
	})
}

// ParseJSONModule implements ParseJSONModule for the source text src. hostDefined is the
// [[HostDefined]]. A src that is not JSON is reported as an [*storage.Error] holding the JavaScript
// SyntaxError.
func (cx *ExecutionContext) ParseJSONModule(src string, hostDefined any) (*Module, error) {
	v, err := cx.enter(func() storage.Value {
		if len(src) > storage.MaxStringLength {
			cx.ThrowRangeError("invalid string length")
		}
		if cx.realm.parseJSON != nil {
			w := wtf8.FromValidUTF8(cx, src)
			if len(w) > storage.MaxStringLength {
				cx.ThrowRangeError("invalid string length")
			}
			return cx.realm.parseJSON(cx, w)
		}
		return cx.Call(cx.Intrinsic(storage.IntrinsicJSONParse), storage.Undefined, cx.HostString(src, true))
	})
	if err != nil {
		return nil, err
	}
	return cx.CreateDefaultExportSyntheticModule(v, hostDefined), nil
}

// activeScriptOrModule implements GetActiveScriptOrModule, with the realm standing for null.
func (cx *ExecutionContext) activeScriptOrModule() *scriptOrModule {
	minFrame, minNative := 0, 0
	if n := len(cx.entryFrames); n > 0 {
		minFrame = cx.entryFrames[n-1]
		minNative = cx.entryNatives[n-1]
	}
	j := len(cx.natives) - 1
	for i := len(cx.frames); i >= minFrame; i-- {
		for ; j >= minNative && cx.natives[j].frames >= i; j-- {
			if fn := cx.natives[j].f.Fn(); fn != nil {
				if info := fn.Info(); info != nil {
					if r := info.Realm(); r != nil {
						nr := cx.contextOf(r).realm
						if nr != cx.realm && (cx.realm.isShadow || nr.isShadow) {
							return cx.realm.referrer
						}
					}
				}
			}
		}
		if i == minFrame {
			break
		}
		fp := cx.frames[i-1].fp
		frRealm := cx.contextOf(fp.Realm()).realm
		if frRealm != cx.realm && (cx.realm.isShadow || frRealm.isShadow) {
			return cx.realm.referrer
		}
		if ref := scriptOrModuleOf(fp); ref != ref.realm.referrer {
			return ref
		}
	}
	return cx.realm.referrer
}

// errorValue returns the value to throw for an error of the host.
func (cx *ExecutionContext) errorValue(r *realm, err error) storage.Value {
	if e, ok := errors.AsType[*storage.Error](err); ok {
		return e.Value
	}
	if e, ok := errors.AsType[*SyntaxError](err); ok {
		return r.context.NewError(ErrorKindSyntax, e.messageWithPosition())
	}
	return r.context.NewGoError(err)
}

// loadImportedModule returns the module of the request req of the referrer ref from its
// [[LoadedModules]], or loads it with HostLoadImportedModule and records it. ok is false
// when loading fails, and the result is the error to throw then.
func (cx *ExecutionContext) loadImportedModule(ref *scriptOrModule, req ModuleRequest) (m *Module, e storage.Value, ok bool) {
	k := requestKey(req)
	if m := ref.loaded[k]; m != nil {
		return m, storage.Undefined, true
	}
	r := ref.realm
	if cx.modules.load == nil {
		return nil, r.context.NewError(ErrorKindType, "cannot import '"+wtf8.DisplayUTF8(req.Specifier)+"': there is no module loader"), false
	}
	m, err := cx.modules.load(cx, ref.module, ref.file, &r.context, req)
	cx.ResumeInterruption()
	if err != nil {
		return nil, cx.errorValue(r, err), false
	}
	if m == nil {
		return nil, r.context.NewError(ErrorKindType, "cannot import '"+wtf8.DisplayUTF8(req.Specifier)+"'"), false
	}
	if ref.loaded == nil {
		ref.loaded = map[string]*Module{}
	}
	ref.loaded[k] = m
	return m, storage.Undefined, true
}

// allImportAttributesSupported implements AllImportAttributesSupported.
func allImportAttributesSupported(attrs []bytecode.ImportAttribute) bool {
	for _, a := range attrs {
		if a.Key != "type" {
			return false
		}
	}
	return true
}

// moduleRequest converts the request of compiled code to a [ModuleRequest].
func moduleRequest(r bytecode.ModuleRequest) ModuleRequest {
	return ModuleRequest{
		Specifier:  r.Specifier,
		Attributes: r.Attributes,
	}
}

// modulePollStep advances a Pacer so module-graph loops call Poll every 1024 steps.
const modulePollStep = poll.Interval / 1024

// loadModuleGraph implements LoadRequestedModules and InnerModuleLoading for a host whose
// loading completes synchronously. ok is false when loading fails, and the result is the
// error that rejects the promise of LoadRequestedModules then.
//
// Loading fails when it reaches a module that an unfinished call, such as one that the
// module loader of the host entered from, is loading.
func (cx *ExecutionContext) loadModuleGraph(root *Module) (storage.Value, bool) {
	type frame struct {
		m *Module
		i int
	}
	visited := map[*Module]bool{}
	var order []*Module
	defer func() {
		for _, m := range order {
			m.loading = false
		}
	}()
	var stack []frame
	visit := func(m *Module) bool {
		if !m.isCyclic() || m.status != moduleNew || visited[m] {
			return true
		}
		if m.loading {
			return false
		}
		visited[m] = true
		m.loading = true
		order = append(order, m)
		stack = append(stack, frame{m: m})
		return true
	}
	if !visit(root) {
		return cx.loadingError(root.ref.realm, root), false
	}
	var pacer poll.Pacer
	for len(stack) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		top := &stack[len(stack)-1]
		if top.i == len(top.m.node.Code().Requests) {
			stack = stack[:len(stack)-1]
			continue
		}
		m, i := top.m, top.i
		top.i++
		req := moduleRequest(m.node.Code().Requests[i])
		if !allImportAttributesSupported(req.Attributes) {
			return m.ref.realm.context.NewError(ErrorKindSyntax, "unsupported import attribute"), false
		}
		dep, e, ok := cx.loadImportedModule(&m.ref, req)
		if !ok {
			return e, false
		}
		m.node.Requested()[i] = &dep.node
		if m.node.Code().Requests[i].Phase == bytecode.PhaseSource {
			continue
		}
		if !visit(dep) {
			return cx.loadingError(m.ref.realm, dep), false
		}
	}
	for _, m := range order {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		if m.status == moduleNew {
			m.status = moduleUnlinked
		}
	}
	return storage.Undefined, true
}

// loadingError returns the TypeError of loading m while an unfinished call is loading it.
func (cx *ExecutionContext) loadingError(r *realm, m *Module) storage.Value {
	return r.context.NewError(ErrorKindType, "cannot load '"+m.ref.file+"' while it is being loaded")
}

// loadRequestedModules implements LoadRequestedModules: it returns its promise.
func (cx *ExecutionContext) loadRequestedModules(m *Module) storage.Value {
	c := cx.newIntrinsicCapability()
	if e, ok := cx.loadModuleGraph(m); ok {
		cx.ResolveCapability(c, storage.Undefined)
	} else {
		cx.RejectCapability(c, e)
	}
	return storage.RawObjectValue(c.promise)
}

// linkModule implements Link and InnerModuleLinking. ok is false when linking fails, and the
// result is the error to throw then.
func (cx *ExecutionContext) linkModule(root *Module) (storage.Value, bool) {
	if !root.isCyclic() {
		return storage.Undefined, true
	}
	type frame struct {
		m *Module
		i int
	}
	var stack []*Module
	var frames []frame
	index := 0
	enter := func(m *Module) {
		if !m.isCyclic() || m.status != moduleUnlinked {
			return
		}
		m.status = moduleLinking
		m.dfsIndex = index
		m.dfsAncestorIndex = index
		index++
		stack = append(stack, m)
		frames = append(frames, frame{m: m})
	}
	enter(root)
	var pacer poll.Pacer
	for len(frames) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		top := &frames[len(frames)-1]
		m := top.m
		if top.i < len(m.node.Requested()) {
			i := top.i
			top.i++
			if m.node.Code().Requests[i].Phase == bytecode.PhaseSource {
				continue
			}
			dep := m.node.Requested()[i].Module()
			if dep.isCyclic() && dep.status == moduleUnlinked {
				enter(dep)
				continue
			}
			if dep.isCyclic() && dep.status == moduleLinking {
				m.dfsAncestorIndex = min(m.dfsAncestorIndex, dep.dfsAncestorIndex)
			}
			continue
		}
		frames = frames[:len(frames)-1]
		if e, ok := m.initializeEnvironment(); !ok {
			for _, s := range stack {
				pacer.Steps(cx, modulePollStep)
				s.status = moduleUnlinked
			}
			return e, false
		}
		if m.dfsAncestorIndex == m.dfsIndex {
			for {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				s := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				s.status = moduleLinked
				if s == m {
					break
				}
			}
		}
		// The caller continues with the minimum of the ancestor indices, as after the
		// recursive call of InnerModuleLinking.
		if n := len(frames); n > 0 {
			if p := frames[n-1].m; m.status == moduleLinking {
				p.dfsAncestorIndex = min(p.dfsAncestorIndex, m.dfsAncestorIndex)
			}
		}
	}
	return storage.Undefined, true
}

// initializeEnvironment implements InitializeEnvironment for the source text module m.
func (m *Module) initializeEnvironment() (storage.Value, bool) {
	cx := &m.ref.realm.context
	code := m.node.Code()
	var pacer poll.Pacer
	for _, e := range code.IndirectExports {
		cx.PollStep()
		pacer.Step(cx)
		if r := m.node.ResolveExport(cx, e.Name); r.Kind != modulegraph.Found {
			return cx.resolutionError(m, e.Name, r), false
		}
	}
	// The bindings of the module itself are those that importers already refer to.
	for i, b := range code.Bindings {
		cx.PollStep()
		pacer.Step(cx)
		switch b.Kind {
		case bytecode.ModuleVar:
			m.env[i].Set(storage.Undefined)
		case bytecode.ModuleLexical, bytecode.ModuleFunction:
			m.env[i].Set(tdz)
		}
	}
	for _, ie := range code.Imports {
		cx.PollStep()
		pacer.Step(cx)
		r := m.node.Requested()[ie.Request].ResolveExport(cx, ie.ImportName)
		if r.Kind != modulegraph.Found {
			return cx.resolutionError(m, ie.ImportName, r), false
		}
		switch r.Binding {
		case modulegraph.BindingNamespace:
			m.env[ie.Binding] = newCell(storage.RawObjectValue(r.Module.getNamespace()))
		case modulegraph.BindingDeferredNamespace:
			m.env[ie.Binding] = newCell(storage.RawObjectValue(r.Module.getDeferredNamespace()))
		case modulegraph.BindingSource:
			v, ok := cx.getModuleSource(r.Module)
			if !ok {
				return v, false
			}
			m.env[ie.Binding] = newCell(v)
		default:
			m.env[ie.Binding] = r.Module.env[r.Binding]
		}
	}
	for i, b := range code.Bindings {
		cx.PollStep()
		pacer.Step(cx)
		switch b.Kind {
		case bytecode.ModuleNamespace:
			m.env[i] = newCell(storage.RawObjectValue(m.node.Requested()[b.Request].Module().getNamespace()))
		case bytecode.ModuleDeferredNamespace:
			// A circular importer may already refer to this cell.
			m.env[i].Set(storage.RawObjectValue(m.node.Requested()[b.Request].Module().getDeferredNamespace()))
		case bytecode.ModuleSource:
			v, ok := cx.getModuleSource(m.node.Requested()[b.Request].Module())
			if !ok {
				return v, false
			}
			m.env[i] = newCell(v)
		}
	}

	upvals := make([]*storage.Upvalue, len(m.body.Upvals))
	for j, d := range m.body.Upvals {
		cx.PollAt(int64(j))
		upvals[j] = m.env[d.Index]
	}
	m.fn = storage.NewScriptFunction(cx.realm.FunctionShape(), m.body, upvals, nil)
	for _, f := range code.Funcs {
		cx.PollStep()
		pacer.Step(cx)
		m.env[f.Binding].Set(storage.RawObjectValue(cx.newClosure(m.body.Protos()[f.Proto], upvals)))
	}
	return storage.Undefined, true
}

// resolutionError returns the SyntaxError for the import or export name n of m, whose
// resolution r failed.
func (cx *ExecutionContext) resolutionError(m *Module, n string, r modulegraph.Resolution[*Module]) storage.Value {
	if r.Kind == modulegraph.Ambiguous {
		return m.ref.realm.context.NewError(ErrorKindSyntax, "the export '"+n+"' is ambiguous ("+m.ref.file+")")
	}
	return m.ref.realm.context.NewError(ErrorKindSyntax, "the export '"+n+"' cannot be resolved ("+m.ref.file+")")
}

// newClosure returns a closure of p whose enclosing function has the upvalues upvals. p must
// not refer to registers of the enclosing function.
func (cx *ExecutionContext) newClosure(p *storage.FuncProto, upvals []*storage.Upvalue) *storage.Object {
	s := cx.realm.FunctionShape()
	if p.IsGenerator() || p.IsAsync() {
		s = cx.FunctionShapeFor(cx.contextOf(p.Realm()).Intrinsic(p.ClosurePrototypeIntrinsic()))
	}
	var fnUpvals []*storage.Upvalue
	if n := len(p.Upvals); n > 0 {
		fnUpvals = make([]*storage.Upvalue, n)
		for j, d := range p.Upvals {
			cx.PollAt(int64(j))
			fnUpvals[j] = upvals[d.Index]
		}
	}
	return storage.NewModuleClosure(s, p, fnUpvals)
}

// moduleSCC holds the shared evaluation settlement state of a strongly connected component
// (cycle) of cyclic modules. Reentrant evaluations that discover a larger cycle merge components
// via union-find with path compression so every member resolves to the same canonical component.
type moduleSCC struct {
	parent *moduleSCC

	// root is the canonical cycle root module of this component.
	root *Module

	// evalError is the shared [[EvaluationError]] of the component when hasError is set.
	// Per-module TLA error checks (proposal-defer-import-eval PR #97) still inspect Module.hasError.
	evalError storage.Value
	hasError  bool

	// topLevelCapability is the primary [[TopLevelCapability]] of the component, created in
	// root's realm. extraCapabilities holds capabilities adopted from components merged into
	// this one during reentrant evaluation.
	topLevelCapability *PromiseCapability
	extraCapabilities  []*PromiseCapability
}

// find returns the canonical representative of c with path compression.
func (c *moduleSCC) find() *moduleSCC {
	if c == nil || c.parent == nil {
		return c
	}
	var pacer poll.Pacer
	poller := &c.root.ref.realm.context
	root := c
	for root.parent != nil {
		pacer.Steps(poller, modulePollStep)
		root = root.parent
	}
	for cur := c; cur != root; {
		pacer.Steps(poller, modulePollStep)
		next := cur.parent
		cur.parent = root
		cur = next
	}
	return root
}

// isEvaluated reports whether the component's canonical root has finished evaluating.
func (c *moduleSCC) isEvaluated() bool {
	c = c.find()
	return c != nil && c.root.status == moduleEvaluated
}

// promise returns the component's top-level evaluation promise, creating the capability in the
// canonical root module's own realm if needed.
func (c *moduleSCC) promise() storage.Value {
	c = c.find()
	if c.topLevelCapability == nil {
		c.topLevelCapability = c.root.ref.realm.context.newIntrinsicCapability()
	}
	return storage.RawObjectValue(c.topLevelCapability.promise)
}

// mergeInto merges c into target atomically, transferring c's capabilities and error state onto
// target and redirecting c's parent to target.
func (c *moduleSCC) mergeInto(target *moduleSCC) {
	c = c.find()
	target = target.find()
	if c == nil || target == nil || c == target {
		return
	}
	if c.topLevelCapability != nil {
		if target.topLevelCapability == nil {
			target.topLevelCapability = c.topLevelCapability
		} else if c.topLevelCapability != target.topLevelCapability {
			target.extraCapabilities = append(target.extraCapabilities, c.topLevelCapability)
		}
		c.topLevelCapability = nil
	}
	if len(c.extraCapabilities) > 0 {
		target.extraCapabilities = append(target.extraCapabilities, c.extraCapabilities...)
		c.extraCapabilities = nil
	}
	if c.hasError && !target.hasError {
		target.evalError = c.evalError
		target.hasError = true
	}
	c.parent = target
}

func (c *moduleSCC) setError(e storage.Value) {
	c = c.find()
	if c == nil || c.hasError {
		return
	}
	c.evalError = e
	c.hasError = true
}

func (c *moduleSCC) resolve(cx *ExecutionContext) {
	c = c.find()
	if c == nil {
		return
	}
	if cap := c.topLevelCapability; cap != nil {
		cx.contextOf(cap.resolvingRealm()).ResolveCapability(cap, storage.Undefined)
	}
	if len(c.extraCapabilities) > 0 {
		extras := c.extraCapabilities
		c.extraCapabilities = nil
		for i, cap := range extras {
			cx.PollAt(int64(i))
			cx.contextOf(cap.resolvingRealm()).ResolveCapability(cap, storage.Undefined)
		}
	}
}

func (c *moduleSCC) reject(cx *ExecutionContext, e storage.Value) {
	c = c.find()
	if c == nil {
		return
	}
	if cap := c.topLevelCapability; cap != nil {
		cx.contextOf(cap.resolvingRealm()).RejectCapability(cap, e)
	}
	if len(c.extraCapabilities) > 0 {
		extras := c.extraCapabilities
		c.extraCapabilities = nil
		for i, cap := range extras {
			cx.PollAt(int64(i))
			cx.contextOf(cap.resolvingRealm()).RejectCapability(cap, e)
		}
	}
}

// ensureSCC returns m's canonical moduleSCC, creating a singleton component rooted at m if none
// exists yet.
func (m *Module) ensureSCC() *moduleSCC {
	if m.scc == nil {
		m.scc = &moduleSCC{
			root:      m,
			evalError: m.evalError,
			hasError:  m.hasError,
		}
		return m.scc
	}
	c := m.scc.find()
	m.scc = c
	return c
}

// cycleRoot returns the canonical root module of m's SCC, or nil if m has no SCC yet.
func (m *Module) cycleRoot() *Module {
	if c := m.scc.find(); c != nil {
		m.scc = c
		return c.root
	}
	return nil
}

// attachSCC joins m (and any existing component m belonged to) into target.
func (m *Module) attachSCC(target *moduleSCC) {
	target = target.find()
	if m.scc != nil {
		m.scc.mergeInto(target)
	}
	m.scc = target
}

// evaluateModule implements Evaluate: it returns the promise of the evaluation of m.
func (cx *ExecutionContext) evaluateModule(m *Module) storage.Value {
	if !m.isCyclic() {
		c := cx.newIntrinsicCapability()
		cx.ResolveCapability(c, storage.Undefined)
		return storage.RawObjectValue(c.promise)
	}
	if m.status == moduleEvaluatingAsync || m.status == moduleEvaluated {
		if root := m.cycleRoot(); root != nil {
			m = root
		}
	} else if m.status == moduleEvaluating {
		// Keep the root whose promise escapes even if a throw prevents the SCC pop.
		root, _ := cx.moduleEvaluations.activeCycleRoot(cx, m, nil)
		target := root.ensureSCC()
		m.attachSCC(target)
		m = root
	}
	if c := m.scc.find(); (c != nil && c.topLevelCapability != nil) || m.status == moduleEvaluating {
		return m.evaluationPromise()
	}
	var stack []*Module
	outermost := cx.moduleEvaluations.dfsIndex == 0
	if outermost {
		// Publish the module's promise before any reentry.
		m.evaluationPromise()
	}
	defer func() {
		if outermost {
			cx.moduleEvaluations.dfsIndex = 0
			cx.moduleEvaluations.nestedRoots = nil
			cx.moduleEvaluations.joinedAsync = nil
			cx.moduleEvaluations.asyncDeps = nil
		}
		for _, s := range stack {
			s.evalStack = nil
			s.evalList = nil
		}
	}()
	e, ok := cx.innerModuleEvaluation(m, &stack)
	// A reentrant entry can turn out to belong to an enclosing evaluation.
	// Wait until its owner is known before creating a nested promise.
	ownerSCC := m.ensureSCC()
	owner := ownerSCC.root
	promise := ownerSCC.promise()
	if !ok {
		var pacer poll.Pacer
		for _, s := range stack {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			s.status = moduleEvaluated
			s.evalError = e
			s.hasError = true
			s.evalEnv = jobEnvelope{}
			s.evalStack = nil
			s.evalList = nil
			if sc := s.scc.find(); sc != nil && sc != ownerSCC {
				sc.setError(e)
				sc.reject(cx, e)
			}
		}
		if owner == m || owner.status != moduleEvaluating {
			ownerSCC.setError(e)
			ownerSCC.reject(cx, e)
		}
		for _, s := range stack {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			parents := s.asyncParents
			s.asyncParents = nil
			for _, parent := range parents {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				cx.asyncModuleExecutionRejected(parent, e)
			}
		}
	} else if owner == m && m.asyncOrder <= 0 {
		ownerSCC.resolve(cx)
	}
	return promise
}

func (m *Module) evaluationPromise() storage.Value {
	return m.ensureSCC().promise()
}

// activeCycleRoot finds the earliest active member of m's component, including
// requests not yet visited. The second result is the first member on the
// importer's stack, or nil if the importer is outside the component.
func (e *moduleEvaluations) activeCycleRoot(cx *ExecutionContext, m, importer *Module) (*Module, *Module) {
	// A host callback can start another evaluation without an import edge.
	// Follow the requests from m, then trace the reverse edges to find
	// which of the reachable modules also have a path back to m.
	parents := map[*Module][]*Module{m: nil}
	work := []*Module{m}
	rootIndex := (*m.evalStack)[0].dfsIndex
	cache := &asyncDepsCache{
		rootIndex: rootIndex,
		entries:   map[*Module][]*Module{},
	}
	var pacer poll.Pacer
	for len(work) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		s := work[len(work)-1]
		work = work[:len(work)-1]
		list := s.evalList
		if s.status == moduleLinked {
			list = s.evaluationList(cx, e.nestedRoots, rootIndex, cache)
		}
		for _, d := range list {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			if !d.isCyclic() || d.status == moduleEvaluatingAsync || d.status == moduleEvaluated {
				continue
			}
			if _, seen := parents[d]; !seen {
				work = append(work, d)
			}
			parents[d] = append(parents[d], s)
		}
	}

	// The import edge already gives importer a path to m.
	_, backEdge := parents[importer]
	root := m
	var localRoot *Module
	work = append(work, m)
	for len(work) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		s := work[len(work)-1]
		work = work[:len(work)-1]
		if s.status == moduleEvaluating {
			if s.dfsIndex < root.dfsIndex {
				root = s
			}
			if backEdge && s.evalStack == importer.evalStack {
				if localRoot == nil || s.dfsIndex < localRoot.dfsIndex {
					localRoot = s
				}
			}
		}
		work = append(work, parents[s]...)
		delete(parents, s)
	}
	return root, localRoot
}

// joinActiveCycle moves a completed component of a reentrant evaluation
// next to its outer root, below any unrelated frames still running there.
func (e *moduleEvaluations) joinActiveCycle(cx *ExecutionContext, m, root *Module) {
	stack := m.evalStack
	start := slices.Index(*stack, m)
	members := (*stack)[start:]
	*stack = (*stack)[:start]
	outer := root.evalStack
	at := slices.Index(*outer, root) + 1
	*outer = slices.Insert(*outer, at, members...)
	if m.asyncOrder > 0 && e.joinedAsync == nil {
		e.joinedAsync = make(map[*Module]*Module)
	}
	target := root.ensureSCC()
	var pacer poll.Pacer
	for _, s := range members {
		pacer.Steps(cx, modulePollStep)
		// A back edge to m can precede the assignment of its async order.
		// Every subsequent importer enters the component through m.
		if m.asyncOrder > 0 {
			e.joinedAsync[s] = m
		}
		s.evalStack = outer
		s.dfsAncestorIndex = root.dfsIndex
		s.attachSCC(target)
	}
}

type moduleEvaluationFrame struct {
	m         *Module
	i         int // index of the next dependency in m.evalList
	asyncDeps map[*Module]bool
}

func (f *moduleEvaluationFrame) waitForModule(dep *Module) {
	// Distinct imports can resolve to the same cycle root or joined component.
	if len(f.m.evalList) > 1 {
		if f.asyncDeps[dep] {
			return
		}
		if f.asyncDeps == nil {
			f.asyncDeps = make(map[*Module]bool)
		}
		f.asyncDeps[dep] = true
	}
	f.m.pendingAsyncDeps++
	dep.asyncParents = append(dep.asyncParents, f.m)
}

// innerModuleEvaluation implements InnerModuleEvaluation for the module root.
// ok is false when the evaluation throws, and the result is the exception then.
func (cx *ExecutionContext) innerModuleEvaluation(root *Module, stack *[]*Module) (storage.Value, bool) {
	var frames []moduleEvaluationFrame
	// enter starts the evaluation of the module m. It returns m's [[EvaluationError]] and false
	// when m was evaluated with an error, and reports in its last result whether it pushed a
	// frame for m.
	enter := func(m *Module) (storage.Value, bool, bool) {
		if !m.isCyclic() {
			return storage.Undefined, true, false
		}
		switch m.status {
		case moduleEvaluatingAsync, moduleEvaluated:
			// A synchronous reentrant evaluation shares the outer cycle's error.
			if m.asyncOrder == asyncOrderUnset {
				if c := m.scc.find(); c != nil && c.hasError {
					return c.evalError, false, false
				}
			}
			if m.hasError {
				return m.evalError, false, false
			}
			return storage.Undefined, true, false
		case moduleEvaluating:
			return storage.Undefined, true, false
		}
		m.status = moduleEvaluating
		m.dfsIndex = cx.moduleEvaluations.dfsIndex
		m.dfsAncestorIndex = m.dfsIndex
		cx.moduleEvaluations.dfsIndex++
		if root.dfsIndex != 0 {
			if cx.moduleEvaluations.nestedRoots == nil {
				cx.moduleEvaluations.nestedRoots = make(map[*Module]int)
			}
			cx.moduleEvaluations.nestedRoots[m] = root.dfsIndex
		}
		m.pendingAsyncDeps = 0
		m.evalEnv = cx.contextJobEnvelope(&m.ref.realm.context)
		m.evalStack = stack
		*stack = append(*stack, m)
		if cx.moduleEvaluations.asyncDeps == nil || cx.moduleEvaluations.asyncDeps.rootIndex != root.dfsIndex {
			cx.moduleEvaluations.asyncDeps = &asyncDepsCache{
				rootIndex: root.dfsIndex,
				entries:   map[*Module][]*Module{},
			}
		}
		m.evalList = m.evaluationList(cx, cx.moduleEvaluations.nestedRoots, root.dfsIndex, cx.moduleEvaluations.asyncDeps)
		frames = append(frames, moduleEvaluationFrame{
			m: m,
		})
		return storage.Undefined, true, true
	}
	// after continues the importer after the evaluation of its requested module dep.
	after := func(f *moduleEvaluationFrame, dep *Module) (storage.Value, bool) {
		if !dep.isCyclic() {
			return storage.Undefined, true
		}
		m := f.m
		if dep.status == moduleEvaluating {
			if dep.evalStack == stack {
				m.dfsAncestorIndex = min(m.dfsAncestorIndex, dep.dfsAncestorIndex)
			} else {
				root, localRoot := cx.moduleEvaluations.activeCycleRoot(cx, dep, m)
				if localRoot == nil {
					// The outer cycle may still discover an async dependency.
					f.waitForModule(root)
					return storage.Undefined, true
				}
				// Keep the local members together until the first one returns.
				m.dfsAncestorIndex = min(m.dfsAncestorIndex, localRoot.dfsIndex)
				target := root.ensureSCC()
				m.attachSCC(target)
				localRoot.attachSCC(target)
			}
			if joined := cx.moduleEvaluations.joinedAsync[dep]; joined != nil {
				dep = joined
			}
		} else {
			if c := dep.scc.find(); c != nil {
				if c.hasError {
					return c.evalError, false
				}
				dep = c.root
			} else if dep.hasError {
				return dep.evalError, false
			}
		}
		if dep.asyncOrder > 0 {
			f.waitForModule(dep)
		}
		return storage.Undefined, true
	}
	if e, ok, _ := enter(root); !ok {
		return e, false
	}
	var pacer poll.Pacer
	for len(frames) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		top := &frames[len(frames)-1]
		m := top.m
		if top.i < len(m.evalList) {
			dep := m.evalList[top.i]
			top.i++
			e, ok, pushed := enter(dep)
			if !ok {
				return e, false
			}
			if pushed {
				continue
			}
			if e, ok := after(top, dep); !ok {
				return e, false
			}
			continue
		}
		frames = frames[:len(frames)-1]
		// Clear the memoized async-dependency cache before any module executes or changes status.
		cx.moduleEvaluations.asyncDeps = nil
		if m.pendingAsyncDeps > 0 || m.node.Code().HasTLA {
			m.asyncOrder = cx.moduleEvaluations.nextAsyncOrder()
			if m.pendingAsyncDeps == 0 {
				cx.executeAsyncModule(m)
			}
		} else if e, ok := cx.Completion(func() {
			cx.Call(m.fn, storage.Undefined)
		}); !ok {
			return e, false
		}
		if m.dfsAncestorIndex == m.dfsIndex {
			if outerRoot := m.cycleRoot(); outerRoot != nil && outerRoot.evalStack != stack {
				cx.moduleEvaluations.joinActiveCycle(cx, m, outerRoot)
			} else {
				target := m.ensureSCC()
				for {
					cx.PollStep()
					pacer.Steps(cx, modulePollStep)
					s := (*stack)[len(*stack)-1]
					*stack = (*stack)[:len(*stack)-1]
					s.evalStack = nil
					s.evalList = nil
					s.attachSCC(target)
					if s.asyncOrder <= 0 && len(s.asyncParents) > 0 {
						// A synchronous root can have importers on a reentrant stack.
						cx.asyncModuleExecutionFulfilled(s)
					} else if s.asyncOrder <= 0 {
						s.status = moduleEvaluated
						s.evalEnv = jobEnvelope{}
					} else {
						s.status = moduleEvaluatingAsync
					}
					if s == m {
						if m.asyncOrder <= 0 && m != root {
							target.resolve(cx)
						}
						break
					}
				}
			}
		}
		if n := len(frames); n > 0 {
			if e, ok := after(&frames[n-1], m); !ok {
				return e, false
			}
		}
	}
	return storage.Undefined, true
}

// minListedSet is the length from which evaluationList checks for duplicates in a set.
const minListedSet = 16

// evaluationList returns the modules that the evaluation of m evaluates first: those that it
// requests, except that a source-phase import contributes none and a deferred import
// contributes only the asynchronous transitive dependencies of the deferred module.
func (m *Module) evaluationList(cx *ExecutionContext, nestedRoots map[*Module]int, rootIndex int, cache *asyncDepsCache) []*Module {
	var list []*Module
	// listed holds the modules of list once it is long.
	var listed map[*Module]bool
	add := func(dep *Module) {
		if listed == nil && len(list) < minListedSet {
			if !slices.Contains(list, dep) {
				list = append(list, dep)
			}
			return
		}
		if listed == nil {
			listed = make(map[*Module]bool, 2*len(list))
			for _, m := range list {
				listed[m] = true
			}
		}
		if !listed[dep] {
			listed[dep] = true
			list = append(list, dep)
		}
	}
	var pacer poll.Pacer
	for i, r := range m.node.Code().Requests {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		dep := m.node.Requested()[i].Module()
		switch r.Phase {
		case bytecode.PhaseDefer:
			for _, d := range dep.asyncTransitiveDependencies(cx, nestedRoots, rootIndex, cache) {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				add(d)
			}
		case bytecode.PhaseSource:
		default:
			add(dep)
		}
	}
	return list
}

// isSCCEvaluated implements IsModuleSCCEvaluated.
func (m *Module) isSCCEvaluated() bool {
	if c := m.scc.find(); c != nil {
		return c.isEvaluated()
	}
	return m.status == moduleEvaluated
}

// isAsyncActive reports whether an unevaluated cyclic module m should be collected directly
// as an asynchronous dependency during GatherAsynchronousTransitiveDependencies.
func (m *Module) isAsyncActive(nestedRoots map[*Module]int, rootIndex int) bool {
	if m.node.Code().HasTLA {
		return true
	}
	// A nested traversal may itself be waiting for this traversal. Follow
	// its synchronous modules as linked so reentry cannot create a new
	// eager edge back to the importer. Still collect any transitive TLA.
	if nestedRoots[m] > rootIndex {
		return false
	}
	return m.status == moduleEvaluatingAsync || m.status == moduleEvaluated || m.asyncOrder > 0
}

// asyncTransitiveDependencies implements GatherAsynchronousTransitiveDependencies as amended by
// https://github.com/tc39/proposal-defer-import-eval/pull/97.
func (m *Module) asyncTransitiveDependencies(cx *ExecutionContext, nestedRoots map[*Module]int, rootIndex int, cache *asyncDepsCache) []*Module {
	if !m.isCyclic() {
		return nil
	}
	if m.isSCCEvaluated() {
		// Per proposal-defer-import-eval PR #97, check the module's own [[HasTLA]] and
		// [[EvaluationError]] rather than the SCC's shared error.
		if m.node.Code().HasTLA && m.hasError {
			return []*Module{m}
		}
		return nil
	}
	if m.isAsyncActive(nestedRoots, rootIndex) {
		return []*Module{m}
	}
	if cache != nil && cache.rootIndex == rootIndex {
		if m.status == moduleLinked {
			if cached, ok := cache.entries[m]; ok {
				return cached
			}
		}
	} else {
		cache = nil
	}

	const (
		stateVisiting uint8 = 1
		stateDone     uint8 = 2
	)
	type frame struct {
		m       *Module
		i       int
		noCache bool
		res     []*Module
		resSet  map[*Module]bool
	}
	appendUnique := func(f *frame, dep *Module) {
		if f.resSet == nil && len(f.res) < minListedSet {
			if !slices.Contains(f.res, dep) {
				f.res = append(f.res, dep)
			}
			return
		}
		if f.resSet == nil {
			f.resSet = make(map[*Module]bool, 2*len(f.res))
			for _, d := range f.res {
				f.resSet[d] = true
			}
		}
		if !f.resSet[dep] {
			f.resSet[dep] = true
			f.res = append(f.res, dep)
		}
	}
	var pacer poll.Pacer
	mergeRes := func(dst *frame, src []*Module) {
		if len(src) == 0 {
			return
		}
		if len(dst.res) == 0 {
			// Cap to len so any later append copies instead of mutating a cached slice.
			dst.res = src[:len(src):len(src)]
			return
		}
		for _, d := range src {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			appendUnique(dst, d)
		}
	}

	state := map[*Module]uint8{m: stateVisiting}
	frames := []frame{{
		m:       m,
		noCache: m.status != moduleLinked,
	}}
	for len(frames) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		top := &frames[len(frames)-1]
		if top.i < len(top.m.node.Requested()) {
			i := top.i
			top.i++
			if top.m.node.Code().Requests[i].Phase == bytecode.PhaseSource {
				continue
			}
			dep := top.m.node.Requested()[i].Module()
			if !dep.isCyclic() {
				continue
			}
			if dep.isSCCEvaluated() {
				if dep.node.Code().HasTLA && dep.hasError {
					appendUnique(top, dep)
				}
				continue
			}
			if dep.isAsyncActive(nestedRoots, rootIndex) {
				appendUnique(top, dep)
				continue
			}
			if dep.status == moduleLinked && cache != nil {
				if cached, ok := cache.entries[dep]; ok {
					mergeRes(top, cached)
					continue
				}
			}
			if st := state[dep]; st != 0 {
				// dep is either on the current stack (a cycle) or already finished with
				// noCache set (not in cache). Either way, top's result cannot be cached.
				top.noCache = true
				continue
			}
			state[dep] = stateVisiting
			frames = append(frames, frame{
				m:       dep,
				noCache: dep.status != moduleLinked,
			})
			continue
		}
		finished := *top
		frames = frames[:len(frames)-1]
		state[finished.m] = stateDone
		if !finished.noCache && cache != nil {
			cache.entries[finished.m] = finished.res
		}
		if len(frames) == 0 {
			return finished.res
		}
		parent := &frames[len(frames)-1]
		if finished.noCache {
			parent.noCache = true
		}
		mergeRes(parent, finished.res)
	}
	return nil
}

// readyForSyncExecution implements ReadyForSyncExecution as amended by
// https://github.com/tc39/proposal-defer-import-eval/pull/97.
func (m *Module) readyForSyncExecution(cx *ExecutionContext) bool {
	seen := map[*Module]bool{}
	work := []*modulegraph.Node[*Module]{&m.node}
	var pacer poll.Pacer
	for len(work) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		mod := work[len(work)-1].Module()
		work = work[:len(work)-1]
		if seen[mod] || !mod.isCyclic() {
			continue
		}
		seen[mod] = true
		if mod.isSCCEvaluated() {
			continue
		}
		if mod.status != moduleLinked || mod.node.Code().HasTLA {
			return false
		}
		for i, dep := range mod.node.Requested() {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			if mod.node.Code().Requests[i].Phase != bytecode.PhaseSource {
				work = append(work, dep)
			}
		}
	}
	return true
}

// evaluateModuleSync implements EvaluateModuleSync.
func (cx *ExecutionContext) evaluateModuleSync(m *Module) {
	if m.isCyclic() && !m.isSCCEvaluated() && !m.readyForSyncExecution(cx) {
		cx.ThrowTypeError("the deferred module cannot be evaluated synchronously")
	}
	p := cx.evaluateModule(m).RawObject()
	if d := promiseOf(p); d.state == PromiseRejected {
		if !d.isHandled {
			cx.hostPromiseRejectionTracker(p, true)
			d.isHandled = true
		}
		cx.Throw(d.result)
	}
}

// executeAsyncModule implements ExecuteAsyncModule.
func (cx *ExecutionContext) executeAsyncModule(m *Module) {
	if cx.Interrupted() {
		cx.Poll()
	}
	mcx := &m.ref.realm.context
	p := mcx.callAsync(m.fn, storage.Undefined, nil)
	mcx.addReaction(p.RawObject(), &pendingReaction{
		action: reactionAction{
			kind:   reactionModule,
			module: m,
		},
		env: cx.contextJobEnvelope(mcx),
	})
}

// asyncModuleExecutionFulfilled implements AsyncModuleExecutionFulfilled.
func (cx *ExecutionContext) asyncModuleExecutionFulfilled(m *Module) {
	if m.status == moduleEvaluated {
		return
	}
	m.asyncOrder = asyncOrderDone
	m.status = moduleEvaluated
	m.evalEnv = jobEnvelope{}
	if c := m.scc.find(); c != nil && c.root == m {
		c.resolve(cx)
	}

	// GatherAvailableAncestors, looping if a synchronous ancestor's execution
	// reentrantly adds new asyncParents while its body runs.
	wakeRoots := []*Module{m}
	var pacer poll.Pacer
	for len(wakeRoots) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		var execList []*Module
		inList := map[*Module]bool{}
		walkedParents := map[*Module]int{}
		work := wakeRoots
		wakeRoots = nil
		for len(work) > 0 {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			mod := work[len(work)-1]
			work = work[:len(work)-1]
			parents := mod.asyncParents
			walkedParents[mod] = len(parents)
			if mod.status == moduleEvaluated || mod.asyncOrder == asyncOrderDone {
				mod.asyncParents = nil
			}
			for _, p := range parents {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				if inList[p] || p.hasError || p.asyncOrder == asyncOrderDone {
					continue
				}
				if c := p.scc.find(); c != nil && c.hasError {
					p.pendingAsyncDeps--
					if p.pendingAsyncDeps == 0 {
						p.asyncOrder = asyncOrderDone
						p.evalEnv = jobEnvelope{}
						if p.evalStack == nil {
							p.status = moduleEvaluated
						}
						work = append(work, p)
					}
					continue
				}
				// A reentrant importer can receive its order before its dependency.
				// Keep the execution list in dependency order, including transitive parents.
				if p.asyncOrder < mod.asyncOrder {
					p.asyncOrder = cx.moduleEvaluations.nextAsyncOrder()
				}
				p.pendingAsyncDeps--
				if p.pendingAsyncDeps == 0 {
					execList = append(execList, p)
					inList[p] = true
					if !p.node.Code().HasTLA {
						work = append(work, p)
					}
				}
			}
		}
		slices.SortFunc(execList, func(a, b *Module) int {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			return a.asyncOrder - b.asyncOrder
		})
		for _, p := range execList {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			switch {
			case p.status == moduleEvaluated:
				// An error of an earlier module in the list rejected it.
			case p.node.Code().HasTLA:
				env := p.evalEnv
				env.enter(func(pcx *ExecutionContext) {
					pcx.executeAsyncModule(p)
				})
			default:
				var e storage.Value
				var ok bool
				env := p.evalEnv
				env.enter(func(pcx *ExecutionContext) {
					e, ok = pcx.Completion(func() {
						pcx.Call(p.fn, storage.Undefined)
					})
				})
				if !ok {
					cx.asyncModuleExecutionRejected(p, e)
					continue
				}
				p.asyncOrder = asyncOrderDone
				p.evalEnv = jobEnvelope{}
				if p.evalStack == nil {
					p.status = moduleEvaluated
					if c := p.scc.find(); c != nil && c.root == p {
						c.resolve(cx)
					}
				}
				walked := walkedParents[p]
				if len(p.asyncParents) > walked {
					p.asyncParents = p.asyncParents[walked:]
					wakeRoots = append(wakeRoots, p)
				} else {
					p.asyncParents = nil
				}
			}
		}
	}
}

// asyncModuleExecutionRejected implements AsyncModuleExecutionRejected.
func (cx *ExecutionContext) asyncModuleExecutionRejected(m *Module, e storage.Value) {
	type frame struct {
		m *Module
		i int
	}
	var frames []frame
	reject := func(m *Module) {
		if m.status == moduleEvaluated {
			return
		}
		m.evalError = e
		m.hasError = true
		m.status = moduleEvaluated
		m.asyncOrder = asyncOrderDone
		m.evalEnv = jobEnvelope{}
		// The promise of a module is rejected before those of the modules that wait for it.
		if c := m.scc.find(); c != nil && c.root == m {
			c.setError(e)
			c.reject(cx, e)
		}
		frames = append(frames, frame{m: m})
	}
	reject(m)
	var pacer poll.Pacer
	for len(frames) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		top := &frames[len(frames)-1]
		if top.i < len(top.m.asyncParents) {
			p := top.m.asyncParents[top.i]
			top.i++
			reject(p)
			continue
		}
		top.m.asyncParents = nil
		frames = frames[:len(frames)-1]
	}
}

// importCall implements EvaluateImportCall for the phase after the evaluation of the specifier
// and the options.
func (cx *ExecutionContext) importCall(specifier, options storage.Value, phase bytecode.Phase) storage.Value {
	ref := cx.activeScriptOrModule()
	c := cx.newIntrinsicCapability()
	var req ModuleRequest
	ok := cx.IfAbruptRejectPromise(c, func() {
		req.Specifier = cx.ToString(specifier)
		if options.IsUndefined() {
			return
		}
		if !options.IsObject() {
			cx.ThrowTypeError("the options of import() must be an object")
		}
		attrs := cx.Get(options.RawObject(), storage.NamedKey(cx.Intern("with")))
		if attrs.IsUndefined() {
			return
		}
		if !attrs.IsObject() {
			cx.ThrowTypeError("the attributes of import() must be an object")
		}
		req.Attributes = cx.dynamicImportAttributes(attrs.RawObject())
	})
	if !ok {
		return storage.RawObjectValue(c.promise)
	}
	if cx.hasDetachedGlobal(cx.realm) {
		cx.RejectCapability(c, cx.NewError(ErrorKindError, "Cannot import module from an inactive context"))
		return storage.RawObjectValue(c.promise)
	}
	m, e, ok := cx.loadImportedModule(ref, req)
	if !ok {
		cx.RejectCapability(c, e)
		return storage.RawObjectValue(c.promise)
	}
	cx.continueDynamicImport(c, m, phase, false)
	return storage.RawObjectValue(c.promise)
}

// dynamicImportAttributes reads and validates the attributes of an import() call.
func (cx *ExecutionContext) dynamicImportAttributes(o *storage.Object) []bytecode.ImportAttribute {
	type entry struct {
		key   wtf8.String
		value storage.Value
	}
	var entries []entry
	for i, k := range cx.OwnKeys(o) {
		cx.pollAt(i)
		if k.IsSymbol() {
			continue
		}
		d, ok := cx.GetOwnProperty(o, k)
		if !ok || !d.Enumerable() {
			continue
		}
		entries = append(entries, entry{
			key:   cx.KeyString(k),
			value: cx.Get(o, k),
		})
	}
	// All attribute getters run before their values are checked.
	var attrs []bytecode.ImportAttribute
	for i, e := range entries {
		cx.pollAt(i)
		if !e.value.IsString() {
			cx.ThrowTypeError("the value of the import attribute '" + wtf8.DisplayUTF8(e.key) + "' must be a string")
		}
		attrs = append(attrs, bytecode.ImportAttribute{
			Key:   e.key,
			Value: e.value.String(),
		})
	}
	if !allImportAttributesSupported(attrs) {
		cx.ThrowTypeError("unsupported import attribute")
	}
	slices.SortFunc(attrs, func(a, b bytecode.ImportAttribute) int {
		return wtf8.Compare(cx, a.Key, b.Key)
	})
	return attrs
}

// continueDynamicImport implements ContinueDynamicImport for a module of the phase that loaded.
func (cx *ExecutionContext) continueDynamicImport(c *PromiseCapability, m *Module, phase bytecode.Phase, forShadowRealm bool) {
	if phase == bytecode.PhaseSource {
		if v, ok := cx.getModuleSource(m); ok {
			cx.ResolveCapability(c, v)
		} else {
			cx.RejectCapability(c, v)
		}
		return
	}
	load := cx.loadRequestedModules(m)
	cx.addNativeReaction(load.RawObject(), func(cx *ExecutionContext, v storage.Value, rejected bool) {
		if rejected {
			cx.RejectCapability(c, v)
			return
		}
		if e, ok := cx.linkModule(m); !ok {
			cx.RejectCapability(c, e)
			return
		}
		var p storage.Value
		if phase == bytecode.PhaseDefer {
			deps := m.asyncTransitiveDependencies(cx, nil, 0, nil)
			if len(deps) == 0 {
				var ns *storage.Object
				if !cx.protect(func() {
					ns = m.getDeferredNamespace()
				}) {
					cx.RejectCapability(c, cx.takeThrown())
					return
				}
				cx.ResolveCapability(c, storage.RawObjectValue(ns))
				return
			}
			p = cx.evaluateAll(deps)
		} else {
			p = cx.evaluateModule(m)
		}
		cx.addNativeReaction(p.RawObject(), func(cx *ExecutionContext, v storage.Value, rejected bool) {
			if rejected {
				cx.RejectCapability(c, v)
				return
			}
			var ns *storage.Object
			if !cx.protect(func() {
				if phase == bytecode.PhaseDefer {
					ns = m.getDeferredNamespace()
				} else {
					ns = m.getNamespace()
				}
			}) {
				cx.RejectCapability(c, cx.takeThrown())
				return
			}
			if forShadowRealm {
				// ExportGetter must receive the namespace even when it exports a callable then.
				cx.fulfillPromise(c.promise, storage.RawObjectValue(ns))
				return
			}
			cx.ResolveCapability(c, storage.RawObjectValue(ns))
		})
	})
}

// evaluateAll evaluates the modules and returns a promise that is fulfilled when all of them
// are, as PerformPromiseAll does for their promises.
func (cx *ExecutionContext) evaluateAll(modules []*Module) storage.Value {
	c := cx.newIntrinsicCapability()
	if len(modules) == 0 {
		cx.ResolveCapability(c, storage.Undefined)
		return storage.RawObjectValue(c.promise)
	}
	// Evaluation can enqueue jobs that must precede even the first reaction.
	promises := make([]*storage.Object, len(modules))
	for i, m := range modules {
		promises[i] = cx.evaluateModule(m).RawObject()
	}
	remaining := len(promises)
	for i, p := range promises {
		cx.PollAt(int64(i))
		cx.addNativeReaction(p, func(cx *ExecutionContext, v storage.Value, rejected bool) {
			if rejected {
				cx.RejectCapability(c, v)
				return
			}
			if remaining--; remaining == 0 {
				cx.ResolveCapability(c, storage.Undefined)
			}
		})
	}
	return storage.RawObjectValue(c.promise)
}

// importMeta returns the object import.meta of the running module.
func (cx *ExecutionContext) importMeta() storage.Value {
	m := scriptOrModuleOf(cx.frames[len(cx.frames)-1].fp).module
	if m.meta == nil {
		// Reentrant reads during the host callback see the same object.
		mcx := &m.ref.realm.context
		m.meta = mcx.NewObject(nil)
		if f := cx.modules.meta; f != nil {
			keys, values := f(cx, m)
			cx.ResumeInterruption()
			for i, key := range keys {
				cx.PollAt(int64(i))
				mcx.CreateDataProperty(m.meta, key, values[i])
			}
		}
	}
	return storage.RawObjectValue(m.meta)
}

// importOp performs the instruction i, an [bytecode.OpImport] or an [bytecode.OpImportMeta], on
// the registers regs.
func (cx *ExecutionContext) importOp(regs []storage.Value, i *bytecode.Instr) storage.Value {
	if i.Op == bytecode.OpImportMeta {
		return cx.importMeta()
	}
	return cx.importCall(regs[i.B], regs[i.C], bytecode.Phase(regs[i.C+1].Number()))
}
