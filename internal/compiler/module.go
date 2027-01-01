// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler

import (
	"encoding/binary"
	"hash/maphash"

	"github.com/hajimehoshi/ekuma/internal/ast"
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// defaultBinding is the name of the binding of a default export without a name.
const defaultBinding = "*default*"

// CompileModule compiles the program prog from parser.ParseModule. file names the source in
// stack traces. The returned function is the code of the module, and the returned Module
// describes its imports, exports and top-level bindings. poller, when not nil, is called now and
// then during a long compilation, and may stop it by panicking.
func CompileModule(poller poll.Poller, prog *ast.Program, file string) (f *bytecode.Func, m *bytecode.Module, err error) {
	c := newCompiler(prog, file)
	defer c.release()
	c.poll = poller
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(*Error)
			if !ok {
				panic(r)
			}
			f, m, err = nil, nil, e
		}
		c.pacer.Flush(poller)
	}()
	f, m = c.compileModule()
	return validated(f), m, nil
}

var moduleRequestSeed = maphash.MakeSeed()

// moduleRequests collects the module requests of a module.
type moduleRequests struct {
	list []bytecode.ModuleRequest

	// byHash maps a hash of (specifier, phase, sorted attributes) to indices in list.
	byHash map[uint64][]int32
}

func writeHashString(poller poll.Poller, h *maphash.Hash, s wtf8.String) {
	var lenBuf [8]byte
	binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(s)))
	h.Write(lenBuf[:])
	for chunk := range wtf8.Chunks(poller, s, poll.Chunk) {
		h.WriteString(string(chunk))
	}
}

func equalImportAttributes(poller poll.Poller, a, b []bytecode.ImportAttribute) bool {
	if len(a) != len(b) {
		return false
	}
	var pacer poll.Pacer
	for i := range a {
		pacer.Step(poller)
		if !wtf8.Equal(poller, a[i].Key, b[i].Key) || !wtf8.Equal(poller, a[i].Value, b[i].Value) {
			pacer.Flush(poller)
			return false
		}
	}
	pacer.Flush(poller)
	return true
}

// add returns the index of the request of the source s with the attributes attrs in the phase.
func (r *moduleRequests) add(poller poll.Poller, s *ast.StringLit, attrs []ast.ImportAttribute, phase ast.ImportPhase) int32 {
	var pacer poll.Pacer
	req := bytecode.ModuleRequest{
		Specifier: s.Value,
		Phase:     bytecode.Phase(phase),
	}
	if len(attrs) > 0 {
		req.Attributes = poll.MakeSliceCap[bytecode.ImportAttribute](poller, 0, len(attrs))
		for _, a := range attrs {
			pacer.Step(poller)
			req.Attributes = append(req.Attributes, bytecode.ImportAttribute{
				Key:   a.Key,
				Value: a.Value.Value,
			})
		}
		if len(req.Attributes) > 1 {
			poll.SortFunc(poller, req.Attributes, poll.Interval, func(a, b bytecode.ImportAttribute) int {
				pacer.Step(poller)
				return wtf8.Compare(poller, a.Key, b.Key)
			})
		}
	}
	var h maphash.Hash
	h.SetSeed(moduleRequestSeed)
	h.WriteByte(byte(req.Phase))
	writeHashString(poller, &h, req.Specifier)
	var countBuf [8]byte
	binary.LittleEndian.PutUint64(countBuf[:], uint64(len(req.Attributes)))
	h.Write(countBuf[:])
	for _, a := range req.Attributes {
		pacer.Step(poller)
		writeHashString(poller, &h, a.Key)
		writeHashString(poller, &h, a.Value)
	}
	key := h.Sum64()
	indices := r.byHash[key]
	for _, i := range indices {
		pacer.Step(poller)
		q := r.list[i]
		if q.Phase == req.Phase &&
			len(q.Attributes) == len(req.Attributes) &&
			wtf8.Equal(poller, q.Specifier, req.Specifier) &&
			equalImportAttributes(poller, q.Attributes, req.Attributes) {
			pacer.Flush(poller)
			return i
		}
	}
	pacer.Flush(poller)
	i := int32(len(r.list))
	r.list = poll.Append(poller, r.list, req)
	if r.byHash == nil {
		r.byHash = poll.MakeMap[uint64, []int32](poller, 1)
	}
	if len(indices) == 0 {
		poll.BeforeAllocFor[hashBucketEntry[int32]](poller, 1)
	}
	r.byHash[key] = poll.Append(poller, indices, i)
	return i
}

// hasTopLevelAwait reports whether the statements contain await outside of functions.
func (c *compiler) hasTopLevelAwait(body []ast.Stmt) bool {
	found := false
	visit := func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Function:
			return false
		case *ast.AwaitExpr:
			found = true
		case *ast.ForOfStmt:
			if n.Await {
				found = true
			}
		case *ast.VarDecl:
			if n.Kind == ast.DeclAwaitUsing {
				found = true
			}
		}
		return !found
	}
	for _, s := range body {
		c.walk(s, visit)
	}
	return found
}

func (c *compiler) compileModule() (*bytecode.Func, *bytecode.Module) {
	prog := c.prog
	c.resolveProgram(prog, nil, true, false)
	m := &bytecode.Module{
		HasTLA: c.hasTopLevelAwait(prog.Body),
	}

	// env holds the bindings of the top level. It emits no code: its registers are the indices
	// of the bindings, which the module function reaches as upvalues.
	env := c.takeFn()
	env.moduleEnv = true
	env.f = &bytecode.Func{
		LazyArgsReg: -1,
		Strict:      true,
	}
	declare := func(name string, kind bindKind, mkind bytecode.ModuleBindingKind) *binding {
		b := env.declare(name, kind)
		b.id = c.resolved.bindingOf(prog.Scope, name, false)
		if int(b.reg) == len(m.Bindings) {
			m.Bindings = append(m.Bindings, bytecode.ModuleBinding{
				Name: name,
				Kind: mkind,
			})
		}
		return b
	}
	var funcs []ast.Decl
	for _, d := range prog.Scope.Decls {
		c.step()
		switch d.Kind {
		case ast.DeclVar:
			declare(d.Name, bindVar, bytecode.ModuleVar)
		case ast.DeclLet:
			declare(d.Name, bindLet, bytecode.ModuleLexical)
		case ast.DeclConst, ast.DeclUsing, ast.DeclAwaitUsing:
			declare(d.Name, bindConst, bytecode.ModuleLexical)
		case ast.DeclClass:
			declare(d.Name, bindClass, bytecode.ModuleLexical)
		case ast.DeclFunction:
			// The function is instantiated before any code of the module can run.
			declare(d.Name, bindVar, bytecode.ModuleFunction)
			funcs = append(funcs, d)
		case ast.DeclImport:
			// The import is initialized at linking, but a read can reach an uninitialized export.
			declare(d.Name, bindImport, bytecode.ModuleImport).tdz = true
		}
	}

	// The import and export entries, as ParseModule computes them.
	var reqs moduleRequests
	var imports poll.StringMap[string, bytecode.ImportEntry]
	var namespaces poll.StringMap[string, int32]
	var deferredNamespaces poll.StringMap[string, int32]
	var sources poll.StringMap[string, int32]
	type exportEntry struct {
		name  string
		local string
	}
	var locals []exportEntry
	for _, s := range prog.Body {
		c.step()
		switch s := s.(type) {
		case *ast.ImportDecl:
			r := reqs.add(c.poll, s.Source, s.Attributes, s.Phase)
			for _, sp := range s.Specifiers {
				c.step()
				b, _ := env.lookupLocal(sp.Local.Name)
				switch sp.Kind {
				case ast.ImportNamespace, ast.ImportSource:
					kind := bytecode.ModuleNamespace
					switch {
					case sp.Kind == ast.ImportSource:
						kind = bytecode.ModuleSource
					case s.Phase == ast.PhaseDefer:
						kind = bytecode.ModuleDeferredNamespace
					}
					m.Bindings[b.reg].Kind = kind
					m.Bindings[b.reg].Request = r
					switch kind {
					case bytecode.ModuleNamespace:
						namespaces.Set(c.poll, &c.pacer, sp.Local.Name, r)
					case bytecode.ModuleDeferredNamespace:
						deferredNamespaces.Set(c.poll, &c.pacer, sp.Local.Name, r)
					case bytecode.ModuleSource:
						sources.Set(c.poll, &c.pacer, sp.Local.Name, r)
					}
				default:
					name := "default"
					if sp.Kind == ast.ImportNamed {
						name = sp.Imported.Name
					}
					e := bytecode.ImportEntry{
						Request:    r,
						ImportName: name,
						Binding:    b.reg,
					}
					imports.Set(c.poll, &c.pacer, sp.Local.Name, e)
					m.Imports = poll.Append(c.poll, m.Imports, e)
				}
			}
		case *ast.ExportAllDecl:
			r := reqs.add(c.poll, s.Source, s.Attributes, ast.PhaseEvaluation)
			if s.Exported == nil {
				m.StarExports = poll.Append(c.poll, m.StarExports, r)
				break
			}
			m.IndirectExports = poll.Append(c.poll, m.IndirectExports, bytecode.IndirectExport{
				Name:    s.Exported.Name,
				Request: r,
				All:     true,
			})
		case *ast.ExportNamedDecl:
			switch {
			case s.Decl != nil:
				for _, name := range c.declaredNames(s.Decl) {
					c.step()
					locals = poll.Append(c.poll, locals, exportEntry{
						name:  name,
						local: name,
					})
				}
			case s.Source != nil:
				r := reqs.add(c.poll, s.Source, s.Attributes, ast.PhaseEvaluation)
				for _, sp := range s.Specifiers {
					c.step()
					m.IndirectExports = poll.Append(c.poll, m.IndirectExports, bytecode.IndirectExport{
						Name:       sp.Exported.Name,
						Request:    r,
						ImportName: sp.Local.Name,
					})
				}
			default:
				for _, sp := range s.Specifiers {
					c.step()
					locals = poll.Append(c.poll, locals, exportEntry{
						name:  sp.Exported.Name,
						local: sp.Local.Name,
					})
				}
			}
		case *ast.ExportDefaultDecl:
			local := defaultBinding
			switch d := s.Decl.(type) {
			case *ast.FuncDecl:
				if d.Func.Name != nil {
					local = d.Func.Name.Name
				}
			case *ast.ClassDecl:
				if d.Class.Name != nil {
					local = d.Class.Name.Name
				}
			}
			locals = poll.Append(c.poll, locals, exportEntry{
				name:  "default",
				local: local,
			})
		}
	}
	for _, e := range locals {
		c.step()
		if ie, ok := imports.Get(c.poll, &c.pacer, e.local); ok {
			m.IndirectExports = poll.Append(c.poll, m.IndirectExports, bytecode.IndirectExport{
				Name:       e.name,
				Request:    ie.Request,
				ImportName: ie.ImportName,
			})
			continue
		}
		if r, ok := namespaces.Get(c.poll, &c.pacer, e.local); ok {
			// Per ECMA-262 ParseModule (tc39/ecma262#3710), re-exporting an imported
			// namespace object is an indirect export (unambiguous across export *), even
			// though older engines such as Node/V8 or QuickJS may treat it as a local export.
			m.IndirectExports = poll.Append(c.poll, m.IndirectExports, bytecode.IndirectExport{
				Name:    e.name,
				Request: r,
				All:     true,
			})
			continue
		}
		if r, ok := deferredNamespaces.Get(c.poll, &c.pacer, e.local); ok {
			// Per ECMA-262 ParseModule and proposal-defer-import-eval, re-exporting a
			// deferred namespace import is an indirect export (unambiguous across export *).
			m.IndirectExports = poll.Append(c.poll, m.IndirectExports, bytecode.IndirectExport{
				Name:     e.name,
				Request:  r,
				DeferAll: true,
			})
			continue
		}
		if r, ok := sources.Get(c.poll, &c.pacer, e.local); ok {
			// Per ECMA-262 Source Phase Imports and tc39/ecma262#3710, re-exporting an
			// imported module source is an indirect export (unambiguous across export *).
			m.IndirectExports = poll.Append(c.poll, m.IndirectExports, bytecode.IndirectExport{
				Name:    e.name,
				Request: r,
				Source:  true,
			})
			continue
		}
		b, _ := env.lookupLocal(e.local)
		if b == nil {
			c.fail(prog, "export '%s' is not defined in the module", e.local)
		}
		m.LocalExports = poll.Append(c.poll, m.LocalExports, bytecode.LocalExport{
			Name:    e.name,
			Binding: b.reg,
		})
	}
	m.Requests = reqs.list

	// The module function.
	f := c.newFn(env, nil, "")
	f.module = true
	f.f.Strict = true
	f.f.IsAsync = m.HasTLA
	f.anyMutated = prog.Scope.ContainsDirectEval
	this := f.declare("this", bindPseudo)
	f.emit(bytecode.OpLoadThis, this.reg, 0, 0)
	f.allocEvalEnvReg(f.scope)
	f.f.NumClear = int(f.top)

	f.compilingModuleDecl = true
	for _, d := range funcs {
		c.step()
		name := identWTF8(d.Name)
		if name == defaultBinding {
			name = "default"
		}
		p, _, _ := c.compileFunction(f, d.Func, name, nil)
		for _, u := range p.Upvals {
			c.step()
			if u.Local {
				c.fail(d.Func, "function declaration of the module refers to the module function")
			}
		}
		f.f.Protos = append(f.f.Protos, p)
		b, _ := env.lookupLocal(d.Name)
		m.Funcs = append(m.Funcs, bytecode.ModuleFunc{
			Proto:   int32(len(f.f.Protos) - 1),
			Binding: b.reg,
		})
	}
	f.compilingModuleDecl = false

	if using, async := usingKinds(c, prog.Scope); using {
		f.disposing(async, func() {
			f.stmts(prog.Body)
		})
	} else {
		f.stmts(prog.Body)
	}
	f.emit(bytecode.OpReturnUndef, 0, 0, 0)
	bf := f.finish()
	env.finish()
	c.detachModuleStrings(m)
	return bf, m
}

// detachModuleStrings clones string metadata on m so none of its strings pin the parent
// program's backing source buffer.
func (c *compiler) detachModuleStrings(m *bytecode.Module) {
	var pacer poll.Pacer
	for i := range m.Requests {
		pacer.Step(c.poll)
		m.Requests[i].Specifier = wtf8.Clone(c.poll, m.Requests[i].Specifier)
		for j := range m.Requests[i].Attributes {
			pacer.Step(c.poll)
			m.Requests[i].Attributes[j].Key = wtf8.Clone(c.poll, m.Requests[i].Attributes[j].Key)
			m.Requests[i].Attributes[j].Value = wtf8.Clone(c.poll, m.Requests[i].Attributes[j].Value)
		}
	}
	for i := range m.Bindings {
		pacer.Step(c.poll)
		m.Bindings[i].Name = wtf8.Clone(c.poll, m.Bindings[i].Name)
	}
	for i := range m.Imports {
		pacer.Step(c.poll)
		m.Imports[i].ImportName = wtf8.Clone(c.poll, m.Imports[i].ImportName)
	}
	for i := range m.LocalExports {
		pacer.Step(c.poll)
		m.LocalExports[i].Name = wtf8.Clone(c.poll, m.LocalExports[i].Name)
	}
	for i := range m.IndirectExports {
		pacer.Step(c.poll)
		m.IndirectExports[i].Name = wtf8.Clone(c.poll, m.IndirectExports[i].Name)
		m.IndirectExports[i].ImportName = wtf8.Clone(c.poll, m.IndirectExports[i].ImportName)
	}
	pacer.Flush(c.poll)
}

// declaredNames returns the names that the declaration s binds.
func (c *compiler) declaredNames(s ast.Stmt) []string {
	var names []string
	switch s := s.(type) {
	case *ast.VarDecl:
		for i := range s.Decls {
			c.patternNames(s.Decls[i].Target, func(id *ast.Identifier) {
				names = append(names, id.Name)
			})
		}
	case *ast.FuncDecl:
		names = append(names, s.Func.Name.Name)
	case *ast.ClassDecl:
		names = append(names, s.Class.Name.Name)
	}
	return names
}

// exportDefault compiles the default export s.
func (f *fn) exportDefault(s *ast.ExportDefaultDecl) {
	mark := f.top
	defer f.free(mark)
	switch d := s.Decl.(type) {
	case *ast.FuncDecl:
		// The function was instantiated with the module.
	case *ast.ClassDecl:
		t := f.newReg()
		name := defaultBinding
		if d.Class.Name != nil {
			name = d.Class.Name.Name
		}
		f.class(d.Class, t, "default", true, -1)
		f.storeVar(s, name, t, true)
	default:
		t := f.newReg()
		f.named(s.Expr, t, "default")
		f.storeVar(s, defaultBinding, t, true)
	}
}

// importCall compiles the dynamic import e into dst.
func (f *fn) importCall(e *ast.ImportCall, dst int32) {
	mark := f.top
	s := f.newReg()
	f.expr(e.Source, s)
	o := f.newRegs(2)
	if e.Options != nil {
		f.expr(e.Options, o)
	} else {
		f.emit(bytecode.OpLoadUndef, o, 0, 0)
	}
	f.emit(bytecode.OpLoadInt, o+1, int32(e.Phase), 0)
	f.setPos(e.Start())
	f.emit(bytecode.OpImport, dst, s, o)
	f.free(mark)
}
