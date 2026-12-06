// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/Musiker15/tuplekit/internal/audit"
	"github.com/Musiker15/tuplekit/internal/config"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/secrets"
	"github.com/Musiker15/tuplekit/internal/store"
)

type checker struct {
	out      io.Writer
	failed   bool
	warnings int
}

func (c *checker) ok(format string, args ...any) {
	_, _ = fmt.Fprintf(c.out, "  ok    "+format+"\n", args...)
}

func (c *checker) warn(format string, args ...any) {
	c.warnings++
	_, _ = fmt.Fprintf(c.out, "  WARN  "+format+"\n", args...)
}

func (c *checker) fail(format string, args ...any) {
	c.failed = true
	_, _ = fmt.Fprintf(c.out, "  FAIL  "+format+"\n", args...)
}

// doctor checks the installation and prints one line per check.
func doctor(cfg *config.Config, out io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := &checker{out: out}
	_, _ = fmt.Fprintln(out, "Tuplekit doctor")

	c.ok("configuration is valid")
	if cfg.ListenIsLocal() {
		c.ok("listens on a local address (%s)", cfg.Listen)
	} else {
		c.warn("listens on %s; bind to 127.0.0.1 or a Unix socket and put a reverse proxy in front", cfg.Listen)
	}
	if strings.HasPrefix(cfg.PublicURL, "https://") {
		c.ok("public URL uses HTTPS (%s)", cfg.PublicURL)
	} else {
		c.warn("public URL %s uses plain HTTP; this is only acceptable for development", cfg.PublicURL)
	}
	if len(cfg.TrustedProxies) == 0 {
		c.warn("trusted_proxies is empty; client IPs in the audit log will be the proxy's address")
	} else {
		c.ok("trusted proxies: %s", strings.Join(cfg.TrustedProxies, ", "))
	}

	if st, err := os.Stat(cfg.DataDir); err != nil { //nolint:gosec // path from the operator's configuration
		c.fail("data directory %s: %v", cfg.DataDir, err)
	} else if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		c.warn("data directory %s has mode %v; 0700 is recommended", cfg.DataDir, st.Mode().Perm())
	} else {
		c.ok("data directory %s", cfg.DataDir)
	}

	key, src, err := secrets.LoadKey(keyFile(cfg), false)
	var keys *secrets.Keyring
	if err != nil {
		c.fail("master key: %v", err)
	} else {
		c.ok("master key loaded from %s", src)
		keys, _ = secrets.NewKeyring(key)
	}

	db, err := store.OpenReadOnly(ctx, cfg.DataDir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		c.warn("internal database does not exist yet; it is created on the first start")
	case err != nil:
		c.fail("internal database: %v", err)
	default:
		defer db.Close()
		if n, err := store.PendingReadOnly(ctx, db); err != nil {
			c.fail("migrations: %v", err)
		} else if n > 0 {
			c.warn("%d database migration(s) will run on the next start (a backup is made first)", n)
		} else {
			c.ok("internal database is up to date")
		}
		if keys != nil {
			total, failed, err := data.New(db).CheckSecrets(ctx, keys)
			switch {
			case err != nil:
				c.fail("stored secrets: %v", err)
			case failed > 0:
				c.fail("%d of %d stored secrets cannot be decrypted with this master key", failed, total)
			default:
				c.ok("%d stored secret(s) decrypt with the master key", total)
			}
		}
		if res, err := audit.New(db, true, nil).Verify(ctx); err != nil {
			c.fail("audit log: %v", err)
		} else if !res.OK {
			c.fail("audit log hash chain is broken at entry %d", res.BrokenAt)
		} else {
			c.ok("audit log hash chain is intact (%d entries)", res.Checked)
		}
	}

	if cfg.OIDC.Enabled {
		if _, err := oidc.NewProvider(ctx, cfg.OIDC.Issuer); err != nil {
			c.fail("OIDC provider %s: %v", cfg.OIDC.Issuer, err)
		} else {
			c.ok("OIDC provider %s answers", cfg.OIDC.Issuer)
		}
	}
	if len(cfg.Connections.AllowedHosts) == 0 {
		c.warn("connections.allowed_hosts is empty; no database server can be added")
	}

	if code := healthcheck(cfg, io.Discard); code == 0 {
		c.ok("server answers on %s", cfg.Listen)
	} else {
		c.warn("server does not answer on %s (not running?)", cfg.Listen)
	}

	_, _ = fmt.Fprintf(out, "\n%d warning(s)", c.warnings)
	if c.failed {
		_, _ = fmt.Fprintln(out, ", at least one check failed.")
		return 1
	}
	_, _ = fmt.Fprintln(out, ", no failures.")
	return 0
}

// rotateKey re-encrypts all secrets with the key in newKeyFile.
func rotateKey(cfg *config.Config, newKeyFile string, out, errOut io.Writer) int {
	if newKeyFile == "" {
		_, _ = fmt.Fprintln(errOut, "rotate-key: give the file for the new key with -new-key")
		return 2
	}
	ctx := context.Background()
	oldKey, _, err := secrets.LoadKey(keyFile(cfg), false)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "rotate-key: current master key:", err)
		return 1
	}
	newKey, src, err := secrets.LoadKey(newKeyFile, true)
	if src == secrets.SourceEnv || src == secrets.SourceSystemd {
		// LoadKey prefers these sources; read the file explicitly instead.
		var b []byte
		if b, err = secrets.ReadKeyFile(newKeyFile); errors.Is(err, fs.ErrNotExist) {
			newKey = secrets.GenerateKey()
			err = secrets.WriteKeyFile(newKeyFile, newKey)
		} else if err == nil {
			newKey, err = secrets.DecodeKey(string(b))
		}
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "rotate-key: new master key:", err)
		return 1
	}
	ring, err := secrets.NewKeyring(newKey, oldKey)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "rotate-key:", err)
		return 1
	}
	db, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "rotate-key: internal database:", err)
		return 1
	}
	defer db.Close()
	n, err := data.New(db).RotateSecrets(ctx, ring)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "rotate-key: nothing was changed:", err)
		return 1
	}
	fixOwnership(cfg.DataDir)
	_, _ = fmt.Fprintf(out, "Re-encrypted %d value(s) with the key in %s.\n", n, newKeyFile)
	_, _ = fmt.Fprintln(out, "Now replace the old master key with this file and start Tuplekit again. Keep the old key until the new one works.")
	return 0
}

func auditVerify(cfg *config.Config, out, errOut io.Writer) int {
	ctx := context.Background()
	db, err := store.OpenReadOnly(ctx, cfg.DataDir)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "audit-verify:", err)
		return 1
	}
	defer db.Close()
	res, err := audit.New(db, true, nil).Verify(ctx)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "audit-verify:", err)
		return 1
	}
	if !res.OK {
		_, _ = fmt.Fprintf(out, "The hash chain is broken at entry %d. Entries were changed or removed.\n", res.BrokenAt)
		return 1
	}
	_, _ = fmt.Fprintf(out, "The audit log is intact (%d entries checked).\n", res.Checked)
	return 0
}
