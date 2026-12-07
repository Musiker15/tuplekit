// SPDX-License-Identifier: AGPL-3.0-only

// Package backup runs logical backups and restores of PostgreSQL and
// MariaDB databases with the servers' dump programs, stores the dumps
// encrypted and schedules them.
package backup

import (
	"bufio"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

// A backup file is encrypted in chunks (the STREAM construction): a header
// with a magic word and a random nonce prefix, then chunks of at most
// chunkSize bytes, each sealed with XChaCha20-Poly1305. The nonce of a chunk
// is the prefix, the chunk's number and a flag for the last chunk, so
// chunks cannot be reordered, dropped or cut off unnoticed. Every file has
// its own random key, which the store keeps encrypted with the master key.
const (
	magic       = "TKBK1\n"
	chunkSize   = 64 << 10
	prefixSize  = chacha20poly1305.NonceSizeX - 9
	sealedChunk = chunkSize + chacha20poly1305.Overhead
)

// ErrDamaged means the file was changed, cut off or belongs to another key.
var ErrDamaged = errors.New("the backup file is damaged or belongs to another key")

// PlainSize returns the size of the content of an encrypted file of size
// bytes, so a download can announce its length and a cut file shows up as
// an incomplete download.
func PlainSize(size int64) int64 {
	body := size - int64(len(magic)+prefixSize)
	if body <= 0 {
		return 0
	}
	chunks := (body + sealedChunk - 1) / sealedChunk
	return body - chunks*chacha20poly1305.Overhead
}

// NewKey returns a random key for one backup file.
func NewKey() ([]byte, error) {
	key := make([]byte, chacha20poly1305.KeySize)
	_, err := rand.Read(key)
	return key, err
}

func nonce(prefix []byte, counter uint64, last bool) []byte {
	n := make([]byte, chacha20poly1305.NonceSizeX)
	copy(n, prefix)
	binary.BigEndian.PutUint64(n[prefixSize:], counter)
	if last {
		n[len(n)-1] = 1
	}
	return n
}

// encryptWriter seals what is written to it chunk by chunk.
type encryptWriter struct {
	w    io.Writer
	aead interface {
		Seal(dst, nonce, plain, ad []byte) []byte
	}
	prefix  []byte
	buf     []byte
	counter uint64
	closed  bool
}

// Encrypt returns a writer that writes the encrypted form of everything
// written to it to w. Close must be called to write the last chunk.
func Encrypt(w io.Writer, key []byte) (io.WriteCloser, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	prefix := make([]byte, prefixSize)
	if _, err := rand.Read(prefix); err != nil {
		return nil, err
	}
	if _, err := io.WriteString(w, magic); err != nil {
		return nil, err
	}
	if _, err := w.Write(prefix); err != nil {
		return nil, err
	}
	return &encryptWriter{w: w, aead: aead, prefix: prefix, buf: make([]byte, 0, chunkSize)}, nil
}

func (e *encryptWriter) Write(p []byte) (int, error) {
	if e.closed {
		return 0, errors.New("write after close")
	}
	n := len(p)
	for len(p) > 0 {
		// A full buffer is sealed only when more data follows, so the last
		// chunk always carries the flag, even if it is full.
		if len(e.buf) == chunkSize {
			if err := e.flush(false); err != nil {
				return n - len(p), err
			}
		}
		k := copy(e.buf[len(e.buf):chunkSize], p)
		e.buf = e.buf[:len(e.buf)+k]
		p = p[k:]
	}
	return n, nil
}

func (e *encryptWriter) flush(last bool) error {
	sealed := e.aead.Seal(nil, nonce(e.prefix, e.counter, last), e.buf, nil)
	e.counter++
	e.buf = e.buf[:0]
	_, err := e.w.Write(sealed)
	return err
}

// Close seals the last chunk. It does not close the underlying writer.
func (e *encryptWriter) Close() error {
	if e.closed {
		return nil
	}
	e.closed = true
	return e.flush(true)
}

// decryptReader opens the chunks of an encrypted file.
type decryptReader struct {
	r    *bufio.Reader
	aead interface {
		Open(dst, nonce, sealed, ad []byte) ([]byte, error)
	}
	prefix  []byte
	counter uint64
	plain   []byte
	done    bool
}

// Decrypt returns a reader of the plain content of an encrypted file. It
// returns ErrDamaged when a chunk does not open or the file ends early.
func Decrypt(r io.Reader, key []byte) (io.Reader, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(r, sealedChunk+1)
	head := make([]byte, len(magic)+prefixSize)
	if _, err := io.ReadFull(br, head); err != nil || string(head[:len(magic)]) != magic {
		return nil, fmt.Errorf("%w: no backup header", ErrDamaged)
	}
	return &decryptReader{r: br, aead: aead, prefix: head[len(magic):]}, nil
}

func (d *decryptReader) Read(p []byte) (int, error) {
	for len(d.plain) == 0 {
		if d.done {
			return 0, io.EOF
		}
		if err := d.next(); err != nil {
			return 0, err
		}
	}
	n := copy(p, d.plain)
	d.plain = d.plain[n:]
	return n, nil
}

func (d *decryptReader) next() error {
	sealed := make([]byte, sealedChunk)
	n, err := io.ReadFull(d.r, sealed)
	switch {
	case errors.Is(err, io.EOF):
		// The file ended without a last chunk: it was cut off.
		return fmt.Errorf("%w: the file ends early", ErrDamaged)
	case errors.Is(err, io.ErrUnexpectedEOF):
		// A short chunk can only be the last one.
		sealed = sealed[:n]
	case err != nil:
		return err
	}
	// A full chunk is the last one when nothing follows it.
	last := n < sealedChunk
	if !last {
		switch _, err := d.r.Peek(1); {
		case errors.Is(err, io.EOF):
			last = true
		case err != nil:
			return err
		}
	}
	plain, err := d.aead.Open(nil, nonce(d.prefix, d.counter, last), sealed, nil)
	if err != nil {
		return ErrDamaged
	}
	d.counter++
	d.plain = plain
	d.done = last
	return nil
}
