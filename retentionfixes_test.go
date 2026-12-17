// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"runtime"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma"
)

func TestAtomicsWaitSetClockPanicAndGoexitForwardsToOtherVM(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, mode := range []string{"panic", "goexit"} {
			name := "wait"
			if async {
				name = "waitAsync"
			}
			t.Run(name+"_"+mode, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()

				var vm1, vm2, vm3 ekuma.VM
				vm1.SetCanBlock(true)
				vm3.SetCanBlock(true)

				sabVal, err := runScript(ctx, &vm1, "sab.js", `new SharedArrayBuffer(16)`)
				if err != nil {
					t.Fatalf("create SharedArrayBuffer: %v", err)
				}
				sab := sabVal.SharedDataBlock()
				if sab == nil {
					t.Fatal("SharedDataBlock() = nil")
				}
				for _, vm := range []*ekuma.VM{&vm1, &vm2, &vm3} {
					if err := vm.Global().Set(ctx, "sab", vm.ValueOf(sab)); err != nil {
						t.Fatalf("set sab: %v", err)
					}
					if _, err := runScript(ctx, vm, "init.js", "var ia = new Int32Array(sab);"); err != nil {
						t.Fatalf("init ia: %v", err)
					}
				}

				vm3Ready := make(chan struct{})
				vm3Res := make(chan string, 1)
				vm3Err := make(chan error, 1)
				vm3.SetClock(func() time.Time {
					close(vm3Ready)
					return time.Unix(0, 0)
				})

				vm1.SetClock(func() time.Time {
					// w1 is now at the head of index 0. Register a second async waiter w2 on vm1
					// (without timeout so SetClock does not re-enter) so the list is [w1, w2].
					if _, err := runScript(ctx, &vm1, "w2.js", `Atomics.waitAsync(ia, 0, 0)`); err != nil {
						t.Errorf("register w2: %v", err)
					}
					// Register vm3's waiter w3 so the list is [w1, w2, w3].
					go func() {
						v, err := runScript(ctx, &vm3, "w3.js", `Atomics.wait(ia, 0, 0, 10000)`)
						if err != nil {
							vm3Err <- err
							return
						}
						vm3Res <- v.String()
					}()
					<-vm3Ready
					// Notify 1 waiter from vm2, which pops w1.
					n, err := runScript(ctx, &vm2, "notify.js", `Atomics.notify(ia, 0, 1)`)
					if err != nil {
						t.Errorf("notify: %v", err)
					} else if n.Float() != 1 {
						t.Errorf("notify = %v, want 1", n.Float())
					}
					if mode == "panic" {
						panic("clock-boom")
					}
					runtime.Goexit()
					return time.Unix(0, 0)
				})

				done := make(chan struct{})
				go func() {
					defer close(done)
					defer func() {
						_ = recover()
					}()
					if async {
						_, _ = runScript(ctx, &vm1, "w1.js", `Atomics.waitAsync(ia, 0, 0, 1000)`)
					} else {
						_, _ = runScript(ctx, &vm1, "w1.js", `Atomics.wait(ia, 0, 0, 1000)`)
					}
				}()
				<-done

				select {
				case err := <-vm3Err:
					t.Errorf("vm3 wait error: %v", err)
				case got := <-vm3Res:
					if got != "ok" {
						t.Errorf("vm3 wait = %q, want %q", got, "ok")
					}
				case <-time.After(3 * time.Second):
					t.Error("vm3 wait timed out: notification was lost when vm1 unwound")
				}
			})
		}
	}
}

type cyclicLargeFuncError struct {
	pad  [5000]byte
	fn   func()
	next *cyclicLargeFuncError
}

func (e cyclicLargeFuncError) Error() string { return "cyclic" }
func (e cyclicLargeFuncError) Unwrap() error {
	if e.next == nil {
		return nil
	}
	return *e.next
}

func TestVisitErrorTreeCyclicLargeValueErrorWithUnexportedFunc(t *testing.T) {
	var e cyclicLargeFuncError
	e.fn = func() {}
	e.next = &e

	t.Run("BackgroundContext", func(t *testing.T) {
		var vm ekuma.VM
		_, resolver := vm.NewPromise()
		if err := resolver.Reject(context.Background(), e); err != nil {
			t.Errorf("Reject(Background) = %v, want nil", err)
		}
	})

	t.Run("CanceledContext", func(t *testing.T) {
		var vm ekuma.VM
		_, resolver := vm.NewPromise()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		// Must terminate promptly without looping forever even when poll==nil && !limitUnpolled.
		_ = resolver.Reject(ctx, e)
	})
}

func TestForeignValueSummaryValidUTF8Truncation(t *testing.T) {
	var vm1, vm2 ekuma.VM
	ctx := context.Background()

	// Build a string whose 3-byte UTF-8 rune straddles byte 256 (255 ASCII bytes + U+3042).
	v1, err := runScript(ctx, &vm1, "s1.js", `"a".repeat(255) + "\u3042" + "b".repeat(50)`)
	if err != nil {
		t.Fatalf("vm1 Eval: %v", err)
	}
	var panicked string
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicked, _ = r.(string)
			}
		}()
		_ = vm2.ValueOf(v1)
	}()
	if panicked == "" {
		t.Fatal("expected foreign-VM panic, got none")
	}
	if !utf8.ValidString(panicked) {
		t.Errorf("foreign-VM panic message is not valid UTF-8: %q", panicked)
	}

	// Also test a lone surrogate straddling byte 256.
	v2, err := runScript(ctx, &vm1, "s2.js", `"a".repeat(255) + "\uD800" + "b".repeat(50)`)
	if err != nil {
		t.Fatalf("vm1 Eval lone surrogate: %v", err)
	}
	panicked = ""
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicked, _ = r.(string)
			}
		}()
		_ = vm2.ValueOf(v2)
	}()
	if panicked == "" {
		t.Fatal("expected foreign-VM panic for lone surrogate, got none")
	}
	if !utf8.ValidString(panicked) {
		t.Errorf("foreign-VM panic message for lone surrogate is not valid UTF-8: %q", panicked)
	}
}

func TestStringMatchKernelGlobalASCII(t *testing.T) {
	var vm ekuma.VM
	ctx := context.Background()
	v, err := runScript(ctx, &vm, "match.js", `("ab".repeat(500)).match(/a/g).length`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if got := v.Float(); got != 500 {
		t.Errorf("match length = %v, want 500", got)
	}
}

func TestStringTransferPathsSmoke(t *testing.T) {
	var vm ekuma.VM
	ctx := context.Background()
	src := `
		const big = "a".repeat(8192);
		const mid = big.slice(0, 4000);
		const e = new Error(mid);
		if (e.message !== mid) throw new Error("error message mismatch");
		e.name = "";
		if (e.toString() !== mid) throw new Error("error toString mismatch");
		const obj = { [mid]() {} };
		if (obj[mid].name !== mid) throw new Error("func name mismatch");

		const calBig = ("abcd-").repeat(1600) + "abcd";
		const calMid = calBig.slice(0, 3999);
		const dn = new Intl.DisplayNames("en", { type: "calendar", fallback: "code" });
		if (dn.of(calMid) !== calMid) throw new Error("displayNames mismatch");

		const lf = new Intl.ListFormat("en");
		const parts = lf.formatToParts([mid, "x"]);
		if (parts[0].value !== mid) throw new Error("listFormat mismatch");

		const nonASCIIBig = "\u3042".repeat(4000);
		const nonASCIIMid = nonASCIIBig.slice(0, 2000);
		if (nonASCIIMid.toUpperCase() !== nonASCIIMid) throw new Error("toUpperCase mismatch");
		if (nonASCIIMid.toLocaleUpperCase("tr") !== nonASCIIMid) throw new Error("toLocaleUpperCase tr mismatch");
		if (nonASCIIMid.toLocaleUpperCase("el") !== nonASCIIMid) throw new Error("toLocaleUpperCase el mismatch");
		if (nonASCIIMid.toLocaleUpperCase("hy") !== nonASCIIMid) throw new Error("toLocaleUpperCase hy mismatch");
		true;
	`
	v, err := runScript(ctx, &vm, "transfer.js", src)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if !v.Bool() {
		t.Error("expected true")
	}
}
