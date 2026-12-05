// SPDX-License-Identifier: AGPL-3.0-only

package secrets

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// CredentialName is the name used with systemd LoadCredential=.
const CredentialName = "master-key"

// Source says where a master key was found.
type Source string

// Places the master key can come from, in the order they are tried.
const (
	SourceEnv     Source = "environment variable TUPLEKIT_MASTER_KEY"
	SourceSystemd Source = "systemd credential"
	SourceFile    Source = "key file"
	SourceNew     Source = "new key file"
)

// LoadKey finds the master key. It tries TUPLEKIT_MASTER_KEY, then the
// systemd credential, then file. When none exists and create is true, a new
// key is written to file with mode 0600.
func LoadKey(file string, create bool) ([]byte, Source, error) {
	if v := os.Getenv("TUPLEKIT_MASTER_KEY"); v != "" {
		key, err := DecodeKey(v)
		return key, SourceEnv, err
	}
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); dir != "" {
		p := filepath.Join(dir, CredentialName)
		if b, err := os.ReadFile(p); err == nil { //nolint:gosec // path from systemd
			key, err := DecodeKey(string(b))
			return key, SourceSystemd, err
		}
	}
	if file == "" {
		return nil, "", errors.New("no master key: set master_key.file, TUPLEKIT_MASTER_KEY or a systemd credential")
	}
	b, err := ReadKeyFile(file)
	if err == nil {
		key, err := DecodeKey(string(b))
		return key, SourceFile, err
	}
	if !errors.Is(err, fs.ErrNotExist) || !create {
		return nil, "", err
	}
	key := GenerateKey()
	if err := WriteKeyFile(file, key); err != nil {
		return nil, "", err
	}
	return key, SourceNew, nil
}

// ReadKeyFile reads a key file and refuses files that others can read.
func ReadKeyFile(file string) ([]byte, error) {
	st, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("master key file %s has mode %v; it must not be readable by group or others (chmod 600)", file, st.Mode().Perm())
	}
	return os.ReadFile(file) //nolint:gosec // path from the operator
}

// WriteKeyFile creates a new key file with mode 0600. It never overwrites.
func WriteKeyFile(file string, key []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // path from the operator
	if err != nil {
		return err
	}
	if _, err := f.WriteString(EncodeKey(key)); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
