// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package regexp implements ECMAScript regular expressions.
//
// Patterns and subjects are JavaScript strings held as Go strings in WTF-8
// (see package wtf8). Every index that the package takes or returns is a UTF-16 code unit
// index, so the results are those that the specification describes for UTF-16 strings.
package regexp

import (
	"errors"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Flags is a set of regular expression flags.
type Flags uint16

const (
	FlagHasIndices  Flags = 1 << iota // d
	FlagGlobal                        // g
	FlagIgnoreCase                    // i
	FlagMultiline                     // m
	FlagDotAll                        // s
	FlagUnicode                       // u
	FlagUnicodeSets                   // v
	FlagSticky                        // y
)

// flagLetters lists the flag letters in the order of the bits of [Flags].
const flagLetters = "dgimsuvy"

// errSyntax is the error that every syntax error of a pattern or of flags matches with [errors.Is].
var errSyntax = errors.New("regexp: syntax error")

// syntaxError is a syntax error in a pattern or in flags.
type syntaxError struct {
	msg string
}

func (e *syntaxError) Error() string {
	//ekuma:bounded-alloc diagnostic syntax error message with clipped input
	return "invalid regular expression: " + e.msg
}

// Is reports whether target is [errSyntax].
func (e *syntaxError) Is(target error) bool {
	return target == errSyntax
}

// ParseFlags parses the flags of a regular expression literal or of the RegExp constructor.
func ParseFlags(s wtf8.String) (Flags, error) {
	var f Flags
	//ekuma:bounded-loop rejects invalid or duplicate flags from the 8-letter flag set (at most 8 iterations)
	for i := 0; i < len(s); i++ {
		j := strings.IndexByte(flagLetters, s[i])
		if j < 0 || f&(1<<j) != 0 {
			return 0, &syntaxError{msg: "invalid flags '" + wtf8.DisplayUTF8(s) + "'"}
		}
		f |= 1 << j
	}
	if f&FlagUnicode != 0 && f&FlagUnicodeSets != 0 {
		return 0, &syntaxError{msg: "invalid flags '" + wtf8.DisplayUTF8(s) + "'"}
	}
	return f, nil
}

// String returns the flags as letters in the canonical order.
func (f Flags) String() string {
	var b [len(flagLetters)]byte
	n := 0
	for i := range len(flagLetters) {
		if f&(1<<i) != 0 {
			b[n] = flagLetters[i]
			n++
		}
	}
	return string(b[:n])
}

// Regexp is a compiled regular expression. It is immutable and may be used by several
// goroutines at once, each with its own [Matcher].
type Regexp struct {
	prog  *program
	flags Flags

	// groupCount is the number of capturing groups, without the whole match.
	groupCount int

	// groupNames maps each capturing group index from 1 to its name, or "".
	groupNames []wtf8.String

	// groupNameIDs maps each capturing group index from 1 to its index in names, or -1.
	groupNameIDs []int

	// names lists the distinct group names in the order of their first group.
	names []wtf8.String

	// namedGroupIDs maps each distinct group name to its index in names and namedGroupIndices.
	namedGroupIDs poll.StringMap[wtf8.String, int]

	// namedGroupIndices maps each name ID to its 1-based capturing group indices.
	namedGroupIndices [][]int

	// maxNamedGroupLen is the maximum byte length of any distinct group name.
	maxNamedGroupLen int

	// hasDuplicateNames reports whether more than one capturing group shares a name.
	hasDuplicateNames bool

	// byteSize is the approximate compiled memory size in bytes.
	byteSize int
}

// pollSteps is the number of steps, such as parsing a character of a pattern or compiling a
// node, between two calls of the poller of [Compile] or [Validate].
const pollSteps = 1 << 16

// Compile parses a pattern with flags and compiles it using ver.
func Compile(poller poll.Poller, ver unicodeversion.Version, pattern wtf8.String, flags Flags) (*Regexp, error) {
	re, _, err := CompileWithSource(poller, ver, pattern, flags)
	return re, err
}

// CompileWithSource is like [Compile] and also returns the detached pattern.
func CompileWithSource(poller poll.Poller, ver unicodeversion.Version, pattern wtf8.String, flags Flags) (*Regexp, wtf8.String, error) {
	tree, err := parse(poller, ver, pattern, flags)
	if err != nil {
		return nil, "", err
	}
	// The compiled literal prefix can share the detached pattern.
	pattern = wtf8.Clone(poller, pattern)
	re := &Regexp{
		flags:             flags,
		groupCount:        tree.groupCount,
		groupNames:        tree.groupNames,
		groupNameIDs:      tree.groupNameIDs,
		names:             tree.names,
		namedGroupIDs:     tree.namedGroupIDs,
		namedGroupIndices: tree.namedGroupIndices,
		hasDuplicateNames: tree.hasDuplicateNames,
	}
	re.prog = compile(poller, ver, tree, pattern, flags)
	size := int64(re.prog.byteSize)
	size = addByteSize(size, int64(len(re.groupNames))*16)
	size = addByteSize(size, int64(len(re.groupNameIDs))*8)
	size = addByteSize(size, int64(len(re.names))*16)
	maxNamedGroupLen := 0
	var pacer poll.Pacer
	for id, name := range re.names {
		pacer.Step(poller)
		if len(name) > maxNamedGroupLen {
			maxNamedGroupLen = len(name)
		}
		idxs := re.namedGroupIndices[id]
		size = addByteSize(size, 32+int64(len(name))+int64(len(idxs))*8)
	}
	pacer.Flush(poller)
	re.maxNamedGroupLen = maxNamedGroupLen
	re.byteSize = limits.ClampInt(size, 0, math.MaxInt)
	return re, pattern, nil
}

// Validate reports the syntax error of pattern with flags using ver.
func Validate(poller poll.Poller, ver unicodeversion.Version, pattern, flags wtf8.String) error {
	f, err := ParseFlags(flags)
	if err != nil {
		return err
	}
	return validate(poller, ver, pattern, f)
}

// Flags returns the flags that re was compiled with.
func (re *Regexp) Flags() Flags {
	return re.flags
}

// ByteSize returns the approximate memory size of the compiled regular expression in bytes.
func (re *Regexp) ByteSize() int {
	return re.byteSize
}

// WholeLiteral returns the nonempty text of an unanchored literal pattern with no lone surrogates.
func (re *Regexp) WholeLiteral() (wtf8.String, bool) {
	p := re.prog
	//ekuma:bounded-stdlib checks UTF-8 validity of compiled regexp literal
	if !p.whole || p.anchored || (!p.plainASCII && !utf8.ValidString(string(p.prefix))) {
		return "", false
	}
	return p.prefix, true
}

// GroupCount returns the number of capturing groups of re, not counting the whole match.
func (re *Regexp) GroupCount() int {
	return re.groupCount
}

// GroupName returns the name of the capturing group i, which is from 1 to [Regexp.GroupCount], or
// "".
func (re *Regexp) GroupName(i int) wtf8.String {
	return re.groupNames[i]
}

// GroupNameID returns the index into [Regexp.Names] of capturing group i, or -1 when unnamed.
func (re *Regexp) GroupNameID(i int) int {
	if len(re.groupNameIDs) == 0 {
		return -1
	}
	return re.groupNameIDs[i]
}

// Names returns the distinct group names of re in the order of their first appearance.
// The caller must not modify the result.
func (re *Regexp) Names() []wtf8.String {
	return re.names
}

// HasDuplicateNames reports whether re has more than one capturing group with the same name.
func (re *Regexp) HasDuplicateNames() bool {
	return re.hasDuplicateNames
}

// GroupIndices returns the 1-based capturing group indices with the given name, or nil if none.
// The caller must not modify the result.
func (re *Regexp) GroupIndices(poller poll.Poller, name wtf8.String) []int {
	if len(re.names) == 0 || len(name) > re.maxNamedGroupLen {
		return nil
	}
	var pacer poll.Pacer
	id, ok := re.namedGroupIDs.Get(poller, &pacer, name)
	pacer.Flush(poller)
	if !ok {
		return nil
	}
	return re.namedGroupIndices[id]
}
