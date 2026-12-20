// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestEvalAndShadowRealmDoNotPinGoBackingString(t *testing.T) {
	t.Run("Eval", func(t *testing.T) {
		cx := newTestContext(t)
		var wp weak.Pointer[byte]
		func() {
			big := strings.Repeat(" ", 1<<20) + "(() => 'ok')"
			wp = weak.Make(unsafe.StringData(big))
			tiny := big[1<<20:]
			g := cx.GlobalObject().Object()
			cx.Define(g, cx.Intern("evalSrc"), cx.NewString(wtf8.String(tiny)), heap.FlagsData)
			evalHelperTestScript(t, cx, "eval-slice.js", `
				var kept = eval(evalSrc);
				evalSrc = null;
			`)
		}()
		for range 10 {
			runtime.GC()
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("eval pinned the large Go backing buffer of a tiny string slice")
		}
		if got := string(cx.ToString(evalHelperTestScript(t, cx, "call.js", "kept()"))); got != "ok" {
			t.Errorf("kept() = %q, want %q", got, "ok")
		}
	})

	t.Run("ShadowRealmEvaluate", func(t *testing.T) {
		cx := newTestContext(t)
		var wp weak.Pointer[byte]
		func() {
			big := strings.Repeat(" ", 1<<20) + "(() => 'ok')"
			wp = weak.Make(unsafe.StringData(big))
			tiny := big[1<<20:]
			g := cx.GlobalObject().Object()
			cx.Define(g, cx.Intern("evalSrc"), cx.NewString(wtf8.String(tiny)), heap.FlagsData)
			evalHelperTestScript(t, cx, "sr-slice.js", `
				var sr = new ShadowRealm();
				var kept = sr.evaluate(evalSrc);
				evalSrc = null;
			`)
		}()
		for range 10 {
			runtime.GC()
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("ShadowRealm.prototype.evaluate pinned the large Go backing buffer of a tiny string slice")
		}
		if got := string(cx.ToString(evalHelperTestScript(t, cx, "call.js", "kept()"))); got != "ok" {
			t.Errorf("kept() = %q, want %q", got, "ok")
		}
	})
}
