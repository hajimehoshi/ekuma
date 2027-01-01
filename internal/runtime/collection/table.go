// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package collection implements the ordered tables of the keyed collections Map and Set.
package collection

import (
	"encoding/binary"
	"hash/maphash"
	"math"
	"math/big"
	"math/bits"
	"math/rand/v2"
	"slices"
	"sort"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/cache"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// smallSize is the number of live entries up to which a table finds keys by a linear scan.
const smallSize = 4

// minDeleted is the number of deleted entries below which a table is never compacted.
const minDeleted = 8

// minShrinkEntries is the capacity up to which a table keeps the storage of its entries however
// few entries remain.
const minShrinkEntries = 64

// blockShift is the base-2 logarithm of blockSize.
const blockShift = 7

// blockSize is the number of entries of a block. A table that has room for at most blockSize
// entries keeps them in a single slice.
const blockSize = 1 << blockShift

// minSlots is the smallest number of slots of an indexed table.
const minSlots = 32

// At most 2^25 eight-byte slots keep the index within 256 MiB even on 32-bit systems and Wasm.
// The limit is a multiple of blockSize so rounding up to whole blocks cannot exceed it.
const (
	maxEntries = 1 << 24
	maxSlots   = 2 * maxEntries
)

// MaxEntries returns the maximum number of live entries in a Map or Set.
func MaxEntries() int {
	return heap.MaxCollectionEntries()
}

const (
	slotEmpty   int32 = 0
	slotDeleted int32 = -1
)

// Only medium strings use the Go map. Hashing a longer key needs interruption checks.
const mapKeyBytes = poll.Interval / 16

// shortKeyBytes is the largest string key hashed inline.
const shortKeyBytes = 16

// canonicalNaN is the key of every NaN.
const canonicalNaN = 0x7ff8000000000001

// canonicalNaNValue is the canonical stored key for every NaN.
var canonicalNaNValue = heap.Number(math.Float64frombits(canonicalNaN))

// The seeds of the hashes of keys, which differ from process to process.
var (
	seed         = maphash.MakeSeed()
	seed0, seed1 = rand.Uint64(), rand.Uint64() | 1
)

// Table is the list of entries of a Map or a Set, the [[MapData]] or [[SetData]] internal slot.
// Keys are compared with SameValueZero, and entries are kept in insertion order.
// The zero value is an empty table.
type Table struct {
	// small holds the entries while the table has room for at most blockSize of them, and
	// blocks from then on, when small is nil. The entries are in insertion order, including the
	// deleted ones that compaction has not removed yet. The storage after the entries is zero.
	//ekuma:retention-policy Map/Set inline entry slice bounded by blockSize; cleared on promotion or Clear
	small []entry
	//ekuma:retention-policy Map/Set entry blocks compacted and shrunk on deletion and cleared on Clear
	blocks []*[blockSize]entry

	// n is the number of entries, including the deleted ones.
	n int

	// live is the number of entries that are not deleted.
	live int

	// head is the number of leading entries that are all deleted.
	head int

	// fastLimit caches capacity() for fast insertion bounds checks.
	fastLimit int

	// indexed says that slots, strs and objs locate every live entry by its key. Only an
	// indexed table keeps its entries in blocks.
	indexed bool

	// A rebuild that can poll while hashing must publish its new index atomically.
	longKeys bool
	budget   heap.ComparisonBudget

	// slots is an open-addressing table of the entries whose keys are numbers, short or long
	// strings or BigInts, probed linearly from the hash of a key. Its length
	// is a power of two of at least twice the capacity of the storage of the entries. Live
	// entries store index+1; 0 is empty and -1 is deleted.
	slots []slot

	// strs maps medium strings to the indices of their entries by their contents, and objs
	// every other key by identity.
	strs map[wtf8.String]int32
	//ekuma:retention-policy Map/Set object-key index deleted on removal, rebuilt on compaction, and cleared on Clear
	objs map[*heap.Object]int32

	// gen is the generation that cursors start in, or nil when no cursor was ever created.
	gen *generation
}

// deletedEntry is what a deleted entry becomes.
var deletedEntry = entry{
	key: heap.Hole,
}

var (
	undefinedKey = new(heap.Object)
	nullKey      = new(heap.Object)
	falseKey     = new(heap.Object)
	trueKey      = new(heap.Object)
)

// objKey returns the identity map key for a value that is neither a number, a string, nor a BigInt.
func objKey(k heap.Value) *heap.Object {
	if o := k.Object(); o != nil {
		return o
	}
	return objKeySlow(k)
}

func objKeySlow(k heap.Value) *heap.Object {
	if s := k.Symbol(); s != nil {
		return s
	}
	if k.IsUndefined() {
		return undefinedKey
	}
	if k.IsNull() {
		return nullKey
	}
	if k.IsBool() {
		if heap.ToBoolean(k) {
			return trueKey
		}
		return falseKey
	}
	if heap.ValidateExec {
		panic("collection: unexpected key kind")
	}
	return nil
}

type entry struct {
	key   heap.Value
	value heap.Value
}

// slot locates the entry at index-1, whose key has the hash hash. An empty slot has index 0
// ([slotEmpty]) and a deleted slot has index -1 ([slotDeleted]).
type slot struct {
	hash  uint32
	index int32
}

func (e *entry) deleted() bool {
	return e.key.IsHole()
}

// entryAt returns the entry at the index i of the storage small or blocks of a table.
func entryAt(small []entry, blocks []*[blockSize]entry, i int) *entry {
	if blocks == nil {
		return &small[i]
	}
	return &blocks[i>>blockShift][i&(blockSize-1)]
}

// at returns the entry at the index i.
func (t *Table) at(i int) *entry {
	return entryAt(t.small, t.blocks, i)
}

// capacity returns the number of entries that the storage has room for.
func (t *Table) capacity() int {
	if t.blocks == nil {
		return len(t.small)
	}
	return len(t.blocks) << blockShift
}

func (t *Table) nextCapacity() int {
	if t.blocks == nil && len(t.small) < blockSize {
		return min(max(4, 4*len(t.small)), blockSize)
	}
	return t.capacity() + blockSize
}

func (t *Table) updateFastLimit() {
	t.fastLimit = t.capacity()
}

func (t *Table) grow(poller poll.Poller, next int) {
	if next <= blockSize {
		poll.BeforeAllocFor[entry](poller, next)
		t.resizeSmall(next)
		return
	}
	if t.blocks == nil {
		poll.BeforeAllocFor[[blockSize]entry](poller, 1)
		t.blocks = append(t.blocks, (*[blockSize]entry)(t.small))
		t.small = nil
	} else {
		if len(t.blocks) == cap(t.blocks) {
			poll.BeforeAllocFor[*[blockSize]entry](poller, max(1, cap(t.blocks)*2))
		}
		poll.BeforeAllocFor[[blockSize]entry](poller, 1)
	}
	t.blocks = append(t.blocks, new([blockSize]entry))
	t.updateFastLimit()
}

// resizeSmall moves the entries of a table without blocks to storage with room for n entries.
func (t *Table) resizeSmall(n int) {
	//ekuma:bounded-alloc bounded by blockSize (128 entries)
	small := make([]entry, n)
	//ekuma:bounded-bulk bounded by blockSize (128)
	copy(small, t.small[:t.n])
	t.small = small
	t.updateFastLimit()
}

// resizeStorage replaces the entry storage without changing the entries. Only the
// blocks themselves can be shared with the old table until a rebuild succeeds.
func (t *Table) resizeStorage(poller poll.Poller, n int) {
	if n <= blockSize {
		if t.blocks != nil {
			t.small = t.blocks[0][:]
			t.blocks = nil
		}
		t.resizeSmall(n)
		return
	}
	blocks := poll.MakeSlice[*[blockSize]entry](poller, (n+blockSize-1)>>blockShift)
	//ekuma:bounded-bulk block pointer slice bounded by maxEntries/blockSize (1<<17 << PollChunk); small bounded by blockSize (128)
	first := copy(blocks, t.blocks)
	if t.small != nil {
		poll.BeforeAllocFor[[blockSize]entry](poller, 1)
		blocks[0] = new([blockSize]entry)
		copy(blocks[0][:], t.small)
		first = 1
	}
	var pacer poll.Pacer
	for i := first; i < len(blocks); i++ {
		pacer.Step(poller)
		poll.BeforeAllocFor[[blockSize]entry](poller, 1)
		blocks[i] = new([blockSize]entry)
	}
	pacer.Flush(poller)
	t.small, t.blocks = nil, blocks
	t.updateFastLimit()
}

// weakGenLink holds a weak reference to a preceding generation together with the GC epoch at which
// the link was created or last probed, so dereferences can be gated on at least two GC cycles to
// avoid shading unreachable generations during concurrent marking.
type weakGenLink struct {
	ptr   weak.Pointer[generation]
	epoch uint32
}

func makeWeakGenLink(g *generation, ep uint32) weakGenLink {
	return weakGenLink{
		ptr:   weak.Make(g),
		epoch: ep,
	}
}

func (l weakGenLink) isZero() bool {
	return l.ptr == (weak.Pointer[generation]{})
}

func (l *weakGenLink) value(ep uint32) (*generation, bool) {
	if l.isZero() {
		return nil, true
	}
	if !heap.GCCyclesElapsedAt(l.epoch, ep) {
		return nil, false
	}
	l.epoch = ep
	return l.ptr.Value(), true
}

// genChain holds table-level generation bookkeeping shared by t.gen and its live retired
// generations while a table has an active generation chain.
type genChain struct {
	// retired records retired generations in chronological order (oldest first) so compaction
	// can sweep and collapse old dead generations even when t.gen.prev is a young weakGenLink.
	retired []weakGenLink

	// collapseHead is the head of an intrusive doubly-linked list of zero-cursor retired
	// generations on the strongPrev chain waiting to be collapsed on the next compaction.
	collapseHead *generation
}

func (ch *genChain) appendRetired(poller poll.Poller, old *generation, ep uint32) {
	ch.retired = poll.AppendSlice(poller, ch.retired, makeWeakGenLink(old, ep-1))
}

// generation is a period of the life of a table between two compactions.
// A cursor that was positioned in a generation that ended translates its position
// through the following generations.
type generation struct {
	// next is the generation that followed this one, or nil for the current one.
	next *generation

	// strongPrev holds the preceding generation strongly when it has unreleased strong cursors
	// or is a zero-cursor buffer node. Otherwise prev holds it weakly.
	strongPrev *generation

	// prev holds the preceding generation weakly when it is referenced only by weak cursors.
	prev weakGenLink

	// prevLive caches the preceding generation's live count so compactions that delete only
	// newer entries do not need to dereference prev.
	prevLive int32

	// removed lists the positions of the deleted entries that the compaction ending this
	// generation removed, in increasing order.
	removed []int32

	// extraRemoved holds subsequent size-tiered sorted runs of removed positions merged into
	// this generation, applied in order after removed. Each run is at most half the length of
	// the preceding run, keeping the number of runs logarithmic and merge work amortized O(log N).
	extraRemoved [][]int32

	// live is the number of entries surviving from this generation into next.
	// For a zero-cursor buffer node, live tracks the remaining surviving entries from its
	// predecessor (prevLive - len(removed)).
	live int32

	// retiredEpoch is the GC epoch at which this generation was retired, or 0 while current.
	retiredEpoch uint32

	// cleared says that the generation ended because the table was cleared or all surviving
	// entries from it were deleted.
	cleared bool

	// detached says that the generation was unlinked or collapsed from the table's chain.
	// Its removed slices and next pointer remain intact in case a copied Cursor value still
	// references it, while the table no longer retains it.
	detached bool

	// inCollapse reports whether this generation is currently linked into chain.collapseHead.
	inCollapse bool

	// collapsePrev and collapseNext link this generation in chain.collapseHead.
	collapsePrev *generation
	collapseNext *generation

	// cursors is the number of unreleased strong cursors pointing directly to this generation.
	cursors int32

	// weakCursors tracks JS iterator cursors pointing to this generation without retaining them.
	weakCursors cache.WeakList[Cursor]

	// chain points to the table's shared generation bookkeeping while this generation is part
	// of an active chain with at least one retired generation.
	chain *genChain
}

func (g *generation) hasPrev() bool {
	return g.strongPrev != nil || !g.prev.isZero()
}

func (g *generation) isWeakOnly() bool {
	return g.cursors <= 0 && g.weakCursors.Active() > 0
}

func (g *generation) isZeroCursor() bool {
	return g.cursors <= 0 && g.weakCursors.Active() == 0
}

func (g *generation) wantsCollapse() bool {
	return g.next != nil && !g.cleared && !g.detached && g.chain != nil && g.isZeroCursor() && (g.strongPrev != nil || !g.hasPrev())
}

func (g *generation) syncCollapse() {
	if g.wantsCollapse() {
		g.enqueueCollapse()
	} else {
		g.dequeueCollapse()
	}
}

func (g *generation) setStrongPrev(prev *generation) {
	g.strongPrev = prev
	g.prev = weakGenLink{}
	g.prevLive = prev.live
	g.syncCollapse()
}

func (g *generation) setWeakPrev(prev *generation, ep uint32) {
	g.strongPrev = nil
	g.prev = makeWeakGenLink(prev, ep)
	g.prevLive = prev.live
	g.syncCollapse()
}

func (g *generation) setPrev(prev *generation, ep uint32) {
	if prev.isWeakOnly() {
		g.setWeakPrev(prev, ep)
		return
	}
	g.setStrongPrev(prev)
}

func (g *generation) clearPrev() {
	g.strongPrev = nil
	g.prev = weakGenLink{}
	g.prevLive = 0
	g.syncCollapse()
}

func (g *generation) detach() {
	g.detached = true
	g.clearPrev()
	g.dequeueCollapse()
	g.chain = nil
}

func (g *generation) prevGen(ep uint32) (*generation, bool) {
	if g.strongPrev != nil {
		return g.strongPrev, true
	}
	return g.prev.value(ep)
}

// prevGenForClear returns the predecessor for one-shot teardown that severs all links.
func (g *generation) prevGenForClear() *generation {
	if g.strongPrev != nil {
		return g.strongPrev
	}
	return g.prev.ptr.Value()
}

func (g *generation) clearWeakCursors() {
	g.weakCursors.Clear()
}

func (g *generation) keepWeakCursor(c *Cursor, idx int) bool {
	if c.gen != g {
		return false
	}
	c.weakIdx = idx
	return true
}

func (g *generation) hasLiveCursors(poller poll.Poller) bool {
	hasWeak := g.weakCursors.HasLive(poller, g.keepWeakCursor)
	return g.cursors > 0 || hasWeak
}

func (g *generation) addWeakCursor(poller poll.Poller, c *Cursor) {
	c.weakIdx = g.weakCursors.AddWith(poller, c, g.keepWeakCursor)
}

func (g *generation) detachWeakCursor(poller poll.Poller, c *Cursor) {
	idx := c.weakIdx
	c.weakIdx = -1
	g.weakCursors.RemoveWith(poller, idx, g.keepWeakCursor)
}

func (g *generation) enqueueCollapse() {
	if g.inCollapse || g.chain == nil {
		return
	}
	ch := g.chain
	g.inCollapse = true
	g.collapsePrev = nil
	g.collapseNext = ch.collapseHead
	if ch.collapseHead != nil {
		ch.collapseHead.collapsePrev = g
	}
	ch.collapseHead = g
}

func (g *generation) dequeueCollapse() {
	if !g.inCollapse {
		return
	}
	if g.collapsePrev != nil {
		g.collapsePrev.collapseNext = g.collapseNext
	} else if g.chain != nil && g.chain.collapseHead == g {
		g.chain.collapseHead = g.collapseNext
	}
	if g.collapseNext != nil {
		g.collapseNext.collapsePrev = g.collapsePrev
	}
	g.collapsePrev = nil
	g.collapseNext = nil
	g.inCollapse = false
}

// maxReleaseDetach is the maximum number of head-less zero-cursor retired generations detached
// eagerly in onRetiredCursorRemoved; any further zero-cursor generations remain queued in
// collapseHead and are drained with polling by collapsePending.
const maxReleaseDetach = 8

func (g *generation) onRetiredCursorRemoved(ep uint32) {
	for range maxReleaseDetach {
		if g == nil || g.cleared || g.detached {
			return
		}
		if g.next == nil {
			if !g.hasPrev() {
				g.chain = nil
			}
			return
		}
		next := g.next
		if g.isZeroCursor() {
			if !g.hasPrev() {
				g.detach()
				next.clearPrev()
				g = next
				continue
			}
			g.syncCollapse()
			if next.strongPrev != g {
				next.setStrongPrev(g)
			}
			return
		}
		g.syncCollapse()
		if g.isWeakOnly() && next.strongPrev == g {
			if ep == 0 {
				ep = heap.CurrentGCEpoch()
			}
			next.setWeakPrev(g, ep)
		}
		return
	}
	if g != nil && g.next == nil && !g.hasPrev() {
		g.chain = nil
	}
}

// Cursor is a position in a table that stays valid across insertions, deletions,
// compactions and clearing, as the iteration over the list of entries in the specification does.
type Cursor struct {
	gen     *generation
	pos     int
	weakIdx int
	weak    bool
}

// Release detaches c from its generation so compactions do not retain generation nodes for a
// finished scan or iterator.
func (c *Cursor) Release() {
	c.release(poll.Noop{})
}

func (c *Cursor) release(poller poll.Poller) {
	g := c.gen
	if g == nil {
		return
	}
	c.gen = nil
	if c.weak {
		g.detachWeakCursor(poller, c)
	} else if g.cursors > 0 {
		g.cursors--
	}
	g.onRetiredCursorRemoved(0)
}

// canonicalNumber returns the stored key and its uint64 comparison bits for the number k:
// -0 is normalized to +0 and every NaN shares one canonical representation.
func canonicalNumber(k heap.Value) (heap.Value, uint64) {
	f := k.Number()
	if f == 0 {
		return heap.Number(0), 0
	}
	if f != f {
		return canonicalNaNValue, canonicalNaN
	}
	return k, math.Float64bits(f)
}

// numberKey returns the map key of the number n: -0 is the same key as +0 and every NaN is one key.
func numberKey(n float64) uint64 {
	if n == 0 {
		return 0
	}
	if n != n {
		return canonicalNaN
	}
	return math.Float64bits(n)
}

// hashBigInt returns the hash of x from its sign and canonical magnitude words without allocating.
func hashBigInt(poller poll.Poller, x *big.Int) uint32 {
	var h maphash.Hash
	h.SetSeed(seed)
	h.WriteByte(byte(x.Sign() + 1))
	var buf [8]byte
	var pacer poll.Pacer
	const wordWeight = bits.UintSize / 8
	for _, w := range x.Bits() {
		pacer.Steps(poller, wordWeight)
		binary.LittleEndian.PutUint64(buf[:], uint64(w))
		h.Write(buf[:])
	}
	pacer.Flush(poller)
	return uint32(h.Sum64())
}

// Size returns the number of entries.
func (t *Table) Size() int {
	return t.live
}

// find returns the index of the live entry with the key k, or -1.
func (t *Table) find(poller poll.Poller, k heap.Value) int {
	if !t.indexed {
		return t.scan(poller, k)
	}
	if k.IsNumber() {
		slots := t.slots
		if len(slots) == 0 {
			return -1
		}
		n := numberKey(k.Number())
		h := hashNumber(n)
		small, blocks := t.small, t.blocks
		mask := uint32(len(slots) - 1)
		//ekuma:bounded-loop open-addressed hash probe with per-process random seed at <= 50% load factor
		for s := h & mask; ; s = (s + 1) & mask {
			sl := slots[s]
			if sl.index == 0 {
				return -1
			}
			if sl.index < 0 || sl.hash != h {
				continue
			}
			idx := int(sl.index - 1)
			if a := entryAt(small, blocks, idx).key; a.IsNumber() && math.Float64bits(a.Number()) == n {
				return idx
			}
		}
	}
	if x, ok := k.BigInt64(); ok {
		slots := t.slots
		if len(slots) == 0 {
			return -1
		}
		h := hashBigInt64(x)
		small, blocks := t.small, t.blocks
		mask := uint32(len(slots) - 1)
		//ekuma:bounded-loop open-addressed hash probe with per-process random seed at <= 50% load factor
		for s := h & mask; ; s = (s + 1) & mask {
			sl := slots[s]
			if sl.index == 0 {
				return -1
			}
			if sl.index < 0 || sl.hash != h {
				continue
			}
			idx := int(sl.index - 1)
			if y, ok := entryAt(small, blocks, idx).key.BigInt64(); ok && y == x {
				return idx
			}
		}
	}
	if data, n, ok := k.PackedShortString(); ok {
		slots := t.slots
		if len(slots) == 0 {
			return -1
		}
		h := hashShortString(data, n)
		small, blocks := t.small, t.blocks
		mask := uint32(len(slots) - 1)
		//ekuma:bounded-loop open-addressed hash probe with per-process random seed at <= 50% load factor
		for s := h & mask; ; s = (s + 1) & mask {
			sl := slots[s]
			if sl.index == 0 {
				return -1
			}
			if sl.index < 0 || sl.hash != h {
				continue
			}
			idx := int(sl.index - 1)
			if b, length, ok := entryAt(small, blocks, idx).key.PackedShortString(); ok && b == data && length == n {
				return idx
			}
		}
	}
	return t.findSlow(poller, k)
}

func (t *Table) findSlow(poller poll.Poller, k heap.Value) int {
	if k.IsString() {
		n := k.StringByteLength()
		if n <= shortKeyBytes || n > mapKeyBytes {
			if len(t.slots) == 0 {
				return -1
			}
			if n > mapKeyBytes {
				t.chargeKey(poller, k)
			}
			i, _ := t.probe(poller, k, hashKey(poller, k))
			return i
		}
		t.budget.Charge(poller, n)
		//ekuma:bounded-stdlib guarded by !hashed(k) so len <= mapKeyBytes
		if i, ok := t.strs[k.String()]; ok {
			return int(i)
		}
		return -1
	}
	if k.IsBigInt() {
		if len(t.slots) == 0 {
			return -1
		}
		t.chargeKey(poller, k)
		i, _ := t.probe(poller, k, hashBigInt(poller, k.BigInt()))
		return i
	}
	if i, ok := t.objs[objKey(k)]; ok {
		return int(i)
	}
	return -1
}

func (t *Table) chargeKey(poller poll.Poller, k heap.Value) {
	var n int
	if k.IsString() {
		n = k.StringByteLength()
	} else if k.IsBigInt() {
		if _, ok := k.BigInt64(); !ok {
			n = k.BigInt().BitLen() / 8
		}
	}
	if n > 64 {
		t.longKeys = true
		t.budget.Charge(poller, n)
	}
}

// hashed reports whether the slots, rather than strs or objs, locate the key k.
func hashed(k heap.Value) bool {
	return k.IsNumber() || k.IsBigInt() || k.IsString() && (k.StringByteLength() <= shortKeyBytes || k.StringByteLength() > mapKeyBytes)
}

// mapIndex records that the key k, which the slots do not locate, is at the index i.
func (t *Table) mapIndex(k heap.Value, i int) {
	if k.IsString() {
		if t.strs == nil {
			t.strs = map[wtf8.String]int32{}
		}
		//ekuma:bounded-stdlib mapIndex is called only for !hashed(k) so len <= mapKeyBytes
		t.strs[k.String()] = int32(i)
		return
	}
	if t.objs == nil {
		t.objs = map[*heap.Object]int32{}
	}
	t.objs[objKey(k)] = int32(i)
}

// mix mixes a and b into a hash.
func mix(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	return hi ^ lo
}

// hashNumber returns the hash of a number key whose [numberKey] is n.
func hashNumber(n uint64) uint32 {
	return uint32(mix(n^seed0, seed1))
}

func hashShortString(data uint64, n int) uint32 {
	return uint32(mix(data^seed0, seed1^uint64(n)))
}

func hashBigInt64(n int64) uint32 {
	return uint32(mix(uint64(n)^seed1, seed0))
}

// hashKey returns the hash of the key k, which the slots locate. Keys that are the same for
// SameValueZero have the same hash.
func hashKey(poller poll.Poller, k heap.Value) uint32 {
	switch {
	case k.IsNumber():
		return hashNumber(numberKey(k.Number()))
	case k.IsString():
		if data, n, ok := k.PackedShortString(); ok {
			return hashShortString(data, n)
		}
		n := k.StringByteLength()
		if n > mapKeyBytes {
			var h maphash.Hash
			h.SetSeed(seed)
			s := k.String()
			for len(s) > poll.Interval {
				h.WriteString(string(s[:poll.Interval]))
				s = s[poll.Interval:]
				if poller != nil {
					poller.Poll()
				}
			}
			h.WriteString(string(s))
			return uint32(h.Sum64())
		}
		// The bytes after the string stay zero, and the length tells the strings apart that
		// differ only in trailing zero bytes.
		var buf [shortKeyBytes]byte
		k.AppendStringBytes(buf[:0])
		a, b := binary.LittleEndian.Uint64(buf[:8]), binary.LittleEndian.Uint64(buf[8:])
		return uint32(mix(a^seed0, b^seed1^uint64(n)))
	default:
		if n, ok := k.BigInt64(); ok {
			return hashBigInt64(n)
		}
		return hashBigInt(poller, k.BigInt())
	}
}

// probeNumber looks for the live entry with the number key whose [numberKey] is n and whose
// hash is h. It returns the index of the entry and its slot, or -1 and the slot where an
// insertion should place it.
func (t *Table) probeNumber(n uint64, h uint32) (int, uint32) {
	slots, small, blocks := t.slots, t.small, t.blocks
	mask := uint32(len(slots) - 1)
	var firstTomb uint32
	hasTomb := false
	// The hash is compared first, so that a probe reads the entries only for a likely match.
	// The number keys are stored as numberKey returns them.
	//ekuma:bounded-loop open-addressed hash probe with per-process random seed at <= 50% load factor
	for s := h & mask; ; s = (s + 1) & mask {
		sl := slots[s]
		if sl.index == 0 {
			if hasTomb {
				return -1, firstTomb
			}
			return -1, s
		}
		if sl.index < 0 {
			if !hasTomb {
				firstTomb = s
				hasTomb = true
			}
			continue
		}
		if sl.hash != h {
			continue
		}
		idx := int(sl.index - 1)
		if a := entryAt(small, blocks, idx).key; a.IsNumber() && math.Float64bits(a.Number()) == n {
			return idx, s
		}
	}
}

// probeShortString is probeNumber for the short string with packed bytes data and length n.
func (t *Table) probeShortString(data uint64, n int, h uint32) (int, uint32) {
	slots, small, blocks := t.slots, t.small, t.blocks
	mask := uint32(len(slots) - 1)
	var firstTomb uint32
	hasTomb := false
	//ekuma:bounded-loop open-addressed hash probe with per-process random seed at <= 50% load factor
	for s := h & mask; ; s = (s + 1) & mask {
		sl := slots[s]
		if sl.index == 0 {
			if hasTomb {
				return -1, firstTomb
			}
			return -1, s
		}
		if sl.index < 0 {
			if !hasTomb {
				firstTomb = s
				hasTomb = true
			}
			continue
		}
		if sl.hash != h {
			continue
		}
		idx := int(sl.index - 1)
		if b, length, ok := entryAt(small, blocks, idx).key.PackedShortString(); ok && b == data && length == n {
			return idx, s
		}
	}
}

// probeBigInt64 is probeNumber for the inline BigInt x.
func (t *Table) probeBigInt64(x int64, h uint32) (int, uint32) {
	slots, small, blocks := t.slots, t.small, t.blocks
	mask := uint32(len(slots) - 1)
	var firstTomb uint32
	hasTomb := false
	//ekuma:bounded-loop open-addressed hash probe with per-process random seed at <= 50% load factor
	for s := h & mask; ; s = (s + 1) & mask {
		sl := slots[s]
		if sl.index == 0 {
			if hasTomb {
				return -1, firstTomb
			}
			return -1, s
		}
		if sl.index < 0 {
			if !hasTomb {
				firstTomb = s
				hasTomb = true
			}
			continue
		}
		if sl.hash != h {
			continue
		}
		idx := int(sl.index - 1)
		if y, ok := entryAt(small, blocks, idx).key.BigInt64(); ok && y == x {
			return idx, s
		}
	}
}

// probe is probeNumber for the other strings and BigInts that the slots locate.
func (t *Table) probe(poller poll.Poller, k heap.Value, h uint32) (int, uint32) {
	slots, small, blocks := t.slots, t.small, t.blocks
	mask := uint32(len(slots) - 1)
	var firstTomb uint32
	hasTomb := false
	for s := h & mask; ; s = (s + 1) & mask {
		sl := slots[s]
		if sl.index == 0 {
			if hasTomb {
				return -1, firstTomb
			}
			return -1, s
		}
		if sl.index < 0 {
			if !hasTomb {
				firstTomb = s
				hasTomb = true
			}
			continue
		}
		if sl.hash != h {
			continue
		}
		idx := int(sl.index - 1)
		key := entryAt(small, blocks, idx).key
		if k.IsString() && k.StringByteLength() <= shortKeyBytes {
			if heap.IsStrictlyEqual(poller, key, k) {
				return idx, s
			}
			continue
		}
		if t.budget.SameValueZero(poller, key, k) {
			return idx, s
		}
	}
}

// scan is find for a table that is not indexed.
func (t *Table) scan(poller poll.Poller, k heap.Value) int {
	entries := t.small[:t.n]
	switch {
	case k.IsNumber():
		n := numberKey(k.Number())
		//ekuma:bounded-loop unindexed small table bounded by blockSize (128)
		for i := range entries {
			e := &entries[i]
			if e.key.IsNumber() && numberKey(e.key.Number()) == n && !e.deleted() {
				return i
			}
		}
	case k.IsString(), k.IsBigInt():
		for i := range entries {
			if t.budget.SameValueZero(poller, entries[i].key, k) {
				return i
			}
		}
	default:
		o := objKey(k)
		//ekuma:bounded-loop unindexed small table bounded by blockSize (128)
		for i := range entries {
			if e := &entries[i]; !e.deleted() && !e.key.IsNumber() && !e.key.IsString() && !e.key.IsBigInt() && objKey(e.key) == o {
				return i
			}
		}
	}
	return -1
}

// slotCount returns the number of slots for n entries, or zero for an invalid capacity.
func slotCount(n int) int {
	if n < 0 || n > maxEntries {
		return 0
	}
	if n <= minSlots/2 {
		return minSlots
	}
	return 2 << bits.Len(uint(n-1))
}

// reindex locates every live entry again, with as many slots as the storage of the entries calls
// for.
func (t *Table) reindex(poller poll.Poller, strRoom, objRoom int) {
	t.strs = nil
	if strRoom > 0 {
		t.strs = poll.MakeMap[wtf8.String, int32](poller, strRoom)
	}
	t.objs = nil
	if objRoom > 0 {
		t.objs = poll.MakeMap[*heap.Object, int32](poller, objRoom)
	}
	oldSlots := t.slots
	t.slots = nil
	var mask uint32
	var pacer poll.Pacer
	for i := range t.n {
		pacer.Step(poller)
		e := t.at(i)
		if e.deleted() {
			continue
		}
		var h uint32
		isHashed := true
		switch {
		case e.key.IsNumber():
			h = hashNumber(math.Float64bits(e.key.Number()))
		default:
			if x, ok := e.key.BigInt64(); ok {
				h = hashBigInt64(x)
			} else if data, n, ok := e.key.PackedShortString(); ok {
				h = hashShortString(data, n)
			} else {
				t.chargeKey(poller, e.key)
				if hashed(e.key) {
					h = hashKey(poller, e.key)
				} else {
					isHashed = false
				}
			}
		}
		if isHashed {
			if t.slots == nil {
				t.slots = emptySlots(poller, oldSlots, slotCount(min(t.capacity(), maxEntries)))
				mask = uint32(len(t.slots) - 1)
			}
			s := h & mask
			//ekuma:bounded-chunk inner open-addressed placement probe at <= 50% load factor; outer loop polls every poll.Interval
			for t.slots[s].index != 0 {
				s = (s + 1) & mask
			}
			t.slots[s] = slot{
				hash:  h,
				index: int32(i + 1),
			}
		} else {
			t.mapIndex(e.key, i)
		}
	}
	pacer.Flush(poller)
	t.indexed = true
}

// growSlots moves the slots of the live entries into as many slots as the storage of the entries
// calls for.
func (t *Table) growSlots(poller poll.Poller, capacity int) {
	old := t.slots
	want := slotCount(min(capacity, maxEntries))
	if len(old) > 0 && len(old) <= 512 && want < 4*len(old) {
		want = 4 * len(old)
	}
	slots := emptySlots(poller, nil, want)
	mask := uint32(len(slots) - 1)
	var pacer poll.Pacer
	for _, sl := range old {
		pacer.Step(poller)
		if sl.index <= 0 {
			continue
		}
		s := sl.hash & mask
		//ekuma:bounded-chunk inner open-addressed placement probe at <= 50% load factor; outer loop polls every poll.Interval
		for slots[s].index != 0 {
			s = (s + 1) & mask
		}
		slots[s] = sl
	}
	pacer.Flush(poller)
	t.slots = slots
}

// emptySlots returns n empty slots, in the storage of slots when it is large enough and not
// much larger.
func emptySlots(poller poll.Poller, slots []slot, n int) []slot {
	if cap(slots) >= n && cap(slots) <= 2*n {
		slots = slots[:n]
		poll.Clear(poller, slots)
		return slots
	}
	return poll.MakeSlice[slot](poller, n)
}

// Get returns the value of the entry with the key k.
func (t *Table) Get(poller poll.Poller, k heap.Value) (heap.Value, bool) {
	i := t.find(poller, k)
	if i < 0 {
		return heap.Undefined, false
	}
	return t.at(i).value, true
}

// Has reports whether the table has an entry with the key k.
func (t *Table) Has(poller poll.Poller, k heap.Value) bool {
	return t.find(poller, k) >= 0
}

func (t *Table) findEmptySlot(h uint32) uint32 {
	mask := uint32(len(t.slots) - 1)
	s := h & mask
	//ekuma:bounded-loop open-addressed hash probe with per-process random seed and >= 25% empty slots
	for t.slots[s].index > 0 {
		s = (s + 1) & mask
	}
	return s
}

// Set sets the value of the entry with the key k, appending a new entry when there is none.
// A key -0 is stored as +0. It returns false if the table would exceed [MaxEntries].
func (t *Table) Set(poller poll.Poller, k, v heap.Value) bool {
	if !t.indexed {
		if i := t.scan(poller, k); i >= 0 {
			e := t.at(i)
			if e.value.IsNumber() && v.IsNumber() {
				heap.ValueUpdateNumber(&e.value, v.Number())
			} else {
				e.value = v
			}
			return true
		}
		return t.appendSmall(poller, k, v)
	}
	if k.IsNumber() {
		return t.setNumber(poller, k, v)
	}
	if x, ok := k.BigInt64(); ok {
		return t.setBigInt64(poller, k, x, v)
	}
	if data, n, ok := k.PackedShortString(); ok {
		return t.setShortString(poller, k, data, n, v)
	}
	return t.setSlow(poller, k, v)
}

func (t *Table) setNumber(poller poll.Poller, k, v heap.Value) bool {
	ck, n := canonicalNumber(k)
	h := hashNumber(n)
	slots := t.slots
	if len(slots) == 0 {
		return t.appendHashed(poller, ck, v, h, 0)
	}
	small, blocks := t.small, t.blocks
	mask := uint32(len(slots) - 1)
	var firstTomb uint32
	hasTomb := false
	//ekuma:bounded-loop open-addressed hash probe with per-process random seed at <= 50% load factor
	for s := h & mask; ; s = (s + 1) & mask {
		sl := slots[s]
		if sl.index == 0 {
			if hasTomb {
				s = firstTomb
			}
			if t.n < t.fastLimit && t.live < MaxEntries() {
				idx := t.n
				*entryAt(small, blocks, idx) = entry{
					key:   ck,
					value: v,
				}
				slots[s] = slot{
					hash:  h,
					index: int32(idx + 1),
				}
				t.n = idx + 1
				t.live++
				return true
			}
			return t.appendHashed(poller, ck, v, h, s)
		}
		if sl.index < 0 {
			if !hasTomb {
				firstTomb = s
				hasTomb = true
			}
			continue
		}
		if sl.hash != h {
			continue
		}
		idx := int(sl.index - 1)
		e := entryAt(small, blocks, idx)
		if e.key.IsNumber() && math.Float64bits(e.key.Number()) == n {
			if e.value.IsNumber() && v.IsNumber() {
				heap.ValueUpdateNumber(&e.value, v.Number())
			} else {
				e.value = v
			}
			return true
		}
	}
}

func (t *Table) setShortString(poller poll.Poller, k heap.Value, data uint64, n int, v heap.Value) bool {
	h := hashShortString(data, n)
	slots := t.slots
	if len(slots) == 0 {
		return t.appendHashed(poller, k, v, h, 0)
	}
	small, blocks := t.small, t.blocks
	mask := uint32(len(slots) - 1)
	var firstTomb uint32
	hasTomb := false
	//ekuma:bounded-loop open-addressed hash probe with per-process random seed at <= 50% load factor
	for s := h & mask; ; s = (s + 1) & mask {
		sl := slots[s]
		if sl.index == 0 {
			if hasTomb {
				s = firstTomb
			}
			if t.n < t.fastLimit && t.live < MaxEntries() {
				idx := t.n
				*entryAt(small, blocks, idx) = entry{
					key:   k,
					value: v,
				}
				slots[s] = slot{
					hash:  h,
					index: int32(idx + 1),
				}
				t.n = idx + 1
				t.live++
				return true
			}
			return t.appendHashed(poller, k, v, h, s)
		}
		if sl.index < 0 {
			if !hasTomb {
				firstTomb = s
				hasTomb = true
			}
			continue
		}
		if sl.hash != h {
			continue
		}
		idx := int(sl.index - 1)
		e := entryAt(small, blocks, idx)
		if b, length, ok := e.key.PackedShortString(); ok && b == data && length == n {
			if e.value.IsNumber() && v.IsNumber() {
				heap.ValueUpdateNumber(&e.value, v.Number())
			} else {
				e.value = v
			}
			return true
		}
	}
}

func (t *Table) setBigInt64(poller poll.Poller, k heap.Value, x int64, v heap.Value) bool {
	h := hashBigInt64(x)
	slots := t.slots
	if len(slots) == 0 {
		return t.appendHashed(poller, k, v, h, 0)
	}
	small, blocks := t.small, t.blocks
	mask := uint32(len(slots) - 1)
	var firstTomb uint32
	hasTomb := false
	//ekuma:bounded-loop open-addressed hash probe with per-process random seed at <= 50% load factor
	for s := h & mask; ; s = (s + 1) & mask {
		sl := slots[s]
		if sl.index == 0 {
			if hasTomb {
				s = firstTomb
			}
			if t.n < t.fastLimit && t.live < MaxEntries() {
				idx := t.n
				*entryAt(small, blocks, idx) = entry{
					key:   k,
					value: v,
				}
				slots[s] = slot{
					hash:  h,
					index: int32(idx + 1),
				}
				t.n = idx + 1
				t.live++
				return true
			}
			return t.appendHashed(poller, k, v, h, s)
		}
		if sl.index < 0 {
			if !hasTomb {
				firstTomb = s
				hasTomb = true
			}
			continue
		}
		if sl.hash != h {
			continue
		}
		idx := int(sl.index - 1)
		e := entryAt(small, blocks, idx)
		if y, ok := e.key.BigInt64(); ok && y == x {
			if e.value.IsNumber() && v.IsNumber() {
				heap.ValueUpdateNumber(&e.value, v.Number())
			} else {
				e.value = v
			}
			return true
		}
	}
}

func (t *Table) setSlow(poller poll.Poller, k, v heap.Value) bool {
	if k.IsString() {
		n := k.StringByteLength()
		if n <= shortKeyBytes || n > mapKeyBytes {
			if n > mapKeyBytes {
				t.chargeKey(poller, k)
			}
			h := hashKey(poller, k)
			var s uint32
			if len(t.slots) > 0 {
				var i int
				i, s = t.probe(poller, k, h)
				if i >= 0 {
					e := t.at(i)
					if e.value.IsNumber() && v.IsNumber() {
						heap.ValueUpdateNumber(&e.value, v.Number())
					} else {
						e.value = v
					}
					return true
				}
			}
			return t.appendHashed(poller, k, v, h, s)
		}
		t.budget.Charge(poller, n)
		if n > 64 {
			t.longKeys = true
		}
		str := k.String()
		//ekuma:bounded-stdlib guarded by !hashed(k) so len <= mapKeyBytes
		if i, ok := t.strs[str]; ok {
			e := t.at(int(i))
			if e.value.IsNumber() && v.IsNumber() {
				heap.ValueUpdateNumber(&e.value, v.Number())
			} else {
				e.value = v
			}
			return true
		}
		return t.appendStringEntry(poller, k, str, v)
	}
	if k.IsBigInt() {
		t.chargeKey(poller, k)
		h := hashBigInt(poller, k.BigInt())
		var s uint32
		if len(t.slots) > 0 {
			var i int
			i, s = t.probe(poller, k, h)
			if i >= 0 {
				e := t.at(i)
				if e.value.IsNumber() && v.IsNumber() {
					heap.ValueUpdateNumber(&e.value, v.Number())
				} else {
					e.value = v
				}
				return true
			}
		}
		return t.appendHashed(poller, k, v, h, s)
	}
	o := objKey(k)
	if i, ok := t.objs[o]; ok {
		e := t.at(int(i))
		if e.value.IsNumber() && v.IsNumber() {
			heap.ValueUpdateNumber(&e.value, v.Number())
		} else {
			e.value = v
		}
		return true
	}
	return t.appendObjEntry(poller, k, o, v)
}

// Add appends an entry whose key and value are k when the table has no entry with the key k.
// A key -0 is stored as +0. It returns false if the table would exceed [MaxEntries].
func (t *Table) Add(poller poll.Poller, k heap.Value) bool {
	if !t.indexed {
		if t.scan(poller, k) >= 0 {
			return true
		}
		if k.IsNumber() && k.Number() == 0 {
			k = heap.Number(0)
		}
		return t.appendSmall(poller, k, k)
	}
	if k.IsNumber() {
		ck, n := canonicalNumber(k)
		h := hashNumber(n)
		var s uint32
		if len(t.slots) > 0 {
			var i int
			i, s = t.probeNumber(n, h)
			if i >= 0 {
				return true
			}
		}
		return t.appendHashed(poller, ck, ck, h, s)
	}
	if x, ok := k.BigInt64(); ok {
		h := hashBigInt64(x)
		var s uint32
		if len(t.slots) > 0 {
			var i int
			i, s = t.probeBigInt64(x, h)
			if i >= 0 {
				return true
			}
		}
		return t.appendHashed(poller, k, k, h, s)
	}
	if data, n, ok := k.PackedShortString(); ok {
		h := hashShortString(data, n)
		var s uint32
		if len(t.slots) > 0 {
			var i int
			i, s = t.probeShortString(data, n, h)
			if i >= 0 {
				return true
			}
		}
		return t.appendHashed(poller, k, k, h, s)
	}
	return t.addSlow(poller, k)
}

func (t *Table) addSlow(poller poll.Poller, k heap.Value) bool {
	if k.IsString() {
		n := k.StringByteLength()
		if n <= shortKeyBytes || n > mapKeyBytes {
			if n > mapKeyBytes {
				t.chargeKey(poller, k)
			}
			h := hashKey(poller, k)
			var s uint32
			if len(t.slots) > 0 {
				var i int
				i, s = t.probe(poller, k, h)
				if i >= 0 {
					return true
				}
			}
			return t.appendHashed(poller, k, k, h, s)
		}
		t.budget.Charge(poller, n)
		if n > 64 {
			t.longKeys = true
		}
		str := k.String()
		//ekuma:bounded-stdlib guarded by !hashed(k) so len <= mapKeyBytes
		if _, ok := t.strs[str]; ok {
			return true
		}
		return t.appendStringEntry(poller, k, str, k)
	}
	if k.IsBigInt() {
		t.chargeKey(poller, k)
		h := hashBigInt(poller, k.BigInt())
		var s uint32
		if len(t.slots) > 0 {
			var i int
			i, s = t.probe(poller, k, h)
			if i >= 0 {
				return true
			}
		}
		return t.appendHashed(poller, k, k, h, s)
	}
	o := objKey(k)
	if _, ok := t.objs[o]; ok {
		return true
	}
	return t.appendObjEntry(poller, k, o, k)
}

// Append appends an entry with the key k, which the table must not have yet.
// A key -0 is stored as +0. It returns false if the table would exceed [MaxEntries].
func (t *Table) Append(poller poll.Poller, k, v heap.Value) bool {
	if !t.indexed {
		return t.appendSmall(poller, k, v)
	}
	return t.appendIndexed(poller, k, v)
}

func (t *Table) appendSmall(poller poll.Poller, k, v heap.Value) bool {
	if k.IsNumber() {
		k, _ = canonicalNumber(k)
	}
	if t.live >= MaxEntries() {
		return false
	}
	t.makeRoom(poller)
	if !t.indexed && t.live == smallSize {
		// Hashing one of the original keys can be interrupted.
		next := *t
		next.reindex(poller, 0, 0)
		*t = next
		return t.appendIndexed(poller, k, v)
	}
	*t.at(t.n) = entry{
		key:   k,
		value: v,
	}
	t.n++
	t.live++
	return true
}

func (t *Table) appendIndexed(poller poll.Poller, k, v heap.Value) bool {
	if k.IsNumber() {
		ck, n := canonicalNumber(k)
		h := hashNumber(n)
		var s uint32
		if len(t.slots) > 0 {
			s = t.findEmptySlot(h)
		}
		return t.appendHashed(poller, ck, v, h, s)
	}
	if x, ok := k.BigInt64(); ok {
		h := hashBigInt64(x)
		var s uint32
		if len(t.slots) > 0 {
			s = t.findEmptySlot(h)
		}
		return t.appendHashed(poller, k, v, h, s)
	}
	if data, n, ok := k.PackedShortString(); ok {
		h := hashShortString(data, n)
		var s uint32
		if len(t.slots) > 0 {
			s = t.findEmptySlot(h)
		}
		return t.appendHashed(poller, k, v, h, s)
	}
	if k.IsString() {
		n := k.StringByteLength()
		if n <= shortKeyBytes || n > mapKeyBytes {
			if n > mapKeyBytes {
				t.chargeKey(poller, k)
			}
			h := hashKey(poller, k)
			var s uint32
			if len(t.slots) > 0 {
				s = t.findEmptySlot(h)
			}
			return t.appendHashed(poller, k, v, h, s)
		}
		t.chargeKey(poller, k)
		return t.appendStringEntry(poller, k, k.String(), v)
	}
	if k.IsBigInt() {
		t.chargeKey(poller, k)
		h := hashBigInt(poller, k.BigInt())
		var s uint32
		if len(t.slots) > 0 {
			s = t.findEmptySlot(h)
		}
		return t.appendHashed(poller, k, v, h, s)
	}
	return t.appendObjEntry(poller, k, objKey(k), v)
}

func (t *Table) appendStringEntry(poller poll.Poller, k heap.Value, str wtf8.String, v heap.Value) bool {
	if t.live >= MaxEntries() {
		return false
	}
	t.makeRoom(poller)
	if n := len(t.strs); n == 0 || n&(n-1) == 0 {
		poll.BeforeAllocFor[struct {
			key   wtf8.String
			value int32
		}](poller, max(8, n))
	}
	idx := t.n
	*t.at(idx) = entry{
		key:   k,
		value: v,
	}
	t.n++
	t.live++
	if t.strs == nil {
		t.strs = map[wtf8.String]int32{}
	}
	//ekuma:bounded-stdlib appendStringEntry is called only for !hashed(k) so len <= mapKeyBytes
	t.strs[str] = int32(idx)
	return true
}

func (t *Table) appendObjEntry(poller poll.Poller, k heap.Value, o *heap.Object, v heap.Value) bool {
	if t.live >= MaxEntries() {
		return false
	}
	t.makeRoom(poller)
	if n := len(t.objs); n == 0 || n&(n-1) == 0 {
		poll.BeforeAllocFor[struct {
			key   *heap.Object
			value int32
		}](poller, max(8, n))
	}
	idx := t.n
	*t.at(idx) = entry{
		key:   k,
		value: v,
	}
	t.n++
	t.live++
	if t.objs == nil {
		t.objs = map[*heap.Object]int32{}
	}
	t.objs[o] = int32(idx)
	return true
}

// appendHashed appends an entry with the canonical key k of the hash h, which the table must not
// have yet and whose probe ended at the slot s.
func (t *Table) appendHashed(poller poll.Poller, k, v heap.Value, h, s uint32) bool {
	if t.live >= MaxEntries() {
		return false
	}
	if t.n == t.capacity() || len(t.slots) == 0 {
		s = t.prepareHashedSlot(poller, h, s)
	}
	*t.at(t.n) = entry{
		key:   k,
		value: v,
	}
	t.slots[s] = slot{
		hash:  h,
		index: int32(t.n + 1),
	}
	t.n++
	t.live++
	return true
}

func (t *Table) prepareHashedSlot(poller poll.Poller, h, s uint32) uint32 {
	rebuilt := false
	if t.n == t.capacity() {
		rebuilt = t.makeRoom(poller)
	}
	if len(t.slots) == 0 {
		t.slots = emptySlots(poller, nil, slotCount(min(t.capacity(), maxEntries)))
		return h & uint32(len(t.slots)-1)
	}
	if rebuilt {
		return t.findEmptySlot(h)
	}
	return s
}

// makeRoom makes room for one more entry, and reports whether the slots were rebuilt.
func (t *Table) makeRoom(poller poll.Poller) bool {
	if t.n < t.capacity() {
		return false
	}
	limit := MaxEntries()
	maxN := limit + max(minDeleted, limit/4)
	if dead := t.n - t.live; t.n >= maxN || dead >= minDeleted && dead >= t.live {
		// The storage of the deleted entries makes the room.
		t.compact(poller)
		return t.indexed
	}
	// Grow the index before adding storage so an interruption leaves both unchanged.
	next := t.nextCapacity()
	rebuilt := t.indexed && len(t.slots) > 0 && next > len(t.slots)/2 && len(t.slots) < maxSlots
	if rebuilt {
		t.growSlots(poller, next)
	}
	t.grow(poller, next)
	return rebuilt
}

// Delete deletes the entry with the key k and reports whether there was one.
func (t *Table) Delete(poller poll.Poller, k heap.Value) bool {
	// Check for a pending interruption before committing a deletion that may compact the table.
	if t.n >= poll.Interval && poller != nil {
		poller.Poll()
	}
	if !t.indexed {
		i := t.scan(poller, k)
		if i < 0 {
			return false
		}
		t.deleteAt(poller, i)
		return true
	}
	if k.IsNumber() {
		return t.deleteNumber(poller, k)
	}
	if x, ok := k.BigInt64(); ok {
		return t.deleteBigInt64(poller, x)
	}
	if data, n, ok := k.PackedShortString(); ok {
		return t.deleteShortString(poller, data, n)
	}
	return t.deleteSlow(poller, k)
}

func (t *Table) deleteNumber(poller poll.Poller, k heap.Value) bool {
	slots := t.slots
	if len(slots) == 0 {
		return false
	}
	n := numberKey(k.Number())
	h := hashNumber(n)
	small, blocks := t.small, t.blocks
	mask := uint32(len(slots) - 1)
	for s := h & mask; ; s = (s + 1) & mask {
		sl := slots[s]
		if sl.index == 0 {
			return false
		}
		if sl.index < 0 || sl.hash != h {
			continue
		}
		idx := int(sl.index - 1)
		e := entryAt(small, blocks, idx)
		if e.key.IsNumber() && math.Float64bits(e.key.Number()) == n {
			t.deleteSlot(s)
			*e = deletedEntry
			t.live--
			if idx == t.head {
				t.head++
				if t.head < t.n && entryAt(small, blocks, t.head).deleted() {
					t.advanceHead(poller)
				}
			}
			if t.live == 0 || (t.n-t.live >= minDeleted && t.n-t.live >= t.live && (t.n-t.head >= 2*t.live || t.oversized())) {
				t.deleteAfter(poller)
			}
			return true
		}
	}
}

func (t *Table) deleteShortString(poller poll.Poller, data uint64, n int) bool {
	slots := t.slots
	if len(slots) == 0 {
		return false
	}
	h := hashShortString(data, n)
	small, blocks := t.small, t.blocks
	mask := uint32(len(slots) - 1)
	for s := h & mask; ; s = (s + 1) & mask {
		sl := slots[s]
		if sl.index == 0 {
			return false
		}
		if sl.index < 0 || sl.hash != h {
			continue
		}
		idx := int(sl.index - 1)
		e := entryAt(small, blocks, idx)
		if b, length, ok := e.key.PackedShortString(); ok && b == data && length == n {
			t.deleteSlot(s)
			*e = deletedEntry
			t.live--
			if idx == t.head {
				t.head++
				if t.head < t.n && entryAt(small, blocks, t.head).deleted() {
					t.advanceHead(poller)
				}
			}
			if t.live == 0 || (t.n-t.live >= minDeleted && t.n-t.live >= t.live && (t.n-t.head >= 2*t.live || t.oversized())) {
				t.deleteAfter(poller)
			}
			return true
		}
	}
}

func (t *Table) deleteBigInt64(poller poll.Poller, x int64) bool {
	slots := t.slots
	if len(slots) == 0 {
		return false
	}
	h := hashBigInt64(x)
	small, blocks := t.small, t.blocks
	mask := uint32(len(slots) - 1)
	for s := h & mask; ; s = (s + 1) & mask {
		sl := slots[s]
		if sl.index == 0 {
			return false
		}
		if sl.index < 0 || sl.hash != h {
			continue
		}
		idx := int(sl.index - 1)
		e := entryAt(small, blocks, idx)
		if y, ok := e.key.BigInt64(); ok && y == x {
			t.deleteSlot(s)
			*e = deletedEntry
			t.live--
			if idx == t.head {
				t.head++
				if t.head < t.n && entryAt(small, blocks, t.head).deleted() {
					t.advanceHead(poller)
				}
			}
			if t.live == 0 || (t.n-t.live >= minDeleted && t.n-t.live >= t.live && (t.n-t.head >= 2*t.live || t.oversized())) {
				t.deleteAfter(poller)
			}
			return true
		}
	}
}

func (t *Table) deleteSlow(poller poll.Poller, k heap.Value) bool {
	if k.IsString() {
		n := k.StringByteLength()
		if n <= shortKeyBytes || n > mapKeyBytes {
			if len(t.slots) == 0 {
				return false
			}
			if n > mapKeyBytes {
				t.chargeKey(poller, k)
			}
			i, s := t.probe(poller, k, hashKey(poller, k))
			if i < 0 {
				return false
			}
			t.deleteSlot(s)
			t.deleteAt(poller, i)
			return true
		}
		t.budget.Charge(poller, n)
		str := k.String()
		//ekuma:bounded-stdlib guarded by !hashed(k) so len <= mapKeyBytes
		i, ok := t.strs[str]
		if !ok {
			return false
		}
		//ekuma:bounded-stdlib guarded by !hashed(k) so len <= mapKeyBytes
		delete(t.strs, str)
		t.deleteAt(poller, int(i))
		return true
	}
	if k.IsBigInt() {
		if len(t.slots) == 0 {
			return false
		}
		t.chargeKey(poller, k)
		i, s := t.probe(poller, k, hashBigInt(poller, k.BigInt()))
		if i < 0 {
			return false
		}
		t.deleteSlot(s)
		t.deleteAt(poller, i)
		return true
	}
	o := objKey(k)
	i, ok := t.objs[o]
	if !ok {
		return false
	}
	delete(t.objs, o)
	t.deleteAt(poller, int(i))
	return true
}

func (t *Table) deleteSlot(s uint32) {
	slots := t.slots
	mask := uint32(len(slots) - 1)
	if slots[(s+1)&mask].index == 0 {
		slots[s] = slot{}
		//ekuma:bounded-loop clears trailing tombstones in one open-addressed probe cluster (seeded hash, <= 50% load)
		for p := (s - 1) & mask; slots[p].index < 0; p = (p - 1) & mask {
			slots[p] = slot{}
		}
	} else {
		slots[s] = slot{index: slotDeleted}
	}
}

func (t *Table) advanceHead(poller poll.Poller) {
	var pacer poll.Pacer
	for t.head < t.n && t.at(t.head).deleted() {
		pacer.Step(poller)
		t.head++
	}
	pacer.Flush(poller)
}

// deleteAt deletes the live entry at the index i, after its index slot or map entry has been
// removed.
func (t *Table) deleteAt(poller poll.Poller, i int) {
	*t.at(i) = deletedEntry
	t.live--
	if i == t.head {
		t.head++
		if t.head < t.n && t.at(t.head).deleted() {
			t.advanceHead(poller)
		}
	}
	if t.live == 0 || (t.n-t.live >= minDeleted && t.n-t.live >= t.live && (t.n-t.head >= 2*t.live || t.oversized())) {
		t.deleteAfter(poller)
	}
}

func (t *Table) deleteAfter(poller poll.Poller) {
	if t.live == 0 {
		if t.oversized() {
			t.Clear(poller)
			return
		}
		if t.gen != nil {
			t.advanceGenerationCleared(poller)
		}
	}
	// Iterations skip the deleted entries before head at once, so a table whose deleted entries
	// are mostly before head is compacted only to give up heap.
	if dead := t.n - t.live; dead >= minDeleted && dead >= t.live && ((dead-t.head > 0 && dead-t.head >= t.live) || t.oversized()) {
		t.compact(poller)
	}
}

// oversized reports whether the storage of the entries is large enough and live entries use
// fewer than a quarter of it, so that compaction gives up most of it.
func (t *Table) oversized() bool {
	return t.capacity() > minShrinkEntries && t.live < t.capacity()/4
}

func (t *Table) clearEntries(poller poll.Poller, from, to int) {
	if from >= to {
		return
	}
	if t.blocks == nil {
		poll.Clear(poller, t.small[from:to])
		return
	}
	var pacer poll.Pacer
	for i := from; i < to; {
		pacer.Step(poller)
		b := i >> blockShift
		off := i & (blockSize - 1)
		end := min(to-i, blockSize-off)
		poll.Clear(poller, t.blocks[b][off:off+end])
		i += end
	}
	pacer.Flush(poller)
}

// compact removes the deleted entries.
func (t *Table) compact(poller poll.Poller) {
	var ep uint32
	var hasLive bool
	var prev *generation
	var prevKnown bool
	if t.gen != nil {
		ep = heap.CurrentGCEpoch()
		t.sweepRetired(poller, ep)
		t.collapsePending(poller, ep)
		hasLive = t.gen.hasLiveCursors(poller)
		if !hasLive {
			if !t.gen.hasPrev() {
				t.gen.clearWeakCursors()
				t.gen.chain = nil
				t.gen = nil
			} else if prev, prevKnown = t.gen.prevGen(ep); prevKnown && (prev == nil || prev.cleared) {
				t.gen.clearPrev()
				t.gen.clearWeakCursors()
				t.gen.chain = nil
				t.gen = nil
			}
		}
	}
	var removed []int32
	var removedLimit int
	if t.gen != nil && t.live > 0 {
		if hasLive {
			removed = poll.MakeSliceCap[int32](poller, 0, t.n-t.live)
			removedLimit = t.n
		} else {
			removedLimit = min(int(t.gen.prevLive), t.n)
		}
	}
	var n int
	var pacer poll.Pacer
	start := 0
	if t.gen == nil {
		start = t.head
	}
	for i := start; i < t.n; i++ {
		pacer.Step(poller)
		e := t.at(i)
		if e.deleted() {
			if i < removedLimit {
				if removed == nil {
					removed = poll.MakeSliceCap[int32](poller, 0, min(t.n-t.live, removedLimit-i))
				}
				removed = append(removed, int32(i))
			}
			continue
		}
		if n != i {
			*t.at(n) = *e
		}
		n++
	}
	pacer.Flush(poller)
	t.clearEntries(poller, n, t.n)
	t.n = n
	t.head = 0
	// The maps keep their room until they are rebuilt.
	if t.oversized() {
		t.shrink(poller)
	}
	t.advanceGeneration(poller, removed, hasLive, prev, prevKnown, ep)
	if t.indexed {
		t.reindex(poller, len(t.strs), len(t.objs))
	}
	if heap.ValidateExec {
		t.validateGenerations()
	}
}

// clearAncestors marks start and every reachable ancestor generation as cleared, releasing their
// removed slices, links, and weak cursor lists.
func clearAncestors(poller poll.Poller, start *generation) {
	var pacer poll.Pacer
	for g := start; g != nil; {
		pacer.Step(poller)
		prev := g.prevGenForClear()
		g.cleared = true
		g.removed = nil
		g.extraRemoved = nil
		g.live = 0
		g.next = nil
		g.clearPrev()
		g.dequeueCollapse()
		g.chain = nil
		g.clearWeakCursors()
		g = prev
	}
	pacer.Flush(poller)
}

func mergeRunPair(poller poll.Poller, a, b []int32) []int32 {
	need := len(a) + len(b)
	var pacer poll.Pacer
	if need <= cap(a) {
		// Merge in place from back to front using spare capacity of a.
		// Callers enforce len(a) < 2*len(b), so total work is O(len(b)).
		dst := a[:need]
		i := len(a) - 1
		for j, r2 := range slices.Backward(b) {
			pacer.Step(poller)
			for i >= 0 && dst[i] > r2+int32(i) {
				pacer.Step(poller)
				dst[i+j+1] = dst[i]
				i--
			}
			dst[i+j+1] = r2 + int32(i+1)
		}
		pacer.Flush(poller)
		return dst
	}
	nextCap := min(max(need, cap(a)*2), max(need, maxEntries))
	merged := poll.MakeSliceCap[int32](poller, 0, nextCap)
	var i int
	for _, r2 := range b {
		pacer.Step(poller)
		for i < len(a) && a[i] <= r2+int32(i) {
			pacer.Step(poller)
			merged = append(merged, a[i])
			i++
		}
		merged = append(merged, r2+int32(i))
	}
	pacer.Flush(poller)
	poll.Copy(poller, merged[len(merged):need], a[i:])
	return merged[:need]
}

func mergeRemoved(poller poll.Poller, dst *generation, removed []int32, owned bool) {
	count := sort.Search(len(removed), func(i int) bool {
		return removed[i] >= dst.live
	})
	if count == 0 {
		return
	}
	dst.live -= int32(count)
	if dst.live == 0 {
		clearAncestors(poller, dst)
		return
	}
	if len(dst.removed) == 0 {
		if owned {
			dst.removed = removed[:count]
		} else {
			cp := poll.MakeSlice[int32](poller, count)
			poll.Copy(poller, cp, removed[:count])
			dst.removed = cp
		}
		return
	}
	// Fast path: when all newly removed indices fall strictly after dst.removed and no extra
	// runs exist, append in O(count) with zero shifting.
	if len(dst.extraRemoved) == 0 && dst.removed[len(dst.removed)-1] < removed[0]+int32(len(dst.removed)) {
		need := len(dst.removed) + count
		if need > cap(dst.removed) {
			nextCap := min(max(need, cap(dst.removed)*2), max(need, maxEntries))
			grown := poll.MakeSliceCap[int32](poller, len(dst.removed), nextCap)
			poll.Copy(poller, grown, dst.removed)
			dst.removed = grown
		}
		offset := int32(len(dst.removed))
		var pacer poll.Pacer
		for _, r2 := range removed[:count] {
			pacer.Step(poller)
			dst.removed = append(dst.removed, r2+offset)
		}
		pacer.Flush(poller)
		return
	}
	run := removed[:count]
	if !owned {
		cp := poll.MakeSlice[int32](poller, count)
		poll.Copy(poller, cp, run)
		run = cp
	}
	dst.extraRemoved = append(dst.extraRemoved, run)
	// Maintain the size-tier invariant len(prev) >= 2*len(last) so at most O(log N) runs exist
	// and each element participates in at most O(log N) merges.
	for len(dst.extraRemoved) > 0 {
		lastIdx := len(dst.extraRemoved) - 1
		last := dst.extraRemoved[lastIdx]
		if lastIdx == 0 {
			if len(dst.removed) >= 2*len(last) {
				break
			}
			dst.removed = mergeRunPair(poller, dst.removed, last)
			dst.extraRemoved[0] = nil
			dst.extraRemoved = nil
			break
		}
		prev := dst.extraRemoved[lastIdx-1]
		if len(prev) >= 2*len(last) {
			break
		}
		dst.extraRemoved[lastIdx-1] = mergeRunPair(poller, prev, last)
		dst.extraRemoved[lastIdx] = nil
		dst.extraRemoved = dst.extraRemoved[:lastIdx]
	}
}

func mergeGenRemoved(poller poll.Poller, dst, src *generation) {
	if len(src.removed) > 0 {
		mergeRemoved(poller, dst, src.removed, false)
		if dst.cleared {
			return
		}
	}
	for _, extra := range src.extraRemoved {
		mergeRemoved(poller, dst, extra, false)
		if dst.cleared {
			return
		}
	}
}

func (t *Table) popRetiredTail(g *generation) {
	if t.gen == nil || t.gen.chain == nil || len(t.gen.chain.retired) == 0 {
		return
	}
	ch := t.gen.chain
	last := len(ch.retired) - 1
	if ch.retired[last].ptr == weak.Make(g) {
		ch.retired[last] = weakGenLink{}
		ch.retired = ch.retired[:last]
		if len(ch.retired) == 0 {
			ch.retired = nil
		}
	}
}

// collapseGeneration merges the zero-cursor retired generation g into its live predecessor and
// unlinks g from the chain. It returns the predecessor if g was collapsed into it, or nil if
// g was dropped or its predecessor is currently epoch-gated.
func (t *Table) collapseGeneration(poller poll.Poller, g *generation, ep uint32) *generation {
	next := g.next
	if next == nil || g.cleared || g.detached {
		g.dequeueCollapse()
		return nil
	}
	prev, ok := g.prevGen(ep)
	if !ok {
		g.dequeueCollapse()
		if next.strongPrev != g {
			next.setStrongPrev(g)
		}
		return nil
	}
	if prev == nil || prev.cleared || prev.detached || prev.next != g {
		g.detach()
		next.clearPrev()
		t.popRetiredTail(g)
		next.onRetiredCursorRemoved(ep)
		if t.gen != nil && !t.gen.hasPrev() {
			t.gen.chain = nil
		}
		return nil
	}
	mergeGenRemoved(poller, prev, g)
	g.detach()
	t.popRetiredTail(g)
	if prev.cleared {
		next.clearPrev()
		next.onRetiredCursorRemoved(ep)
		if t.gen != nil && !t.gen.hasPrev() {
			t.gen.chain = nil
		}
		return nil
	}
	prev.hasLiveCursors(poller)
	prev.next = next
	if prev.isZeroCursor() && !prev.hasPrev() {
		prev.detach()
		next.clearPrev()
		t.popRetiredTail(prev)
		next.onRetiredCursorRemoved(ep)
		if t.gen != nil && !t.gen.hasPrev() {
			t.gen.chain = nil
		}
		return nil
	}
	prev.syncCollapse()
	next.setPrev(prev, ep)
	return prev
}

// sweepRetired sweeps the chronological retired list from oldest to newest, collapsing dead
// retired generations forward from the oldest live one without dereferencing young weak links.
func (t *Table) sweepRetired(poller poll.Poller, ep uint32) {
	if t.gen == nil || t.gen.chain == nil || len(t.gen.chain.retired) == 0 {
		return
	}
	ch := t.gen.chain
	retired := ch.retired
	startIdx := 0
	if !heap.GCCyclesElapsedAt(retired[0].epoch, ep) {
		if len(retired) <= 1 || !heap.GCCyclesElapsedAt(retired[1].epoch, ep) {
			return
		}
		// retired[0] is still epoch-gated (for example, held by a long-lived iterator).
		// Keep retired[0] untouched and sweep the interior starting from retired[1].
		startIdx = 1
	}
	var pacer poll.Pacer
	idx := startIdx
	var first *generation
	for idx < len(retired) {
		pacer.Step(poller)
		if !heap.GCCyclesElapsedAt(retired[idx].epoch, ep) {
			break
		}
		g := retired[idx].ptr.Value()
		idx++
		if g == nil || g.cleared || g.detached || g.next == nil {
			continue
		}
		first = g
		break
	}
	pacer.Flush(poller)

	if first == nil {
		if idx == startIdx {
			return
		}
		rem := len(retired) - idx
		if startIdx == 0 && rem == 0 {
			t.gen.clearPrev()
			t.gen.chain = nil
			return
		}
		if rem > 0 {
			poll.Copy(poller, retired[startIdx:startIdx+rem], retired[idx:])
		}
		poll.Clear(poller, retired[startIdx+rem:])
		ch.retired = poll.ShrinkSlice(poller, retired[:startIdx+rem], minShrinkEntries)
		return
	}

	// Walk forward from first along strong .next links, collapsing any dead or zero-cursor
	// generations without touching weak generation links.
	var head *generation
	var prev *generation
	cur := first
	if startIdx == 0 || !first.hasPrev() {
		// Every generation older than first in retired was probed and found dead, cleared, or
		// detached, so first has no live predecessor.
		startIdx = 0
		first.clearPrev()
	} else {
		// retired[0] was not probed and may still point to first. Keep first as the anchor for
		// collapsing subsequent dead generations without clearing first.prev.
		first.hasLiveCursors(poller)
		first.syncCollapse()
		head = first
		prev = first
		cur = first.next
	}
	var pacer2 poll.Pacer
	for cur != nil && cur != t.gen {
		pacer2.Step(poller)
		next := cur.next
		if cur.cleared || cur.detached {
			cur.dequeueCollapse()
			cur.chain = nil
			cur = next
			continue
		}
		if !cur.hasLiveCursors(poller) {
			if prev == nil {
				cur.detach()
				if next != nil {
					next.clearPrev()
				}
				cur = next
				continue
			}
			mergeGenRemoved(poller, prev, cur)
			cur.detach()
			if prev.cleared {
				if next != nil {
					next.clearPrev()
				}
				startIdx = 0
				head = nil
				prev = nil
				cur = next
				continue
			}
			prev.next = next
			if next != nil {
				next.setPrev(prev, ep)
			}
			cur = next
			continue
		}
		if prev != nil {
			cur.setPrev(prev, ep)
		} else {
			head = cur
			cur.clearPrev()
		}
		cur.syncCollapse()
		prev = cur
		cur = next
	}
	pacer2.Flush(poller)

	if prev == nil {
		t.gen.clearPrev()
		t.gen.chain = nil
		return
	}
	t.gen.setPrev(prev, ep)

	// Rebuild ch.retired from the surviving chain head..prev.
	// Refresh first's epoch to ep since first was just dereferenced through its weak link.
	n := startIdx
	var pacer3 poll.Pacer
	for g := head; g != nil && g != t.gen; g = g.next {
		pacer3.Step(poller)
		linkEpoch := g.retiredEpoch - 1
		if g == first {
			linkEpoch = ep
		}
		link := makeWeakGenLink(g, linkEpoch)
		if n < len(retired) {
			retired[n] = link
		} else {
			retired = poll.AppendSlice(poller, retired, link)
		}
		n++
	}
	pacer3.Flush(poller)
	if n < len(retired) {
		poll.Clear(poller, retired[n:])
	}
	ch.retired = poll.ShrinkSlice(poller, retired[:n], minShrinkEntries)
}

// collapsePending collapses retired generations on the strongPrev chain whose cursors were
// released since the previous compaction, in O(1) amortized time per released generation.
func (t *Table) collapsePending(poller poll.Poller, ep uint32) {
	if t.gen == nil || t.gen.chain == nil {
		return
	}
	var pacer poll.Pacer
	for t.gen != nil && t.gen.chain != nil && t.gen.chain.collapseHead != nil {
		pacer.Step(poller)
		g := t.gen.chain.collapseHead
		t.collapseGeneration(poller, g, ep)
	}
	pacer.Flush(poller)
}

func (t *Table) advanceGeneration(poller poll.Poller, removed []int32, hasLive bool, prev *generation, prevKnown bool, ep uint32) {
	if t.gen == nil {
		return
	}
	if t.live == 0 {
		t.advanceGenerationCleared(poller)
		return
	}
	if !hasLive {
		if !t.gen.hasPrev() {
			t.gen.clearWeakCursors()
			t.gen.chain = nil
			t.gen = nil
			return
		}
		if len(removed) == 0 {
			return
		}
		if !prevKnown {
			remLive := t.gen.prevLive - int32(len(removed))
			if remLive <= 0 {
				// All surviving entries from the predecessor were deleted; clear t.gen and
				// every reachable ancestor in a one-shot teardown.
				clearAncestors(poller, t.gen)
				t.gen = nil
				return
			}
			// Predecessor is epoch-gated; retire this empty generation as a buffer node whose
			// live count tracks the predecessor's remaining surviving entries.
			old := t.gen
			ch := old.chain
			if ch == nil {
				ch = &genChain{}
				old.chain = ch
			}
			next := &generation{
				chain: ch,
			}
			old.removed = removed
			old.live = remLive
			old.retiredEpoch = ep
			old.next = next
			old.syncCollapse()
			next.setStrongPrev(old)
			ch.appendRetired(poller, old, ep)
			t.gen = next
			return
		}
		if prev == nil || prev.cleared {
			t.gen.clearPrev()
			t.gen.clearWeakCursors()
			t.gen.chain = nil
			t.gen = nil
			return
		}
		mergeRemoved(poller, prev, removed, true)
		if prev.cleared {
			t.gen.clearPrev()
			t.gen.clearWeakCursors()
			t.gen.chain = nil
			t.gen = nil
			return
		}
		t.gen.prevLive = prev.live
		return
	}
	old := t.gen
	ch := old.chain
	if ch == nil {
		ch = &genChain{}
		old.chain = ch
	}
	next := &generation{
		chain: ch,
	}
	old.removed = removed
	old.live = int32(t.live)
	old.retiredEpoch = ep
	old.next = next
	old.syncCollapse()
	next.setPrev(old, ep)
	ch.appendRetired(poller, old, ep)
	t.gen = next
}

func (t *Table) advanceGenerationCleared(poller poll.Poller) {
	if t.gen == nil {
		return
	}
	clearAncestors(poller, t.gen)
	t.gen = nil
}

// shrink moves the entries to storage with room for twice as many.
func (t *Table) shrink(poller poll.Poller) {
	if want := 2 * t.n; want <= blockSize {
		t.resizeStorage(poller, want)
		return
	}
	t.trimBlocks(2 * t.n)
}

// trimBlocks gives up the blocks beyond those that n entries need.
func (t *Table) trimBlocks(n int) {
	k := (n + blockSize - 1) >> blockShift
	if k <= cap(t.blocks)/4 {
		// Most of the room for pointers to blocks would stay unused.
		//ekuma:bounded-stdlib shrink-clones block pointer table when <= cap/4
		t.blocks = slices.Clone(t.blocks[:k])
		t.updateFastLimit()
		return
	}
	//ekuma:bounded-bulk block pointer slice bounded by maxEntries/blockSize (1<<17 << PollChunk)
	clear(t.blocks[k:])
	t.blocks = t.blocks[:k]
	t.updateFastLimit()
}

// Clear deletes every entry.
func (t *Table) Clear(poller poll.Poller) {
	t.small, t.blocks = nil, nil
	t.n = 0
	t.live = 0
	t.head = 0
	t.fastLimit = 0
	t.indexed = false
	t.longKeys = false
	t.slots, t.strs, t.objs = nil, nil, nil
	t.advanceGenerationCleared(poller)
}

// Keys returns the live keys in insertion order. poller, which may be nil, is called now and then
// over many entries.
func (t *Table) Keys(poller poll.Poller) []heap.Value {
	if t.live == 0 {
		return nil
	}
	keys := poll.MakeSliceCap[heap.Value](poller, 0, t.live)
	var pacer poll.Pacer
	for i := t.head; i < t.n; i++ {
		pacer.Step(poller)
		if e := t.at(i); !e.deleted() {
			keys = append(keys, e.key)
		}
	}
	pacer.Flush(poller)
	return keys
}

// Clone returns a new table with the same entries. poller is as for [Table.copyFrom].
func (t *Table) Clone(poller poll.Poller) *Table {
	c := &Table{}
	c.copyFrom(poller, t)
	return c
}

// copyFrom copies the entries of src into the empty table t in order.
// If poller panics, t is unchanged.
func (t *Table) copyFrom(poller poll.Poller, src *Table) {
	var dst Table
	dst.copyLive(poller, src)
	// An empty table can still have deleted entries and cursors positioned after them.
	if t.n != 0 {
		t.Clear(poller)
	}
	dst.gen = t.gen
	*t = dst
}

func (t *Table) copyLive(poller poll.Poller, src *Table) {
	t.resizeStorage(poller, src.live)
	var pacer poll.Pacer
	for i := range src.n {
		pacer.Step(poller)
		if e := src.at(i); !e.deleted() {
			*t.at(t.n) = *e
			t.n++
		}
	}
	pacer.Flush(poller)
	t.live = t.n
	if src.indexed {
		t.reindex(poller, len(src.strs), len(src.objs))
	}
}

// Reserve makes room for n entries in all, returning false if n exceeds [MaxEntries].
func (t *Table) Reserve(poller poll.Poller, n int) bool {
	if n < 0 || n > MaxEntries() {
		return false
	}
	if n <= t.capacity() {
		return true
	}
	t.resize(poller, n)
	return true
}

// Trim gives up the room for entries that is mostly unused.
func (t *Table) Trim(poller poll.Poller) {
	if t.capacity() >= 2*t.n+minDeleted {
		t.resize(poller, t.n)
	}
}

// resize publishes new storage and its index together so a poll can interrupt either step.
func (t *Table) resize(poller poll.Poller, n int) {
	next := *t
	next.resizeStorage(poller, n)
	if t.indexed || next.blocks != nil {
		share := func(kind int) int {
			//ekuma:bounded-narrow proportional share n * kind / live where kind <= live and n is an int
			return int(int64(n) * int64(kind) / int64(max(t.live, 1)))
		}
		next.slots = nil
		next.reindex(poller, share(len(t.strs)), share(len(t.objs)))
	}
	*t = next
}

// Start returns a cursor at the first entry.
func (t *Table) Start() Cursor {
	if t.gen == nil {
		t.gen = &generation{}
	}
	t.gen.cursors++
	return Cursor{gen: t.gen}
}

// StartWeak initializes c as a weakly tracked cursor at the first entry.
func (t *Table) StartWeak(poller poll.Poller, c *Cursor) {
	if t.gen == nil {
		t.gen = &generation{}
	}
	*c = Cursor{
		gen:     t.gen,
		weakIdx: -1,
		weak:    true,
	}
	t.gen.addWeakCursor(poller, c)
}

// NextDirect returns the next entry at c in O(1) when c is at the current generation and the table
// has no deleted entries. It reports fast=false when callers must fall back to [Table.Next].
func (t *Table) NextDirect(c *Cursor) (key, value heap.Value, ok, fast bool) {
	if c.gen != t.gen || c.gen == nil || t.n != t.live {
		return heap.Undefined, heap.Undefined, false, false
	}
	i := c.pos
	if i >= t.n {
		if c.weak {
			if c.gen.weakCursors.ShouldShrinkOnRemove() {
				return heap.Undefined, heap.Undefined, false, false
			}
			c.Release()
			if t.gen != nil && !t.gen.hasPrev() && t.gen.isZeroCursor() {
				t.gen.chain = nil
				t.gen = nil
			}
		}
		return heap.Undefined, heap.Undefined, false, true
	}
	e := t.at(i)
	c.pos = i + 1
	return e.key, e.value, true, true
}

// Next returns the entry at the cursor c, which must have been created by [Table.Start] of t,
// and moves c past it, calling poller periodically when traversing long generation chains or runs of
// deleted entries. It reports false when there is no entry left.
func (t *Table) Next(poller poll.Poller, c *Cursor) (key, value heap.Value, ok bool) {
	if c.gen != nil && c.gen == t.gen && t.n == t.live {
		i := c.pos
		if i >= t.n {
			if c.weak {
				c.release(poller)
				if t.gen != nil && !t.gen.hasPrev() && t.gen.isZeroCursor() {
					t.gen.chain = nil
					t.gen = nil
				}
			}
			return heap.Undefined, heap.Undefined, false
		}
		if poller != nil && i&(poll.Interval-1) == poll.Interval-1 {
			poller.Poll()
		}
		e := t.at(i)
		c.pos = i + 1
		return e.key, e.value, true
	}
	return t.nextAfterDeletion(poller, c)
}

func (t *Table) releaseRetiredGen(poller poll.Poller, oldGen *generation) {
	if oldGen == nil || oldGen.next == nil || oldGen.cleared || oldGen.detached {
		return
	}
	var ep uint32
	if oldGen.isZeroCursor() || (oldGen.isWeakOnly() && oldGen.next.strongPrev == oldGen) {
		ep = heap.CurrentGCEpoch()
	}
	oldGen.onRetiredCursorRemoved(ep)
	if !oldGen.cleared && !oldGen.detached && oldGen.isZeroCursor() {
		t.collapseGeneration(poller, oldGen, ep)
	}
}

func (t *Table) nextAfterDeletion(poller poll.Poller, c *Cursor) (key, value heap.Value, ok bool) {
	g := c.gen
	if g == nil {
		return heap.Undefined, heap.Undefined, false
	}
	pos := c.pos
	var pacer poll.Pacer
	for g != t.gen {
		pacer.Step(poller)
		if g.cleared {
			g = t.gen
			pos = 0
			break
		}
		pos -= sort.Search(len(g.removed), func(i int) bool {
			return int(g.removed[i]) >= pos
		})
		for _, extra := range g.extraRemoved {
			pacer.Step(poller)
			pos -= sort.Search(len(extra), func(i int) bool {
				return int(extra[i]) >= pos
			})
		}
		g = g.next
	}
	// The entries before head are deleted.
	pos = max(pos, t.head)
	for pos < t.n {
		pacer.Step(poller)
		e := t.at(pos)
		pos++
		if !e.deleted() {
			if g == nil {
				poll.BeforeAllocFor[generation](poller, 1)
				t.gen = &generation{}
				g = t.gen
			}
			if g != c.gen {
				oldGen := c.gen
				if c.weak {
					oldGen.detachWeakCursor(poller, c)
					c.gen = g
					g.addWeakCursor(poller, c)
				} else {
					if oldGen.cursors > 0 {
						oldGen.cursors--
					}
					g.cursors++
					c.gen = g
				}
				t.releaseRetiredGen(poller, oldGen)
				if heap.ValidateExec {
					t.validateGenerations()
				}
			}
			c.pos = pos
			pacer.Flush(poller)
			return e.key, e.value, true
		}
	}
	if c.weak {
		oldGen := c.gen
		c.gen = nil
		oldGen.detachWeakCursor(poller, c)
		t.releaseRetiredGen(poller, oldGen)
		if t.gen != nil && !t.gen.hasPrev() && t.gen.isZeroCursor() {
			t.gen.clearWeakCursors()
			t.gen.chain = nil
			t.gen = nil
		}
		if heap.ValidateExec {
			t.validateGenerations()
		}
	} else {
		if g == nil {
			poll.BeforeAllocFor[generation](poller, 1)
			t.gen = &generation{}
			g = t.gen
		}
		if g != c.gen {
			oldGen := c.gen
			if oldGen.cursors > 0 {
				oldGen.cursors--
			}
			g.cursors++
			c.gen = g
			t.releaseRetiredGen(poller, oldGen)
			if heap.ValidateExec {
				t.validateGenerations()
			}
		}
	}
	c.pos = pos
	pacer.Flush(poller)
	return heap.Undefined, heap.Undefined, false
}
