// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package parser_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

type budgetPoller struct {
	polls     int
	pollLimit int
	allocs    int64
	allocCap  int64
}

var errBudgetStop = new(struct{})

func (p *budgetPoller) Poll() {
	p.polls++
	if p.pollLimit > 0 && p.polls >= p.pollLimit {
		panic(errBudgetStop)
	}
}

func (p *budgetPoller) ChargeAlloc(n int) {
	p.allocs += int64(n)
	if p.allocCap > 0 && p.allocs >= p.allocCap {
		panic(errBudgetStop)
	}
}

func catchBudgetStop(fn func()) (stopped bool) {
	defer func() {
		if r := recover(); r != nil {
			if r != errBudgetStop {
				panic(r)
			}
			stopped = true
		}
	}()
	fn()
	return false
}

func TestParserDeepNestedLabelsPolling(t *testing.T) {
	const depth = 40
	longPrefix := strings.Repeat("L", poll.Interval+32)
	var b strings.Builder
	for i := range depth {
		fmt.Fprintf(&b, "%s_%d: while (true) {\n", longPrefix, i)
	}
	fmt.Fprintf(&b, "break %s_0;\n", longPrefix)
	for range depth {
		b.WriteString("}\n")
	}
	src := wtf8.String(b.String())

	bp := &budgetPoller{}
	if _, err := parser.ParseScript(src, parser.Options{
		Poll: bp,
	}); err != nil {
		t.Fatalf("ParseScript failed: %v", err)
	}
	if bp.polls == 0 {
		t.Errorf("deeply nested long labels did not poll in parser")
	}

	cancelBP := &budgetPoller{
		pollLimit: 2,
	}
	stopped := catchBudgetStop(func() {
		_, _ = parser.ParseScript(src, parser.Options{
			Poll: cancelBP,
		})
	})
	if !stopped {
		t.Errorf("expected cancellation during parser label stack walk")
	}
}

func TestParserAllocAccountingAndLongIdentPolling(t *testing.T) {
	var b strings.Builder
	b.WriteString("let ")
	longIdent := strings.Repeat("x", poll.Interval+16)
	for i := range 25 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%s_%d = %d", longIdent, i, i)
	}
	b.WriteString(";\nlet [")
	for i := range 500 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "a%d", i)
	}
	b.WriteString("] = arr;\nfunction f(")
	for i := range 500 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "p%d", i)
	}
	b.WriteString(") { return (")
	for i := range 500 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "p%d", i)
	}
	b.WriteString("); }\n")
	src := wtf8.String(b.String())

	bp := &budgetPoller{}
	if _, err := parser.ParseScript(src, parser.Options{
		Poll: bp,
	}); err != nil {
		t.Fatalf("ParseScript failed: %v", err)
	}
	if bp.polls == 0 {
		t.Errorf("expected polls during parsing of long identifiers and large lists")
	}
	if bp.allocs == 0 {
		t.Errorf("expected allocation charges during parsing")
	}

	cancelBP := &budgetPoller{
		allocCap: 4096,
	}
	stopped := catchBudgetStop(func() {
		_, _ = parser.ParseScript(src, parser.Options{
			Poll: cancelBP,
		})
	})
	if !stopped {
		t.Errorf("expected allocation budget cancellation during parsing")
	}
}
