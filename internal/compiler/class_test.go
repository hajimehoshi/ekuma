// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func hasFuncName(fn *bytecode.Func, want wtf8.String) bool {
	if fn.Name == want {
		return true
	}
	for _, sub := range fn.Protos {
		if hasFuncName(sub, want) {
			return true
		}
	}
	return false
}

func TestClassNameConcatLimit(t *testing.T) {
	prev := limits.SetStringLength(16)
	defer limits.SetStringLength(prev)

	cases := []struct {
		name     string
		src      string
		wantErr  bool
		wantName wtf8.String
	}{
		{
			name:    "PrivateFieldFits",
			src:     `class C { #` + strings.Repeat("a", 15) + ` = 1; }`,
			wantErr: false,
		},
		{
			name:    "PrivateFieldExceeds",
			src:     `class C { #` + strings.Repeat("a", 16) + ` = 1; }`,
			wantErr: true,
		},
		{
			name:     "PrivateGetterFits",
			src:      `class C { get #` + strings.Repeat("a", 11) + `() {} }`,
			wantErr:  false,
			wantName: wtf8.String("get #" + strings.Repeat("a", 11)),
		},
		{
			name:    "PrivateGetterExceeds",
			src:     `class C { get #` + strings.Repeat("a", 12) + `() {} }`,
			wantErr: true,
		},
		{
			name:    "PrivateSetterExceeds",
			src:     `class C { set #` + strings.Repeat("a", 12) + `(v) {} }`,
			wantErr: true,
		},
		{
			name:     "PublicClassGetterIdentFits",
			src:      `class C { get ` + strings.Repeat("a", 12) + `() {} }`,
			wantErr:  false,
			wantName: wtf8.String("get " + strings.Repeat("a", 12)),
		},
		{
			name:    "PublicClassGetterIdentExceeds",
			src:     `class C { get ` + strings.Repeat("a", 13) + `() {} }`,
			wantErr: true,
		},
		{
			name:     "PublicClassSetterIdentFits",
			src:      `class C { set ` + strings.Repeat("a", 12) + `(v) {} }`,
			wantErr:  false,
			wantName: wtf8.String("set " + strings.Repeat("a", 12)),
		},
		{
			name:    "PublicClassSetterIdentExceeds",
			src:     `class C { set ` + strings.Repeat("a", 13) + `(v) {} }`,
			wantErr: true,
		},
		{
			name:     "PublicClassGetterStringFits",
			src:      `class C { get "` + strings.Repeat("a", 12) + `"() {} }`,
			wantErr:  false,
			wantName: wtf8.String("get " + strings.Repeat("a", 12)),
		},
		{
			name:    "PublicClassGetterStringExceeds",
			src:     `class C { get "` + strings.Repeat("a", 13) + `"() {} }`,
			wantErr: true,
		},
		{
			name:     "PublicClassSetterStringFits",
			src:      `class C { set "` + strings.Repeat("a", 12) + `"(v) {} }`,
			wantErr:  false,
			wantName: wtf8.String("set " + strings.Repeat("a", 12)),
		},
		{
			name:    "PublicClassSetterStringExceeds",
			src:     `class C { set "` + strings.Repeat("a", 13) + `"(v) {} }`,
			wantErr: true,
		},
		{
			name:     "ObjectLiteralGetterFits",
			src:      `({ get ` + strings.Repeat("a", 12) + `() {} })`,
			wantErr:  false,
			wantName: wtf8.String("get " + strings.Repeat("a", 12)),
		},
		{
			name:    "ObjectLiteralGetterExceeds",
			src:     `({ get ` + strings.Repeat("a", 13) + `() {} })`,
			wantErr: true,
		},
		{
			name:     "ObjectLiteralSetterFits",
			src:      `({ set ` + strings.Repeat("a", 12) + `(v) {} })`,
			wantErr:  false,
			wantName: wtf8.String("set " + strings.Repeat("a", 12)),
		},
		{
			name:    "ObjectLiteralSetterExceeds",
			src:     `({ set ` + strings.Repeat("a", 13) + `(v) {} })`,
			wantErr: true,
		},
		{
			name:    "DecoratedGetterExceeds",
			src:     `const d = v => v; class C { @d get ` + strings.Repeat("a", 13) + `() {} }`,
			wantErr: true,
		},
		{
			name:    "DecoratedPrivateSetterExceeds",
			src:     `const d = v => v; class C { @d set #` + strings.Repeat("a", 12) + `(v) {} }`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.ParseScript(wtf8.String(tc.src), parser.Options{})
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			fn, err := compiler.CompileScript(nil, prog, "class-limit.js")
			if tc.wantErr {
				if _, ok := errors.AsType[*compiler.Error](err); !ok {
					t.Errorf("CompileScript error = %v, want *compiler.Error", err)
				}
				return
			}
			if err != nil {
				t.Errorf("CompileScript unexpected error: %v", err)
				return
			}
			if tc.wantName != "" && !hasFuncName(fn, tc.wantName) {
				t.Errorf("compiled script missing function with name %q", tc.wantName)
			}
		})
	}
}

func TestPrivateExprNameConcatLimit(t *testing.T) {
	name16 := strings.Repeat("a", 16)
	name15 := strings.Repeat("a", 15)

	scope := &bytecode.EvalScope{
		Bindings: &bytecode.EvalBindings{
			Vars: []bytecode.EvalVar{
				{
					Name: "#" + name15,
				},
				{
					Name: "#" + name16,
				},
			},
		},
	}

	prev := limits.SetStringLength(16)
	defer limits.SetStringLength(prev)

	cases := []struct {
		name    string
		priv    string
		src     string
		wantErr bool
	}{
		{
			name:    "PrivateInFits",
			priv:    name15,
			src:     `#` + name15 + ` in this`,
			wantErr: false,
		},
		{
			name:    "PrivateInExceeds",
			priv:    name16,
			src:     `#` + name16 + ` in this`,
			wantErr: true,
		},
		{
			name:    "PrivateAssignExceeds",
			priv:    name16,
			src:     `this.#` + name16 + ` = 1`,
			wantErr: true,
		},
		{
			name:    "PrivateMemberReadExceeds",
			priv:    name16,
			src:     `this.#` + name16,
			wantErr: true,
		},
		{
			name:    "PrivateMethodCallExceeds",
			priv:    name16,
			src:     `this.#` + name16 + `()`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.ParseScript(wtf8.String(tc.src), parser.Options{
				PrivateNames: []string{tc.priv},
			})
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			_, err = compiler.CompileEval(nil, prog, "private-expr-limit.js", scope)
			if tc.wantErr {
				if _, ok := errors.AsType[*compiler.Error](err); !ok {
					t.Errorf("CompileEval error = %v, want *compiler.Error", err)
				}
				return
			}
			if err != nil {
				t.Errorf("CompileEval unexpected error: %v", err)
			}
		})
	}
}
