// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"math/bits"
	"slices"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// maxIdleSparseIndices is the cached entry count above which sparseIndexCache is eligible
// for stale sweeping once its cached shape is collected.
const maxIdleSparseIndices = 4096

const (
	// sparseTreeMinKeys is the minimum number of keys in a non-root B-tree node.
	sparseTreeMinKeys = 31
	// sparseTreeMaxKeys is the maximum number of keys in a B-tree node (2*sparseTreeMinKeys + 1).
	sparseTreeMaxKeys = 63
)

type sparseIndexKey interface {
	uint32 | int64
}

type sparseIndexNode[K sparseIndexKey] struct {
	children *[sparseTreeMaxKeys + 1]*sparseIndexNode[K]
	keys     [sparseTreeMaxKeys]K
	n        uint8
}

type sparseIndexTree[K sparseIndexKey] struct {
	root   *sparseIndexNode[K]
	length int
}

func (t *sparseIndexTree[K]) nextGE(target K) (K, bool) {
	var best K
	var foundBest bool
	n := t.root
	//ekuma:bounded-loop B-tree height over index keys is at most 11 (32^11 > 2^53)
	for n != nil {
		p, found := slices.BinarySearch(n.keys[:n.n], target)
		if found {
			return target, true
		}
		if p < int(n.n) {
			best = n.keys[p]
			foundBest = true
		}
		if n.children == nil {
			break
		}
		n = n.children[p]
	}
	return best, foundBest
}

func (t *sparseIndexTree[K]) prevLE(target K) (K, bool) {
	var best K
	var foundBest bool
	n := t.root
	//ekuma:bounded-loop B-tree height over index keys is at most 11 (32^11 > 2^53)
	for n != nil {
		p, found := slices.BinarySearch(n.keys[:n.n], target)
		if found {
			return target, true
		}
		if p > 0 {
			best = n.keys[p-1]
			foundBest = true
		}
		if n.children == nil {
			break
		}
		n = n.children[p]
	}
	return best, foundBest
}

func splitSparseChild[K sparseIndexKey, P poll.Mode](p P, parent *sparseIndexNode[K], i int) {
	y := parent.children[i]
	if poll.Enabled[P]() {
		poll.BeforeAllocFor[sparseIndexNode[K]](p, 1)
		if y.children != nil {
			poll.BeforeAllocFor[[sparseTreeMaxKeys + 1]*sparseIndexNode[K]](p, 1)
		}
	}
	z := &sparseIndexNode[K]{
		n: sparseTreeMinKeys,
	}
	copy(z.keys[:sparseTreeMinKeys], y.keys[sparseTreeMinKeys+1:])
	if y.children != nil {
		z.children = new([sparseTreeMaxKeys + 1]*sparseIndexNode[K])
		copy(z.children[:sparseTreeMinKeys+1], y.children[sparseTreeMinKeys+1:])
		clear(y.children[sparseTreeMinKeys+1:])
	}
	median := y.keys[sparseTreeMinKeys]
	y.n = sparseTreeMinKeys
	copy(parent.keys[i+1:parent.n+1], parent.keys[i:parent.n])
	parent.keys[i] = median
	copy(parent.children[i+2:parent.n+2], parent.children[i+1:parent.n+1])
	parent.children[i+1] = z
	parent.n++
}

func insertSparseIndex[K sparseIndexKey, P poll.Mode](t *sparseIndexTree[K], p P, x K) {
	if t.root == nil {
		if poll.Enabled[P]() {
			poll.BeforeAllocFor[sparseIndexNode[K]](p, 1)
		}
		r := &sparseIndexNode[K]{
			n: 1,
		}
		r.keys[0] = x
		t.root = r
		t.length = 1
		return
	}
	if t.root.n == sparseTreeMaxKeys {
		if poll.Enabled[P]() {
			poll.BeforeAllocFor[sparseIndexNode[K]](p, 1)
			poll.BeforeAllocFor[[sparseTreeMaxKeys + 1]*sparseIndexNode[K]](p, 1)
		}
		r := &sparseIndexNode[K]{
			children: new([sparseTreeMaxKeys + 1]*sparseIndexNode[K]),
		}
		r.children[0] = t.root
		splitSparseChild(p, r, 0)
		t.root = r
	}
	cur := t.root
	//ekuma:bounded-loop B-tree height over index keys is at most 11 (32^11 > 2^53)
	for {
		pos, found := slices.BinarySearch(cur.keys[:cur.n], x)
		if found {
			return
		}
		if cur.children == nil {
			copy(cur.keys[pos+1:cur.n+1], cur.keys[pos:cur.n])
			cur.keys[pos] = x
			cur.n++
			t.length++
			return
		}
		if cur.children[pos].n == sparseTreeMaxKeys {
			splitSparseChild(p, cur, pos)
			if x == cur.keys[pos] {
				return
			}
			if x > cur.keys[pos] {
				pos++
			}
		}
		cur = cur.children[pos]
	}
}

func borrowSparseFromPrev[K sparseIndexKey](parent *sparseIndexNode[K], idx int) {
	child := parent.children[idx]
	sibling := parent.children[idx-1]
	copy(child.keys[1:child.n+1], child.keys[:child.n])
	child.keys[0] = parent.keys[idx-1]
	if child.children != nil {
		copy(child.children[1:child.n+2], child.children[:child.n+1])
		child.children[0] = sibling.children[sibling.n]
		sibling.children[sibling.n] = nil
	}
	parent.keys[idx-1] = sibling.keys[sibling.n-1]
	child.n++
	sibling.n--
}

func borrowSparseFromNext[K sparseIndexKey](parent *sparseIndexNode[K], idx int) {
	child := parent.children[idx]
	sibling := parent.children[idx+1]
	child.keys[child.n] = parent.keys[idx]
	if child.children != nil {
		child.children[child.n+1] = sibling.children[0]
	}
	parent.keys[idx] = sibling.keys[0]
	copy(sibling.keys[:sibling.n-1], sibling.keys[1:sibling.n])
	if sibling.children != nil {
		copy(sibling.children[:sibling.n], sibling.children[1:sibling.n+1])
		sibling.children[sibling.n] = nil
	}
	child.n++
	sibling.n--
}

func mergeSparseChildren[K sparseIndexKey](parent *sparseIndexNode[K], idx int) {
	left := parent.children[idx]
	right := parent.children[idx+1]
	left.keys[left.n] = parent.keys[idx]
	copy(left.keys[left.n+1:left.n+1+right.n], right.keys[:right.n])
	if left.children != nil {
		copy(left.children[left.n+1:left.n+1+right.n+1], right.children[:right.n+1])
	}
	left.n += 1 + right.n
	copy(parent.keys[idx:parent.n-1], parent.keys[idx+1:parent.n])
	copy(parent.children[idx+1:parent.n], parent.children[idx+2:parent.n+1])
	parent.children[parent.n] = nil
	parent.n--
}

func (t *sparseIndexTree[K]) delete(x K) {
	if t.root == nil {
		return
	}
	cur := t.root
	//ekuma:bounded-loop B-tree height over index keys is at most 11 (32^11 > 2^53)
	for {
		p, found := slices.BinarySearch(cur.keys[:cur.n], x)
		if found {
			if cur.children == nil {
				copy(cur.keys[p:cur.n-1], cur.keys[p+1:cur.n])
				cur.n--
				t.length--
				break
			}
			if cur.children[p].n > sparseTreeMinKeys {
				c := cur.children[p]
				//ekuma:bounded-loop B-tree height over index keys is at most 11
				for c.children != nil {
					c = c.children[c.n]
				}
				pred := c.keys[c.n-1]
				cur.keys[p] = pred
				cur = cur.children[p]
				x = pred
				continue
			}
			if cur.children[p+1].n > sparseTreeMinKeys {
				c := cur.children[p+1]
				//ekuma:bounded-loop B-tree height over index keys is at most 11
				for c.children != nil {
					c = c.children[0]
				}
				succ := c.keys[0]
				cur.keys[p] = succ
				cur = cur.children[p+1]
				x = succ
				continue
			}
			mergeSparseChildren(cur, p)
			cur = cur.children[p]
			continue
		}
		if cur.children == nil {
			break
		}
		if cur.children[p].n == sparseTreeMinKeys {
			if p > 0 && cur.children[p-1].n > sparseTreeMinKeys {
				borrowSparseFromPrev(cur, p)
			} else if p < int(cur.n) && cur.children[p+1].n > sparseTreeMinKeys {
				borrowSparseFromNext(cur, p)
			} else if p < int(cur.n) {
				mergeSparseChildren(cur, p)
			} else {
				mergeSparseChildren(cur, p-1)
				p--
			}
		}
		cur = cur.children[p]
	}
	if t.root.n == 0 {
		if t.root.children != nil {
			t.root = t.root.children[0]
		} else {
			t.root = nil
		}
	}
}

func (t *sparseIndexTree[K]) collect(p poll.Poller) []K {
	if t.length == 0 {
		return nil
	}
	dst := poll.MakeSlice[K](p, t.length)
	pos := 0
	var pacer poll.Pacer
	var visit func(n *sparseIndexNode[K])
	visit = func(n *sparseIndexNode[K]) {
		if n.children == nil {
			for i := 0; i < int(n.n); i++ {
				pacer.Step(p)
				dst[pos] = n.keys[i]
				pos++
			}
			return
		}
		for i := 0; i < int(n.n); i++ {
			visit(n.children[i])
			pacer.Step(p)
			dst[pos] = n.keys[i]
			pos++
		}
		visit(n.children[n.n])
	}
	visit(t.root)
	pacer.Flush(p)
	return dst
}

// sparseIndexCacheSlots is the maximum LRU capacity of sparseIndexCache and largeIndexCache.
const sparseIndexCacheSlots = 64

// maxIndexCacheTotal bounds the total number of cached index entries retained across
// non-largest shapes in sparseIndexCache and largeIndexCache.
const maxIndexCacheTotal = 1 << 18

type sparseIndexEntry struct {
	check sparseIndexCheckState

	// shape, shapeID, and count identify the shape whose array index keys tree holds in
	// ascending order. A private shape only grows in place, so its count tells whether the keys
	// changed. shape is held weakly so the cache does not keep a dropped realm's shape alive,
	// and shapeID is checked before calling shape.Value so unrelated shapes do not shade a
	// dying shape during concurrent GC.
	shape   weak.Pointer[Shape]
	shapeID uint64
	count   int32
	tree    sparseIndexTree[uint32]
	// prev and next are 1-based indices into sparseIndexCache.entries (0 means none).
	prev int32
	next int32
}

// sparseIndexCache holds the array indices of recently queried sparse shapes in LRU order.
type sparseIndexCache struct {
	byID       map[uint64]int
	entries    []sparseIndexEntry
	head       int32
	tail       int32
	free       int32
	count      int
	total      int
	sweepEpoch uint32
}

func (c *sparseIndexCache) retainedCount() int {
	return c.total
}

func (c *sparseIndexCache) hasShape(s *Shape) bool {
	if id, ok := c.byID[s.id]; ok {
		e := &c.entries[id-1]
		return e.count == s.count && e.shape.Value() == s
	}
	return false
}

func (c *sparseIndexCache) moveToFront(id int32) {
	if c.head == id {
		return
	}
	e := &c.entries[id-1]
	if e.prev != 0 {
		c.entries[e.prev-1].next = e.next
	} else {
		c.head = e.next
	}
	if e.next != 0 {
		c.entries[e.next-1].prev = e.prev
	} else {
		c.tail = e.prev
	}
	e.prev = 0
	e.next = c.head
	if c.head != 0 {
		c.entries[c.head-1].prev = id
	} else {
		c.tail = id
	}
	c.head = id
}

func (c *sparseIndexCache) unlinkAndFree(id int32) {
	e := &c.entries[id-1]
	c.total -= e.tree.length
	delete(c.byID, e.shapeID)
	if e.prev != 0 {
		c.entries[e.prev-1].next = e.next
	} else {
		c.head = e.next
	}
	if e.next != 0 {
		c.entries[e.next-1].prev = e.prev
	} else {
		c.tail = e.prev
	}
	*e = sparseIndexEntry{next: c.free}
	c.free = id
	c.count--
	if c.count == 0 {
		c.byID = nil
		c.entries = nil
		c.head = 0
		c.tail = 0
		c.free = 0
		c.total = 0
	}
}

func (c *sparseIndexCache) insert(s *Shape, tree sparseIndexTree[uint32]) *sparseIndexEntry {
	if c.count > 0 {
		if ep, ok := gcCyclesElapsed(c.sweepEpoch); ok {
			c.sweepStale()
			c.sweepEpoch = ep
		}
	} else {
		c.sweepEpoch = currentGCEpoch()
	}
	if c.byID == nil {
		c.byID = make(map[uint64]int)
	}
	if oldID, ok := c.byID[s.id]; ok {
		c.unlinkAndFree(int32(oldID))
		if c.byID == nil {
			c.byID = make(map[uint64]int)
		}
	}
	if c.count >= sparseIndexCacheSlots {
		c.unlinkAndFree(c.tail)
	}
	var id int32
	if c.free != 0 {
		id = c.free
		c.free = c.entries[id-1].next
	} else {
		c.entries = append(c.entries, sparseIndexEntry{})
		id = int32(len(c.entries))
	}
	c.entries[id-1] = sparseIndexEntry{
		shape:   weak.Make(s),
		shapeID: s.id,
		count:   s.count,
		tree:    tree,
		next:    c.head,
	}
	if c.head != 0 {
		c.entries[c.head-1].prev = id
	} else {
		c.tail = id
	}
	c.head = id
	c.byID[s.id] = int(id)
	c.count++
	c.total += tree.length
	if c.count > 1 && c.total > maxIndexCacheTotal {
		c.evictExcess()
	}
	return &c.entries[id-1]
}

func (c *sparseIndexCache) maxEntryLen() int {
	var best int
	//ekuma:bounded-loop bounded by sparseIndexCacheSlots (64)
	for id := c.head; id != 0; id = c.entries[id-1].next {
		if n := c.entries[id-1].tree.length; n > best {
			best = n
		}
	}
	return best
}

func (c *sparseIndexCache) evictExcess() {
	//ekuma:bounded-loop bounded by sparseIndexCacheSlots (64)
	for c.count > 1 && c.total-c.maxEntryLen() > maxIndexCacheTotal {
		c.unlinkAndFree(c.tail)
	}
}

func (c *sparseIndexCache) sweepStale() {
	//ekuma:bounded-loop bounded by sparseIndexCacheSlots (64)
	for id := c.head; id != 0; {
		next := c.entries[id-1].next
		if c.entries[id-1].shape.Value() == nil {
			c.unlinkAndFree(id)
		}
		id = next
	}
	c.sweepEpoch = currentGCEpoch()
}

func (c *sparseIndexCache) ensure(o *Object) *sparseIndexEntry {
	s := o.shape
	if s.count == 0 {
		o.clearSparse()
		return nil
	}
	if id, ok := c.byID[s.id]; ok {
		e := &c.entries[id-1]
		if e.count == s.count && e.shape.Value() == s {
			c.moveToFront(int32(id))
			if ValidateExec {
				e.checkSparseIndices(s)
			}
			if e.tree.length == 0 {
				o.clearSparse()
			}
			return e
		}
		c.unlinkAndFree(int32(id))
	}
	var tree sparseIndexTree[uint32]
	if s.private {
		for i, k := range s.order {
			PollerPollAtIndex(&s.space.Poller, int64(i))
			if k == nil || k.kind != KindString {
				continue
			}
			if idx, ok := StringIndex(ObjectRawString(k)); ok {
				insertSparseIndex(&tree, &s.space.Poller, idx)
			}
		}
		PollerFinishPollAt(&s.space.Poller, int64(len(s.order)))
	} else {
		var steps int64
		t := s
		for ; t.parent != nil; t = t.parent {
			PollerPollAtIndex(&s.space.Poller, steps)
			steps++
			if t.key.kind != KindString {
				continue
			}
			if idx, ok := StringIndex(ObjectRawString(t.key)); ok {
				insertSparseIndex(&tree, &s.space.Poller, idx)
			}
		}
		for _, e := range t.small {
			PollerPollAtIndex(&s.space.Poller, steps)
			steps++
			if e.key.kind != KindString {
				continue
			}
			if idx, ok := StringIndex(ObjectRawString(e.key)); ok {
				insertSparseIndex(&tree, &s.space.Poller, idx)
			}
		}
		for k := range t.table {
			PollerPollAtIndex(&s.space.Poller, steps)
			steps++
			if k.kind != KindString {
				continue
			}
			if idx, ok := StringIndex(ObjectRawString(k)); ok {
				insertSparseIndex(&tree, &s.space.Poller, idx)
			}
		}
		PollerFinishPollAt(&s.space.Poller, steps)
	}
	if tree.length == 0 {
		o.clearSparse()
		return nil
	}
	return c.insert(s, tree)
}

// nextGE returns the smallest array index in o's shape that is >= target.
func (c *sparseIndexCache) nextGE(o *Object, target uint32) (uint32, bool) {
	e := c.ensure(o)
	if e == nil {
		return 0, false
	}
	return e.tree.nextGE(target)
}

// prevLE returns the largest array index in o's shape that is <= target.
func (c *sparseIndexCache) prevLE(o *Object, target uint32) (uint32, bool) {
	e := c.ensure(o)
	if e == nil {
		return 0, false
	}
	return e.tree.prevLE(target)
}

// SpaceSparsePrevLE returns the largest array index in o's shape that is <= target.
func SpaceSparsePrevLE(sp *Space, o *Object, target uint32) (uint32, bool) {
	return sp.sparseIndices.prevLE(o, target)
}

// list returns the array indices that o stores in its shape, in ascending order.
func (c *sparseIndexCache) list(o *Object) []uint32 {
	e := c.ensure(o)
	if e == nil {
		return nil
	}
	return e.tree.collect(&o.shape.space.Poller)
}

// SortUint32 sorts s in ascending order, checking p for interruptions on large slices.
func SortUint32(p *Poller, s []uint32) {
	if len(s) <= poll.Interval {
		p.ChargeWork(len(s))
		slices.Sort(s)
		return
	}
	src, dst := s, poll.MakeSlice[uint32](p, len(s))
	count := poll.MakeSlice[int](p, 1<<16)
	for shift := 0; shift < 32; shift += 16 {
		//ekuma:bounded-bulk clears fixed 1<<16 radix histogram slice
		clear(count)
		for i, v := range src {
			PollerPollAtIndex(p, int64(i))
			count[(v>>shift)&0xFFFF]++
		}
		PollerFinishPollAt(p, int64(len(src)))
		sum := 0
		//ekuma:bounded-loop fixed 65536-entry radix-16 bucket prefix sum; data loops poll
		for d, c := range count {
			count[d] = sum
			sum += c
		}
		for i, v := range src {
			PollerPollAtIndex(p, int64(i))
			b := (v >> shift) & 0xFFFF
			dst[count[b]] = v
			count[b]++
		}
		PollerFinishPollAt(p, int64(len(src)))
		src, dst = dst, src
	}
}

// sparseIndexCacheAdd updates the cache for the addition of key to the shape old (which had
// oldCount properties), resulting in shape s.
func sparseIndexCacheAdd[P poll.Mode](c *sparseIndexCache, p P, old *Shape, oldCount int32, s *Shape, key *Object) {
	id, ok := c.byID[old.id]
	if !ok {
		return
	}
	e := &c.entries[id-1]
	if e.count != oldCount || e.shape.Value() != old {
		return
	}
	if old != s {
		if _, exists := c.byID[s.id]; exists {
			c.unlinkAndFree(int32(id))
			return
		}
	}
	if key.kind == KindString {
		if i, ok := StringIndex(ObjectRawString(key)); ok {
			prevLen := e.tree.length
			insertSparseIndex(&e.tree, p, i)
			c.total += e.tree.length - prevLen
		}
	}
	if old != s {
		delete(c.byID, old.id)
		e.shape = weak.Make(s)
		e.shapeID = s.id
		c.byID[s.id] = id
	}
	e.count = s.count
	if c.count > 1 && c.total > maxIndexCacheTotal {
		c.moveToFront(int32(id))
		c.evictExcess()
	}
}

// remove updates the cache for the deletion of key from the shape old, which made the shape s.
// It reports whether the cached shape now contains zero array-index keys.
func (c *sparseIndexCache) remove(old, s *Shape, key *Object) bool {
	id, ok := c.byID[old.id]
	if !ok {
		return false
	}
	e := &c.entries[id-1]
	if e.count != old.count || e.shape.Value() != old {
		return false
	}
	if key.kind == KindString {
		if i, ok := StringIndex(ObjectRawString(key)); ok {
			prevLen := e.tree.length
			e.tree.delete(i)
			c.total += e.tree.length - prevLen
		}
	}
	if e.tree.length == 0 {
		c.unlinkAndFree(int32(id))
		return true
	}
	if old != s {
		if _, exists := c.byID[s.id]; exists {
			c.unlinkAndFree(int32(id))
			return false
		}
		delete(c.byID, old.id)
		e.shape = weak.Make(s)
		e.shapeID = s.id
		c.byID[s.id] = id
	}
	e.count = s.count
	return false
}

const (
	// minLargeIndex is the smallest canonical integer property index above MaxArrayIndex.
	minLargeIndex int64 = int64(MaxArrayIndex) + 1
	// maxLargeIndex is the largest safe integer index (2^53 - 1).
	maxLargeIndex int64 = (1 << 53) - 1
)

// largeStringIndex returns the integer property index in [minLargeIndex, maxLargeIndex]
// whose canonical decimal string form is s.
func largeStringIndex(s wtf8.String) (int64, bool) {
	if len(s) < 10 || len(s) > 16 || s[0] < '1' || s[0] > '9' {
		return 0, false
	}
	var n int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	if n < minLargeIndex || n > maxLargeIndex {
		return 0, false
	}
	return n, true
}

func isLargeIndexKey(key *Object) bool {
	if key == nil || key.kind != KindString {
		return false
	}
	_, ok := largeStringIndex(ObjectRawString(key))
	return ok
}

type largeIndexEntry struct {
	check   sparseIndexCheckState
	shape   weak.Pointer[Shape]
	shapeID uint64
	count   int32
	tree    sparseIndexTree[int64]
	// prev and next are 1-based indices into largeIndexCache.entries (0 means none).
	prev int32
	next int32
}

// largeIndexCache holds the canonical integer property keys in [minLargeIndex, maxLargeIndex]
// of recently queried shapes in LRU order.
type largeIndexCache struct {
	byID       map[uint64]int
	entries    []largeIndexEntry
	head       int32
	tail       int32
	free       int32
	count      int
	total      int
	sweepEpoch uint32
}

func (c *largeIndexCache) retainedCount() int {
	return c.total
}

func (c *largeIndexCache) moveToFront(id int32) {
	if c.head == id {
		return
	}
	e := &c.entries[id-1]
	if e.prev != 0 {
		c.entries[e.prev-1].next = e.next
	} else {
		c.head = e.next
	}
	if e.next != 0 {
		c.entries[e.next-1].prev = e.prev
	} else {
		c.tail = e.prev
	}
	e.prev = 0
	e.next = c.head
	if c.head != 0 {
		c.entries[c.head-1].prev = id
	} else {
		c.tail = id
	}
	c.head = id
}

func (c *largeIndexCache) unlinkAndFree(id int32) {
	e := &c.entries[id-1]
	c.total -= e.tree.length
	delete(c.byID, e.shapeID)
	if e.prev != 0 {
		c.entries[e.prev-1].next = e.next
	} else {
		c.head = e.next
	}
	if e.next != 0 {
		c.entries[e.next-1].prev = e.prev
	} else {
		c.tail = e.prev
	}
	*e = largeIndexEntry{next: c.free}
	c.free = id
	c.count--
	if c.count == 0 {
		c.byID = nil
		c.entries = nil
		c.head = 0
		c.tail = 0
		c.free = 0
		c.total = 0
	}
}

func (c *largeIndexCache) insert(s *Shape, tree sparseIndexTree[int64]) *largeIndexEntry {
	if c.count > 0 {
		if ep, ok := gcCyclesElapsed(c.sweepEpoch); ok {
			c.sweepStale()
			c.sweepEpoch = ep
		}
	} else {
		c.sweepEpoch = currentGCEpoch()
	}
	if c.byID == nil {
		c.byID = make(map[uint64]int)
	}
	if oldID, ok := c.byID[s.id]; ok {
		c.unlinkAndFree(int32(oldID))
		if c.byID == nil {
			c.byID = make(map[uint64]int)
		}
	}
	if c.count >= sparseIndexCacheSlots {
		c.unlinkAndFree(c.tail)
	}
	var id int32
	if c.free != 0 {
		id = c.free
		c.free = c.entries[id-1].next
	} else {
		c.entries = append(c.entries, largeIndexEntry{})
		id = int32(len(c.entries))
	}
	c.entries[id-1] = largeIndexEntry{
		shape:   weak.Make(s),
		shapeID: s.id,
		count:   s.count,
		tree:    tree,
		next:    c.head,
	}
	if c.head != 0 {
		c.entries[c.head-1].prev = id
	} else {
		c.tail = id
	}
	c.head = id
	c.byID[s.id] = int(id)
	c.count++
	c.total += tree.length
	if c.count > 1 && c.total > maxIndexCacheTotal {
		c.evictExcess()
	}
	return &c.entries[id-1]
}

func (c *largeIndexCache) maxEntryLen() int {
	var best int
	//ekuma:bounded-loop bounded by sparseIndexCacheSlots (64)
	for id := c.head; id != 0; id = c.entries[id-1].next {
		if n := c.entries[id-1].tree.length; n > best {
			best = n
		}
	}
	return best
}

func (c *largeIndexCache) evictExcess() {
	//ekuma:bounded-loop bounded by sparseIndexCacheSlots (64)
	for c.count > 1 && c.total-c.maxEntryLen() > maxIndexCacheTotal {
		c.unlinkAndFree(c.tail)
	}
}

func (c *largeIndexCache) sweepStale() {
	//ekuma:bounded-loop bounded by sparseIndexCacheSlots (64)
	for id := c.head; id != 0; {
		next := c.entries[id-1].next
		if c.entries[id-1].shape.Value() == nil {
			c.unlinkAndFree(id)
		}
		id = next
	}
	c.sweepEpoch = currentGCEpoch()
}

func (c *largeIndexCache) ensure(o *Object) *largeIndexEntry {
	s := o.shape
	if s.count == 0 || !s.hasLargeIndex {
		return nil
	}
	if id, ok := c.byID[s.id]; ok {
		e := &c.entries[id-1]
		if e.count == s.count && e.shape.Value() == s {
			c.moveToFront(int32(id))
			if ValidateExec {
				e.checkLargeIndices(s)
			}
			return e
		}
		c.unlinkAndFree(int32(id))
	}
	var tree sparseIndexTree[int64]
	if s.private {
		for i, k := range s.order {
			PollerPollAtIndex(&s.space.Poller, int64(i))
			if k == nil || k.kind != KindString {
				continue
			}
			if idx, ok := largeStringIndex(ObjectRawString(k)); ok {
				insertSparseIndex(&tree, &s.space.Poller, idx)
			}
		}
		PollerFinishPollAt(&s.space.Poller, int64(len(s.order)))
	} else {
		var steps int64
		t := s
		for ; t.parent != nil; t = t.parent {
			PollerPollAtIndex(&s.space.Poller, steps)
			steps++
			if t.key.kind != KindString {
				continue
			}
			if idx, ok := largeStringIndex(ObjectRawString(t.key)); ok {
				insertSparseIndex(&tree, &s.space.Poller, idx)
			}
		}
		for _, e := range t.small {
			PollerPollAtIndex(&s.space.Poller, steps)
			steps++
			if e.key.kind != KindString {
				continue
			}
			if idx, ok := largeStringIndex(ObjectRawString(e.key)); ok {
				insertSparseIndex(&tree, &s.space.Poller, idx)
			}
		}
		for k := range t.table {
			PollerPollAtIndex(&s.space.Poller, steps)
			steps++
			if k.kind != KindString {
				continue
			}
			if idx, ok := largeStringIndex(ObjectRawString(k)); ok {
				insertSparseIndex(&tree, &s.space.Poller, idx)
			}
		}
		PollerFinishPollAt(&s.space.Poller, steps)
	}
	if tree.length == 0 {
		s.hasLargeIndex = false
		return nil
	}
	return c.insert(s, tree)
}

// nextGE returns the smallest large index in o's shape that is >= target.
func (c *largeIndexCache) nextGE(o *Object, target int64) (int64, bool) {
	e := c.ensure(o)
	if e == nil || e.tree.length == 0 {
		return 0, false
	}
	return e.tree.nextGE(target)
}

// prevLE returns the largest large index in o's shape that is <= target.
func (c *largeIndexCache) prevLE(o *Object, target int64) (int64, bool) {
	e := c.ensure(o)
	if e == nil || e.tree.length == 0 {
		return 0, false
	}
	return e.tree.prevLE(target)
}

// largeIndexCacheAdd updates the cache for the addition of key to the shape old (which had
// oldCount properties), resulting in shape s.
func largeIndexCacheAdd[P poll.Mode](c *largeIndexCache, p P, old *Shape, oldCount int32, s *Shape, key *Object) {
	id, ok := c.byID[old.id]
	if !ok {
		return
	}
	e := &c.entries[id-1]
	if e.count != oldCount || e.shape.Value() != old {
		return
	}
	if old != s {
		if _, exists := c.byID[s.id]; exists {
			c.unlinkAndFree(int32(id))
			return
		}
	}
	if key.kind == KindString {
		if i, ok := largeStringIndex(ObjectRawString(key)); ok {
			prevLen := e.tree.length
			insertSparseIndex(&e.tree, p, i)
			c.total += e.tree.length - prevLen
		}
	}
	if old != s {
		delete(c.byID, old.id)
		e.shape = weak.Make(s)
		e.shapeID = s.id
		c.byID[s.id] = id
	}
	e.count = s.count
	if c.count > 1 && c.total > maxIndexCacheTotal {
		c.moveToFront(int32(id))
		c.evictExcess()
	}
}

// remove updates the cache for the deletion of key from the shape old, which made the shape s.
func (c *largeIndexCache) remove(old, s *Shape, key *Object) {
	id, ok := c.byID[old.id]
	if !ok {
		return
	}
	e := &c.entries[id-1]
	if e.count != old.count || e.shape.Value() != old {
		return
	}
	if key.kind == KindString {
		if i, ok := largeStringIndex(ObjectRawString(key)); ok {
			prevLen := e.tree.length
			e.tree.delete(i)
			c.total += e.tree.length - prevLen
		}
	}
	if e.tree.length == 0 {
		s.hasLargeIndex = false
		c.unlinkAndFree(int32(id))
		return
	}
	if old != s {
		if _, exists := c.byID[s.id]; exists {
			c.unlinkAndFree(int32(id))
			return
		}
		delete(c.byID, old.id)
		e.shape = weak.Make(s)
		e.shapeID = s.id
		c.byID[s.id] = id
	}
	e.count = s.count
}

// denseFactor is the largest number of slots per element for which [RealmPart.densify] moves the
// array index properties of an object into elems.
const denseFactor = 4

// minSparsifyElems is the smallest dense elems length at which deletions or growth check whether
// mostly-hole elements should move to sparse storage.
const minSparsifyElems = 2048

// sparsifyFactor is the number of slots per live element from which dense elems move to sparse
// storage. It is larger than denseFactor to avoid oscillating.
const sparsifyFactor = 16

// denseArrayIndices is the maximum array length for which a descending second store
// (such as a[--n] = x) promotes a sparse single-element array into dense elems.
const denseArrayIndices = 1024

// growElems reports whether storing the index i should extend elems.
func growElems(elems []Value, i uint32) bool {
	return growElemsCap(len(elems), cap(elems), i)
}

func growElemsCap(elemsLen, elemsCap int, i uint32) bool {
	if int64(i) >= maxDenseValueSliceLen.Load() {
		return false
	}
	n := int64(elemsLen)
	return int64(i) < int64(elemsCap) || int64(i) <= n+n/2+16
}

// RealmDeleteElement deletes the dense element at index i of o, which must exist.
// It returns false without changing o if boxing would exceed [MaxValueSliceLen].
func RealmDeleteElement(r *RealmPart, o *Object, i uint32) bool {
	if !o.elemsFit(int64(ObjectElemCount(o)), false) {
		return false
	}
	ObjectStoreElement(o, i, Hole)
	r.maybeSparsifyElems(o)
	return true
}

// RealmMaybeSparsifyElems checks whether o's dense elements have become mostly holes and moves
// them to sparse storage when so.
func RealmMaybeSparsifyElems(r *RealmPart, o *Object) {
	r.maybeSparsifyElems(o)
}

func (r *RealmPart) maybeSparsifyElems(o *Object) {
	r.Space.maybeSparsifyElemsBy(o, 1)
}

func (sp *Space) maybeSparsifyElemsBy(o *Object, delta uint32) bool {
	n := o.elemsLen
	if n < minSparsifyElems {
		return false
	}
	m := o.ensureMeta()
	shift := bits.Len(uint(n)) - 6
	step := uint32(1) << shift
	prev := m.deleteTick
	m.deleteTick += delta
	if (delta >= step || m.deleteTick>>shift != prev>>shift) && sp.sparsifyElems(o) {
		m.deleteTick = 0
		return true
	}
	return false
}

// sparsifyElems moves the non-hole elements of o into o's shape and releases dense elements when
// o is not exotic and at most one in sparsifyFactor of the slots of dense elements holds an
// element. It reports whether it sparsified o.
func (sp *Space) sparsifyElems(o *Object) bool {
	if o.flags&objExotic != 0 {
		return false
	}
	elems := o.valueElems()
	threshold := len(elems) / sparsifyFactor
	live := 0
	for i, e := range elems {
		PollerPollAtIndex(&sp.Poller, int64(i))
		if !e.IsHole() {
			live++
			if live > threshold {
				PollerFinishPollAt(&sp.Poller, int64(i+1))
				return false
			}
		}
	}
	PollerFinishPollAt(&sp.Poller, int64(len(elems)))
	elems = o.detachElems()
	if live > 0 {
		sp.populateSparseElems(o, elems, live)
	}
	o.leaveElems(elems)
	return true
}

func (sp *Space) populateSparseElems(o *Object, elems []Value, live int) {
	o.flags |= objSparse
	if live > PrivateShapeThreshold && !o.shape.private {
		ObjectMakePrivate(o)
	}
	for idx, e := range elems {
		PollerPollAtIndex(&sp.Poller, int64(idx))
		if !e.IsHole() {
			SpaceAdd(sp, o, spaceIndexName(sp, &sp.Poller, uint32(idx)), e, FlagsData)
		}
	}
	PollerFinishPollAt(&sp.Poller, int64(len(elems)))
}

// RealmAddIndex creates the data property with the array index i on o, which has no such own property.
// It reports false when o does not allow it or [ObjectElemOverflows] reports true.
func RealmAddIndex(r *RealmPart, o *Object, i uint32, val Value, flags uint8) bool {
	if o.flags&objNotExtensible != 0 {
		return false
	}
	o.touchProtoElems()
	if o.isPacked() {
		var extra int
		if flags == FlagsData && uint(i) == uint(o.elemsLen) {
			if val.o == numberObject && o.elemsLen < denseSliceLimit() {
				o.appendNum(val.n)
				if o.kind == KindArray {
					o.length = max(o.length, i+1)
				}
				return true
			}
			if int64(o.elemsLen) < maxDenseValueSliceLen.Load() {
				extra = 1
			}
		}
		if !o.elemsFit(int64(o.elemsLen)+int64(extra), false) {
			return false
		}
		o.unpackNums(extra)
	}
	if o.kind == KindArray && i >= o.length {
		if o.flags&objFrozenLength != 0 {
			return false
		}
		o.length = i + 1
	}
	n := ObjectElemCount(o)
	if flags == FlagsData {
		if uint(i) < uint(n) {
			o.valueElems()[i] = val
			return true
		}
		if uint(i) == uint(n) && n == ObjectElemRoom(o) && val.o == numberObject &&
			(n >= packElemsThreshold || o.kind == KindObject && n == packObjectElemsThreshold) &&
			o.tryPackNums(val.n) {
			return true
		}
		if growElemsCap(n, ObjectElemRoom(o), i) {
			if int64(i) >= int64(ObjectElemRoom(o)) && n >= minSparsifyElems && r.sparsifyElems(o) {
				// Dense elems were mostly holes and moved to sparse storage; fall through.
			} else {
				//ekuma:bounded-narrow growElems guards int64(i) < maxDenseElems (<= math.MaxInt32/16 on 32-bit)
				o.reserveElems(int(i) + 1 - n)
				var pacer poll.Pacer
				for uint32(o.elemsLen) < i {
					pacer.Step(&r.Poller)
					o.pushElem(Hole)
				}
				pacer.Flush(&r.Poller)
				o.pushElem(val)
				// The elements may have reached the indices in the shape. Checking only when their
				// number passes a power of two bounds the cost of the checks by that of the growth.
				if o.flags&objSparse != 0 && bits.Len(uint(n)) != bits.Len(uint(o.elemsLen)) {
					r.densify(o)
				}
				return true
			}
		}
	}
	o.flags |= objSparse
	SpaceAdd(r.Space, o, RealmIndexName(r, i), val, flags)
	// Checking only when the number of properties in the shape reaches a power of two bounds
	// the cost of the checks by that of the additions. The elements would need more than i
	// slots.
	if c := int64(o.shape.count); flags == FlagsData && c&(c-1) == 0 && (int64(ObjectElemCount(o))+c)*denseFactor > int64(i) {
		r.densify(o)
	}
	return true
}

// RealmSetSparseIndex stores val at sparse array index i on o when o is a plain sparse array or object
// with no indexed prototype properties. It returns (stored, handled); when handled is false the
// caller must take the general [[Set]] path.
func RealmSetSparseIndex(r *RealmPart, o *Object, i uint32, val Value) (stored, handled bool) {
	if o.flags&(objSparse|objExotic|objIsProto) != objSparse ||
		(o.class != ClassArray && o.class != ClassObject) ||
		uint(i) < uint(ObjectElemCount(o)) || !ObjectInheritsNoIndex(o) {
		return false, false
	}
	key := SpaceIndexKey(r.Space, i)
	if key != nil {
		if p, ok := o.shape.Lookup(key); ok {
			if p.flags&(FlagAccessor|FlagWritable) == FlagWritable {
				ValueSeal(val)
				o.writeSlot(int(p.slot), val)
				return true, true
			}
			return false, false
		}
	}
	if o.flags&objNotExtensible != 0 {
		return false, true
	}
	if o.kind == KindArray && i >= o.length {
		if o.flags&objFrozenLength != 0 {
			return false, true
		}
		o.length = i + 1
	}
	if o.kind == KindArray && o.elemsLen == 0 && o.length <= denseArrayIndices && i+2 == o.length {
		if promoteReverseFill(o, i, val) {
			return true, true
		}
	}
	if growElemsCap(ObjectElemCount(o), ObjectElemRoom(o), i) {
		if o.isPacked() {
			o.unpackNums(0)
		}
		n := ObjectElemCount(o)
		if int64(i) >= int64(ObjectElemRoom(o)) && n >= minSparsifyElems && r.sparsifyElems(o) {
			// Dense elems were mostly holes and moved to sparse storage; fall through.
		} else {
			ValueSeal(val)
			//ekuma:bounded-narrow growElems guards int64(i) < maxDenseElems (<= math.MaxInt32/16 on 32-bit)
			o.reserveElems(int(i) + 1 - n)
			var pacer poll.Pacer
			for uint32(o.elemsLen) < i {
				pacer.Step(&r.Poller)
				o.pushElem(Hole)
			}
			pacer.Flush(&r.Poller)
			o.pushElem(val)
			if bits.Len(uint(n)) != bits.Len(uint(o.elemsLen)) {
				r.densify(o)
			}
			return true, true
		}
	}
	if key == nil {
		key = RealmIndexName(r, i)
	}
	SpaceAdd(r.Space, o, key, val, FlagsData)
	if c := int64(o.shape.count); c&(c-1) == 0 && (int64(ObjectElemCount(o))+c)*denseFactor > int64(i) {
		r.densify(o)
	}
	return true, true
}

// promoteReverseFill promotes an array holding a single sparse data property at i+1 into dense
// elems when i is stored next, keeping reverse fills (such as a[--n] = x) in dense storage.
func promoteReverseFill(o *Object, i uint32, val Value) bool {
	s := o.shape
	if s.private || s.count != 1 || s.parent == nil || s.parent.count != 0 || s.key.kind != KindString {
		return false
	}
	prev, ok := StringIndex(ObjectRawString(s.key))
	if !ok || prev != i+1 {
		return false
	}
	p, ok := s.Lookup(s.key)
	if !ok || p.flags != FlagsData {
		return false
	}
	prevVal := *o.slotAt(int(p.slot))
	ValueSeal(val)
	//ekuma:bounded-narrow guarded by o.length <= denseArrayIndices (1024)
	o.reserveElems(int(o.length))
	//ekuma:bounded-loop guarded at its only call site by o.length <= denseArrayIndices (1024)
	for uint32(o.elemsLen) < i {
		o.pushElem(Hole)
	}
	o.pushElem(val)
	o.pushElem(prevVal)
	slots := o.detachSlots(0, 0)
	o.shape = s.parent
	o.leaveSlots(slots)
	o.flags &^= objSparse
	return true
}

// RealmShiftSparseElements removes the first element of a plain sparse array whose elements are stored
// in a private shape, shifts its remaining sparse index properties down by one, and returns the
// removed value. It reports false and leaves o unchanged when the general shift path is needed.
func RealmShiftSparseElements(r *RealmPart, o *Object) (Value, bool) {
	if o.kind != KindArray || o.flags&(objSparse|objExotic|objIsProto|objNotExtensible|objFrozenLength) != objSparse ||
		o.elemsLen != 0 || !o.shape.private || !ObjectInheritsNoIndex(o) {
		return Undefined, false
	}
	if o.length == 0 {
		return Undefined, true
	}
	old := o.shape
	for slot, k := range old.order {
		PollerPollAtIndex(&r.Space.Poller, int64(slot))
		if k == nil {
			continue
		}
		if k.kind != KindString {
			PollerFinishPollAt(&r.Space.Poller, int64(slot+1))
			return Undefined, false
		}
		if _, ok := StringIndex(ObjectRawString(k)); !ok {
			PollerFinishPollAt(&r.Space.Poller, int64(slot+1))
			return Undefined, false
		}
		if old.table[k].flags != FlagsData {
			PollerFinishPollAt(&r.Space.Poller, int64(slot+1))
			return Undefined, false
		}
	}
	PollerFinishPollAt(&r.Space.Poller, int64(len(old.order)))
	table := poll.MakeMap[*Object, Prop](&r.Space.Poller, int(old.count))
	o.ensureArraySlotMeta()
	s := handOverMode(old, &r.Space.Poller)
	o.shape = s
	s.table = table
	first := Undefined
	for slot, k := range s.order {
		PollerPollAtIndex(&r.Space.Poller, int64(slot))
		if k == nil {
			continue
		}
		idx, _ := StringIndex(ObjectRawString(k))
		if idx == 0 {
			first = *o.slotAt(slot)
			s.order[slot] = nil
			*o.slotAt(slot) = Value{}
			s.count--
			continue
		}
		nk := RealmIndexName(r, idx-1)
		s.order[slot] = nk
		s.table[nk] = Prop{
			slot:  int32(slot),
			flags: FlagsData,
		}
	}
	PollerFinishPollAt(&r.Space.Poller, int64(len(s.order)))
	n := len(s.order)
	for n > 0 && s.order[n-1] == nil {
		PollerPollAtIndex(&r.Space.Poller, int64(len(s.order)-n))
		n--
	}
	PollerFinishPollAt(&r.Space.Poller, int64(len(s.order)-n))
	s.order = s.order[:n]
	o.truncateSlots(&r.Space.Poller, n)
	if n-int(s.count) > int(s.count) {
		o.compact(&o.shape.space.Poller)
	}
	o.shrinkPrivate()
	if s.count == 0 {
		o.flags &^= objSparse
	}
	o.length--
	return first, true
}

// densify moves the array index properties of o from its shape to elems, and clears objSparse,
// when they are all writable, enumerable and configurable data properties and elems would have
// at most denseFactor slots per element.
func (r *RealmPart) densify(o *Object) {
	if o.kind != KindArray && o.class != ClassObject || o.flags&(objExotic|objNotExtensible) != 0 {
		return
	}
	// The new shape adds the named properties to root, which keeps its own properties, if any,
	// in the first base slots.
	s := o.shape
	var root *Shape
	var base int
	if s.private {
		root = SpaceRootShape(r.Space, s.proto, s.realm, s.family)
	} else {
		root = s
		//ekuma:bounded-loop unpolled loop walks shared shape parent chain (<= PrivateShapeThreshold); key loop polls
		for root.parent != nil {
			root = root.parent
		}
		base = int(root.count)
	}
	if densifyWithRoot(r, &r.Space.Poller, o, root, base) {
		o.flags &^= objSparse
		if o.kind != KindArray {
			// The shape may be one that o had before, with other slots. The inline caches of
			// global variables point into the slots of the global object while it keeps its
			// shape, so o gets a new one.
			ObjectMakePrivate(o)
		}
		r.touchProto(o)
	}
}

func densifyWithRoot[P poll.Mode](r *RealmPart, p P, o *Object, root *Shape, base int) bool {
	if o.kind != KindArray && o.class != ClassObject || o.flags&(objExotic|objNotExtensible) != 0 {
		return false
	}
	s := o.shape
	keys := keysMode(s, p)
	var count int64
	oldDenseElems := o.valueElems()
	end := int64(len(oldDenseElems))
	var pacer poll.Pacer
	for j, k := range keys {
		poll.Step(&pacer, p)
		if k.kind != KindString {
			continue
		}
		i, ok := StringIndex(ObjectRawString(k))
		if !ok {
			continue
		}
		if j < base {
			poll.Flush(&pacer, p)
			return false
		}
		if prop, _ := s.Lookup(k); prop.flags != FlagsData {
			poll.Flush(&pacer, p)
			return false
		}
		count++
		end = max(end, int64(i)+1)
	}
	if end > maxDenseValueSliceLen.Load() || (int64(len(oldDenseElems))+count)*denseFactor < end {
		poll.Flush(&pacer, p)
		return false
	}
	present := count
	for _, e := range oldDenseElems {
		poll.Step(&pacer, p)
		if !e.IsHole() {
			present++
		}
	}
	if present*denseFactor < end {
		poll.Flush(&pacer, p)
		return false
	}

	var newElems []Value
	if end > 0 {
		if poll.Enabled[P]() {
			//ekuma:bounded-narrow checked end <= maxDenseElems and count <= len(keys) (an int)
			newElems = poll.MakeSlice[Value](p, int(end))
			Copy(&r.Poller, newElems, oldDenseElems)
		} else {
			//ekuma:bounded-alloc context-free unpolled densify bounded by maxDenseValueSliceLen
			//ekuma:bounded-narrow checked end <= maxDenseElems and count <= len(keys) (an int)
			newElems = make([]Value, int(end))
			//ekuma:bounded-bulk context-free unpolled densify copies existing elements
			copy(newElems, oldDenseElems)
		}
		//ekuma:bounded-narrow checked end <= maxDenseElems and count <= len(keys) (an int)
		for i := len(oldDenseElems); i < int(end); i++ {
			poll.Step(&pacer, p)
			newElems[i] = Hole
		}
	}
	if o.flags&objPackedNumSlots != 0 {
		o.unpackNumSlots()
	}
	oldSlots := o.slotsSlice()
	//ekuma:bounded-narrow checked end <= maxDenseElems and count <= len(keys) (an int)
	room := ObjectSlotCount(o) - int(count)
	stage := Object{
		kind:  KindObject,
		shape: root,
	}
	if room > 0 || base > 0 {
		var slots []Value
		if poll.Enabled[P]() {
			slots = poll.MakeSliceCap[Value](p, base, max(room, base))
			Copy(&r.Poller, slots, oldSlots[:base])
		} else {
			//ekuma:bounded-alloc context-free unpolled densify sizes named slots to live count
			slots = make([]Value, base, max(room, base))
			//ekuma:bounded-bulk context-free unpolled densify copies base slots
			copy(slots, oldSlots[:base])
		}
		stage.setSlots(slots)
	}
	for _, k := range keys[base:] {
		poll.Step(&pacer, p)
		prop, _ := s.Lookup(k)
		if k.kind == KindString {
			if i, ok := StringIndex(ObjectRawString(k)); ok {
				newElems[i] = oldSlots[prop.slot]
				continue
			}
		}
		spaceAddMode(r.Space, p, &stage, k, oldSlots[prop.slot], prop.flags)
	}
	poll.Flush(&pacer, p)
	// All polled work and allocations have succeeded; commit to o atomically.
	o.ensureArraySlotMeta()
	if end > 0 {
		o.setElems(newElems)
		o.leaveElems(oldDenseElems)
	}
	oldSlotsPtr := o.slots
	o.shape = stage.shape
	replaceSlotsMode(o, p, stage.slotsSlice())
	if oldSlotsPtr != nil && o.slots != oldSlotsPtr && (o.flags&objIsProto != 0 || o.pinned&pinnedGlobalSlots != 0) {
		r.Space.crossRealmProtoEpoch++
	}
	return true
}
