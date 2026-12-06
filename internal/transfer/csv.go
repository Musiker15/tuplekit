// SPDX-License-Identifier: AGPL-3.0-only

// Package transfer reads and writes the formats of import and export: CSV,
// JSON and SQL. Readers and writers stream; they never hold a whole table.
//
// CSV follows RFC 4180 and keeps NULL apart from empty text: NULL is an
// empty field without quotes, empty text is "".
package transfer

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// CSVWriter writes rows as CSV.
type CSVWriter struct {
	w     *bufio.Writer
	delim rune
}

// NewCSVWriter returns a writer with the given delimiter (comma, semicolon or tab).
func NewCSVWriter(w io.Writer, delim rune) *CSVWriter {
	return &CSVWriter{w: bufio.NewWriterSize(w, 64<<10), delim: delim}
}

// Write writes one row; nil is NULL.
func (c *CSVWriter) Write(fields []*string) error {
	for i, f := range fields {
		if i > 0 {
			if _, err := c.w.WriteRune(c.delim); err != nil {
				return err
			}
		}
		if f == nil {
			continue
		}
		if err := c.field(*f); err != nil {
			return err
		}
	}
	_, err := c.w.WriteString("\r\n")
	return err
}

// WriteHeader writes the column names.
func (c *CSVWriter) WriteHeader(names []string) error {
	ptrs := make([]*string, len(names))
	for i := range names {
		ptrs[i] = &names[i]
	}
	return c.Write(ptrs)
}

func (c *CSVWriter) field(s string) error {
	quote := s == "" || strings.ContainsRune(s, c.delim) || strings.ContainsAny(s, "\"\r\n") ||
		s == `\N` || strings.TrimSpace(s) != s
	if !quote {
		_, err := c.w.WriteString(s)
		return err
	}
	if err := c.w.WriteByte('"'); err != nil {
		return err
	}
	if _, err := c.w.WriteString(strings.ReplaceAll(s, `"`, `""`)); err != nil {
		return err
	}
	return c.w.WriteByte('"')
}

// Flush writes buffered data.
func (c *CSVWriter) Flush() error { return c.w.Flush() }

// Field is a CSV field and whether it was quoted.
type Field struct {
	Value  string
	Quoted bool
}

// CSVReader reads CSV records.
type CSVReader struct {
	r     *bufio.Reader
	delim rune
	line  int // line of the record that was read last
	next  int // line where the next record starts
	// MaxField limits the length of a field in bytes.
	MaxField int
}

// NewCSVReader returns a reader with the given delimiter.
func NewCSVReader(r io.Reader, delim rune) *CSVReader {
	return &CSVReader{r: bufio.NewReaderSize(r, 64<<10), delim: delim, next: 1, MaxField: 64 << 20}
}

// Line returns the line on which the last record started.
func (c *CSVReader) Line() int { return c.line }

// ErrSyntax is a malformed CSV file.
var ErrSyntax = errors.New("malformed CSV")

// Read returns the next record, or io.EOF after the last one. A UTF-8
// byte order mark at the start is skipped.
func (c *CSVReader) Read() ([]Field, error) {
	if c.next == 1 && c.line == 0 {
		if b, err := c.r.Peek(3); err == nil && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
			_, _ = c.r.Discard(3)
		}
	}
	c.line = c.next
	var rec []Field
	var buf strings.Builder
	quoted, inQuotes, started := false, false, false
	finish := func() error {
		if !utf8.ValidString(buf.String()) {
			return fmt.Errorf("%w: line %d is not valid UTF-8", ErrSyntax, c.line)
		}
		rec = append(rec, Field{Value: buf.String(), Quoted: quoted})
		buf.Reset()
		quoted, started = false, false
		return nil
	}
	for {
		r, size, err := c.r.ReadRune()
		if err == nil && r == utf8.RuneError && size == 1 {
			return nil, fmt.Errorf("%w: line %d is not valid UTF-8", ErrSyntax, c.next)
		}
		if errors.Is(err, io.EOF) {
			if inQuotes {
				return nil, fmt.Errorf("%w: a quote opened on line %d is never closed", ErrSyntax, c.line)
			}
			if rec == nil && !started && buf.Len() == 0 {
				return nil, io.EOF
			}
			if err := finish(); err != nil {
				return nil, err
			}
			return rec, nil
		}
		if err != nil {
			return nil, err
		}
		if buf.Len() > c.MaxField {
			return nil, fmt.Errorf("%w: a field on line %d is longer than %d bytes", ErrSyntax, c.line, c.MaxField)
		}
		switch {
		case inQuotes:
			if r == '"' {
				p, err := c.r.Peek(1)
				if err == nil && p[0] == '"' {
					_, _ = c.r.Discard(1)
					buf.WriteByte('"')
					continue
				}
				inQuotes = false
				continue
			}
			if r == '\n' {
				c.next++
			}
			buf.WriteRune(r)
		case r == '"' && !started:
			inQuotes, quoted, started = true, true, true
		case r == '"':
			return nil, fmt.Errorf("%w: a quote in the middle of a field on line %d", ErrSyntax, c.line)
		case r == c.delim:
			if err := finish(); err != nil {
				return nil, err
			}
		case r == '\r':
			// CRLF or a lone CR ends the record.
			if p, err := c.r.Peek(1); err == nil && p[0] == '\n' {
				_, _ = c.r.Discard(1)
			}
			fallthrough
		case r == '\n':
			c.next++
			if err := finish(); err != nil {
				return nil, err
			}
			return rec, nil
		default:
			if quoted {
				return nil, fmt.Errorf("%w: text after a closing quote on line %d", ErrSyntax, c.line)
			}
			started = true
			buf.WriteRune(r)
		}
	}
}
