// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package modulegraph resolves the exports of modules.
package modulegraph

import (
	"hash/maphash"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

var largeNameSeed = maphash.MakeSeed()

// maxDirectMapKeyBytes is the maximum byte length of an export name stored directly as a Go map
// key. Longer names are indexed by chunked content hash so map lookups and inserts poll every
// [poll.Interval] bytes.
const maxDirectMapKeyBytes = poll.Interval

func chargeShortName(poller poll.Poller, pacer *poll.Pacer, name string) {
	if len(name) >= poll.WorkThreshold {
		pacer.Steps(poller, len(name))
	}
}

func hashLargeName(poller poll.Poller, pacer *poll.Pacer, name string) uint64 {
	var h maphash.Hash
	h.SetSeed(largeNameSeed)
	for len(name) > poll.Interval {
		h.WriteString(name[:poll.Interval])
		name = name[poll.Interval:]
		if poller != nil {
			poller.Poll()
		}
	}
	if len(name) > 0 {
		h.WriteString(name)
		pacer.Steps(poller, len(name))
	}
	return h.Sum64()
}

func binarySearchName(poller poll.Poller, pacer *poll.Pacer, names []string, target string) (int, bool) {
	lo, hi := 0, len(names)
	for lo < hi {
		pacer.Steps(poller, pollStep)
		mid := int(uint(lo+hi) >> 1)
		switch poll.CompareString(poller, names[mid], target) {
		case -1:
			lo = mid + 1
		case 1:
			hi = mid
		default:
			return mid, true
		}
	}
	return lo, false
}

type nameMapEntry[V any] struct {
	key string
	val V
}

// nameMap maps export names to V while keeping map hashing and key comparison bounded by
// [maxDirectMapKeyBytes] per poll interval.
type nameMap[V any] struct {
	short map[string]V
	large map[uint64][]nameMapEntry[V]
}

func (m *nameMap[V]) get(poller poll.Poller, pacer *poll.Pacer, name string) (V, bool) {
	if m == nil {
		var zero V
		return zero, false
	}
	if len(name) <= maxDirectMapKeyBytes {
		chargeShortName(poller, pacer, name)
		v, ok := m.short[name]
		return v, ok
	}
	if len(m.large) == 0 {
		var zero V
		return zero, false
	}
	return m.getLarge(poller, pacer, hashLargeName(poller, pacer, name), name)
}

func (m *nameMap[V]) getLarge(poller poll.Poller, pacer *poll.Pacer, h uint64, name string) (V, bool) {
	for _, e := range m.large[h] {
		pacer.Steps(poller, pollStep)
		if poll.EqualString(poller, e.key, name) {
			return e.val, true
		}
	}
	var zero V
	return zero, false
}

func (m *nameMap[V]) set(poller poll.Poller, pacer *poll.Pacer, name string, val V) {
	if len(name) <= maxDirectMapKeyBytes {
		chargeShortName(poller, pacer, name)
		if m.short == nil {
			m.short = map[string]V{}
		}
		m.short[name] = val
		return
	}
	m.setLarge(poller, pacer, hashLargeName(poller, pacer, name), name, val)
}

func (m *nameMap[V]) setLarge(poller poll.Poller, pacer *poll.Pacer, h uint64, name string, val V) {
	if m.large == nil {
		m.large = map[uint64][]nameMapEntry[V]{}
	}
	bucket := m.large[h]
	for i := range bucket {
		pacer.Steps(poller, pollStep)
		if poll.EqualString(poller, bucket[i].key, name) {
			bucket[i].val = val
			return
		}
	}
	m.large[h] = poll.Append(poller, bucket, nameMapEntry[V]{
		key: name,
		val: val,
	})
}

func (m *nameMap[V]) insertIfAbsent(poller poll.Poller, pacer *poll.Pacer, name string, val V) bool {
	if len(name) <= maxDirectMapKeyBytes {
		chargeShortName(poller, pacer, name)
		if _, ok := m.short[name]; ok {
			return false
		}
		if m.short == nil {
			m.short = map[string]V{}
		}
		m.short[name] = val
		return true
	}
	h := hashLargeName(poller, pacer, name)
	bucket := m.large[h]
	for _, e := range bucket {
		pacer.Steps(poller, pollStep)
		if poll.EqualString(poller, e.key, name) {
			return false
		}
	}
	if m.large == nil {
		m.large = map[uint64][]nameMapEntry[V]{}
	}
	m.large[h] = poll.Append(poller, bucket, nameMapEntry[V]{
		key: name,
		val: val,
	})
	return true
}

func (m *nameMap[V]) delete(poller poll.Poller, pacer *poll.Pacer, name string) {
	if m == nil {
		return
	}
	if len(name) <= maxDirectMapKeyBytes {
		chargeShortName(poller, pacer, name)
		delete(m.short, name)
		return
	}
	if len(m.large) == 0 {
		return
	}
	h := hashLargeName(poller, pacer, name)
	bucket := m.large[h]
	for i := range bucket {
		pacer.Steps(poller, pollStep)
		if poll.EqualString(poller, bucket[i].key, name) {
			last := len(bucket) - 1
			if i != last {
				bucket[i] = bucket[last]
			}
			bucket[last] = nameMapEntry[V]{}
			if last == 0 {
				delete(m.large, h)
			} else {
				m.large[h] = bucket[:last]
			}
			return
		}
	}
}

// Node is the node of a module in the graph of modules and the modules that they request. M is the
// type that represents modules outside of the graph.
type Node[M comparable] struct {
	// module is the module of the node, which no other node has.
	module M

	// code describes a source text module, and is nil for a synthetic module.
	code *bytecode.Module

	// syntheticExportNames holds the export names of a synthetic module in byte order.
	// Each name's index is its binding index.
	syntheticExportNames []string

	// requested holds the node of the module of each of code.Requests once that is loaded.
	requested []*Node[M]

	// exportIndex maps the name of each local export to its index in code.LocalExports, and
	// that of each indirect export i to -1-i, once a lookup in a long list has built it.
	exportIndex *nameMap[int]
}

// NewSourceNode returns a source text module node for module and code.
func NewSourceNode[M comparable](poller poll.Poller, module M, code *bytecode.Module) Node[M] {
	return Node[M]{
		module:    module,
		code:      code,
		requested: poll.MakeSlice[*Node[M]](poller, len(code.Requests)),
	}
}

// NewSyntheticNode returns a synthetic module node for module with the sorted exportNames.
func NewSyntheticNode[M comparable](module M, exportNames []string) Node[M] {
	return Node[M]{
		module:               module,
		syntheticExportNames: exportNames,
	}
}

func (n *Node[M]) Module() M              { return n.module }
func (n *Node[M]) Code() *bytecode.Module { return n.code }
func (n *Node[M]) Requested() []*Node[M]  { return n.requested }

// isSourceText reports whether n is the node of a source text module.
func (n *Node[M]) isSourceText() bool {
	return n.code != nil
}

// pollStep advances a [poll.Pacer] so graph traversal loops poll every 1024 steps.
const pollStep = poll.Interval / (1 << 10)

// minExportIndex is the number of exports from which ownExport looks them up in a map.
const minExportIndex = 16

// hasOwnExport reports whether the source text module of n has a local or indirect export name.
func (n *Node[M]) hasOwnExport(poller poll.Poller, pacer *poll.Pacer, name string) bool {
	local, indirect := n.ownExport(poller, pacer, name)
	return local >= 0 || indirect >= 0
}

// ownExport returns the index of the local export name of n in n.code.LocalExports and -1, or
// -1 and the index of the indirect export name in n.code.IndirectExports, or -1 and -1.
func (n *Node[M]) ownExport(poller poll.Poller, pacer *poll.Pacer, name string) (local, indirect int) {
	code := n.code
	if len(code.LocalExports)+len(code.IndirectExports) < minExportIndex {
		for i, e := range code.LocalExports {
			pacer.Steps(poller, pollStep)
			if poll.EqualString(poller, e.Name, name) {
				return i, -1
			}
		}
		for i, e := range code.IndirectExports {
			pacer.Steps(poller, pollStep)
			if poll.EqualString(poller, e.Name, name) {
				return -1, i
			}
		}
		return -1, -1
	}
	if n.exportIndex == nil {
		n.exportIndex = &nameMap[int]{
			short: poll.MakeMap[string, int](poller, len(code.LocalExports)+len(code.IndirectExports)),
		}
		// An export name is unique in a module.
		for i, e := range code.LocalExports {
			pacer.Steps(poller, pollStep)
			n.exportIndex.set(poller, pacer, e.Name, i)
		}
		for i, e := range code.IndirectExports {
			pacer.Steps(poller, pollStep)
			n.exportIndex.set(poller, pacer, e.Name, -1-i)
		}
	}
	i, ok := n.exportIndex.get(poller, pacer, name)
	switch {
	case !ok:
		return -1, -1
	case i >= 0:
		return i, -1
	default:
		return -1, -1 - i
	}
}

// resolutionKind is the kind of a [Resolution].
type resolutionKind uint8

const (
	// nullResolution says that the name resolves to no binding, or only circularly.
	nullResolution resolutionKind = iota

	// Ambiguous says that star exports resolve the name to different bindings.
	Ambiguous

	// Found says that the name resolves to a binding.
	Found
)

// The special values of [Resolution.Binding] for the bindings that are not of the environment.
const (
	// BindingNamespace is the [[BindingName]] namespace.
	BindingNamespace = -1

	// BindingSource is the [[BindingName]] source.
	BindingSource = -2

	// BindingDeferredNamespace is the [[BindingName]] deferred-namespace.
	BindingDeferredNamespace = -3
)

// Resolution is the result of ResolveExport. Module and Binding are set when Kind is [Found].
type Resolution[M comparable] struct {
	Kind   resolutionKind
	Module M

	// Binding is the index into [bytecode.Module.Bindings] or [Node.syntheticExportNames], or
	// [BindingNamespace], [BindingSource], or [BindingDeferredNamespace].
	Binding int
}

// ResolveExport implements ResolveExport for the export name of the module of n.
func (n *Node[M]) ResolveExport(poller poll.Poller, name string) Resolution[M] {
	var pacer poll.Pacer
	res := n.resolveExport(poller, &pacer, name)
	pacer.Flush(poller)
	return res
}

func (n *Node[M]) resolveExport(poller poll.Poller, pacer *poll.Pacer, name string) Resolution[M] {
	pacer.Steps(poller, pollStep)
	if !n.isSourceText() {
		if binding, ok := binarySearchName(poller, pacer, n.syntheticExportNames, name); ok {
			return Resolution[M]{
				Kind:    Found,
				Module:  n.module,
				Binding: binding,
			}
		}
		return Resolution[M]{}
	}
	local, indirect := n.ownExport(poller, pacer, name)
	if local >= 0 {
		return Resolution[M]{
			Kind:    Found,
			Module:  n.module,
			Binding: int(n.code.LocalExports[local].Binding),
		}
	}
	if indirect < 0 && len(n.code.StarExports) == 0 {
		return Resolution[M]{}
	}
	type pair struct {
		node *Node[M]
		name string
	}
	type largePair struct {
		node *Node[M]
		hash uint64
	}
	resolveSet := map[pair]bool{}
	var resolveLarge map[largePair][]string
	type frame struct {
		node *Node[M]
		name string

		// star is the index of the star export being resolved, or -1 before the star exports.
		star int

		// found is the starResolution.
		found Resolution[M]
	}
	frames := []frame{{
		node: n,
		name: name,
		star: -1,
	}}
	// ret is the result of the frame that returned last.
	var ret Resolution[M]
	for len(frames) > 0 {
		pacer.Steps(poller, pollStep)
		fr := &frames[len(frames)-1]
		node := fr.node
		if fr.star < 0 {
			if !node.isSourceText() {
				ret = Resolution[M]{}
				if binding, ok := binarySearchName(poller, pacer, node.syntheticExportNames, fr.name); ok {
					ret = Resolution[M]{
						Kind:    Found,
						Module:  node.module,
						Binding: binding,
					}
				}
				frames = frames[:len(frames)-1]
				continue
			}
			if len(fr.name) <= maxDirectMapKeyBytes {
				chargeShortName(poller, pacer, fr.name)
				p := pair{
					node: node,
					name: fr.name,
				}
				if resolveSet[p] {
					// A circular import request.
					ret = Resolution[M]{}
					frames = frames[:len(frames)-1]
					continue
				}
				resolveSet[p] = true
			} else {
				lp := largePair{
					node: node,
					hash: hashLargeName(poller, pacer, fr.name),
				}
				bucket := resolveLarge[lp]
				circular := false
				for _, seenName := range bucket {
					pacer.Steps(poller, pollStep)
					if poll.EqualString(poller, seenName, fr.name) {
						circular = true
						break
					}
				}
				if circular {
					// A circular import request.
					ret = Resolution[M]{}
					frames = frames[:len(frames)-1]
					continue
				}
				if resolveLarge == nil {
					resolveLarge = map[largePair][]string{}
				}
				resolveLarge[lp] = poll.Append(poller, bucket, fr.name)
			}
			local, indirect := node.ownExport(poller, pacer, fr.name)
			if local >= 0 {
				ret = Resolution[M]{
					Kind:    Found,
					Module:  node.module,
					Binding: int(node.code.LocalExports[local].Binding),
				}
				frames = frames[:len(frames)-1]
				continue
			}
			if j := indirect; j >= 0 {
				e := node.code.IndirectExports[j]
				imported := node.requested[e.Request]
				if e.All || e.DeferAll || e.Source {
					ret = Resolution[M]{
						Kind:    Found,
						Module:  imported.module,
						Binding: BindingNamespace,
					}
					switch {
					case e.DeferAll:
						ret.Binding = BindingDeferredNamespace
					case e.Source:
						ret.Binding = BindingSource
					}
					frames = frames[:len(frames)-1]
					continue
				}
				// The result of the frame is that of the imported module.
				*fr = frame{
					node: imported,
					name: e.ImportName,
					star: -1,
				}
				continue
			}
			if fr.name == "default" {
				// A default export cannot be provided by an export * from.
				ret = Resolution[M]{}
				frames = frames[:len(frames)-1]
				continue
			}
			fr.star = 0
			fr.found = Resolution[M]{}
		} else {
			// The star export fr.star resolved to ret.
			if ret.Kind == Ambiguous {
				frames = frames[:len(frames)-1]
				continue
			}
			if ret.Kind == Found {
				if fr.found.Kind == nullResolution {
					fr.found = ret
				} else if ret.Module != fr.found.Module || ret.Binding != fr.found.Binding {
					ret = Resolution[M]{Kind: Ambiguous}
					frames = frames[:len(frames)-1]
					continue
				}
			}
			fr.star++
		}
		if fr.star < len(node.code.StarExports) {
			frames = poll.Append(poller, frames, frame{
				node: node.requested[node.code.StarExports[fr.star]],
				name: fr.name,
				star: -1,
			})
			continue
		}
		ret = fr.found
		frames = frames[:len(frames)-1]
	}
	return ret
}

// exportedNames implements GetExportedNames for the module of n.
func (n *Node[M]) exportedNames(poller poll.Poller, pacer *poll.Pacer) []string {
	if !n.isSourceText() {
		return n.syntheticExportNames
	}
	visited := map[*Node[M]]bool{}
	var seen nameMap[struct{}]
	var names []string
	add := func(name string, root bool) {
		pacer.Steps(poller, pollStep)
		if (root || name != "default") && seen.insertIfAbsent(poller, pacer, name, struct{}{}) {
			names = poll.Append(poller, names, name)
		}
	}
	stack := []*Node[M]{n}
	for len(stack) > 0 {
		pacer.Steps(poller, pollStep)
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited[node] {
			continue
		}
		visited[node] = true
		root := node == n
		if !node.isSourceText() {
			for _, name := range node.syntheticExportNames {
				add(name, root)
			}
			continue
		}
		for _, e := range node.code.LocalExports {
			add(e.Name, root)
		}
		for _, e := range node.code.IndirectExports {
			add(e.Name, root)
		}
		for _, r := range slices.Backward(node.code.StarExports) {
			pacer.Steps(poller, pollStep)
			stack = poll.Append(poller, stack, node.requested[r])
		}
	}
	return names
}

// Export is a name that a module exports and the binding that it resolves to.
type Export[M comparable] struct {
	Name       string
	Resolution Resolution[M]
}

// Exports returns the exported names of the module of n that resolve to a binding, sorted in code
// unit order.
func (n *Node[M]) Exports(poller poll.Poller) []Export[M] {
	var pacer poll.Pacer
	var exports []Export[M]
	names := n.exportedNames(poller, &pacer)
	var star *nameMap[Resolution[M]]
	if len(names) >= minStarTable && n.isSourceText() && len(n.code.StarExports) > 0 {
		star = n.starTable(poller, &pacer)
	}
	for _, name := range names {
		pacer.Steps(poller, pollStep)
		var r Resolution[M]
		if star != nil && !n.hasOwnExport(poller, &pacer, name) {
			// The default export is never provided by a star export, so name is not "default".
			r, _ = star.get(poller, &pacer, name)
		} else {
			r = n.resolveExport(poller, &pacer, name)
		}
		if r.Kind == Found {
			exports = poll.Append(poller, exports, Export[M]{
				Name:       name,
				Resolution: r,
			})
		}
	}
	//ekuma:bounded-stdlib sorts exports with polled comparator
	slices.SortFunc(exports, func(a, b Export[M]) int {
		pacer.Steps(poller, pollStep)
		//ekuma:bounded-wtf8 module export names from validated UTF-8/WTF-8 AST
		return wtf8.Compare(poller, wtf8.String(a.Name), wtf8.String(b.Name))
	})
	pacer.Flush(poller)
	return exports
}

// minStarTable is the number of export names from which Exports resolves the names that star
// exports provide all at once.
const minStarTable = 32

// starTable returns what ResolveExport gives for each name that the star exports of the module
// of n provide: the names that it lacks resolve to null. It returns nil when the modules that
// star exports reach from n form a cycle, which the table cannot represent.
func (n *Node[M]) starTable(poller poll.Poller, pacer *poll.Pacer) *nameMap[Resolution[M]] {
	// parents counts the star exports of the reached modules that refer to each module, and post
	// lists the reached modules after the modules that their star exports refer to.
	parents := map[*Node[M]]int{}
	var post []*Node[M]
	const (
		visiting = 1
		visited  = 2
	)
	state := map[*Node[M]]int8{n: visiting}
	type frame struct {
		node *Node[M]
		i    int
	}
	frames := []frame{{node: n}}
	for len(frames) > 0 {
		pacer.Steps(poller, pollStep)
		fr := &frames[len(frames)-1]
		node := fr.node
		if !node.isSourceText() || fr.i == len(node.code.StarExports) {
			state[node] = visited
			post = poll.Append(poller, post, node)
			frames = frames[:len(frames)-1]
			continue
		}
		dep := node.requested[node.code.StarExports[fr.i]]
		fr.i++
		parents[dep]++
		switch state[dep] {
		case visiting:
			return nil
		case 0:
			state[dep] = visiting
			frames = poll.Append(poller, frames, frame{node: dep})
		}
	}

	// provided holds, for each module that another module's star exports refer to and still
	// need, the resolutions of the names that it provides to them.
	provided := map[*Node[M]]*nameMap[Resolution[M]]{}
	for _, node := range post {
		pacer.Steps(poller, pollStep)
		var t *nameMap[Resolution[M]]
		if node.isSourceText() {
			for _, r := range node.code.StarExports {
				pacer.Steps(poller, pollStep)
				t = mergeStarTable(poller, t, provided, parents, node.requested[r], pacer)
			}
		}
		if node == n {
			return t
		}
		if !node.isSourceText() {
			for binding, name := range node.syntheticExportNames {
				pacer.Steps(poller, pollStep)
				if name != "default" {
					t = setStarEntry(poller, pacer, t, name, Resolution[M]{
						Kind:    Found,
						Module:  node.module,
						Binding: binding,
					})
				}
			}
			if t != nil {
				provided[node] = t
			}
			continue
		}
		// The own exports of node hide those of its star exports.
		for _, e := range node.code.LocalExports {
			pacer.Steps(poller, pollStep)
			if e.Name != "default" {
				t = setStarEntry(poller, pacer, t, e.Name, Resolution[M]{
					Kind:    Found,
					Module:  node.module,
					Binding: int(e.Binding),
				})
			}
		}
		for _, e := range node.code.IndirectExports {
			pacer.Steps(poller, pollStep)
			if e.Name != "default" {
				t = setStarEntry(poller, pacer, t, e.Name, node.resolveExport(poller, pacer, e.Name))
			}
		}
		provided[node] = t
	}
	panic("not reached")
}

// setStarEntry sets the resolution r of name in the table t, creating t when it is nil, and
// returns t. A null resolution removes name.
func setStarEntry[M comparable](poller poll.Poller, pacer *poll.Pacer, t *nameMap[Resolution[M]], name string, r Resolution[M]) *nameMap[Resolution[M]] {
	if r.Kind == nullResolution {
		t.delete(poller, pacer, name)
		return t
	}
	if t == nil {
		t = &nameMap[Resolution[M]]{}
	}
	t.set(poller, pacer, name, r)
	return t
}

// mergeStarTable merges the table that dep provides into t by the rules of the star exports of
// ResolveExport, and returns the merged table. The table of dep is taken over by the last module
// that needs it.
func mergeStarTable[M comparable](poller poll.Poller, t *nameMap[Resolution[M]], provided map[*Node[M]]*nameMap[Resolution[M]], parents map[*Node[M]]int, dep *Node[M], pacer *poll.Pacer) *nameMap[Resolution[M]] {
	d := provided[dep]
	parents[dep]--
	last := parents[dep] == 0
	if last {
		delete(provided, dep)
	}
	if d == nil {
		return t
	}
	if t == nil && last {
		return d
	}
	if len(d.short) == 0 && len(d.large) == 0 {
		return t
	}
	if t == nil {
		t = &nameMap[Resolution[M]]{}
	}
	if len(d.short) > 0 && t.short == nil {
		t.short = map[string]Resolution[M]{}
	}
	for name, r := range d.short {
		pacer.Steps(poller, pollStep)
		chargeShortName(poller, pacer, name)
		//ekuma:bounded-chunk keys in d.short are bounded to <= maxDirectMapKeyBytes
		cur, ok := t.short[name]
		switch {
		case !ok:
			//ekuma:bounded-chunk keys in d.short are bounded to <= maxDirectMapKeyBytes
			t.short[name] = r
		case cur.Kind == Ambiguous:
		case r.Kind == Ambiguous || r.Module != cur.Module || r.Binding != cur.Binding:
			//ekuma:bounded-chunk keys in d.short are bounded to <= maxDirectMapKeyBytes
			t.short[name] = Resolution[M]{Kind: Ambiguous}
		}
	}
	for h, bucket := range d.large {
		pacer.Steps(poller, pollStep)
		for _, entry := range bucket {
			pacer.Steps(poller, pollStep)
			cur, ok := t.getLarge(poller, pacer, h, entry.key)
			switch {
			case !ok:
				t.setLarge(poller, pacer, h, entry.key, entry.val)
			case cur.Kind == Ambiguous:
			case entry.val.Kind == Ambiguous || entry.val.Module != cur.Module || entry.val.Binding != cur.Binding:
				t.setLarge(poller, pacer, h, entry.key, Resolution[M]{Kind: Ambiguous})
			}
		}
	}
	return t
}
