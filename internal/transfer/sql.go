// SPDX-License-Identifier: AGPL-3.0-only

package transfer

import (
	"bufio"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// Literal quotes text as a string literal for the engine. PostgreSQL gets an
// escape string (E'...') and MariaDB a string with backslashes doubled, so neither
// standard_conforming_strings nor NO_BACKSLASH_ESCAPES can end it early.
func Literal(engine driver.Engine, s string) (string, error) {
	if strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
		return "", errors.New("the text contains a NUL character or invalid UTF-8")
	}
	esc := strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `'`, `''`)
	if engine == driver.Postgres {
		return "E'" + esc + "'", nil
	}
	return "'" + esc + "'", nil
}

// SQLWriter writes rows as INSERT statements for the same table.
type SQLWriter struct {
	w       *bufio.Writer
	engine  driver.Engine
	prefix  string
	columns []driver.Column
}

// NewSQLWriter returns a writer; table and quotedColumns are already quoted.
func NewSQLWriter(w io.Writer, engine driver.Engine, table string, columns []driver.Column, quotedColumns []string) *SQLWriter {
	return &SQLWriter{w: bufio.NewWriterSize(w, 64<<10), engine: engine, columns: columns,
		prefix: "INSERT INTO " + table + " (" + strings.Join(quotedColumns, ", ") + ") VALUES ("}
}

// Comment writes a comment line; line breaks in text are replaced.
func (s *SQLWriter) Comment(text string) error {
	_, err := s.w.WriteString("-- " + strings.NewReplacer("\r", " ", "\n", " ").Replace(text) + "\n")
	return err
}

// Write writes one row as an INSERT; nil is NULL. Binary values arrive as
// the engine prints them (\x... or 0x...).
func (s *SQLWriter) Write(fields []*string) error {
	if _, err := s.w.WriteString(s.prefix); err != nil {
		return err
	}
	for i, f := range fields {
		if i > 0 {
			if _, err := s.w.WriteString(", "); err != nil {
				return err
			}
		}
		v, err := s.value(i, f)
		if err != nil {
			return err
		}
		if _, err := s.w.WriteString(v); err != nil {
			return err
		}
	}
	_, err := s.w.WriteString(");\n")
	return err
}

func (s *SQLWriter) value(i int, f *string) (string, error) {
	if f == nil {
		return "NULL", nil
	}
	if s.columns[i].Kind == driver.KindBinary && s.engine == driver.MariaDB {
		h := strings.TrimPrefix(*f, "0x")
		if _, err := hex.DecodeString(h); err != nil {
			return "", errors.New("binary value is not hex")
		}
		return "X'" + h + "'", nil
	}
	return Literal(s.engine, *f)
}

// Flush writes buffered data.
func (s *SQLWriter) Flush() error { return s.w.Flush() }
