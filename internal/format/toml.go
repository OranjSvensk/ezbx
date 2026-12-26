// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ParseError is a TOML syntax or structure error, with the line it is on.
type ParseError struct {
	Line    int
	Message string
}

func (e *ParseError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Message) }

// ParseTOML reads a TOML 1.0 document into a tree (see the package comment).
func ParseTOML(data []byte) (map[string]any, error) {
	src := string(data)
	if !utf8.ValidString(src) {
		line := 1 + strings.Count(src[:firstInvalidUTF8(src)], "\n")
		return nil, &ParseError{Line: line, Message: "the file is not valid UTF-8"}
	}
	src = strings.TrimPrefix(src, "\uFEFF")
	p := &tomlParser{src: src, line: 1, root: &tnode{vals: map[string]any{}}}
	p.cur = p.root
	if err := p.document(); err != nil {
		return nil, err
	}
	return p.root.tree(), nil
}

func firstInvalidUTF8(s string) int {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return len(s)
}

// tnode is a table while the document is read. The flags carry TOML's
// rules on which tables may be defined, reopened or added to, and how.
type tnode struct {
	vals     map[string]any // *tnode, *aot, or a value
	explicit bool           // defined by a [header]
	dotted   bool           // made by a dotted key, such as a.b = 1
	inline   bool           // an inline table { ... }, which can't be added to
}

// aot is an array of tables, made by [[headers]].
type aot struct{ items []*tnode }

func (t *tnode) tree() map[string]any {
	out := make(map[string]any, len(t.vals))
	for k, v := range t.vals {
		out[k] = treeValue(v)
	}
	return out
}

func treeValue(v any) any {
	switch v := v.(type) {
	case *tnode:
		return v.tree()
	case *aot:
		out := make([]any, len(v.items))
		for i, t := range v.items {
			out[i] = t.tree()
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = treeValue(e)
		}
		return out
	}
	return v
}

type tomlParser struct {
	src  string
	pos  int
	line int
	root *tnode
	cur  *tnode
}

func (p *tomlParser) errorf(format string, args ...any) error {
	return &ParseError{Line: p.line, Message: fmt.Sprintf(format, args...)}
}

func (p *tomlParser) eof() bool { return p.pos >= len(p.src) }

func (p *tomlParser) peek() byte {
	if p.eof() {
		return 0
	}
	return p.src[p.pos]
}

func (p *tomlParser) has(prefix string) bool { return strings.HasPrefix(p.src[p.pos:], prefix) }

// next reads one character, counting lines.
func (p *tomlParser) next() rune {
	r, size := utf8.DecodeRuneInString(p.src[p.pos:])
	p.pos += size
	if r == '\n' {
		p.line++
	}
	return r
}

func (p *tomlParser) skipSpace() {
	for !p.eof() && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t') {
		p.pos++
	}
}

// newline reads a line ending (LF or CRLF), if there is one.
func (p *tomlParser) newline() bool {
	if p.has("\n") {
		p.next()
		return true
	}
	if p.has("\r\n") {
		p.pos++
		p.next()
		return true
	}
	return false
}

// comment reads a comment from # to the end of the line, if there is one.
func (p *tomlParser) comment() (bool, error) {
	if p.peek() != '#' {
		return false, nil
	}
	p.pos++
	for !p.eof() {
		if p.has("\n") || p.has("\r\n") {
			break
		}
		r := p.next()
		if isControl(r) {
			return true, p.errorf("control character %U in a comment", r)
		}
	}
	return true, nil
}

// isControl reports characters TOML forbids in comments and strings: the
// control characters other than tab.
func isControl(r rune) bool { return (r < 0x20 && r != '\t') || r == 0x7f }

// endOfLine reads optional space and a comment, then needs a line ending
// or the end of the file.
func (p *tomlParser) endOfLine() error {
	p.skipSpace()
	if _, err := p.comment(); err != nil {
		return err
	}
	if p.eof() || p.newline() {
		return nil
	}
	return p.errorf("expected the end of the line, found %q", p.rest())
}

// rest is a short piece of what comes next, for messages.
func (p *tomlParser) rest() string {
	s := p.src[p.pos:]
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	if len(s) > 20 {
		s = s[:20] + "..."
	}
	return s
}

func (p *tomlParser) document() error {
	for {
		p.skipSpace()
		if p.eof() {
			return nil
		}
		switch {
		case p.newline():
			continue
		case p.peek() == '#':
			if err := p.endOfLine(); err != nil {
				return err
			}
			continue
		case p.peek() == '[':
			if err := p.header(); err != nil {
				return err
			}
		default:
			if err := p.keyValue(p.cur); err != nil {
				return err
			}
		}
		if err := p.endOfLine(); err != nil {
			return err
		}
	}
}

// header reads [table] or [[array of tables]] and makes it current.
func (p *tomlParser) header() error {
	array := p.has("[[")
	p.pos++
	if array {
		p.pos++
	}
	keys, err := p.key()
	if err != nil {
		return err
	}
	p.skipSpace()
	closing := "]"
	if array {
		closing = "]]"
	}
	if !p.has(closing) {
		return p.errorf("expected %q after the table name, found %q", closing, p.rest())
	}
	p.pos += len(closing)

	t := p.root
	for i, k := range keys[:len(keys)-1] {
		switch v := t.vals[k].(type) {
		case nil:
			n := &tnode{vals: map[string]any{}}
			t.vals[k] = n
			t = n
		case *tnode:
			if v.inline {
				return p.errorf("%s is an inline table, which can't be added to", dottedName(keys[:i+1]))
			}
			t = v
		case *aot:
			t = v.items[len(v.items)-1]
		default:
			return p.errorf("%s is already a value, not a table", dottedName(keys[:i+1]))
		}
	}
	last := keys[len(keys)-1]
	name := dottedName(keys)
	existing := t.vals[last]
	if array {
		switch v := existing.(type) {
		case nil:
			n := &tnode{vals: map[string]any{}, explicit: true}
			t.vals[last] = &aot{items: []*tnode{n}}
			p.cur = n
		case *aot:
			n := &tnode{vals: map[string]any{}, explicit: true}
			v.items = append(v.items, n)
			p.cur = n
		default:
			return p.errorf("%s is already defined, and not as an array of tables", name)
		}
		return nil
	}
	switch v := existing.(type) {
	case nil:
		n := &tnode{vals: map[string]any{}, explicit: true}
		t.vals[last] = n
		p.cur = n
	case *tnode:
		switch {
		case v.inline:
			return p.errorf("%s is an inline table, which can't be added to", name)
		case v.explicit:
			return p.errorf("table %s is defined twice", name)
		case v.dotted:
			return p.errorf("table %s was made with dotted keys, so it can't be defined again", name)
		}
		v.explicit = true
		p.cur = v
	case *aot:
		return p.errorf("%s is an array of tables, so it can't be defined as a table", name)
	default:
		return p.errorf("%s is already a value, not a table", name)
	}
	return nil
}

// keyValue reads key = value into table t.
func (p *tomlParser) keyValue(t *tnode) error {
	keys, err := p.key()
	if err != nil {
		return err
	}
	p.skipSpace()
	if p.peek() != '=' {
		return p.errorf("expected \"=\" after the key %s, found %q", dottedName(keys), p.rest())
	}
	p.pos++
	p.skipSpace()
	v, err := p.value()
	if err != nil {
		return err
	}
	for i, k := range keys[:len(keys)-1] {
		switch n := t.vals[k].(type) {
		case nil:
			m := &tnode{vals: map[string]any{}, dotted: true, inline: t.inline}
			t.vals[k] = m
			t = m
		case *tnode:
			if !n.dotted || n.inline != t.inline {
				return p.errorf("%s is already defined, so dotted keys can't add to it", dottedName(keys[:i+1]))
			}
			t = n
		default:
			return p.errorf("%s is already defined, so dotted keys can't add to it", dottedName(keys[:i+1]))
		}
	}
	last := keys[len(keys)-1]
	switch t.vals[last].(type) {
	case nil:
	case *tnode, *aot:
		return p.errorf("%s is already a table, so it can't be given a value", dottedName(keys))
	default:
		return p.errorf("key %s is defined twice", dottedName(keys))
	}
	t.vals[last] = v
	return nil
}

// key reads a key: one or more simple keys joined by dots.
func (p *tomlParser) key() ([]string, error) {
	var keys []string
	for {
		p.skipSpace()
		var k string
		switch c := p.peek(); {
		case c == '"':
			if p.has(`"""`) {
				return nil, p.errorf("a key can't be a multi-line string")
			}
			s, err := p.basicString()
			if err != nil {
				return nil, err
			}
			k = s
		case c == '\'':
			if p.has("'''") {
				return nil, p.errorf("a key can't be a multi-line string")
			}
			s, err := p.literalString()
			if err != nil {
				return nil, err
			}
			k = s
		case isBareKeyChar(c):
			start := p.pos
			for !p.eof() && isBareKeyChar(p.src[p.pos]) {
				p.pos++
			}
			k = p.src[start:p.pos]
		default:
			if p.eof() || c == '\n' || c == '\r' {
				return nil, p.errorf("expected a key")
			}
			return nil, p.errorf("expected a key, found %q", p.rest())
		}
		keys = append(keys, k)
		p.skipSpace()
		if p.peek() != '.' {
			return keys, nil
		}
		p.pos++
	}
}

func isBareKeyChar(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// dottedName writes a key for messages, quoting the parts that need it.
func dottedName(keys []string) string {
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = quoteKey(k)
	}
	return strings.Join(parts, ".")
}

func quoteKey(k string) string {
	if k == "" {
		return `""`
	}
	for i := 0; i < len(k); i++ {
		if !isBareKeyChar(k[i]) {
			return quoteTOML(k)
		}
	}
	return k
}

func (p *tomlParser) value() (any, error) {
	if p.eof() {
		return nil, p.errorf("expected a value")
	}
	switch c := p.peek(); {
	case p.has(`"""`):
		return p.multilineBasicString()
	case c == '"':
		return p.basicString()
	case p.has("'''"):
		return p.multilineLiteralString()
	case c == '\'':
		return p.literalString()
	case c == '[':
		return p.array()
	case c == '{':
		return p.inlineTable()
	case p.has("true"):
		p.pos += 4
		return true, nil
	case p.has("false"):
		p.pos += 5
		return false, nil
	case c == '+' || c == '-' || c >= '0' && c <= '9' || c == 'i' || c == 'n':
		return p.numberOrDate()
	}
	return nil, p.errorf("expected a value, found %q", p.rest())
}

// numberOrDate reads an integer, a float, or a date and time.
func (p *tomlParser) numberOrDate() (any, error) {
	start := p.pos
	for !p.eof() {
		c := p.src[p.pos]
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '+' || c == '-' || c == '.' || c == ':' {
			p.pos++
			continue
		}
		// A date and its time may be separated by one space.
		if c == ' ' && p.pos-start == 10 && strings.Count(p.src[start:p.pos], "-") == 2 &&
			p.pos+3 < len(p.src) && isDigits(p.src[p.pos+1:p.pos+3]) && p.src[p.pos+3] == ':' {
			p.pos++
			continue
		}
		break
	}
	tok := p.src[start:p.pos]
	if v, ok, err := parseDateTime(tok); ok {
		if err != nil {
			return nil, p.errorf("%v", err)
		}
		return v, nil
	}
	if v, ok := parseInteger(tok); ok {
		return v, nil
	}
	if v, ok := parseFloat(tok); ok {
		return v, nil
	}
	return nil, p.errorf("invalid value %q", tok)
}

var (
	decimalRE = regexp.MustCompile(`^[+-]?(0|[1-9](_?[0-9])*)$`)
	hexRE     = regexp.MustCompile(`^0x[0-9A-Fa-f](_?[0-9A-Fa-f])*$`)
	octalRE   = regexp.MustCompile(`^0o[0-7](_?[0-7])*$`)
	binaryRE  = regexp.MustCompile(`^0b[01](_?[01])*$`)
	floatRE   = regexp.MustCompile(`^[+-]?(0|[1-9](_?[0-9])*)(\.[0-9](_?[0-9])*)?([eE][+-]?[0-9](_?[0-9])*)?$`)
)

func parseInteger(s string) (int64, bool) {
	base, digits := 10, s
	switch {
	case decimalRE.MatchString(s):
	case hexRE.MatchString(s):
		base, digits = 16, s[2:]
	case octalRE.MatchString(s):
		base, digits = 8, s[2:]
	case binaryRE.MatchString(s):
		base, digits = 2, s[2:]
	default:
		return 0, false
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(digits, "_", ""), base, 64)
	return n, err == nil
}

func parseFloat(s string) (float64, bool) {
	switch s {
	case "inf", "+inf":
		return math.Inf(1), true
	case "-inf":
		return math.Inf(-1), true
	case "nan", "+nan":
		return math.NaN(), true
	case "-nan":
		return math.Copysign(math.NaN(), -1), true
	}
	if !floatRE.MatchString(s) || !strings.ContainsAny(s, ".eE") {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
	return f, err == nil
}

// array reads [ value, value, ... ], which may span lines and hold comments.
func (p *tomlParser) array() ([]any, error) {
	p.pos++ // [
	out := []any{}
	for {
		if err := p.skipBlank(); err != nil {
			return nil, err
		}
		if p.peek() == ']' {
			p.pos++
			return out, nil
		}
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		if err := p.skipBlank(); err != nil {
			return nil, err
		}
		switch p.peek() {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return out, nil
		default:
			if p.eof() {
				return nil, p.errorf("the array isn't closed with \"]\"")
			}
			return nil, p.errorf("expected \",\" or \"]\" in the array, found %q", p.rest())
		}
	}
}

// skipBlank skips spaces, line endings and comments, as an array allows.
func (p *tomlParser) skipBlank() error {
	for {
		p.skipSpace()
		if p.newline() {
			continue
		}
		found, err := p.comment()
		if err != nil {
			return err
		}
		if !found {
			return nil
		}
	}
}

// inlineTable reads { key = value, ... }. Since TOML 1.1 it may span
// lines, hold comments, and end with a comma.
func (p *tomlParser) inlineTable() (*tnode, error) {
	p.pos++ // {
	t := &tnode{vals: map[string]any{}, inline: true}
	for {
		if err := p.skipBlank(); err != nil {
			return nil, err
		}
		if p.peek() == '}' {
			p.pos++
			return t, nil
		}
		if err := p.keyValue(t); err != nil {
			return nil, err
		}
		if err := p.skipBlank(); err != nil {
			return nil, err
		}
		switch p.peek() {
		case ',':
			p.pos++
		case '}':
			p.pos++
			return t, nil
		default:
			if p.eof() {
				return nil, p.errorf("the inline table isn't closed with \"}\"")
			}
			return nil, p.errorf("expected \",\" or \"}\" in the inline table, found %q", p.rest())
		}
	}
}

// basicString reads "...", with escapes.
func (p *tomlParser) basicString() (string, error) {
	p.pos++ // "
	var b strings.Builder
	for {
		if p.eof() {
			return "", p.errorf("the string isn't closed with '\"'")
		}
		r := p.next()
		switch {
		case r == '"':
			return b.String(), nil
		case r == '\\':
			if err := p.escape(&b); err != nil {
				return "", err
			}
		case r == '\n' || r == '\r':
			return "", p.errorf("a one-line string can't hold a line break")
		case isControl(r):
			return "", p.errorf("control character %U in a string", r)
		default:
			b.WriteRune(r)
		}
	}
}

// escape reads what follows a backslash in a basic string.
func (p *tomlParser) escape(b *strings.Builder) error {
	if p.eof() {
		return p.errorf("the string ends after a backslash")
	}
	r := p.next()
	switch r {
	case 'b':
		b.WriteByte('\b')
	case 't':
		b.WriteByte('\t')
	case 'n':
		b.WriteByte('\n')
	case 'f':
		b.WriteByte('\f')
	case 'r':
		b.WriteByte('\r')
	case '"':
		b.WriteByte('"')
	case '\\':
		b.WriteByte('\\')
	case 'e':
		b.WriteByte(0x1b)
	case 'x', 'u', 'U':
		n := map[rune]int{'x': 2, 'u': 4, 'U': 8}[r]
		if p.pos+n > len(p.src) {
			return p.errorf("\\%c needs %d hex digits", r, n)
		}
		hex := p.src[p.pos : p.pos+n]
		v, err := strconv.ParseUint(hex, 16, 32)
		if err != nil || strings.ContainsAny(hex, "+-") {
			return p.errorf("\\%c needs %d hex digits, found %q", r, n, hex)
		}
		if v > utf8.MaxRune || v >= 0xD800 && v <= 0xDFFF {
			return p.errorf("\\%c%s is not a Unicode scalar value", r, hex)
		}
		p.pos += n
		b.WriteRune(rune(v))
	default:
		return p.errorf("unknown escape \\%c", r)
	}
	return nil
}

// multilineBasicString reads """...""", with escapes and line breaks.
func (p *tomlParser) multilineBasicString() (string, error) {
	p.pos += 3
	p.newline() // a line break right after the opening quotes is dropped
	var b strings.Builder
	for {
		if p.eof() {
			return "", p.errorf("the multi-line string isn't closed with '\"\"\"'")
		}
		if p.has(`"""`) {
			if done, err := p.closeQuotes('"', &b); done || err != nil {
				return b.String(), err
			}
			continue
		}
		if p.has("\r\n") {
			// TOML lets a parser keep or change line endings; they are kept,
			// as ezbx's parser before this one did.
			p.pos++
			p.next()
			b.WriteString("\r\n")
			continue
		}
		r := p.next()
		switch {
		case r == '\\':
			if p.lineEndingBackslash() {
				continue
			}
			if err := p.escape(&b); err != nil {
				return "", err
			}
		case r == '\n':
			b.WriteByte('\n')
		case isControl(r):
			return "", p.errorf("control character %U in a string", r)
		default:
			b.WriteRune(r)
		}
	}
}

// lineEndingBackslash handles a backslash at the end of a line in a
// multi-line basic string: it and all space and line breaks after it are
// dropped. It reports false, reading nothing, when the backslash is an
// ordinary escape.
func (p *tomlParser) lineEndingBackslash() bool {
	i := p.pos
	for i < len(p.src) && (p.src[i] == ' ' || p.src[i] == '\t') {
		i++
	}
	if !strings.HasPrefix(p.src[i:], "\n") && !strings.HasPrefix(p.src[i:], "\r\n") {
		return false
	}
	p.pos = i
	for {
		p.skipSpace()
		if !p.newline() {
			return true
		}
	}
}

// closeQuotes handles a run of three or more quotes in a multi-line string.
// Up to two quotes may come right before the closing three.
func (p *tomlParser) closeQuotes(q byte, b *strings.Builder) (bool, error) {
	n := 0
	for p.pos+n < len(p.src) && p.src[p.pos+n] == q {
		n++
	}
	if n > 5 {
		return true, p.errorf("too many quotes in a row in a multi-line string")
	}
	for i := 0; i < n-3; i++ {
		b.WriteByte(q)
	}
	p.pos += n
	return true, nil
}

// literalString reads '...', with no escapes.
func (p *tomlParser) literalString() (string, error) {
	p.pos++ // '
	start := p.pos
	for {
		if p.eof() {
			return "", p.errorf("the string isn't closed with \"'\"")
		}
		r := p.next()
		switch {
		case r == '\'':
			return p.src[start : p.pos-1], nil
		case r == '\n' || r == '\r':
			return "", p.errorf("a one-line string can't hold a line break")
		case isControl(r):
			return "", p.errorf("control character %U in a string", r)
		}
	}
}

// multilineLiteralString reads ”'...”', with line breaks and no escapes.
func (p *tomlParser) multilineLiteralString() (string, error) {
	p.pos += 3
	p.newline()
	var b strings.Builder
	for {
		if p.eof() {
			return "", p.errorf("the multi-line string isn't closed with \"'''\"")
		}
		if p.has("'''") {
			if done, err := p.closeQuotes('\'', &b); done || err != nil {
				return b.String(), err
			}
			continue
		}
		if p.has("\r\n") {
			// TOML lets a parser keep or change line endings; they are kept,
			// as ezbx's parser before this one did.
			p.pos++
			p.next()
			b.WriteString("\r\n")
			continue
		}
		r := p.next()
		switch {
		case r == '\n':
			b.WriteByte('\n')
		case isControl(r):
			return "", p.errorf("control character %U in a string", r)
		default:
			b.WriteRune(r)
		}
	}
}
