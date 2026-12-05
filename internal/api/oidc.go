// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/config"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/store"
)

// oidcClient discovers the provider on first use, so Tuplekit starts even
// when the identity provider is briefly unreachable.
type oidcClient struct {
	cfg      *config.Config
	mu       sync.Mutex
	provider *oidc.Provider
}

func newOIDCClient(cfg *config.Config) *oidcClient { return &oidcClient{cfg: cfg} }

func (c *oidcClient) get(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.provider == nil {
		p, err := oidc.NewProvider(ctx, c.cfg.OIDC.Issuer)
		if err != nil {
			return nil, nil, err
		}
		c.provider = p
	}
	u := *c.cfg.PublicURLParsed()
	u.Path += "/api/v1/auth/oidc/callback"
	oc := &oauth2.Config{
		ClientID: c.cfg.OIDC.ClientID, ClientSecret: c.cfg.OIDC.ClientSecret,
		Endpoint: c.provider.Endpoint(), RedirectURL: u.String(), Scopes: c.cfg.OIDC.Scopes,
	}
	return c.provider, oc, nil
}

type oidcFlow struct {
	state, nonce, verifier string
}

func (a *API) oidcFail(w http.ResponseWriter, r *http.Request, rc *Req, code string, err error) error {
	if err != nil {
		// The message can contain text from the identity provider; keep it on one line.
		msg := strings.ReplaceAll(strings.ReplaceAll(truncate(err.Error(), 300), "\n", " "), "\r", " ")
		a.log.Warn("oidc sign-in failed", "error", msg)
		rc.note("detail", msg)
	}
	rc.note("error", code)
	http.Redirect(w, r, a.appURL("/login?error="+queryEscape(code)), http.StatusFound)
	return nil
}

func (a *API) getOIDCStart(w http.ResponseWriter, r *http.Request, rc *Req) error {
	if a.oidc == nil {
		return errorf(http.StatusNotFound, "oidc_disabled", "single sign-on is not configured")
	}
	_, oc, err := a.oidc.get(r.Context())
	if err != nil {
		return a.oidcFail(w, r, rc, "oidc_failed", err)
	}
	f := &oidcFlow{state: auth.NewToken(), nonce: auth.NewToken(), verifier: oauth2.GenerateVerifier()}
	a.startBrowserFlow(w, "oidc", f)
	http.Redirect(w, r, oc.AuthCodeURL(f.state, oidc.Nonce(f.nonce), oauth2.S256ChallengeOption(f.verifier)), http.StatusFound)
	return nil
}

type oidcClaims struct {
	Subject           string `json:"sub"`
	Email             string `json:"email"`
	PreferredUsername string `json:"preferred_username"`
	Name              string `json:"name"`
	Nonce             string `json:"nonce"`
}

// groupsFrom reads the configured claim, which may be a list or a string.
func groupsFrom(raw map[string]any, claim string) []string {
	switch v := raw[claim].(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, g := range v {
			if s, ok := g.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return []string{v}
	}
	return nil
}

// rolesFor maps provider groups to role assignments.
func rolesFor(cfg *config.Config, groups []string) []authz.Assignment {
	seen := map[authz.Role]bool{}
	var out []authz.Assignment
	for _, m := range cfg.OIDC.RoleMappings {
		for _, g := range groups {
			if g == m.Group && !seen[authz.Role(m.Role)] {
				seen[authz.Role(m.Role)] = true
				out = append(out, authz.Assignment{ID: auth.NewID(), Role: authz.Role(m.Role), Source: "oidc"})
			}
		}
	}
	return out
}

func (a *API) getOIDCCallback(w http.ResponseWriter, r *http.Request, rc *Req) error {
	if a.oidc == nil {
		return errorf(http.StatusNotFound, "oidc_disabled", "single sign-on is not configured")
	}
	key := a.browserFlowKey(r)
	fl := a.flows.take(key, "oidc", "")
	clearCookie(w, FlowCookie)
	if fl == nil {
		return a.oidcFail(w, r, rc, "login_expired", nil)
	}
	f, _ := fl.data.(*oidcFlow)
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		return a.oidcFail(w, r, rc, "oidc_failed", fmt.Errorf("provider returned %s", truncate(e, 100)))
	}
	if q.Get("state") != f.state {
		return a.oidcFail(w, r, rc, "oidc_failed", errors.New("state mismatch"))
	}
	ctx := r.Context()
	provider, oc, err := a.oidc.get(ctx)
	if err != nil {
		return a.oidcFail(w, r, rc, "oidc_failed", err)
	}
	tok, err := oc.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(f.verifier))
	if err != nil {
		return a.oidcFail(w, r, rc, "oidc_failed", err)
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok {
		return a.oidcFail(w, r, rc, "oidc_failed", errors.New("no id_token in response"))
	}
	idt, err := provider.Verifier(&oidc.Config{ClientID: a.cfg.OIDC.ClientID}).Verify(ctx, rawID)
	if err != nil {
		return a.oidcFail(w, r, rc, "oidc_failed", err)
	}
	var claims oidcClaims
	var raw map[string]any
	if err := idt.Claims(&claims); err != nil {
		return a.oidcFail(w, r, rc, "oidc_failed", err)
	}
	_ = idt.Claims(&raw)
	if claims.Nonce != f.nonce || claims.Subject == "" {
		return a.oidcFail(w, r, rc, "oidc_failed", errors.New("nonce mismatch"))
	}
	u, err := a.oidcUser(ctx, idt.Issuer, claims)
	if err != nil {
		return a.oidcFail(w, r, rc, "oidc_failed", err)
	}
	rc.AuditUserID, rc.AuditUsername = u.ID, u.Username
	if u.Disabled {
		return a.oidcFail(w, r, rc, "account_disabled", nil)
	}
	roles := rolesFor(a.cfg, groupsFrom(raw, a.cfg.OIDC.GroupsClaim))
	if err := a.data.ReplaceAssignments(ctx, u.ID, "oidc", roles); err != nil {
		return err
	}
	rc.note("roles", len(roles))
	if err := a.startSession(w, r, rc, u, "oidc", false); err != nil {
		return err
	}
	http.Redirect(w, r, a.appURL("/"), http.StatusFound)
	return nil
}

// oidcUser finds or creates the account linked to issuer and subject. An
// existing local account with the same name is never linked automatically.
func (a *API) oidcUser(ctx context.Context, issuer string, c oidcClaims) (*data.User, error) {
	u, err := a.data.UserByOIDC(ctx, issuer, c.Subject)
	if err == nil {
		display := c.Name
		if display == "" {
			display = u.DisplayName
		}
		if display != u.DisplayName || (c.Email != "" && c.Email != u.Email) {
			email := c.Email
			if email == "" {
				email = u.Email
			}
			_ = a.data.UpdateProfile(ctx, u.ID, truncate(display, 100), truncate(email, 254), u.Locale)
			u.DisplayName, u.Email = display, email
		}
		return u, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	base := c.PreferredUsername
	if base == "" {
		base, _, _ = strings.Cut(c.Email, "@")
	}
	base = sanitizeUsername(base)
	if base == "" {
		base = "user"
	}
	display := c.Name
	if display == "" {
		display = base
	}
	for i := 0; i < 20; i++ {
		name := base
		if i > 0 {
			name = fmt.Sprintf("%s-%d", base, i+1)
		}
		nu := newUser(name, truncate(display, 100), truncate(c.Email, 254))
		nu.OIDCIssuer, nu.OIDCSubject = issuer, c.Subject
		err := a.data.CreateUser(ctx, nu)
		if err == nil {
			return nu, nil
		}
		if !data.IsUniqueViolation(err) {
			return nil, err
		}
	}
	return nil, errors.New("no free user name")
}

func sanitizeUsername(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	return truncate(b.String(), 60)
}
