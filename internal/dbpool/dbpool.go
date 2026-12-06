// SPDX-License-Identifier: AGPL-3.0-only

// Package dbpool keeps connection pools to the managed database servers. A
// pool belongs to one connection, one database account and, for PostgreSQL,
// one database. Pools that are not used for a while are closed.
package dbpool

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"time"
)

// Key identifies a pool. Fingerprint changes when the connection settings or
// the credentials change, so a changed connection never reuses an old pool.
type Key struct {
	ConnectionID string
	Account      string // user id for per-user credentials, "" for the stored account
	Database     string
	Fingerprint  string
}

type entry struct {
	db   *sql.DB
	last time.Time
}

// Manager holds the pools.
type Manager struct {
	mu      sync.Mutex
	entries map[Key]*entry
	idle    time.Duration
	now     func() time.Time
}

// New returns a manager that closes pools idle for longer than idle.
func New(idle time.Duration) *Manager {
	return &Manager{entries: map[Key]*entry{}, idle: idle, now: time.Now}
}

// Get returns the pool for key, opening it with open if needed.
func (m *Manager) Get(key Key, open func() (*sql.DB, error)) (*sql.DB, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.entries[key]; ok {
		e.last = m.now()
		return e.db, nil
	}
	db, err := open()
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxIdleTime(2 * time.Minute)
	db.SetConnMaxLifetime(30 * time.Minute)
	m.entries[key] = &entry{db: db, last: m.now()}
	return db, nil
}

// Forget closes every pool of a connection, for example after it was changed or deleted.
func (m *Manager) Forget(connectionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, e := range m.entries {
		if k.ConnectionID == connectionID {
			_ = e.db.Close()
			delete(m.entries, k)
		}
	}
}

// ForgetAccount closes the pools of one user's own account for a connection.
func (m *Manager) ForgetAccount(connectionID, account string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, e := range m.entries {
		if k.ConnectionID == connectionID && strings.EqualFold(k.Account, account) {
			_ = e.db.Close()
			delete(m.entries, k)
		}
	}
}

// Sweep closes pools that were idle too long and returns how many it closed.
func (m *Manager) Sweep() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for k, e := range m.entries {
		if m.now().Sub(e.last) > m.idle {
			_ = e.db.Close()
			delete(m.entries, k)
			n++
		}
	}
	return n
}

// Len returns the number of open pools.
func (m *Manager) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}

// Run sweeps once a minute until ctx ends, then closes everything.
func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			m.mu.Lock()
			for k, e := range m.entries {
				_ = e.db.Close()
				delete(m.entries, k)
			}
			m.mu.Unlock()
			return
		case <-t.C:
			m.Sweep()
		}
	}
}
