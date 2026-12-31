// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"encoding/binary"
	"errors"
	"hash/maphash"
	"slices"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/modulegraph"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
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

	// loaded is the [[LoadedModules]], indexed by a polled 64-bit hash of the ModuleRequest.
	//ekuma:retention-policy spec [[LoadedModules]] table; lifetime matches owning script or module
	loaded map[uint64][]loadedModuleEntry
}

type loadedModuleEntry struct {
	req    ModuleRequest
	module *Module
}

func (s *scriptOrModule) realmPart() *heap.RealmPart {
	if s == nil || s.realm == nil {
		return nil
	}
	return &s.realm.realmPart
}

// ModuleRequest is a ModuleRequest Record. [ModuleRequest.Attributes] are sorted by key.
type ModuleRequest struct {
	Specifier  wtf8.String
	Attributes []bytecode.ImportAttribute
}

var moduleRequestSeed = maphash.MakeSeed()

func writeModuleRequestHashString(p poll.Poller, h *maphash.Hash, s wtf8.String) {
	var lenBuf [8]byte
	binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(s)))
	h.Write(lenBuf[:])
	for chunk := range wtf8.Chunks(p, s, poll.Interval) {
		h.WriteString(string(chunk))
	}
}

// hashModuleRequest hashes r with periodic polling over long specifiers and attribute strings.
func hashModuleRequest(p poll.Poller, r ModuleRequest) uint64 {
	var h maphash.Hash
	h.SetSeed(moduleRequestSeed)
	writeModuleRequestHashString(p, &h, r.Specifier)
	var countBuf [8]byte
	binary.LittleEndian.PutUint64(countBuf[:], uint64(len(r.Attributes)))
	h.Write(countBuf[:])
	var pacer poll.Pacer
	for _, a := range r.Attributes {
		pacer.Step(p)
		writeModuleRequestHashString(p, &h, a.Key)
		writeModuleRequestHashString(p, &h, a.Value)
	}
	pacer.Flush(p)
	return h.Sum64()
}

func equalModuleRequest(p poll.Poller, a, b ModuleRequest) bool {
	if len(a.Attributes) != len(b.Attributes) || !wtf8.Equal(p, a.Specifier, b.Specifier) {
		return false
	}
	var pacer poll.Pacer
	for i := range a.Attributes {
		pacer.Step(p)
		if !wtf8.Equal(p, a.Attributes[i].Key, b.Attributes[i].Key) ||
			!wtf8.Equal(p, a.Attributes[i].Value, b.Attributes[i].Value) {
			pacer.Flush(p)
			return false
		}
	}
	pacer.Flush(p)
	return true
}

func findLoadedModule(p poll.Poller, entries []loadedModuleEntry, req ModuleRequest) *Module {
	var pacer poll.Pacer
	for i := range entries {
		pacer.Step(p)
		if equalModuleRequest(p, entries[i].req, req) {
			pacer.Flush(p)
			return entries[i].module
		}
	}
	pacer.Flush(p)
	return nil
}

func cloneModuleRequest(p poll.Poller, r ModuleRequest) ModuleRequest {
	out := ModuleRequest{
		Specifier: wtf8.Clone(p, r.Specifier),
	}
	if len(r.Attributes) > 0 {
		out.Attributes = poll.MakeSlice[bytecode.ImportAttribute](p, len(r.Attributes))
		var pacer poll.Pacer
		for i, a := range r.Attributes {
			pacer.Step(p)
			out.Attributes[i] = bytecode.ImportAttribute{
				Key:   wtf8.Clone(p, a.Key),
				Value: wtf8.Clone(p, a.Value),
			}
		}
		pacer.Flush(p)
	}
	return out
}

// hostLoadImportedModuleFunc implements HostLoadImportedModule synchronously: it returns the
// module that the request req of the referrer resolves to. cx is the executing context.
// referrerContext is the context of the importing script, module, or realm. referrer is the
// importing module, or nil for a script or realm. file is the name of the script or module,
// or empty. The engine calls the loader at most once per successfully resolved request
// for a given referrer.
//
// The error is an [*heap.Error] for a thrown value, a [*SyntaxError], or any other error, which is
// thrown as an Error with its message.
type hostLoadImportedModuleFunc func(cx *ExecutionContext, referrer *Module, file string, referrerContext *ExecutionContext, req ModuleRequest) (*Module, error)

// hostGetImportMetaPropertiesFunc implements HostGetImportMetaProperties: it returns the
// properties of the object import.meta of the module m, which is created then.
type hostGetImportMetaPropertiesFunc func(cx *ExecutionContext, m *Module) (keys []heap.PropKey, values []heap.Value)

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

type moduleStatus uint8

const (
	moduleNew moduleStatus = iota
	moduleUnlinked
	moduleLinking
	moduleLinked
	moduleEvaluating
	moduleEvaluatingAsync
	moduleFailedSCCWaiting
	moduleEvaluated
)

// moduleSCC holds transient Tarjan SCC state while a module is linking or
// evaluating, and while an async cycle root has non-root async members.
type moduleSCC struct {
	dfsIndex         int
	dfsAncestorIndex int
	//ekuma:retention-policy transient async SCC member list cleared when m.scc is released on evaluation completion
	cycleAsync []*Module
}

// moduleAsyncState holds transient state for a module participating in
// asynchronous evaluation or awaiting external dependencies after SCC failure.
type moduleAsyncState struct {
	order   int
	parents asyncParentList
	//ekuma:retention-policy active async dependency map; entries deleted as dependencies settle and nilled in unlinkAsyncDeps
	deps    map[*Module]*asyncParentNode
	evalEnv jobEnvelope
}

// Module is a Source Text Module Record or a Synthetic Module Record.
type Module struct {
	ref         scriptOrModule
	hostDefined any

	// node is the node of m in the graph of modules. Its Code() describes a source text module, and
	// is nil for a synthetic module.
	node modulegraph.Node[*Module]

	body *heap.FuncProto

	// env holds the bindings of the top level, in the order of node.Code().Bindings or
	// node.SyntheticExportNames(). An import shares the exporting module's binding.
	//ekuma:retention-policy fixed-size module top-level binding table sized at instantiation; lifetime matches Module
	env []*heap.Upvalue
	fn  *heap.Object

	status moduleStatus

	// loading reports whether a walk of loadModuleGraph has visited m and not finished.
	loading bool

	// evalError is the [[EvaluationError]] when hasError is set.
	evalError heap.Value
	hasError  bool

	cycleRoot          *Module
	topLevelCapability *PromiseCapability

	scc   *moduleSCC
	async *moduleAsyncState

	namespace         *heap.Object
	deferredNamespace *heap.Object
	meta              *heap.Object

	// source is the [[ModuleSource]], or nil when m has none.
	source *heap.Object
}

// HostDefined returns the [[HostDefined]] of m.
func (m *Module) HostDefined() any {
	return m.hostDefined
}

// File returns the file name of m.
func (m *Module) File() string {
	return m.ref.file
}

// newCell returns a binding that holds v and refers to no register.
func newCell(v heap.Value) *heap.Upvalue {
	return heap.NewClosedUpvalue(v)
}

// UnboundModule is a compiled source text module that can be bound by multiple agents.
type UnboundModule struct {
	body           *bytecode.Func
	code           *bytecode.Module
	unicodeVersion unicodeversion.Version
}

// ParseModule implements ParseModule for the source text src. file names the module in error
// messages and stack traces, and hostDefined is the [[HostDefined]]. The error is a [*SyntaxError]
// when src is not a valid module. poller is called now and then during a long parse, and may stop
// it by panicking. While JavaScript is running, an interruption also stops the parse.
func (cx *ExecutionContext) ParseModule(poller poll.Poller, file, src string, hostDefined any) (*Module, error) {
	p := cx.parsePoll(poller)
	u, err := compileModuleCode(p, cx.unicodeVersion, file, src)
	if err != nil {
		return nil, err
	}
	return cx.newSourceTextModule(p, u, hostDefined, true), nil
}

// ParseUnboundModule parses src as a source text module under Unicode version ver for no
// particular agent. poller, when not nil, is called now and then during a long parse, and may
// stop it by panicking.
func ParseUnboundModule(poller poll.Poller, ver unicodeversion.Version, file, src string) (*UnboundModule, error) {
	u, err := compileModuleCode(poller, ver, file, src)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// File returns the file name of u.
func (u *UnboundModule) File() string {
	return u.body.File
}

// UnicodeVersion returns the Unicode version used to parse u.
func (u *UnboundModule) UnicodeVersion() unicodeversion.Version {
	return u.unicodeVersion
}

// BindModule creates a fresh module record of u in the current realm. It panics if u was parsed
// with a different Unicode version than the agent.
func (cx *ExecutionContext) BindModule(u *UnboundModule, hostDefined any) *Module {
	if u.unicodeVersion != cx.unicodeVersion {
		panic("ekuma: BindModule: UnboundModule Unicode version " + u.unicodeVersion.String() + " does not match VM Unicode version " + cx.unicodeVersion.String())
	}
	return cx.newSourceTextModule(poll.Noop{}, *u, hostDefined, false)
}

// compileModuleCode parses and compiles the module src. The error is a [*SyntaxError] when src
// is not a valid module. poller, when not nil, is called now and then during a long parse or
// compilation, and may stop it by panicking.
func compileModuleCode(poller poll.Poller, ver unicodeversion.Version, file, src string) (UnboundModule, error) {
	file = wtf8.Clone(poller, file)
	prog, err := parser.ParseModule(repairSourceUTF8(poller, src), parser.Options{
		Poll:              poller,
		UnicodeVersion:    ver,
		HasUnicodeVersion: true,
	})
	if err != nil {
		return UnboundModule{}, toSyntaxError(file, err)
	}
	bc, code, err := compiler.CompileModule(poller, prog, file)
	if err != nil {
		return UnboundModule{}, toSyntaxError(file, err)
	}
	return UnboundModule{
		body:           bc,
		code:           code,
		unicodeVersion: ver,
	}, nil
}

func (cx *ExecutionContext) newSourceTextModule(poller poll.Poller, u UnboundModule, hostDefined any, consume bool) *Module {
	m := &Module{
		hostDefined: hostDefined,
		env:         poll.MakeSlice[*heap.Upvalue](poller, len(u.code.Bindings)),
	}
	m.node = modulegraph.NewSourceNode(poller, m, u.code)
	m.ref = scriptOrModule{
		file:   u.body.File,
		module: m,
		realm:  cx.realm,
	}
	m.body = cx.linkFunc(poller, u.body, &m.ref, consume)
	var pacer poll.Pacer
	for i, b := range u.code.Bindings {
		pacer.Step(poller)
		switch b.Kind {
		case bytecode.ModuleVar, bytecode.ModuleLexical, bytecode.ModuleFunction, bytecode.ModuleDeferredNamespace:
			m.env[i] = newCell(tdz)
		}
	}
	pacer.Flush(poller)
	return m
}

// SyntheticExport is an export name and its value in a synthetic module.
type SyntheticExport struct {
	Name  string
	Value heap.Value
}

// CreateSyntheticModule returns a synthetic module with the given exports and [[HostDefined]].
// The export names must be unique. It may reorder exports.
func (cx *ExecutionContext) CreateSyntheticModule(exports []SyntheticExport, hostDefined any) *Module {
	m := &Module{
		hostDefined: hostDefined,
		//ekuma:bounded-alloc context-free host API (no poller)
		env:    make([]*heap.Upvalue, len(exports)),
		status: moduleEvaluated,
	}
	//ekuma:bounded-alloc context-free host API (no poller)
	exportNames := make([]string, len(exports))
	//ekuma:bounded-stdlib sorts host-supplied export names
	slices.SortFunc(exports, func(a, b SyntheticExport) int {
		//ekuma:bounded-stdlib host-supplied export names (context-free API)
		return strings.Compare(a.Name, b.Name)
	})
	//ekuma:bounded-loop host-supplied synthetic module export names (context-free API)
	for binding, e := range exports {
		//ekuma:bounded-stdlib sorts host-supplied export names
		exportNames[binding] = strings.Clone(e.Name)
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
func (cx *ExecutionContext) CreateDefaultExportSyntheticModule(v heap.Value, hostDefined any) *Module {
	return cx.CreateSyntheticModule([]SyntheticExport{
		{
			Name:  "default",
			Value: v,
		},
	}, hostDefined)
}

// SetModuleSource makes source, a module source object, the [[ModuleSource]] of m, which
// source phase imports of m give. m must not be a source text module.
func (m *Module) SetModuleSource(source *heap.Object) {
	if m.isCyclic() {
		panic("engine: a source text module cannot have a module source")
	}
	m.source = source
}

// getModuleSource implements GetModuleSource. ok is false when m has no module source, and
// the result is the error to throw then.
func (cx *ExecutionContext) getModuleSource(m *Module) (heap.Value, bool) {
	if m.source == nil {
		return cx.NewError(ErrorKindSyntax, "a source phase import is not available for this module"), false
	}
	return heap.RawObjectValue(m.source), true
}

// isCyclic reports whether m is a Cyclic Module Record.
func (m *Module) isCyclic() bool {
	return m.node.Code() != nil
}

func (m *Module) setStatus(status moduleStatus) {
	m.status = status
	m.ref.realm.context.moduleEvaluations.statusEpoch++
}

func (m *Module) ensureAsync() *moduleAsyncState {
	if m.async == nil {
		m.async = &moduleAsyncState{}
	}
	return m.async
}

func (m *Module) hasAsyncDeps() bool {
	return m.async != nil && len(m.async.deps) > 0
}

func (m *Module) markEvaluated() asyncParentList {
	m.setStatus(moduleEvaluated)
	m.scc = nil
	var parents asyncParentList
	if m.async != nil {
		parents = m.async.parents
		m.async = nil
	}
	m.releaseExecution()
	return parents
}

func (m *Module) releaseExecution() {
	if m.async != nil {
		m.async.evalEnv = jobEnvelope{}
	}
	m.fn = nil
	m.body = nil
}

// LoadRequestedModules implements LoadRequestedModules for a host whose loading completes
// synchronously: it loads the modules that m and its dependencies request. Once it has
// completed for m, it does nothing. A thrown exception is reported as an [*heap.Error].
func (m *Module) LoadRequestedModules() error {
	cx := &m.ref.realm.context
	_, err := cx.enter(func() heap.Value {
		if e, ok := cx.loadModuleGraph(m); !ok {
			cx.Throw(e)
		}
		return heap.Undefined
	})
	return err
}

// Link implements Link, after [Module.LoadRequestedModules] when m is not loaded. Once m is
// linked, it does nothing. A thrown exception is reported as an [*heap.Error].
func (m *Module) Link() error {
	cx := &m.ref.realm.context
	_, err := cx.enter(func() heap.Value {
		cx.loadAndLink(m)
		return heap.Undefined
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

// GetModuleNamespace implements GetModuleNamespace for the evaluation phase, after [Module.Link]
// when m is not linked. A thrown exception is reported as an [*heap.Error].
func (m *Module) GetModuleNamespace() (heap.Value, error) {
	cx := &m.ref.realm.context
	return cx.enter(func() heap.Value {
		cx.loadAndLink(m)
		return heap.RawObjectValue(m.getNamespace())
	})
}

// ParseJSONModule implements ParseJSONModule for the source text src. hostDefined is the
// [[HostDefined]]. A src that is not JSON is reported as an [*heap.Error] holding the JavaScript
// SyntaxError.
func (cx *ExecutionContext) ParseJSONModule(src string, hostDefined any) (*Module, error) {
	v, err := cx.enterNoJobs(func() heap.Value {
		maxLen := limits.StringLength()
		if len(src) > maxLen {
			cx.ThrowRangeError("invalid string length")
		}
		if cx.realm.parseJSON != nil {
			bs := wtf8.FromValidUTF8Backed(cx, src)
			if len(bs.Str) > maxLen {
				cx.ThrowRangeError("invalid string length")
			}
			return cx.realm.parseJSON(cx, bs)
		}
		return cx.Call(cx.Intrinsic(heap.IntrinsicJSONParse), heap.Undefined, cx.HostString(src, ThrowOnOverflow))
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
	//ekuma:bounded-loop scans frames and natives bounded by maxFrames and maxNatives
	for i := cx.frames.len(); i >= minFrame; i-- {
		//ekuma:bounded-loop scans frames and natives bounded by maxFrames and maxNatives
		for ; j >= minNative && cx.natives[j].frames >= i; j-- {
			if fn := heap.ObjectFn(cx.natives[j].f); fn != nil {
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
		fr := cx.frames.at(i - 1)
		if fr.skipActiveScript {
			continue
		}
		fp := fr.fp
		frRealm := cx.contextOf(fp.Realm()).realm
		if frRealm != cx.realm && (cx.realm.isShadow || frRealm.isShadow) {
			return cx.realm.referrer
		}
		if fp.IsDefaultConstructor() {
			continue
		}
		if ref := frameScriptOrModule(fr); ref != ref.realm.referrer {
			return ref
		}
	}
	return cx.realm.referrer
}

// errorValue returns the value to throw for an error of the host.
func (cx *ExecutionContext) errorValue(err error) heap.Value {
	if e, ok := errors.AsType[*heap.Error](err); ok {
		return e.Value
	}
	if e, ok := errors.AsType[*SyntaxError](err); ok {
		return heap.RawObjectValue(cx.newErrorBacked(ErrorKindSyntax, e.messageWithPosition(cx)))
	}
	return cx.NewGoError(err, wtf8.OwnedBackedString(err.Error()))
}

// loadImportedModule returns the module of the request req of the referrer ref from its
// [[LoadedModules]], or loads it with HostLoadImportedModule and records it. ok is false
// when loading fails, and the result is the error to throw then.
func (cx *ExecutionContext) loadImportedModule(ref *scriptOrModule, req ModuleRequest) (m *Module, e heap.Value, ok bool) {
	r := ref.realm
	if len(ref.loaded) == 0 && cx.modules.load == nil {
		return nil, cx.NewError(ErrorKindType, "cannot import '"+wtf8.DisplayUTF8(req.Specifier)+"': there is no module loader"), false
	}
	h := hashModuleRequest(cx, req)
	if m := findLoadedModule(cx, ref.loaded[h], req); m != nil {
		return m, heap.Undefined, true
	}
	if cx.modules.load == nil {
		return nil, cx.NewError(ErrorKindType, "cannot import '"+wtf8.DisplayUTF8(req.Specifier)+"': there is no module loader"), false
	}
	m, err := cx.modules.load(cx, ref.module, ref.file, &r.context, req)
	cx.ResumeInterruption()
	if err != nil {
		ev := cx.errorValue(err)
		if cx.crossesShadowRealmBoundary(cx.realm, ev) || cx.crossesShadowRealmBoundary(r, ev) {
			return nil, cx.NewError(ErrorKindType, "cannot pass object from another realm across a ShadowRealm boundary"), false
		}
		return nil, ev, false
	}
	if m == nil {
		return nil, cx.NewError(ErrorKindType, "cannot import '"+wtf8.DisplayUTF8(req.Specifier)+"'"), false
	}
	if crossesShadowRealm(r, m.ref.realm) {
		return nil, cx.NewError(ErrorKindType, "cannot import module from another realm across a ShadowRealm boundary"), false
	}
	if prev := findLoadedModule(cx, ref.loaded[h], req); prev != nil {
		if prev != m {
			return nil, cx.NewError(ErrorKindType, "module loader returned a different module for '"+wtf8.DisplayUTF8(req.Specifier)+"'"), false
		}
		return prev, heap.Undefined, true
	}
	if ref.loaded == nil {
		ref.loaded = map[uint64][]loadedModuleEntry{}
	}
	ref.loaded[h] = poll.Append(cx, ref.loaded[h], loadedModuleEntry{
		req:    cloneModuleRequest(cx, req),
		module: m,
	})
	return m, heap.Undefined, true
}

// allImportAttributesSupported implements AllImportAttributesSupported.
func allImportAttributesSupported(attrs []bytecode.ImportAttribute) bool {
	//ekuma:bounded-loop returns false on the first key != "type" (<= 2 iterations for unique keys)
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
func (cx *ExecutionContext) loadModuleGraph(root *Module) (heap.Value, bool) {
	type frame struct {
		m *Module
		i int
	}
	visited := map[*Module]bool{}
	var order []*Module
	defer func() {
		//ekuma:bounded-loop defer cleanup clearing loading flags on modules visited by the polled traversal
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
		return cx.loadingError(root), false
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
			pacer.Flush(cx)
			return cx.NewError(ErrorKindSyntax, "unsupported import attribute"), false
		}
		dep, e, ok := cx.loadImportedModule(&m.ref, req)
		if !ok {
			pacer.Flush(cx)
			return e, false
		}
		m.node.Requested()[i] = &dep.node
		if m.node.Code().Requests[i].Phase == bytecode.PhaseSource {
			continue
		}
		if !visit(dep) {
			pacer.Flush(cx)
			return cx.loadingError(dep), false
		}
	}
	for _, m := range order {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		if m.status == moduleNew {
			m.setStatus(moduleUnlinked)
		}
	}
	pacer.Flush(cx)
	return heap.Undefined, true
}

// loadingError returns the TypeError of loading m while an unfinished call is loading it.
func (cx *ExecutionContext) loadingError(m *Module) heap.Value {
	return cx.NewError(ErrorKindType, "cannot load '"+wtf8.DisplayUTF8(m.ref.file)+"' while it is being loaded")
}

// loadRequestedModules implements LoadRequestedModules: it returns its promise.
func (cx *ExecutionContext) loadRequestedModules(m *Module) heap.Value {
	c := cx.newIntrinsicCapability()
	if e, ok := cx.loadModuleGraph(m); ok {
		cx.ResolveCapability(c, heap.Undefined)
	} else {
		cx.RejectCapability(c, e)
	}
	return heap.RawObjectValue(c.promise)
}

// linkModule implements Link and InnerModuleLinking. ok is false when linking fails, and the
// result is the error to throw then.
func (cx *ExecutionContext) linkModule(root *Module) (heap.Value, bool) {
	if !root.isCyclic() {
		return heap.Undefined, true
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
		m.setStatus(moduleLinking)
		m.scc = &moduleSCC{
			dfsIndex:         index,
			dfsAncestorIndex: index,
		}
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
				m.scc.dfsAncestorIndex = min(m.scc.dfsAncestorIndex, dep.scc.dfsAncestorIndex)
			}
			continue
		}
		frames = frames[:len(frames)-1]
		if e, ok := cx.initializeEnvironment(m); !ok {
			for _, s := range stack {
				pacer.Steps(cx, modulePollStep)
				s.setStatus(moduleUnlinked)
				s.scc = nil
			}
			pacer.Flush(cx)
			return e, false
		}
		if m.scc.dfsAncestorIndex == m.scc.dfsIndex {
			for {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				s := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				s.setStatus(moduleLinked)
				s.scc = nil
				if s == m {
					break
				}
			}
		}
		// The caller continues with the minimum of the ancestor indices, as after the
		// recursive call of InnerModuleLinking.
		if n := len(frames); n > 0 {
			if p := frames[n-1].m; m.status == moduleLinking {
				p.scc.dfsAncestorIndex = min(p.scc.dfsAncestorIndex, m.scc.dfsAncestorIndex)
			}
		}
	}
	pacer.Flush(cx)
	return heap.Undefined, true
}

// initializeEnvironment implements InitializeEnvironment for the source text module m.
func (cx *ExecutionContext) initializeEnvironment(m *Module) (heap.Value, bool) {
	modCX := &m.ref.realm.context
	code := m.node.Code()
	var pacer poll.Pacer
	for _, e := range code.IndirectExports {
		cx.PollStep()
		pacer.Step(cx)
		if r := m.node.ResolveExport(cx, e.Name); r.Kind != modulegraph.Found {
			pacer.Flush(cx)
			return cx.resolutionError(m, e.Name, r), false
		}
	}
	// The bindings of the module itself are those that importers already refer to.
	for i, b := range code.Bindings {
		cx.PollStep()
		pacer.Step(cx)
		switch b.Kind {
		case bytecode.ModuleVar:
			m.env[i].Set(heap.Undefined)
		case bytecode.ModuleLexical, bytecode.ModuleFunction:
			m.env[i].Set(tdz)
		}
	}
	for _, ie := range code.Imports {
		cx.PollStep()
		pacer.Step(cx)
		r := m.node.Requested()[ie.Request].ResolveExport(cx, ie.ImportName)
		if r.Kind != modulegraph.Found {
			pacer.Flush(cx)
			return cx.resolutionError(m, ie.ImportName, r), false
		}
		switch r.Binding {
		case modulegraph.BindingNamespace:
			m.env[ie.Binding] = newCell(heap.RawObjectValue(r.Module.getNamespace()))
		case modulegraph.BindingDeferredNamespace:
			m.env[ie.Binding] = newCell(heap.RawObjectValue(r.Module.getDeferredNamespace()))
		case modulegraph.BindingSource:
			v, ok := cx.getModuleSource(r.Module)
			if !ok {
				pacer.Flush(cx)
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
			m.env[i] = newCell(heap.RawObjectValue(m.node.Requested()[b.Request].Module().getNamespace()))
		case bytecode.ModuleDeferredNamespace:
			// A circular importer may already refer to this cell.
			m.env[i].Set(heap.RawObjectValue(m.node.Requested()[b.Request].Module().getDeferredNamespace()))
		case bytecode.ModuleSource:
			v, ok := cx.getModuleSource(m.node.Requested()[b.Request].Module())
			if !ok {
				pacer.Flush(cx)
				return v, false
			}
			m.env[i] = newCell(v)
		}
	}

	upvals := poll.MakeSlice[*heap.Upvalue](cx, len(m.body.Upvals))
	for j, d := range m.body.Upvals {
		cx.PollAt(int64(j))
		if d.EnvDepth == 1 && d.Index < 0 {
			poll.BeforeAllocFor[evalEnv](cx, 1)
			env := &evalEnv{
				descIdx: -1,
				upvals:  m.env,
			}
			upvals[j] = heap.NewClosedUpvalue(heap.RawObjectValue(heap.NewObjectWithState(nil, heap.ClassEvalEnv, env)))
			continue
		}
		upvals[j] = m.env[d.Index]
	}
	cx.FinishPollAt(int64(len(m.body.Upvals)))
	m.fn = heap.NewScriptFunction(heap.RealmFunctionShape(&modCX.realm.realmPart), m.body, upvals, nil)
	for _, f := range code.Funcs {
		cx.PollStep()
		pacer.Step(cx)
		m.env[f.Binding].Set(heap.RawObjectValue(modCX.newClosure(m.body.Protos()[f.Proto], upvals)))
	}
	pacer.Flush(cx)
	return heap.Undefined, true
}

// resolutionError returns the SyntaxError for the import or export name n of m, whose
// resolution r failed.
func (cx *ExecutionContext) resolutionError(m *Module, n string, r modulegraph.Resolution[*Module]) heap.Value {
	name := wtf8.DisplayUTF8(n)
	file := wtf8.DisplayUTF8(m.ref.file)
	if r.Kind == modulegraph.Ambiguous {
		return cx.NewError(ErrorKindSyntax, "the export '"+name+"' is ambiguous ("+file+")")
	}
	return cx.NewError(ErrorKindSyntax, "the export '"+name+"' cannot be resolved ("+file+")")
}

// newClosure returns a closure of p whose enclosing function has the upvalues upvals. p must
// not refer to registers of the enclosing function.
func (cx *ExecutionContext) newClosure(p *heap.FuncProto, upvals []*heap.Upvalue) *heap.Object {
	s := heap.RealmFunctionShape(&cx.realm.realmPart)
	if p.IsGenerator() || p.IsAsync() {
		s = heap.RealmFunctionShapeFor(cx.realmPart, cx.contextOf(p.Realm()).Intrinsic(p.ClosurePrototypeIntrinsic()))
	}
	var fnUpvals []*heap.Upvalue
	if n := len(p.Upvals); n > 0 {
		fnUpvals = poll.MakeSlice[*heap.Upvalue](cx, n)
		for j, d := range p.Upvals {
			cx.PollAt(int64(j))
			fnUpvals[j] = upvals[d.Index]
		}
		cx.FinishPollAt(int64(n))
	}
	return heap.NewModuleClosure(s, p, fnUpvals)
}
