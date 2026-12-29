// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"errors"
	"strconv"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// SyntaxError is a script that could not be parsed or compiled.
type SyntaxError struct {
	// File is the name of the script.
	File string

	// Line is the 1-based line of the error.
	Line int

	// Column is the 1-based column of the error, counted in code points, or 0 if unknown.
	Column int

	Message string
}

func (e *SyntaxError) Error() string {
	suffix := e.positionSuffix()
	msg := e.Message
	if maxMsg := limits.MaxStringLength - len(suffix); len(msg) > maxMsg {
		msg = heap.Clip(msg, maxMsg, "")
	}
	//ekuma:bounded-alloc msg clipped to maxMsg and suffix bounded by DisplayUTF8
	return "SyntaxError: " + msg + suffix
}

func (e *SyntaxError) positionSuffix() string {
	file := wtf8.DisplayUTF8(e.File)
	if e.Column > 0 {
		return " (" + file + ":" + itoa(e.Line) + ":" + itoa(e.Column) + ")"
	}
	return " (" + file + ":" + itoa(e.Line) + ")"
}

// messageWithPosition returns the message followed by the file, the line, and the column when known.
func (e *SyntaxError) messageWithPosition(poller poll.Poller) wtf8.BackedString {
	suffix := e.positionSuffix()
	msg := e.Message
	if maxMsg := limits.MaxStringLength - len(suffix); len(msg) > maxMsg {
		msg = heap.Clip(msg, maxMsg, "")
	}
	var b poll.StringBuilder
	if len(msg)+len(suffix) <= poll.Interval {
		b.Grow(poller, len(msg)+len(suffix))
	}
	b.WriteString(poller, msg)
	b.WriteString(poller, suffix)
	return wtf8.FromStringBuilder(poller, &b)
}

// throwCompileError throws a SyntaxError for err, an error of the parser or the compiler for the source file.
func (cx *ExecutionContext) throwCompileError(file string, err error) {
	if se, ok := errors.AsType[*SyntaxError](toSyntaxError(file, err)); ok {
		cx.Throw(heap.RawObjectValue(cx.newErrorBacked(ErrorKindSyntax, se.messageWithPosition(cx))))
	}
	cx.ThrowSyntaxError(err.Error())
}

func itoa(n int) string {
	return strconv.Itoa(n)
}

// Script is a Script Record.
type Script struct {
	code *heap.FuncProto
}

// ParseScript implements ParseScript for the current realm. file names the script in error
// messages. The error is a [*SyntaxError] when src is not a valid script. poller is called now and
// then during a long parse, and may stop it by panicking. While JavaScript is running, an
// interruption also stops the parse.
func (cx *ExecutionContext) ParseScript(poller poll.Poller, file string, src wtf8.String) (*Script, error) {
	return cx.parseScript(cx.parsePoll(poller), file, src)
}

// repairSourceUTF8 converts UTF-8 source text to canonical WTF-8 and detaches any oversized
// builder buffer created when repairing invalid UTF-8, so slices of the source (such as
// Function.prototype.toString) never under-report their backing buffer size.
func repairSourceUTF8(poller poll.Poller, src string) wtf8.String {
	bs := wtf8.FromValidUTF8Backed(poller, src)
	//ekuma:bounded-wtf8 FromValidUTF8Backed produces valid UTF-8
	w := wtf8.String(bs.Str)
	if !bs.IsDetached() {
		return wtf8.Clone(poller, w)
	}
	return w
}

// ParseUTF8Script is like [ExecutionContext.ParseScript] for UTF-8 source text.
func (cx *ExecutionContext) ParseUTF8Script(poller poll.Poller, file, src string) (*Script, error) {
	p := cx.parsePoll(poller)
	return cx.parseScript(p, file, repairSourceUTF8(p, src))
}

func (cx *ExecutionContext) parseScript(poller poll.Poller, file string, src wtf8.String) (*Script, error) {
	bc, err := compileScriptCode(poller, cx.unicodeVersion, file, src)
	if err != nil {
		return nil, err
	}
	return &Script{
		code: cx.link(poller, bc, &scriptOrModule{
			file:  bc.File,
			realm: cx.realm,
		}),
	}, nil
}

// NewScript binds a compiled script to the current realm and takes ownership of its bytecode.
func (cx *ExecutionContext) NewScript(code *bytecode.Func) *Script {
	return &Script{
		code: cx.link(cx.runningPoll(), code, &scriptOrModule{
			file:  code.File,
			realm: cx.realm,
		}),
	}
}

// ScriptEvaluation evaluates s and runs pending jobs. completed reports whether
// the script returned normally before the job checkpoint.
func (s *Script) ScriptEvaluation() (heap.Value, bool, error) {
	cx := executionContextOf(s.code.Realm())
	var completed bool
	value, err := cx.enter(func() heap.Value {
		v := s.CallScript()
		completed = true
		return v
	})
	return value, completed, err
}

// CallScript evaluates s from a running host function and propagates its exception.
func (s *Script) CallScript() heap.Value {
	cx := executionContextOf(s.code.Realm())
	previous := cx.enteredRealm
	cx.enteredRealm = cx.realm
	defer func() { cx.enteredRealm = previous }()
	return cx.Call(cx.newScriptFunction(s.code), heap.RawObjectValue(heap.RealmGlobalThis(&cx.realm.realmPart)))
}

// compileScriptCode parses and compiles the script src. The error is a [*SyntaxError] when src is
// not a valid script. poller, when not nil, is called now and then during a long parse or
// compilation, and may stop it by panicking.
func compileScriptCode(poller poll.Poller, ver unicodeversion.Version, file string, src wtf8.String) (*bytecode.Func, error) {
	file = wtf8.Clone(poller, file)
	prog, err := parser.ParseScript(src, parser.Options{
		Poll:              poller,
		UnicodeVersion:    ver,
		HasUnicodeVersion: true,
	})
	if err != nil {
		return nil, toSyntaxError(file, err)
	}
	bc, err := compiler.CompileScript(poller, prog, file)
	if err != nil {
		return nil, toSyntaxError(file, err)
	}
	return bc, nil
}

// UnboundScript is a script parsed for no particular agent. Any number of agents may bind it with
// [ExecutionContext.BindScript], also at the same time.
type UnboundScript struct {
	file           string
	code           *bytecode.Func
	unicodeVersion unicodeversion.Version
}

// ParseUnboundScript parses src as the source text of a script under Unicode version ver for no
// particular agent. file names the script in error messages. The error is a [*SyntaxError] when
// src is not a valid script. poller, when not nil, is called now and then during a long parse,
// and may stop it by panicking.
func ParseUnboundScript(poller poll.Poller, ver unicodeversion.Version, file, src string) (*UnboundScript, error) {
	bc, err := compileScriptCode(poller, ver, file, repairSourceUTF8(poller, src))
	if err != nil {
		return nil, err
	}
	return &UnboundScript{
		file:           bc.File,
		code:           bc,
		unicodeVersion: ver,
	}, nil
}

// UnicodeVersion returns the Unicode version used to parse u.
func (u *UnboundScript) UnicodeVersion() unicodeversion.Version {
	return u.unicodeVersion
}

// BindScript returns the script of u for the current realm, as [ExecutionContext.ParseScript] returns it for
// the source of u. It panics if u was parsed with a different Unicode version than the agent.
func (cx *ExecutionContext) BindScript(u *UnboundScript) *Script {
	if u.unicodeVersion != cx.unicodeVersion {
		panic("ekuma: BindScript: UnboundScript Unicode version " + u.unicodeVersion.String() + " does not match VM Unicode version " + cx.unicodeVersion.String())
	}
	return &Script{
		code: cx.linkShared(u.code, &scriptOrModule{
			file:  u.file,
			realm: cx.realm,
		}),
	}
}

// compileFunction compiles the function of [parser.ParseFunction]. The result is the function
// itself, or a script that evaluates to it when the function captures variables of the script.
func (cx *ExecutionContext) compileFunction(file string, params, body wtf8.String, kind parser.FunctionKind) (*bytecode.Func, error) {
	prog, err := parser.ParseFunction(params, body, kind, parser.Options{
		Poll:              cx,
		UnicodeVersion:    cx.unicodeVersion,
		HasUnicodeVersion: true,
	})
	if err != nil {
		return nil, toSyntaxError(file, err)
	}
	bc, err := compiler.CompileFunction(cx, prog, file)
	if err != nil {
		return nil, toSyntaxError(file, err)
	}
	if len(bc.Protos) == 1 && len(bc.Protos[0].Upvals) == 0 {
		return bc.Protos[0], nil
	}
	return bc, nil
}

// toSyntaxError converts an error of the parser or the compiler for the source file to a
// [*SyntaxError].
func toSyntaxError(file string, err error) error {
	if pe, ok := errors.AsType[*parser.Error](err); ok {
		return &SyntaxError{
			File:    file,
			Line:    pe.Line,
			Column:  pe.Column,
			Message: pe.Message,
		}
	}
	if ce, ok := errors.AsType[*compiler.Error](err); ok {
		return &SyntaxError{
			File:    file,
			Line:    ce.Line,
			Column:  ce.Column,
			Message: ce.Message,
		}
	}
	return err
}

// newScriptFunction returns the function that runs the script fp.
func (cx *ExecutionContext) newScriptFunction(fp *heap.FuncProto) *heap.Object {
	return heap.NewScriptFunction(heap.RealmFunctionShape(&cx.realm.realmPart), fp, nil, nil)
}
