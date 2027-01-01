// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2027 Hajime Hoshi

package bytecode_test

import (
	"bytes"
	"math/big"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/poll"
)

type bigIntBudgetPoller struct {
	polls     int
	pollLimit int
	allocs    int64
}

var errBigIntBudgetStop = new(struct{})

func (p *bigIntBudgetPoller) Poll() {
	p.polls++
	if p.pollLimit > 0 && p.polls >= p.pollLimit {
		panic(errBigIntBudgetStop)
	}
}

func (p *bigIntBudgetPoller) ChargeAlloc(n int) {
	p.allocs += int64(n)
}

func catchBigIntBudgetStop(fn func()) (stopped bool) {
	defer func() {
		if r := recover(); r != nil {
			if r != errBigIntBudgetStop {
				panic(r)
			}
			stopped = true
		}
	}()
	fn()
	return false
}

func TestBigIntConstRoundTrip(t *testing.T) {
	// Cover zero, word-boundary byte lengths (1..17), and multi-word values.
	for nBytes := 0; nBytes <= 17; nBytes++ {
		raw := make([]byte, nBytes)
		for i := range raw {
			raw[i] = byte(i + 1)
		}
		want := new(big.Int).SetBytes(raw)
		c := bytecode.BigIntConst(poll.Noop{}, want)
		if c.Kind != bytecode.ConstBigInt {
			t.Errorf("nBytes=%d: Kind = %v, want ConstBigInt", nBytes, c.Kind)
		}
		if !bytes.Equal(c.Bytes, want.Bytes()) {
			t.Errorf("nBytes=%d: Bytes = %x, want %x", nBytes, c.Bytes, want.Bytes())
		}
		got := c.BigInt(poll.Noop{})
		if got.Cmp(want) != 0 {
			t.Errorf("nBytes=%d: BigInt() = %x, want %x", nBytes, got, want)
		}
	}

	// Leading zero bytes in Const.Bytes are ignored.
	c := bytecode.Const{
		Kind:  bytecode.ConstBigInt,
		Bytes: []byte{0, 0, 0, 0x12, 0x34},
	}
	if got := c.BigInt(poll.Noop{}); got.Cmp(big.NewInt(0x1234)) != 0 {
		t.Errorf("leading zeros: got %x, want 1234", got)
	}
}

func TestBigIntConstPollingAndCancellation(t *testing.T) {
	// Small value (<= poll.Interval bytes) charges allocation accounting.
	smallBytes := bytes.Repeat([]byte{0xab}, 4096)
	small := new(big.Int).SetBytes(smallBytes)
	smallPoller := &bigIntBudgetPoller{}
	smallConst := bytecode.BigIntConst(smallPoller, small)
	if smallPoller.allocs < int64(len(smallBytes)) {
		t.Errorf("BigIntConst small allocs = %d, want >= %d", smallPoller.allocs, len(smallBytes))
	}
	smallDecodePoller := &bigIntBudgetPoller{}
	if got := smallConst.BigInt(smallDecodePoller); got.Cmp(small) != 0 {
		t.Errorf("small round-trip mismatch")
	}
	if smallDecodePoller.allocs < int64(len(smallBytes)) {
		t.Errorf("Const.BigInt small allocs = %d, want >= %d", smallDecodePoller.allocs, len(smallBytes))
	}

	// Large value (> poll.Interval bytes) polls during both encode and decode, and stops on cancellation.
	largeBytes := bytes.Repeat([]byte{0x5a}, 2*poll.Interval+3)
	large := new(big.Int).SetBytes(largeBytes)

	encPoller := &bigIntBudgetPoller{}
	largeConst := bytecode.BigIntConst(encPoller, large)
	if encPoller.polls == 0 {
		t.Errorf("BigIntConst did not poll for %d-byte BigInt", len(largeBytes))
	}

	decPoller := &bigIntBudgetPoller{}
	if got := largeConst.BigInt(decPoller); got.Cmp(large) != 0 {
		t.Errorf("large round-trip mismatch")
	}
	if decPoller.polls == 0 {
		t.Errorf("Const.BigInt did not poll for %d-byte BigInt", len(largeBytes))
	}

	if !catchBigIntBudgetStop(func() {
		bytecode.BigIntConst(&bigIntBudgetPoller{pollLimit: 1}, large)
	}) {
		t.Errorf("BigIntConst did not cancel on poll limit")
	}
	if !catchBigIntBudgetStop(func() {
		largeConst.BigInt(&bigIntBudgetPoller{pollLimit: 1})
	}) {
		t.Errorf("Const.BigInt did not cancel on poll limit")
	}

	// Leading-zero stripping in Const.BigInt polls on long zero prefixes.
	zeros := make([]byte, 2*poll.Interval+1)
	zeros[len(zeros)-1] = 1
	zeroConst := bytecode.Const{
		Kind:  bytecode.ConstBigInt,
		Bytes: zeros,
	}
	zeroPoller := &bigIntBudgetPoller{}
	if got := zeroConst.BigInt(zeroPoller); got.Cmp(big.NewInt(1)) != 0 {
		t.Errorf("zero-prefixed BigInt = %v, want 1", got)
	}
	if zeroPoller.polls == 0 {
		t.Errorf("Const.BigInt did not poll while skipping leading zeros")
	}
}
