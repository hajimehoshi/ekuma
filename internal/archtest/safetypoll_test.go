// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// nilPollAllowlist lists non-test terminal callers that intentionally pass nil to a poll func()
// parameter on provably bounded inputs, context-free public Go APIs, or test/conformance harnesses.
// Generic "unpolled convenience wrapper" entries are forbidden.
var nilPollAllowlist = map[string]string{
	"wtf8.DisplayUTF8":                               "bounded to maxDisplayBytes (1 KiB)",
	"bytecode.disassembler.position":                 "debug bytecode disassembler",
	"storage.Error.Error":                            "context-free public Go API (ScriptError.Error)",
	"storage.displayBigInt":                          "bounded to maxDisplayBigIntBits",
	"storage.IsCanonicalNumericString":               "bounded numeric property key string",
	"quiet.isWellFormedBounded":                      "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.findLiteral":                              "bounded to maxRegExpKernelBytes (64 KiB)",
	"engine.GoString":                                "context-free public Go API (Value.String)",
	"engine.HostStringText":                          "context-free public Go API (NewFunction, ValueOf)",
	"engine.ExecutionContext.linkShared":             "context-free public Go API (BindScript) must run to completion without throwing InterruptSignal outside enter",
	"engine.ExecutionContext.BindModule":             "context-free public Go API (BindModule) must run to completion without throwing InterruptSignal outside enter",
	"engine.ExecutionContext.trimShortString":        "bounded to shortstrings.MaxBytes (8 bytes)",
	"engine.forwardNotificationFromAgent":            "defer cleanup forwarding waiter notification during unwind",
	"engine.agent.Discard":                           "host-side agent teardown with no execution context",
	"temporal.SystemTimeZone":                        "bounded host time zone identifier",
	"temporal.CanonicalizeCalendar":                  "bounded to maxCalendarIDLen (32 bytes)",
	"ekuma.VM.SetLocale":                             "context-free public Go API (VM.SetLocale)",
	"intl/locale.parseReplacement":                   "bounded CLDR alias replacement entry",
	"intl/locale.lookupLikelySubtags":                "bounded CLDR likely-subtags entry",
	"intl/locale.newRegionalLocale":                  "bounded CLDR available locale without variants",
	"intl/locale.likelyIndex.add":                    "bounded CLDR available locale identifier",
	"intl/locale.likelyIndex.matchLanguage":          "bounded CLDR available locale prefix",
	"intl/locale.fromHost":                           "bounded host environment locale name",
	"intl/locale.parent":                             "bounded CLDR locale identifier",
	"intl/locale.regionOfSubdivision":                "bounded subdivision identifier",
	"intl/number.FromFloat":                          "bounded float decimal value",
	"storage.Object.shareShape":                      "FinishBuiltins realm initialization on bounded built-in shapes",
	"storage.ErrorData.stackStringUnpolled":          "context-free public Go API (Error.Error)",
	"intl/number.PluralFormatter.formatWithIdentity": "bounded plural number format",
	"intl/number.Formatter.exponentParts":            "bounded int exponent string",
	"intl/date.NewFormatter":                         "bounded resolved CLDR locale tag",
	"intl/date.NewStyleFormat":                       "bounded resolved CLDR locale tag",
	"intl/date.Formatter.signedNum":                  "bounded formatted date/time numeric field",
	"intl/date.Formatter.field":                      "bounded fractional second digits",
	"intl/date.dayPeriodRulesOf":                     "bounded resolved CLDR locale tag",
	"intl/date.makeGeneratorKey":                     "bounded resolved CLDR locale tag",
	"intl/date.newGenerator":                         "bounded resolved CLDR locale tag",
	"intl/date.parseLocale":                          "bounded resolved CLDR locale identifier",
	"intl/date.zoneFormatter.wrapGMT":                "bounded GMT offset string",
	"intl/duration.decimal":                          "bounded duration decimal value",
	"intl/duration.Formatter.formatNumeric":          "bounded duration numeric field",
	"intl/duration.Formatter.Format":                 "bounded duration numeric field",
	"intl/duration.Formatter.listParts":              "bounded duration fields (<= 10 units)",
	"builtin/intl.sortCollationTypes":                "bounded resolved CLDR available locale",
	"builtin/intl.calendarsOf":                       "bounded resolved CLDR available locale",
	"intl/collate.rootShiftedQuaternaries":           "used only by ICU conformance harness",
}

// packageLocalPollStepNames lists package-local polling helpers recognized by static
// polling checks. Every listed symbol must exist in the checked program.
var packageLocalPollStepNames = map[string]bool{
	"parser.parser.step":      true,
	"parser.parser.enter":     true,
	"compiler.compiler.step":  true,
	"intl/number.callPoll":    true,
	"numconv.callPoll":        true,
	"regexp.compiler.step":    true,
	"regexp.parser.step":      true,
	"regexp.Matcher.poll":     true,
	"datetime.scanner.step":   true,
	"ekuma.valueOfState.step": true,
}

// TestNoNilPoll checks that non-test code does not pass literal nil or poll.Func(nil) to a
// poll.Poller parameter unless explicitly allowlisted, preventing uninterruptible loops on large inputs.
func TestNoNilPoll(t *testing.T) {
	t.Parallel()
	for name, reason := range nilPollAllowlist {
		lower := strings.ToLower(reason)
		if strings.Contains(lower, "wrapper") || strings.Contains(lower, "convenience") {
			t.Errorf("nilPollAllowlist[%q] uses forbidden wrapper justification %q", name, reason)
		}
	}
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var pollerObj, pollFuncObj types.Object
		for _, p := range prog.pkgs {
			if p.path == modulePath+"/internal/poll" {
				pollerObj = p.pkg.Scope().Lookup("Poller")
				pollFuncObj = p.pkg.Scope().Lookup("Func")
				break
			}
		}
		if pollerObj == nil || pollFuncObj == nil {
			t.Fatal("poll.Poller or poll.Func not found")
		}
		isNilPollerExpr := func(p *checkedPackage, expr ast.Expr) bool {
			expr = ast.Unparen(expr)
			if p.info.Types[expr].IsNil() {
				return true
			}
			// Detect poll.Func(nil) typed-nil conversion.
			conv, ok := expr.(*ast.CallExpr)
			if !ok || len(conv.Args) != 1 || !p.info.Types[conv.Fun].IsType() {
				return false
			}
			named, ok := types.Unalias(p.info.TypeOf(conv.Fun)).(*types.Named)
			if !ok || named.Obj() != pollFuncObj {
				return false
			}
			return p.info.Types[ast.Unparen(conv.Args[0])].IsNil()
		}
		usedAllow := map[string]bool{}
		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					owner := shortOwner(&p, fn)
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						sig, ok := p.info.TypeOf(call.Fun).Underlying().(*types.Signature)
						if !ok || p.info.Types[call.Fun].IsType() {
							return true
						}
						for i := range min(sig.Params().Len(), len(call.Args)) {
							param := sig.Params().At(i)
							named, ok := types.Unalias(param.Type()).(*types.Named)
							if !ok || named.Obj() != pollerObj {
								continue
							}
							if isNilPollerExpr(&p, call.Args[i]) {
								if nilPollAllowlist[owner] != "" {
									usedAllow[owner] = true
								} else {
									t.Errorf("%v: %s passes nil to poll.Poller parameter", p.fset.Position(call.Args[i].Pos()), owner)
								}
							}
						}
						return true
					})
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(nilPollAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no nilPollAllowlist entry", name)
			}
		}
	})
}

// unpolledChainWalkAllowlist lists non-test functions whose loops access BoundFunc.Target,
// ProxyState.Target, Shape.Proto, or ExecutionContext.ProtoOf without directly invoking a
// polling method inside the loop body.
var unpolledChainWalkAllowlist = map[string]string{
	"engine.diagnosticFunctionName":              "bounded to limit = 1000 bytes of prefix",
	"engine.defaultHasInstanceCall.enterThrough": "replays already-polled bound targets and is bounded by maxNatives",
	"engine.agent.execFast":                      "bytecode fast path yields to exec on backedge interrupts and bounds inline OpInstanceof walk to poll.Interval",
	"storage.DiagnosticDataProperty":             "diagnostic lookup cannot panic with InterruptSignal; bounded to maxDiagnosticProtoDepth",
}

// TestChainWalkPolling checks that loops traversing BoundFunc.Target, ProxyState.Target,
// Shape.Proto, or ExecutionContext.ProtoOf invoke a cancellation polling method unless
// explicitly allowlisted with a documented bound.
func TestChainWalkPolling(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		chainTargets := map[types.Object]string{
			prog.field(t, "Shape", "proto"): "Shape.proto",
		}
		for _, name := range []string{
			"BoundFunc.Target",
			"ProxyState.Target",
			"Shape.Proto",
			"ExecutionContext.ProtoOf",
		} {
			for _, obj := range prog.function(t, name) {
				chainTargets[used(obj)] = name
			}
		}

		pollFuncs := map[types.Object]bool{}
		for _, name := range []string{
			"agent.Poll",
			"Poller.Poll",
			"agent.PollAt",
			"agent.PollStep",
			"Poller.PollAtIndex",
			"ExecutionContext.proxyEnter",
		} {
			for _, obj := range prog.function(t, name) {
				pollFuncs[used(obj)] = true
			}
		}
		for _, fn := range pollPacerMethods(t, prog) {
			pollFuncs[used(fn)] = true
		}

		usedAllow := map[string]bool{}
		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					owner := shortOwner(&p, fn)
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						var header []ast.Node
						var body *ast.BlockStmt
						switch loop := n.(type) {
						case *ast.ForStmt:
							header = []ast.Node{loop.Init, loop.Cond, loop.Post}
							body = loop.Body
						case *ast.RangeStmt:
							header = []ast.Node{loop.X}
							body = loop.Body
						default:
							return true
						}
						var walked string
						checkTarget := func(root ast.Node) {
							if root == nil || walked != "" {
								return
							}
							ast.Inspect(root, func(sub ast.Node) bool {
								if sub != root {
									switch sub.(type) {
									case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
										return false
									}
								}
								if id, ok := sub.(*ast.Ident); ok {
									if what := chainTargets[used(p.info.Uses[id])]; what != "" {
										walked = what
										return false
									}
								}
								return true
							})
						}
						for _, h := range header {
							checkTarget(h)
						}
						checkTarget(body)
						if walked == "" {
							return true
						}

						polled := false
						ast.Inspect(body, func(sub ast.Node) bool {
							if sub != body {
								switch sub.(type) {
								case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
									return false
								}
							}
							call, ok := sub.(*ast.CallExpr)
							if !ok {
								return true
							}
							var id *ast.Ident
							switch fun := ast.Unparen(call.Fun).(type) {
							case *ast.Ident:
								id = fun
							case *ast.SelectorExpr:
								id = fun.Sel
							}
							if id != nil && pollFuncs[used(p.info.Uses[id])] {
								polled = true
								return false
							}
							return true
						})
						if !polled {
							if unpolledChainWalkAllowlist[owner] != "" {
								usedAllow[owner] = true
							} else {
								t.Errorf("%v: %s loop accesses %s without polling", p.fset.Position(n.Pos()), owner, walked)
							}
						}
						return true
					})
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(unpolledChainWalkAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no unpolledChainWalkAllowlist entry", name)
			}
		}
	})
}

// recursivePollAllowlist lists non-test functions participating in recursive call cycles whose
// recursion depth is provably bounded without calling a cancellation poller.
var recursivePollAllowlist = map[string]string{
	"ekuma.VM.valueOfUnpolledRec":          "context-free ValueOf bounded by maxValueDepth and maxValueElements",
	"ekuma.VM.objectOfUnpolled":            "context-free ValueOf bounded by maxValueDepth and maxValueElements",
	"numconv.NumberToRadixString":          "recurses at most once for negative numbers (depth <= 2)",
	"bytecode.disassemble":                 "debug bytecode disassembler",
	"bytecode.validate":                    "internal bytecode validator bounded by function nesting depth",
	"storage.FuncProto.ClearShortcuts":     "bounded by compiled function nesting depth",
	"storage.newLargeClosureObject":        "recurses at most once when ncopied > 8 (depth <= 2)",
	"engine.ExecutionContext.invokeNative": "bounded by maxNatives call stack limit",
	"unorm.appendDecomposed":               "bounded by Unicode canonical/compatibility decomposition depth (<= 4)",
	"intl/collate.tailoringOf":             "bounded by CLDR locale parent inheritance chain depth (<= 5)",
	"intl/date.Formatter.name":             "recurses at most once falling back from standalone to format (depth <= 2)",
}

// TestRecursiveFunctionPolling builds the static direct call graph across all non-test functions
// in the module, finds all recursive strongly connected components (Tarjan's SCC), and verifies
// that each recursive SCC either polls for cancellation or is allowlisted with a documented bound.
func TestRecursiveFunctionPolling(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {

		pollFuncs := map[types.Object]bool{}
		for _, name := range []string{
			"agent.Poll",
			"Poller.Poll",
			"agent.PollAt",
			"agent.PollStep",
			"Poller.PollAtIndex",
			"ExecutionContext.proxyEnter",
		} {
			for _, obj := range prog.function(t, name) {
				pollFuncs[used(obj)] = true
			}
		}
		for _, fn := range pollPacerMethods(t, prog) {
			pollFuncs[used(fn)] = true
		}
		// Also recognize interface poll.Poller.Poll calls as polling.
		for _, p := range prog.pkgs {
			if p.path == modulePath+"/internal/poll" {
				if tn, ok := p.pkg.Scope().Lookup("Poller").(*types.TypeName); ok {
					if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
						for m := range iface.Methods() {
							if m.Name() == "Poll" {
								pollFuncs[used(m)] = true
							}
						}
					}
				}
				break
			}
		}
		seenPollNames := map[string]bool{}

		type funcNode struct {
			obj   *types.Func
			owner string
			pos   string
			polls bool
			calls []*types.Func
		}
		nodes := map[*types.Func]*funcNode{}
		var order []*types.Func

		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					owner := shortOwner(&p, fn)
					if packageLocalPollStepNames[owner] {
						pollFuncs[fobj] = true
						seenPollNames[owner] = true
					}
					nodes[fobj] = &funcNode{
						obj:   fobj,
						owner: owner,
						pos:   p.fset.Position(fn.Pos()).String(),
					}
					order = append(order, fobj)
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(packageLocalPollStepNames)) {
			if !seenPollNames[name] {
				t.Errorf("packageLocalPollStepNames[%q] does not match any symbol", name)
			}
		}

		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					nd := nodes[fobj]
					seenCall := map[*types.Func]bool{}
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						var id *ast.Ident
						switch fun := ast.Unparen(call.Fun).(type) {
						case *ast.Ident:
							id = fun
						case *ast.SelectorExpr:
							id = fun.Sel
						case *ast.IndexExpr:
							if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
								id = sel.Sel
							} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
								id = ident
							}
						case *ast.IndexListExpr:
							if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
								id = sel.Sel
							} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
								id = ident
							}
						}
						if id == nil {
							return true
						}
						obj := used(p.info.Uses[id])
						if pollFuncs[obj] {
							nd.polls = true
						}
						// Calling a func() parameter or field named poll counts as polling.
						if v, ok := obj.(*types.Var); ok && v.Name() == "poll" {
							if sig, ok := v.Type().Underlying().(*types.Signature); ok && sig.Params().Len() == 0 && sig.Results().Len() == 0 {
								nd.polls = true
							}
						}
						if callee, ok := obj.(*types.Func); ok && nodes[callee] != nil {
							if !seenCall[callee] {
								seenCall[callee] = true
								nd.calls = append(nd.calls, callee)
							}
						}
						return true
					})
				}
			}
		}

		// Tarjan's strongly connected components algorithm.
		var (
			index   = 1
			indices = map[*types.Func]int{}
			lowlink = map[*types.Func]int{}
			onStack = map[*types.Func]bool{}
			stack   []*types.Func
			sccs    [][]*types.Func
		)
		var strongConnect func(v *types.Func)
		strongConnect = func(v *types.Func) {
			indices[v] = index
			lowlink[v] = index
			index++
			stack = append(stack, v)
			onStack[v] = true
			for _, w := range nodes[v].calls {
				if indices[w] == 0 {
					strongConnect(w)
					if lowlink[w] < lowlink[v] {
						lowlink[v] = lowlink[w]
					}
				} else if onStack[w] {
					if indices[w] < lowlink[v] {
						lowlink[v] = indices[w]
					}
				}
			}
			if lowlink[v] == indices[v] {
				var scc []*types.Func
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					scc = append(scc, w)
					if w == v {
						break
					}
				}
				sccs = append(sccs, scc)
			}
		}
		for _, f := range order {
			if indices[f] == 0 {
				strongConnect(f)
			}
		}

		usedAllow := map[string]bool{}
		for _, scc := range sccs {
			isRecursive := len(scc) > 1
			if len(scc) == 1 {
				if slices.Contains(nodes[scc[0]].calls, scc[0]) {
					isRecursive = true
				}
			}
			if !isRecursive {
				continue
			}
			// Check if any function in the SCC polls directly or calls a non-SCC helper that polls?
			// Keep it strict: at least one function in the SCC invokes a polling mechanism directly
			// (or calls a direct 1-hop helper that polls).
			polled := false
			for _, f := range scc {
				if nodes[f].polls {
					polled = true
					break
				}
			}
			if polled {
				continue
			}
			allAllowed := true
			for _, f := range scc {
				owner := nodes[f].owner
				if recursivePollAllowlist[owner] != "" {
					usedAllow[owner] = true
				} else {
					allAllowed = false
				}
			}
			if !allAllowed {
				var names []string
				for _, f := range scc {
					names = append(names, nodes[f].owner)
				}
				slices.Sort(names)
				t.Errorf("%s: unpolled recursive SCC: %s", nodes[scc[0]].pos, strings.Join(names, ", "))
			}
		}
		for _, name := range slices.Sorted(maps.Keys(recursivePollAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no recursivePollAllowlist entry", name)
			}
		}
	})
}

// verifiedBoundedRecursion lists non-test functions participating in synchronous recursive call
// cycles (not cut by a recursion-depth guard) whose Go call-stack depth has a verified bound
// (constant <= k, O(log N) halving, or AST/function depth bounded by maxDepth, never maxLinks).
var verifiedBoundedRecursion = map[string]string{
	// internal/numconv
	"numconv.mulAbs":              "divide-and-conquer Karatsuba halving operand length (O(log N) <= 32)",
	"numconv.parseBigDigits":      "divide-and-conquer base conversion halving digit count (O(log N) <= 32)",
	"numconv.approxReciprocal":    "divide-and-conquer reciprocal halving precision (O(log N) <= 32)",
	"numconv.formatBigDigits":     "divide-and-conquer base conversion halving digit count (O(log N) <= 32)",
	"numconv.NumberToRadixString": "recurses at most once for negative numbers (depth <= 2)",

	// internal/bytecode
	"bytecode.disassemble": "bounded by compiled function nesting depth (<= parser maxDepth)",
	"bytecode.validate":    "bounded by compiled function nesting depth (<= parser maxDepth)",

	// internal/regexp
	"regexp.compiler.singleChar":      "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.width":           "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.node":            "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.repeat":          "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.seq":             "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.anchoredAtStart": "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.first":           "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.appendSeq":       "bounded by RegExp AST depth (<= regexp parser maxDepth)",

	// internal/storage
	"storage.FuncProto.ClearShortcuts": "bounded by compiled function nesting depth (<= parser maxDepth)",
	"storage.newLargeClosureObject":    "recurses at most once when ncopied > 8 (depth <= 2)",

	// internal/parser (post-parse walks and fixed-precedence climbing)
	"parser.parser.parseBinary":         "precedence climbing bounded by fixed operator precedence levels (<= 12)",
	"parser.parser.appendTargetNames":   "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.declarePattern":      "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.checkBindingPattern": "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.toElement":           "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.toPattern":           "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.hasExpression":       "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.addPatternExports":   "bounded by destructuring pattern nesting depth (<= parser maxDepth)",

	// internal/compiler (iteratively unrolls BinaryExpr, LogicalExpr, and postfix maxLinks chains)
	"compiler.compiler.walk":               "iteratively unrolls BinaryExpr, LogicalExpr, and postfix chains; remaining depth <= parser maxDepth",
	"compiler.compiler.walkPostfix":        "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.compiler.stringValued":       "iteratively unrolls BinaryExpr chains; recurses only on CondExpr (<= parser maxDepth)",
	"compiler.compiler.patternNamesBudget": "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"compiler.compiler.patternHasExpr":     "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"compiler.fn.pure":                     "recurses only on UnaryExpr (<= parser maxDepth)",
	"compiler.fn.inert":                    "recurses only on UnaryExpr (<= parser maxDepth)",
	"compiler.fn.singleWrite":              "recurses only on SequenceExpr and CondExpr (<= parser maxDepth)",
	"compiler.fn.resolveSym":               "walks enclosing function scopes (<= parser maxDepth)",
	"compiler.fn.markTails":                "recurses only on CondExpr, LogicalExpr.Right, and SequenceExpr (<= parser maxDepth)",
	"compiler.fn.loopInvertible":           "iterates on left spine; recurses only on OpOr right operand (<= parser maxDepth)",
	"compiler.compiler.compileFunction":    "iteratively unrolls binary/logical/postfix chains; remaining AST/function depth <= parser maxDepth",
	"compiler.fn.arrayLit":                 "bounded by parser maxDepth",
	"compiler.fn.arrayPattern":             "bounded by parser maxDepth",
	"compiler.fn.assign":                   "bounded by parser maxDepth",
	"compiler.fn.assignLocal":              "bounded by parser maxDepth",
	"compiler.fn.assignTarget":             "bounded by parser maxDepth",
	"compiler.fn.assignTargetBefore":       "bounded by parser maxDepth",
	"compiler.fn.binary":                   "iteratively unrolls BinaryExpr chains; remaining depth <= parser maxDepth",
	"compiler.fn.binaryChain":              "iteratively unrolls BinaryExpr chains; remaining depth <= parser maxDepth",
	"compiler.fn.bindLoopVar":              "bounded by parser maxDepth",
	"compiler.fn.bindingOperand":           "bounded by parser maxDepth",
	"compiler.fn.block":                    "bounded by parser maxDepth",
	"compiler.fn.call":                     "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.fn.callReference":            "bounded by parser maxDepth",
	"compiler.fn.callSingle":               "bounded by parser maxDepth",
	"compiler.fn.callStep":                 "bounded by parser maxDepth",
	"compiler.fn.callTarget":               "bounded by parser maxDepth",
	"compiler.fn.chainedStore":             "bounded by parser maxDepth",
	"compiler.fn.class":                    "bounded by parser maxDepth",
	"compiler.fn.closure":                  "bounded by parser maxDepth",
	"compiler.fn.concatPart":               "bounded by parser maxDepth",
	"compiler.fn.condNew":                  "bounded by parser maxDepth",
	"compiler.fn.declareLexical":           "bounded by parser maxDepth",
	"compiler.fn.decoratedMembers":         "bounded by parser maxDepth",
	"compiler.fn.decorator":                "bounded by parser maxDepth",
	"compiler.fn.delete":                   "bounded by parser maxDepth",
	"compiler.fn.destructure":              "bounded by parser maxDepth",
	"compiler.fn.effect":                   "bounded by parser maxDepth",
	"compiler.fn.elementRef":               "bounded by parser maxDepth",
	"compiler.fn.emitStringGrowth":         "bounded by parser maxDepth",
	"compiler.fn.enterScope":               "bounded by parser maxDepth",
	"compiler.fn.exportDefault":            "bounded by parser maxDepth",
	"compiler.fn.expr":                     "bounded by parser maxDepth",
	"compiler.fn.exprInto":                 "bounded by parser maxDepth",
	"compiler.fn.exprNew":                  "bounded by parser maxDepth",
	"compiler.fn.fieldInit":                "bounded by parser maxDepth",
	"compiler.fn.fieldValue":               "bounded by parser maxDepth",
	"compiler.fn.finishCall":               "bounded by parser maxDepth",
	"compiler.fn.finishTaggedTemplate":     "bounded by parser maxDepth",
	"compiler.fn.forAwaitOf":               "bounded by parser maxDepth",
	"compiler.fn.forIn":                    "bounded by parser maxDepth",
	"compiler.fn.forLoop":                  "bounded by parser maxDepth",
	"compiler.fn.forOf":                    "bounded by parser maxDepth",
	"compiler.fn.forStmt":                  "bounded by parser maxDepth",
	"compiler.fn.heldOperand":              "bounded by parser maxDepth",
	"compiler.fn.immediateOperand":         "bounded by parser maxDepth",
	"compiler.fn.importCall":               "bounded by parser maxDepth",
	"compiler.fn.jumpIfFalse":              "bounded by parser maxDepth",
	"compiler.fn.jumpIfTrue":               "bounded by parser maxDepth",
	"compiler.fn.literalJump":              "bounded by parser maxDepth",
	"compiler.fn.literalLoop":              "bounded by parser maxDepth",
	"compiler.fn.logical":                  "iteratively unrolls LogicalExpr chains; remaining depth <= parser maxDepth",
	"compiler.fn.loopBack":                 "bounded by parser maxDepth",
	"compiler.fn.loopBackOver":             "bounded by parser maxDepth",
	"compiler.fn.loopBody":                 "bounded by parser maxDepth",
	"compiler.fn.loopEnd":                  "bounded by parser maxDepth",
	"compiler.fn.loopStart":                "bounded by parser maxDepth",
	"compiler.fn.maybeNamed":               "bounded by parser maxDepth",
	"compiler.fn.member":                   "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.fn.memberSingle":             "bounded by parser maxDepth",
	"compiler.fn.memberStep":               "bounded by parser maxDepth",
	"compiler.fn.method":                   "bounded by parser maxDepth",
	"compiler.fn.methodProperty":           "bounded by parser maxDepth",
	"compiler.fn.methodReference":          "bounded by parser maxDepth",
	"compiler.fn.named":                    "bounded by parser maxDepth",
	"compiler.fn.namedByKey":               "bounded by parser maxDepth",
	"compiler.fn.newExpr":                  "bounded by parser maxDepth",
	"compiler.fn.objectLit":                "bounded by parser maxDepth",
	"compiler.fn.objectLitFused":           "bounded by parser maxDepth",
	"compiler.fn.objectLitIn":              "bounded by parser maxDepth",
	"compiler.fn.objectPattern":            "bounded by parser maxDepth",
	"compiler.fn.operandBefore":            "bounded by parser maxDepth",
	"compiler.fn.optionalChain":            "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.fn.postfixChain":             "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.fn.propertyKey":              "bounded by parser maxDepth",
	"compiler.fn.sourceOperand":            "bounded by parser maxDepth",
	"compiler.fn.spreadArgs":               "bounded by parser maxDepth",
	"compiler.fn.stmt":                     "bounded by parser maxDepth",
	"compiler.fn.stmts":                    "bounded by parser maxDepth",
	"compiler.fn.storeElement":             "bounded by parser maxDepth",
	"compiler.fn.stringChain":              "iteratively unrolls BinaryExpr chains; remaining depth <= parser maxDepth",
	"compiler.fn.superCall":                "bounded by parser maxDepth",
	"compiler.fn.switchStmt":               "bounded by parser maxDepth",
	"compiler.fn.taggedTemplate":           "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.fn.taggedTemplateSingle":     "bounded by parser maxDepth",
	"compiler.fn.taggedTemplateStep":       "bounded by parser maxDepth",
	"compiler.fn.target":                   "bounded by parser maxDepth",
	"compiler.fn.targetBefore":             "bounded by parser maxDepth",
	"compiler.fn.template":                 "bounded by parser maxDepth",
	"compiler.fn.try":                      "bounded by parser maxDepth",
	"compiler.fn.unary":                    "bounded by parser maxDepth",
	"compiler.fn.update":                   "bounded by parser maxDepth",
	"compiler.fn.varDecl":                  "bounded by parser maxDepth",
	"compiler.fn.yield":                    "bounded by parser maxDepth",
	"compiler.fn.yieldDelegate":            "bounded by parser maxDepth",

	// internal/engine
	"engine.ExecutionContext.ToNumber":                "recurses at most once after ToPrimitive returns a primitive (depth <= 2)",
	"engine.ExecutionContext.ToStringValue":           "recurses at most once after ToPrimitive returns a primitive (depth <= 2)",
	"engine.ExecutionContext.toStringValue":           "recurses at most once after ToPrimitive returns a primitive (depth <= 2)",
	"engine.ExecutionContext.defineMappedArgument":    "recurses at most once after updating mapped argument (depth <= 2)",
	"engine.ExecutionContext.defineOwnProperty":       "recurses at most once via defineMappedArgument (depth <= 2)",
	"engine.ExecutionContext.concat":                  "recurses at most once via concatReversed (depth <= 2)",
	"engine.ExecutionContext.concatReversed":          "recurses at most once via concat (depth <= 2)",
	"engine.ExecutionContext.ConcatStrings":           "recurses at most once via concatReversedStrings (depth <= 2)",
	"engine.ExecutionContext.concatReversedStrings":   "recurses at most once via ConcatStrings (depth <= 2)",
	"engine.ExecutionContext.linkFunc":                "bounded by compiled function nesting depth (<= parser maxDepth)",
	"engine.ExecutionContext.OrdinaryHasInstance":     "delegates at most once to instanceOf before iterative bound unroll or pushNative (depth <= 2)",
	"engine.ExecutionContext.instanceOf":              "delegates to iterative defaultHasInstanceCall.run or guarded Call (depth <= 2)",
	"engine.defaultHasInstanceCall.run":               "unrolls bound chains iteratively and calls enterThrough (pushNative) before recursing",
	"engine.ExecutionContext.getIterator":             "recurses at most once from async=true to async=false (depth <= 2)",
	"engine.ExecutionContext.getGlobal":               "recurses at most once after materializing a pending built-in global (depth <= 2)",
	"engine.ExecutionContext.GetMethod":               "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.GetOwnProperty":          "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.GetV":                    "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.OrdinaryToPrimitive":     "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ResolveCapability":       "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ToPrimitive":             "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ToPropertyKey":           "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ToString":                "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.Module.getDeferredNamespace":              "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.evaluateModule":          "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.evaluateModuleSync":      "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.getNamed":                "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.getOwnProperty":          "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.getProp":                 "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.innerModuleEvaluation":   "iterative DFS using explicit frame stack; resolves top-level capabilities with Undefined",
	"engine.Module.getNamespace":                      "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceExports":        "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceGet":            "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceGetOwnProperty": "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceBindingValue":   "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.Module.newNamespace":                      "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.resolvePromise":          "false-positive static cycle through ResolveCapability(Undefined); only reads .then on objects",
	"engine.moduleSCC.resolve":                        "resolves top-level capability with Undefined (never reads .then)",

	"engine.ExecutionContext.asyncModuleExecutionFulfilled": "iterative ancestor traversal resolves capabilities with Undefined and calls module bodies through guarded Call",

	// internal/unorm
	"unorm.appendDecomposed": "bounded by Unicode canonical/compatibility decomposition depth (<= 4)",

	// internal/builtin
	"builtin.mergeSortBuf": "top-down merge sort halving slice length (O(log N) <= 32)",

	// internal/intl/...
	"intl/collate.tailoringOf": "bounded by CLDR locale parent inheritance chain depth (<= 5)",
	"intl/date.Formatter.name": "recurses at most once falling back from standalone to format (depth <= 2)",
}

// TestRecursiveFunctionDepthBound checks that every synchronous recursive strongly connected
// component across non-test runtime packages either passes through an explicit recursion-depth
// guard or is listed in verifiedBoundedRecursion with a documented Go-stack depth bound.
func TestRecursiveFunctionDepthBound(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {

		// Functions that directly enforce an explicit recursion-depth counter on entry.
		depthGuardBoundary := map[string]bool{
			"engine.ExecutionContext.runFrame":     true,
			"engine.ExecutionContext.invokeNative": true,
			"json.reviver.internalize":             true,
		}
		// Leaf depth-guard helpers whose direct callers enforce the counter before recursing.
		depthGuardHelpers := map[string]bool{
			"parser.parser.enter":                true,
			"regexp.parser.enter":                true,
			"engine.agent.pushFrame":             true,
			"engine.ExecutionContext.pushNative": true,
			"engine.ExecutionContext.proxyEnter": true,
			"engine.generator.resume":            true,
			"json.writer.enter":                  true,
			"ekuma.VM.enterContainer":            true,
			"ekuma.VM.enterContainerUnpolled":    true,
		}
		// Async job-queuing sinks whose callback arguments run in a later job, not on the current Go stack.
		asyncCallbackSinks := map[string]bool{
			"engine.ExecutionContext.Await":          true,
			"engine.ExecutionContext.QueueMicrotask": true,
		}

		type funcNode struct {
			obj     *types.Func
			owner   string
			pos     string
			guarded bool
			calls   []*types.Func
		}
		nodes := map[*types.Func]*funcNode{}
		helperObjs := map[*types.Func]bool{}
		asyncSinkObjs := map[*types.Func]bool{}
		seenBoundary := map[string]bool{}
		seenHelpers := map[string]bool{}
		seenAsyncSinks := map[string]bool{}
		var order []*types.Func

		for _, p := range prog.pkgs {
			if !isRuntimeModulePkg(p.path) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					owner := shortOwner(&p, fn)
					if depthGuardBoundary[owner] {
						seenBoundary[owner] = true
					}
					if depthGuardHelpers[owner] {
						helperObjs[fobj] = true
						seenHelpers[owner] = true
					}
					if asyncCallbackSinks[owner] {
						asyncSinkObjs[fobj] = true
						seenAsyncSinks[owner] = true
					}
					nodes[fobj] = &funcNode{
						obj:     fobj,
						owner:   owner,
						pos:     p.fset.Position(fn.Pos()).String(),
						guarded: depthGuardBoundary[owner],
					}
					order = append(order, fobj)
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(depthGuardBoundary)) {
			if !seenBoundary[name] {
				t.Errorf("depthGuardBoundary entry %s not found", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(depthGuardHelpers)) {
			if !seenHelpers[name] {
				t.Errorf("depthGuardHelpers entry %s not found", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(asyncCallbackSinks)) {
			if !seenAsyncSinks[name] {
				t.Errorf("asyncCallbackSinks entry %s not found", name)
			}
		}

		for _, p := range prog.pkgs {
			if !isRuntimeModulePkg(p.path) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					nd := nodes[fobj]
					seenCall := map[*types.Func]bool{}
					var inspectNode func(root ast.Node)
					inspectNode = func(root ast.Node) {
						ast.Inspect(root, func(n ast.Node) bool {
							call, ok := n.(*ast.CallExpr)
							if !ok {
								return true
							}
							var id *ast.Ident
							switch fun := ast.Unparen(call.Fun).(type) {
							case *ast.Ident:
								id = fun
							case *ast.SelectorExpr:
								id = fun.Sel
							case *ast.IndexExpr:
								if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
									id = sel.Sel
								} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
									id = ident
								}
							case *ast.IndexListExpr:
								if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
									id = sel.Sel
								} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
									id = ident
								}
							}
							if id == nil {
								return true
							}
							callee, ok := used(p.info.Uses[id]).(*types.Func)
							if !ok {
								return true
							}
							if helperObjs[callee] {
								nd.guarded = true
							}
							if nodes[callee] != nil && !seenCall[callee] {
								seenCall[callee] = true
								nd.calls = append(nd.calls, callee)
							}
							if asyncSinkObjs[callee] {
								inspectNode(call.Fun)
								for _, arg := range call.Args {
									if _, isLit := ast.Unparen(arg).(*ast.FuncLit); !isLit {
										inspectNode(arg)
									}
								}
								return false
							}
							return true
						})
					}
					inspectNode(fn.Body)
				}
			}
		}

		// Tarjan's SCC on the subgraph excluding depth-guarded boundary functions.
		var (
			index   = 1
			indices = map[*types.Func]int{}
			lowlink = map[*types.Func]int{}
			onStack = map[*types.Func]bool{}
			stack   []*types.Func
			sccs    [][]*types.Func
		)
		var strongConnect func(v *types.Func)
		strongConnect = func(v *types.Func) {
			indices[v] = index
			lowlink[v] = index
			index++
			stack = append(stack, v)
			onStack[v] = true
			for _, w := range nodes[v].calls {
				if nodes[w].guarded {
					continue
				}
				if indices[w] == 0 {
					strongConnect(w)
					if lowlink[w] < lowlink[v] {
						lowlink[v] = lowlink[w]
					}
				} else if onStack[w] {
					if indices[w] < lowlink[v] {
						lowlink[v] = indices[w]
					}
				}
			}
			if lowlink[v] == indices[v] {
				var scc []*types.Func
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					scc = append(scc, w)
					if w == v {
						break
					}
				}
				sccs = append(sccs, scc)
			}
		}
		for _, f := range order {
			if nodes[f].guarded {
				continue
			}
			if indices[f] == 0 {
				strongConnect(f)
			}
		}

		usedAllow := map[string]bool{}
		for _, scc := range sccs {
			isRecursive := len(scc) > 1
			if len(scc) == 1 && slices.Contains(nodes[scc[0]].calls, scc[0]) {
				isRecursive = true
			}
			if !isRecursive {
				continue
			}
			var unallowed []string
			for _, f := range scc {
				owner := nodes[f].owner
				if verifiedBoundedRecursion[owner] != "" {
					usedAllow[owner] = true
				} else {
					unallowed = append(unallowed, owner)
				}
			}
			if len(unallowed) > 0 {
				slices.Sort(unallowed)
				t.Errorf("%s: unverified recursive SCC (not cut by a depth guard): %s", nodes[scc[0]].pos, strings.Join(unallowed, ", "))
			}
		}
		for _, name := range slices.Sorted(maps.Keys(verifiedBoundedRecursion)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no verifiedBoundedRecursion entry", name)
			}
		}
	})
}

// TestContextFreeAPINoPoll proves via static call-graph reachability that exported ekuma
// functions and methods without a context.Context parameter cannot synchronously poll for
// cancellation, throw a JavaScript exception, or enter JavaScript execution.
func TestContextFreeAPINoPoll(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {

		pkgByPath := map[string]*checkedPackage{}
		for i := range prog.pkgs {
			pkgByPath[prog.pkgs[i].path] = &prog.pkgs[i]
		}

		lookupPkgFunc := func(relPkg, name string) *types.Func {
			p := pkgByPath[modulePath+"/"+relPkg]
			if p == nil {
				t.Fatalf("package %s not found", relPkg)
			}
			fn, ok := p.pkg.Scope().Lookup(name).(*types.Func)
			if !ok {
				t.Fatalf("%s.%s not found", relPkg, name)
			}
			return fn.Origin()
		}

		var pollerIfaceObj types.Object
		var pollerPollMethod *types.Func
		if pp := pkgByPath[modulePath+"/internal/poll"]; pp != nil {
			if tn, ok := pp.pkg.Scope().Lookup("Poller").(*types.TypeName); ok {
				pollerIfaceObj = tn
				if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
					for m := range iface.Methods() {
						if m.Name() == "Poll" {
							pollerPollMethod = m.Origin()
						}
					}
				}
			}
		}

		// ResumeInterruption propagates an already raised signal without observing pending requests.
		forbiddenNames := []string{
			"Poller.Poll",
			"Poller.PollAtIndex",
			"Poller.Raise",
			"agent.Poll",
			"agent.PollAt",
			"agent.PollStep",
			"agent.Throw",
			"ExecutionContext.runFrame",
			"ExecutionContext.callNative",
			"ExecutionContext.invokeNative",
			"agent.exec",
			"agent.execFast",
			"agent.InitLazyObject",
		}
		forbidden := map[*types.Func]string{}
		for _, name := range forbiddenNames {
			for _, obj := range prog.function(t, name) {
				if fn, ok := used(obj).(*types.Func); ok {
					forbidden[fn] = name
				}
			}
		}

		storedCallbackSinkNames := []string{
			"agent.SetClock",
			"agent.SetHostUnhandledRejection",
			"agent.SetHostLoadImportedModule",
			"agent.SetHostGetImportMetaProperties",
			"ExecutionContext.SetJSONParser",
		}
		storedCallbackSinks := map[*types.Func]string{}
		for _, name := range storedCallbackSinkNames {
			for _, obj := range prog.function(t, name) {
				if fn, ok := used(obj).(*types.Func); ok {
					storedCallbackSinks[fn] = name
				}
			}
		}

		isContextParam := func(typ types.Type) bool {
			named, ok := types.Unalias(typ).(*types.Named)
			return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "context" && named.Obj().Name() == "Context"
		}

		type funcNode struct {
			obj   *types.Func
			owner string
			calls []*types.Func
			seen  map[*types.Func]bool
		}
		nodes := map[*types.Func]*funcNode{}
		addEdge := func(from *funcNode, to *types.Func) {
			if to == nil || from.seen[to] {
				return
			}
			from.seen[to] = true
			from.calls = append(from.calls, to)
		}

		var concreteTypes []types.Type
		var roots []*types.Func

		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				filename := p.fset.Position(file.Pos()).Filename
				if p.isValidationFile(file) || strings.HasSuffix(filename, "_test.go") {
					continue
				}
				for _, decl := range file.Decls {
					switch d := decl.(type) {
					case *ast.GenDecl:
						for _, spec := range d.Specs {
							ts, ok := spec.(*ast.TypeSpec)
							if !ok {
								continue
							}
							tn, ok := p.info.Defs[ts.Name].(*types.TypeName)
							if !ok {
								continue
							}
							if _, isIface := tn.Type().Underlying().(*types.Interface); !isIface {
								concreteTypes = append(concreteTypes, tn.Type())
							}
						}
					case *ast.FuncDecl:
						if d.Body == nil {
							continue
						}
						fobj, ok := p.info.Defs[d.Name].(*types.Func)
						if !ok {
							continue
						}
						fobj = fobj.Origin()
						owner := shortOwner(p, d)
						nodes[fobj] = &funcNode{
							obj:   fobj,
							owner: owner,
							seen:  map[*types.Func]bool{},
						}
						if p.path == modulePath && ast.IsExported(d.Name.Name) {
							sig := fobj.Signature()
							exportedRoot := true
							if recv := sig.Recv(); recv != nil {
								if nt := namedType(recv.Type()); nt == nil || !ast.IsExported(nt.Obj().Name()) {
									exportedRoot = false
								}
							}
							if exportedRoot {
								hasCtx := false
								for v := range sig.Params().Variables() {
									if isContextParam(v.Type()) {
										hasCtx = true
										break
									}
								}
								if !hasCtx {
									roots = append(roots, fobj)
								}
							}
						}
					}
				}
			}
		}

		if len(roots) < 50 {
			t.Fatalf("discovered only %d context-free ekuma roots, want >= 50", len(roots))
		}

		ifaceImplCache := map[*types.Func][]*types.Func{}
		ifaceImpls := func(m *types.Func) []*types.Func {
			if impls, ok := ifaceImplCache[m]; ok {
				return impls
			}
			recv := m.Signature().Recv()
			if recv == nil {
				ifaceImplCache[m] = nil
				return nil
			}
			iface, ok := recv.Type().Underlying().(*types.Interface)
			if !ok {
				ifaceImplCache[m] = nil
				return nil
			}
			var impls []*types.Func
			seenImpl := map[*types.Func]bool{}
			addCandidate := func(t types.Type) {
				if !types.Implements(t, iface) {
					return
				}
				obj, _, _ := types.LookupFieldOrMethod(t, false, m.Pkg(), m.Name())
				fn, ok := used(obj).(*types.Func)
				if !ok || nodes[fn] == nil || seenImpl[fn] {
					return
				}
				seenImpl[fn] = true
				impls = append(impls, fn)
			}
			for _, ct := range concreteTypes {
				addCandidate(ct)
				addCandidate(types.NewPointer(ct))
			}
			ifaceImplCache[m] = impls
			return impls
		}

		calleeIdent := func(expr ast.Expr) *ast.Ident {
			switch fun := ast.Unparen(expr).(type) {
			case *ast.Ident:
				return fun
			case *ast.SelectorExpr:
				return fun.Sel
			case *ast.IndexExpr:
				switch x := ast.Unparen(fun.X).(type) {
				case *ast.Ident:
					return x
				case *ast.SelectorExpr:
					return x.Sel
				}
			case *ast.IndexListExpr:
				switch x := ast.Unparen(fun.X).(type) {
				case *ast.Ident:
					return x
				case *ast.SelectorExpr:
					return x.Sel
				}
			}
			return nil
		}

		usedStoredSinks := map[string]bool{}

		isPollerIface := func(t types.Type) bool {
			if pollerIfaceObj == nil || t == nil {
				return false
			}
			named, ok := types.Unalias(t).(*types.Named)
			return ok && named.Obj() == pollerIfaceObj
		}

		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				filename := p.fset.Position(file.Pos()).Filename
				if p.isValidationFile(file) || strings.HasSuffix(filename, "_test.go") {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					nd := nodes[fobj.Origin()]
					if nd == nil {
						continue
					}
					addPollerType := func(t types.Type) {
						if t == nil || isPollerIface(t) {
							return
						}
						if obj, _, _ := types.LookupFieldOrMethod(t, true, p.pkg, "Poll"); obj != nil {
							if fn, ok := used(obj).(*types.Func); ok && fn != pollerPollMethod {
								addEdge(nd, fn)
							}
						}
					}
					addPollerExpr := func(expr ast.Expr) {
						if expr == nil {
							return
						}
						tv := p.info.Types[expr]
						if tv.IsNil() || tv.Type == nil {
							return
						}
						addPollerType(tv.Type)
					}
					var walk func(node ast.Node, curSig *types.Signature)
					walk = func(node ast.Node, curSig *types.Signature) {
						ast.Inspect(node, func(n ast.Node) bool {
							switch n := n.(type) {
							case *ast.FuncLit:
								sig, _ := p.info.TypeOf(n).Underlying().(*types.Signature)
								walk(n.Body, sig)
								return false
							case *ast.CallExpr:
								if id := calleeIdent(n.Fun); id != nil {
									if callee, ok := used(p.info.Uses[id]).(*types.Func); ok {
										if sinkName := storedCallbackSinks[callee]; sinkName != "" {
											usedStoredSinks[sinkName] = true
											addEdge(nd, callee)
											// Inspect the receiver/callee expression but skip stored callback arguments.
											walk(n.Fun, curSig)
											return false
										}
									}
								}
								// Widening a concrete non-nil value to poll.Poller (via conversion or call argument)
								// can invoke its Poll method.
								if pollerIfaceObj != nil {
									if p.info.Types[n.Fun].IsType() {
										if isPollerIface(p.info.TypeOf(n.Fun)) && len(n.Args) == 1 {
											addPollerExpr(n.Args[0])
										}
									} else if sig, ok := p.info.TypeOf(n.Fun).Underlying().(*types.Signature); ok {
										params := sig.Params()
										if len(n.Args) == 1 && params.Len() > 1 {
											if tup, ok := p.info.TypeOf(n.Args[0]).(*types.Tuple); ok {
												for idx := range min(params.Len(), tup.Len()) {
													if isPollerIface(params.At(idx).Type()) {
														addPollerType(tup.At(idx).Type())
													}
												}
											}
										} else {
											for idx, arg := range n.Args {
												var pt types.Type
												if sig.Variadic() && idx >= params.Len()-1 {
													if sl, ok := params.At(params.Len() - 1).Type().(*types.Slice); ok {
														pt = sl.Elem()
													}
												} else if idx < params.Len() {
													pt = params.At(idx).Type()
												}
												if isPollerIface(pt) {
													addPollerExpr(arg)
												}
											}
										}
									}
								}
							case *ast.AssignStmt:
								if pollerIfaceObj != nil {
									if len(n.Lhs) == len(n.Rhs) {
										for idx := range n.Lhs {
											if isPollerIface(p.info.TypeOf(n.Lhs[idx])) {
												addPollerExpr(n.Rhs[idx])
											}
										}
									} else if len(n.Rhs) == 1 {
										if tup, ok := p.info.TypeOf(n.Rhs[0]).(*types.Tuple); ok {
											for idx := range min(len(n.Lhs), tup.Len()) {
												if isPollerIface(p.info.TypeOf(n.Lhs[idx])) {
													addPollerType(tup.At(idx).Type())
												}
											}
										}
									}
								}
							case *ast.ValueSpec:
								if pollerIfaceObj != nil && n.Type != nil && isPollerIface(p.info.TypeOf(n.Type)) {
									if len(n.Names) == len(n.Values) {
										for _, val := range n.Values {
											addPollerExpr(val)
										}
									} else if len(n.Values) == 1 {
										if tup, ok := p.info.TypeOf(n.Values[0]).(*types.Tuple); ok {
											for idx := range min(len(n.Names), tup.Len()) {
												addPollerType(tup.At(idx).Type())
											}
										}
									}
								}
							case *ast.ReturnStmt:
								if pollerIfaceObj != nil && curSig != nil {
									res := curSig.Results()
									if len(n.Results) == res.Len() {
										for idx, expr := range n.Results {
											if isPollerIface(res.At(idx).Type()) {
												addPollerExpr(expr)
											}
										}
									} else if len(n.Results) == 1 && res.Len() > 1 {
										if tup, ok := p.info.TypeOf(n.Results[0]).(*types.Tuple); ok {
											for idx := range min(res.Len(), tup.Len()) {
												if isPollerIface(res.At(idx).Type()) {
													addPollerType(tup.At(idx).Type())
												}
											}
										}
									}
								}
							case *ast.CompositeLit:
								if pollerIfaceObj != nil {
									if typ := p.info.TypeOf(n); typ != nil {
										switch ut := typ.Underlying().(type) {
										case *types.Struct:
											for idx, elt := range n.Elts {
												if kv, ok := elt.(*ast.KeyValueExpr); ok {
													if isPollerIface(p.info.TypeOf(kv.Key)) {
														addPollerExpr(kv.Value)
													}
												} else if idx < ut.NumFields() && isPollerIface(ut.Field(idx).Type()) {
													addPollerExpr(elt)
												}
											}
										case *types.Slice:
											if isPollerIface(ut.Elem()) {
												for _, elt := range n.Elts {
													if kv, ok := elt.(*ast.KeyValueExpr); ok {
														addPollerExpr(kv.Value)
													} else {
														addPollerExpr(elt)
													}
												}
											}
										case *types.Array:
											if isPollerIface(ut.Elem()) {
												for _, elt := range n.Elts {
													if kv, ok := elt.(*ast.KeyValueExpr); ok {
														addPollerExpr(kv.Value)
													} else {
														addPollerExpr(elt)
													}
												}
											}
										case *types.Map:
											keyPoller := isPollerIface(ut.Key())
											valPoller := isPollerIface(ut.Elem())
											if keyPoller || valPoller {
												for _, elt := range n.Elts {
													if kv, ok := elt.(*ast.KeyValueExpr); ok {
														if keyPoller {
															addPollerExpr(kv.Key)
														}
														if valPoller {
															addPollerExpr(kv.Value)
														}
													}
												}
											}
										}
									}
								}
							case *ast.SendStmt:
								if pollerIfaceObj != nil {
									if ch, ok := p.info.TypeOf(n.Chan).Underlying().(*types.Chan); ok && isPollerIface(ch.Elem()) {
										addPollerExpr(n.Value)
									}
								}
							case *ast.Ident:
								if target, ok := used(p.info.Uses[n]).(*types.Func); ok {
									if nodes[target] != nil || forbidden[target] != "" {
										addEdge(nd, target)
									}
									if target != pollerPollMethod {
										if recv := target.Signature().Recv(); recv != nil {
											if _, isIface := recv.Type().Underlying().(*types.Interface); isIface {
												for _, impl := range ifaceImpls(target) {
													addEdge(nd, impl)
												}
											}
										}
									}
								}
							}
							return true
						})
					}
					walk(fn.Body, fobj.Signature())
				}
			}
		}

		for _, name := range storedCallbackSinkNames {
			if !usedStoredSinks[name] {
				t.Errorf("%s needs no storedCallbackSinks entry", name)
			}
		}

		// Wire lazy built-in initialization hooks explicitly from ExecutionContext.initBuiltinFamily.
		lazyInitTargets := []*types.Func{
			lookupPkgFunc("internal/builtin", "Install"),
			lookupPkgFunc("internal/builtin", "initFamily"),
			lookupPkgFunc("internal/builtin/intl", "InstallNamespace"),
			lookupPkgFunc("internal/builtin/intl", "InitStringLocale"),
			lookupPkgFunc("internal/builtin/intl", "InitTemporalToLocaleString"),
		}
		for _, obj := range prog.function(t, "ExecutionContext.initBuiltinFamily") {
			if fn, ok := used(obj).(*types.Func); ok {
				nd := nodes[fn]
				if nd == nil {
					t.Fatalf("node missing for ExecutionContext.initBuiltinFamily")
				}
				for _, target := range lazyInitTargets {
					addEdge(nd, target)
				}
			}
		}

		nameOf := func(f *types.Func) string {
			if nd := nodes[f]; nd != nil {
				return nd.owner
			}
			if name := forbidden[f]; name != "" {
				return name
			}
			return f.FullName()
		}

		slices.SortFunc(roots, func(a, b *types.Func) int {
			return strings.Compare(nameOf(a), nameOf(b))
		})

		for _, root := range roots {
			parent := map[*types.Func]*types.Func{root: nil}
			queue := []*types.Func{root}
			var hit *types.Func
			for len(queue) > 0 && hit == nil {
				cur := queue[0]
				queue = queue[1:]
				if forbidden[cur] != "" {
					hit = cur
					break
				}
				nd := nodes[cur]
				if nd == nil {
					continue
				}
				for _, next := range nd.calls {
					if _, seen := parent[next]; seen {
						continue
					}
					parent[next] = cur
					if forbidden[next] != "" {
						hit = next
						break
					}
					queue = append(queue, next)
				}
			}
			if hit != nil {
				var chain []string
				for cur := hit; cur != nil; cur = parent[cur] {
					chain = append(chain, nameOf(cur))
				}
				slices.Reverse(chain)
				t.Errorf("context-free API %s reaches forbidden %s: %s", nameOf(root), forbidden[hit], strings.Join(chain, " > "))
			}
		}
	})
}

// unpolledLoopAllowlist lists non-test functions across JS-input-facing runtime packages whose
// loops have been verified to be bounded by a constant or structural invariant without calling
// a cancellation poller directly.
var unpolledLoopAllowlist = map[string]string{
	// ekuma
	"ekuma.Realm.newSyntheticModule": "context-free public Go API for host module setup",
	"ekuma.enterSyncValueMap":        "context-free public Go API for host module setup",
	"ekuma.VM.objectOfUnpolled":      "context-free public Go API (VM.ValueOf) bounded by maxValueElements",
	"ekuma.hasSliceCycleInPath":      "iterates container path bounded by container nesting depth limit",
	"ekuma.VM.hasSliceCycle":         "scans at most len(vm.valuePath) <= maxValueDepth slice elements",
	"ekuma.VM.pushContainer":         "populates active container maps once at valuePathLinearLimit (32)",
	"ekuma.VM.leaveContainer":        "removes popped entries bounded by container nesting depth limit",
	"ekuma.VM.run":                   "scans active vm.ctxs bounded by reentrant Go-to-JS call stack depth",
	"ekuma.VM.acceptValues":          "pre-execution host Go API argument validation outside vm.run",
	"ekuma.VM.dropArgs":              "guarded by len(dropped) <= 4",
	"ekuma.VM.AwaitJobs":             "event wait loop delegating interruption checks to vm.e.AwaitJobs and cx.RunJobs",

	// internal/srcpos
	"srcpos.NewTable":   "backs up over at most 3 UTF-8/WTF-8 continuation bytes",
	"srcpos.lineStarts": "inner loop scans a chunk bounded by pollBytes (64 KiB); outer loop polls between chunks",

	// internal/modulegraph
	"modulegraph.Node.exportedNames": "all loops invoke local closure add which calls pacer.Steps(poller, pollStep) every iteration",

	// internal/unorm
	"unorm.BoundaryBefore":       "follows single-rune Unicode decomposition chain (fixed depth <= 4)",
	"unorm.appendDecomposed":     "iterates single-rune Unicode decomposition mapping (<= maxDecompLen = 18)",
	"unorm.normalizeRunsLimited": "inner loop iterates single-rune decomposition (<= maxDecompLen = 18); outer loop polls",
	"unorm.countingSortBlock":    "called only with blocks bounded by orderSortBlock; caller polls between blocks",
	"unorm.symMerge":             "unpolled inner loops are binary searches (<= 64 iterations); copy/rotate loops poll",
	"unorm.LastBoundary":         "bounded by boundaryWindow (256 bytes)",

	// internal/storage
	"storage.containsHole":                              "helper always called on slices bounded by poll.Interval or MaxInlineObjectValues",
	"storage.RealmPart.SearchElements":                  "inner loops are chunked to <= poll.Interval with r.Poll() in the outer loop",
	"storage.RealmPart.CopyElementsReversed":            "all loops guarded by n <= MaxInlineObjectValues; larger arrays use reversed/reverseCopy",
	"storage.RealmPart.SkipHoles":                       "bounded by poll.Interval per call; caller polls between calls",
	"storage.RealmPart.SkipHolesBackward":               "bounded by poll.Interval per call; caller polls between calls",
	"storage.RealmPart.NewObjectFromPropertiesUnpolled": "context-free unpolled variant used only by host Go API (VM.ValueOf)",
	"storage.sameStringsUnpolled":                       "context-free unpolled variant used only by host Go API (Value.Equal)",
	"storage.ArithBigInt64":                             "int64 exponentiation by squaring, at most 63 iterations",
	"storage.sweptTable.sweep":                          "reachable from context-free VM.ValueOf; sweeps weak entries on power-of-two table growth",
	"storage.largeStringTable.lookupHash":               "reachable from context-free VM.ValueOf; scans only 64-bit maphash collision chain",
	"storage.largeStringTable.keepHash":                 "scans only 64-bit maphash collision chain",
	"storage.largeStringTable.addHash":                  "reachable from context-free VM.ValueOf; scans only 64-bit maphash collision chain",
	"storage.largeStringTable.sweep":                    "reachable from context-free VM.ValueOf; sweeps weak entries on byte budget or table growth",
	"storage.reverseBytes":                              "called from writeReversed with a 256-byte scratch buffer and from context-free Object.readReversedString",
	"storage.newSimpleCtor":                             "guarded by len(fields) <= 4",
	"storage.FuncProto.ClearShortcuts":                  "test-only helper called only from internal/engine/export_test.go",
	"storage.FuncProto.Prepare":                         "copies SimpleCtor fields bounded by MaxInlineObjectValues (16)",
	"storage.PropCache.Keep":                            "shifts entries in fixed-size cacheOverflow.entries array",
	"storage.FuncProto.CorruptCaches":                   "test-only helper called only from internal/engine/export_test.go",
	"storage.NewSimpleInstance":                         "iterates simpleCtor fields bounded by MaxInlineObjectValues",
	"storage.RealmPart.mergePlainData":                  "operates only on shared shapes bounded by PrivateShapeThreshold (128)",
	"storage.DiagnosticDataProperty":                    "bounded by maxDiagnosticProtoDepth (1024); runs outside script interrupt recovery",
	"storage.forwardCtor.Resolve":                       "scans fixed-size forwardCtor.entries array",
	"storage.forwardCtor.resolveSlow":                   "scans fixed-size forwardCtor.entries array",
	"storage.AppendIndexRun":                            "chunk helper called only with runs bounded by poll.Interval",
	"storage.AppendElemRun":                             "chunk helper called only with runs bounded by poll.Interval",
	"storage.appendEnumerableNames":                     "chunk helper called only with slices bounded by poll.Interval",
	"storage.RealmPart.RecordRegExpOriginals":           "realm initialization over fixed set of RegExp intrinsic properties",
	"storage.RealmPart.UnmodifiedRegExpMatcher":         "checks fixed set of RegExp intrinsic properties recorded at realm setup",
	"storage.Shape.AppendEnumerableKeys":                "private shapes poll; unpolled loops run only on shared shapes (<= PrivateShapeThreshold or fixed built-ins)",
	"storage.Shape.Lookup":                              "walks shared shape chain (<= PrivateShapeThreshold) or small slice (<= smallShapeSize)",
	"storage.Shape.sharedKeys":                          "shared shapes only (<= PrivateShapeThreshold or fixed built-in property count)",
	"storage.Shape.StringKeys":                          "private shapes poll; unpolled loops run only on shared shapes (<= PrivateShapeThreshold or fixed built-ins)",
	"storage.Shape.sharedHasEnumerableString":           "shared shapes only (<= PrivateShapeThreshold or fixed built-in property count)",
	"storage.Shape.With":                                "iterates s.small (<= smallShapeSize) and walks <= maxInstanceSlots ancestors",
	"storage.ResolveSimpleCtor":                         "iterates simpleCtor fields bounded by MaxInlineObjectValues",
	"storage.Space.rebuildShape":                        "unpolled loop runs only on shared shapes (<= PrivateShapeThreshold or fixed built-ins)",
	"storage.Shape.recordSamplePeak":                    "walks <= maxInstanceSlots ancestor shapes",
	"storage.Shape.without":                             "bounded by maxReadded (16)",
	"storage.Shape.privateCopyBuilt":                    "shared shapes only (<= PrivateShapeThreshold or fixed built-in property count)",
	"storage.Object.SealOrFreezePlain":                  "guarded by s.count <= poll.Interval",
	"storage.Space.FinishBuiltins":                      "realm initialization over fixed set of built-in objects",
	"storage.Object.shareShape":                         "guarded by s.count <= smallShapeSize (8) during FinishBuiltins",
	"storage.sparseIndexCache.list":                     "unpolled loop runs on addedKeys bounded by maxSparseIndexInserts (16); full rebuild polls",
	"storage.SortUint32":                                "fixed 65536-entry radix-16 bucket prefix sum; data loops poll",
	"storage.sparseIndexCache.addedKeys":                "guarded by s.count-n <= maxSparseIndexInserts (16)",
	"storage.promoteReverseFill":                        "guarded at its only call site by o.length <= denseArrayIndices (1024)",
	"storage.RealmPart.densify":                         "unpolled loop walks shared shape parent chain (<= PrivateShapeThreshold); key loop polls",
	"storage.RealmPart.StringFromCodeUnits":             "unpolled loop guarded by len(units) <= shortstrings.MaxBytes (8)",
	"storage.RealmPart.CodePointsToString":              "unpolled loop guarded by len(points) <= shortstrings.MaxBytes (8)",
	"storage.RealmPart.NumberToString":                  "bounded to <= 8 decimal digits (integers in [-9_999_999, 99_999_999])",
	"storage.RealmPart.copyTypedArrayRange":             "chunk helper called only from CopyTypedArrayTo with runs <= poll.Interval",
	"storage.storeTypedArrayNumberRun":                  "chunk helper called only from StoreTypedArrayNumbers with runs <= poll.Interval",
	"storage.storeInt32SliceToTypedArray":               "chunk helper called only from storeTypedArrayNumberRun with slices <= poll.Interval",
	"storage.storeFloat64SliceToTypedArray":             "chunk helper called only from storeTypedArrayNumberRun with slices <= poll.Interval",
	"storage.StringIndex":                               "guarded by len(s) <= 10",
	"storage.weakTableKeys.sampledLive":                 "bounded by const samples = 8",
	"storage.weakTableKeys.clear":                       "Go runtime.AddCleanup GC callback running outside JS execution",
	"storage.weakPrims.probe":                           "open-addressed hash probe over pointer-hashed weak keys at <= 50% load factor",
	"storage.weakPrims.grow":                            "only called when len(p.slots) < 2048 and p.deleted == 0",

	// internal/collection
	"collection.Table.probeNumber":      "open-addressed hash probe with per-process random seed at <= 50% load factor",
	"collection.Table.findEmptySlot":    "open-addressed hash probe with per-process random seed and >= 25% empty slots",
	"collection.Table.probeShortString": "open-addressed hash probe with per-process random seed at <= 50% load factor",
	"collection.Table.probeBigInt64":    "open-addressed hash probe with per-process random seed at <= 50% load factor",
	"collection.Table.scan":             "unindexed small table bounded by blockSize (128)",
	"collection.Table.reindex":          "inner open-addressed placement probe at <= 50% load factor; outer loop polls every poll.Interval",
	"collection.Table.growSlots":        "inner open-addressed placement probe at <= 50% load factor; outer loop polls every poll.Interval",
	"collection.Table.deleteSlot":       "clears trailing tombstones in one open-addressed probe cluster (seeded hash, <= 50% load)",
	"collection.Table.compact":          "guarded by t.n < poll.Interval; larger tables use copyLive which polls",

	// internal/quiet
	"quiet.replaceLiteralRegExp":      "bounded by maxRegExpKernelBytes (poll.Interval) subject and output length",
	"quiet.replaceRegExp":             "bounded by maxRegExpKernelBytes (poll.Interval) subject and output length",
	"quiet.appendSubstitutionASCII":   "bounded by maxRegExpKernelBytes (poll.Interval) template and output length",
	"quiet.substLenASCII":             "bounded by maxRegExpKernelBytes (poll.Interval) template and output length",
	"quiet.replaceLiteralRegExpSubst": "bounded by maxRegExpKernelBytes (poll.Interval) subject, template, and output length",
	"quiet.replaceRegExpSubst":        "bounded by maxRegExpKernelBytes and len(text)*len(rep) <= 4*maxRegExpKernelBytes",
	"quiet.StringMatchKernel":         "guarded by this.StringByteLength() <= maxRegExpKernelBytes (poll.Interval)",

	// internal/engine
	"engine.ExecutionContext.CreateSyntheticModule":              "host-supplied synthetic module export names (context-free API)",
	"engine.agent.dropNatives":                                   "bounded by maxNatives call stack limit",
	"engine.ExecutionContext.PutValueScratch":                    "bounded by maxValueScratchEntries (8)",
	"engine.agent.RecordStack":                                   "bounded by maxFrames and maxNatives call stack limits",
	"engine.agent.unwindTo":                                      "bounded by maxFrames call stack limit",
	"engine.generator.resumeAsyncFunction":                       "each iteration resumes bytecode in g.resume which polls on backedges",
	"engine.addWords":                                            "word slices bounded by bigIntInlineWords (<= 16 words)",
	"engine.compareWords":                                        "word slices bounded by bigIntInlineWords (<= 16 words)",
	"engine.subWords":                                            "word slices bounded by bigIntInlineWords (<= 16 words)",
	"engine.mulWords":                                            "word slices bounded by len(x)+len(y) <= bigIntInlineWords (<= 16 words)",
	"engine.significantWords":                                    "word slice bounded by bigIntInlineWords+1 (<= 17 words)",
	"engine.writeReversedASCIIBytes":                             "only called on formatted float bytes (<= 24) or short strings (<= shortstrings.MaxBytes)",
	"engine.ExecutionContext.ConcatStrings":                      "len(parts) bounded by maxConcatParts (64) or stringPartsOnStack (16)",
	"engine.ExecutionContext.checkConcatLength":                  "len(parts) bounded by maxConcatParts (64)",
	"engine.ExecutionContext.checkConcatLengthSlow":              "len(parts) bounded by maxConcatParts (64)",
	"engine.ExecutionContext.concatSmall":                        "len(parts) bounded by maxConcatParts (64) and total length <= MaxStackConcatBytes",
	"engine.ExecutionContext.newBuffered":                        "len(parts) bounded by maxConcatParts (64)",
	"engine.ExecutionContext.prependStrings":                     "len(parts) bounded by maxConcatParts (64)",
	"engine.ExecutionContext.looseEquals":                        "at most 3 iterations before both operands have matching or terminal kinds",
	"engine.ExecutionContext.applyDecoratorsToElementDefinition": "calls cx.CallValue on every iteration which polls when interrupted",
	"engine.ExecutionContext.applyDecoratorsToClassDefinition":   "calls cx.CallValue on every iteration which polls when interrupted",
	"engine.agent.Discard":                                       "host-side agent teardown with no execution context",
	"engine.asyncWaiters.clearCleanup":                           "stops block cleanups during agent teardown or when last waiter is removed",
	"engine.ExecutionContext.deliverWaiterBatchLocked":           "bounded by batchSize (poll.Interval - 1) under SharedDataBlock lock",
	"engine.sweepAgentBlocks":                                    "GC cleanup goroutine with no execution context",
	"engine.ExecutionContext.notifyWaiters":                      "defer cleanup forwarding already-popped waiter notifications during unwind; cannot interrupt mid-unwind",
	"engine.sizedCache.add":                                      "evicts FIFO cache bounded by maxEntries (256)",
	"engine.sizedCache.deleteFunc":                               "evicts FIFO cache bounded by maxEntries (256)",
	"engine.generator.closeUpvals":                               "detaches generator open upvalues during completion or unwind; cannot interrupt mid-unwind",
	"engine.diagnosticFunctionName":                              "prefix length capped by const limit = 1000 (at most 167 iterations)",
	"engine.frame.leaveScopes":                                   "pops dynamic scopes of one frame during block or exception unwind",
	"engine.agent.growStack":                                     "relocates active open upvalues after geometric stack growth; cannot interrupt mid-relocation",
	"engine.agent.releaseStack":                                  "relocates active open upvalues on host exit; cannot interrupt mid-relocation",
	"engine.agent.pushFrame":                                     "copies frame parameters during call frame setup; cannot interrupt mid-setup",
	"engine.agent.pushForwardCtorFrames":                         "copies frame parameters during inline forwarding constructor setup; cannot interrupt mid-setup",
	"engine.agent.pushInlineNewFrame":                            "copies frame parameters during inline constructor setup; cannot interrupt mid-setup",
	"engine.agent.trySimpleNewWrapper":                           "copies SimpleNewWrapper args bounded by MaxInlineObjectValues",
	"engine.clearFrameRegs":                                      "clears frame registers during call frame setup; cannot interrupt mid-setup",
	"engine.agent.findUpval":                                     "linear tail scan only runs for at most 2*tail (8) elements before binary search",
	"engine.agent.closeUpvals":                                   "detaches stack open upvalues during frame exit or unwind; cannot interrupt mid-unwind",
	"engine.agent.unwind":                                        "unwinds frames bounded by maxFrames during exception handling; cannot interrupt mid-unwind",
	"engine.agent.execFast":                                      "bytecode dispatch loop polling on backedges; inner loops bounded by PollChunk, 16, or poll.Interval",
	"engine.agent.exec":                                          "bytecode dispatch loop polling on backedges and calls; inner loops copy frame args or unwind <= maxFrames",
	"engine.ExecutionContext.iterate":                            "calls cx.iteratorStep on every iteration which polls when interrupted",
	"engine.ExecutionContext.innermostCall":                      "scans frames bounded by maxFrames",
	"engine.ExecutionContext.activeScriptOrModule":               "scans frames and natives bounded by maxFrames and maxNatives",
	"engine.agent.callerOf":                                      "scans frames, natives, and entryFrames bounded by maxFrames and maxNatives",
	"engine.requestKey":                                          "only called after allImportAttributesSupported rejects non-type keys (<= 1 unique attribute)",
	"engine.allImportAttributesSupported":                        "returns false on the first key != \"type\" (<= 2 iterations for unique keys)",
	"engine.ExecutionContext.loadModuleGraph":                    "defer cleanup clearing loading flags on modules visited by the polled traversal",
	"engine.ExecutionContext.evaluateModule":                     "defer cleanup clearing evalStack and evalList on modules visited by the polled evaluation",
	"engine.Module.evaluationList":                               "copies at most minListedSet (16) elements when promoting slice to set",
	"engine.Module.asyncTransitiveDependencies":                  "copies at most minListedSet (16) elements when promoting slice to set",
	"engine.rejectionTracker.add":                                "only runs when promoting slice to map at len(promises) == smallRejections+1 (9)",
	"engine.rejectionTracker.remove":                             "linear scan only runs when index == nil, where len(promises) <= smallRejections (8)",
	"engine.ExecutionContext.sortIndexKeys":                      "fixed 1<<16 radix prefix-sum table; data-dependent loops already call cx.pollAt",
	"engine.agent.execQuiet":                                     "OpCheckConcat operand count bounded by maxConcatParts (64)",
	"engine.callAt":                                              "steps back over at most 2 OpExtra instructions attached to a call",
	"engine.agent.calleeName":                                    "explicitly bounded to at most 64 preceding instructions (j >= pc-64)",
	"engine.ExecutionContext.defineClassElement":                 "calls cx.Call on every iteration of Initializers and Extra which polls when interrupted",
	"engine.cellCleanups.stopAll":                                "runs on Go runtime.Cleanup goroutine after GC with no execution context",
	"engine.finalizationQueue.discard":                           "runs during agent.Discard when the VM is already unusable",

	// internal/builtin
	"builtin.moveSteps":                  "exponential lookahead (run *= 8 from 256 up to MaxSafeInteger), at most 16 iterations",
	"builtin.initArrayAdditions":         "fixed 16-element literal slice of @@unscopables names during realm init",
	"builtin.mergeSortBuf":               "bounded by <= sortRunLength (65536) for Go comparators and polls via cx.Call for JS comparators",
	"builtin.insertionSort":              "only called when len(s) <= insertionSortLength (12)",
	"builtin.skipASCIIWhitespaceBounded": "callers chunk stop - i <= decodeRun and call cx.Poll() between chunks",
	"builtin.fromBase64Run":              "caller fromBase64 chunks stop - i <= decodeRun and calls cx.Poll() between chunks",
	"builtin.fromHexRun":                 "caller fromHex chunks stop - r.read <= decodeRun and calls cx.Poll() between chunks",
	"builtin.low64":                      "breaks once k*bits.UintSize >= 64 (at most 2 iterations)",
	"builtin.Install":                    "one-time realm initialization over Go-registered extension installers",
	"builtin.mapForEach":                 "calls cx.Call on every iteration which polls when interrupted (t.Next also polls)",
	"builtin.setForEach":                 "calls cx.Call on every iteration which polls when interrupted (t.Next also polls)",
	"builtin.dateSetComponent":           "bounded by count <= 4 Date components",
	"builtin.concatHelper.step":          "calls cx.IteratorStepValue or cx.GetIteratorFromMethod on every iteration which poll when interrupted",
	"builtin.zipHelper.remainingDone":    "calls cx.IteratorStep on every iteration which polls when interrupted",
	"builtin.iteratorZip":                "both loops call cx.IteratorStepValue on every iteration which polls when interrupted",
	"builtin.filterHelper.step":          "calls cx.IteratorStepValue and cx.Call on every iteration which poll when interrupted",
	"builtin.flatMapHelper.step":         "calls cx.IteratorStepValue and cx.Call on every iteration which poll when interrupted",
	"builtin.iteratorToArray":            "calls cx.IteratorStepValue on every iteration which polls when interrupted",
	"builtin.initMathProperties":         "fixed 8-element literal slice of Math constants during lazy init",
	"builtin.promiseCombinator":          "calls cx.IteratorStepValue and cx.CallValue on every iteration which poll when interrupted",
	"builtin.initRegExp":                 "fixed small slices flagProps (8) and legacyStatics (15) during realm init",
	"builtin.regExpFlags":                "fixed 8-element flagProps slice",
	"builtin.regExpEscapeMethod":         "short string byte check bounded by n <= shortstrings.MaxBytes (7)",
	"builtin.fillASCIIBytes":             "doubling copy loop bounded by len(dst) <= 4096 (at most 12 iterations)",
	"builtin.unitStrings":                "caller chunks len(out) <= poll.Interval and calls cx.Poll() between chunks",
	"builtin.firstASCIICaseChange":       "outer loop polls every mapChunk (65536) bytes; inner loops bounded by mapChunk and tail <= 7",
	"builtin.mapASCIICaseBytes":          "callers chunk len(src) <= 1024 and poll every mapChunk bytes",
	"builtin.runeBoundary":               "backs up to UTF-8 rune start (at most utf8.UTFMax - 1 = 3 iterations)",
	"builtin.nextBoundary":               "doubling loop from mapChunk (1<<16) to len(s) <= MaxStringLength (at most 16 iterations)",
	"builtin.toTemporalTimeRecord":       "fixed 6-element literal slice of time fields",
	"builtin.toPartialDuration":          "fixed 10-element literal slice of duration field indices",
	"builtin.reverseFirst":               "runs inside lockedRuns which chunks to <= poll.Interval elements and polls between chunks",
	"builtin.sortFirst":                  "runs inside lockedRuns (<= poll.Interval per chunk with polling); bucket scan <= 256 byte values",
	"builtin.loadElements":               "runs inside lockedRuns which chunks to <= poll.Interval elements and polls between chunks",
	"builtin.storeElements":              "runs inside lockedRuns which chunks to <= poll.Interval elements and polls between chunks",
	"builtin.copyBytesForwardRun":        "caller copyBytesForward chunks n <= poll.Interval and calls cx.Poll() between chunks",
	"builtin.storeNumberRange":           "caller storeNumberValues chunks end - start <= poll.Interval and calls cx.Poll() between chunks",
	"builtin.copyConverted":              "caller storeConverted runs inside lockedRuns (<= poll.Interval per chunk with polling)",
	"builtin.searchElements":             "caller searchRange runs inside lockedRuns (<= poll.Interval per chunk with polling)",
	"builtin.searchBits":                 "caller searchElements is chunked by lockedRuns to <= poll.Interval elements",
	"builtin.fillElements":               "doubling copy loop bounded by len(b) <= poll.Interval*8 (at most 16 iterations)",
	"builtin.joinIntTypedArray":          "runs inside lockedRuns (<= poll.Interval per chunk with polling); post-live loop already calls cx.PollAt",
	"builtin.joinIntTypedArrayShort":     "caller guards total output <= 256 bytes (live <= 85, and n <= 257 when len(sep) > 0) inside lockedRuns",
	"builtin.byteSet":                    "package init helper over small ASCII constant strings (<= 80 bytes)",
	"builtin.unescapedLen":               "caller uriEncode chunks len(s) <= uriRun and calls cx.Poll() between chunks",
	"builtin.uriEncodeRun":               "caller uriEncode chunks len(s) <= uriRun with polling; inner loop bounded by utf8.UTFMax (4)",
	"builtin.uriDecodeRun":               "caller uriDecode chunks stop - i <= uriRun with polling; inner loop bounded by utf8.UTFMax (4)",
	"builtin.escapeUnits":                "caller escape chunks len(us) <= escapeRun and calls cx.Poll() between chunks",
	"builtin.unescapeRun":                "caller unescape chunks stop - i <= uriRun with polling; inner loop bounded by utf8.UTFMax (4)",

	// internal/compiler
	"compiler.fn.inLoop":            "walks control stack bounded by parser maxDepth",
	"compiler.fn.exclusiveReads":    "regs slice is capped at 64 entries and operand descriptors are fixed small per-opcode tables; CFG worklist loop polls",
	"compiler.trimBufs":             "free buffer slice length is bounded by simultaneous function nesting depth (parser maxDepth) as sibling functions reuse buffers",
	"compiler.fn.constant":          "linear scan only runs while unmapped with at most maxScanned (16) constants",
	"compiler.fn.key":               "linear scan and map promotion only run while unmapped with at most maxScanned+1 (17) keys",
	"compiler.binding.unlink":       "walks shadowed binding chain of one name with at most one entry per open enclosing scope (bounded by parser maxDepth)",
	"compiler.scope.lookup":         "walks shadowed binding chain within current function (bounded by parser maxDepth)",
	"compiler.fn.lookupLocal":       "walks shadowed binding chain within current function (bounded by parser maxDepth)",
	"compiler.fn.upvalIndex":        "walks enclosing function upvalue chain bounded by function nesting depth (parser maxDepth)",
	"compiler.fn.evalScopesAround":  "walks enclosing function parent chain bounded by parser maxDepth",
	"compiler.fn.dynDepth":          "walks enclosing function parent chain bounded by parser maxDepth",
	"compiler.fn.logical":           "every iteration calls f.expr which polls via f.c.step()",
	"compiler.fn.callSingle":        "every iteration calls f.expr which polls via f.c.step()",
	"compiler.fn.finishCall":        "register padding loop runs at most 4 iterations; argument loop calls f.exprNew (f.c.step()) on every iteration except at most one regExpArg",
	"compiler.fn.superCall":         "every iteration calls f.exprNew which polls via f.c.step()",
	"compiler.fn.newExpr":           "every iteration calls f.exprNew which polls via f.c.step()",
	"compiler.fn.objectLitFused":    "guarded by len(n.Properties) <= 4",
	"compiler.fn.unobserved":        "walks control stack bounded by parser maxDepth",
	"compiler.fn.findTarget":        "walks control stack bounded by parser maxDepth",
	"compiler.fn.exit":              "walks control stack bounded by parser maxDepth",
	"compiler.ctl.addPendingExit":   "linear scan and map promotion only run while pendingIdx is nil with at most 8 entries",
	"compiler.fn.canTailCall":       "walks control stack bounded by parser maxDepth",
	"compiler.fn.presizeNewObjects": "inner loop scans seen[:count] where seen is a fixed MaxInlineObjectValues (16) array; outer loops call f.c.step()",
	"compiler.compiler.walk":        "every AST child loop invokes local closure w(...) which calls c.walk and c.step()",

	// internal/parser
	"parser.parser.parseExpression":       "every iteration advances via p.eat which calls p.next() and polls every pollTokens",
	"parser.parser.parseObject":           "every iteration parses a property and advances via p.next() which polls every pollTokens",
	"parser.parser.parseDecorators":       "every iteration calls p.parseDecorator which advances via p.next() and polls every pollTokens",
	"parser.parser.scanNumber":            "guarded by len(text) <= 15",
	"parser.parser.scanRadix":             "guarded by len(digits) <= 64/bits",
	"parser.parser.scanString":            "inner run loop is bounded by limit <= lastPoll+pollBytes and outer loop polls every pollBytes",
	"parser.parser.parseImportAttributes": "linear duplicate check and map promotion only run while seen is nil with at most 16 attributes",
	"parser.scope.lookup":                 "linear scan only runs while s.index is nil with at most 16 names",
	"parser.scope.add":                    "map promotion only runs once at len(s.names) == 17",
	"parser.classState.declared":          "linear scan only runs while c.index is nil with at most 16 private names",
	"parser.classState.addRef":            "linear scan and map promotion only run while c.refSet is nil with at most 16 private refs",
	"parser.parser.privateDecl":           "map promotion only runs once at len(c.names) == 17",
	"parser.keptScopes":                   "slice is capped to maxFreeScopes before the loop",
	"parser.parser.parseStatementInner":   "walks active label stack bounded by parser maxDepth",
	"parser.parser.markLoopLabels":        "marks consecutive labels on one loop bounded by parser maxDepth",
	"parser.parser.parseBreakContinue":    "walks active label stack bounded by parser maxDepth",

	// internal/regexp
	"regexp.charSet.find":             "linear scan guarded by len(s) <= 8; binary search over disjoint Unicode ranges takes at most 21 iterations",
	"regexp.setOf":                    "internal helper only called on fixed small rune lists for static character sets",
	"regexp.fromTable":                "converts fixed static Go unicode.RangeTable entries",
	"regexp.buildFolds":               "one-time sync.Once initialization over fixed Unicode/UCS-2 case-folding tables",
	"regexp.foldClosure":              "iterates intersection with static Unicode case-folding table (bounded constant number of folding code points and equivalence classes of size <= 4)",
	"regexp.newClass":                 "breaks as soon as s[i+1] >= 0x80 so both loops visit at most 128 ASCII code points",
	"regexp.compiler.literalRun":      "only called from seq with len(run) capped at sourcePage",
	"regexp.markLeads":                "iterates 4 fixed UTF-8 byte-length segments and byte range lead(a)..lead(b) (<= 256)",
	"regexp.Matcher.skip":             "guarded by len(s)-pos <= scanChunk (longer inputs delegate to polled skipLong)",
	"regexp.Matcher.skipLong":         "inner loops are chunked to stop <= pos+scanChunk and outer loop calls m.poll()",
	"regexp.countUnits":               "only called from countUnitsPolled on slices of length <= scanChunk",
	"regexp.Matcher.results":          "guarded by n <= pollInterval (larger capture arrays delegate to polled resultsSlow)",
	"regexp.Matcher.prev":             "steps backward over UTF-8 continuation bytes (at most 3 iterations)",
	"regexp.starASCIIScan":            "only called when limit-pos <= scanChunk",
	"regexp.Matcher.star":             "only called when len(s)-pos <= scanChunk and repetition bounds <= scanChunk",
	"regexp.parser.lookingAt":         "only called with 2-byte operators (&& and --)",
	"regexp.parser.parseModifiers":    "accepts only distinct flags from {i, m, s} (at most 3 iterations per loop)",
	"regexp.parser.hex":               "only called with fixed digit count n <= 4",
	"regexp.generalCategory":          "iterates fixed 5-element slice of Control subcategories",
	"regexp.script":                   "iterates fixed static unicode.Scripts map",
	"regexp.lookupStringPropertyData": "cached per (name, folded) over the fixed set of 7 Unicode properties of strings",
	"regexp.computeStringProperty":    "cached over the fixed set of 7 Unicode properties of strings",
	"regexp.ParseFlags":               "rejects invalid or duplicate flags from the 8-letter flag set (at most 8 iterations)",

	// internal/numconv
	"numconv.PowBitLen":           "reads at most the top 3 words (k := max(0, len(w)-3))",
	"numconv.reciprocal":          "adjusts Newton approximation whose error is bounded by a small constant number of units",
	"numconv.quoRemRecip":         "adjusts reciprocal quotient estimate whose error is at most 2 units",
	"numconv.ParseBigInt":         "decimal loop is guarded by len(s) <= 18",
	"numconv.parseBigDigits":      "finds power-of-two split shift k where parseLeafDigits<<(k+1) < len(s) (<= 63 iterations)",
	"numconv.formatPow2Digits":    "zero-pads within one fixed-size chunk of at most width <= formatLeafBits; outer loop polls",
	"numconv.formatBigDigits":     "grows recips table to length k+1 where k <= 63 (logarithmic in bit length)",
	"numconv.appendHalfUp":        "carry propagation over formatted IEEE 754 float64 digits bounded by NumberFormatBufSize",
	"numconv.precisionFixed":      "writes at most 6 leading zeros for fixed-notation exponent e >= -6",
	"numconv.exponent":            "parses IEEE 754 float64 decimal exponent (at most 3 digits)",
	"numconv.fixExponent":         "skips leading zeros in IEEE 754 float64 decimal exponent (at most 2 digits)",
	"numconv.ParseRadixDigits":    "breaks once n > (1<<53)/radix (at most 54 iterations)",
	"numconv.parseClingerFast":    "guarded by len(str) <= 32 and mantissa <= MaxSafeInteger",
	"numconv.formatPow2Radix":     "formats IEEE 754 float64 mantissa (<= 53 bits) and exponent in [-1074, 1023]",
	"numconv.formatSmallRadix":    "bounded by fixed fracBuf[96] and uint64 integer part < 2^53",
	"numconv.shortestRadixDigits": "refines IEEE 754 float64 radix grid starting near ulpExponent (bounded small constant iterations)",
	"numconv.ParseSmallBigInt":    "guarded by len(str) <= poll.Interval and digit count <= 18",
	"numconv.stripTrailingZeros":  "divides uint64 by 10^8 per iteration (at most 2 iterations)",
	"numconv.formatDigitsU64":     "divides uint64 by 10^8 per iteration (at most 2 iterations)",
	"numconv.skipRadixDigits":     "inner loop is chunked to scanStep and outer loop polls",
	"numconv.skipZeros":           "inner loop is chunked to scanStep and outer loop polls",
	"numconv.ParseDecimal":        "significant digits loop is capped at maxDecimalDigits (780); exponent loop multiplies by 10 until limit (at most 19 int64 digits)",

	// internal/json
	"json.skipSpace":               "inner loop is chunked to scanStep and outer loop polls",
	"json.scanLiteral":             "word is a JSON keyword literal (true, false, null; len <= 5)",
	"json.scanNumber":              "inline integer digit loop is capped at digits < 15; longer runs delegate to polled skipDigits",
	"json.skipDigits":              "inner loop is chunked to scanStep and outer loop polls",
	"json.scanString":              "inner loop is chunked to scanStep and outer loop polls",
	"json.appendEscaped":           "only called on chunks of length <= quoteChunk (storage.PollChunk/8)",
	"json.record.entry":            "linear scan only runs when r.index is nil, which holds at most 16 keys",
	"json.Parser.close":            "linear deduplication branch only runs when len(keys) <= 16",
	"json.reviver.internalize":     "every iteration recurses into r.internalize which calls cx.PollStep() on entry",
	"json.cacheAt":                 "index is bounded by nesting depth <= maxDepth or cacheIdx < maxRetainedScratch",
	"json.writer.appendQuote":      "processes quoteChunk bytes per iteration and calls w.pollOutput() which polls every storage.PollChunk bytes",
	"json.writer.writeResolved":    "raw JSON loop copies storage.PollChunk bytes per iteration and calls w.pollOutput()",
	"json.writer.enter":            "linear cycle scan and stackSet migration only run while !useStackSet with len(w.stack) <= stackSetThreshold+1 (129)",
	"json.writer.newline":          "indentation depth n is bounded by JSON nesting maxDepth",
	"json.writer.appendPrimitives": "inner byte scan only runs on packed strings of length <= shortstrings.MaxBytes (15)",

	// internal/temporal
	"temporal.CalendarDateUntil":                             "year adjustment runs at most 2 iterations from two.Year-one.Year-sign and month adjustment runs at most 12 iterations",
	"temporal.differenceZonedDateTime":                       "correction runs from 0 or 1 up to maxCorrection <= 2 (at most 3 iterations)",
	"temporal.bubbleRelativeDuration":                        "iterates over at most 4 calendar date units (Year, Month, Week, Day)",
	"temporal.InterpretISODateTimeOffset":                    "possible instants for one local date-time has at most 2 entries",
	"temporal.appendPad":                                     "only called with fixed small width (2 or 6)",
	"temporal.appendFractionalSeconds":                       "strips trailing zeros from at most 9 fractional nanosecond digits",
	"temporal.clipArgs":                                      "iterates fixed small format args and backs up at most 3 UTF-8 continuation bytes",
	"temporal.pow10":                                         "only called with n = 9 - digits (0 <= n <= 9)",
	"temporal.scanner.digits":                                "only called with fixed ISO field widths n in {2, 4, 6}",
	"temporal.scanner.fraction":                              "capped at p.i-start < 9 fractional digits",
	"temporal.ParseISODateTime":                              "iterates fixed small grammar goal list (at most 5 goals)",
	"temporal.ParseTemporalDurationString":                   "iterates fixed dateDesignators (4) and timeDesignators (3) with strictly advancing index; digit scanning polls",
	"temporal.TimeZone.possibleEpochNanoseconds":             "validates instants for one local date-time (bounded by transitions within +-24h in tzdb)",
	"temporal.TimeZone.namedEpochNanoseconds":                "scans IANA tzdb transitions within a 48-hour window around one local date-time",
	"temporal.TimeZone.disambiguatePossibleEpochNanoseconds": "shifts past consecutive DST gaps in IANA tzdb",
	"temporal.TimeZone.gapTransition":                        "scans IANA tzdb transitions within a 48-hour window around one local date-time",

	// internal/localetag
	"localetag.isAlpha":               "unexported helper only called on validated subtags of length <= 8",
	"localetag.isDigit":               "unexported helper only called on validated subtags of length <= 3",
	"localetag.isAlphanum":            "unexported helper only called on validated subtags of length <= 8",
	"localetag.lower":                 "unpolled branch is guarded by len(s) <= pollStep (when poller != nil) and chunked loop processes <= pollStep bytes per outer poll",
	"localetag.IsType":                "inner subtag scan is capped at end-start <= 8 and outer loop polls via p.Steps",
	"localetag.subtagScanner.advance": "subtag scan fails once i-start >= 8 so both loops run at most 8 iterations",
	"localetag.HasDuplicate":          "map initialization loop only runs once when len(list) reaches short (8)",
	"localetag.Tag.Keyword":           "called only on canonicalized tags with unique 2-character ASCII keys (<= 1296 entries)",
	"localetag.Tag.WithKeyword":       "called only on canonicalized tags with unique 2-character ASCII keys (<= 1296 entries)",
	"localetag.Tag.WithoutKeyword":    "called only on canonicalized tags with unique 2-character ASCII keys (<= 1296 entries)",

	// intl/locale
	"intl/locale.applyAlias":                "iterates over variants of a fixed CLDR language alias replacement",
	"intl/locale.localeFromConfig":          "parses host locale configuration file and checks 3 fixed env keys",
	"intl/locale.isSubdivisionSuffix":       "checks at most 4 bytes of a subdivision suffix",
	"intl/locale.CalendarsOf":               "iterates over fixed CLDR calendar preference list for a region",
	"intl/locale.collationsOf":              "inner loop iterates over fixed CLDR collation list for a locale; outer parent-chain loop polls",
	"intl/locale.NumberingSystems":          "copies fixed CLDR numbering system table (~70 entries)",
	"intl/locale.WeekInfoOf":                "at most 7 iterations for days of the week",
	"intl/locale.AddLikelySubtags":          "checks at most 4 likely-subtag lookup keys",
	"intl/locale.RemoveLikelySubtags":       "tests 3 fixed trial LanguageIDs",
	"intl/locale.NewMatcher":                "test-only constructor indexing an ordered subset of available CLDR locale identifiers",
	"intl/locale.languageLocales.exactForm": "scans supported CLDR spellings of a single (language, script, region) tuple",
	"intl/locale.likelyIndex.matchLanguage": "scans fixed CLDR supported locales for a single language",
	"intl/locale.matcher.matchingLocale":    "scans fixed CLDR related-languages distance list for one language",
	"intl/locale.LookupField":               "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/locale.ResolveLocale":             "iterates over fixed ECMA-402 relevant extension keys (<= 5 keys)",

	// intl/collate
	"intl/collate.appendValue":                     "appends CEs from fixed UCA root expansion table for a single code point (<= 255)",
	"intl/collate.appendImplicit":                  "scans fixed UCA implicit-weight range table",
	"intl/collate.decodeTailoring":                 "decodes embedded static CLDR collation tailoring table once per locale",
	"intl/collate.find":                            "walks resolved CLDR collation parent chain (at most ~4 steps)",
	"intl/collate.defaultType":                     "walks resolved CLDR collation parent chain (at most ~4 steps)",
	"intl/collate.tailoring.reorderCE":             "scans fixed CLDR tailoring script-reordering ranges",
	"intl/collate.Collator.generate":               "inner loop processes CEs emitted for a single rune or numeric segment (<= 255); outer loop polls",
	"intl/collate.appendNumericSegment":            "emits at most 254 numeric segment digits; preceding scan loop polls",
	"intl/collate.rootCandidates.longestPrefix":    "scans fixed UCA root contractions for a single starter rune",
	"intl/collate.rootCandidates.find":             "scans fixed UCA root contractions for a single starter rune",
	"intl/collate.complexCandidates.longestPrefix": "scans fixed CLDR tailoring contractions for a single starter rune",
	"intl/collate.complexCandidates.find":          "scans fixed CLDR tailoring contractions for a single starter rune",
	"intl/collate.compareBackwardsSecondary":       "every iteration polls via segment and lastWeight closures on non-empty slices",

	// intl/calendar
	"intl/calendar.init":                       "initializes 15 fixed built-in calendars at package init",
	"intl/calendar.Lookup":                     "linear scan of 15 fixed built-in calendars",
	"intl/calendar.Calendar.Date":              "scans months in a calendar year (<= 13 months)",
	"intl/calendar.Calendar.eastAsianDate":     "scans months in an East Asian calendar year (<= 13 months)",
	"intl/calendar.Calendar.era":               "scans 5 fixed Japanese eras",
	"intl/calendar.Calendar.epochDays":         "sums days of preceding months in a calendar year (<= 12 months)",
	"intl/calendar.Calendar.yearOfEra":         "scans 5 fixed Japanese eras",
	"intl/calendar.Calendar.maxDaysInMonth":    "fixed 60-year window around 1972",
	"intl/calendar.simpleEastAsianYear":        "advances across at most 3 pre-new-year and 13 in-year lunar months",
	"intl/calendar.hebrew.yearOf":              "adjusts linear Hebrew year estimate by at most 1-2 years",
	"intl/calendar.persian.yearOf":             "adjusts linear Persian year estimate by at most 1-2 years",
	"intl/calendar.tabularHijri.yearOf":        "adjusts linear Hijri year estimate by at most 1-2 years",
	"intl/calendar.umalqura.yearOf":            "adjusts tabular Hijri year estimate by at most 1-2 years",
	"intl/calendar.Calendar.latestInISOYear":   "scans calendar years overlapping a single ISO year (<= 3 years)",
	"intl/calendar.Calendar.referenceDay":      "scans fixed 1900..1972 and 1973..2035 reference year ranges (<= 140 years)",
	"intl/calendar.Calendar.balanceMonths":     "adjusts mean-months-per-year estimate by a few years",
	"intl/calendar.temporalCalendar.DateUntil": "adjusts year/month difference from within 2 years/months or 1 year (<= 14 steps)",

	// intl/plural
	"intl/plural.lookupKey":        "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/plural.rules":            "parses fixed CLDR plural rule string for a locale (<= 5 categories, cached)",
	"intl/plural.parseCondition":   "parses fixed CLDR plural rule or/and clauses (cached)",
	"intl/plural.parseRelation":    "parses fixed CLDR plural rule relation ranges (cached)",
	"intl/plural.trimLeftZeros":    "inner loop scans at most pollStep bytes per poll in outer loop",
	"intl/plural.trimRightZeros":   "inner loop scans at most pollStep bytes per poll in outer loop",
	"intl/plural.relation.matches": "checks fixed CLDR plural relation ranges for a single rule",
	"intl/plural.Categories":       "iterates over 6 fixed plural categories and <= 5 locale rules",
	"intl/plural.rangeTable":       "parses fixed CLDR plural range table (<= 36 entries, cached)",

	// intl/number
	"intl/number.newLocaleData":                 "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/number.localeData.lookup":             "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/number.localeData.currencySymbol":     "checks 2 numbering systems (locale default and latn)",
	"intl/number.compact.exponentForMagnitude":  "scans magnitudes from min(mag, 19) down to 3 (<= 17 iterations)",
	"intl/number.positiveSubpattern":            "scans fixed CLDR number pattern string",
	"intl/number.skipDecimalDigits":             "inner loop scans at most scanStep bytes per poll in outer loop",
	"intl/number.skipRadixDigits":               "inner loop scans at most scanStep bytes per poll in outer loop",
	"intl/number.trimLeftZeros":                 "inner loop scans at most scanStep bytes per poll in outer loop",
	"intl/number.trimRightZeros":                "inner loop scans at most scanStep bytes per poll in outer loop",
	"intl/number.parseExponent":                 "guarded by len(e) <= maxExpDigits (16)",
	"intl/number.mulSmall":                      "drains carry from small rounding increment (<= 4 decimal digits)",
	"intl/number.toRawPrecision":                "trims at most maxP - minP trailing zeros (<= 20 significant digits)",
	"intl/number.toRawFixed":                    "trims at most maxF - minF trailing zeros (<= 100 fraction digits)",
	"intl/number.isZeroDecimal":                 "scans formatted scientific/compact decimal; exits within minIntDigits (<= 21) + maxFracDigits (<= 100) bytes",
	"intl/number.withAffixOf":                   "copies tokens from fixed CLDR number pattern prefix/suffix",
	"intl/number.Formatter.affixParts":          "converts tokens of a fixed CLDR number pattern affix",
	"intl/number.appendAffixParts":              "iterates over fixed 3-element Part slice",
	"intl/number.DigitsOf":                      "extracts 10 digits of a CLDR numbering system",
	"intl/number.Formatter.writeTransliterated": "transliterates a single CLDR digit group (<= 4 digits); outer group loop polls",
	"intl/number.subpattern.has":                "scans tokens of a fixed CLDR number subpattern",
	"intl/number.splitUnquoted":                 "splits a fixed CLDR number pattern string",
	"intl/number.parseSubpattern":               "parses a fixed CLDR number subpattern string",
	"intl/number.parseAffix":                    "parses a fixed CLDR number affix string",
	"intl/number.pattern.affix":                 "processes tokens of a fixed CLDR number pattern affix",
	"intl/number.codePoints":                    "counts runes in fixed CLDR middle/outer affix parts (not digit parts)",
	"intl/number.hasNonSignAffix":               "scans fixed CLDR middle affix parts (not digit parts)",

	// intl/date
	"intl/date.localeChainFor":                     "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/date.localeData.lookupStatus":            "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/date.localeData.calendar":                "checks <= 2 fixed CLDR calendar tables",
	"intl/date.localeData.calendarFields":          "reads fixed CLDR calendar fields across <= 2 tables and <= ~4 parent locales",
	"intl/date.sortedKeys":                         "copies keys of fixed CLDR date/interval format map for one locale",
	"intl/date.Formatter.FormatLocaleText":         "concatenates parts of a fixed CLDR date-time pattern",
	"intl/date.Formatter.Format":                   "post-processes parts of a fixed CLDR date-time pattern",
	"intl/date.Formatter.formatItems":              "formats items of a fixed CLDR date-time pattern",
	"intl/date.Formatter.formatFieldParts":         "formats items of a fixed CLDR date-time pattern",
	"intl/date.Formatter.field":                    "pads fractional seconds to pattern S width (<= 3 digits)",
	"intl/date.dayPeriodRulesOf":                   "walks resolved available CLDR locale subtags and parses fixed CLDR day period rules",
	"intl/date.periodOfHour":                       "scans fixed CLDR day period rules for one locale (<= 8 rules)",
	"intl/date.hasRule":                            "scans fixed CLDR day period rules for one locale (<= 8 rules)",
	"intl/date.newGenerator":                       "loads fixed CLDR available formats for a locale/calendar (cached)",
	"intl/date.generator.add":                      "deduplicates against fixed CLDR pattern list for one locale (cached)",
	"intl/date.generator.bestRaw":                  "scores fixed CLDR patterns for one locale",
	"intl/date.generator.mapHourLetters":           "maps hour letters of a bounded ECMA-402/CLDR skeleton",
	"intl/date.generator.bestAppending":            "clears at least one bit of the 16-bit missing-fields mask per iteration",
	"intl/date.generator.adjust":                   "adjusts items of a fixed CLDR date-time pattern",
	"intl/date.newIntervalInfo":                    "loads fixed CLDR interval formats for a locale/calendar (cached)",
	"intl/date.skeletonWidths":                     "counts letters in a bounded ECMA-402/CLDR date skeleton",
	"intl/date.intervalInfo.bestSkeleton":          "scores fixed CLDR interval skeletons for one locale",
	"intl/date.rangeFormat.normalizeHours":         "scans a bounded ECMA-402/CLDR date skeleton",
	"intl/date.splitSkeleton":                      "splits a bounded ECMA-402/CLDR date skeleton",
	"intl/date.splitInterval":                      "splits a fixed CLDR interval pattern",
	"intl/date.adjustWidths":                       "adjusts field widths of a fixed CLDR interval pattern",
	"intl/date.replaceUnquotedFields":              "checks 4 fixed letter replacements and updates a fixed CLDR interval pattern",
	"intl/date.newRangeFormat":                     "iterates over fixed 3- or 4-element calendar field lists",
	"intl/date.isFieldIgnored":                     "scans items of a fixed CLDR date pattern",
	"intl/date.fractionalSecondDiffers":            "scans items of a fixed CLDR date pattern",
	"intl/date.Formatter.flexibleDayPeriodDiffers": "scans items of a fixed CLDR date pattern",
	"intl/date.Formatter.timeZoneDiffers":          "scans items of a fixed CLDR date pattern",
	"intl/date.fallbackReversed":                   "scans fixed CLDR interval fallback message pattern",
	"intl/date.Formatter.FormatRange":              "wraps parts of a fixed CLDR date-time pattern with shared source",
	"intl/date.Formatter.fallback":                 "substitutes {0}/{1} in fixed CLDR interval fallback/dateTime pattern",
	"intl/date.splitMessage":                       "splits fixed CLDR date-time message pattern on {0}/{1}",
	"intl/date.mergeLiterals":                      "merges adjacent literal parts of a formatted date range",
	"intl/date.withSources":                        "assigns startRange/endRange/shared sources over bounded date range parts",
	"intl/date.hourCycleOf":                        "scans items of a fixed CLDR date-time pattern",
	"intl/date.replaceHourCycle":                   "replaces hour letters in a fixed CLDR date-time pattern",
	"intl/date.skeletonFor":                        "emits FractionalSecondDigits 'S' letters (<= 3)",
	"intl/date.generator.timeStylePattern":         "rewrites hour letters in a fixed CLDR time-style skeleton",
	"intl/date.Format.Components":                  "extracts ECMA-402 components from a fixed CLDR date-time pattern",
	"intl/date.parsePattern":                       "parses a fixed CLDR date-time pattern or bounded skeleton",
	"intl/date.appendItems":                        "appends items of a fixed CLDR date-time pattern",
	"intl/date.pattern.hasField":                   "scans items of a fixed CLDR date-time pattern",
	"intl/date.pattern.hasLiteralRune":             "scans items of a fixed CLDR date-time pattern",
	"intl/date.pattern.String":                     "serializes items of a fixed CLDR date-time pattern",
	"intl/date.quoteLiteral":                       "quotes a literal segment of a fixed CLDR date-time pattern",
	"intl/date.substituteMessage":                  "substitutes {0}/{1}/{2} in fixed CLDR date-time message pattern",
	"intl/date.formatMessage":                      "substitutes {0}/{1}/{2} in fixed CLDR GMT message pattern",
	"intl/date.HourCycles":                         "scans fixed CLDR allowed hour symbols for a region (<= 4 entries)",
	"intl/date.TemporalComponents":                 "iterates over fixed ECMA-402 Temporal date-time component lists (<= 9 items)",
	"intl/date.Format.Adjust":                      "iterates over 11 fixed ECMA-402 component names and allowed subset",
	"intl/date.canonicalIndex":                     "scans fixed fieldTypes table (~50 entries)",
	"intl/date.newSkeletonItems":                   "processes items of a fixed CLDR pattern or bounded skeleton",
	"intl/date.skeleton.base":                      "emits base letters for fixed fieldCount (16) skeleton fields",
	"intl/date.skeleton.String":                    "emits letters for fixed fieldCount (16) skeleton fields",
	"intl/date.countryOf":                          "builds zone-to-country map once over fixed IANA primary zones via sync.Once",
	"intl/date.metazoneOf":                         "scans fixed CLDR metazone usage intervals for a single time zone",
	"intl/date.zoneFormatter.gmt":                  "formats fixed CLDR GMT offset pattern (+HH:mm)",
	"intl/date.padUint":                            "pads formatted date/time uint to width w (<= 4)",

	// intl/displaynames
	"intl/displaynames.Names.Language": "canonical tags have unique variants and exit on first unknown variant, bounding iterations by fixed CLDR variant table",
	"intl/displaynames.replacePair":    "substitutes {0}/{1} in fixed CLDR locale display pattern",

	// intl/list
	"intl/list.nextPlaceable":      "scans fixed CLDR list pattern string",
	"intl/list.parseNestedPattern": "parses fixed CLDR list pattern string",
	"intl/list.appendNestedPieces": "appends pieces of a fixed CLDR list pattern (<= 3 pieces)",
	"intl/list.deconstruct":        "deconstructs fixed CLDR list pattern string",

	// intl/duration
	"intl/duration.Duration.sign":           "scans 10 fixed duration unit fields",
	"intl/duration.withUnit":                "tags parts of a single formatted float64 duration unit",
	"intl/duration.Formatter.formatNumeric": "tags parts of a single ungrouped numeric duration unit (<= 5 parts)",
	"intl/duration.Formatter.listParts":     "formats list of at most 10 duration units",

	// intl/segment
	"intl/segment.appendCJBreaks":      "inner loops bounded by maxWord constant; outer loop polls",
	"intl/segment.loadTrie":            "decompresses embedded static word-break dictionary once per process via sync.OnceValue",
	"intl/segment.wordTrie.candidates": "walks fixed dictionary wordTrie; bounded by trie depth (max word length)",
	"intl/segment.wordTrie.chooseWord": "iterates over dictionary word candidates at one position (bounded by trie depth)",

	// builtin/intl
	"builtin/intl.createCollator":                    "iterates over 3 fixed caseFirst values",
	"builtin/intl.lastStarter":                       "scans backward within a single caseChunk (<= 65536 bytes); outer chunk loop polls",
	"builtin/intl.createDateTimeFormat":              "iterates over 11 fixed ECMA-402 DateTimeFormat component options",
	"builtin/intl.dateTimeFormatData.formatDateTime": "concatenates parts of a fixed CLDR date-time pattern",
	"builtin/intl.dateTimeFormatFormatRange":         "concatenates parts of a fixed CLDR date-time range pattern",
	"builtin/intl.isASCII":                           "only called on 2-, 3-, or 4-byte region/script codes",
	"builtin/intl.toDurationRecord":                  "reads 10 fixed ECMA-402 duration fields",
	"builtin/intl.durationFormatData.format":         "concatenates parts of a formatted duration (<= 10 units)",
	"builtin/intl.greekUpper":                        "iterates over NFD combining marks of a single rune (<= 4 marks); outer loop polls",
	"builtin/intl.intlSupportedValuesOf":             "copies fixed CLDR currency code table (~300 entries)",
	"builtin/intl.listFormatFormat":                  "backs up at most 3 UTF-8/WTF-8 continuation bytes; outer chunk loop polls",
	"builtin/intl.resolvedOptions":                   "populates fixed small list of resolvedOptions key-value pairs (<= 16 pairs)",
	"builtin/intl.asciiLower":                        "chunked inner loops bounded by chunk (<= 65536 bytes); outer loop polls",
	"builtin/intl.parseVariants":                     "inner loop scans at most 9 bytes per variant subtag; outer loop polls",
	"builtin/intl.newLocale":                         "merges at most 7 Intl.Locale option keywords into tag",
	"builtin/intl.localeGetWeekInfo":                 "copies at most 7 weekend day numbers",
	"builtin/intl.relativeTimeFormatData.partition":  "substitutes formatted float64 parts into fixed CLDR relative-time pattern",
	"builtin/intl.relativeTimeFormatFormat":          "concatenates parts of a single formatted relative time",
	"builtin/intl.segmentsData.unitToByte":           "binary-searches checkpoint table then scans within one segmentBlockBytes (4096-byte) block",
	"builtin/intl.segmentsData.byteToUnit":           "binary-searches checkpoint table then scans within one segmentBlockBytes (4096-byte) block",

	// internal/datetime
	"datetime.YearFromTime":             "adjusts floor year estimate by at most 1-2 years",
	"datetime.monthFromTime":            "scans at most 11 months (month < 11)",
	"datetime.pad":                      "zero-pads date/time fields to fixed width <= 6",
	"datetime.scanner.fixed":            "reads fixed-width digit fields (n <= 6)",
	"datetime.zoneIDs":                  "runs once via sync.Once over static IANA zone tables",
	"datetime.isZoneName":               "guarded by len(name) <= maxZoneNameLength (64 bytes)",
	"datetime.PrimaryZones":             "copies static IANA zoneTab table",
	"datetime.ZonesOfCountry":           "scans static IANA zoneTab table",
	"datetime.parseTZifBlock":           "parses cached host TZif database file (typecnt <= 256)",
	"datetime.readCString":              "scans NUL-terminated abbreviation in cached host TZif file",
	"datetime.parsePOSIXName":           "parses short POSIX TZ abbreviation in cached host TZif footer",
	"datetime.parsePOSIXInt":            "parses at most maxDigits (<= 3) digits in cached host TZif footer",
	"datetime.gregorianYearFromUnixSec": "adjusts floor year estimate by at most 1-2 years",
	"datetime.posixTZ.lookup":           "scans fixed 5-year window and at most one 400-year Gregorian cycle",
	"datetime.tzifZone.nextTransition":  "scans explicit transitions of a cached host TZif file",
	"datetime.tzifZone.prevTransition":  "scans explicit transitions of a cached host TZif file",
	"datetime.UTC":                      "advances across transitions in a fixed 48-hour window",
	"datetime.nextOffsetChange":         "samples a fixed 48-hour window in 1-hour steps (<= 48 iterations)",
	"datetime.offsetChange":             "binary-searches a 3600-second interval (<= 12 iterations)",

	// internal/wtf8
	"wtf8.isCanonical":          "ekumavalidate-only canonical WTF-8 assertion helper",
	"wtf8.ChunkEnd":             "backs up at most 3 bytes to a UTF-8/WTF-8 code point boundary",
	"wtf8.IsASCII":              "low-level byte scan primitive; callers chunk large strings",
	"wtf8.lenChunk":             "measures UTF-16 length of a single chunk (<= pollChunk)",
	"wtf8.CountCodePoints":      "low-level code point count primitive; callers chunk large strings",
	"wtf8.Seek":                 "low-level UTF-16 offset seek primitive; callers chunk large strings",
	"wtf8.compare":              "low-level string comparison primitive; ComparePoller chunks large strings",
	"wtf8.compareUnits":         "low-level string comparison primitive; ComparePoller chunks large strings",
	"wtf8.DisplayUTF8":          "bounded by caller-provided maxBytes diagnostic limit",
	"wtf8.FromValidUTF8":        "converts bounded or context-free Go string to WTF-8",
	"wtf8.Buffer.writeRepeated": "low-level unpolled buffer helper; polled callers use LimitedBuffer.TryWriteRepeated",
	"wtf8.FromUTF16":            "low-level UTF-16 conversion primitive; callers chunk large slices",
	"wtf8.AppendUTF16":          "low-level UTF-16 conversion primitive; callers chunk large slices",

	// internal/bytecode
	"bytecode.disassemble":           "diagnostic bytecode disassembler; not reachable from JS execution",
	"bytecode.disassembler.function": "diagnostic bytecode disassembler; not reachable from JS execution",
	"bytecode.disassembler.code":     "diagnostic bytecode disassembler; not reachable from JS execution",
	"bytecode.disassembler.operand":  "diagnostic bytecode disassembler; not reachable from JS execution",
	"bytecode.appendEscaped":         "diagnostic bytecode disassembler; not reachable from JS execution",
	"bytecode.mayReadRange":          "operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)",
	"bytecode.MayWriteRange":         "operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)",
	"bytecode.operands.covers":       "operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)",
	"bytecode.TrimClear":             "compiler basic-block clear trimming bounded by basic block length",
	"bytecode.operands.readMask":     "operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)",
	"bytecode.isArrayIndexKey":       "bounded by canonical array index length <= 10 digits",
	"compiler.targetsOf":             "iterates at most 5 operand field bits in uint8 target mask",
	"compiler.writtenRegs":           "iterates at most 5 operand field bits in uint8 count mask",
	"bytecode.validate":              "ekumavalidate-only bytecode verifier",
	"bytecode.validateFunc":          "ekumavalidate-only bytecode verifier",
	"bytecode.validator.funcFields":  "ekumavalidate-only bytecode verifier",
	"bytecode.validator.instr":       "ekumavalidate-only bytecode verifier",
	"bytecode.validator.special":     "ekumavalidate-only bytecode verifier",
	"bytecode.validator.handlers":    "ekumavalidate-only bytecode verifier",
	"bytecode.validator.positions":   "ekumavalidate-only bytecode verifier",

	// internal/waiterlist
	"waiterlist.Lists.removeFirst": "waiter list maintenance under Atomics mutex lock; cannot panic with InterruptSignal",
	"waiterlist.Lists.Sweep":       "waiter list maintenance under Atomics mutex lock; cannot panic with InterruptSignal",
	"waiterlist.list.sweep":        "waiter list maintenance under Atomics mutex lock; cannot panic with InterruptSignal",
}

// unpolledLoopAllowlistDarwin lists darwin-only functions whose loops have been verified to be
// bounded by a constant or structural invariant without calling a cancellation poller directly.
var unpolledLoopAllowlistDarwin = map[string]string{
	"intl/locale.systemLocale": "scans NUL-terminated macOS CoreFoundation current locale identifier",
}

var unpolledLoopAllowlistNotJS = map[string]string{
	"datetime.parseZipIndex":    "scans host ZONEINFO zip EOCD and Central Directory once per archive",
	"datetime.findZoneInDir":    "walks path components of an allowlisted IANA zone ID in host zoneinfo dirs",
	"datetime.asciiEqualFold":   "compares short host zoneinfo directory entry names",
	"datetime.zoneNameFromPath": "scans host TZ or zoneinfo file path for zoneinfo/ boundary",
}

var unpolledLoopAllowlistJS = map[string]string{
	"datetime.addPlatformZoneIDs": "runs once via sync.Once over host Intl.supportedValuesOf(\"timeZone\")",
}

// TestRuntimeLoopPolling enforces default-deny loop polling across JS-input-facing runtime
// packages. Every ForStmt and RangeStmt must either call a recognized polling function/method
// (or 1-hop polling helper), have a provably bounded iteration count in AST/types, or belong
// to a function in unpolledLoopAllowlist with an explicit constant/structural bound.
func TestRuntimeLoopPolling(t *testing.T) {
	t.Parallel()
	checkJustification := func(listName string, list map[string]string) {
		for name, reason := range list {
			lower := strings.ToLower(reason)
			if strings.Contains(lower, "fast path") || strings.Contains(lower, "convenience") {
				t.Errorf("%s[%q] uses forbidden justification %q", listName, name, reason)
			}
		}
	}
	checkJustification("unpolledLoopAllowlist", unpolledLoopAllowlist)
	checkJustification("unpolledLoopAllowlistDarwin", unpolledLoopAllowlistDarwin)
	checkJustification("unpolledLoopAllowlistNotJS", unpolledLoopAllowlistNotJS)
	checkJustification("unpolledLoopAllowlistJS", unpolledLoopAllowlistJS)

	checkAllPrograms(t, func(t *testing.T, prog *program) {
		allowlist := maps.Clone(unpolledLoopAllowlist)
		if prog.goos == "darwin" || prog.goos == "ios" {
			maps.Copy(allowlist, unpolledLoopAllowlistDarwin)
		}
		if prog.goos == "js" {
			maps.Copy(allowlist, unpolledLoopAllowlistJS)
		} else {
			maps.Copy(allowlist, unpolledLoopAllowlistNotJS)
		}

		// Core polling functions and methods.
		corePollFuncs := map[types.Object]bool{}
		for _, name := range []string{
			"agent.Poll",
			"agent.PollAt",
			"agent.PollStep",
			"Poller.Poll",
			"Poller.PollAtIndex",
			"ExecutionContext.proxyEnter",
			"ExecutionContext.pushNative",
			"agent.pushFrame",
		} {
			for _, obj := range prog.function(t, name) {
				corePollFuncs[used(obj)] = true
			}
		}
		for _, fn := range pollPacerMethods(t, prog) {
			corePollFuncs[used(fn)] = true
		}
		for _, p := range prog.pkgs {
			if p.path != modulePath+"/internal/poll" {
				continue
			}
			if tn, ok := p.pkg.Scope().Lookup("Poller").(*types.TypeName); ok {
				if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
					for m := range iface.Methods() {
						if m.Name() == "Poll" {
							corePollFuncs[used(m)] = true
						}
					}
				}
			}
			if tn, ok := p.pkg.Scope().Lookup("Func").(*types.TypeName); ok {
				if named, ok := tn.Type().(*types.Named); ok {
					for m := range named.Methods() {
						if m.Name() == "Poll" {
							corePollFuncs[used(m)] = true
						}
					}
				}
			}
			break
		}

		calleeIdent := func(expr ast.Expr) *ast.Ident {
			switch fun := ast.Unparen(expr).(type) {
			case *ast.Ident:
				return fun
			case *ast.SelectorExpr:
				return fun.Sel
			case *ast.IndexExpr:
				switch x := ast.Unparen(fun.X).(type) {
				case *ast.Ident:
					return x
				case *ast.SelectorExpr:
					return x.Sel
				}
			case *ast.IndexListExpr:
				switch x := ast.Unparen(fun.X).(type) {
				case *ast.Ident:
					return x
				case *ast.SelectorExpr:
					return x.Sel
				}
			}
			return nil
		}

		isDirectPollCall := func(p *checkedPackage, call *ast.CallExpr, pollSet map[types.Object]bool) bool {
			id := calleeIdent(call.Fun)
			if id == nil {
				return false
			}
			obj := used(p.info.Uses[id])
			if pollSet[obj] {
				return true
			}
			// Calling a func() parameter, variable, or field named poll counts as polling.
			if v, ok := obj.(*types.Var); ok && v.Name() == "poll" {
				if sig, ok := v.Type().Underlying().(*types.Signature); ok && sig.Params().Len() == 0 && sig.Results().Len() == 0 {
					return true
				}
			}
			return false
		}

		// Register package-local step/enter pollers into corePollFuncs.
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					if packageLocalPollStepNames[shortOwner(p, fn)] {
						corePollFuncs[used(fobj)] = true
					}
				}
			}
		}

		// Build 1-hop polling helper set: functions whose body directly calls a core poller.
		pollFuncs := maps.Clone(corePollFuncs)
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					hasCorePoll := false
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						if hasCorePoll {
							return false
						}
						if _, isLit := n.(*ast.FuncLit); isLit {
							return false
						}
						if call, ok := n.(*ast.CallExpr); ok && isDirectPollCall(p, call, corePollFuncs) {
							hasCorePoll = true
							return false
						}
						return true
					})
					if hasCorePoll {
						pollFuncs[used(fobj)] = true
					}
				}
			}
		}

		constIntVal := func(p *checkedPackage, expr ast.Expr) (int64, bool) {
			if expr == nil {
				return 0, false
			}
			tv, ok := p.info.Types[expr]
			if !ok || tv.Value == nil || tv.Value.Kind() != constant.Int {
				return 0, false
			}
			return constant.Int64Val(tv.Value)
		}

		fixedArrayBound := func(p *checkedPackage, expr ast.Expr) (int64, bool) {
			if expr == nil {
				return 0, false
			}
			t := p.info.TypeOf(expr)
			if t == nil {
				return 0, false
			}
			t = types.Unalias(t)
			if ptr, ok := t.(*types.Pointer); ok {
				t = types.Unalias(ptr.Elem())
			}
			if arr, ok := t.(*types.Array); ok {
				return arr.Len(), true
			}
			// Constant string literal (e.g. for _, c := range "abc")
			if tv, ok := p.info.Types[expr]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
				return int64(len(constant.StringVal(tv.Value))), true
			}
			return 0, false
		}

		isSmallConstExpr := func(p *checkedPackage, expr ast.Expr, limit int64) bool {
			if v, ok := constIntVal(p, expr); ok && v >= 0 && v <= limit {
				return true
			}
			// len(fixedArray)
			if call, ok := ast.Unparen(expr).(*ast.CallExpr); ok && len(call.Args) == 1 {
				if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
					if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "len" {
						if n, ok := fixedArrayBound(p, call.Args[0]); ok && n <= limit {
							return true
						}
					}
				}
			}
			return false
		}

		// Checks whether expr is bounded by <= limit (either constant, len(fixedArray), or min(..., <= limit)).
		var isBoundedBy func(p *checkedPackage, expr ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr, depth int) bool
		isBoundedBy = func(p *checkedPackage, expr ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr, depth int) bool {
			if expr == nil || depth > 4 {
				return false
			}
			expr = ast.Unparen(expr)
			if isSmallConstExpr(p, expr, limit) {
				return true
			}
			if id, ok := expr.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok && blockVars[v] != nil {
					return isBoundedBy(p, blockVars[v], limit, blockVars, depth+1)
				}
				return false
			}
			if call, ok := expr.(*ast.CallExpr); ok {
				if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
					if bi, ok := p.info.Uses[id].(*types.Builtin); ok {
						switch bi.Name() {
						case "min":
							for _, arg := range call.Args {
								if isBoundedBy(p, arg, limit, blockVars, depth+1) {
									return true
								}
							}
						case "len":
							if len(call.Args) == 1 {
								if n, ok := fixedArrayBound(p, call.Args[0]); ok && n <= limit {
									return true
								}
							}
						}
					}
				}
			}
			return false
		}

		// Checks whether expr is base + K (or min(base + K, ...)) where K <= limit.
		isOffsetBounded := func(p *checkedPackage, base ast.Expr, bound ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr) bool {
			baseID, baseIsID := ast.Unparen(base).(*ast.Ident)
			var baseVar *types.Var
			if baseIsID {
				baseVar, _ = p.info.Uses[baseID].(*types.Var)
			}
			var check func(e ast.Expr, depth int) bool
			check = func(e ast.Expr, depth int) bool {
				if e == nil || depth > 4 {
					return false
				}
				e = ast.Unparen(e)
				if id, ok := e.(*ast.Ident); ok {
					if v, ok := p.info.Uses[id].(*types.Var); ok && blockVars[v] != nil {
						return check(blockVars[v], depth+1)
					}
					return false
				}
				if call, ok := e.(*ast.CallExpr); ok {
					if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
						if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "min" {
							for _, arg := range call.Args {
								if check(arg, depth+1) {
									return true
								}
							}
						}
					}
					return false
				}
				if bin, ok := e.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
					// base + delta or delta + base
					matchesBase := func(side ast.Expr) bool {
						if baseVar == nil {
							return false
						}
						if sid, ok := ast.Unparen(side).(*ast.Ident); ok {
							return p.info.Uses[sid] == baseVar
						}
						return false
					}
					if matchesBase(bin.X) && isBoundedBy(p, bin.Y, limit, blockVars, 0) {
						return true
					}
					if matchesBase(bin.Y) && isBoundedBy(p, bin.X, limit, blockVars, 0) {
						return true
					}
				}
				return false
			}
			return check(bound, 0)
		}

		// Checks whether expr is a slice expression s[lo:hi] bounded to <= maxChunk in the same block.
		isChunkReslice := func(p *checkedPackage, sliceExpr *ast.SliceExpr, blockVars map[*types.Var]ast.Expr) bool {
			const maxChunk = int64(storage.PollChunk)
			if sliceExpr.High == nil {
				return false
			}
			if sliceExpr.Low == nil {
				if isBoundedBy(p, sliceExpr.High, maxChunk, blockVars, 0) {
					return true
				}
			} else if isOffsetBounded(p, sliceExpr.Low, sliceExpr.High, maxChunk, blockVars) {
				return true
			}
			if hi, ok := constIntVal(p, sliceExpr.High); ok && hi <= maxChunk {
				return true
			}
			return false
		}

		isChunkSliceExpr := func(p *checkedPackage, expr ast.Expr, blockVars map[*types.Var]ast.Expr) bool {
			expr = ast.Unparen(expr)
			if se, ok := expr.(*ast.SliceExpr); ok && isChunkReslice(p, se, blockVars) {
				return true
			}
			if id, ok := expr.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok && blockVars[v] != nil {
					if se, ok := ast.Unparen(blockVars[v]).(*ast.SliceExpr); ok && isChunkReslice(p, se, blockVars) {
						return true
					}
				}
			}
			return false
		}

		// Flatten top-level && conjuncts in a condition expression.
		var conjuncts func(e ast.Expr) []ast.Expr
		conjuncts = func(e ast.Expr) []ast.Expr {
			e = ast.Unparen(e)
			if bin, ok := e.(*ast.BinaryExpr); ok && bin.Op == token.LAND {
				return append(conjuncts(bin.X), conjuncts(bin.Y)...)
			}
			return []ast.Expr{e}
		}

		// mutatedVars collects variables mutated or having their address taken within root.
		mutatedVars := func(p *checkedPackage, root ast.Node) map[*types.Var]bool {
			if root == nil {
				return nil
			}
			var mutated map[*types.Var]bool
			mark := func(v *types.Var) {
				if v == nil {
					return
				}
				if mutated == nil {
					mutated = map[*types.Var]bool{}
				}
				mutated[v] = true
			}
			markIdent := func(expr ast.Expr) {
				if id, ok := ast.Unparen(expr).(*ast.Ident); ok {
					if v, ok := p.info.Uses[id].(*types.Var); ok {
						mark(v)
					}
				}
			}
			ast.Inspect(root, func(n ast.Node) bool {
				switch s := n.(type) {
				case *ast.AssignStmt:
					for _, lhs := range s.Lhs {
						markIdent(lhs)
					}
				case *ast.IncDecStmt:
					markIdent(s.X)
				case *ast.RangeStmt:
					if s.Tok == token.ASSIGN {
						markIdent(s.Key)
						markIdent(s.Value)
					}
				case *ast.UnaryExpr:
					if s.Op == token.AND {
						markIdent(s.X)
					}
				}
				return true
			})
			return mutated
		}

		exprMentionsAnyVar := func(p *checkedPackage, expr ast.Expr, vars map[*types.Var]bool) bool {
			if expr == nil || len(vars) == 0 {
				return false
			}
			found := false
			ast.Inspect(expr, func(n ast.Node) bool {
				if found {
					return false
				}
				if id, ok := n.(*ast.Ident); ok {
					if v, ok := p.info.Uses[id].(*types.Var); ok && vars[v] {
						found = true
						return false
					}
				}
				return true
			})
			return found
		}

		isProvablyBoundedLoop := func(p *checkedPackage, loop ast.Node, blockVars map[*types.Var]ast.Expr) bool {
			const maxIter = int64(poll.Interval)
			switch l := loop.(type) {
			case *ast.RangeStmt:
				if n, ok := fixedArrayBound(p, l.X); ok && n <= maxIter {
					return true
				}
				if isBoundedBy(p, l.X, maxIter, blockVars, 0) {
					return true
				}
				if isChunkSliceExpr(p, l.X, blockVars) {
					return true
				}
				return false
			case *ast.ForStmt:
				if l.Init == nil || l.Cond == nil || l.Post == nil {
					return false
				}
				initAssign, ok := l.Init.(*ast.AssignStmt)
				if !ok || (initAssign.Tok != token.DEFINE && initAssign.Tok != token.ASSIGN) || len(initAssign.Lhs) != 1 || len(initAssign.Rhs) != 1 {
					return false
				}
				initID, ok := ast.Unparen(initAssign.Lhs[0]).(*ast.Ident)
				if !ok {
					return false
				}
				var loopVar *types.Var
				if def, ok := p.info.Defs[initID].(*types.Var); ok {
					loopVar = def
				} else if use, ok := p.info.Uses[initID].(*types.Var); ok {
					loopVar = use
				}
				if loopVar == nil {
					return false
				}
				bodyMutated := mutatedVars(p, l.Body)
				if bodyMutated[loopVar] {
					return false
				}
				postMutated := mutatedVars(p, l.Post)
				delete(postMutated, loopVar)

				initVal, initIsConst := constIntVal(p, initAssign.Rhs[0])

				incOK := false
				decOK := false
				switch post := l.Post.(type) {
				case *ast.IncDecStmt:
					if pid, ok := ast.Unparen(post.X).(*ast.Ident); ok && p.info.Uses[pid] == loopVar {
						incOK = post.Tok == token.INC
						decOK = post.Tok == token.DEC
					}
				case *ast.AssignStmt:
					if len(post.Lhs) == 1 && len(post.Rhs) == 1 {
						if pid, ok := ast.Unparen(post.Lhs[0]).(*ast.Ident); ok && p.info.Uses[pid] == loopVar {
							if step, ok := constIntVal(p, post.Rhs[0]); ok && step > 0 {
								incOK = post.Tok == token.ADD_ASSIGN
								decOK = post.Tok == token.SUB_ASSIGN
							}
						}
					}
				}

				for _, conj := range conjuncts(l.Cond) {
					condBin, ok := ast.Unparen(conj).(*ast.BinaryExpr)
					if !ok {
						continue
					}
					lhsID, ok := ast.Unparen(condBin.X).(*ast.Ident)
					if !ok || p.info.Uses[lhsID] != loopVar {
						continue
					}
					if exprMentionsAnyVar(p, condBin.Y, bodyMutated) || exprMentionsAnyVar(p, condBin.Y, postMutated) {
						continue
					}
					switch condBin.Op {
					case token.LSS, token.LEQ:
						if !incOK {
							continue
						}
						if initIsConst {
							if bound, ok := constIntVal(p, condBin.Y); ok {
								span := bound - initVal
								if condBin.Op == token.LEQ {
									span++
								}
								if span >= 0 && span <= maxIter {
									return true
								}
							}
							if initVal >= 0 && isBoundedBy(p, condBin.Y, maxIter, blockVars, 0) {
								return true
							}
							if initVal >= 0 {
								if call, ok := ast.Unparen(condBin.Y).(*ast.CallExpr); ok && len(call.Args) == 1 {
									if cid, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
										if bi, ok := p.info.Uses[cid].(*types.Builtin); ok && bi.Name() == "len" && isChunkSliceExpr(p, call.Args[0], blockVars) {
											return true
										}
									}
								}
							}
						}
						// for i := base; i < end; i++ where end = min(base+K, ...)
						if isOffsetBounded(p, initAssign.Rhs[0], condBin.Y, maxIter, blockVars) {
							return true
						}
					case token.GTR, token.GEQ:
						if !decOK {
							continue
						}
						if initIsConst {
							if bound, ok := constIntVal(p, condBin.Y); ok {
								span := initVal - bound
								if condBin.Op == token.GEQ {
									span++
								}
								if span >= 0 && span <= maxIter {
									return true
								}
							}
						}
					}
				}
			}
			return false
		}

		loopPolls := func(p *checkedPackage, loop ast.Node) bool {
			var roots []ast.Node
			switch l := loop.(type) {
			case *ast.ForStmt:
				roots = []ast.Node{l.Cond, l.Post, l.Body}
			case *ast.RangeStmt:
				roots = []ast.Node{l.Body}
			}
			polled := false
			for _, root := range roots {
				if root == nil || polled {
					continue
				}
				ast.Inspect(root, func(n ast.Node) bool {
					if polled {
						return false
					}
					if n != root {
						switch n.(type) {
						case *ast.FuncLit, *ast.ForStmt, *ast.RangeStmt:
							return false
						}
					}
					if call, ok := n.(*ast.CallExpr); ok && isDirectPollCall(p, call, pollFuncs) {
						polled = true
						return false
					}
					return true
				})
			}
			return polled
		}

		usedAllow := map[string]bool{}
		var unpolledCount int

		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !isLoopPollingTargetPkg(p.path) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					owner := shortOwner(p, fn)

					var walkBlock func(stmts []ast.Stmt, parentVars map[*types.Var]ast.Expr)
					walkFuncLits := func(root ast.Node) {
						if root == nil {
							return
						}
						ast.Inspect(root, func(n ast.Node) bool {
							if lit, ok := n.(*ast.FuncLit); ok && lit.Body != nil {
								walkBlock(lit.Body.List, nil)
								return false
							}
							return true
						})
					}
					invalidate := func(blockVars map[*types.Var]ast.Expr, root ast.Node) {
						for v := range mutatedVars(p, root) {
							delete(blockVars, v)
						}
					}
					walkBlock = func(stmts []ast.Stmt, parentVars map[*types.Var]ast.Expr) {
						blockVars := maps.Clone(parentVars)
						if blockVars == nil {
							blockVars = map[*types.Var]ast.Expr{}
						}
						for _, stmt := range stmts {
							if as, ok := stmt.(*ast.AssignStmt); ok {
								for _, rhs := range as.Rhs {
									walkFuncLits(rhs)
									invalidate(blockVars, rhs)
								}
								if (as.Tok == token.DEFINE || as.Tok == token.ASSIGN) && len(as.Lhs) == len(as.Rhs) {
									for j, lhs := range as.Lhs {
										if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
											var v *types.Var
											if def, ok := p.info.Defs[id].(*types.Var); ok {
												v = def
											} else if use, ok := p.info.Uses[id].(*types.Var); ok {
												v = use
											}
											if v != nil {
												if exprMentionsAnyVar(p, as.Rhs[j], map[*types.Var]bool{v: true}) {
													delete(blockVars, v)
												} else {
													blockVars[v] = as.Rhs[j]
												}
											}
										}
									}
								} else {
									invalidate(blockVars, as)
								}
								continue
							}
							switch s := stmt.(type) {
							case *ast.ForStmt:
								walkFuncLits(s.Init)
								walkFuncLits(s.Cond)
								walkFuncLits(s.Post)
								if !loopPolls(p, s) && !isProvablyBoundedLoop(p, s, blockVars) {
									if allowlist[owner] != "" {
										usedAllow[owner] = true
									} else {
										unpolledCount++
										t.Errorf("%v: %s has unpolled for loop", p.fset.Position(s.Pos()), owner)
									}
								}
								walkBlock(s.Body.List, blockVars)
								invalidate(blockVars, s)
							case *ast.RangeStmt:
								walkFuncLits(s.X)
								if !loopPolls(p, s) && !isProvablyBoundedLoop(p, s, blockVars) {
									if allowlist[owner] != "" {
										usedAllow[owner] = true
									} else {
										unpolledCount++
										t.Errorf("%v: %s has unpolled range loop", p.fset.Position(s.Pos()), owner)
									}
								}
								walkBlock(s.Body.List, blockVars)
								invalidate(blockVars, s)
							case *ast.BlockStmt:
								walkBlock(s.List, blockVars)
								invalidate(blockVars, s)
							case *ast.IfStmt:
								walkFuncLits(s.Init)
								walkFuncLits(s.Cond)
								ifVars := maps.Clone(blockVars)
								if s.Init != nil {
									invalidate(ifVars, s.Init)
								}
								walkBlock(s.Body.List, ifVars)
								if s.Else != nil {
									walkBlock([]ast.Stmt{s.Else}, ifVars)
								}
								invalidate(blockVars, s)
							case *ast.SwitchStmt:
								walkFuncLits(s.Init)
								walkFuncLits(s.Tag)
								walkBlock(s.Body.List, blockVars)
								invalidate(blockVars, s)
							case *ast.TypeSwitchStmt:
								walkFuncLits(s.Init)
								walkFuncLits(s.Assign)
								walkBlock(s.Body.List, blockVars)
								invalidate(blockVars, s)
							case *ast.CaseClause:
								for _, expr := range s.List {
									walkFuncLits(expr)
								}
								walkBlock(s.Body, blockVars)
								invalidate(blockVars, s)
							case *ast.SelectStmt:
								walkBlock(s.Body.List, blockVars)
								invalidate(blockVars, s)
							case *ast.CommClause:
								walkFuncLits(s.Comm)
								walkBlock(s.Body, blockVars)
								invalidate(blockVars, s)
							case *ast.LabeledStmt:
								walkBlock([]ast.Stmt{s.Stmt}, blockVars)
								invalidate(blockVars, s)
							default:
								walkFuncLits(stmt)
								invalidate(blockVars, stmt)
							}
						}
					}
					walkBlock(fn.Body.List, nil)
				}
			}
		}
		if unpolledCount > 0 {
			t.Logf("total unpolled loops flagged: %d", unpolledCount)
		}
		for _, name := range slices.Sorted(maps.Keys(allowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no unpolledLoopAllowlist entry", name)
			}
		}
	})
}

// pollingAPINamingAllowlist lists non-test polling lifecycle helpers whose names legitimately
// end in Poll or Polled. Operations must use their default name for the polled version and
// reserve the Unpolled suffix for statically poll-free context-free API paths.
var pollingAPINamingAllowlist = map[string]string{
	"engine.ExecutionContext.canPoll":     "polling lifecycle predicate",
	"engine.ExecutionContext.parsePoll":   "polling lifecycle helper",
	"engine.ExecutionContext.runningPoll": "polling lifecycle helper",
	"engine.Host.EnterPoll":               "polling lifecycle entry",
	"engine.Host.LeavePoll":               "polling lifecycle exit",
	"intl/number.callPoll":                "nil-safe poller invocation helper",
	"numconv.callPoll":                    "nil-safe poller invocation helper",
	"storage.Poller.recordPoll":           "polling instrumentation helper",
}

// TestPollingAPINaming enforces that non-test functions and methods do not add *Poll or *Polled
// variants of operations. Polled behavior belongs on the default name, while statically poll-free
// variants for context-free host APIs use the Unpolled suffix.
func TestPollingAPINaming(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		usedAllow := map[string]bool{}
		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				filename := p.fset.Position(file.Pos()).Filename
				if p.isValidationFile(file) || strings.HasSuffix(filename, "_test.go") {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok {
						continue
					}
					name := fn.Name.Name
					if name == "Poll" {
						continue
					}
					if !strings.HasSuffix(name, "Poll") && !strings.HasSuffix(name, "Polled") {
						continue
					}
					owner := shortOwner(&p, fn)
					if pollingAPINamingAllowlist[owner] != "" {
						usedAllow[owner] = true
					} else {
						t.Errorf("%v: %s uses forbidden *Poll/*Polled suffix; make the default name polled and use *Unpolled only for context-free APIs", p.fset.Position(fn.Pos()), owner)
					}
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(pollingAPINamingAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no pollingAPINamingAllowlist entry", name)
			}
		}
	})
}

// unpolledCallerAllowlist lists non-test functions outside root ekuma and builtin initialization
// that may call *Unpolled helpers (context-free API paths, fixed-constant keys, or error formatting).
var unpolledCallerAllowlist = map[string]string{
	"storage.Error.Error":                         "context-free Go error string formatting",
	"storage.RealmPart.FlushPendingGlobals":       "materializes fixed built-in global names",
	"storage.RealmPart.AppendCanonicalGlobalKeys": "materializes fixed built-in global names",
	"storage.RealmPart.IndexName":                 "clones canonical array-index decimal string (<= 10 bytes)",
	"engine.ExecutionContext.FillBuiltinGlobal":   "builtin initialization with fixed name",
	"engine.ExecutionContext.FillBinaryGlobal":    "builtin initialization with fixed name",
	"engine.ExecutionContext.HostPropKeyValue":    "context-free host API string key conversion",
	"engine.ExecutionContext.NewFunction":         "context-free host API function creation",
	"builtin.method":                              "builtin initialization helper with constant name",
	"builtin.methodWithState":                     "builtin initialization helper with constant name",
	"builtin.constant":                            "builtin initialization helper with constant name",
	"builtin.constructor":                         "builtin initialization helper with constant name",
	"builtin.temporalConstructor":                 "builtin initialization helper with constant name",
	"builtin/intl.InitStringLocale":               "builtin initialization with constant name",
	"builtin/intl.constructor":                    "builtin initialization helper with constant name",
	"builtin/intl.method":                         "builtin initialization helper with constant name",
}

// TestUnpolledCallerBoundary verifies that *Unpolled helpers are called only from other *Unpolled
// functions, context-free API paths, builtin initialization, or explicitly allowlisted helpers.
func TestUnpolledCallerBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		usedAllow := map[string]bool{}
		isBuiltinInitPkg := func(path string) bool {
			return path == modulePath+"/internal/builtin" || path == modulePath+"/internal/builtin/intl"
		}
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					if strings.HasSuffix(fn.Name.Name, "Unpolled") {
						continue
					}
					owner := shortOwner(p, fn)
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						var id *ast.Ident
						switch fun := ast.Unparen(call.Fun).(type) {
						case *ast.Ident:
							id = fun
						case *ast.SelectorExpr:
							id = fun.Sel
						}
						if id == nil {
							return true
						}
						callee, ok := used(p.info.Uses[id]).(*types.Func)
						if !ok || callee.Pkg() == nil || !strings.HasPrefix(callee.Pkg().Path(), modulePath) {
							return true
						}
						if !strings.HasSuffix(callee.Name(), "Unpolled") {
							return true
						}
						if p.path == modulePath {
							return true
						}
						// Builtin initialization may intern constant literal names via InternUnpolled.
						if isBuiltinInitPkg(p.path) && callee.Name() == "InternUnpolled" && len(call.Args) == 1 {
							if tv, ok := p.info.Types[call.Args[0]]; ok && tv.Value != nil {
								return true
							}
							// Also allow small helper wrappers in builtin/builtin.go and builtin/intl/intl.go
							// that only receive constant literal names from init* functions.
							if strings.HasPrefix(fn.Name.Name, "init") || fn.Name.Name == "addMethod" || fn.Name.Name == "addMethodN" || fn.Name.Name == "addConst" || fn.Name.Name == "defineCtor" || fn.Name.Name == "defineAccessor" || fn.Name.Name == "defineMethod" || fn.Name.Name == "getter" {
								return true
							}
						}
						if unpolledCallerAllowlist[owner] != "" {
							usedAllow[owner] = true
						} else {
							t.Errorf("%v: %s calls %s outside context-free API or builtin initialization", p.fset.Position(call.Pos()), owner, callee.Name())
						}
						return true
					})
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(unpolledCallerAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no unpolledCallerAllowlist entry", name)
			}
		}
	})
}
