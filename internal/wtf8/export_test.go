// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package wtf8

func (b *LimitedBuilder) TryWriteRune(r rune) bool {
	return b.tryWriteRune(r)
}

// Cap returns the capacity of the buffer's underlying byte slice.
func (b *Buffer) Cap() int {
	return cap(b.buf)
}

func (b *Buffer) WriteRepeated(s String, count int) {
	b.writeRepeated(s, count)
}

func (b *LimitedBuffer) TryWriteRune(r rune) bool {
	return b.tryWriteRune(r)
}

func (b *Builder) Grow(n int) {
	b.grow(n)
}

// Cap returns the capacity of the builder's underlying byte slice.
func (b *Builder) Cap() int {
	return b.sb.Cap()
}

func (b *Builder) WriteRune(r rune) {
	b.writeRune(r)
}
