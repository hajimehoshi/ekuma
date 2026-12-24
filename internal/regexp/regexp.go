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
	"strings"
	"unicode/utf8"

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

	// names lists the distinct group names in the order of their first group.
	names []wtf8.String

	// namedGroups maps each distinct group name to its 1-based capturing group indices.
	namedGroups map[wtf8.String][]int

	// hasDuplicateNames reports whether more than one capturing group shares a name.
	hasDuplicateNames bool

	// byteSize is the approximate compiled memory size in bytes.
	byteSize int
}

// pollSteps is the number of steps, such as parsing a character of a pattern or compiling a
// node, between two calls of the poller of [Compile] or [Validate].
const pollSteps = 1 << 16

// Compile parses a pattern with flags and compiles it using the default Unicode version.
func Compile(poller poll.Poller, pattern wtf8.String, flags Flags) (*Regexp, error) {
	return CompileVersion(poller, unicodeversion.Default(), pattern, flags)
}

// CompileVersion parses a pattern with flags and compiles it using ver.
func CompileVersion(poller poll.Poller, ver unicodeversion.Version, pattern wtf8.String, flags Flags) (*Regexp, error) {
	re, _, err := CompileWithSourceVersion(poller, ver, pattern, flags)
	return re, err
}

// CompileWithSource is like Compile and also returns the detached pattern.
func CompileWithSource(poller poll.Poller, pattern wtf8.String, flags Flags) (*Regexp, wtf8.String, error) {
	return CompileWithSourceVersion(poller, unicodeversion.Default(), pattern, flags)
}

// CompileWithSourceVersion is like CompileVersion and also returns the detached pattern.
func CompileWithSourceVersion(poller poll.Poller, ver unicodeversion.Version, pattern wtf8.String, flags Flags) (*Regexp, wtf8.String, error) {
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
		names:             tree.names,
		namedGroups:       tree.namedGroups,
		hasDuplicateNames: tree.hasDuplicateNames,
	}
	re.prog = compile(poller, ver, tree, pattern, flags)
	size := re.prog.byteSize + len(re.groupNames)*16 + len(re.names)*16
	for name, idxs := range re.namedGroups {
		if poller != nil {
			poller.Poll()
		}
		size += 32 + len(name) + len(idxs)*8
	}
	re.byteSize = size
	return re, pattern, nil
}

// Validate reports the syntax error of pattern with flags using the default Unicode version.
func Validate(poller poll.Poller, pattern, flags wtf8.String) error {
	return ValidateVersion(poller, unicodeversion.Default(), pattern, flags)
}

// ValidateVersion reports the syntax error of pattern with flags using ver.
func ValidateVersion(poller poll.Poller, ver unicodeversion.Version, pattern, flags wtf8.String) error {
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
func (re *Regexp) GroupIndices(name wtf8.String) []int {
	return re.namedGroups[name]
}
