// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
)

// Script is a script of a realm, from [Realm.ParseScript] or [Realm.BindScript].
type Script struct {
	vm    *VM
	realm *Realm
	s     *engine.Script
}

// UnboundScript is a script parsed for no particular VM, which [Realm.BindScript] binds to a
// realm. An UnboundScript is immutable: any number of VMs and realms may bind it, also from
// different goroutines at the same time.
type UnboundScript struct {
	s *engine.UnboundScript
}

// ParseOptions configures [ParseUnboundScriptWithOptions] and [ParseUnboundModuleWithOptions].
type ParseOptions struct {
	// UnicodeVersion selects the Unicode Standard version used while parsing.
	// The zero value uses the build toolchain's unicode.Version, clamped to
	// Ekuma's highest supported version.
	UnicodeVersion UnicodeVersion
}

// ParseUnboundScript parses src as the source text of a script, as [Realm.ParseScript] does,
// but for no particular VM. The parsed script may retain slices of src; pass strings.Clone(src)
// to release a larger backing string. The error is a [*SyntaxError] when src is not a valid script.
// If ctx stops parsing, the error is the cause of ctx.
func ParseUnboundScript(ctx context.Context, name, src string) (*UnboundScript, error) {
	return ParseUnboundScriptWithOptions(ctx, name, src, nil)
}

// ParseUnboundScriptWithOptions is like [ParseUnboundScript], configured with opts.
// A nil opts is treated as the zero value.
func ParseUnboundScriptWithOptions(ctx context.Context, name, src string, opts *ParseOptions) (*UnboundScript, error) {
	var o ParseOptions
	if opts != nil {
		o = *opts
	}
	ver, err := resolveUnicodeVersion(o.UnicodeVersion)
	if err != nil {
		return nil, err
	}
	s, err := pollContext(ctx, nil, func(poller poll.Poller) (*engine.UnboundScript, error) {
		return engine.ParseUnboundScriptVersion(poller, ver, name, src)
	})
	if err != nil {
		return nil, err
	}
	return &UnboundScript{
		s: s,
	}, nil
}

// ParseScript is [Realm.ParseScript] of the initial realm. The parsed script may retain slices
// of src; pass strings.Clone(src) to release a larger backing string.
func (vm *VM) ParseScript(ctx context.Context, name, src string) (*Script, error) {
	vm.initIfNeeded()
	return vm.initialRealm.ParseScript(ctx, name, src)
}

// BindScript is [Realm.BindScript] of the initial realm.
func (vm *VM) BindScript(u *UnboundScript) *Script {
	vm.initIfNeeded()
	return vm.initialRealm.BindScript(u)
}

// Evaluate evaluates s and returns its completion value. A script may be evaluated more than
// once, but evaluating it again throws a JavaScript SyntaxError when s declares a top-level
// let, const or class.
// The error is a [*ScriptError] when the script throws.
// If ctx stops evaluation or its jobs, the VM becomes unusable.
func (s *Script) Evaluate(ctx context.Context) (Value, error) {
	v, _, err := s.evaluate(ctx)
	return v, err
}

func (s *Script) checkInit() {
	if s == nil || s.vm == nil || s.realm == nil || s.realm.cx == nil || s.s == nil {
		panic("ekuma: uninitialized Script")
	}
}

func (s *Script) evaluate(ctx context.Context) (Value, bool, error) {
	s.checkInit()
	var completed bool
	v, err := enterContext(ctx, entrySpec{
		vm: s.vm,
		cx: s.realm.cx,
	}, func(_ *VM, _ *engine.ExecutionContext) (value.Value, error) {
		value, done, err := s.s.ScriptEvaluation()
		completed = done
		return value, err
	})
	return v, completed, err
}
