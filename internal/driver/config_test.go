// SPDX-License-Identifier: AGPL-3.0-only

package driver

import "testing"

func TestSensitiveName(t *testing.T) {
	for name, want := range map[string]bool{
		"wsrep_sst_auth": true, "app.jwt_secret": true, "pgrst.jwt_secret": true,
		"hashicorp_key_management_token": true, "file_key_management_filekey": true,
		"primary_conninfo": true, "ssl_passphrase_command": true, "myext.password": true,
		"password_encryption": false, "old_passwords": false, "strict_password_validation": false,
		"secure_auth": false, "work_mem": false, "key_buffer_size": false,
	} {
		if got := SensitiveName(name); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}
