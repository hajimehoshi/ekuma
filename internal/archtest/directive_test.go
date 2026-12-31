// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

const (
	dirBoundedLoop      = "bounded-loop"
	dirBoundedStdlib    = "bounded-stdlib"
	dirBoundedChunk     = "bounded-chunk"
	dirBoundedAlloc     = "bounded-alloc"
	dirBoundedBulk      = "bounded-bulk"
	dirBoundedNarrow    = "bounded-narrow"
	dirBoundedRecursion = "bounded-recursion"
	dirBoundedWTF8      = "bounded-wtf8"
	dirBoundedNilPoll   = "bounded-nilpoll"
)

var validBoundedDirectives = map[string]bool{
	dirBoundedLoop:      true,
	dirBoundedStdlib:    true,
	dirBoundedChunk:     true,
	dirBoundedAlloc:     true,
	dirBoundedBulk:      true,
	dirBoundedNarrow:    true,
	dirBoundedRecursion: true,
	dirBoundedWTF8:      true,
	dirBoundedNilPoll:   true,
}

type boundedDirective struct {
	kind   string
	reason string
	pos    token.Pos
	file   *ast.File
	target int // 1-based line number immediately following the comment group
	used   bool
}

type directiveIndex struct {
	fset         *token.FileSet
	byKind       map[string][]*boundedDirective
	byTargetLine map[*ast.File]map[int][]*boundedDirective
	errors       []string
}

func newDirectiveIndex(fset *token.FileSet) *directiveIndex {
	return &directiveIndex{
		fset:         fset,
		byKind:       map[string][]*boundedDirective{},
		byTargetLine: map[*ast.File]map[int][]*boundedDirective{},
	}
}

var forbiddenChunkJustifications = []string{
	"poll.interval",
	"poll.chunk",
	"workthreshold",
	"sub-chunk",
	"scanchunk",
	"pollchunk",
	"pollstep",
}

func hasForbiddenChunkJustification(lower string) bool {
	for _, kw := range forbiddenChunkJustifications {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func (idx *directiveIndex) addFile(file *ast.File) {
	if idx.byTargetLine[file] != nil {
		return
	}
	lineMap := map[int][]*boundedDirective{}
	idx.byTargetLine[file] = lineMap
	for _, cg := range file.Comments {
		endLine := idx.fset.Position(cg.End()).Line
		targetLine := endLine + 1
		for _, c := range cg.List {
			rest, ok := strings.CutPrefix(c.Text, "//ekuma:bounded-")
			if !ok {
				continue
			}
			posStr := idx.fset.Position(c.Pos()).String()
			raw := "bounded-" + rest
			var kind, reason string
			if i := strings.IndexAny(raw, " \t"); i >= 0 {
				kind = raw[:i]
				reason = strings.TrimSpace(raw[i+1:])
			} else {
				kind = raw
			}
			if !validBoundedDirectives[kind] {
				idx.errors = append(idx.errors, posStr+": unknown directive //ekuma:"+kind)
				continue
			}
			if reason == "" {
				idx.errors = append(idx.errors, posStr+": //ekuma:"+kind+" requires a non-empty reason")
				continue
			}
			lower := strings.ToLower(reason)
			switch kind {
			case dirBoundedLoop:
				if strings.Contains(lower, "fast path") || strings.Contains(lower, "convenience") {
					idx.errors = append(idx.errors, posStr+": //ekuma:"+kind+" uses forbidden justification "+reason)
					continue
				}
				if hasForbiddenChunkJustification(lower) {
					idx.errors = append(idx.errors, posStr+": //ekuma:"+kind+" uses chunk-cap justification; use //ekuma:bounded-chunk instead: "+reason)
					continue
				}
			case dirBoundedStdlib:
				if hasForbiddenChunkJustification(lower) {
					idx.errors = append(idx.errors, posStr+": //ekuma:"+kind+" uses chunk-cap justification; use //ekuma:bounded-chunk instead: "+reason)
					continue
				}
			case dirBoundedNilPoll:
				if strings.Contains(lower, "wrapper") || strings.Contains(lower, "convenience") {
					idx.errors = append(idx.errors, posStr+": //ekuma:"+kind+" uses forbidden justification "+reason)
					continue
				}
			}
			d := &boundedDirective{
				kind:   kind,
				reason: reason,
				pos:    c.Pos(),
				file:   file,
				target: targetLine,
			}
			idx.byKind[kind] = append(idx.byKind[kind], d)
			lineMap[targetLine] = append(lineMap[targetLine], d)
		}
	}
}

// consumeLine marks and reports whether file has a directive of kind directly above line.
func (idx *directiveIndex) consumeLine(file *ast.File, kind string, line int) bool {
	matched := false
	for _, d := range idx.byTargetLine[file][line] {
		if d.kind == kind {
			d.used = true
			matched = true
		}
	}
	return matched
}

// consumeNode marks and reports whether file has a directive of kind directly above node.
func (idx *directiveIndex) consumeNode(file *ast.File, kind string, node ast.Node) bool {
	if node == nil {
		return false
	}
	return idx.consumeLine(file, kind, idx.fset.Position(node.Pos()).Line)
}

// reportErrors reports any directive syntax errors and any unused (stale or misattached) directives
// of the specified kinds.
func (idx *directiveIndex) reportErrors(t *testing.T, kinds ...string) {
	t.Helper()
	for _, msg := range idx.errors {
		t.Error(msg)
	}
	for _, kind := range kinds {
		for _, d := range idx.byKind[kind] {
			if !d.used {
				t.Errorf("%v: stale or misattached //ekuma:%s directive (%q)", idx.fset.Position(d.pos), d.kind, d.reason)
			}
		}
	}
}

// innermostStmtLine returns the start line of the innermost non-block statement enclosing target
// within root, or the line of target itself if no enclosing statement exists (e.g. package-level var).
// Expressions inside a control statement's Body are attributed to the body statement, never to the
// outer control statement.
func innermostStmtLine(fset *token.FileSet, root ast.Node, target ast.Node) int {
	targetPos := target.Pos()
	targetEnd := target.End()
	bestLine := fset.Position(targetPos).Line
	var bestSpan token.Pos = 1<<30 - 1

	consider := func(n ast.Node) {
		if n == nil || !n.Pos().IsValid() || !n.End().IsValid() {
			return
		}
		if n.Pos() <= targetPos && targetEnd <= n.End() {
			span := n.End() - n.Pos()
			if span < bestSpan {
				bestSpan = span
				bestLine = fset.Position(n.Pos()).Line
			}
		}
	}

	var walk func(n ast.Node)
	walk = func(n ast.Node) {
		if n == nil || !n.Pos().IsValid() || !n.End().IsValid() {
			return
		}
		if targetPos < n.Pos() || targetEnd > n.End() {
			return
		}
		switch s := n.(type) {
		case *ast.BlockStmt:
			for _, st := range s.List {
				walk(st)
			}
		case *ast.IfStmt:
			if s.Body != nil && s.Body.Pos() <= targetPos && targetEnd <= s.Body.End() {
				walk(s.Body)
				return
			}
			if s.Else != nil && s.Else.Pos() <= targetPos && targetEnd <= s.Else.End() {
				walk(s.Else)
				return
			}
			consider(s)
		case *ast.ForStmt:
			if s.Body != nil && s.Body.Pos() <= targetPos && targetEnd <= s.Body.End() {
				walk(s.Body)
				return
			}
			consider(s)
		case *ast.RangeStmt:
			if s.Body != nil && s.Body.Pos() <= targetPos && targetEnd <= s.Body.End() {
				walk(s.Body)
				return
			}
			consider(s)
		case *ast.SwitchStmt:
			if s.Body != nil && s.Body.Pos() <= targetPos && targetEnd <= s.Body.End() {
				walk(s.Body)
				return
			}
			consider(s)
		case *ast.TypeSwitchStmt:
			if s.Body != nil && s.Body.Pos() <= targetPos && targetEnd <= s.Body.End() {
				walk(s.Body)
				return
			}
			consider(s)
		case *ast.SelectStmt:
			if s.Body != nil && s.Body.Pos() <= targetPos && targetEnd <= s.Body.End() {
				walk(s.Body)
				return
			}
			consider(s)
		case *ast.CaseClause:
			for _, st := range s.Body {
				if st.Pos() <= targetPos && targetEnd <= st.End() {
					walk(st)
					return
				}
			}
			consider(s)
		case *ast.CommClause:
			for _, st := range s.Body {
				if st.Pos() <= targetPos && targetEnd <= st.End() {
					walk(st)
					return
				}
			}
			consider(s)
		case *ast.LabeledStmt:
			consider(s)
			walk(s.Stmt)
		case ast.Stmt:
			consider(s)
			// Descend into FuncLit bodies so statements inside closures do not inherit outer stmt directives.
			ast.Inspect(s, func(cn ast.Node) bool {
				if lit, ok := cn.(*ast.FuncLit); ok && lit.Body != nil && lit.Body.Pos() <= targetPos && targetEnd <= lit.Body.End() {
					bestSpan = 1<<30 - 1
					walk(lit.Body)
					return false
				}
				return true
			})
		case *ast.GenDecl:
			consider(s)
			for _, spec := range s.Specs {
				if spec.Pos() <= targetPos && targetEnd <= spec.End() {
					consider(spec)
				}
			}
		case *ast.ValueSpec:
			consider(s)
		}
	}
	walk(root)
	return bestLine
}

// consumeEnclosingStmt checks if the innermost statement enclosing target in root has a directive
// of kind. For labeled statements, checks both the inner statement and its label line.
func (idx *directiveIndex) consumeEnclosingStmt(file *ast.File, kind string, root ast.Node, target ast.Node) bool {
	line := innermostStmtLine(idx.fset, root, target)
	if idx.consumeLine(file, kind, line) {
		return true
	}
	// Also allow a directive directly above a multi-line expression's own line (e.g. a composite literal element).
	targetLine := idx.fset.Position(target.Pos()).Line
	if targetLine != line && idx.consumeLine(file, kind, targetLine) {
		return true
	}
	return false
}

// TestBoundedDirectiveUnit verifies statement-level scoping, syntax validation, and stale-directive
// detection for //ekuma:bounded-* directives.
func TestBoundedDirectiveUnit(t *testing.T) {
	t.Parallel()

	parse := func(t *testing.T, src string) (*token.FileSet, *ast.File, *directiveIndex) {
		t.Helper()
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "sample.go", src, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse failed: %v", err)
		}
		idx := newDirectiveIndex(fset)
		idx.addFile(file)
		return fset, file, idx
	}

	t.Run("statement_scoping_no_function_immunity", func(t *testing.T) {
		src := `package p
func f(n int) {
	//ekuma:bounded-alloc bounded by constant
	a := make([]byte, n)
	b := make([]byte, n)
	_, _ = a, b
}
`
		_, file, idx := parse(t, src)
		fn := file.Decls[0].(*ast.FuncDecl)
		var calls []*ast.CallExpr
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				calls = append(calls, c)
			}
			return true
		})
		if len(calls) != 2 {
			t.Fatalf("expected 2 make calls, got %d", len(calls))
		}
		if !idx.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, calls[0]) {
			t.Error("expected first make call to be exempted by directive")
		}
		if idx.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, calls[1]) {
			t.Error("sibling make call must not be exempted by directive on previous statement")
		}
		if len(idx.errors) != 0 {
			t.Errorf("unexpected syntax errors: %v", idx.errors)
		}
		for _, d := range idx.byKind[dirBoundedAlloc] {
			if !d.used {
				t.Errorf("expected directive to be marked used")
			}
		}
	})

	t.Run("if_header_directive_does_not_leak_to_body", func(t *testing.T) {
		src := `package p
func f(s string) {
	//ekuma:bounded-stdlib bounded header check
	if len(s) > 0 {
		_ = len(s)
	}
}
`
		_, file, idx := parse(t, src)
		fn := file.Decls[0].(*ast.FuncDecl)
		ifStmt := fn.Body.List[0].(*ast.IfStmt)
		bodyStmt := ifStmt.Body.List[0]
		if !idx.consumeEnclosingStmt(file, dirBoundedStdlib, fn.Body, ifStmt.Cond) {
			t.Error("expected if header expression to match directive on if statement")
		}
		if idx.consumeEnclosingStmt(file, dirBoundedStdlib, fn.Body, bodyStmt) {
			t.Error("statement inside if body must not inherit directive from if header")
		}
	})

	t.Run("empty_reason_and_unknown_directive_fail", func(t *testing.T) {
		src := `package p
func f() {
	//ekuma:bounded-loop
	for {}
	//ekuma:bounded-bogus some reason
	for {}
}
`
		_, _, idx := parse(t, src)
		if len(idx.errors) != 2 {
			t.Errorf("expected 2 syntax errors, got %d: %v", len(idx.errors), idx.errors)
		}
	})

	t.Run("stale_and_blank_line_detached_directives_fail", func(t *testing.T) {
		src := `package p
func f() {
	//ekuma:bounded-loop detached by blank line

	for {}
	//ekuma:bounded-loop attached to non-loop
	x := 1
	_ = x
}
`
		_, file, idx := parse(t, src)
		fn := file.Decls[0].(*ast.FuncDecl)
		forStmt := fn.Body.List[0].(*ast.ForStmt)
		if idx.consumeNode(file, dirBoundedLoop, forStmt) {
			t.Error("directive separated by a blank line must not attach to loop")
		}
		unused := 0
		for _, d := range idx.byKind[dirBoundedLoop] {
			if !d.used {
				unused++
			}
		}
		if unused != 2 {
			t.Errorf("expected 2 unused/stale directives, got %d", unused)
		}
	})

	t.Run("bounded_chunk_acceptance_and_stale_detection", func(t *testing.T) {
		src := `package p
func f(s string) {
	//ekuma:bounded-chunk inner loop capped at poll.Interval with outer poll
	for i := 0; i < len(s); i++ {
	}
	//ekuma:bounded-chunk detached by blank line

	for i := 0; i < len(s); i++ {
	}
}
`
		_, file, idx := parse(t, src)
		if len(idx.errors) != 0 {
			t.Errorf("unexpected syntax errors: %v", idx.errors)
		}
		fn := file.Decls[0].(*ast.FuncDecl)
		loop0 := fn.Body.List[0].(*ast.ForStmt)
		loop1 := fn.Body.List[1].(*ast.ForStmt)
		if !idx.consumeNode(file, dirBoundedChunk, loop0) {
			t.Error("expected first loop to match //ekuma:bounded-chunk")
		}
		if idx.consumeNode(file, dirBoundedChunk, loop1) {
			t.Error("detached //ekuma:bounded-chunk must not attach to loop")
		}
		unused := 0
		for _, d := range idx.byKind[dirBoundedChunk] {
			if !d.used {
				unused++
			}
		}
		if unused != 1 {
			t.Errorf("expected 1 unused/stale bounded-chunk directive, got %d", unused)
		}
	})

	t.Run("chunk_cap_justification_rejected_on_loop_and_stdlib", func(t *testing.T) {
		src := `package p
func f(s string) {
	//ekuma:bounded-loop guarded by len(s) <= poll.Interval
	for i := 0; i < len(s); i++ {
	}
	//ekuma:bounded-loop guarded by scanChunk
	for i := 0; i < len(s); i++ {
	}
	//ekuma:bounded-stdlib chunked by poll.Chunk
	_ = len(s)
	//ekuma:bounded-stdlib guarded by WorkThreshold
	_ = len(s)
	//ekuma:bounded-stdlib sub-chunk scan
	_ = len(s)
	//ekuma:bounded-loop guarded by pollChunk
	for i := 0; i < len(s); i++ {
	}
	//ekuma:bounded-loop guarded by pollStep
	for i := 0; i < len(s); i++ {
	}
	//ekuma:bounded-chunk guarded by poll.Interval and poll.Chunk with poll.Work
	for i := 0; i < len(s); i++ {
	}
}
`
		_, _, idx := parse(t, src)
		if len(idx.errors) != 7 {
			t.Errorf("expected 7 syntax errors for chunk-cap justifications on loop/stdlib, got %d: %v", len(idx.errors), idx.errors)
		}
		if len(idx.byKind[dirBoundedChunk]) != 1 {
			t.Errorf("expected 1 accepted bounded-chunk directive, got %d", len(idx.byKind[dirBoundedChunk]))
		}
	})
}

// TestBoundedDirectiveSyntax checks every //ekuma:bounded-* comment across all non-test packages
// in the module for valid directive names, non-empty reasons, absence of forbidden justifications,
// and absence of stale/unused //ekuma:bounded-chunk directives.
func TestBoundedDirectiveSyntax(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var dirs *directiveIndex
		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			if dirs == nil {
				dirs = newDirectiveIndex(p.fset)
			}
			for _, file := range p.files {
				dirs.addFile(file)
			}
		}
		if dirs != nil {
			checkRuntimeLoopPolling(t, prog, dirs, nil, false)
			checkBoundedBulkStdlibCalls(t, prog, dirs, nil, false)
			checkBoundedStringKeyMapOps(t, prog, dirs, nil, false)
			checkBoundedStringComparisons(t, prog, dirs, nil, false)
			dirs.reportErrors(t, dirBoundedChunk)
		}
	})
}
