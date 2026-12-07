// SPDX-License-Identifier: AGPL-3.0-only

// Package api implements the REST API under /api/v1. Every route is declared
// in Routes with the session and permission it needs; the middleware here
// enforces that, checks CSRF and writes one audit entry per request.
package api

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/Musiker15/tuplekit/internal/audit"
	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/backup"
	"github.com/Musiker15/tuplekit/internal/config"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/dbpool"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/secrets"
	"github.com/Musiker15/tuplekit/internal/sqlexec"
	"github.com/Musiker15/tuplekit/internal/store"
)

// Cookie names. The __Host- prefix forces Secure, Path=/ and no Domain.
const (
	SessionCookie = "__Host-tuplekit_session"
	FlowCookie    = "__Host-tuplekit_flow"
)

// Session states.
const (
	StateActive           = "active"
	StateMFARequired      = "mfa_required"
	StateMFASetupRequired = "mfa_setup_required"
)

// Deps are the services the API needs.
type Deps struct {
	Config    *config.Config
	Log       *slog.Logger
	DB        *sql.DB
	Keyring   *secrets.Keyring
	Audit     *audit.Log
	AllowList *driver.AllowList
	// Pools holds connections to the managed servers; New creates one if nil.
	Pools *dbpool.Manager
	// Now is replaced in tests.
	Now func() time.Time
}

// API serves /api/v1.
type API struct {
	cfg       *config.Config
	log       *slog.Logger
	data      *data.Store
	keys      *secrets.Keyring
	audit     *audit.Log
	allow     *driver.AllowList
	pools     *dbpool.Manager
	running   *sqlexec.Registry
	backups   *backup.Runner
	wa        *webauthn.WebAuthn
	oidc      *oidcClient
	flows     *flowStore
	now       func() time.Time
	ipLimit   *auth.Limiter
	userLimit *auth.Limiter

	setupMu   sync.Mutex
	setupHash []byte
}

// New builds the API. When no user exists yet, it creates the one-time setup
// token and writes it to the log.
func New(ctx context.Context, d Deps) (*API, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Pools == nil {
		d.Pools = dbpool.New(5 * time.Minute)
	}
	u := d.Config.PublicURLParsed()
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          u.Hostname(),
		RPDisplayName: "Tuplekit",
		RPOrigins:     []string{d.Config.Origin()},
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired,
		},
		AttestationPreference: protocol.PreferNoAttestation,
	})
	if err != nil {
		return nil, err
	}
	a := &API{
		cfg: d.Config, log: d.Log, data: data.New(d.DB), keys: d.Keyring, audit: d.Audit, allow: d.AllowList, pools: d.Pools,
		running: sqlexec.NewRegistry(), wa: wa, flows: newFlowStore(d.Now), now: d.Now,
		ipLimit:   auth.NewLimiter(30, 15*time.Minute),
		userLimit: auth.NewLimiter(10, 15*time.Minute),
	}
	if d.Config.OIDC.Enabled {
		a.oidc = newOIDCClient(d.Config)
	}
	a.backups = &backup.Runner{Store: a.data, Keys: d.Keyring, Log: d.Log,
		Dir: filepath.Join(d.Config.DataDir, "backups"), Tmp: filepath.Join(d.Config.DataDir, "tmp", "backup")}
	if err := a.backups.Recover(ctx); err != nil {
		return nil, err
	}
	n, err := a.data.CountUsers(ctx)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		token := auth.NewToken()
		a.setupHash = auth.HashToken(token)
		a.log.Warn("no users exist yet; open the web interface and enter this one-time setup token", "setup_token", token)
	}
	return a, nil
}

// SetupToken replaces the setup token; used by tests.
func (a *API) SetupToken(token string) {
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	a.setupHash = auth.HashToken(token)
}

// Req carries the request state through a handler.
type Req struct {
	IP        string
	Session   *data.Session
	User      *data.User
	Principal authz.Principal
	State     string
	route     *Route
	// Audit details set by handlers.
	Target       string
	Statement    string
	ConnectionID string
	Extra        map[string]any
	// AuditUser overrides the user in the audit entry, for sign-in routes.
	AuditUserID, AuditUsername string
	// Result overrides the result derived from the status code.
	Result string
	// Params are the statement parameters; the audit log masks them if configured.
	Params []any
	// abort drops the connection after the audit entry is written, so a
	// client notices that a streamed download broke off.
	abort bool
}

func (rc *Req) note(k string, v any) {
	if rc.Extra == nil {
		rc.Extra = map[string]any{}
	}
	rc.Extra[k] = v
}

// Handler returns the router for /api/v1 (mounted by the server).
func (a *API) Handler() http.Handler {
	r := chi.NewRouter()
	for _, rt := range a.Routes() {
		r.Method(rt.Method, rt.Path, a.wrap(&rt))
	}
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) { writeError(w, errMethodNotFound) })
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, errorf(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed"))
	})
	return r
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func isUnsafe(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

// wrap enforces access, CSRF and audit logging around a handler.
func (a *API) wrap(rt *Route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		rec := &statusRecorder{ResponseWriter: w}
		rc := &Req{IP: a.clientIP(r), route: rt}
		err := a.authorize(rec, r, rc)
		if err == nil {
			err = rt.Handler(rec, r, rc)
		}
		if err != nil {
			e := asAPIError(err)
			if e == nil {
				a.log.Error("request failed", "op", rt.Op, "error", err)
				e = errInternal
			}
			rc.note("error", e.Code)
			if rec.status == 0 {
				writeError(rec, e)
			}
		}
		a.writeAudit(r.Context(), rc, rec.status)
		if rc.abort {
			panic(http.ErrAbortHandler)
		}
	})
}

func (a *API) writeAudit(ctx context.Context, rc *Req, status int) {
	result := audit.ResultSuccess
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusTooManyRequests:
		result = audit.ResultDenied
	case status >= 400:
		result = audit.ResultError
	}
	if rc.Result != "" && result == audit.ResultSuccess {
		result = rc.Result
	}
	rec := audit.Record{
		IP: rc.IP, Action: rc.route.Op, Target: rc.Target, Statement: rc.Statement,
		ConnectionID: rc.ConnectionID, Result: result, Extra: rc.Extra, Params: rc.Params,
	}
	if rc.User != nil {
		rec.UserID, rec.Username = rc.User.ID, rc.User.Username
	}
	if rc.AuditUserID != "" || rc.AuditUsername != "" {
		rec.UserID, rec.Username = rc.AuditUserID, rc.AuditUsername
	}
	if rec.Extra == nil {
		rec.Extra = map[string]any{}
	}
	rec.Extra["status"] = status
	// The audit entry must be written even if the client went away.
	if _, err := a.audit.Append(context.WithoutCancel(ctx), rec); err != nil {
		a.log.Error("audit log write failed", "op", rc.route.Op, "error", err)
	}
}

// authorize loads the session and checks origin, CSRF, state and permission.
func (a *API) authorize(w http.ResponseWriter, r *http.Request, rc *Req) error {
	rt := rc.route
	if isUnsafe(r.Method) && !a.sameOrigin(r) {
		return errCSRF
	}
	if err := a.loadSession(w, r, rc); err != nil {
		return err
	}
	if rt.Access == Public {
		return nil
	}
	if rc.Session == nil {
		return errUnauthorized
	}
	if isUnsafe(r.Method) {
		got := r.Header.Get("X-CSRF-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(rc.Session.CSRFToken)) != 1 {
			return errCSRF
		}
	}
	switch rt.Access {
	case Enroll:
		if rc.State == StateMFARequired {
			return errMFARequired
		}
	case Active:
		switch rc.State {
		case StateMFARequired:
			return errMFARequired
		case StateMFASetupRequired:
			return errMFASetup
		}
	}
	if rt.Perm != "" && !rc.Principal.Can(rt.Perm) {
		return errForbidden
	}
	if rt.Reauth && !a.reauthValid(rc.Session) {
		return errReauth
	}
	return nil
}

func (a *API) reauthValid(s *data.Session) bool {
	return !s.ReauthAt.IsZero() && a.now().Sub(s.ReauthAt) <= a.cfg.Session.ReauthWindow.Duration
}

// sameOrigin accepts a request whose Origin matches the public URL. Without
// an Origin header, the browser's Sec-Fetch-Site must say same-origin.
func (a *API) sameOrigin(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		return o == a.cfg.Origin()
	}
	return r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

// clientIP returns the address of the client. Forwarding headers count only
// when the direct peer is a trusted proxy.
func (a *API) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	unix := err != nil || r.RemoteAddr == "@" || r.RemoteAddr == ""
	peer, perr := netip.ParseAddr(host)
	if !unix && perr != nil {
		return r.RemoteAddr
	}
	if !a.cfg.IsTrustedProxy(peer, unix) {
		return peer.String()
	}
	// Walk X-Forwarded-For from the right and skip trusted proxies.
	parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
		if err != nil {
			break
		}
		if !a.cfg.IsTrustedProxy(ip, false) {
			return ip.String()
		}
		peer = ip
	}
	if peer.IsValid() {
		return peer.String()
	}
	return "unix"
}

func (a *API) cookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
}

func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

// loadSession fills rc from the session cookie, if there is a valid one.
func (a *API) loadSession(w http.ResponseWriter, r *http.Request, rc *Req) error {
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	ctx := r.Context()
	hash := auth.HashToken(c.Value)
	s, err := a.data.SessionByHash(ctx, hash)
	if errors.Is(err, store.ErrNotFound) {
		clearCookie(w, SessionCookie)
		return nil
	}
	if err != nil {
		return err
	}
	now := a.now()
	if now.Sub(s.LastSeenAt) > a.cfg.Session.IdleTimeout.Duration || now.Sub(s.CreatedAt) > a.cfg.Session.AbsoluteTimeout.Duration {
		_ = a.data.DeleteSession(ctx, hash)
		clearCookie(w, SessionCookie)
		return nil
	}
	u, err := a.data.UserByID(ctx, s.UserID)
	if err != nil || u.Disabled {
		_ = a.data.DeleteSession(ctx, hash)
		clearCookie(w, SessionCookie)
		return nil
	}
	as, err := a.data.Assignments(ctx, u.ID)
	if err != nil {
		return err
	}
	rc.Session, rc.User = s, u
	rc.Principal = authz.Principal{UserID: u.ID, Username: u.Username, Assignments: as}
	if rc.State, err = a.state(ctx, u, rc.Principal, s); err != nil {
		return err
	}
	if now.Sub(s.LastSeenAt) > time.Minute {
		_ = a.data.TouchSession(ctx, hash, now)
		s.LastSeenAt = now
	}
	return nil
}

func (a *API) hasSecondFactor(ctx context.Context, u *data.User) (bool, error) {
	if u.HasTOTP() {
		return true, nil
	}
	n, err := a.data.CountPasskeys(ctx, u.ID)
	return n > 0, err
}

func (a *API) state(ctx context.Context, u *data.User, p authz.Principal, s *data.Session) (string, error) {
	if !p.RequiresSecondFactor() || s.SecondFactor {
		return StateActive, nil
	}
	has, err := a.hasSecondFactor(ctx, u)
	if err != nil {
		return "", err
	}
	if has {
		return StateMFARequired, nil
	}
	return StateMFASetupRequired, nil
}

// startSession creates a session for u and sets the cookie.
func (a *API) startSession(w http.ResponseWriter, r *http.Request, rc *Req, u *data.User, method string, secondFactor bool) error {
	token := auth.NewToken()
	now := a.now()
	s := &data.Session{
		IDHash: auth.HashToken(token), PublicID: auth.NewID(), UserID: u.ID, CSRFToken: auth.NewToken(),
		AuthMethod: method, SecondFactor: secondFactor, IP: rc.IP, UserAgent: truncate(r.UserAgent(), 300),
		CreatedAt: now, LastSeenAt: now,
	}
	if secondFactor {
		s.ReauthAt = now
	}
	if err := a.data.CreateSession(r.Context(), s); err != nil {
		return err
	}
	http.SetCookie(w, a.cookie(SessionCookie, token, int(a.cfg.Session.AbsoluteTimeout.Seconds())))
	rc.Session, rc.User = s, u
	rc.AuditUserID, rc.AuditUsername = u.ID, u.Username
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// appURL returns an absolute URL inside the app, for redirects and invite links.
// path may carry a query or fragment; callers escape their values.
func (a *API) appURL(path string) string {
	return strings.TrimSuffix(a.cfg.PublicURLParsed().String(), "/") + path
}

func pathParam(r *http.Request, name string) string { return chi.URLParam(r, name) }

func queryEscape(s string) string { return url.QueryEscape(s) }
