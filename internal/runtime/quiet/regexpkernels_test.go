// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet_test

import (
	"errors"
	"strings"
	"testing"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/runtime/quiet"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestReplacedBuilderSlackCloning(t *testing.T) {
	var r heap.RealmPart
	q := quiet.ContextOf(&r)

	t.Run("LargeBuilderSmallOutputDetached", func(t *testing.T) {
		var b strings.Builder
		b.Grow(60000)
		b.WriteString("0123456789")
		bufPtr := unsafe.StringData(b.String())

		v, ok := quiet.ReplacedBuilder(q, &b, true)
		if !ok {
			t.Fatal("ReplacedBuilder declined unexpectedly")
		}
		got := string(v.String())
		if got != "0123456789" {
			t.Errorf("got %q, want %q", got, "0123456789")
		}
		if unsafe.StringData(got) == bufPtr {
			t.Error("10-byte output retained 64 KiB builder buffer")
		}
	})

	t.Run("Under4KBuilderSmallOutputDetached", func(t *testing.T) {
		var b strings.Builder
		b.Grow(3456)
		want := strings.Repeat("a", 100)
		b.WriteString(want)
		bufPtr := unsafe.StringData(b.String())

		v, ok := quiet.ReplacedBuilder(q, &b, true)
		if !ok {
			t.Fatal("ReplacedBuilder declined unexpectedly")
		}
		got := string(v.String())
		if got != want {
			t.Errorf("got len=%d, want len=%d", len(got), len(want))
		}
		if unsafe.StringData(got) == bufPtr {
			t.Error("100-byte output retained 3456-byte builder buffer")
		}
		// Slicing the detached 100-byte result shares the 100-byte cloned buffer, not bufPtr.
		sub := r.Substring(v, 10, 80)
		subStr := string(sub.String())
		if unsafe.Pointer(unsafe.StringData(subStr)) == unsafe.Add(unsafe.Pointer(bufPtr), 10) {
			t.Error("slice of shrunk <4 KiB result retained original builder buffer")
		}
	})

	t.Run("BoundedSlackNotCloned", func(t *testing.T) {
		var b strings.Builder
		b.Grow(3456)
		want := strings.Repeat("a", 2000)
		b.WriteString(want)
		bufPtr := unsafe.StringData(b.String())

		v, ok := quiet.ReplacedBuilder(q, &b, true)
		if !ok {
			t.Fatal("ReplacedBuilder declined unexpectedly")
		}
		got := string(v.String())
		if got != want {
			t.Errorf("got len=%d, want len=%d", len(got), len(want))
		}
		if unsafe.StringData(got) != bufPtr {
			t.Error("output with bounded slack was unexpectedly cloned")
		}
	})
}

func TestStringReplaceKernelLongNeedlePolls(t *testing.T) {
	// Long needles (> xstrings.ShortSub) must delegate to polled xstrings.Index and
	// observe pending interruption instead of running unpolled strings.Index.
	var s heap.Space
	var r heap.RealmPart
	r.Space = &s
	q := quiet.ContextOf(&r)

	subject := r.NewString(wtf8.String(strings.Repeat("a", 65536)))
	needle := r.NewString(wtf8.String(strings.Repeat("a", 16383) + "b"))
	rep := r.NewString("x")

	cause := errors.New("cancelled")
	heap.PollerSetInterruptCause(&r.Poller, &cause)
	heap.PollerSetInterrupted(&r.Poller, true)
	var sig *heap.InterruptSignal
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				if isig, ok := rec.(*heap.InterruptSignal); ok {
					sig = isig
					return
				}
				panic(rec)
			}
		}()
		_, _ = quiet.StringReplaceKernel(q, subject, needle, rep)
	}()
	if !heap.PollerOwnsInterrupt(&r.Poller, sig) {
		t.Error("StringReplaceKernel did not poll/interrupt on long needle")
	}

	// Uninterrupted long needle still replaces accurately.
	heap.PollerSetInterrupted(&r.Poller, false)
	heap.PollerSetInterruptCause(&r.Poller, nil)
	heap.PollerClearRaised(&r.Poller)
	matchedSubject := r.NewString(wtf8.String(strings.Repeat("a", 20000) + "b"))
	got, ok := quiet.StringReplaceKernel(q, matchedSubject, needle, rep)
	if !ok {
		t.Fatal("StringReplaceKernel declined unexpectedly on long needle")
	}
	want := strings.Repeat("a", 20000-16383) + "x"
	if string(got.String()) != want {
		t.Errorf("got len=%d, want len=%d", len(got.String()), len(want))
	}
}
