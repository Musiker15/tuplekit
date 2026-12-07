// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"testing"
)

func seal(t *testing.T, key, plain []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w, err := Encrypt(&out, key)
	if err != nil {
		t.Fatal(err)
	}
	// Write in odd pieces, so chunk borders fall inside writes.
	for p := plain; len(p) > 0; {
		n := min(len(p), 7777)
		if _, err := w.Write(p[:n]); err != nil {
			t.Fatal(err)
		}
		p = p[n:]
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func open(key, sealed []byte) ([]byte, error) {
	r, err := Decrypt(bytes.NewReader(sealed), key)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func TestStreamRoundTrip(t *testing.T) {
	key, _ := NewKey()
	for _, size := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 3 * chunkSize, 3*chunkSize + 5} {
		plain := make([]byte, size)
		_, _ = rand.Read(plain)
		sealed := seal(t, key, plain)
		got, err := open(key, sealed)
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("size %d: %v, equal %v", size, err, bytes.Equal(got, plain))
		}
		if bytes.Contains(sealed, plain[:min(size, 64)]) && size >= 16 {
			t.Fatalf("size %d: plain text in the file", size)
		}
	}
}

func TestStreamDetectsDamage(t *testing.T) {
	key, _ := NewKey()
	other, _ := NewKey()
	plain := append(bytes.Repeat([]byte("row;"), chunkSize), "tail-bytes"...) // four full chunks and a short one
	sealed := seal(t, key, plain)
	head := len(magic) + prefixSize
	flipped := bytes.Clone(sealed)
	flipped[head+100] ^= 1
	swapped := bytes.Clone(sealed)
	copy(swapped[head:], sealed[head+sealedChunk:head+2*sealedChunk])
	copy(swapped[head+sealedChunk:], sealed[head:head+sealedChunk])
	cases := map[string][]byte{
		"flipped bit":           flipped,
		"swapped chunks":        swapped,
		"cut at a chunk border": sealed[:head+2*sealedChunk],
		"cut inside a chunk":    sealed[:head+2*sealedChunk+10],
		"last chunk dropped":    sealed[:len(sealed)-(len(sealed)-head)%sealedChunk],
		"no header":             sealed[len(magic):],
	}
	for name, damaged := range cases {
		if _, err := open(key, damaged); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := open(other, sealed); !errors.Is(err, ErrDamaged) {
		t.Errorf("other key: got %v", err)
	}
}

func TestPlainSizeAndTrailingData(t *testing.T) {
	key, _ := NewKey()
	for _, size := range []int{0, 1, chunkSize, chunkSize + 1, 3 * chunkSize} {
		sealed := seal(t, key, make([]byte, size))
		if got := PlainSize(int64(len(sealed))); got != int64(size) {
			t.Errorf("size %d: PlainSize %d", size, got)
		}
	}
	sealed := seal(t, key, []byte("short"))
	if _, err := open(key, append(bytes.Clone(sealed), "more"...)); !errors.Is(err, ErrDamaged) {
		t.Errorf("trailing data: %v", err)
	}
}
