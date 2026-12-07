// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package backup

import "golang.org/x/sys/unix"

// freeBytes returns the space left for unprivileged users below dir.
func freeBytes(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil //nolint:gosec // block size is positive
}
