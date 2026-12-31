// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2027 Hajime Hoshi

package poll_test

import (
	"strings"
	"testing"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

type countingAllocPoller struct {
	polls   int
	charged int
}

func (p *countingAllocPoller) Poll() {
	p.polls++
}

func (p *countingAllocPoller) ChargeAlloc(bytes int) {
	p.charged += bytes
}

func TestStringMapShortAndLarge(t *testing.T) {
	t.Parallel()

	var m poll.StringMap[string, int]
	var pacer poll.Pacer
	poller := &countingAllocPoller{}

	if m.Len() != 0 || m.Allocated() {
		t.Errorf("zero StringMap: len=%d allocated=%v, want 0, false", m.Len(), m.Allocated())
	}

	// Short-key fast path.
	m.InitShort(poller, 4)
	if !m.Allocated() {
		t.Error("Allocated after InitShort = false, want true")
	}
	m.Set(poller, &pacer, "alpha", 1)
	m.Set(poller, &pacer, "beta", 2)
	m.Set(poller, &pacer, "alpha", 10)
	if m.Len() != 2 {
		t.Errorf("Len after short inserts = %d, want 2", m.Len())
	}
	if v, ok := m.Get(poller, &pacer, "alpha"); !ok || v != 10 {
		t.Errorf("Get(alpha) = (%d, %v), want (10, true)", v, ok)
	}
	m.Delete(poller, &pacer, "beta")
	if m.Len() != 1 {
		t.Errorf("Len after short delete = %d, want 1", m.Len())
	}
	if _, ok := m.Get(poller, &pacer, "beta"); ok {
		t.Error("Get(beta) after delete = true, want false")
	}

	// Large-key chunked hashing path (> poll.Interval).
	largeKey := strings.Repeat("x", poll.Interval*3+17)
	pollsBefore := poller.polls
	m.Set(poller, &pacer, largeKey, 42)
	if poller.polls <= pollsBefore {
		t.Errorf("Set large key did not poll: before=%d after=%d", pollsBefore, poller.polls)
	}
	if m.Len() != 2 {
		t.Errorf("Len after large insert = %d, want 2", m.Len())
	}
	pollsBefore = poller.polls
	if v, ok := m.Get(poller, &pacer, largeKey); !ok || v != 42 {
		t.Errorf("Get(largeKey) = (%d, %v), want (42, true)", v, ok)
	}
	if poller.polls <= pollsBefore {
		t.Errorf("Get large key did not poll: before=%d after=%d", pollsBefore, poller.polls)
	}
	m.Delete(poller, &pacer, largeKey)
	if m.Len() != 1 {
		t.Errorf("Len after large delete = %d, want 1", m.Len())
	}
	if _, ok := m.Get(poller, &pacer, largeKey); ok {
		t.Error("Get(largeKey) after delete = true, want false")
	}

	// Clear retains small maps; Reset releases them.
	m.Clear()
	if m.Len() != 0 || !m.Allocated() {
		t.Errorf("after small Clear: len=%d allocated=%v, want 0, true", m.Len(), m.Allocated())
	}
	m.Reset()
	if m.Len() != 0 || m.Allocated() {
		t.Errorf("after Reset: len=%d allocated=%v, want 0, false", m.Len(), m.Allocated())
	}
}

func TestStringMapClearDropsLargeMap(t *testing.T) {
	t.Parallel()

	var m poll.StringMap[string, int]
	var pacer poll.Pacer
	for i := range 300 {
		m.Set(nil, &pacer, strings.Repeat("a", 4)+string(rune('A'+i/26))+string(rune('a'+i%26)), i)
	}
	if m.Len() != 300 {
		t.Fatalf("Len = %d, want 300", m.Len())
	}
	m.Clear()
	if m.Len() != 0 || m.Allocated() {
		t.Errorf("after large Clear: len=%d allocated=%v, want 0, false", m.Len(), m.Allocated())
	}
}

func TestStringMapHashCollisionPolling(t *testing.T) {
	t.Parallel()

	var m poll.StringMap[string, int]
	var pacer poll.Pacer
	poller := &countingAllocPoller{}

	prefix := strings.Repeat("k", poll.Interval*2+31)
	k1 := prefix + "1"
	k2 := prefix + "2"
	k3 := prefix + "3"
	const forcedHash = uint64(0x123456789abcdef0)

	poll.StringMapSetLargeHash(&m, poller, &pacer, forcedHash, k1, 100)
	pollsBefore := poller.polls
	poll.StringMapSetLargeHash(&m, poller, &pacer, forcedHash, k2, 200)
	if poller.polls <= pollsBefore {
		t.Errorf("colliding Set did not poll during EqualString: before=%d after=%d", pollsBefore, poller.polls)
	}
	if m.Len() != 2 {
		t.Errorf("Len after colliding inserts = %d, want 2", m.Len())
	}

	// Update existing colliding entry.
	poll.StringMapSetLargeHash(&m, poller, &pacer, forcedHash, k2, 202)
	if m.Len() != 2 {
		t.Errorf("Len after colliding update = %d, want 2", m.Len())
	}

	// Lookup second colliding entry polls along the shared prefix with k1.
	pollsBefore = poller.polls
	if v, ok := poll.StringMapGetLargeHash(&m, poller, &pacer, forcedHash, k2); !ok || v != 202 {
		t.Errorf("GetLargeHash(k2) = (%d, %v), want (202, true)", v, ok)
	}
	if poller.polls <= pollsBefore {
		t.Errorf("colliding Get did not poll during EqualString: before=%d after=%d", pollsBefore, poller.polls)
	}
	if _, ok := poll.StringMapGetLargeHash(&m, poller, &pacer, forcedHash, k3); ok {
		t.Error("GetLargeHash(k3) = true, want false")
	}

	// Delete first colliding entry and verify second remains.
	poll.StringMapDeleteLargeHash(&m, poller, &pacer, forcedHash, k1)
	if m.Len() != 1 {
		t.Errorf("Len after deleting k1 = %d, want 1", m.Len())
	}
	if v, ok := poll.StringMapGetLargeHash(&m, poller, &pacer, forcedHash, k2); !ok || v != 202 {
		t.Errorf("GetLargeHash(k2) after deleting k1 = (%d, %v), want (202, true)", v, ok)
	}
	poll.StringMapDeleteLargeHash(&m, poller, &pacer, forcedHash, k2)
	if m.Len() != 0 {
		t.Errorf("Len after deleting k2 = %d, want 0", m.Len())
	}
}

func TestStringSetAndAllocLimits(t *testing.T) {
	t.Parallel()

	var s poll.StringSet[string]
	var pacer poll.Pacer
	poller := &countingAllocPoller{}

	// InitShort with a huge hint must cap via MapInitHint and poll before allocating.
	hint := poll.MapInitHint[string, struct{}](1 << 28)
	entrySize := max(int(unsafe.Sizeof(struct {
		key   string
		value struct{}
	}{})), int(unsafe.Sizeof(uintptr(0))))
	wantMaxHint := max(1, poll.MaxMapInitBytes/entrySize)
	if hint != wantMaxHint {
		t.Errorf("MapInitHint(huge) = %d, want %d (entrySize=%d)", hint, wantMaxHint, entrySize)
	}

	s.InitShort(poller, 1<<28)
	if poller.polls == 0 {
		t.Error("InitShort(huge) did not poll before allocating")
	}

	if !s.Add(poller, &pacer, "one") {
		t.Error("first Add(one) = false, want true")
	}
	if s.Add(poller, &pacer, "one") {
		t.Error("duplicate Add(one) = true, want false")
	}
	if !s.Has(poller, &pacer, "one") {
		t.Error("Has(one) = false, want true")
	}
	s.Delete(poller, &pacer, "one")
	if s.Has(poller, &pacer, "one") || s.Len() != 0 {
		t.Errorf("after Delete(one): has=%v len=%d, want false, 0", s.Has(poller, &pacer, "one"), s.Len())
	}
}

func TestHashAndEqualBytes(t *testing.T) {
	t.Parallel()

	var pacer poll.Pacer
	poller := &countingAllocPoller{}

	short := []byte("hello")
	if h1, h2 := poll.HashBytes(poller, &pacer, short), poll.HashString(poller, &pacer, "hello"); h1 != h2 {
		t.Errorf("HashBytes(short) = %x, HashString(short) = %x, want equal", h1, h2)
	}

	bigA := []byte(strings.Repeat("z", poll.Interval*2+5))
	bigB := append([]byte(nil), bigA...)
	pollsBefore := poller.polls
	if !poll.EqualBytes(poller, bigA, bigB) {
		t.Error("EqualBytes(bigA, bigB) = false, want true")
	}
	if poller.polls <= pollsBefore {
		t.Errorf("EqualBytes on large equal slices did not poll: before=%d after=%d", pollsBefore, poller.polls)
	}

	bigB[len(bigB)-1] = 'y'
	if poll.EqualBytes(poller, bigA, bigB) {
		t.Error("EqualBytes(bigA, modified bigB) = true, want false")
	}

	pollsBefore = poller.polls
	hb := poll.HashBytes(poller, &pacer, bigA)
	hs := poll.HashString(poller, &pacer, string(bigA))
	if hb != hs {
		t.Errorf("HashBytes(big) = %x, HashString(big) = %x, want equal", hb, hs)
	}
	if poller.polls <= pollsBefore {
		t.Errorf("HashBytes/HashString on large input did not poll: before=%d after=%d", pollsBefore, poller.polls)
	}
}
