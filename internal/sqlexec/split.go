// SPDX-License-Identifier: AGPL-3.0-only

package sqlexec

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
)

// ErrScript is a script that cannot be split into statements.
var ErrScript = errors.New("cannot read the SQL script")

// Split reads a script and calls fn with each statement and the line it
// starts on. Statements end at a semicolon outside strings, quoted names,
// comments and dollar-quoted text. Empty statements are skipped. It reads
// the input as a stream, so the script can be larger than memory; a single
// statement is limited to maxStatement bytes.
func Split(r io.Reader, syn Syntax, maxStatement int, fn func(stmt string, line int) error) error {
	return SplitIn(r, syn, maxStatement, Mode{}, fn)
}

// SplitIn splits a script for a session that starts in mode. A statement
// that sets the mode to a plain value changes how the statements after it
// are read; after any other change the default is read, and ClassifyAll
// checks each piece in every mode the session may be in.
func SplitIn(r io.Reader, syn Syntax, maxStatement int, mode Mode, fn func(stmt string, line int) error) error {
	modes := []Mode{mode}
	br := bufio.NewReaderSize(r, 64<<10)
	var cur strings.Builder
	line, start := 1, 0
	const (
		normal = iota
		quoted
		lineComment
		blockComment
		dollar
	)
	state, depth := normal, 0
	var quote rune
	backslash := false
	tag := ""
	tagEnd := 0 // length of the statement text right after the opening tag
	inExec := 0 // open MariaDB executable comments, whose content is code
	// Word tracking in the normal state, as Tokens does it: a word starts
	// with a letter or underscore; "$" inside a word is part of it.
	inWord, wordLen := false, 0
	var last, last2 rune // the runes before the current one; 0 after a string or comment
	leave := func() { inWord, wordLen, last, last2 = false, 0, 0, 0 }

	emit := func() error {
		stmt := strings.TrimSpace(cur.String())
		cur.Reset()
		s := start
		start = 0
		if stmt == "" || ClassifyAll(stmt, syn, modes).Empty {
			return nil
		}
		modes = ModesAfter(stmt, syn, modes)
		mode = modes[0]
		return fn(stmt, s)
	}
	for {
		c, _, err := br.ReadRune()
		if errors.Is(err, io.EOF) {
			switch state {
			case quoted, dollar:
				return fmt.Errorf("%w: a string or quoted name that starts on line %d is never closed", ErrScript, start)
			case blockComment:
				return fmt.Errorf("%w: a comment is never closed", ErrScript)
			}
			return emit()
		}
		if err != nil {
			return err
		}
		if c == unicode.ReplacementChar {
			return fmt.Errorf("%w: line %d is not valid UTF-8", ErrScript, line)
		}
		if cur.Len() >= maxStatement {
			return fmt.Errorf("%w: the statement on line %d is longer than %d bytes", ErrScript, start, maxStatement)
		}
		if start == 0 && !isSpace(c) && c != ';' {
			start = line
		}
		if c == '\n' {
			line++
		}
		switch state {
		case quoted:
			cur.WriteRune(c)
			switch {
			case backslash && c == '\\':
				// The next rune is escaped.
				n, _, err := br.ReadRune()
				if err == nil {
					if n == '\n' {
						line++
					}
					cur.WriteRune(n)
				}
			case c == quote:
				// A doubled quote stands for itself and keeps the string
				// open, with its escape rules, as in skipQuoted.
				if p, err := br.Peek(1); err == nil && rune(p[0]) == quote {
					_, _ = br.Discard(1)
					cur.WriteRune(quote)
					continue
				}
				state = normal
				leave()
			}
			continue
		case lineComment:
			cur.WriteRune(c)
			if c == '\n' {
				state = normal
				leave()
			}
			continue
		case blockComment:
			cur.WriteRune(c)
			if c == '*' {
				if p, err := br.Peek(1); err == nil && p[0] == '/' {
					_, _ = br.Discard(1)
					cur.WriteByte('/')
					depth--
					if depth == 0 {
						state = normal
						leave()
					}
				}
			} else if c == '/' && syn == Postgres {
				if p, err := br.Peek(1); err == nil && p[0] == '*' {
					_, _ = br.Discard(1)
					cur.WriteByte('*')
					depth++
				}
			}
			continue
		case dollar:
			cur.WriteRune(c)
			// The closing tag must not overlap the opening one, as in $$$$.
			if c == '$' && cur.Len()-len(tag) >= tagEnd && strings.HasSuffix(cur.String(), tag) {
				state = normal
				leave()
			}
			continue
		}
		// Normal state.
		switch {
		case c == ';':
			if err := emit(); err != nil {
				return err
			}
			leave()
			continue
		case c == '[' && syn == MariaDB && mode.Brackets:
			state, quote, backslash = quoted, ']', false
		case c == '\'' || c == '"' || (c == '`' && syn == MariaDB):
			state, quote = quoted, c
			switch {
			case syn == MariaDB && c == '\'':
				backslash = !mode.NoBackslashEscapes
			case syn == MariaDB && c == '"':
				backslash = !mode.NoBackslashEscapes && !mode.AnsiQuotes
			default:
				backslash = syn == Postgres && c == '\'' && mode.BackslashStrings
			}
			if syn == Postgres && c == '\'' && (last == 'E' || last == 'e') && !isWordPart(last2) {
				backslash = true // E'...' escape string
			}
		case c == '-':
			// MariaDB needs a space or a control character after "--", as in Tokens.
			if p, _ := br.Peek(2); len(p) >= 1 && p[0] == '-' &&
				(syn == Postgres || len(p) == 1 || p[1] <= ' ' || p[1] == 0x7f) {
				state = lineComment
			}
		case c == '#' && syn == MariaDB:
			state = lineComment
		case c == '*' && inExec > 0:
			if p, err := br.Peek(1); err == nil && p[0] == '/' {
				// The end of an executable comment.
				_, _ = br.Discard(1)
				cur.WriteString("*/")
				inExec--
				leave()
				continue
			}
		case c == '/' && syn == MariaDB && peekExec(br):
			// /*!50110 ... */ and /*M!100100 ... */ run as code, as in Tokens.
			_, _ = br.Discard(1)
			cur.WriteString("/*")
			inExec++
			leave()
			continue
		case c == '/':
			if p, err := br.Peek(1); err == nil && p[0] == '*' {
				_, _ = br.Discard(1)
				cur.WriteString("/*")
				state, depth = blockComment, 1
				continue
			}
		case c == '$' && syn == Postgres && !inWord:
			// $tag$ or $$ starts dollar quoting; $1 is a parameter.
			cur.WriteRune(c)
			var t strings.Builder
			t.WriteRune('$')
			for {
				// Whole runes, so a tag such as $ä$ stays one tag.
				r, _, err := br.ReadRune()
				if err != nil {
					break
				}
				if r == '$' {
					t.WriteRune('$')
					cur.WriteRune('$')
					tag, state, tagEnd = t.String(), dollar, cur.Len()
					break
				}
				if r == unicode.ReplacementChar || !isWordStart(r) && (t.Len() <= 1 || !isDigit(r)) {
					_ = br.UnreadRune()
					break
				}
				t.WriteRune(r)
				cur.WriteRune(r)
			}
			if state == normal {
				leave()
			}
			continue
		}
		cur.WriteRune(c)
		switch {
		case inWord && isWordPart(c):
			wordLen++
		case isWordStart(c):
			inWord, wordLen = true, 1
		default:
			inWord, wordLen = false, 0
		}
		last2, last = last, c
	}
}

// peekExec reports whether the reader continues with "*!" or "*M!", the
// rest of the start of a MariaDB executable comment.
func peekExec(br *bufio.Reader) bool {
	p, _ := br.Peek(3)
	return len(p) >= 2 && p[0] == '*' && (p[1] == '!' || (len(p) == 3 && p[1] == 'M' && p[2] == '!'))
}
