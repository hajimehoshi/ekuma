// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"maps"
	"math/bits"
	"runtime"
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// WeakTable is the [[WeakMapData]] of a WeakMap or the [[WeakSetData]] of a WeakSet.
// Every key must be a value for which CanBeHeldWeakly holds.
type WeakTable struct {
	self weak.Pointer[WeakTable]
	keys *weakTableKeys

	prims *weakPrims
}

// weakTableKeys tracks the key stores that hold heap values for a table.
// It can outlive the table so its cleanup can release those values.
type weakTableKeys struct {
	mu sync.Mutex

	table      weak.Pointer[WeakTable]
	entries    map[weak.Pointer[weakEntries]]struct{}
	sweepAt    int
	sweepEpoch uint32

	// room is the largest number of entries that a check has seen since entries was made, or the
	// size that a shrink made entries with if that is larger.
	room  int
	usage weakUsage
}

const minWeakSweep = 8

// minShrinkWeakMap is the room up to which a map of weak entries is kept however few entries
// remain.
const minShrinkWeakMap = 64

// weakMapOversized reports whether a map with room for room entries is large enough and its n
// entries use fewer than a quarter of it.
func weakMapOversized(n, room int) bool {
	return room > minShrinkWeakMap && n < room/4
}

func asPoller(p *Poller) poll.Poller {
	if p == nil {
		return nil
	}
	return p
}

// shrunk returns a copy of m with room for n entries.
func shrunk[M ~map[K]V, K comparable, V any](p *Poller, m M, n int) M {
	pp := asPoller(p)
	c := M(poll.MakeMap[K, V](pp, n))
	if len(m) <= poll.Interval || p == nil {
		p.ChargeWork(len(m))
		//ekuma:bounded-chunk maps.Copy only for len(m) <= poll.Interval or cleanup without a VM poller
		maps.Copy(c, m)
		return c
	}
	var pacer poll.Pacer
	for k, v := range m {
		pacer.Step(pp)
		c[k] = v
	}
	pacer.Flush(pp)
	return c
}

// metrics.Read makes a local sample escape. Share one sample under the
// lock so a collection check does not itself allocate, and fall back to the
// last cached epoch under contention so concurrent VMs do not serialize.
var (
	gcSampleMu    sync.Mutex
	cachedGCEpoch atomic.Uint32
	gcSample      = [1]metrics.Sample{
		{
			Name: "/gc/cycles/total:gc-cycles",
		},
	}
)

// currentGCEpoch returns the number of completed GC cycles plus one.
func currentGCEpoch() uint32 {
	if gcSampleMu.TryLock() {
		defer gcSampleMu.Unlock()
		metrics.Read(gcSample[:])
		ep := uint32(gcSample[0].Value.Uint64()) + 1
		cachedGCEpoch.Store(ep)
		return ep
	}
	if ep := cachedGCEpoch.Load(); ep != 0 {
		return ep
	}
	return currentGCEpochLocked()
}

func currentGCEpochLocked() uint32 {
	gcSampleMu.Lock()
	defer gcSampleMu.Unlock()
	metrics.Read(gcSample[:])
	ep := uint32(gcSample[0].Value.Uint64()) + 1
	cachedGCEpoch.Store(ep)
	return ep
}

// gcCyclesElapsedAt reports whether at least two completed GC cycles have elapsed between
// lastEpoch and curEpoch.
func gcCyclesElapsedAt(lastEpoch, curEpoch uint32) bool {
	return int32(curEpoch-lastEpoch) >= 2
}

// gcCyclesElapsed reports whether at least two completed GC cycles have elapsed since lastEpoch,
// returning the current GC epoch.
func gcCyclesElapsed(lastEpoch uint32) (uint32, bool) {
	ep := currentGCEpoch()
	return ep, gcCyclesElapsedAt(lastEpoch, ep)
}

// weakUsage tracks the insertions into the storage of a weak table, so that the storage gives up
// only room that it has not needed for a whole cycle of garbage collection.
type weakUsage struct {
	inserts int    // The insertions since the last check that counted them.
	checked uint32 // The GC epoch of that check.
}

// weakCheckInterval is the number of insertions between checks of a weak table's storage. It is
// a power of two.
const weakCheckInterval = 256

// inserted counts an insertion and reports whether the storage should be checked.
func (u *weakUsage) inserted() bool {
	u.inserts++
	return u.inserts&(weakCheckInterval-1) == 0
}

// peekRecentInserts reports whether a whole cycle of garbage collection has passed since the last
// committed check, returning the insertions since that check and the current GC epoch without
// mutating u.
func (u *weakUsage) peekRecentInserts() (recent int, epoch uint32, ok bool) {
	epoch, ok = gcCyclesElapsed(u.checked)
	if !ok {
		return 0, 0, false
	}
	return u.inserts, epoch, true
}

// commitRecentInserts records that a check completed at epoch and resets the insertion count.
func (u *weakUsage) commitRecentInserts(epoch uint32) {
	u.inserts, u.checked = 0, epoch
}

func objectPoller(o *Object) *Poller {
	if o != nil && o.shape != nil && o.shape.space != nil {
		return &o.shape.space.Poller
	}
	return nil
}

func (t *WeakTable) addKeyEntry(w weak.Pointer[weakEntries]) (needSweep, needCheck bool) {
	if t.keys == nil {
		t.keys = &weakTableKeys{
			table:      t.self,
			entries:    make(map[weak.Pointer[weakEntries]]struct{}),
			sweepAt:    minWeakSweep,
			sweepEpoch: currentGCEpoch(),
		}
		runtime.AddCleanup(t, (*weakTableKeys).clear, t.keys)
	}
	return t.keys.addEntry(w)
}

func (keys *weakTableKeys) addEntry(w weak.Pointer[weakEntries]) (needSweep, needCheck bool) {
	keys.mu.Lock()
	defer keys.mu.Unlock()
	needSweep = len(keys.entries) >= keys.sweepAt
	keys.entries[w] = struct{}{}
	if len(keys.entries) > keys.room {
		keys.room = len(keys.entries)
	}
	needCheck = keys.usage.inserted()
	return needSweep, needCheck
}

func (keys *weakTableKeys) maintain(p *Poller, needSweep, needCheck bool) {
	keys.mu.Lock()
	defer keys.mu.Unlock()
	if needSweep && len(keys.entries) >= keys.sweepAt {
		if ep, ok := gcCyclesElapsed(keys.sweepEpoch); ok {
			keys.sweep(p, ep)
		} else {
			keys.sweepAt = max(minWeakSweep, 2*len(keys.entries))
		}
	}
	if needCheck {
		keys.check(p)
	}
}

func (t *WeakTable) removeKeyEntry(w weak.Pointer[weakEntries]) bool {
	if t.keys == nil {
		return false
	}
	return t.keys.removeEntry(w)
}

func (keys *weakTableKeys) removeEntry(w weak.Pointer[weakEntries]) bool {
	keys.mu.Lock()
	defer keys.mu.Unlock()
	delete(keys.entries, w)
	return keys.room > minShrinkWeakMap && weakMapOversized(len(keys.entries), keys.room)
}

func (keys *weakTableKeys) shrink(p *Poller) {
	keys.mu.Lock()
	defer keys.mu.Unlock()
	if keys.room > minShrinkWeakMap && weakMapOversized(len(keys.entries), keys.room) {
		keys.entries = shrunk(p, keys.entries, len(keys.entries))
		keys.room = len(keys.entries)
	}
}

// sweep drops the stores of collected keys. keys.mu must be held.
func (keys *weakTableKeys) sweep(p *Poller, ep uint32) {
	pp := asPoller(p)
	var pacer poll.Pacer
	for key := range keys.entries {
		pacer.Step(pp)
		if key.Value() == nil {
			delete(keys.entries, key)
		}
	}
	keys.sweepEpoch = ep
	keys.sweepAt = max(minWeakSweep, 2*len(keys.entries))
	pacer.Flush(pp)
}

// check moves the entries to a smaller map when neither they nor the recent insertions need
// most of the room. keys.mu must be held.
func (keys *weakTableKeys) check(p *Poller) {
	room := max(keys.room, len(keys.entries))
	if room <= minShrinkWeakMap {
		keys.room = room
		return
	}
	recent, epoch, ok := keys.usage.peekRecentInserts()
	if !ok || !weakMapOversized(recent, room) {
		if ok {
			keys.usage.commitRecentInserts(epoch)
		}
		keys.room = room
		return
	}
	if !weakMapOversized(len(keys.entries)+recent, room) && !weakMapOversized(keys.sampledLive()+recent, room) {
		keys.usage.commitRecentInserts(epoch)
		keys.room = room
		return
	}
	if gcCyclesElapsedAt(keys.sweepEpoch, epoch) {
		keys.sweep(p, epoch)
	}
	if need := len(keys.entries) + recent; weakMapOversized(need, room) {
		keys.entries = shrunk(p, keys.entries, need)
		keys.room = need
		keys.usage.commitRecentInserts(epoch)
		return
	}
	keys.usage.commitRecentInserts(epoch)
	keys.room = room
}

// sampledLive estimates the number of stores whose keys are alive from a few of them.
func (keys *weakTableKeys) sampledLive() int {
	const samples = 8
	var seen, alive int
	//ekuma:bounded-loop bounded by const samples = 8
	for key := range keys.entries {
		if key.Value() != nil {
			alive++
		}
		if seen++; seen == samples {
			break
		}
	}
	if seen == 0 {
		return 0
	}
	return alive * len(keys.entries) / seen
}

func (keys *weakTableKeys) clear() {
	keys.mu.Lock()
	defer keys.mu.Unlock()
	//ekuma:bounded-loop Go runtime.AddCleanup GC callback running outside JS execution
	for key := range keys.entries {
		if w := key.Value(); w != nil {
			if _, _, shrinkRest := w.deleteEntry(keys.table); shrinkRest {
				w.shrinkRest(nil)
			}
			runtime.KeepAlive(w)
		}
	}
	keys.entries = nil
}

// weakEntries belongs to one key. Heap values stay on the key so that a value
// that references its key cannot keep the key alive through the table.
type weakEntries struct {
	firstTable weak.Pointer[WeakTable]
	first      Value
	extra      *weakExtra
}

type weakExtra struct {
	// self is set by the agent before publishing the store to any table
	// cleanup. From then on mu guards firstTable, first and rest.
	self weak.Pointer[weakEntries]
	mu   sync.Mutex
	//ekuma:retention-policy per-key weak-table overflow map keyed by weak.Pointer; shrunk in shrinkRest on deletion
	rest map[weak.Pointer[WeakTable]]Value

	// restRoom is the largest number of entries in rest since it was made, once that is more
	// than minShrinkWeakMap.
	restRoom int

	// Only the agent uses the key's identity for the tables' primitive entries.
	key     weak.Pointer[Object]
	keyHash uint32
}

func (w *weakEntries) ensureExtra() *weakExtra {
	if w.extra == nil {
		w.extra = &weakExtra{}
	}
	return w.extra
}

func (ex *weakExtra) setRest(table weak.Pointer[WeakTable], v Value) {
	if ex.rest == nil {
		ex.rest = make(map[weak.Pointer[WeakTable]]Value)
	}
	ex.rest[table] = v
	if n := len(ex.rest); n > minShrinkWeakMap {
		ex.restRoom = max(ex.restRoom, n)
	}
}

func (ex *weakExtra) deleteRestEntry(table weak.Pointer[WeakTable]) bool {
	delete(ex.rest, table)
	return weakMapOversized(len(ex.rest), ex.restRoom)
}

func (w *weakEntries) shrinkRest(p *Poller) {
	ex := w.extra
	if ex == nil {
		return
	}
	if ex.self != (weak.Pointer[weakEntries]{}) {
		ex.mu.Lock()
		defer ex.mu.Unlock()
	}
	if weakMapOversized(len(ex.rest), ex.restRoom) {
		ex.rest = shrunk(p, ex.rest, len(ex.rest))
		ex.restRoom = len(ex.rest)
	}
}

// weakPrims holds the table's secondary primitive entries. Only the agent changes it.
type weakPrims struct {
	// slots holds one-based indices into the entries. A zero slot is empty.
	// Deleted entries keep their slot until reuse or a rebuild.
	slots      []int
	blocks     [][]weakPrimEntry
	count      int // Includes deleted entries and collected keys until rebuild.
	deleted    int // The deleted entries among count.
	sweepEpoch uint32
	usage      weakUsage
}

// minWeakPrimSlots is the smallest number of slots of a table's primitive entries.
const minWeakPrimSlots = 16

// minShrinkWeakPrimSlots is the number of slots up to which a table keeps the storage of its
// primitive entries however few entries remain.
const minShrinkWeakPrimSlots = 64

// weakPrimRoom returns the number of entries that a table with the given number of slots holds
// before its slots grow or are rebuilt.
func weakPrimRoom(slots int) int {
	return slots * 7 / 10
}

// oversized reports whether the slots are large enough and n entries use fewer than a quarter of
// their room.
func (p *weakPrims) oversized(n int) bool {
	return len(p.slots) > minShrinkWeakPrimSlots && n < weakPrimRoom(len(p.slots))/4
}

// weakPrimEntry holds a weak key and the kind and payload of a value with no
// collectable referent.
type weakPrimEntry struct {
	key  weak.Pointer[Object]
	n    float64
	hash uint32
	kind Kind
}

var weakPrimObjects = [...]*Object{
	kindNumber: numberObject,
	KindNull:   nullObject,
	KindFalse:  falseObject,
	KindTrue:   trueObject,
	KindBigInt: bigInt64Object,
}

func isWeakPrimitive(v Value) bool {
	return v.o == nil || v.o.kind <= KindTrue || v.o == bigInt64Object
}

var weakKeyID atomic.Uint64

func (ex *weakExtra) initKey(k *Object) {
	ex.key = weak.Make(k)
	ex.keyHash = max(1, uint32(weakKeyID.Add(1)*0x9e3779b97f4a7c15>>32))
}

// The first two blocks have eight entries each. Each later block starts at
// the index equal to its length, so the top bit of the index selects it.
const weakPrimBlockShift = 3

func (p *weakPrims) at(index int) *weakPrimEntry {
	block := p.blocks[bits.Len(uint(index>>weakPrimBlockShift))]
	return &block[index&(len(block)-1)]
}

// probe returns the matching bucket or a bucket available for insertion.
// An empty slot ends the probe. A deleted entry can be reused, but an existing
// match may be farther along the probe sequence.
func (p *weakPrims) probe(key weak.Pointer[Object], hash uint32) (int, bool) {
	if len(p.slots) == 0 {
		return -1, false
	}
	mask := len(p.slots) - 1
	free := -1
	//ekuma:bounded-loop open-addressed hash probe over pointer-hashed weak keys at <= 50% load factor
	//ekuma:bounded-narrow masked by uint32(len(slots)-1) where len(slots) is an int
	for slot := int(hash) & mask; ; slot = (slot + 1) & mask {
		index := p.slots[slot]
		if index == 0 {
			if free >= 0 {
				return free, false
			}
			return slot, false
		}
		entry := p.at(index - 1)
		if entry.hash == hash && entry.key == key {
			return slot, true
		}
		if free < 0 && entry.key == (weak.Pointer[Object]{}) {
			free = slot
		}
	}
}

// compact rewrites p into a fresh block and slot layout, dropping deleted entries and, when
// sweepWeak is true, entries whose keys were collected.
func (p *weakPrims) compact(poller *Poller, recent int, shrink, sweepWeak bool, sweepEpoch uint32) {
	pp := asPoller(poller)
	var pacer poll.Pacer
	next := weakPrims{
		sweepEpoch: sweepEpoch,
		usage:      p.usage,
	}
	for index := range p.count {
		pacer.Step(pp)
		entry := *p.at(index)
		if sweepWeak {
			if entry.key.Value() == nil {
				continue
			}
		} else if entry.key == (weak.Pointer[Object]{}) {
			continue
		}
		if bits.Len(uint(next.count>>weakPrimBlockShift)) == len(next.blocks) {
			block := poll.MakeSlice[weakPrimEntry](pp, max(1<<weakPrimBlockShift, next.count))
			//ekuma:bounded-alloc at most 64 doubling block pointers
			next.blocks = append(next.blocks, block)
		}
		*next.at(next.count) = entry
		next.count++
	}
	live := next.count

	size := len(p.slots)
	switch {
	case live*2 >= size:
		if size <= 256 {
			size = max(minWeakPrimSlots, 4*size)
		} else {
			size = 2 * size
		}
	case shrink && p.oversized(live+recent):
		// The smallest power of two above twice the entries and insertions.
		size = max(minWeakPrimSlots, 1<<bits.Len(uint(2*(live+recent))))
	}
	next.slots = poll.MakeSlice[int](pp, size)
	for index := range live {
		pacer.Step(pp)
		entry := next.at(index)
		slot, _ := next.probe(entry.key, entry.hash)
		next.slots[slot] = index + 1
	}
	*p = next
	pacer.Flush(pp)
}

// rebuild drops the deleted entries and those of collected keys, and sizes the slots for the
// entries that remain. When shrink is true, it also gives up the room beyond what the remaining
// entries and recent insertions need.
func (p *weakPrims) rebuild(poller *Poller, recent int, shrink bool, ep uint32) {
	p.compact(poller, recent, shrink, true, ep)
}

// sampledLive estimates the number of entries whose keys are alive from a few of them.
func (p *weakPrims) sampledLive() int {
	const samples = 8
	if p.count == 0 {
		return 0
	}
	var alive int
	for i := range samples {
		if p.at((2*i+1)*p.count/(2*samples)).key.Value() != nil {
			alive++
		}
	}
	return alive * p.count / samples
}

// check rebuilds the table into smaller storage when neither its entries nor the recent
// insertions need most of the room.
func (p *weakPrims) check(poller *Poller) {
	if len(p.slots) <= minShrinkWeakPrimSlots {
		return
	}
	recent, epoch, ok := p.usage.peekRecentInserts()
	if !ok {
		return
	}
	if !p.oversized(recent) {
		p.usage.commitRecentInserts(epoch)
		return
	}
	if gcCyclesElapsedAt(p.sweepEpoch, epoch) {
		if p.oversized(p.count-p.deleted+recent) || p.oversized(p.sampledLive()+recent) {
			p.rebuild(poller, recent, true, epoch)
		}
	} else if p.oversized(p.count - p.deleted + recent) {
		p.grow(poller, recent, true)
	}
	p.usage.commitRecentInserts(epoch)
}

// grow rehashes entries into appropriately sized slots without calling weak.Pointer.Value.
func (p *weakPrims) grow(poller *Poller, recent int, shrink bool) {
	if p.deleted != 0 || shrink {
		p.compact(poller, recent, shrink, false, p.sweepEpoch)
		return
	}
	pp := asPoller(poller)
	size := 2 * len(p.slots)
	if len(p.slots) <= 256 {
		size = max(minWeakPrimSlots, 4*len(p.slots))
	}
	slots := poll.MakeSlice[int](pp, size)
	mask := size - 1
	var pacer poll.Pacer
	for index := range p.count {
		pacer.Step(pp)
		entry := p.at(index)
		//ekuma:bounded-narrow masked by uint32(len(slots)-1) where len(slots) is an int
		slot := int(entry.hash) & mask
		//ekuma:bounded-loop open-addressed hash probe over pointer-hashed weak keys at <= 50% load factor
		for slots[slot] != 0 {
			slot = (slot + 1) & mask
		}
		slots[slot] = index + 1
	}
	p.slots = slots
	pacer.Flush(pp)
}

// prepareSet ensures p has room to store an entry for ex without mutating any existing entries.
// It returns the target slot and whether ex is already present.
func (p *weakPrims) prepareSet(poller *Poller, ex *weakExtra) (int, bool) {
	if len(p.slots) == 0 {
		slots := poll.MakeSlice[int](asPoller(poller), minWeakPrimSlots)
		block := poll.MakeSlice[weakPrimEntry](asPoller(poller), 1<<weakPrimBlockShift)
		p.slots = slots
		p.blocks = append(p.blocks[:0], block)
		p.sweepEpoch = currentGCEpoch()
		slot, _ := p.probe(ex.key, ex.keyHash)
		return slot, false
	}
	slot, found := p.probe(ex.key, ex.keyHash)
	var usageEpoch uint32
	var commitUsage bool
	if !found && p.slots[slot] == 0 && p.count >= weakPrimRoom(len(p.slots)) {
		if ep, ok := gcCyclesElapsed(p.sweepEpoch); ok {
			var recent int
			if len(p.slots) > minShrinkWeakPrimSlots {
				recent, usageEpoch, commitUsage = p.usage.peekRecentInserts()
			}
			p.rebuild(poller, recent, commitUsage, ep)
		} else {
			p.grow(poller, 0, false)
		}
		slot, _ = p.probe(ex.key, ex.keyHash)
	}
	if !found && p.slots[slot] == 0 {
		index := p.count
		if bits.Len(uint(index>>weakPrimBlockShift)) == len(p.blocks) {
			block := poll.MakeSlice[weakPrimEntry](asPoller(poller), max(1<<weakPrimBlockShift, index))
			p.blocks = append(p.blocks, block)
		}
	}
	if commitUsage {
		p.usage.commitRecentInserts(usageEpoch)
	}
	return slot, found
}

// setPrepared stores v at the slot returned by prepareSet without polling.
// It reports whether p.check should run afterward.
func (p *weakPrims) setPrepared(slot int, found bool, ex *weakExtra, v Value) bool {
	kind := KindUndefined
	if v.o != nil {
		kind = v.o.kind
	}
	entry := weakPrimEntry{
		key:  ex.key,
		n:    v.n,
		hash: ex.keyHash,
		kind: kind,
	}
	if index := p.slots[slot]; index != 0 {
		*p.at(index - 1) = entry
		if found {
			return false
		}
		// The probe found a deleted entry to reuse.
		p.deleted--
	} else {
		index := p.count
		*p.at(index) = entry
		p.count++
		p.slots[slot] = index + 1
	}
	return p.usage.inserted()
}

func (t *WeakTable) preparePrimSet(poller *Poller, ex *weakExtra) (*weakPrims, int, bool) {
	prims := t.prims
	if prims == nil {
		prims = &weakPrims{}
	}
	slot, found := prims.prepareSet(poller, ex)
	return prims, slot, found
}

func (t *WeakTable) findPrim(ex *weakExtra) *weakPrimEntry {
	if p := t.prims; p != nil && len(p.slots) > 0 && ex != nil && ex.keyHash != 0 {
		if slot, found := p.probe(ex.key, ex.keyHash); found {
			return p.at(p.slots[slot] - 1)
		}
	}
	return nil
}

func (t *WeakTable) deletePrimEntry(ex *weakExtra) (deleted, shouldShrink bool) {
	if t.prims == nil {
		return false, false
	}
	deleted, shouldShrink = t.prims.deleteEntry(ex)
	if len(t.prims.slots) == 0 {
		t.prims = nil
	}
	return deleted, shouldShrink
}

func (t *WeakTable) shrinkPrims(poller *Poller) {
	if p := t.prims; p != nil && len(p.slots) > minShrinkWeakPrimSlots && p.oversized(p.count-p.deleted) {
		if ep, ok := gcCyclesElapsed(p.sweepEpoch); ok {
			p.rebuild(poller, 0, true, ep)
		} else {
			p.grow(poller, 0, true)
		}
		if len(p.slots) == 0 {
			t.prims = nil
		}
	}
}

// deleteEntry deletes the entry of the key of ex, reporting whether there was one and whether
// the backing storage should be shrunk.
func (p *weakPrims) deleteEntry(ex *weakExtra) (deleted, shouldShrink bool) {
	if ex == nil || ex.keyHash == 0 || len(p.slots) == 0 {
		return false, false
	}
	slot, found := p.probe(ex.key, ex.keyHash)
	if !found {
		return false, false
	}
	*p.at(p.slots[slot] - 1) = weakPrimEntry{}
	p.deleted++
	live := p.count - p.deleted
	if live == 0 && len(p.slots) > minShrinkWeakPrimSlots {
		*p = weakPrims{}
		return true, false
	}
	return true, len(p.slots) > minShrinkWeakPrimSlots && p.oversized(live)
}

func NewWeakTable() *WeakTable {
	return &WeakTable{}
}

// Get returns the value of the entry with the key k.
func (t *WeakTable) Get(k Value) (Value, bool) {
	v, ok := t.lookup(k)
	runtime.KeepAlive(t)
	return v, ok
}

func (t *WeakTable) lookup(k Value) (Value, bool) {
	w := k.o.weak()
	if w == nil || t.self == (weak.Pointer[WeakTable]{}) {
		return Undefined, false
	}
	// Until a store is published to a table cleanup, only the agent can
	// access its inline slot and all secondary entries are primitives.
	if ex := w.extra; ex == nil || ex.self == (weak.Pointer[weakEntries]{}) {
		if w.firstTable == t.self {
			return w.first, true
		}
	} else if v, ok := w.getTracked(t.self); ok {
		return v, true
	}
	if entry := t.findPrim(w.extra); entry != nil {
		return Value{
			n: entry.n,
			o: weakPrimObjects[entry.kind],
		}, true
	}
	return Undefined, false
}

func (w *weakEntries) getTracked(table weak.Pointer[WeakTable]) (Value, bool) {
	ex := w.extra
	ex.mu.Lock()
	defer ex.mu.Unlock()
	if w.firstTable == table {
		return w.first, true
	}
	v, ok := ex.rest[table]
	return v, ok
}

// Has reports whether t has an entry with the key k.
func (t *WeakTable) Has(k Value) bool {
	_, ok := t.Get(k)
	return ok
}

func (t *WeakTable) ensureSelf() {
	if t.self == (weak.Pointer[WeakTable]{}) {
		t.self = weak.Make(t)
	}
}

func chargeEnsureWeak(pp poll.Poller, o *Object) {
	if pp == nil {
		return
	}
	if o.objectTail == nil {
		poll.BeforeAllocFor[weakTail](pp, 1)
		return
	}
	switch o.ext.(type) {
	case nil, *objectMeta:
		poll.BeforeAllocFor[weakEntries](pp, 1)
	default:
		poll.BeforeAllocFor[objectMeta](pp, 1)
		poll.BeforeAllocFor[weakEntries](pp, 1)
	}
}

// Set sets the value of the entry with the key k.
func (t *WeakTable) Set(k, v Value) {
	defer runtime.KeepAlive(t)
	defer runtime.KeepAlive(k.o)

	poller := objectPoller(k.o)
	pp := asPoller(poller)
	w := k.o.weak()
	primitive := isWeakPrimitive(v)

	if primitive && (w == nil || w.extra == nil || w.extra.self == (weak.Pointer[weakEntries]{})) {
		if w != nil && t.self != (weak.Pointer[WeakTable]{}) && w.firstTable == t.self {
			w.first = v
			return
		}
		if w == nil || w.firstTable == (weak.Pointer[WeakTable]{}) {
			if w == nil {
				chargeEnsureWeak(pp, k.o)
				w = k.o.ensureWeak()
			}
			t.ensureSelf()
			var shrinkPrims bool
			if w.extra != nil && t.prims != nil {
				_, shrinkPrims = t.deletePrimEntry(w.extra)
			}
			w.firstTable = t.self
			w.first = v
			if shrinkPrims {
				t.shrinkPrims(poller)
			}
			return
		}
		ex := w.extra
		if ex == nil {
			poll.BeforeAllocFor[weakExtra](pp, 1)
		}
		if t.prims == nil {
			poll.BeforeAllocFor[weakPrims](pp, 1)
		}
		if ex == nil {
			ex = &weakExtra{}
			ex.initKey(k.o)
		} else if ex.keyHash == 0 {
			ex.initKey(k.o)
		}
		prims, slot, found := t.preparePrimSet(poller, ex)
		w.extra = ex
		t.prims = prims
		t.ensureSelf()
		if prims.setPrepared(slot, found, ex, v) {
			prims.check(poller)
		}
		return
	}

	// Prepare secondary primitive storage and charge all new allocations before any state
	// mutation so a poll panic leaves k.o, w, t.prims, and t.keys untouched.
	var primEx *weakExtra
	var prims *weakPrims
	var primSlot int
	var primFound bool
	var needsPrim, alreadyTracked bool
	if w == nil {
		chargeEnsureWeak(pp, k.o)
	} else {
		needsPrim, alreadyTracked = w.prepareSet(t.self)
	}
	needExtra := w == nil || w.extra == nil
	var chargedExtra bool
	if needsPrim {
		if primitive {
			if needExtra {
				poll.BeforeAllocFor[weakExtra](pp, 1)
				chargedExtra = true
			}
			if t.prims == nil {
				poll.BeforeAllocFor[weakPrims](pp, 1)
			}
			ex := w.extra
			if ex == nil {
				ex = &weakExtra{}
				ex.initKey(k.o)
				primEx = ex
			} else if ex.keyHash == 0 {
				ex.initKey(k.o)
			}
			prims, primSlot, primFound = t.preparePrimSet(poller, ex)
		} else {
			if needExtra {
				poll.BeforeAllocFor[weakExtra](pp, 1)
				chargedExtra = true
			}
			poll.BeforeAllocFor[struct {
				key   weak.Pointer[WeakTable]
				value Value
			}](pp, 1)
		}
	}
	if !primitive && !alreadyTracked {
		if needExtra && !chargedExtra {
			poll.BeforeAllocFor[weakExtra](pp, 1)
		}
		if t.keys == nil {
			poll.BeforeAllocFor[weakTableKeys](pp, 1)
		}
		poll.BeforeAllocFor[weak.Pointer[weakEntries]](pp, 1)
	}

	// Commit all logical mutations across k.o, w, t.prims, and t.keys without polling.
	if w == nil {
		w = k.o.ensureWeak()
	}
	if primEx != nil {
		w.extra = primEx
	}
	if prims != nil {
		t.prims = prims
	}
	t.ensureSelf()
	wasTracked, shrinkRest, shrinkPrims, checkPrims := w.setEntry(t, v, primitive, primSlot, primFound)
	var shrinkKeys, needSweep, needCheck bool
	if primitive {
		if wasTracked {
			shrinkKeys = t.removeKeyEntry(w.extra.self)
		}
	} else if !wasTracked {
		ex := w.ensureExtra()
		if ex.self == (weak.Pointer[weakEntries]{}) {
			ex.self = weak.Make(w)
		}
		needSweep, needCheck = t.addKeyEntry(ex.self)
	}

	// Perform polled shrinks and maintenance after all invariants hold.
	if shrinkRest {
		w.shrinkRest(poller)
	}
	if shrinkPrims {
		t.shrinkPrims(poller)
	}
	if checkPrims && t.prims != nil {
		t.prims.check(poller)
	}
	if shrinkKeys {
		t.keys.shrink(poller)
	}
	if needSweep || needCheck {
		t.keys.maintain(poller, needSweep, needCheck)
	}
}

func (w *weakEntries) prepareSet(table weak.Pointer[WeakTable]) (needsPrim, wasTracked bool) {
	ex := w.extra
	if ex != nil && ex.self != (weak.Pointer[weakEntries]{}) {
		ex.mu.Lock()
		defer ex.mu.Unlock()
	}
	if w.firstTable == (weak.Pointer[WeakTable]{}) {
		if table != (weak.Pointer[WeakTable]{}) && ex != nil && ex.rest != nil {
			_, wasTracked = ex.rest[table]
		}
		return false, wasTracked
	}
	if w.firstTable == table {
		return false, !isWeakPrimitive(w.first)
	}
	if table != (weak.Pointer[WeakTable]{}) && ex != nil && ex.rest != nil {
		_, wasTracked = ex.rest[table]
	}
	return true, wasTracked
}

// setEntry updates w and t.prims without polling, reporting whether the previous value needed
// table cleanup and which polled maintenance steps are needed afterward.
func (w *weakEntries) setEntry(t *WeakTable, v Value, primitive bool, primSlot int, primFound bool) (wasTracked, shrinkRest, shrinkPrims, checkPrims bool) {
	ex := w.extra
	if ex != nil && ex.self != (weak.Pointer[weakEntries]{}) {
		ex.mu.Lock()
		defer ex.mu.Unlock()
	}
	if w.firstTable == t.self {
		wasTracked = !isWeakPrimitive(w.first)
		w.first = v
		return wasTracked, false, false, false
	}
	if w.firstTable == (weak.Pointer[WeakTable]{}) {
		// This table might already have an entry outside the inline slot.
		if ex != nil && (t.prims != nil || ex.rest != nil) {
			if _, wasTracked = ex.rest[t.self]; wasTracked {
				shrinkRest = ex.deleteRestEntry(t.self)
			}
			_, shrinkPrims = t.deletePrimEntry(ex)
		}
		w.firstTable = t.self
		w.first = v
		return wasTracked, shrinkRest, shrinkPrims, false
	}

	ex = w.ensureExtra()
	_, wasTracked = ex.rest[t.self]
	if primitive {
		if wasTracked {
			shrinkRest = ex.deleteRestEntry(t.self)
		}
		checkPrims = t.prims.setPrepared(primSlot, primFound, ex, v)
		return wasTracked, shrinkRest, false, checkPrims
	}
	_, shrinkPrims = t.deletePrimEntry(ex)
	ex.setRest(t.self, v)
	return wasTracked, false, shrinkPrims, false
}

// Delete deletes the entry with the key k and reports whether there was one.
func (t *WeakTable) Delete(k Value) bool {
	w := k.o.weak()
	if w == nil || t.self == (weak.Pointer[WeakTable]{}) {
		return false
	}
	defer runtime.KeepAlive(t)
	poller := objectPoller(k.o)

	deleted, tracked, shrinkRest := w.deleteEntry(t.self)
	var shrinkKeys bool
	if tracked {
		shrinkKeys = t.removeKeyEntry(w.extra.self)
	}
	primDeleted, shrinkPrims := t.deletePrimEntry(w.extra)

	if shrinkRest {
		w.shrinkRest(poller)
	}
	if shrinkKeys {
		t.keys.shrink(poller)
	}
	if shrinkPrims {
		t.shrinkPrims(poller)
	}
	return deleted || primDeleted
}

// deleteEntry removes table's entry from w without polling, reporting whether an entry was
// deleted, whether that entry needed table cleanup, and whether ex.rest should be shrunk.
func (w *weakEntries) deleteEntry(table weak.Pointer[WeakTable]) (deleted, tracked, shrinkRest bool) {
	ex := w.extra
	if ex != nil && ex.self != (weak.Pointer[weakEntries]{}) {
		ex.mu.Lock()
		defer ex.mu.Unlock()
	}
	if w.firstTable == table {
		tracked = !isWeakPrimitive(w.first)
		w.firstTable = weak.Pointer[WeakTable]{}
		w.first = Undefined
		return true, tracked, false
	}
	if ex != nil {
		if _, ok := ex.rest[table]; ok {
			shrinkRest = ex.deleteRestEntry(table)
			return true, true, shrinkRest
		}
	}
	return false, false, false
}
