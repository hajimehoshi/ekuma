// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler_test

import (
	"errors"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/parser"
)

func TestCompileEvalEnvDepthLimit(t *testing.T) {
	prog, err := parser.ParseScript("x", parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	const limit = 1 << 20
	var head *bytecode.EvalBindings
	for range limit + 1 {
		head = &bytecode.EvalBindings{
			Parent:  head,
			EnvLink: true,
		}
	}
	scope := &bytecode.EvalScope{
		Bindings: head,
	}
	_, err = compiler.CompileEval(nil, prog, "<eval>", scope)
	if _, ok := errors.AsType[*compiler.Error](err); !ok {
		t.Errorf("CompileEval error = %v, want *compiler.Error", err)
	}
}
