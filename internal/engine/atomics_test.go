// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"math"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestNotifyDuringDiscard(t *testing.T) {
	notify := newTestContext(t)
	stopped := newTestContext(t)
	live := newTestContext(t)
	block := storage.NewSharedDataBlock(4, -1)
	wait := func(cx *engine.ExecutionContext) {
		b := cx.NewSharedArrayBufferObject(nil, block)
		a := cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)
		if _, ok := cx.Wait(a.ExtState().(*storage.TypedArray), 0, 0, math.Inf(1), true); !ok {
			t.Fatal("waitAsync did not register a waiter")
		}
	}
	wait(stopped)
	wait(stopped)
	wait(live)
	b := notify.NewSharedArrayBufferObject(nil, block).ExtState().(*storage.ArrayBuffer)
	// Discard after removal but before posting. Only one replacement is available.
	deliver := engine.BeginNotify(notify, b, 2)
	stopped.Discard()
	if got := deliver(); got != 1 {
		t.Errorf("delivered %d notifications, want 1", got)
	}
	if ran, err := live.RunJobs(); !ran || err != nil {
		t.Errorf("replacement waiter: RunJobs = %v, %v, want true, nil", ran, err)
	}

	stopped = newTestContext(t)
	wait(stopped)
	wait(live)
	done := make(chan struct{})
	go func() {
		defer close(done)
		stopped.Discard()
	}()
	got := notify.NotifyWaiters(b, 0, 1)
	<-done
	if got != 1 {
		t.Errorf("concurrent notify = %d, want 1", got)
	}
	if ran, err := live.RunJobs(); !ran || err != nil {
		t.Errorf("live waiter: RunJobs = %v, %v, want true, nil", ran, err)
	}
}
