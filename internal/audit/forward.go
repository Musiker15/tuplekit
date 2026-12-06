// SPDX-License-Identifier: AGPL-3.0-only

package audit

import (
	"io"
	"sync"
)

// WriterForwarder writes each entry as one JSON line, for example to stdout.
type WriterForwarder struct {
	mu sync.Mutex
	W  io.Writer
}

// Forward implements Forwarder.
func (f *WriterForwarder) Forward(line []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, err := f.W.Write(append(line, '\n'))
	return err
}
