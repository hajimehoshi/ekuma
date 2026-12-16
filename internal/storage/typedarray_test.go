// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestStoreTypedArrayNumbersDeclinesTypedArray(t *testing.T) {
	r := storage.NewTestArrayRealm()

	t.Run("SameSharedDataBlockNoDeadlock", func(t *testing.T) {
		blk := storage.NewSharedDataBlock(16, 16)
		sab := r.NewSharedArrayBufferObject(nil, blk)
		srcObj := r.NewTypedArrayObject(nil, element.Uint8, sab, 0, 8)
		dstObj := r.NewTypedArrayObject(nil, element.Uint8, sab, 4, 8)
		dst := storage.TypedArrayData(storage.ObjectValue(dstObj))
		func() {
			data := dst.Lock()
			defer dst.Unlock()
			for i := range data {
				data[i] = byte(10 + i)
			}
		}()

		if got := r.StoreTypedArrayNumbers(dst, 0, srcObj, 8); got != 0 {
			t.Errorf("StoreTypedArrayNumbers(same SharedDataBlock) = %d, want 0", got)
		}
		func() {
			data := dst.Lock()
			defer dst.Unlock()
			for i := range data {
				if data[i] != byte(10+i) {
					t.Errorf("dst[%d] = %d, want %d", i, data[i], 10+i)
				}
			}
		}()
	})

	t.Run("OverlappingArrayBufferLarge", func(t *testing.T) {
		n := poll.Interval + 32
		raw := make([]byte, n+8)
		for i := range raw {
			raw[i] = byte(i)
		}
		ab := r.NewArrayBufferFromBytes(nil, raw, -1)
		srcObj := r.NewTypedArrayObject(nil, element.Uint8, ab, 0, n)
		dstObj := r.NewTypedArrayObject(nil, element.Uint8, ab, 4, n)
		dst := storage.TypedArrayData(storage.ObjectValue(dstObj))

		if got := r.StoreTypedArrayNumbers(dst, 0, srcObj, n); got != 0 {
			t.Errorf("StoreTypedArrayNumbers(overlapping ArrayBuffer) = %d, want 0", got)
		}
		for i := range raw {
			if raw[i] != byte(i) {
				t.Fatalf("raw[%d] = %d, want %d", i, raw[i], byte(i))
			}
		}
	})

	t.Run("BigIntSourceTypedArray", func(t *testing.T) {
		srcAB := r.NewArrayBufferFromBytes(nil, make([]byte, 16), -1)
		srcObj := r.NewTypedArrayObject(nil, element.BigInt64, srcAB, 0, 2)
		dstAB := r.NewArrayBufferFromBytes(nil, make([]byte, 16), -1)
		dstObj := r.NewTypedArrayObject(nil, element.Float64, dstAB, 0, 2)
		dst := storage.TypedArrayData(storage.ObjectValue(dstObj))

		if got := r.StoreTypedArrayNumbers(dst, 0, srcObj, 2); got != 0 {
			t.Errorf("StoreTypedArrayNumbers(BigInt64Array) = %d, want 0", got)
		}
	})

	t.Run("PlainArrayStoresLeadingNumbers", func(t *testing.T) {
		dstAB := r.NewArrayBufferFromBytes(nil, make([]byte, 4), -1)
		dstObj := r.NewTypedArrayObject(nil, element.Uint8, dstAB, 0, 4)
		dst := storage.TypedArrayData(storage.ObjectValue(dstObj))

		bldr := r.NewArrayBuilder(4)
		bldr.Append(storage.Number(3))
		bldr.Append(storage.Number(7))
		bldr.Append(storage.Undefined)
		bldr.Append(storage.Number(9))
		arr := bldr.Array(4)
		if got := r.StoreTypedArrayNumbers(dst, 1, arr, 4); got != 2 {
			t.Errorf("StoreTypedArrayNumbers(plain array) = %d, want 2", got)
		}
		b := dst.ArrayBuffer().Bytes()
		want := []byte{0, 3, 7, 0}
		for i := range want {
			if b[i] != want[i] {
				t.Errorf("dst[%d] = %d, want %d", i, b[i], want[i])
			}
		}
	})
}

func TestArrayBufferFromNilBytes(t *testing.T) {
	r := storage.NewTestArrayRealm()
	for _, tc := range []struct {
		name string
		obj  *storage.Object
	}{
		{
			name: "Plain",
			obj:  r.NewArrayBufferFromBytes(nil, nil, -1),
		},
		{
			name: "Immutable",
			obj:  r.NewImmutableArrayBufferFromBytes(nil, nil),
		},
		{
			name: "Host",
			obj:  r.NewHostArrayBufferObject(nil, nil),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ab := storage.ArrayBufferData(storage.ObjectValue(tc.obj))
			if ab.Bytes() == nil {
				t.Error("Bytes() = nil, want non-nil empty slice")
			}
			if ab.ByteLength() != 0 {
				t.Errorf("ByteLength() = %d, want 0", ab.ByteLength())
			}
		})
	}
}
