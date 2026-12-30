// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import "github.com/hajimehoshi/ekuma/internal/poll"

// Kinds of inline cache entries.
const (
	cacheNone uint8 = iota

	// CacheOwn: the property is in boxed slot of the receiver.
	CacheOwn

	// CacheOwnNum: the property is in packed float64 slot of an objectWithNums receiver.
	CacheOwnNum

	// CacheProto: ref points to an inherited data slot or the undefined slot for a cached miss.
	CacheProto

	// CacheGetter and CacheSetter: holder is the inherited accessor function to call.
	CacheGetter
	CacheSetter

	// CacheOwnGetter: the property is an accessor in slot of the receiver, whose getter is called.
	CacheOwnGetter

	// CacheAdd: a store adds the property and moves the receiver to the shape next.
	CacheAdd

	// CacheSimpleCtor: secondary entry on an OpNew site caching a resolved simple constructor.
	// Its shape stays nil so property cache lookups ignore it.
	CacheSimpleCtor

	// cacheInstanceof: OpInstanceof site caching a constructor's own prototype slot in c.first.
	// holder stores the constructor; epoch guards Function.prototype[@@hasInstance] inheritance.
	cacheInstanceof
)

// CacheEntry is what an inline cache remembers about one receiver shape.
// The meaning of slot, holder and next depends on kind, so each use has an accessor of its own.
type CacheEntry struct {
	// shape is the shape of the receiver the entry is valid for.
	shape *Shape
	kind  uint8

	// slot is the slot of an own property, or the direct arity of a CacheSimpleCtor entry.
	slot int32

	// holder is the getter, the setter or the simple constructor of an entry of that kind.
	// A CacheOwn entry for the prototype property of a constructor keeps the prototype here at
	// an OpNew site, and the constructor at an OpInstanceof site.
	holder *Object

	// epoch is the value of [SpaceProtoEpoch] the entry was filled at.
	epoch uint64

	// next is the shape after the addition of a CacheAdd entry, the shape of the finished
	// instances of a CacheSimpleCtor entry, or the initial shape of the instances of a CacheOwn
	// entry at an OpNew site.
	next *Shape

	ref *Value
}

func (e *CacheEntry) Shape() *Shape { return e.shape }
func (e *CacheEntry) Kind() uint8   { return e.kind }

// Slot returns the slot of the own property that e locates.
func (e *CacheEntry) Slot() int32 { return e.slot }

// Ref returns the inherited data slot of a CacheProto entry.
func (e *CacheEntry) Ref() *Value { return e.ref }

// Getter returns the inherited getter of a CacheGetter entry.
func (e *CacheEntry) Getter() *Object {
	if ValidateExec && e.kind != CacheGetter {
		panic("storage: Getter on non-CacheGetter entry")
	}
	return e.holder
}

// Setter returns the inherited setter of a CacheSetter entry.
func (e *CacheEntry) Setter() *Object {
	if ValidateExec && e.kind != CacheSetter {
		panic("storage: Setter on non-CacheSetter entry")
	}
	return e.holder
}

// AddedShape returns the shape of the receiver after the addition of a CacheAdd entry.
func (e *CacheEntry) AddedShape() *Shape {
	if ValidateExec && e.kind != CacheAdd {
		panic("storage: AddedShape on non-CacheAdd entry")
	}
	return e.next
}

// InstanceProto returns the prototype that [CacheEntry.InstanceShape] is for, or nil.
// e must be a CacheOwn entry of an OpNew site.
func (e *CacheEntry) InstanceProto() *Object {
	if ValidateExec && e.kind != CacheOwn {
		panic("storage: InstanceProto on non-CacheOwn entry")
	}
	return e.holder
}

// InstanceShape returns the initial shape of the instances, or nil if it is not known.
// e must be a CacheOwn entry of an OpNew site.
func (e *CacheEntry) InstanceShape() *Shape {
	if ValidateExec && e.kind != CacheOwn {
		panic("storage: InstanceShape on non-CacheOwn entry")
	}
	return e.next
}

// IsInstanceofFor reports whether e is an OpInstanceof cache entry for ctor.
func (e *CacheEntry) IsInstanceofFor(ctor *Object) bool {
	return e.kind == cacheInstanceof && e.holder == ctor
}

// SimpleConstructor returns the constructor of a CacheSimpleCtor entry.
func (e *CacheEntry) SimpleConstructor() *Object {
	if ValidateExec && e.kind != CacheSimpleCtor {
		panic("storage: SimpleConstructor on non-CacheSimpleCtor entry")
	}
	return e.holder
}

// FinalShape returns the shape of the finished instances of a CacheSimpleCtor entry.
func (e *CacheEntry) FinalShape() *Shape {
	if ValidateExec && e.kind != CacheSimpleCtor {
		panic("storage: FinalShape on non-CacheSimpleCtor entry")
	}
	return e.next
}

// DirectArity returns the direct-parameter field count of a CacheSimpleCtor entry.
func (e *CacheEntry) DirectArity() int32 {
	if ValidateExec && e.kind != CacheSimpleCtor {
		panic("storage: DirectArity on non-CacheSimpleCtor entry")
	}
	return e.slot
}

type cacheWriteMode uint8

const (
	// cacheWriteKeep rotates c.first into c.second (and c.second into poly) before writing c.first.
	cacheWriteKeep cacheWriteMode = iota

	// cacheWriteReplace overwrites c.first in place without rotating c.second or poly.
	cacheWriteReplace

	// cacheWriteInstanceof overwrites c.first and clears c.second and c.reads, because
	// OpInstanceof sites only consult c.first.
	cacheWriteInstanceof

	// cacheWriteNew overwrites c.first and clears c.second and c.reads, because
	// OpNew sites only consult c.first for the prototype slot and c.second for CacheSimpleCtor.
	cacheWriteNew
)

func ownCacheEntry(s *Shape, slot int32, epoch uint64) CacheEntry {
	kind := CacheOwn
	if s != nil && s.unpacked != nil {
		kind = CacheOwnNum
	}
	return CacheEntry{
		shape: s,
		kind:  kind,
		slot:  slot,
		epoch: epoch,
	}
}

// isCacheableObject reports whether o itself (ignoring its prototype chain) may be referenced
// from an inline cache belonging to r. It rejects foreign-realm shapes, foreign-realm or bound
// functions (including foreign scriptRealm), and exotic or internal object classes; same-realm
// objects cached as prototypes or holders may still transitively retain values reachable through
// their own properties, internal slots, or host data until pruned or evicted.
func (r *RealmPart) isCacheableObject(o *Object) bool {
	if o.shape != nil && o.shape.realm != nil && o.shape.realm != r {
		return false
	}
	switch o.class {
	case ClassObject,
		ClassArray,
		ClassFunction,
		ClassError,
		ClassBoolean,
		ClassNumber,
		ClassString,
		ClassSymbol,
		ClassBigInt,
		ClassArguments,
		ClassDate,
		ClassRegExp,
		ClassMap,
		ClassSet,
		ClassWeakMap,
		ClassWeakSet,
		ClassWeakRef,
		ClassFinalizationRegistry,
		classArrayBuffer,
		ClassTypedArray,
		classDataView,
		ClassPromise,
		ClassGenerator,
		ClassIterator,
		ClassRawJSON,
		ClassDisposableStack,
		ClassAsyncDisposableStack,
		ClassTemporal,
		ClassIntl,
		ClassModuleSource:
		// Ordinary or index-only exotic classes whose named property and prototype
		// lookups obey shape invariants (functions are checked below). Same-realm
		// objects of these classes may still transitively retain values through their
		// own properties, internal slots, or host data while cached.
	case ClassProxy,
		ClassGlobalProxyHandler,
		ClassForIn,
		ClassPrivateName,
		ClassModuleNamespace,
		ClassShadowRealm,
		ClassLazy,
		ClassEvalScope,
		ClassEvalEnv,
		classDeferredAccessor:
		return false
	default:
		return false
	}
	if fn := ObjectFn(o); fn != nil {
		if fn.bound != nil {
			return false
		}
		if fn.code != nil {
			if fn.code.realm != nil && fn.code.realm != r {
				return false
			}
			if fn.code.scriptRealm != nil && fn.code.scriptRealm != r {
				return false
			}
		}
		if fn.scriptRealm != nil && fn.scriptRealm != r {
			return false
		}
		if fn.info != nil && (fn.info.crossRealm || (fn.info.realm != nil && fn.info.realm != r)) {
			return false
		}
	}
	return true
}

// canCacheShape reports whether s may be stored in an inline cache belonging to r without
// retaining a foreign realm.
func (r *RealmPart) canCacheShape(p poll.Poller, s *Shape) bool {
	if s == nil {
		return true
	}
	var pacer poll.Pacer
	for cur := s; cur != nil; {
		if cur.realm != nil && cur.realm != r {
			pacer.Flush(p)
			return false
		}
		proto := cur.proto
		if proto == nil {
			break
		}
		if !r.isCacheableObject(proto) {
			pacer.Flush(p)
			return false
		}
		pacer.Step(p)
		cur = proto.shape
	}
	pacer.Flush(p)
	return true
}

// canCacheObject reports whether o may be referenced from an inline cache belonging to r without
// retaining a foreign realm.
func (r *RealmPart) canCacheObject(p poll.Poller, o *Object) bool {
	if o == nil {
		return true
	}
	if !r.isCacheableObject(o) {
		return false
	}
	return r.canCacheShape(p, o.shape)
}

// canCacheEntry reports whether e may be stored in an inline cache belonging to r without
// retaining a foreign realm.
func (r *RealmPart) canCacheEntry(e CacheEntry) bool {
	return r.canCacheShape(&r.Poller, e.shape) && r.canCacheShape(&r.Poller, e.next) && r.canCacheObject(&r.Poller, e.holder)
}

// canCacheReadSlot reports whether caching a read of p on start/holder in an inline cache
// belonging to r will not retain a foreign realm.
func (r *RealmPart) canCacheReadSlot(start, holder *Object, p Prop) bool {
	if !r.canCacheShape(&r.Poller, start.shape) || !r.canCacheObject(&r.Poller, holder) {
		return false
	}
	if p.flags&FlagAccessor != 0 && holder != start {
		if g := ObjectAccessorAt(holder, p.slot).getter; g != nil && !r.canCacheObject(&r.Poller, g) {
			return false
		}
	}
	return true
}

func (e CacheEntry) stale(epoch uint64) bool {
	switch e.kind {
	case CacheProto, CacheGetter, CacheSetter, CacheAdd, CacheSimpleCtor, cacheInstanceof:
		return e.epoch != epoch
	default:
		return false
	}
}

// validatedCacheEntry returns the validated form of e for r at epoch and whether e remains valid.
func (r *RealmPart) validatedCacheEntry(e CacheEntry, epoch uint64) (CacheEntry, bool) {
	if e.kind == cacheNone {
		return CacheEntry{}, false
	}
	if e.epoch != epoch {
		if e.stale(epoch) || !r.canCacheEntry(e) {
			return CacheEntry{}, false
		}
		return CacheEntry{
			shape:  e.shape,
			kind:   e.kind,
			slot:   e.slot,
			holder: e.holder,
			epoch:  epoch,
			next:   e.next,
			ref:    e.ref,
		}, true
	}
	if e.holder != nil && !r.canCacheObject(&r.Poller, e.holder) {
		return CacheEntry{}, false
	}
	return e, true
}

// prunePropCache evicts entries in c that are stale or became foreign-realm-reachable.
func (r *RealmPart) prunePropCache(c *PropCache) {
	if c == nil {
		return
	}
	epoch := r.protoEpoch
	firstValid := c.first.kind != cacheNone
	if firstValid && (c.first.epoch != epoch || c.first.holder != nil) {
		first, ok := r.validatedCacheEntry(c.first, epoch)
		c.first = first
		firstValid = ok
	}
	if !firstValid && c.second.kind == CacheSimpleCtor {
		c.second = CacheEntry{}
	} else if c.second.kind != cacheNone && (c.second.epoch != epoch || c.second.holder != nil) {
		c.second, _ = r.validatedCacheEntry(c.second, epoch)
	}
	if c.reads != nil && c.reads.poly != nil {
		p := c.reads.poly
		n := 0
		for j := range PolyCacheSize {
			e := p.getSlot(j)
			if e.kind == cacheNone {
				continue
			}
			if e.epoch != epoch || e.holder != nil {
				var ok bool
				e, ok = r.validatedCacheEntry(e, epoch)
				if !ok {
					continue
				}
				p.setSlot(n, e)
				n++
				continue
			}
			if n != j {
				p.setSlot(n, e)
			}
			n++
		}
		//ekuma:bounded-loop clears trailing entries of fixed 4-entry cacheOverflow
		for j := n; j < PolyCacheSize; j++ {
			p.setSlot(j, CacheEntry{})
		}
		if n == 0 {
			c.reads.poly = nil
			if len(c.reads.shapes) == 0 {
				c.reads = nil
			}
		}
	}
}

// writeFirst validates e against r, applies mode's rotation or invalidation policy, and stores e
// in c.first. It reports whether rotating displaced an entry for a third distinct shape.
func (r *RealmPart) writeFirst(c *PropCache, e CacheEntry, mode cacheWriteMode) (displaced bool) {
	if c == nil {
		return false
	}
	if mode == cacheWriteInstanceof || mode == cacheWriteNew {
		if !r.canCacheEntry(e) {
			r.clearPropCache(c)
			if ValidateExec {
				r.CheckPropCache(c)
			}
			return false
		}
	} else {
		r.prunePropCache(c)
		if !r.canCacheEntry(e) {
			if ValidateExec {
				r.CheckPropCache(c)
			}
			return false
		}
	}
	switch mode {
	case cacheWriteKeep:
		if c.first.shape != nil && c.first.shape != e.shape {
			previous := c.second.shape
			if previous != nil && previous != e.shape && previous != c.first.shape {
				reads := c.reads
				if reads == nil {
					reads = &namedReads{}
					c.reads = reads
				}
				p := reads.poly
				if p == nil {
					p = new(cacheOverflow)
					reads.poly = p
				}
				// Keep poly deduplicated and shift displaced entry to front.
				idx := PolyCacheSize - 1
				for j := range PolyCacheSize {
					s := p.getSlot(j).shape
					if s == nil || s == e.shape || s == previous {
						idx = j
						break
					}
				}
				//ekuma:bounded-loop shifts entries in fixed-size 4-entry cacheOverflow
				for j := idx; j > 0; j-- {
					p.setSlot(j, p.getSlot(j-1))
				}
				p.setSlot(0, c.second)
				displaced = true
			}
			c.second = c.first
		}
	case cacheWriteInstanceof:
		// OpInstanceof sites only consult c.first; drop unused entries so old constructors are not retained.
		c.second = CacheEntry{}
		c.reads = nil
	case cacheWriteNew:
		// OpNew sites only consult c.first and CacheSimpleCtor in c.second; drop unused entries.
		c.second = CacheEntry{}
		c.reads = nil
	}
	if c.second.kind == CacheSimpleCtor {
		c.second = CacheEntry{}
	}
	if e.shape != nil && e.shape.private && (mode == cacheWriteInstanceof || e.kind == CacheProto || e.kind == CacheGetter || e.kind == CacheSetter) {
		e.shape.renewOnAdd = true
	}
	c.first = e
	if ValidateExec {
		r.CheckPropCache(c)
	}
	return displaced
}

// writeSecond validates e against r and stores it in c.second.
func (r *RealmPart) writeSecond(c *PropCache, e CacheEntry) {
	if c == nil {
		return
	}
	r.prunePropCache(c)
	if !r.canCacheEntry(e) || (e.kind == CacheSimpleCtor && c.first.kind != CacheOwn) {
		if ValidateExec {
			r.CheckPropCache(c)
		}
		return
	}
	c.second = e
	if ValidateExec {
		r.CheckPropCache(c)
	}
}

// writeInstanceShape updates the prototype and initial instance shape on c.first and clears any
// dependent CacheSimpleCtor entry in c.second.
func (r *RealmPart) writeInstanceShape(c *PropCache, proto *Object, next *Shape) {
	if c == nil {
		return
	}
	r.prunePropCache(c)
	if c.first.kind != CacheOwn {
		if ValidateExec {
			r.CheckPropCache(c)
		}
		return
	}
	// A simple constructor entry holds the final shape for the previous prototype.
	if c.second.kind == CacheSimpleCtor {
		c.second = CacheEntry{}
	}
	e := CacheEntry{
		shape:  c.first.shape,
		kind:   c.first.kind,
		slot:   c.first.slot,
		holder: proto,
		epoch:  r.protoEpoch,
		next:   next,
		ref:    c.first.ref,
	}
	if !r.canCacheEntry(e) {
		c.first = CacheEntry{
			shape: c.first.shape,
			kind:  c.first.kind,
			slot:  c.first.slot,
			epoch: r.protoEpoch,
			ref:   c.first.ref,
		}
		c.second = CacheEntry{}
		c.reads = nil
		if ValidateExec {
			r.CheckPropCache(c)
		}
		return
	}
	c.first = e
	// OpNew sites do not consult c.second (except CacheSimpleCtor) or c.reads.
	c.second = CacheEntry{}
	c.reads = nil
	if ValidateExec {
		r.CheckPropCache(c)
	}
}

// clearSimpleCtor clears a CacheSimpleCtor entry in c.second.
func (r *RealmPart) clearSimpleCtor(c *PropCache) {
	if c == nil || c.second.kind != CacheSimpleCtor {
		return
	}
	c.second = CacheEntry{}
	r.prunePropCache(c)
	if ValidateExec {
		r.CheckPropCache(c)
	}
}

// clearPropCache resets all entries and read metadata in c.
func (r *RealmPart) clearPropCache(c *PropCache) {
	if c == nil {
		return
	}
	c.first = CacheEntry{}
	c.second = CacheEntry{}
	c.reads = nil
}

// clearGlobalCache resets c so stale global shapes and slots are not retained.
func (r *RealmPart) clearGlobalCache(c *GlobalCache) {
	if c == nil {
		return
	}
	*c = GlobalCache{}
}

// writeGlobal validates global, slotHolder, and s against r and stores the global cache entry in g.
func (r *RealmPart) writeGlobal(g *GlobalCache, global, slotHolder *Object, s *Shape, slot int32, ref *Value) {
	if g == nil {
		return
	}
	if !r.canCacheObject(&r.Poller, global) || !r.canCacheObject(&r.Poller, slotHolder) || !r.canCacheShape(&r.Poller, s) {
		if g.shape != nil && (!r.canCacheShape(&r.Poller, g.shape) || !r.canCacheObject(&r.Poller, g.holder) || !r.canCacheObject(&r.Poller, g.slotHolder)) {
			*g = GlobalCache{}
		}
		return
	}
	*g = GlobalCache{
		shape:      s,
		ref:        ref,
		holder:     global,
		slotHolder: slotHolder,
		slot:       slot,
	}
	if ValidateExec {
		r.CheckGlobalCache(g)
	}
}

func (r *RealmPart) cacheOwn(c *PropCache, s *Shape, slot int32, mode cacheWriteMode) bool {
	return r.writeFirst(c, ownCacheEntry(s, slot, r.protoEpoch), mode)
}

func (r *RealmPart) cacheOwnGetter(c *PropCache, s *Shape, slot int32, mode cacheWriteMode) bool {
	return r.writeFirst(c, CacheEntry{
		shape: s,
		kind:  CacheOwnGetter,
		slot:  slot,
		epoch: r.protoEpoch,
	}, mode)
}

func (r *RealmPart) cacheGetter(c *PropCache, s *Shape, holder, getter *Object, mode cacheWriteMode) bool {
	if !r.canCacheObject(&r.Poller, holder) {
		r.prunePropCache(c)
		if ValidateExec {
			r.CheckPropCache(c)
		}
		return false
	}
	return r.writeFirst(c, CacheEntry{
		shape:  s,
		kind:   CacheGetter,
		holder: getter,
		epoch:  r.protoEpoch,
	}, mode)
}

func (r *RealmPart) cacheProto(c *PropCache, s *Shape, holder *Object, ref *Value, mode cacheWriteMode) bool {
	if !r.canCacheObject(&r.Poller, holder) {
		r.prunePropCache(c)
		if ValidateExec {
			r.CheckPropCache(c)
		}
		return false
	}
	return r.writeFirst(c, CacheEntry{
		shape: s,
		kind:  CacheProto,
		epoch: r.protoEpoch,
		ref:   ref,
	}, mode)
}

func (r *RealmPart) cacheInstanceof(c *PropCache, s *Shape, slot int32, ctor, proto *Object) {
	if !r.canCacheObject(&r.Poller, proto) {
		r.clearPropCache(c)
		return
	}
	r.writeFirst(c, CacheEntry{
		shape:  s,
		kind:   cacheInstanceof,
		slot:   slot,
		holder: ctor,
		epoch:  r.protoEpoch,
	}, cacheWriteInstanceof)
}

// RealmCacheOwn records an own property at slot for shape s in c.
func RealmCacheOwn(r *RealmPart, c *PropCache, s *Shape, slot int32) {
	r.cacheOwn(c, s, slot, cacheWriteKeep)
}

// RealmCacheSetter records an inherited setter for start's shape in c.
func RealmCacheSetter(r *RealmPart, c *PropCache, start, holder, setter *Object) {
	if c == nil {
		return
	}
	if setter == nil || holder == start || start.shape.private || !r.canCacheObject(&r.Poller, holder) {
		r.prunePropCache(c)
		if ValidateExec {
			r.CheckPropCache(c)
		}
		return
	}
	if ValidateExec && !ObjectIsProto(holder) {
		panic("storage: cached setter holder is not marked as a prototype")
	}
	r.writeFirst(c, CacheEntry{
		shape:  start.shape,
		kind:   CacheSetter,
		holder: setter,
		epoch:  r.protoEpoch,
	}, cacheWriteKeep)
}

// RealmCacheAdd records a property addition from old to next in c.
func RealmCacheAdd(r *RealmPart, c *PropCache, old, next *Shape) {
	if c == nil {
		return
	}
	if old.private || next.private {
		r.prunePropCache(c)
		if ValidateExec {
			r.CheckPropCache(c)
		}
		return
	}
	r.writeFirst(c, CacheEntry{
		shape: old,
		kind:  CacheAdd,
		epoch: r.protoEpoch,
		next:  next,
	}, cacheWriteKeep)
}

// RealmCacheFieldAdd records a public field addition from old to next in c.
func RealmCacheFieldAdd(r *RealmPart, c *PropCache, old, next *Shape) {
	if c == nil {
		return
	}
	if old.private || next.private {
		r.clearPropCache(c)
		return
	}
	r.writeFirst(c, CacheEntry{
		shape: old,
		kind:  CacheAdd,
		epoch: r.protoEpoch,
		next:  next,
	}, cacheWriteReplace)
}

// RealmCacheNewPrototype records ctor's own prototype data slot for an OpNew site,
// or clears c when ctor's prototype slot cannot be cached.
func RealmCacheNewPrototype(r *RealmPart, c *PropCache, ctor *Object) {
	if c == nil {
		return
	}
	if ctor != nil && ctor.flags&objExotic == 0 && ctor.shape.unpacked == nil {
		if p, ok := ctor.shape.Lookup(r.Key(KeyPrototype)); ok && p.flags&FlagAccessor == 0 {
			if !ValueIsPendingGlobal(ctor.readSlot(int(p.slot))) && r.canCacheShape(&r.Poller, ctor.shape) {
				r.writeFirst(c, ownCacheEntry(ctor.shape, p.slot, r.protoEpoch), cacheWriteNew)
				return
			}
		}
	}
	r.clearPropCache(c)
}

// RealmClearSimpleCtor clears any CacheSimpleCtor entry in c.
func RealmClearSimpleCtor(r *RealmPart, c *PropCache) {
	r.clearSimpleCtor(c)
}

// RealmClearPropCache clears all entries in c.
func RealmClearPropCache(r *RealmPart, c *PropCache) {
	r.clearPropCache(c)
}

// RealmPrunePropCache evicts stale or foreign-realm entries from c.
func RealmPrunePropCache(r *RealmPart, c *PropCache) {
	if c == nil {
		return
	}
	r.prunePropCache(c)
	if ValidateExec {
		r.CheckPropCache(c)
	}
}

// RealmClearGlobalCache clears c.
func RealmClearGlobalCache(r *RealmPart, c *GlobalCache) {
	r.clearGlobalCache(c)
}

// RealmCacheInstanceShape records the prototype and initial instance shape on an own-prototype cache entry.
func RealmCacheInstanceShape(r *RealmPart, c *PropCache, proto *Object, next *Shape) {
	r.writeInstanceShape(c, proto, next)
}

// RealmCacheSimpleCtor records a resolved simple constructor on c's secondary entry.
func RealmCacheSimpleCtor(r *RealmPart, c *PropCache, ctor *Object, finalShape *Shape, epoch uint64, directArity int32) {
	r.writeSecond(c, CacheEntry{
		kind:   CacheSimpleCtor,
		slot:   directArity,
		holder: ctor,
		epoch:  epoch,
		next:   finalShape,
	})
}

// RealmCacheAbsent records that a receiver with shape s has no property of the cached name.
func RealmCacheAbsent(r *RealmPart, c *PropCache, s *Shape) {
	if c == nil {
		return
	}
	r.cacheProto(c, s, nil, r.missHolder.slotAt(0), cacheWriteKeep)
}

// RealmCacheRememberRead records the location of p for subsequent reads from start's shape.
func RealmCacheRememberRead(r *RealmPart, c *PropCache, start, holder *Object, p Prop) {
	if c == nil {
		return
	}
	if !r.canCacheReadSlot(start, holder, p) {
		r.prunePropCache(c)
		if ValidateExec {
			r.CheckPropCache(c)
		}
		return
	}
	if ValidateExec && holder != start && !ObjectIsProto(holder) {
		panic("storage: cached property holder is not marked as a prototype")
	}
	r.rememberRead(c, start, holder, p)
}

// RealmCacheGlobal records that a global binding exists on global with shape s.
func RealmCacheGlobal(r *RealmPart, c *GlobalCache, global *Object, s *Shape) {
	r.writeGlobal(c, global, nil, s, 0, nil)
}

// RealmCacheGlobalSlot records that a binding of r's global object is p of holder,
// which is global or the global lexical bindings.
func RealmCacheGlobalSlot(r *RealmPart, c *GlobalCache, global, holder *Object, p Prop) {
	if c == nil {
		return
	}
	if !r.canCacheObject(&r.Poller, holder) {
		r.clearGlobalCache(c)
		return
	}
	r.writeGlobal(c, global, holder, global.shape, p.slot, holder.slotAt(int(p.slot)))
}

// PropCache holds two inline entries for a property access site and records additional
// receiver shapes (including a 4-slot polymorphic cache) in reads.
type PropCache struct {
	first  CacheEntry
	second CacheEntry
	reads  *namedReads
}

// EntryAt returns the inline entry for s valid at epoch, or nil on a miss.
func (c *PropCache) EntryAt(s *Shape, epoch uint64) *CacheEntry {
	if s == nil {
		return nil
	}
	if c.first.shape == s && c.first.epoch == epoch {
		return &c.first
	}
	if c.second.shape == s && c.second.epoch == epoch {
		return &c.second
	}
	return nil
}

// FirstAt returns c's primary inline entry for non-nil s valid at epoch, or nil on a miss.
func (c *PropCache) FirstAt(s *Shape, epoch uint64) *CacheEntry {
	if c.first.shape == s && c.first.epoch == epoch {
		return &c.first
	}
	return nil
}

// SecondAt returns c's secondary inline entry for non-nil s valid at epoch, or nil on a miss.
func (c *PropCache) SecondAt(s *Shape, epoch uint64) *CacheEntry {
	if c.second.shape == s && c.second.epoch == epoch {
		return &c.second
	}
	return nil
}

// EntryPolyAt returns the inline or polymorphic entry for s valid at epoch, or nil on a miss.
func (c *PropCache) EntryPolyAt(s *Shape, epoch uint64) *CacheEntry {
	if e := c.EntryAt(s, epoch); e != nil {
		return e
	}
	if s != nil && c.reads != nil && c.reads.poly != nil {
		for i := range PolyCacheSize {
			if e := c.reads.poly.At(i, epoch); e != nil && e.shape == s {
				return e
			}
		}
	}
	return nil
}

// OwnFirstFast returns c's primary inline entry if it is CacheOwn or CacheOwnNum for s, or nil.
// Callers must ensure the enclosing FuncProto's cross-realm epoch matches the space.
func (c *PropCache) OwnFirstFast(s *Shape) *CacheEntry {
	if c.first.shape == s && c.first.kind-CacheOwn <= CacheOwnNum-CacheOwn {
		return &c.first
	}
	return nil
}

// OwnSecondFast returns c's secondary inline entry if it is CacheOwn or CacheOwnNum for s, or nil.
// Callers must ensure the enclosing FuncProto's cross-realm epoch matches the space.
func (c *PropCache) OwnSecondFast(s *Shape) *CacheEntry {
	if c.second.shape == s && c.second.kind-CacheOwn <= CacheOwnNum-CacheOwn {
		return &c.second
	}
	return nil
}

// OwnEntry is a restricted view of a PropCache inline slot for execFast, where
// FuncProto.CrossRealmEpoch() is pre-validated against the space. It exposes only
// shape matching and direct own data slots (CacheOwn and CacheOwnNum); epoch-dependent
// entries (CacheProto, accessors, CacheAdd, constructors, instanceof) cannot be read
// through it.
type OwnEntry CacheEntry

func (e *OwnEntry) Shape() *Shape  { return e.shape }
func (e *OwnEntry) IsOwn() bool    { return e.kind == CacheOwn }
func (e *OwnEntry) IsOwnNum() bool { return e.kind == CacheOwnNum }
func (e *OwnEntry) Slot() int32 {
	if ValidateExec && e.kind != CacheOwn && e.kind != CacheOwnNum {
		panic("storage: OwnEntry.Slot on non-own entry")
	}
	return e.slot
}

// FirstOwnFast returns a restricted own-slot view of c's primary inline entry.
// Callers must ensure the enclosing FuncProto's cross-realm epoch matches the space.
func (c *PropCache) FirstOwnFast() *OwnEntry { return (*OwnEntry)(&c.first) }

// SecondOwnFast returns a restricted own-slot view of c's secondary inline entry.
// Callers must ensure the enclosing FuncProto's cross-realm epoch matches the space.
func (c *PropCache) SecondOwnFast() *OwnEntry { return (*OwnEntry)(&c.second) }

// AsOwn returns a restricted own-slot view of an already validated CacheEntry.
func (e *CacheEntry) AsOwn() *OwnEntry { return (*OwnEntry)(e) }

// Poly returns the polymorphic overflow cache for epoch-validated lookups, or nil if none exists.
func (c *PropCache) Poly() *cacheOverflow {
	if c.reads != nil {
		return c.reads.poly
	}
	return nil
}

// InstanceofEntryAt returns the cached constructor prototype entry for ctor valid at epoch, or nil.
func (c *PropCache) InstanceofEntryAt(ctor *Object, epoch uint64) *CacheEntry {
	if ctor != nil && c.first.kind == cacheInstanceof && c.first.holder == ctor && c.first.shape == ctor.shape && c.first.epoch == epoch {
		return &c.first
	}
	return nil
}

// NewSiteAt returns the cached constructor prototype entry for ctorShape valid at epoch, or nil.
func (c *PropCache) NewSiteAt(ctorShape *Shape, epoch uint64) *CacheEntry {
	if e := &c.first; ctorShape != nil && e.kind == CacheOwn && e.shape == ctorShape && e.epoch == epoch {
		return e
	}
	return nil
}

// SimpleCtorAt returns the prototype and simple-constructor entries for ctor valid at epoch, or nil.
func (c *PropCache) SimpleCtorAt(ctor *Object, epoch uint64) (site, simple *CacheEntry) {
	if e2 := &c.second; e2.kind == CacheSimpleCtor && e2.holder == ctor && e2.epoch == epoch {
		if e1 := &c.first; e1.kind == CacheOwn && e1.shape == ctor.shape && e1.epoch == epoch {
			return e1, e2
		}
	}
	return nil, nil
}

// HasSimpleCtor reports whether c holds a CacheSimpleCtor entry.
func (c *PropCache) HasSimpleCtor() bool {
	return c.second.kind == CacheSimpleCtor
}

// HasEntries reports whether c holds any inline cache entry.
func (c *PropCache) HasEntries() bool {
	return c.first.kind != cacheNone || c.second.kind != cacheNone
}

func (c *PropCache) overflow() *cacheOverflow {
	if c.reads != nil {
		return c.reads.poly
	}
	return nil
}

// PolyCacheSize is the number of entries in a PropCache's polymorphic overflow table.
const PolyCacheSize = 4

type cacheOverflow struct {
	//ekuma:retention-policy bounded to PolyCacheSize; pruned and cleared by prunePropCache/clearPropCache on epoch and foreign-realm transitions
	entries [PolyCacheSize]CacheEntry
}

// EntryOwnFast returns a restricted own-slot view of the polymorphic entry for s, or nil.
// Callers must ensure the enclosing FuncProto's cross-realm epoch matches the space.
func (p *cacheOverflow) EntryOwnFast(s *Shape) (match *OwnEntry) {
	for i := range p.entries {
		if p.entries[i].shape == s {
			return (*OwnEntry)(&p.entries[i])
		}
	}
	return
}

// At returns the i-th polymorphic overflow entry if valid at epoch, or nil.
func (p *cacheOverflow) At(i int, epoch uint64) *CacheEntry {
	if e := &p.entries[i]; e.epoch == epoch {
		return e
	}
	return nil
}

func (p *cacheOverflow) getSlot(i int) CacheEntry {
	return p.entries[i]
}

func (p *cacheOverflow) setSlot(i int, e CacheEntry) {
	p.entries[i] = e
}

// LookupRead returns the remembered holder and property for o in sp, if any.
// refill reports whether the caller should promote the hit into the inline cache entries,
// and rotate reports whether the promotion should rotate displaced entries into the polymorphic cache.
func (c *PropCache) LookupRead(sp *Space, o *Object) (holder *Object, prop Prop, ok, refill, rotate bool) {
	r := c.reads
	if r == nil || r.space != sp || r.epoch != sp.protoEpoch {
		return nil, Prop{}, false, false, false
	}
	if o == nil || o.kind != KindObject || o.class != ClassObject || o.flags&objExotic != 0 || o.shape.space != sp {
		return nil, Prop{}, false, false, false
	}
	id := o.shape.readID
	e, found := r.shapes[id]
	if !found || e.count != o.shape.count {
		return nil, Prop{}, false, false, false
	}
	h := o
	for i := range e.depth {
		PollerPollAtIndex(&sp.Poller, int64(i))
		h = h.shape.proto
	}
	if e.depth >= fastProtoWalkLimit {
		PollerFinishPollAt(&sp.Poller, int64(e.depth))
	}
	r.hits++
	rotate = r.hits&63 == 0
	refill = r.lastID == id || rotate
	r.lastID = id
	return h, e.Prop, true, refill, rotate
}

// namedReads holds the locations of properties read at a site with several receiver shapes.
// shapes does not keep shapes, their prototypes or their property values alive; poly holds up
// to four strong CacheEntry records for the fast path.
type namedReads struct {
	poly   *cacheOverflow
	space  *Space
	shapes map[uint32]namedRead
	epoch  uint64
	lastID uint32
	hits   uint8
}

type namedRead struct {
	// depth counts the prototype links to the holder. count detects properties added
	// to the receiver while it keeps its private shape.
	depth int32
	count int32
	Prop
}

// GlobalCache is the inline cache of an instruction that accesses a global variable. holder is
// the global object of the realm, or nil. While its shape matches, the binding exists.
// A resolution caches existence alone. Reads and writes also cache the initialized slot
// in ref, and writes only cache writable bindings.
//
// Declaring a global lexical binding or invalidating a cached global slot changes the
// global object's shape.
type GlobalCache struct {
	shape      *Shape
	ref        *Value
	holder     *Object
	slotHolder *Object
	slot       int32
}

func (c *GlobalCache) Shape() *Shape   { return c.shape }
func (c *GlobalCache) Ref() *Value     { return c.ref }
func (c *GlobalCache) Holder() *Object { return c.holder }

// hasLiveRef reports whether c's cached slot pointer still points into its live holder storage
// and remains cacheable in r.
func (c *GlobalCache) hasLiveRef(r *RealmPart) bool {
	if c.ref == nil {
		return true
	}
	if c.slotHolder == nil || !r.canCacheObject(&r.Poller, c.slotHolder) {
		return false
	}
	idx := int(c.slot)
	if idx < 0 || idx >= ObjectSlotCount(c.slotHolder) {
		return false
	}
	return c.slotHolder.slotAt(idx) == c.ref
}

// rememberRead records the location of p for subsequent reads from start's shape.
func (r *RealmPart) rememberRead(c *PropCache, start, holder *Object, p Prop) {
	if c == nil || !r.canCacheShape(&r.Poller, start.shape) || !r.canCacheObject(&r.Poller, holder) {
		return
	}
	sp := r.Space
	s := start.shape
	if s.readID == 0 {
		if sp.lastReadShapeID == ^uint32(0) {
			return
		}
		sp.lastReadShapeID++
		s.readID = sp.lastReadShapeID
	}
	reads := c.reads
	if reads == nil {
		reads = &namedReads{
			shapes: make(map[uint32]namedRead),
		}
		c.reads = reads
	} else if reads.shapes == nil {
		reads.shapes = make(map[uint32]namedRead)
	}
	if reads.space != sp || reads.epoch != sp.protoEpoch || len(reads.shapes) >= 64 {
		//ekuma:bounded-bulk clears fixed-size inline cache map (len < 64)
		clear(reads.shapes)
		reads.space = sp
		reads.epoch = sp.protoEpoch
	}
	var depth int32
	for h := start; h != holder; h = h.shape.proto {
		PollerPollAtIndex(&sp.Poller, int64(depth))
		depth++
	}
	if depth >= fastProtoWalkLimit {
		PollerFinishPollAt(&sp.Poller, int64(depth))
	}
	reads.shapes[s.readID] = namedRead{
		depth: depth,
		count: s.count,
		Prop:  p,
	}
}

// OwnValue returns the value or the accessors that e, an entry for an own property, remembers
// of o, whose shape is that of e.
func (e *CacheEntry) OwnValue(o *Object) Value {
	return o.readSlot(int(e.slot))
}

// AddTo adds the property that e, an entry that adds one, remembers to o, whose shape is that of
// e, with the value v.
func (e *CacheEntry) AddTo(o *Object, v Value) {
	if o.flags&objPackedNumSlots != 0 {
		o.unpackNumSlots()
	}
	o.ensureArraySlotMeta()
	if ObjectSlotCount(o) == o.slotRoom() {
		poll.BeforeAllocFor[Value](&o.shape.space.Poller, max(1, o.slotRoom()*2))
	}
	o.shape = e.next
	o.appendSlot(v)
}

// CorruptCaches modifies the inline caches of p so that validation checks fail.
func (p *FuncProto) CorruptCaches(f *Object) {
	//ekuma:bounded-loop test-only helper called only from internal/runtime/engine/export_test.go
	for i := range p.caches {
		e := &p.caches[i].first
		switch e.kind {
		case CacheOwn, CacheOwnNum:
			e.slot ^= 1
		case CacheProto:
			v := *e.ref
			e.ref = &v
		case CacheGetter, CacheSetter:
			e.holder = f
		case CacheAdd:
			e.next = e.shape
		}
	}
	//ekuma:bounded-loop test-only helper called only from internal/runtime/engine/export_test.go
	for i := range p.globals {
		if c := &p.globals[i]; c.ref != nil {
			v := *c.ref
			c.ref = &v
		}
	}
}
