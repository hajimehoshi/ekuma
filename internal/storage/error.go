// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"cmp"
	"strconv"
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

type errorKind uint8

const (
	errorKindUncaught errorKind = iota
	errorKindWTF8
	errorKindErrorData
	errorKindString
	errorKindPrimitive
)

// Error is a JavaScript exception that reached Go.
type Error struct {
	// Value is the thrown value.
	Value Value

	kind  errorKind
	raw   wtf8.String
	data  *ErrorData
	goErr error
	once  sync.Once
	msg   string
}

func (e *Error) Error() string {
	e.once.Do(func() {
		switch e.kind {
		case errorKindWTF8:
			e.msg = wtf8.ToClonedValidUTF8(nil, e.raw)
		case errorKindErrorData:
			e.msg = wtf8.ToClonedValidUTF8(nil, e.data.stackStringUnpolled())
		case errorKindString:
			e.msg = "uncaught " + wtf8.DisplayUTF8(e.raw)
		case errorKindPrimitive:
			e.msg = "uncaught " + DisplayString(e.Value)
		default:
			e.msg = "uncaught exception"
		}
	})
	return e.msg
}

// GoError returns the Go error that the thrown value was made from, or nil when it was not.
func (e *Error) GoError() error {
	return e.goErr
}

// ErrorOf returns the Go error for the thrown value v.
func (sp *Space) ErrorOf(v Value) *Error {
	e := &Error{
		Value: v,
	}
	switch {
	case v.IsObject():
		d, hasData := errorData(v)
		if hasData {
			e.goErr = d.goErr
		}
		if s, ok := DiagnosticDataProperty(v.o, sp.Key(KeyStack)); ok && s.IsString() {
			e.kind = errorKindWTF8
			e.raw = s.ReadString()
		} else if hasData {
			e.kind = errorKindErrorData
			e.data = d
		} else if s, ok := DiagnosticDataProperty(v.o, sp.Key(KeyMessage)); ok && s.IsString() {
			e.kind = errorKindWTF8
			e.raw = s.ReadString()
		}
	case v.IsString():
		e.kind = errorKindString
		e.raw = v.ReadString()
	default:
		e.kind = errorKindPrimitive
	}
	return e
}

// ErrorData is the internal state of an error object that has a recorded stack trace.
type ErrorData struct {
	mu    sync.Mutex
	stack wtf8.String

	// pending is set until stack is formatted from name, msg and calls.
	pending bool

	// name and msg begin the stack trace, and calls are its lines.
	name  wtf8.String
	msg   wtf8.String
	calls []StackCall

	// goErr is the Go error that the error object was made from, or nil.
	goErr error
}

// NewErrorData returns a pending ErrorData with the given name and message.
func NewErrorData(name, msg wtf8.String) *ErrorData {
	return &ErrorData{
		pending: true,
		name:    name,
		msg:     msg,
	}
}

func (d *ErrorData) SetGoErr(err error)         { d.goErr = err }
func (d *ErrorData) SetCalls(calls []StackCall) { d.calls = calls }

// IsError reports whether v is an object with an [[ErrorData]] internal slot.
func IsError(v Value) bool {
	return v.IsObject() && v.o.class == ClassError
}

func (d *ErrorData) stackString(r *RealmPart) wtf8.String {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pending {
		var poller poll.Poller
		if r != nil {
			poller = r
		}
		d.stack = formatStack(poller, d.name, d.msg, d.calls, limits.MaxStringLength)
		d.pending = false
		d.name, d.msg, d.calls = "", "", nil
	}
	return d.stack
}

func (d *ErrorData) stackStringUnpolled() wtf8.String {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pending {
		d.stack = formatStack(nil, d.name, d.msg, d.calls, limits.MaxStringLength)
		d.pending = false
		d.name, d.msg, d.calls = "", "", nil
	}
	return d.stack
}

// errorData returns the ErrorData internal state of v when v is an error object with one.
func errorData(v Value) (*ErrorData, bool) {
	if !IsError(v) {
		return nil, false
	}
	d, ok := v.o.ExtState().(*ErrorData)
	return d, ok
}

// ErrorStack returns the stack trace that agent.RecordStack recorded for the error object v,
// polling r during long source position scans.
func (r *RealmPart) ErrorStack(v Value) (wtf8.String, bool) {
	if !IsError(v) {
		return "", false
	}
	d, ok := v.o.ExtState().(*ErrorData)
	if !ok {
		return "", false
	}
	return d.stackString(r), true
}

// GoError returns the Go error that v was made from by ExecutionContext.NewGoError, or nil when it was not.
func GoError(v Value) error {
	if !IsError(v) {
		return nil
	}
	if d, ok := v.o.ExtState().(*ErrorData); ok {
		return d.goErr
	}
	return nil
}

// StackCall is a line of a stack trace.
type StackCall struct {
	// File is the source file name for a script frame, or empty.
	File string

	// Name is the name of the function.
	Name wtf8.String

	// Recv is the type name of the receiver of a method call, or empty.
	Recv wtf8.String

	// Line and Column are the 1-based source line and code-point column, or zero when unknown.
	Line   int
	Column int

	// IsScript reports whether the frame is a JavaScript function rather than a native function.
	IsScript bool

	IsNew bool
}

const stackFramePrefix = "\n    at "

// Fields are separated by ASCII, so surrogate pairs cannot span them.
// Keep the clipped slices until the exact output size is known.
type stackText struct {
	parts     []string
	remaining int
}

func (b *stackText) add(s string) {
	if b.remaining == 0 {
		return
	}
	if len(s) >= b.remaining {
		s = Clip(s, b.remaining, "")
		b.remaining = 0
	} else {
		b.remaining -= len(s)
	}
	b.parts = append(b.parts, s)
}

func formatStack(poller poll.Poller, name, msg wtf8.String, calls []StackCall, limit int) wtf8.String {
	var parts [16]string
	b := stackText{
		parts:     parts[:0],
		remaining: limit,
	}
	b.add(string(name))
	if msg != "" {
		b.add(": ")
		b.add(string(msg))
	}
	var pacer poll.Pacer
	for i := range calls {
		pacer.Step(poller)
		if b.remaining == 0 {
			break
		}
		calls[i].write(poller, &b)
	}
	var size int
	for _, part := range b.parts {
		pacer.Step(poller)
		size += len(part)
	}
	var out strings.Builder
	out.Grow(size)
	for _, part := range b.parts {
		pacer.Step(poller)
		for poller != nil && len(part) > poll.Interval {
			out.WriteString(part[:poll.Interval])
			part = part[poll.Interval:]
			poller.Poll()
		}
		out.WriteString(part)
	}
	return wtf8.String(out.String())
}

// maxFrameName is the length in bytes up to which a stack trace shows a name.
const maxFrameName = 1 << 10

// ClipFrameName returns a detached copy of s clipped to the maximum stack frame name length.
func ClipFrameName(poller poll.Poller, s wtf8.String) wtf8.String {
	if len(s) == 0 {
		return ""
	}
	if len(s) > maxFrameName {
		return Clip(s, maxFrameName, "...")
	}
	return wtf8.Clone(poller, s)
}

// writeHeader writes the frame prefix and function name to b. It returns whether a file
// location follows and whether it must be closed with ')'.
func (c *StackCall) writeHeader(b *stackText) (more, parens bool) {
	b.add(stackFramePrefix)
	name := Clip(c.Name, maxFrameName, "...")
	switch {
	case c.IsNew:
		b.add("new ")
		name = cmp.Or(name, "<anonymous>")
	case c.Recv != "":
		b.add(string(Clip(c.Recv, maxFrameName, "...")))
		b.add(".")
		name = cmp.Or(name, "<anonymous>")
	}
	if name != "" {
		b.add(string(name))
		if c.IsScript && c.File == "" {
			return false, false
		}
		b.add(" (")
		return true, true
	}
	return true, false
}

// writeLocation finishes writing a stack frame line using the computed source position.
func writeLocation(poller poll.Poller, b *stackText, file string, line, column int, parens bool) {
	if file != "" {
		prefix := Clip(file, b.remaining, "")
		b.add(string(wtf8.FromValidUTF8(poller, prefix)))
		if len(prefix) < len(file) {
			b.remaining = 0
			return
		}
		if line > 0 {
			b.add(":")
			b.add(strconv.Itoa(line))
			b.add(":")
			b.add(strconv.Itoa(column))
		}
	} else {
		b.add("<anonymous>")
	}
	if parens {
		b.add(")")
	}
}

func (c *StackCall) write(poller poll.Poller, b *stackText) {
	more, parens := c.writeHeader(b)
	if !more || b.remaining == 0 {
		return
	}
	if c.IsScript && c.File != "" {
		writeLocation(poller, b, c.File, c.Line, c.Column, parens)
		return
	}
	writeLocation(poller, b, "", 0, 0, parens)
}
