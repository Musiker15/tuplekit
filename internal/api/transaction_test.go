// SPDX-License-Identifier: AGPL-3.0-only

package api

import "testing"

func TestEndsTransaction(t *testing.T) {
	for stmt, want := range map[string]bool{
		"COMMIT":                       true,
		"commit work":                  true,
		"END":                          true,
		"BEGIN":                        true,
		"START TRANSACTION":            true,
		"ROLLBACK":                     true,
		"ROLLBACK AND CHAIN":           true,
		"ABORT":                        true,
		"PREPARE TRANSACTION 'x'":      true,
		"ROLLBACK TO SAVEPOINT s":      false,
		"ROLLBACK WORK TO SAVEPOINT s": false,
		"ROLLBACK TRANSACTION TO s":    false,
		"ROLLBACK PREPARED 'x'":        true,
		"COMMIT AND CHAIN":             true,
		"SAVEPOINT s":                  false,
		"PREPARE p AS SELECT 1":        false,
		"SELECT 'COMMIT'":              false,
		"UPDATE t SET a = 1 -- END":    false,
	} {
		if got := endsTransaction(stmt); got != want {
			t.Errorf("%q: %v", stmt, got)
		}
	}
}
