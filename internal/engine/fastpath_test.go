// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"cmp"
	"debug/dwarf"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	_ "embed"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/engine"
)

//go:embed interp.go
var interpSource string

//go:embed quietexec.go
var quietExecSource string

// fastPathCalls are the calls that the fast paths of the interpreter loop may make: builtins and
// conversions that compile to plain instructions, and helpers that the compiler inlines there.
var fastPathCalls = map[string]bool{
	"len":                    true,
	"cap":                    true,
	"min":                    true,
	"max":                    true,
	"byte":                   true,
	"float32":                true,
	"float64":                true,
	"int":                    true,
	"int8":                   true,
	"int16":                  true,
	"int32":                  true,
	"int64":                  true,
	"uint":                   true,
	"uint16":                 true,
	"uint32":                 true,
	"uint64":                 true,
	"storage.SamePayload":    true,
	"storage.Number":         true,
	"storage.Bool":           true,
	"storage.RawObjectValue": true,
	"site.Entry":             true,
	"this.IsObject":          true,
	"clearFrameRegs":         true,
	"storage.SetNumber":      true,
	"storage.SetBigInt64":    true,
	"storage.Add64":          true,
	"storage.Sub64":          true,
	"storage.HasElem4":       true,
	"storage.HasElem8":       true,
	"bits.Mul64":             true,
	"bits.ReverseBytes64":    true,
	"numconv.InInt64Range":   true,
	"shortstrings.IsASCII":   true,
	"ag.Interrupted":         true,
	"math.Float32frombits":   true,
	"math.Float32bits":       true,
	"math.Float64frombits":   true,
	"math.Float64bits":       true,
	"pushSample":             true,

	// Packed numeric array truncation.
	"ag.Key":                        true,
	"storage.ElemsStorageOversized": true,

	// The interned strings that all agents share.
	"storage.Character":   true,
	"storage.EmptyString": true,
}

// fastPathMethods are the methods that the fast paths may call on a value of any name.
var fastPathMethods = map[string]bool{
	"Entry":                      true,
	"IsInterned":                 true,
	"IsKnownASCII":               true,
	"IsReversed":                 true,
	"IsExclusiveASCII":           true,
	"IsKnownForwardASCII":        true,
	"IsProto":                    true,
	"IsSparse":                   true,
	"AllowsDirectElementChanges": true,
	"HasWritableNums":            true,
	"IsExclusive":                true,
	"Overflow":                   true,
	"IsNullish":                  true,
	"FirstCleared":               true,
	"IsHTMLDDA":                  true,
	"top":                        true,

	// Value accessors and updaters.
	"Number":            true,
	"UpdateNumber":      true,
	"IsNumber":          true,
	"IsUndefined":       true,
	"IsNull":            true,
	"IsObject":          true,
	"IsHole":            true,
	"IsBigInt64":        true,
	"BigInt64Value":     true,
	"ShortStringBits":   true,
	"PackedShortString": true,
	"RawObject":         true,

	// FuncProto accessors.
	"Consts":           true,
	"Globals":          true,
	"Caches":           true,
	"Keys":             true,
	"HeapRegs":         true,
	"InlineFrames":     true,
	"Realm":            true,
	"LeafKind":         true,
	"LeafOp":           true,
	"LeafIndex":        true,
	"LeafIndex2":       true,
	"LeafCache":        true,
	"LeafCache2":       true,
	"LeafCache3":       true,
	"LeafCache4":       true,
	"LeafGlobal":       true,
	"LeafGlobal2":      true,
	"LeafValue":        true,
	"LeafStep":         true,
	"SimpleNewWrapper": true,
	"ReturnedProperty": true,
	"Nparams":          true,
	"NeedsExtra":       true,
	"Nregs":            true,
	"Nclear":           true,
	"PlainReturn":      true,
	"ThisReg":          true,
	"ThisSloppy":       true,

	// Inline cache accessors.
	"First":  true,
	"Second": true,

	"Holder": true,
	"Epoch":  true,
	"Next":   true,

	// Space and RealmPart accessors.
	"ProtoEpoch":            true,
	"ProtoElemsDirty":       true,
	"MaxBigIntResultBits":   true,
	"Intrinsic":             true,
	"ArrayShape":            true,
	"ArrayIterEpoch":        true,
	"ArrayIterValues":       true,
	"ArrayIterNext":         true,
	"ArrayIterFastNoReturn": true,

	// The property storage of an object.
	"Kind":  true,
	"Class": true,

	"Fn":  true,
	"Ext": true,

	// Function, nativeInfo, and Upvalue accessors.
	"Code":     true,
	"Upvals":   true,
	"Info":     true,
	"Bound":    true,
	"Extremum": true,
	"Ref":      true,
	"Get":      true,
	"Set":      true,
	"Index":    true,

	// TypedArray and ArrayBuffer accessors.
	"IsLengthTracking": true,
	"ByteOffset":       true,
	"FixedLength":      true,
	"ElementType":      true,
	"ArrayBuffer":      true,
	"Bytes":            true,
	"IsNumberStore":    true,
	"Size":             true,
	"Shape":            true,
	"Proto":            true,

	"Length":             true,
	"HasProperties":      true,
	"IsPlainFieldTarget": true,
	"Raw":                true,
	"ExtendElems":        true,
	"ExtendSlots":        true,
	"SetShape":           true,
	"SetLength":          true,
	"BoxedElemCount":     true,
	"BoxedElemRoom":      true,
	"Elem":               true,
	"ElemRef":            true,
	"ElemsShared":        true,
	"SetElem":            true,
	"SlotCount":          true,
	"SlotRoom":           true,
	"Slot":               true,
	"SlotRef":            true,
	"SetSlot":            true,

	// Packed numeric array storage.
	"IsPacked":     true,
	"IsPackedNums": true,
	"IsPackedInts": true,
	"NumCount":     true,
	"NumRoom":      true,
	"Nums":         true,
	"SetNum":       true,
	"ExtendNums":   true,
	"Ints":         true,
	"Int":          true,
	"SetInt":       true,
	"ExtendInts":   true,

	// The text of a string, in the words of its slots.
	"RawString":  true,
	"TailBuf":    true,
	"HeadBuf":    true,
	"SetBufText": true,
	"Len":        true,
	"Room":       true,
	"Extend":     true,

	// The flag of a string that an append can grow in place.
	"Share": true,
}

// TestExecFastPathsCallNothing tests that the fast interpreter calls no function and allocates nothing.
func TestExecFastPathsCallNothing(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "interp.go", interpSource, 0)
	if err != nil {
		t.Fatal(err)
	}
	fast := fastPath(f)
	if fast == nil {
		t.Fatal("no body of (*agent).execFast")
	}
	t.Run("source", func(t *testing.T) {
		for _, s := range fast {
			testFastPathSource(t, fset, s)
		}
	})
	t.Run("compiled", func(t *testing.T) {
		testFastPathCode(t)
	})
}

// testFastPathSource tests that the fast path s calls only the functions that fastPathCalls and
// fastPathMethods list, apart from the checks of builds with the build tag ekumavalidate.
func testFastPathSource(t *testing.T, fset *token.FileSet, s ast.Stmt) {
	// An assertion to a pointer type that reports its success compiles to a comparison of the
	// type word.
	commaOK := map[*ast.TypeAssertExpr]bool{}
	ast.Inspect(s, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if len(n.Lhs) == 2 && len(n.Rhs) == 1 {
				if a, ok := n.Rhs[0].(*ast.TypeAssertExpr); ok {
					if _, ok := a.Type.(*ast.StarExpr); ok {
						commaOK[a] = true
					}
				}
			}
		case *ast.TypeAssertExpr:
			if !commaOK[n] {
				t.Errorf("%v: %T", fset.Position(n.Pos()), n)
			}
		case *ast.IfStmt:
			// validateExec is false in the build that the compiled code is tested in.
			if id, ok := n.Cond.(*ast.Ident); ok && id.Name == "validateExec" && n.Else == nil {
				return false
			}
		case *ast.CallExpr:
			name := types.ExprString(n.Fun)
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && fastPathMethods[sel.Sel.Name] {
				return true
			}
			if !fastPathCalls[name] {
				t.Errorf("%v: call of %s", fset.Position(n.Pos()), name)
			}
		case *ast.FuncLit, *ast.GoStmt, *ast.DeferStmt, *ast.SendStmt, *ast.SelectStmt:
			t.Errorf("%v: %T", fset.Position(n.Pos()), n)
		case *ast.CompositeLit:
			if _, ok := n.Type.(*ast.Ident); !ok && types.ExprString(n.Type) != "storage.Value" {
				t.Errorf("%v: literal of %s", fset.Position(n.Pos()), types.ExprString(n.Type))
			}
		case *ast.UnaryExpr:
			if n.Op == token.ARROW {
				t.Errorf("%v: channel receive", fset.Position(n.Pos()))
			}
			if _, ok := n.X.(*ast.CompositeLit); ok && n.Op == token.AND {
				t.Errorf("%v: allocation", fset.Position(n.Pos()))
			}
		case *ast.BinaryExpr:
			for _, x := range []ast.Expr{n.X, n.Y} {
				if l, ok := x.(*ast.BasicLit); ok && l.Kind == token.STRING {
					t.Errorf("%v: string concatenation", fset.Position(n.Pos()))
				}
			}
		}
		return true
	})
}

// testFastPathCode checks the fast interpreter in a test binary built with default settings.
func testFastPathCode(t *testing.T) {
	// On 386, the fast paths call runtime functions that convert between floats and integers, and
	// on 386 and wasm their interrupt check is a call.
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skipf("the fast paths are not call-free on %s", runtime.GOARCH)
	}
	gocmd, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("no go command: %v", err)
	}

	// The binary of a running test has no symbol table, so build one that has.
	bin := filepath.Join(t.TempDir(), "engine.test")
	build := exec.Command(gocmd, "test", "-c", "-o", bin, ".")
	build.Env = append(os.Environ(), "GOFLAGS=", "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go test -c: %v\n%s", err, out)
	}

	execName := reflect.TypeFor[engine.ExecutionContext]().PkgPath() + ".(*agent).execFast"
	objdump := exec.Command(gocmd, "tool", "objdump", "-s", "^"+regexp.QuoteMeta(execName)+"$", bin)
	// The tool is for the host, whatever the target of the test is.
	objdump.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return k == "GOOS" || k == "GOARCH" || k == "GOFLAGS"
	})
	var stderr strings.Builder
	objdump.Stderr = &stderr
	out, err := objdump.Output()
	if err != nil {
		t.Fatalf("go tool objdump: %v\n%s", err, stderr.String())
	}
	code := parseObjdump(string(out))
	if len(code) == 0 {
		t.Fatalf("go tool objdump listed no code of %s", execName)
	}

	d, err := openDWARF(bin)
	if err != nil {
		t.Fatal(err)
	}
	inlined, entry, err := inlinedCalls(d, execName)
	if err != nil {
		t.Fatal(err)
	}
	if entry != code[0].addr {
		t.Fatalf("%s starts at %#x in the debugging information and at %#x in go tool objdump", execName, entry, code[0].addr)
	}
	if len(inlined) == 0 {
		t.Fatalf("the debugging information has no function inlined into %s", execName)
	}

	reported := map[string]bool{}
	for _, in := range code {
		if in.op != "CALL" || keepsRegisters(in.args) {
			continue
		}
		line := execLine(inlined, in)
		msg := fmt.Sprintf("interp.go:%d: call of %s", line, in.args)
		if in.pos != "interp.go:"+strconv.Itoa(line) {
			msg += " at " + in.pos
		}
		if !reported[msg] {
			reported[msg] = true
			t.Error(msg)
		}
	}
}

// keepsRegisters allows write barriers, panics and entry stubs for growing the Go stack.
func keepsRegisters(target string) bool {
	return strings.HasPrefix(target, "runtime.gcWriteBarrier") ||
		strings.HasPrefix(target, "runtime.panic") ||
		strings.HasPrefix(target, "runtime.morestack")
}

// objdumpInstruction is an instruction that go tool objdump lists.
type objdumpInstruction struct {
	addr uint64
	// pos is the file and line of the instruction in the innermost inlined function.
	pos  string
	op   string
	args string
}

// parseObjdump returns the instructions in out, an output of go tool objdump.
func parseObjdump(out string) []objdumpInstruction {
	var code []objdumpInstruction
	for line := range strings.Lines(out) {
		// The position, the address, the encoding, the operation and its arguments.
		fs := strings.Fields(line)
		if len(fs) < 4 || fs[0] == "TEXT" {
			continue
		}
		addr, err := strconv.ParseUint(strings.TrimPrefix(fs[1], "0x"), 16, 64)
		if err != nil {
			continue
		}
		code = append(code, objdumpInstruction{
			addr: addr,
			pos:  fs[0],
			op:   fs[3],
			args: strings.Join(fs[4:], " "),
		})
	}
	return code
}

// openDWARF returns the debugging information of the executable file at path.
func openDWARF(path string) (*dwarf.Data, error) {
	switch runtime.GOOS {
	case "darwin", "ios":
		f, err := macho.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return f.DWARF()
	case "windows":
		f, err := pe.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return f.DWARF()
	default:
		f, err := elf.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return f.DWARF()
	}
}

// inlinedCall is a range of addresses that the code of an inlined function takes up.
type inlinedCall struct {
	lo, hi uint64
	// line is the line of the call in the function that the code is inlined into.
	line int
}

// inlinedCalls returns the address ranges of the outermost functions inlined into the function
// fn, sorted by address, and the entry address of fn.
func inlinedCalls(d *dwarf.Data, fn string) ([]inlinedCall, uint64, error) {
	r := d.Reader()
	for {
		e, err := r.Next()
		if err != nil {
			return nil, 0, err
		}
		if e == nil {
			return nil, 0, fmt.Errorf("no debugging information for %s", fn)
		}
		if e.Tag == dwarf.TagCompileUnit {
			continue
		}
		if e.Tag != dwarf.TagSubprogram || e.Val(dwarf.AttrName) != fn || !e.Children {
			r.SkipChildren()
			continue
		}
		entry, _ := e.Val(dwarf.AttrLowpc).(uint64)
		var calls []inlinedCall
		for depth := 1; depth > 0; {
			e, err := r.Next()
			if err != nil {
				return nil, 0, err
			}
			if e == nil {
				break
			}
			switch {
			case e.Tag == 0:
				depth--
			case e.Tag == dwarf.TagInlinedSubroutine:
				line, _ := e.Val(dwarf.AttrCallLine).(int64)
				ranges, err := d.Ranges(e)
				if err != nil {
					return nil, 0, err
				}
				for _, rg := range ranges {
					calls = append(calls, inlinedCall{
						lo:   rg[0],
						hi:   rg[1],
						line: int(line),
					})
				}
				// Functions inlined into this one are at the same line of fn.
				r.SkipChildren()
			case e.Children:
				depth++
			}
		}
		slices.SortFunc(calls, func(a, b inlinedCall) int {
			return cmp.Compare(a.lo, b.lo)
		})
		return calls, entry, nil
	}
}

// execLine returns the line of interp.go that the instruction in belongs to, outside every
// function inlined into its function, or 0. inlined is the result of inlinedCalls for its
// function.
func execLine(inlined []inlinedCall, in objdumpInstruction) int {
	i, _ := slices.BinarySearchFunc(inlined, in.addr, func(c inlinedCall, addr uint64) int {
		return cmp.Compare(c.lo, addr+1)
	})
	if i > 0 && in.addr < inlined[i-1].hi {
		return inlined[i-1].line
	}
	file, line, ok := strings.Cut(in.pos, ":")
	if !ok || file != "interp.go" {
		return 0
	}
	n, _ := strconv.Atoi(line)
	return n
}

// fastPath returns the body of (*agent).execFast.
func fastPath(f *ast.File) []ast.Stmt {
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "execFast" && fn.Recv != nil {
			return fn.Body.List
		}
	}
	return nil
}

type negatedValidateExecAllowEntry struct {
	file  string
	name  string
	match func(fn *ast.FuncDecl, label string, condStmt ast.Stmt) bool
}

// TestNoUnallowlistedNegatedValidateExec enforces that interpreter fast paths do not hide behind
// !validateExec (or validateExec == false) to bypass runtime validation. Only the explicit,
// documented frameless cross-frame call/new shortcuts (whose callee frames are stepped through
// under -tags=ekumavalidate) are allowlisted.
func TestNoUnallowlistedNegatedValidateExec(t *testing.T) {
	allowlist := []negatedValidateExecAllowEntry{
		{
			// Frameless leaf calls in (*agent).execFast skip pushing a callee frame; under
			// ekumavalidate, execution pushes the frame so the callee's instructions are checked.
			file: "interp.go",
			name: "execFast:LeafKind",
			match: func(fn *ast.FuncDecl, _ string, condStmt ast.Stmt) bool {
				if fn == nil || fn.Name.Name != "execFast" {
					return false
				}
				ifStmt, ok := condStmt.(*ast.IfStmt)
				if !ok || len(ifStmt.Body.List) != 1 {
					return false
				}
				inner, ok := ifStmt.Body.List[0].(*ast.IfStmt)
				return ok && astMentionsIdent(inner.Init, "LeafKind")
			},
		},
		{
			// Frameless SimpleCtor and ForwardCtor shortcuts in (*agent).exec construct instances
			// without stepping through the constructor body.
			file: "interp.go",
			name: "exec:SimpleCtor/ForwardCtor",
			match: func(fn *ast.FuncDecl, _ string, condStmt ast.Stmt) bool {
				if fn == nil || fn.Name.Name != "exec" {
					return false
				}
				ifStmt, ok := condStmt.(*ast.IfStmt)
				if !ok || len(ifStmt.Body.List) != 2 {
					return false
				}
				s0, ok0 := ifStmt.Body.List[0].(*ast.IfStmt)
				s1, ok1 := ifStmt.Body.List[1].(*ast.IfStmt)
				return ok0 && ok1 &&
					astMentionsIdent(s0.Init, "SimpleCtor") &&
					astMentionsIdent(s1.Init, "ForwardCtor")
			},
		},
		{
			// Frameless SimpleNewWrapper shortcut in (*agent).exec constructs SimpleCtor
			// instances directly without pushing/popping the wrapper frame.
			file: "interp.go",
			name: "exec:SimpleNewWrapper",
			match: func(fn *ast.FuncDecl, _ string, condStmt ast.Stmt) bool {
				if fn == nil || fn.Name.Name != "exec" {
					return false
				}
				ifStmt, ok := condStmt.(*ast.IfStmt)
				return ok && astMentionsIdent(ifStmt.Init, "SimpleNewWrapper")
			},
		},
		{
			// afterSimpleNew chains back-to-back OpNew / OpReturn after SimpleCtor or ForwardCtor
			// without returning through the main validated dispatch loop.
			file: "interp.go",
			name: "exec:afterSimpleNew",
			match: func(fn *ast.FuncDecl, label string, condStmt ast.Stmt) bool {
				if fn == nil || fn.Name.Name != "exec" || label != "afterSimpleNew" {
					return false
				}
				_, ok := condStmt.(*ast.ForStmt)
				return ok
			},
		},
	}

	hits := make([]int, len(allowlist))
	sources := []struct {
		name string
		src  string
	}{
		{name: "interp.go", src: interpSource},
		{name: "quietexec.go", src: quietExecSource},
	}

	for _, sf := range sources {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, sf.name, sf.src, 0)
		if err != nil {
			t.Fatal(err)
		}
		var (
			curFn      *ast.FuncDecl
			stmtLabels = map[ast.Stmt]string{}
		)
		ast.Inspect(f, func(n ast.Node) bool {
			if ls, ok := n.(*ast.LabeledStmt); ok {
				stmtLabels[ls.Stmt] = ls.Label.Name
			}
			return true
		})

		var walk func(n ast.Node, condOwner ast.Stmt)
		walk = func(n ast.Node, condOwner ast.Stmt) {
			if n == nil {
				return
			}
			switch node := n.(type) {
			case *ast.FuncDecl:
				prev := curFn
				curFn = node
				if node.Body != nil {
					for _, stmt := range node.Body.List {
						walk(stmt, nil)
					}
				}
				curFn = prev
				return
			case *ast.IfStmt:
				walk(node.Init, nil)
				walk(node.Cond, node)
				walk(node.Body, nil)
				walk(node.Else, nil)
				return
			case *ast.ForStmt:
				walk(node.Init, nil)
				walk(node.Cond, node)
				walk(node.Post, nil)
				walk(node.Body, nil)
				return
			case *ast.UnaryExpr:
				if isNegatedValidateExec(node) {
					checkNegatedValidateExec(t, fset, sf.name, node.Pos(), curFn, stmtLabels[condOwner], condOwner, allowlist, hits)
					return
				}
			case *ast.BinaryExpr:
				if isValidateExecFalseComparison(node) {
					checkNegatedValidateExec(t, fset, sf.name, node.Pos(), curFn, stmtLabels[condOwner], condOwner, allowlist, hits)
					return
				}
			}
			ast.Inspect(n, func(child ast.Node) bool {
				if child == n {
					return true
				}
				walk(child, condOwner)
				return false
			})
		}
		for _, d := range f.Decls {
			walk(d, nil)
		}
	}

	for i, entry := range allowlist {
		if hits[i] != 1 {
			t.Errorf("allowlist entry %s (%s): matched %d times, want 1", entry.name, entry.file, hits[i])
		}
	}
}

func checkNegatedValidateExec(
	t *testing.T,
	fset *token.FileSet,
	file string,
	pos token.Pos,
	fn *ast.FuncDecl,
	label string,
	condStmt ast.Stmt,
	allowlist []negatedValidateExecAllowEntry,
	hits []int,
) {
	t.Helper()
	for i, entry := range allowlist {
		if entry.file == file && entry.match(fn, label, condStmt) {
			hits[i]++
			return
		}
	}
	t.Errorf("%v: forbidden negated validateExec outside frameless cross-frame allowlist", fset.Position(pos))
}

func unwrapParens(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

func isValidateExecIdent(e ast.Expr) bool {
	id, ok := unwrapParens(e).(*ast.Ident)
	return ok && id.Name == "validateExec"
}

func isNegatedValidateExec(u *ast.UnaryExpr) bool {
	return u.Op == token.NOT && isValidateExecIdent(u.X)
}

func isValidateExecFalseComparison(b *ast.BinaryExpr) bool {
	if b.Op != token.EQL && b.Op != token.NEQ {
		return false
	}
	isBool := func(e ast.Expr, name string) bool {
		id, ok := unwrapParens(e).(*ast.Ident)
		return ok && id.Name == name
	}
	if b.Op == token.EQL {
		return isValidateExecIdent(b.X) && isBool(b.Y, "false") ||
			isBool(b.X, "false") && isValidateExecIdent(b.Y)
	}
	return isValidateExecIdent(b.X) && isBool(b.Y, "true") ||
		isBool(b.X, "true") && isValidateExecIdent(b.Y)
}

func astMentionsIdent(n ast.Node, name string) bool {
	if n == nil {
		return false
	}
	found := false
	ast.Inspect(n, func(x ast.Node) bool {
		if found {
			return false
		}
		if id, ok := x.(*ast.Ident); ok && id.Name == name {
			found = true
			return false
		}
		return true
	})
	return found
}
