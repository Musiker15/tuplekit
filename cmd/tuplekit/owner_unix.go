// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
)

// fixOwnership gives files in the data directory back to the directory's
// owner when a maintenance command ran as root.
func fixOwnership(dir string) {
	if os.Geteuid() != 0 {
		return
	}
	st, err := os.Stat(dir) //nolint:gosec // data directory from the configuration
	if err != nil {
		return
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "tuplekit.db*"))
	for _, m := range matches {
		_ = os.Lchown(m, int(sys.Uid), int(sys.Gid))
	}
}
