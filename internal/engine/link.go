// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// scriptOrModuleOf returns the [[ScriptOrModule]] of the functions.
func scriptOrModuleOf(p *storage.FuncProto) *scriptOrModule {
	return p.Script.(*scriptOrModule)
}

// link converts the compiled function f and the functions nested in it to their runtime form.
// script is their [[ScriptOrModule]]. The constants and keys of f are no longer available
// afterwards. poll, when not nil, is called periodically during long links.
func (cx *ExecutionContext) link(f *bytecode.Func, script *scriptOrModule, poll func()) *storage.FuncProto {
	return cx.linkFunc(f, script, true, poll)
}

// linkShared is like [ExecutionContext.link], but leaves f unchanged, so that any number of agents can link f,
// also at the same time.
func (cx *ExecutionContext) linkShared(f *bytecode.Func, script *scriptOrModule) *storage.FuncProto {
	return cx.linkFunc(f, script, false, cx.runningPoll())
}

// linkFunc implements [ExecutionContext.link] and [ExecutionContext.linkShared]. consume says whether the constants and keys
// of f are dropped.
func (cx *ExecutionContext) linkFunc(f *bytecode.Func, script *scriptOrModule, consume bool, poll func()) *storage.FuncProto {
	if poll != nil {
		poll()
	}
	legacy := !f.Strict && !f.IsArrow && !f.IsMethod && !f.IsGenerator && !f.IsAsync && !f.IsClassConstructor
	p := &storage.FuncProto{
		Func:               f,
		Name:               f.Name,
		Code:               f.Code,
		Consts:             make([]storage.Value, len(f.Consts)),
		Keys:               make([]*storage.Object, len(f.Keys)),
		Protos:             make([]*storage.FuncProto, len(f.Protos)),
		Templates:          make([]storage.TemplateSite, len(f.Templates)),
		RegExps:            make([]storage.RegExpSite, len(f.RegExps)),
		Length:             f.Length,
		Nparams:            f.NumParams,
		Nclear:             f.NumClear,
		Nregs:              f.NumRegs,
		Strict:             f.Strict,
		IsGenerator:        f.IsGenerator,
		IsAsync:            f.IsAsync,
		IsConstructor:      f.IsConstructor,
		IsClassConstructor: f.IsClassConstructor,
		IsDerived:          f.IsDerived,

		// The arguments property of a non-strict function shows all the arguments of its calls.
		NeedsExtra:            f.NeedsExtra || legacy,
		LegacyCallerArguments: legacy,

		Script: script,
		Realm:  cx.realmPart,

		ThisReg:  -1,
		HeapRegs: f.IsGenerator || f.IsAsync,
	}
	if len(f.Code) > 0 {
		switch i := f.Code[0]; i.Op {
		case bytecode.OpLoadThis:
			p.ThisReg = i.A
		case bytecode.OpLoadThisSloppy:
			p.ThisReg, p.ThisSloppy = i.A, true
		}
	}
	p.ClearFrom = f.NumParams
	for _, i := range f.Code {
		switch i.Op {
		case bytecode.OpLoadThis, bytecode.OpLoadThisSloppy, bytecode.OpLoadNewTarget, bytecode.OpLoadHome, bytecode.OpLoadCallee, bytecode.OpLoadTDZ:
			if int(i.A) == p.ClearFrom {
				p.ClearFrom++
				continue
			}
		}
		break
	}
	p.Nclear = bytecode.TrimClear(f, p.ClearFrom, poll)
	for i, c := range f.Consts {
		if poll != nil && i&1023 == 1023 {
			poll()
		}
		switch c.Kind {
		case bytecode.ConstUndefined:
			p.Consts[i] = storage.Undefined
		case bytecode.ConstNull:
			p.Consts[i] = storage.Null
		case bytecode.ConstFalse:
			p.Consts[i] = storage.False
		case bytecode.ConstTrue:
			p.Consts[i] = storage.True
		case bytecode.ConstNumber:
			p.Consts[i] = storage.Number(c.Num)
		case bytecode.ConstString:
			o := cx.Intern(c.Str)
			o.IsASCII()
			p.Consts[i] = storage.ObjectValue(o)
		case bytecode.ConstBigInt:
			p.Consts[i] = storage.NewBigInt(c.BigInt())
		}
	}
	for i, k := range f.Keys {
		if poll != nil && i&1023 == 1023 {
			poll()
		}
		p.Keys[i] = cx.Intern(k)
	}
	for _, d := range f.Upvals {
		if d.ByValue {
			p.Ncopied++
		}
	}
	for i, q := range f.Protos {
		p.Protos[i] = cx.linkFunc(q, script, consume, poll)
	}
	for i, r := range f.RegExps {
		p.RegExps[i].SetLiteral(r)
	}
	for i, t := range f.Templates {
		if poll != nil && i&1023 == 1023 {
			poll()
		}
		site := storage.TemplateSite{
			Cooked: make([]storage.Value, len(t.Cooked)),
			Raw:    make([]storage.Value, len(t.Raw)),
		}
		for j, s := range t.Cooked {
			if t.HasCooked[j] {
				site.Cooked[j] = cx.NewString(s)
			}
		}
		for j, s := range t.Raw {
			site.Raw[j] = cx.NewString(s)
		}
		p.Templates[i] = site
	}
	if len(f.ObjectLits) > 0 {
		p.ObjectLitShapes = make([]*storage.Shape, len(f.ObjectLits))
		for i, keys := range f.ObjectLits {
			if poll != nil && i&1023 == 1023 {
				poll()
			}
			s := cx.realmPart.Shapes.Object
			for _, k := range keys {
				s = s.With(p.Keys[k], storage.FlagsData)
			}
			p.ObjectLitShapes[i] = s
		}
	}
	if consume {
		// The runtime form replaces them.
		f.Consts = nil
		f.Keys = nil
		f.ObjectLits = nil
	}
	return p
}
