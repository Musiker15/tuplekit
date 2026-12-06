// SPDX-License-Identifier: AGPL-3.0-only

package sqlexec

import (
	"context"
	"sync"
)

// Running is a statement in progress.
type Running struct {
	UserID string
	Cancel context.CancelFunc
	// Kill stops the statement on the server, for engines where cancelling
	// the context only drops the client connection (MariaDB: KILL QUERY).
	Kill func(ctx context.Context) error
}

// Registry tracks running statements by an id the browser chose.
type Registry struct {
	mu      sync.Mutex
	running map[string]*Running
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{running: map[string]*Running{}} }

func key(userID, queryID string) string { return userID + "\x00" + queryID }

// Add registers a statement; it returns false if the id is already in use.
func (r *Registry) Add(queryID string, run *Running) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := key(run.UserID, queryID)
	if _, ok := r.running[k]; ok {
		return false
	}
	r.running[k] = run
	return true
}

// Remove forgets a statement after it finished.
func (r *Registry) Remove(userID, queryID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.running, key(userID, queryID))
}

// Cancel stops a statement of the user. It returns false if none is running.
func (r *Registry) Cancel(ctx context.Context, userID, queryID string) bool {
	r.mu.Lock()
	run, ok := r.running[key(userID, queryID)]
	r.mu.Unlock()
	if !ok {
		return false
	}
	if run.Kill != nil {
		_ = run.Kill(ctx)
	}
	run.Cancel()
	return true
}
