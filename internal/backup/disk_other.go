// SPDX-License-Identifier: AGPL-3.0-only

//go:build !unix

package backup

// freeBytes is not measured on other systems; Tuplekit runs on Linux.
func freeBytes(string) (uint64, error) { return ^uint64(0), nil }
