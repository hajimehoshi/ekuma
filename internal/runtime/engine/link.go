// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// scriptOrModuleOf returns the [[ScriptOrModule]] of the functions.
func scriptOrModuleOf(p *heap.FuncProto) *scriptOrModule {
	return p.Script().(*scriptOrModule)
}

// frameScriptOrModule returns the [[ScriptOrModule]] of fr, consulting any ScriptOrModule
// captured on fr.cl when fr.fp was linked without one.
func frameScriptOrModule(fr *frame) *scriptOrModule {
	if fr.cl != nil {
		if s := heap.ObjectFn(fr.cl).Script(); s != nil {
			return s.(*scriptOrModule)
		}
	}
	return scriptOrModuleOf(fr.fp)
}

// link converts the compiled function f and the functions nested in it to their runtime form.
// script is their [[ScriptOrModule]]. The constants, keys, and object literals of f are no longer
// available afterwards. poller, when not nil, is called periodically during long links.
func (cx *ExecutionContext) link(poller poll.Poller, f *bytecode.Func, script *scriptOrModule) *heap.FuncProto {
	return cx.linkFunc(poller, f, script, true)
}

// linkShared is like [ExecutionContext.link], but leaves f unchanged, so that any number of agents can link f,
// also at the same time.
func (cx *ExecutionContext) linkShared(f *bytecode.Func, script *scriptOrModule) *heap.FuncProto {
	return cx.linkFunc(poll.Noop{}, f, script, false)
}

// linkFunc implements [ExecutionContext.link] and [ExecutionContext.linkShared]. consume says
// whether the constants, keys, and object literals of f are dropped.
func (cx *ExecutionContext) linkFunc(poller poll.Poller, f *bytecode.Func, script *scriptOrModule, consume bool) *heap.FuncProto {
	if poller != nil {
		poller.Poll()
	}
	p := heap.NewFuncProto(poller, f, cx.realmPart)
	if f.IsDefaultConstructor {
		// Default class constructors are created via CreateBuiltinFunction and have no [[ScriptOrModule]].
		p.SetScript(cx.realm.referrer, cx.realm.referrer.realmPart())
	} else {
		p.SetScript(script, script.realmPart())
	}
	var pacer poll.Pacer
	const linkPollWeight = poll.Interval / 1024
	consts := p.Consts()
	for i, c := range f.Consts {
		pacer.Steps(poller, linkPollWeight)
		switch c.Kind {
		case bytecode.ConstUndefined:
			consts[i] = heap.Undefined
		case bytecode.ConstNull:
			consts[i] = heap.Null
		case bytecode.ConstFalse:
			consts[i] = heap.False
		case bytecode.ConstTrue:
			consts[i] = heap.True
		case bytecode.ConstNumber:
			consts[i] = heap.Number(c.Num)
		case bytecode.ConstString:
			o := heap.RealmInternString(cx.realmPart, poller, c.Str)
			heap.ObjectCacheASCII(o, poller)
			consts[i] = heap.ObjectValue(o)
		case bytecode.ConstBigInt:
			consts[i] = heap.NewBigInt(poller, c.BigInt())
		}
	}
	keys := p.Keys()
	for i, k := range f.Keys {
		pacer.Steps(poller, linkPollWeight)
		keys[i] = heap.RealmInternString(cx.realmPart, poller, k)
	}
	protos := p.Protos()
	for i, q := range f.Protos {
		protos[i] = cx.linkFunc(poller, q, script, consume)
	}
	regExps := p.RegExps()
	for i, r := range f.RegExps {
		pacer.Step(poller)
		regExps[i].SetLiteral(r)
	}
	templates := p.Templates()
	for i, t := range f.Templates {
		pacer.Steps(poller, linkPollWeight)
		//ekuma:bounded-alloc template literal cooked/raw slices bounded by parser AST
		cooked := make([]heap.Value, len(t.Cooked))
		//ekuma:bounded-alloc template literal cooked/raw slices bounded by parser AST
		raw := make([]heap.Value, len(t.Raw))
		for j, s := range t.Cooked {
			pacer.Step(poller)
			if t.HasCooked[j] {
				cooked[j] = heap.RealmNewString(cx.realmPart, poller, wtf8.Clone(poller, s))
			}
		}
		for j, s := range t.Raw {
			pacer.Step(poller)
			raw[j] = heap.RealmNewString(cx.realmPart, poller, wtf8.Clone(poller, s))
		}
		templates[i] = heap.NewTemplateSite(cooked, raw)
	}
	if len(f.ObjectLits) > 0 {
		shapes := p.ObjectLitShapes()
		for i, litKeys := range f.ObjectLits {
			pacer.Steps(poller, linkPollWeight)
			s := heap.RealmObjectShape(cx.realmPart)
			for _, k := range litKeys {
				pacer.Step(poller)
				s = s.WithPoller(poller, keys[k], heap.FlagsData)
			}
			shapes[i] = s
		}
	}
	pacer.Flush(poller)
	if consume {
		// The runtime form replaces them.
		f.Consts = nil
		f.Keys = nil
		f.ObjectLits = nil
		f.Templates = nil
		f.RegExps = nil
		f.Protos = nil
	}
	return p
}
