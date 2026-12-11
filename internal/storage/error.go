// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"cmp"
	"strconv"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Error is a JavaScript exception that reached Go.
type Error struct {
	// Value is the thrown value.
	Value Value

	msg string
}

func (e *Error) Error() string {
	return e.msg
}

// ErrorOf returns the Go error for the thrown value v.
func (sp *Space) ErrorOf(v Value) *Error {
	var msg string
	if v.IsObject() {
		if s, ok := DiagnosticDataProperty(v.o, sp.Key(KeyStack)); ok && s.IsString() {
			msg = wtf8.ToValidUTF8Poll(s.Str(), nil)
		} else if s, ok := ErrorStack(v); ok {
			msg = wtf8.ToValidUTF8Poll(s, nil)
		} else if s, ok := DiagnosticDataProperty(v.o, sp.Key(KeyMessage)); ok && s.IsString() {
			msg = wtf8.ToValidUTF8Poll(s.Str(), nil)
		} else {
			msg = "uncaught exception"
		}
	} else {
		msg = "uncaught " + DisplayString(v)
	}
	return &Error{
		Value: v,
		msg:   msg,
	}
}

// ErrorData is the internal state of an error object that has a recorded stack trace.
type ErrorData struct {
	stack wtf8.String

	// pending is set until stack is formatted from name, msg and calls.
	pending bool

	// name in WTF-8 and msg in UTF-8 begin the stack trace, and calls are its lines.
	name  wtf8.String
	msg   string
	calls []StackCall

	// goErr is the Go error that the error object was made from, or nil.
	goErr error
}

// NewErrorData returns a pending ErrorData with the given name and message.
func NewErrorData(name wtf8.String, msg string) *ErrorData {
	return &ErrorData{
		pending: true,
		name:    name,
		msg:     msg,
	}
}

func (d *ErrorData) SetName(name wtf8.String)   { d.name = name }
func (d *ErrorData) SetGoErr(err error)         { d.goErr = err }
func (d *ErrorData) Calls() []StackCall         { return d.calls }
func (d *ErrorData) SetCalls(calls []StackCall) { d.calls = calls }

// IsError reports whether v is an object with an [[ErrorData]] internal slot.
func IsError(v Value) bool {
	return v.IsObject() && v.o.class == ClassError
}

// ErrorStack returns the stack trace that agent.RecordStack recorded for the error object v.
// It reports false when v has no [[ErrorData]] internal slot or no recorded stack trace.
func ErrorStack(v Value) (wtf8.String, bool) {
	if !IsError(v) {
		return "", false
	}
	d, ok := v.o.ExtState().(*ErrorData)
	if !ok {
		return "", false
	}
	if d.pending {
		d.stack = formatStackUnpolled(d.name, d.msg, d.calls)
		d.pending = false
		d.name, d.msg, d.calls = "", "", nil
	}
	return d.stack, true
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
	if d.pending {
		d.stack = formatStack(d.name, d.msg, d.calls, r)
		d.pending = false
		d.name, d.msg, d.calls = "", "", nil
	}
	return d.stack, true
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
	// Fp is the function that runs, or nil for a native function.
	Fp *FuncProto

	// Name is the name of the function.
	Name wtf8.String

	// Recv is the type name of the receiver of a method call, or empty.
	Recv wtf8.String

	// Pc is past the instruction of Fp that is running.
	Pc int

	IsNew bool
}

const stackFramePrefix = "\n    at "

// formatStack returns a stack trace starting with the WTF-8 name and UTF-8 message,
// followed by one line per call, polling r during long conversions and source scans.
func formatStack(name wtf8.String, msg string, calls []StackCall, r *RealmPart) wtf8.String {
	// ASCII punctuation separates the WTF-8 fields, so surrogate pairs cannot span writes.
	var b strings.Builder
	b.Grow(len(calls) * len(stackFramePrefix))
	b.WriteString(string(name))
	if msg != "" {
		b.WriteString(": ")
		b.WriteString(string(wtf8.FromValidUTF8Poll(msg, r.Poll)))
	}
	for i := range calls {
		calls[i].write(&b, r)
	}
	return Clip(wtf8.String(b.String()), MaxStringLength, "")
}

// formatStackUnpolled is formatStack without polling for context-free error formatting.
func formatStackUnpolled(name wtf8.String, msg string, calls []StackCall) wtf8.String {
	var b strings.Builder
	b.Grow(len(calls) * len(stackFramePrefix))
	b.WriteString(string(name))
	if msg != "" {
		b.WriteString(": ")
		b.WriteString(string(wtf8.FromValidUTF8(msg)))
	}
	for i := range calls {
		calls[i].writeUnpolled(&b)
	}
	return Clip(wtf8.String(b.String()), MaxStringLength, "")
}

// maxFrameName is the length in bytes up to which a stack trace shows a name.
const maxFrameName = 1 << 10

// writeHeader writes the frame prefix and function name to b. It returns whether a file
// location follows and whether it must be closed with ')'.
func (c *StackCall) writeHeader(b *strings.Builder) (more, parens bool) {
	b.WriteString(stackFramePrefix)
	name := Clip(c.Name, maxFrameName, "...")
	switch {
	case c.IsNew:
		b.WriteString("new ")
		name = cmp.Or(name, "<anonymous>")
	case c.Recv != "":
		b.WriteString(string(Clip(c.Recv, maxFrameName, "...")))
		b.WriteByte('.')
		name = cmp.Or(name, "<anonymous>")
	}
	if name != "" {
		b.WriteString(string(name))
		if c.Fp != nil && c.Fp.File == "" {
			return false, false
		}
		b.WriteString(" (")
		return true, true
	}
	return true, false
}

// writeLocation finishes writing a stack frame line using the computed source position.
func writeLocation(b *strings.Builder, file string, line, column int, parens bool) {
	if file != "" {
		b.WriteString(string(wtf8.FromValidUTF8(file)))
		if line > 0 {
			b.WriteByte(':')
			b.WriteString(strconv.Itoa(line))
			b.WriteByte(':')
			b.WriteString(strconv.Itoa(column))
		}
	} else {
		b.WriteString("<anonymous>")
	}
	if parens {
		b.WriteByte(')')
	}
}

// write writes the line of the stack trace for c to b, polling r during source position scans.
func (c *StackCall) write(b *strings.Builder, r *RealmPart) {
	more, parens := c.writeHeader(b)
	if !more {
		return
	}
	if fp := c.Fp; fp != nil && fp.File != "" {
		line, column := fp.PositionPoll(max(c.Pc-1, 0), r.Poll)
		writeLocation(b, fp.File, line, column, parens)
		return
	}
	writeLocation(b, "", 0, 0, parens)
}

// writeUnpolled writes the line of the stack trace for c to b without polling.
func (c *StackCall) writeUnpolled(b *strings.Builder) {
	more, parens := c.writeHeader(b)
	if !more {
		return
	}
	if fp := c.Fp; fp != nil && fp.File != "" {
		line, column := fp.PositionPoll(max(c.Pc-1, 0), nil)
		writeLocation(b, fp.File, line, column, parens)
		return
	}
	writeLocation(b, "", 0, 0, parens)
}
