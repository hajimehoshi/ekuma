// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"strconv"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestPropCacheMegamorphicSettles(t *testing.T) {
	r := storage.NewTestArrayRealm()
	keyX := r.Intern("x")

	objs := make([]*storage.Object, 16)
	for j := range 16 {
		keys := make([]storage.PropKey, j+1)
		vals := make([]storage.Value, j+1)
		for q := range j {
			keys[q] = storage.NamedKey(r.Intern(wtf8.String("p" + strconv.Itoa(q))))
			vals[q] = storage.Number(float64(q))
		}
		keys[j] = storage.NamedKey(keyX)
		vals[j] = storage.Number(float64(j + 1))
		objs[j] = r.NewObjectFromProperties(keys, vals)
	}

	read := func(c *storage.PropCache, o *storage.Object) storage.Value {
		if e := c.EntryPoly(o.Shape()); e != nil {
			return e.OwnValue(o)
		}
		if h, prop, ok, refill, rotate := c.LookupRead(r.Space, o); ok {
			if refill {
				val, _ := r.Space.RefillNamedSlot(o, h, prop, c, rotate)
				return val
			}
			val, _, _ := r.Space.ReadNamedSlot(o, h, prop, nil)
			return val
		}
		l := r.Lookup(o, keyX)
		val, _, displaced := r.Space.ReadNamedSlot(o, l.Holder(), l.Prop(), c)
		if displaced {
			c.RememberRead(r.Space, o, l.Holder(), l.Prop())
		}
		return val
	}

	makeMega := func() *storage.PropCache {
		var c storage.PropCache
		// Prime all 16 shapes twice so every shape is recorded in the megamorphic table.
		for range 2 {
			for _, o := range objs {
				read(&c, o)
			}
		}
		return &c
	}

	tests := []struct {
		name    string
		pattern []int
		active  []int
	}{
		{
			name:    "A_A_B",
			pattern: []int{2, 2, 3},
			active:  []int{2, 3},
		},
		{
			name:    "A_A_B_B",
			pattern: []int{2, 2, 3, 3},
			active:  []int{2, 3},
		},
		{
			name:    "A_B_A_B",
			pattern: []int{2, 3},
			active:  []int{2, 3},
		},
		{
			name:    "cycle_of_3",
			pattern: []int{1, 2, 3},
			active:  []int{1, 2, 3},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := makeMega()
			for i := range 300 {
				idx := tt.pattern[i%len(tt.pattern)]
				got := read(c, objs[idx])
				want := float64(idx + 1)
				if got.Number() != want {
					t.Errorf("read(%d) = %v, want %v", idx, got.Number(), want)
				}
			}
			for _, idx := range tt.active {
				if c.EntryPoly(objs[idx].Shape()) == nil {
					t.Errorf("shape %d not promoted into inline/poly cache after settling", idx)
				}
			}
		})
	}
}

func TestReadNamedSlotClearsUnusedFields(t *testing.T) {
	r := storage.NewTestArrayRealm()
	keyX := r.Intern("x")
	own := r.NewObjectFromProperties(
		[]storage.PropKey{storage.NamedKey(keyX)},
		[]storage.Value{storage.Number(42)},
	)
	proto := r.NewObjectFromProperties(
		[]storage.PropKey{storage.NamedKey(keyX)},
		[]storage.Value{storage.Number(7)},
	)

	var c storage.PropCache
	// Seed c.first with an inherited setter entry (populates holder) and a next shape.
	c.SetSetter(proto.Shape(), proto, r.Space.ProtoEpoch())
	c.SetInstanceShape(proto, own.Shape())

	l := r.Lookup(own, keyX)
	val, _, _ := r.Space.ReadNamedSlot(own, l.Holder(), l.Prop(), &c)
	if val.Number() != 42 {
		t.Errorf("ReadNamedSlot = %v, want 42", val.Number())
	}
	if c.First().Holder() != nil {
		t.Errorf("CacheOwn entry retained stale holder %p", c.First().Holder())
	}
	if c.First().Ref() != nil {
		t.Errorf("CacheOwn entry retained stale ref %p", c.First().Ref())
	}
	if c.First().Next() != nil {
		t.Errorf("CacheOwn entry retained stale next %p", c.First().Next())
	}
}
