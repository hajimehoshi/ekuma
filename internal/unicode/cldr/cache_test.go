// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package cldr_test

import (
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

func lookupCloned(m cldr.Map, key string) (string, bool) {
	v, ok := m.Lookup(key)
	return strings.Clone(v), ok
}

func TestBlockCacheConcurrent(t *testing.T) {
	keys := []string{"fr", "ja", "de", "es", "zh", "ko", "ar", "ru", "hi", "pt", "it", "sv"}
	want := make([]string, len(keys))
	for i, k := range keys {
		v, ok := lookupCloned(cldr.GregorianData, k)
		if !ok {
			t.Fatalf("GregorianData missing key %q", k)
		}
		want[i] = v
	}

	cldr.ClearBlockMRU()
	runtime.GC()
	runtime.GC()

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 32 {
				idx := (id + i) % len(keys)
				got, ok := cldr.GregorianData.Lookup(keys[idx])
				if !ok || got != want[idx] {
					t.Errorf("GregorianData.Lookup(%q) = (%q, %v), want (%q, true)", keys[idx], got, ok, want[idx])
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestBlockCacheGCReclaim(t *testing.T) {
	const key = "ja"
	want, ok := lookupCloned(cldr.GregorianData, key)
	if !ok {
		t.Fatalf("GregorianData missing key %q", key)
	}
	if !cldr.BlockCached(cldr.GregorianData, key) {
		t.Errorf("block for %q not cached after lookup", key)
	}

	// While pinned in the MRU ring, GC must not reclaim the block.
	runtime.GC()
	runtime.GC()
	if !cldr.BlockCached(cldr.GregorianData, key) {
		t.Errorf("block for %q reclaimed while pinned in MRU", key)
	}

	cldr.ClearBlockMRU()
	runtime.GC()
	runtime.GC()
	if cldr.BlockCached(cldr.GregorianData, key) {
		t.Errorf("block for %q still cached after clearing MRU and running GC", key)
	}

	got, ok := lookupCloned(cldr.GregorianData, key)
	if !ok || got != want {
		t.Errorf("GregorianData.Lookup(%q) after reclaim = (%q, %v), want (%q, true)", key, got, ok, want)
	}
	if !cldr.BlockCached(cldr.GregorianData, key) {
		t.Errorf("block for %q not re-cached after re-inflation", key)
	}
}
