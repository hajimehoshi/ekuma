// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// scriptOrModuleOf returns the [[ScriptOrModule]] of the functions.
func scriptOrModuleOf(p *storage.FuncProto) *scriptOrModule {
	return p.Script().(*scriptOrModule)
}

// link converts the compiled function f and the functions nested in it to their runtime form.
// script is their [[ScriptOrModule]]. The constants, keys, and object literals of f are no longer
// available afterwards. poll, when not nil, is called periodically during long links.
func (cx *ExecutionContext) link(f *bytecode.Func, script *scriptOrModule, poll func()) *storage.FuncProto {
	return cx.linkFunc(f, script, true, poll)
}

// linkShared is like [ExecutionContext.link], but leaves f unchanged, so that any number of agents can link f,
// also at the same time.
func (cx *ExecutionContext) linkShared(f *bytecode.Func, script *scriptOrModule) *storage.FuncProto {
	return cx.linkFunc(f, script, false, cx.runningPoll())
}

// linkFunc implements [ExecutionContext.link] and [ExecutionContext.linkShared]. consume says
// whether the constants, keys, and object literals of f are dropped.
func (cx *ExecutionContext) linkFunc(f *bytecode.Func, script *scriptOrModule, consume bool, poll func()) *storage.FuncProto {
	if poll != nil {
		poll()
	}
	p := storage.NewFuncProto(f, cx.realmPart)
	p.SetScript(script)
	p.SetNclear(bytecode.TrimClear(f, p.ClearFrom(), poll))
	consts := p.Consts()
	for i, c := range f.Consts {
		if poll != nil && i&1023 == 1023 {
			poll()
		}
		switch c.Kind {
		case bytecode.ConstUndefined:
			consts[i] = storage.Undefined
		case bytecode.ConstNull:
			consts[i] = storage.Null
		case bytecode.ConstFalse:
			consts[i] = storage.False
		case bytecode.ConstTrue:
			consts[i] = storage.True
		case bytecode.ConstNumber:
			consts[i] = storage.Number(c.Num)
		case bytecode.ConstString:
			o := cx.Intern(c.Str)
			o.IsASCII()
			consts[i] = storage.ObjectValue(o)
		case bytecode.ConstBigInt:
			consts[i] = storage.NewBigInt(c.BigInt())
		}
	}
	keys := p.Keys()
	for i, k := range f.Keys {
		if poll != nil && i&1023 == 1023 {
			poll()
		}
		keys[i] = cx.Intern(k)
	}
	protos := p.Protos()
	for i, q := range f.Protos {
		protos[i] = cx.linkFunc(q, script, consume, poll)
	}
	regExps := p.RegExps()
	for i, r := range f.RegExps {
		regExps[i].SetLiteral(r)
	}
	templates := p.Templates()
	for i, t := range f.Templates {
		if poll != nil && i&1023 == 1023 {
			poll()
		}
		cooked := make([]storage.Value, len(t.Cooked))
		raw := make([]storage.Value, len(t.Raw))
		for j, s := range t.Cooked {
			if t.HasCooked[j] {
				cooked[j] = cx.NewString(s)
			}
		}
		for j, s := range t.Raw {
			raw[j] = cx.NewString(s)
		}
		templates[i] = storage.NewTemplateSite(cooked, raw)
	}
	if len(f.ObjectLits) > 0 {
		shapes := p.ObjectLitShapes()
		for i, litKeys := range f.ObjectLits {
			if poll != nil && i&1023 == 1023 {
				poll()
			}
			s := cx.realmPart.ObjectShape()
			for _, k := range litKeys {
				s = s.With(keys[k], storage.FlagsData)
			}
			shapes[i] = s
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
