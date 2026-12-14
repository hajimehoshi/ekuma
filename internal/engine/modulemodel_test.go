// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

type modelEdgePhase uint8

const (
	edgeEager modelEdgePhase = iota
	edgeDeferNoRead
	edgeDeferReadBefore
	edgeDeferReadAfter
	edgeDynImport
	edgeDynDefer
	edgePhaseCount
)

type modelModBehavior uint8

const (
	modSync modelModBehavior = iota
	modTLAMicrotask
	modTLAGate
	modSyncThrow
	modTLAGateThrow
	modReentrantEval
	modReentrantDynImport
	modBehaviorCount
)

type modelEdge struct {
	to    int
	phase modelEdgePhase
}

type modelNode struct {
	behavior     modelModBehavior
	reenterIndex int
	edges        []modelEdge
}

type modelGraph struct {
	nodes               []modelNode
	entry               int
	gateOrder           []int
	loaderReenterOn     int // -1 disables loader-time reentrancy
	loaderReenterTarget int
}

func (g *modelGraph) moduleSource(i int) string {
	n := g.nodes[i]
	var b strings.Builder
	for ei, e := range n.edges {
		switch e.phase {
		case edgeEager:
			fmt.Fprintf(&b, "import * as _e%d from %q;\n", ei, modName(e.to))
		case edgeDeferNoRead, edgeDeferReadBefore, edgeDeferReadAfter:
			fmt.Fprintf(&b, "import defer * as _d%d from %q;\n", ei, modName(e.to))
		}
	}
	fmt.Fprintf(&b, "__log(\"enter:%d\");\n", i)
	fmt.Fprintf(&b, "void import.meta;\n")

	for ei, e := range n.edges {
		switch e.phase {
		case edgeDeferReadBefore:
			fmt.Fprintf(&b, "try { void _d%d.val; __log(\"dreadB:%d->%d\"); } catch (err) { __log(\"derrB:%d->%d:\" + err.name); }\n", ei, i, e.to, i, e.to)
		case edgeDynImport:
			fmt.Fprintf(&b, "__track(import(%q));\n", modName(e.to))
		case edgeDynDefer:
			fmt.Fprintf(&b, "__track(import.defer(%q).then(ns => { try { void ns.val; } catch (err) {} }));\n", modName(e.to))
		}
	}

	switch n.behavior {
	case modSync:
		// Pure synchronous module.
	case modTLAMicrotask:
		b.WriteString("await Promise.resolve();\n")
	case modTLAGate:
		fmt.Fprintf(&b, "await __gate(%d);\n", i)
	case modSyncThrow:
		fmt.Fprintf(&b, "throw new Error(\"sync:%d\");\n", i)
	case modTLAGateThrow:
		fmt.Fprintf(&b, "await __gate(%d);\nthrow new Error(\"async:%d\");\n", i, i)
	case modReentrantEval:
		fmt.Fprintf(&b, "__reenterEval(%d);\n", n.reenterIndex)
	case modReentrantDynImport:
		fmt.Fprintf(&b, "__reenterDyn(%d);\n", n.reenterIndex)
	}

	for ei, e := range n.edges {
		if e.phase == edgeDeferReadAfter {
			fmt.Fprintf(&b, "try { void _d%d.val; __log(\"dreadA:%d->%d\"); } catch (err) { __log(\"derrA:%d->%d:\" + err.name); }\n", ei, i, e.to, i, e.to)
		}
	}

	fmt.Fprintf(&b, "export const val = %d;\n", i)
	fmt.Fprintf(&b, "__log(\"exit:%d\");\n", i)
	return b.String()
}

func modName(i int) string {
	return "m" + strconv.Itoa(i) + ".mjs"
}

func decodeModelGraph(data []byte) modelGraph {
	pos := 0
	nextByte := func() byte {
		if pos >= len(data) {
			return 0
		}
		v := data[pos]
		pos++
		return v
	}
	numMods := 3 + int(nextByte()%3) // 3..5 modules
	nodes := make([]modelNode, numMods)
	for i := range numMods {
		beh := modelModBehavior(int(nextByte()) % int(modBehaviorCount))
		reenter := int(nextByte()) % numMods
		numEdges := int(nextByte() % 3) // 0..2 outgoing edges per module
		var edges []modelEdge
		for range numEdges {
			to := int(nextByte()) % numMods
			phase := modelEdgePhase(int(nextByte()) % int(edgePhaseCount))
			edges = append(edges, modelEdge{
				to:    to,
				phase: phase,
			})
		}
		nodes[i] = modelNode{
			behavior:     beh,
			reenterIndex: reenter,
			edges:        edges,
		}
	}
	entry := int(nextByte()) % numMods
	gateOrder := make([]int, numMods)
	for i := range numMods {
		gateOrder[i] = i
	}
	for i := numMods - 1; i > 0; i-- {
		j := int(nextByte()) % (i + 1)
		gateOrder[i], gateOrder[j] = gateOrder[j], gateOrder[i]
	}
	loaderOn := -1
	loaderTarget := 0
	if nextByte()%4 == 0 {
		loaderOn = int(nextByte()) % numMods
		loaderTarget = int(nextByte()) % numMods
	}
	return modelGraph{
		nodes:               nodes,
		entry:               entry,
		gateOrder:           gateOrder,
		loaderReenterOn:     loaderOn,
		loaderReenterTarget: loaderTarget,
	}
}

func randomModelGraph(rng *rand.Rand) modelGraph {
	buf := make([]byte, 48)
	for i := range buf {
		buf[i] = byte(rng.Uint32())
	}
	return decodeModelGraph(buf)
}

func runModelGraph(t testing.TB, g modelGraph) (logs []string, entryOutcome string) {
	t.Helper()
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	mods := make([]*engine.Module, len(g.nodes))
	byName := make(map[string]*engine.Module, len(g.nodes))
	for i := range g.nodes {
		src := g.moduleSource(i)
		m, err := cx.ParseModule(nil, modName(i), src, nil)
		if err != nil {
			t.Fatalf("ParseModule(%s) failed: %v\nsource:\n%s", modName(i), err, src)
		}
		mods[i] = m
		byName[modName(i)] = m
	}

	var tracked []storage.Value
	gates := make(map[int]*engine.PromiseCapability)
	reenterCount := 0
	const maxReenters = 4

	var loaderReentered bool
	engine.SetModuleLoaderForTest(cx, func(lcx *engine.ExecutionContext, referrer *engine.Module, file string, referrerContext *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
		name := string(req.Specifier)
		m, ok := byName[name]
		if !ok {
			return nil, errors.New("unknown module: " + name)
		}
		if !loaderReentered && g.loaderReenterOn >= 0 && name == modName(g.loaderReenterOn) {
			loaderReentered = true
			target := mods[g.loaderReenterTarget]
			if p, err := target.Evaluate(); err == nil {
				tracked = append(tracked, p)
			}
		}
		return m, nil
	})

	installGlobalFunc := func(name string, fn engine.NativeFunc) {
		cx.Run(func() {
			f := cx.NewFunction(name, fn)
			cx.Set(cx.GlobalObject().RawObject(), storage.NamedKey(cx.Intern(wtf8.String(name))), f)
		})
	}

	installGlobalFunc("__log", func(cx *engine.ExecutionContext, _ storage.Value, args []storage.Value) storage.Value {
		if len(args) > 0 {
			logs = append(logs, string(cx.ToString(args[0])))
		}
		return storage.Undefined
	})
	installGlobalFunc("__track", func(_ *engine.ExecutionContext, _ storage.Value, args []storage.Value) storage.Value {
		if len(args) > 0 && args[0].IsObject() {
			tracked = append(tracked, args[0])
		}
		return storage.Undefined
	})
	installGlobalFunc("__gate", func(cx *engine.ExecutionContext, _ storage.Value, args []storage.Value) storage.Value {
		idx := 0
		if len(args) > 0 && args[0].IsNumber() {
			idx = int(args[0].Number())
		}
		if cap, ok := gates[idx]; ok {
			return cap.Promise()
		}
		cap := cx.NewPromiseCapability(storage.RawObjectValue(cx.Intrinsic(storage.IntrinsicPromise)))
		gates[idx] = cap
		return cap.Promise()
	})
	installGlobalFunc("__reenterEval", func(_ *engine.ExecutionContext, _ storage.Value, args []storage.Value) storage.Value {
		if reenterCount >= maxReenters {
			return storage.Undefined
		}
		reenterCount++
		idx := 0
		if len(args) > 0 && args[0].IsNumber() {
			idx = int(args[0].Number())
		}
		if idx >= 0 && idx < len(mods) {
			if p, err := mods[idx].Evaluate(); err == nil {
				tracked = append(tracked, p)
			}
		}
		return storage.Undefined
	})
	installGlobalFunc("__reenterDyn", func(cx *engine.ExecutionContext, _ storage.Value, args []storage.Value) storage.Value {
		if reenterCount >= maxReenters {
			return storage.Undefined
		}
		reenterCount++
		idx := 0
		if len(args) > 0 && args[0].IsNumber() {
			idx = int(args[0].Number())
		}
		if idx >= 0 && idx < len(mods) {
			u, err := engine.ParseUnboundScript(nil, "reenter.js", fmt.Sprintf("import(%q)", modName(idx)))
			if err == nil {
				p, _, evalErr := cx.BindScript(u).ScriptEvaluation()
				if evalErr == nil && p.IsObject() {
					tracked = append(tracked, p)
				}
			}
		}
		return storage.Undefined
	})

	entryPromise, err := mods[g.entry].Evaluate()
	if err != nil {
		// Load/link errors are possible if loader-time reentrancy hit a module currently loading.
		return logs, "LOADERR"
	}
	tracked = append(tracked, entryPromise)

	drain := func() {
		for {
			ran, err := cx.RunJobs()
			if err != nil {
				t.Fatalf("RunJobs failed: %v", err)
			}
			if !ran {
				break
			}
		}
	}
	drain()

	// Settle all external TLA gates in the specified order, draining microtasks after each.
	for _, idx := range g.gateOrder {
		if cap, ok := gates[idx]; ok {
			delete(gates, idx)
			cx.Run(func() {
				cx.ResolveCapability(cap, storage.Undefined)
			})
			drain()
		}
	}
	// Resolve any remaining gates opened by later microtasks/reentrant evaluations.
	for len(gates) > 0 {
		for idx, cap := range gates {
			delete(gates, idx)
			cx.Run(func() {
				cx.ResolveCapability(cap, storage.Undefined)
			})
			drain()
		}
	}

	// Disable loader-time reentrancy so post-evaluation probes cannot start new evaluations after gate settlement.
	loaderReentered = true

	// Invariant 1: No hung pending evaluation promises.
	for i, p := range tracked {
		state, _ := engine.PromiseStateOf(p)
		if state == engine.PromisePending {
			t.Errorf("tracked promise #%d remained pending after all gates settled and jobs drained", i)
		}
	}

	// Invariant 2: Structural invariants on every module.
	for i, m := range mods {
		if diag := engine.CheckModuleEvaluatedInvariants(m); diag != "" {
			t.Errorf("module %s violated invariant: %s", modName(i), diag)
		}
	}

	// Invariant 3: Repeated Evaluate() and dynamic import() on any evaluated module
	// return consistent settlement state and error across the cycle.
	cycleOutcome := map[*engine.Module]string{}
	for i, m := range mods {
		if !engine.IsModuleEvaluated(m) {
			continue
		}
		p1, err := m.Evaluate()
		if err != nil {
			t.Errorf("repeated Evaluate(%s) returned error: %v", modName(i), err)
			continue
		}
		drain()
		out1 := describePromiseOutcome(cx, p1)
		if out1 == "PENDING" {
			t.Errorf("repeated Evaluate(%s) returned pending promise", modName(i))
		}

		// Verify consistency across members of the same SCC.
		if root := engine.ModuleCycleRoot(m); root != nil {
			if prev, ok := cycleOutcome[root]; ok && prev != out1 {
				t.Errorf("inconsistent settlement in SCC of %s: got %s, prev %s", modName(i), out1, prev)
			} else {
				cycleOutcome[root] = out1
			}
		}

		// Verify dynamic import() agrees with Evaluate().
		u, err := engine.ParseUnboundScript(nil, "recheck.js", fmt.Sprintf("import(%q)", modName(i)))
		if err != nil {
			t.Fatalf("ParseUnboundScript failed: %v", err)
		}
		pDyn, _, evalErr := cx.BindScript(u).ScriptEvaluation()
		if evalErr != nil {
			t.Fatalf("dynamic import(%s) script failed: %v", modName(i), evalErr)
		}
		drain()
		outDyn := describePromiseOutcome(cx, pDyn)
		if outDyn == "PENDING" {
			t.Errorf("dynamic import(%s) remained pending", modName(i))
		}
		if (out1 == "FULFILLED") != (outDyn == "FULFILLED") {
			t.Errorf("module %s Evaluate()=%s disagrees with import()=%s", modName(i), out1, outDyn)
		}
	}

	if t.Failed() {
		var b strings.Builder
		fmt.Fprintf(&b, "entry=%d loaderReenterOn=%d loaderReenterTarget=%d gateOrder=%v\n",
			g.entry, g.loaderReenterOn, g.loaderReenterTarget, g.gateOrder)
		for i := range g.nodes {
			fmt.Fprintf(&b, "--- %s ---\n%s", modName(i), g.moduleSource(i))
		}
		fmt.Fprintf(&b, "logs=%v\n", logs)
		t.Log(b.String())
	}
	return logs, describePromiseOutcome(cx, entryPromise)
}

func describePromiseOutcome(cx *engine.ExecutionContext, p storage.Value) string {
	state, val := engine.PromiseStateOf(p)
	switch state {
	case engine.PromisePending:
		return "PENDING"
	case engine.PromiseFulfilled:
		return "FULFILLED"
	case engine.PromiseRejected:
		var out string
		cx.Run(func() {
			out = "REJECTED:" + snapshotError(cx, val)
		})
		return out
	default:
		return "UNKNOWN"
	}
}

func TestModuleModelDeterministic(t *testing.T) {
	// Curated tricky graphs exercising cycles, TLA, import defer, PR #97, and reentrancy.
	curated := []struct {
		name string
		g    modelGraph
	}{
		{
			name: "SyncAsyncCycleWithDefer",
			g: modelGraph{
				nodes: []modelNode{
					{
						behavior: modSync,
						edges: []modelEdge{
							{to: 1, phase: edgeEager},
							{to: 2, phase: edgeDeferReadAfter},
						},
					},
					{
						behavior: modTLAGate,
						edges: []modelEdge{
							{to: 0, phase: edgeEager},
						},
					},
					{
						behavior: modSync,
						edges: []modelEdge{
							{to: 1, phase: edgeEager},
						},
					},
				},
				entry:           0,
				gateOrder:       []int{1, 0, 2},
				loaderReenterOn: -1,
			},
		},
		{
			name: "ReentrantEvalJoinsActiveCycle",
			g: modelGraph{
				nodes: []modelNode{
					{
						behavior:     modReentrantEval,
						reenterIndex: 1,
						edges: []modelEdge{
							{to: 2, phase: edgeEager},
						},
					},
					{
						behavior: modTLAGate,
						edges: []modelEdge{
							{to: 0, phase: edgeEager},
						},
					},
					{
						behavior: modSync,
						edges: []modelEdge{
							{to: 1, phase: edgeEager},
						},
					},
				},
				entry:           0,
				gateOrder:       []int{1, 0, 2},
				loaderReenterOn: -1,
			},
		},
		{
			name: "ReentrantCycleThrowsSync",
			g: modelGraph{
				nodes: []modelNode{
					{
						behavior:     modReentrantEval,
						reenterIndex: 1,
						edges: []modelEdge{
							{to: 2, phase: edgeEager},
						},
					},
					{
						behavior: modSyncThrow,
						edges: []modelEdge{
							{to: 0, phase: edgeEager},
						},
					},
					{
						behavior: modSync,
						edges: []modelEdge{
							{to: 1, phase: edgeEager},
						},
					},
				},
				entry:           0,
				gateOrder:       []int{0, 1, 2},
				loaderReenterOn: -1,
			},
		},
		{
			name: "TLARejectionInCycleWithDeferredImporter",
			g: modelGraph{
				nodes: []modelNode{
					{
						behavior: modSync,
						edges: []modelEdge{
							{to: 1, phase: edgeDeferReadBefore},
							{to: 2, phase: edgeDynDefer},
						},
					},
					{
						behavior: modTLAGateThrow,
						edges: []modelEdge{
							{to: 2, phase: edgeEager},
						},
					},
					{
						behavior: modSync,
						edges: []modelEdge{
							{to: 1, phase: edgeEager},
						},
					},
				},
				entry:           0,
				gateOrder:       []int{1, 2, 0},
				loaderReenterOn: -1,
			},
		},
		{
			name: "LoaderReentrantEvaluate",
			g: modelGraph{
				nodes: []modelNode{
					{
						behavior: modSync,
						edges: []modelEdge{
							{to: 1, phase: edgeEager},
							{to: 2, phase: edgeDeferReadAfter},
						},
					},
					{
						behavior: modTLAMicrotask,
						edges: []modelEdge{
							{to: 2, phase: edgeEager},
						},
					},
					{
						behavior: modSync,
						edges: []modelEdge{
							{to: 0, phase: edgeEager},
						},
					},
				},
				entry:               0,
				gateOrder:           []int{0, 1, 2},
				loaderReenterOn:     1,
				loaderReenterTarget: 2,
			},
		},
		{
			name: "ReentrantWaitDuringAsyncAncestorSyncExec",
			g: modelGraph{
				nodes: []modelNode{
					{
						behavior:     modReentrantEval,
						reenterIndex: 1,
						edges: []modelEdge{
							{to: 2, phase: edgeDeferNoRead},
						},
					},
					{
						behavior: modSync,
						edges: []modelEdge{
							{to: 0, phase: edgeEager},
							{to: 1, phase: edgeDeferReadAfter},
						},
					},
					{
						behavior: modTLAMicrotask,
					},
				},
				entry:           0,
				gateOrder:       []int{0, 1, 2},
				loaderReenterOn: -1,
			},
		},
		{
			name: "ReentrantWaitDuringAsyncFulfillmentExecList",
			g: modelGraph{
				nodes: []modelNode{
					{
						behavior: modSync,
						edges: []modelEdge{
							{
								to:    1,
								phase: edgeEager,
							},
						},
					},
					{
						behavior:     modReentrantEval,
						reenterIndex: 3,
						edges: []modelEdge{
							{
								to:    0,
								phase: edgeEager,
							},
							{
								to:    2,
								phase: edgeEager,
							},
						},
					},
					{
						behavior: modTLAMicrotask,
					},
					{
						behavior: modSync,
						edges: []modelEdge{
							{
								to:    0,
								phase: edgeEager,
							},
						},
					},
				},
				entry:           0,
				gateOrder:       []int{0, 1, 2, 3},
				loaderReenterOn: -1,
			},
		},
		{
			name: "ReentrantJoinActiveCycleSyncFulfillment",
			g: modelGraph{
				nodes: []modelNode{
					{
						behavior: modSync,
						edges: []modelEdge{
							{
								to:    2,
								phase: edgeEager,
							},
							{
								to:    1,
								phase: edgeEager,
							},
						},
					},
					{
						behavior: modSync,
						edges: []modelEdge{
							{
								to:    2,
								phase: edgeEager,
							},
							{
								to:    0,
								phase: edgeEager,
							},
						},
					},
					{
						behavior:     modReentrantEval,
						reenterIndex: 1,
					},
				},
				entry:           0,
				gateOrder:       []int{0, 1, 2},
				loaderReenterOn: -1,
			},
		},
		{
			name: "ReentrantJoinActiveCycleWithTLASibling",
			g: modelGraph{
				nodes: []modelNode{
					{
						behavior: modSync,
						edges: []modelEdge{
							{
								to:    2,
								phase: edgeEager,
							},
							{
								to:    3,
								phase: edgeEager,
							},
						},
					},
					{
						behavior: modSync,
						edges: []modelEdge{
							{
								to:    2,
								phase: edgeEager,
							},
							{
								to:    0,
								phase: edgeEager,
							},
						},
					},
					{
						behavior:     modReentrantEval,
						reenterIndex: 1,
					},
					{
						behavior: modTLAMicrotask,
						edges: []modelEdge{
							{
								to:    1,
								phase: edgeEager,
							},
						},
					},
				},
				entry:           0,
				gateOrder:       []int{0, 1, 2, 3},
				loaderReenterOn: -1,
			},
		},
	}

	for _, tc := range curated {
		t.Run(tc.name, func(t *testing.T) {
			runModelGraph(t, tc.g)
		})
	}

	// Deterministic pseudo-random sweep of 150 3..5-module graphs.
	rng := rand.New(rand.NewPCG(0x5eed1234, 0x98765432))
	for i := range 150 {
		g := randomModelGraph(rng)
		runModelGraph(t, g)
		if t.Failed() {
			t.Fatalf("failed on generated graph #%d", i)
		}
	}
}

func TestModuleModelRealmAndShadowRealmGC(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	// Build a small 2-module cycle in the primary realm.
	mA, err := cx.ParseModule(nil, "a.mjs", `
		import * as b from "b.mjs";
		void import.meta;
		export const a = 1;
	`, nil)
	if err != nil {
		t.Fatal(err)
	}
	mB, err := cx.ParseModule(nil, "b.mjs", `
		import * as a from "a.mjs";
		await Promise.resolve();
		export const b = 2;
	`, nil)
	if err != nil {
		t.Fatal(err)
	}
	engine.SetModuleLoaderForTest(cx, func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
		switch string(req.Specifier) {
		case "a.mjs":
			return mA, nil
		case "b.mjs":
			return mB, nil
		default:
			return nil, errors.New("not found")
		}
	})

	// 1. Temporary importer Realm importing and defer-importing modules owned by the primary realm.
	tempRealmPtr := func() weak.Pointer[engine.ExecutionContext] {
		r := cx.CreateRealm(builtin.Install)
		for _, src := range []string{`import.defer("a.mjs")`, `import("a.mjs")`, `import("b.mjs")`} {
			u, err := engine.ParseUnboundScript(nil, "imp.js", src)
			if err != nil {
				t.Fatal(err)
			}
			p, _, err := r.BindScript(u).ScriptEvaluation()
			if err != nil {
				t.Fatal(err)
			}
			for {
				ran, err := cx.RunJobs()
				if err != nil {
					t.Fatal(err)
				}
				if !ran {
					break
				}
			}
			state, _ := engine.PromiseStateOf(p)
			if state != engine.PromiseFulfilled {
				t.Fatalf("%s did not fulfill: state=%v", src, state)
			}
		}
		return weak.Make(r)
	}()

	// 2. Temporary ShadowRealm importing a module owned by the primary realm.
	shadowPtr := func() weak.Pointer[storage.Object] {
		u, err := engine.ParseUnboundScript(nil, "sr.js", `
			(function() {
				const sr = new ShadowRealm();
				const p = sr.importValue("a.mjs", "a");
				return [sr, p];
			})();
		`)
		if err != nil {
			t.Fatal(err)
		}
		res, _, err := cx.BindScript(u).ScriptEvaluation()
		if err != nil {
			t.Fatal(err)
		}
		for {
			ran, err := cx.RunJobs()
			if err != nil {
				t.Fatal(err)
			}
			if !ran {
				break
			}
		}
		var srObj *storage.Object
		var pVal storage.Value
		cx.Run(func() {
			srObj = cx.Get(res.RawObject(), storage.IndexKey(0)).RawObject()
			pVal = cx.Get(res.RawObject(), storage.IndexKey(1))
		})
		state, v := engine.PromiseStateOf(pVal)
		if state != engine.PromiseFulfilled || !v.IsNumber() || v.Number() != 1 {
			t.Fatalf("ShadowRealm.importValue: state=%v val=%v", state, v)
		}
		return weak.Make(srObj)
	}()

	for range 3 {
		runtime.GC()
	}
	if tempRealmPtr.Value() != nil {
		t.Error("temporary importer realm was retained by cached module objects or capabilities")
	}
	if shadowPtr.Value() != nil {
		t.Error("temporary ShadowRealm was retained by cached module objects or capabilities")
	}
	runtime.KeepAlive(mA)
	runtime.KeepAlive(mB)
	runtime.KeepAlive(cx)
}

func FuzzModuleModel(f *testing.F) {
	f.Add([]byte{0, 0, 1, 1, 0, 2, 1, 0, 1, 0, 0, 0})
	f.Add([]byte{1, 5, 1, 1, 2, 0, 2, 0, 1, 0, 0, 0, 0, 0, 1, 1, 0, 0})
	f.Add([]byte{2, 2, 0, 2, 1, 2, 2, 3, 4, 1, 1, 0, 0, 0, 1, 2, 5, 0})
	f.Add([]byte("1A02002010000200000020000100001"))
	f.Fuzz(func(t *testing.T, data []byte) {
		g := decodeModelGraph(data)
		runModelGraph(t, g)
	})
}

// TestModuleModelDiffNode optionally compares standard ES module + TLA (+ import defer when
// supported by the detected Node.js version) execution logs and settlement outcomes against Node.js.
func TestModuleModelDiffNode(t *testing.T) {
	envDiff := strings.TrimSpace(os.Getenv("EKUMA_NODE_DIFF"))
	envNode := strings.TrimSpace(os.Getenv("EKUMA_NODE"))
	if envDiff == "" && envNode == "" {
		t.Skip("set EKUMA_NODE_DIFF=1 or EKUMA_NODE=/path/to/node to run differential module tests against Node.js")
	}
	nodePath := envNode
	if nodePath == "" {
		var err error
		nodePath, err = exec.LookPath("node")
		if err != nil {
			t.Fatalf("EKUMA_NODE_DIFF is set, but node was not found in PATH (set EKUMA_NODE to override): %v", err)
		}
	}

	// Probe whether Node supports import defer.
	probeDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(probeDir, "dep.mjs"), []byte("export const x = 1;\n"), 0o600)
	_ = os.WriteFile(filepath.Join(probeDir, "main.mjs"), []byte("import defer * as d from './dep.mjs'; void d.x;\n"), 0o600)
	deferSupported := exec.Command(nodePath, filepath.Join(probeDir, "main.mjs")).Run() == nil

	type diffCase struct {
		name      string
		usesDefer bool
		files     map[string]string
		entry     string
	}
	cases := []diffCase{
		{
			name: "SyncCycleOrder",
			files: map[string]string{
				"a.mjs": `import "./b.mjs"; globalThis.__log.push("a"); export const a = 1;`,
				"b.mjs": `import "./c.mjs"; globalThis.__log.push("b"); export const b = 2;`,
				"c.mjs": `import "./a.mjs"; globalThis.__log.push("c"); export const c = 3;`,
			},
			entry: "a.mjs",
		},
		{
			name: "TLACycleOrder",
			files: map[string]string{
				"a.mjs": `import "./b.mjs"; globalThis.__log.push("a1"); await Promise.resolve(); globalThis.__log.push("a2");`,
				"b.mjs": `import "./c.mjs"; globalThis.__log.push("b");`,
				"c.mjs": `import "./a.mjs"; globalThis.__log.push("c1"); await Promise.resolve(); globalThis.__log.push("c2");`,
			},
			entry: "a.mjs",
		},
		{
			name: "TLAThrowInCycle",
			files: map[string]string{
				"a.mjs": `import "./b.mjs"; globalThis.__log.push("a");`,
				"b.mjs": `import "./a.mjs"; globalThis.__log.push("b1"); await Promise.resolve(); throw new Error("boom");`,
			},
			entry: "a.mjs",
		},
		{
			name:      "DeferWithTransitiveTLA",
			usesDefer: true,
			files: map[string]string{
				"a.mjs": `import defer * as b from "./b.mjs"; globalThis.__log.push("a1"); void b.val; globalThis.__log.push("a2");`,
				"b.mjs": `import "./c.mjs"; globalThis.__log.push("b"); export const val = 1;`,
				"c.mjs": `globalThis.__log.push("c1"); await Promise.resolve(); globalThis.__log.push("c2");`,
			},
			entry: "a.mjs",
		},
	}

	type runResult struct {
		OK   bool     `json:"ok"`
		Logs []string `json:"logs"`
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.usesDefer && !deferSupported {
				t.Skip("detected Node.js version does not support import defer")
			}

			// Run in Node.js.
			dir := t.TempDir()
			for name, src := range tc.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			runner := fmt.Sprintf(`
globalThis.__log = [];
let ok = true;
try {
	await import(%q);
} catch (e) {
	ok = false;
}
process.stdout.write(JSON.stringify({ok, logs: globalThis.__log}));
`, "./"+tc.entry)
			runnerPath := filepath.Join(dir, "_runner.mjs")
			if err := os.WriteFile(runnerPath, []byte(runner), 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			cmd := exec.Command(nodePath, runnerPath)
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("node failed: %v\nstderr: %s", err, stderr.String())
			}
			var want runResult
			if err := json.Unmarshal(stdout.Bytes(), &want); err != nil {
				t.Fatalf("failed to parse node output %q: %v", stdout.String(), err)
			}

			// Run in Ekuma.
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			uInit, err := engine.ParseUnboundScript(nil, "init.js", `globalThis.__log = [];`)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := cx.BindScript(uInit).ScriptEvaluation(); err != nil {
				t.Fatal(err)
			}
			mods := make(map[string]*engine.Module, len(tc.files))
			for name, src := range tc.files {
				m, err := cx.ParseModule(nil, name, src, nil)
				if err != nil {
					t.Fatalf("ParseModule(%s): %v", name, err)
				}
				mods["./"+name] = m
				mods[name] = m
			}
			engine.SetModuleLoaderForTest(cx, func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
				if m, ok := mods[string(req.Specifier)]; ok {
					return m, nil
				}
				return nil, errors.New("not found: " + string(req.Specifier))
			})
			p, err := mods[tc.entry].Evaluate()
			if err != nil {
				t.Fatal(err)
			}
			for {
				ran, err := cx.RunJobs()
				if err != nil {
					t.Fatal(err)
				}
				if !ran {
					break
				}
			}
			state, _ := engine.PromiseStateOf(p)
			gotOK := state == engine.PromiseFulfilled

			uRead, err := engine.ParseUnboundScript(nil, "read.js", `JSON.stringify(globalThis.__log)`)
			if err != nil {
				t.Fatal(err)
			}
			logsVal, _, err := cx.BindScript(uRead).ScriptEvaluation()
			if err != nil {
				t.Fatal(err)
			}
			var gotLogs []string
			if err := json.Unmarshal([]byte(logsVal.String()), &gotLogs); err != nil {
				t.Fatal(err)
			}

			if gotOK != want.OK || fmt.Sprint(gotLogs) != fmt.Sprint(want.Logs) {
				t.Errorf("Ekuma vs Node mismatch:\n  Ekuma: ok=%t logs=%v\n  Node:  ok=%t logs=%v",
					gotOK, gotLogs, want.OK, want.Logs)
			}
		})
	}
}
