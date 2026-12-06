// SPDX-License-Identifier: AGPL-3.0-only

package transfer

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// JSONWriter writes rows as a JSON array of objects whose values are text
// or null, in column order.
type JSONWriter struct {
	w     *bufio.Writer
	keys  [][]byte
	count int
}

// NewJSONWriter returns a writer for the given columns.
func NewJSONWriter(w io.Writer, columns []string) (*JSONWriter, error) {
	j := &JSONWriter{w: bufio.NewWriterSize(w, 64<<10)}
	for _, c := range columns {
		k, err := json.Marshal(c)
		if err != nil {
			return nil, err
		}
		j.keys = append(j.keys, k)
	}
	_, err := j.w.WriteString("[")
	return j, err
}

// Write writes one row; nil is null.
func (j *JSONWriter) Write(fields []*string) error {
	sep := "\n"
	if j.count > 0 {
		sep = ",\n"
	}
	j.count++
	if _, err := j.w.WriteString(sep + "{"); err != nil {
		return err
	}
	for i, f := range fields {
		if i > 0 {
			if err := j.w.WriteByte(','); err != nil {
				return err
			}
		}
		if _, err := j.w.Write(j.keys[i]); err != nil {
			return err
		}
		if err := j.w.WriteByte(':'); err != nil {
			return err
		}
		if f == nil {
			if _, err := j.w.WriteString("null"); err != nil {
				return err
			}
			continue
		}
		v, err := json.Marshal(*f)
		if err != nil {
			return err
		}
		if _, err := j.w.Write(v); err != nil {
			return err
		}
	}
	return j.w.WriteByte('}')
}

// Close ends the array and flushes.
func (j *JSONWriter) Close() error {
	if _, err := j.w.WriteString("\n]\n"); err != nil {
		return err
	}
	return j.w.Flush()
}

// JSONReader reads objects from a JSON array or from newline-delimited JSON.
type JSONReader struct {
	dec     *json.Decoder
	inArray bool
	started bool
	index   int
}

// NewJSONReader returns a reader for an array of objects or one object per line.
func NewJSONReader(r io.Reader) *JSONReader {
	dec := json.NewDecoder(bufio.NewReaderSize(r, 64<<10))
	dec.UseNumber()
	return &JSONReader{dec: dec}
}

// Index returns the 1-based number of the object read last.
func (j *JSONReader) Index() int { return j.index }

// ErrJSON is malformed or unexpected JSON.
var ErrJSON = errors.New("malformed JSON")

// Read returns the next object as column name to value; a JSON null is a
// nil value. Strings stay as they are; numbers and booleans become their
// text; objects and arrays become their JSON text. It returns io.EOF after
// the last object.
func (j *JSONReader) Read() (map[string]*string, error) {
	if !j.started {
		j.started = true
		tok, err := j.dec.Token()
		if err == io.EOF {
			return nil, io.EOF
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrJSON, err)
		}
		switch tok {
		case json.Delim('['):
			j.inArray = true
		case json.Delim('{'):
			// Newline-delimited JSON: this was the start of the first object.
			return j.object(true)
		default:
			return nil, fmt.Errorf("%w: expected an array or objects", ErrJSON)
		}
	}
	if j.inArray {
		if !j.dec.More() {
			if _, err := j.dec.Token(); err != nil { // the closing ]
				return nil, fmt.Errorf("%w: %w", ErrJSON, err)
			}
			if _, err := j.dec.Token(); err != io.EOF {
				return nil, fmt.Errorf("%w: data after the array", ErrJSON)
			}
			return nil, io.EOF
		}
	}
	tok, err := j.dec.Token()
	if err == io.EOF && !j.inArray {
		return nil, io.EOF
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrJSON, err)
	}
	if tok != json.Delim('{') {
		return nil, fmt.Errorf("%w: object %d is not an object", ErrJSON, j.index+1)
	}
	return j.object(false)
}

// object reads the members of an object whose opening brace was consumed.
func (j *JSONReader) object(_ bool) (map[string]*string, error) {
	j.index++
	out := map[string]*string{}
	for j.dec.More() {
		tok, err := j.dec.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: object %d: %w", ErrJSON, j.index, err)
		}
		key, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("%w: object %d has a key that is not a string", ErrJSON, j.index)
		}
		var raw json.RawMessage
		if err := j.dec.Decode(&raw); err != nil {
			return nil, fmt.Errorf("%w: object %d: %w", ErrJSON, j.index, err)
		}
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("%w: object %d has the key %q twice", ErrJSON, j.index, key)
		}
		out[key] = textOf(raw)
	}
	if _, err := j.dec.Token(); err != nil { // the closing }
		return nil, fmt.Errorf("%w: object %d: %w", ErrJSON, j.index, err)
	}
	return out, nil
}

func textOf(raw json.RawMessage) *string {
	raw = bytes.TrimSpace(raw)
	if string(raw) == "null" {
		return nil
	}
	var s string
	if len(raw) > 0 && raw[0] == '"' {
		if err := json.Unmarshal(raw, &s); err == nil {
			return &s
		}
	}
	s = string(raw)
	return &s
}
