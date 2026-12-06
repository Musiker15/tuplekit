// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/Musiker15/tuplekit/internal/api"
	"github.com/Musiker15/tuplekit/internal/audit"
	"github.com/Musiker15/tuplekit/internal/config"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/dbpool"
	"github.com/Musiker15/tuplekit/internal/driver"
	_ "github.com/Musiker15/tuplekit/internal/driver/mariadb"  // registers the MariaDB driver
	_ "github.com/Musiker15/tuplekit/internal/driver/postgres" // registers the PostgreSQL driver
	"github.com/Musiker15/tuplekit/internal/secrets"
	"github.com/Musiker15/tuplekit/internal/store"
)

// keyFile returns the configured key file or the default inside the data directory.
func keyFile(cfg *config.Config) string {
	if cfg.MasterKey.File != "" {
		return cfg.MasterKey.File
	}
	return filepath.Join(cfg.DataDir, "master.key")
}

// services are the shared parts of the running application.
type services struct {
	db    *sql.DB
	keys  *secrets.Keyring
	audit *audit.Log
	allow *driver.AllowList
	pools *dbpool.Manager
	api   *api.API
}

func openServices(ctx context.Context, cfg *config.Config, log *slog.Logger) (*services, error) {
	key, src, err := secrets.LoadKey(keyFile(cfg), true)
	if err != nil {
		return nil, fmt.Errorf("master key: %w", err)
	}
	if src == secrets.SourceNew {
		log.Warn("created a new master key; back it up separately from the data directory", "file", keyFile(cfg))
	}
	keys, err := secrets.NewKeyring(key)
	if err != nil {
		return nil, err
	}
	db, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("internal database: %w", err)
	}
	var fw audit.Forwarder
	switch cfg.Audit.Forward {
	case "stdout":
		fw = &audit.WriterForwarder{W: os.Stdout}
	case "syslog":
		sf, err := audit.NewSyslogForwarder()
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("audit syslog: %w", err)
		}
		fw = sf
	}
	allow, err := driver.NewAllowList(cfg.Connections.AllowedHosts)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &services{db: db, keys: keys, audit: audit.New(db, cfg.Audit.MaskValues, fw), allow: allow, pools: dbpool.New(5 * time.Minute)}
	s.api, err = api.New(ctx, api.Deps{Config: cfg, Log: log, DB: db, Keyring: keys, Audit: s.audit, AllowList: allow, Pools: s.pools})
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// housekeeping removes expired sessions and old audit entries once an hour.
func housekeeping(ctx context.Context, cfg *config.Config, s *services, log *slog.Logger) {
	st := data.New(s.db)
	run := func() {
		now := time.Now()
		if err := st.DeleteExpiredSessions(ctx, now.Add(-cfg.Session.IdleTimeout.Duration), now.Add(-cfg.Session.AbsoluteTimeout.Duration)); err != nil {
			log.Error("session cleanup failed", "error", err)
		}
		if cfg.Audit.RetentionDays > 0 {
			n, err := s.audit.Prune(ctx, now.AddDate(0, 0, -cfg.Audit.RetentionDays))
			if err != nil {
				log.Error("audit retention failed", "error", err)
			} else if n > 0 {
				log.Info("removed old audit entries", "count", n, "retention_days", cfg.Audit.RetentionDays)
			}
		}
	}
	run()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}
