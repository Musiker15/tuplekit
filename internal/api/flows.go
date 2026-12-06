// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"
	"sync"
	"time"

	"github.com/Musiker15/tuplekit/internal/auth"
)

// flowTTL is how long a started sign-in or enrollment step stays valid.
const flowTTL = 5 * time.Minute

// flow is server-side state between two steps, such as a WebAuthn challenge.
type flow struct {
	kind    string
	owner   string // session public id for signed-in flows
	data    any
	tries   int
	expires time.Time
}

// flowStore keeps flows in memory. A restart cancels running sign-ins,
// which only means the user starts again.
type flowStore struct {
	mu    sync.Mutex
	items map[string]*flow
	now   func() time.Time
}

func newFlowStore(now func() time.Time) *flowStore {
	return &flowStore{items: map[string]*flow{}, now: now}
}

func (f *flowStore) gc() {
	now := f.now()
	for k, v := range f.items {
		if now.After(v.expires) {
			delete(f.items, k)
		}
	}
}

func (f *flowStore) put(key string, fl *flow) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gc()
	fl.expires = f.now().Add(flowTTL)
	f.items[key] = fl
}

// take returns and removes a flow of the given kind; it is single use.
func (f *flowStore) take(key, kind, owner string) *flow {
	f.mu.Lock()
	defer f.mu.Unlock()
	fl, ok := f.items[key]
	if !ok || fl.kind != kind || fl.owner != owner || f.now().After(fl.expires) {
		return nil
	}
	delete(f.items, key)
	return fl
}

// peek returns a flow without removing it.
func (f *flowStore) peek(key, kind, owner string) *flow {
	f.mu.Lock()
	defer f.mu.Unlock()
	fl, ok := f.items[key]
	if !ok || fl.kind != kind || fl.owner != owner || f.now().After(fl.expires) {
		return nil
	}
	return fl
}

func (f *flowStore) drop(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.items, key)
}

// startBrowserFlow stores a flow for a browser without a session and sets the
// flow cookie that binds it to this browser.
func (a *API) startBrowserFlow(w http.ResponseWriter, kind string, data any) {
	key := auth.NewToken()
	a.flows.put(key, &flow{kind: kind, data: data})
	http.SetCookie(w, a.cookie(FlowCookie, key, int(flowTTL.Seconds())))
}

func (a *API) browserFlowKey(r *http.Request) string {
	c, err := r.Cookie(FlowCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

// sessionFlowKey binds a flow to a signed-in session.
func sessionFlowKey(rc *Req, kind string) string { return rc.Session.PublicID + "/" + kind }
