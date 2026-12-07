// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Musiker15/tuplekit/internal/accounts"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// accountTimeout limits each statement that changes an account.
const accountTimeout = 60 * time.Second

func accountError(err error) error {
	var e *accounts.Error
	if errors.As(err, &e) {
		return &Error{Status: http.StatusUnprocessableEntity, Code: e.Code, Field: e.Field, Message: e.Msg}
	}
	return err
}

// wholeConnectionTarget checks that the user may work with what belongs to
// the whole database server (its accounts and sessions) and opens a pool.
// That needs a role with structure rights on the whole connection, not just
// on one database or schema.
func (a *API) wholeConnectionTarget(ctx context.Context, r *http.Request, rc *Req, database string) (*target, *sql.DB, error) {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return nil, nil, err
	}
	d, ok := driver.Get(driver.Engine(c.Engine))
	if !ok {
		return nil, nil, errNotFound
	}
	if rc.Principal.DataLevel(c.ID, "", "") < authz.Structure {
		if !rc.Principal.CanSeeConnection(c.ID) {
			return nil, nil, errNotFound
		}
		return nil, nil, errForbidden
	}
	if len(database) > 128 {
		return nil, nil, invalid("database", "database is too long")
	}
	if database == "" || !d.PerDatabasePool() {
		database = c.Database
	}
	db, _, err := a.openDB(ctx, rc, c, database)
	if err != nil {
		return nil, nil, dbError(rc, err)
	}
	return &target{conn: c, drv: d, database: database}, db, nil
}

func findAccount(list []driver.Account, n driver.AccountName) *driver.Account {
	for i := range list {
		if list[i].AccountName == n {
			return &list[i]
		}
	}
	return nil
}

func accountLabel(n driver.AccountName) string {
	if n.Host == "" {
		return n.Name
	}
	return n.Name + "@" + n.Host
}

func (a *API) getAccounts(w http.ResponseWriter, r *http.Request, rc *Req) error {
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	t, db, err := a.wholeConnectionTarget(ctx, r, rc, r.URL.Query().Get("database"))
	if err != nil {
		return err
	}
	list, err := t.drv.Accounts(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accounts": list,
		"catalog":  accounts.CatalogFor(t.drv.Engine()),
		"database": t.database,
	})
	return nil
}

func (a *API) getAccountGrants(w http.ResponseWriter, r *http.Request, rc *Req) error {
	q := r.URL.Query()
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	t, db, err := a.wholeConnectionTarget(ctx, r, rc, q.Get("database"))
	if err != nil {
		return err
	}
	n := driver.AccountName{Name: q.Get("name"), Host: q.Get("host")}
	if n.Name == "" || len(n.Name) > 512 || len(n.Host) > 512 {
		return invalid("name", "name is required")
	}
	rc.Target += " account:" + accountLabel(n)
	list, err := t.drv.Accounts(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	acct := findAccount(list, n)
	if acct == nil {
		return errNotFound
	}
	grants, truncated, err := t.drv.AccountGrants(ctx, db, acct.AccountName)
	if err != nil {
		return dbError(rc, err)
	}
	powerful := make([]bool, len(grants))
	for i, g := range grants {
		powerful[i] = accounts.PowerfulGrant(t.drv.Engine(), g)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account":   acct,
		"grants":    grants,
		"powerful":  powerful,
		"truncated": truncated,
		"database":  t.database,
	})
	return nil
}

type accountRequest struct {
	Database string          `json:"database"`
	Change   accounts.Change `json:"change"`
	// Confirm must repeat the account name for powerful rights and for
	// dropping an account on a production connection.
	Confirm     string `json:"confirm"`
	Fingerprint string `json:"fingerprint"`
}

type accountPlan struct {
	t  *target
	db *sql.DB
	// conn quoted the values and runs the statements; it never returns to the pool.
	conn    *sql.Conn
	res     accounts.Result
	shown   []sqlgen.Statement // with password hashes masked
	run     []sqlgen.Statement
	name    string
	confirm bool
}

// hashPattern matches parts of password hashes: mysql_native_password
// (*HEX) and SCRAM verifiers.
var hashPattern = regexp.MustCompile(`\*[0-9A-F]{8,}|SCRAM-SHA-256\$[^'\s]*`)

// redactedError hides password hashes in a server message, which may quote
// the statement that failed.
type redactedError struct {
	err error
	msg string
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

func (p *accountPlan) redact(err error) error {
	msg := err.Error()
	for i, it := range p.res.Pending {
		// A short password could be found by where it was masked; the
		// server never echoes a parameter, so only longer values are masked.
		if p.res.Secret[i] && len(it.Value) >= 8 {
			msg = strings.ReplaceAll(msg, it.Value, "********")
		}
	}
	// A server message may quote only part of a statement and cut a hash.
	msg = hashPattern.ReplaceAllString(msg, "********")
	return &redactedError{err: err, msg: msg}
}

func (p *accountPlan) close() {
	if p.conn != nil {
		_ = p.conn.Raw(func(any) error { return sqldriver.ErrBadConn })
		_ = p.conn.Close()
	}
}

// roleInfos looks up the roles named in membership actions and finds out
// whether membership in them gives powerful rights.
func roleInfos(ctx context.Context, rc *Req, t *target, db *sql.DB, list []driver.Account, actions []accounts.Action, cache map[string]bool) (map[string]accounts.RoleInfo, error) {
	out := map[string]accounts.RoleInfo{}
	for _, act := range actions {
		// Default privileges name the role whose new objects get them.
		if _, ok := driver.DefaultKinds[act.Object.Kind]; ok && act.Object.Name != "" {
			if role := findAccount(list, driver.AccountName{Name: act.Object.Name}); role != nil {
				if _, done := out[act.Object.Name]; !done {
					out[act.Object.Name] = accounts.RoleInfo{Account: *role}
				}
			}
			continue
		}
		if act.Kind != accounts.GrantRole && act.Kind != accounts.RevokeRole && act.Kind != accounts.SetDefaultRole {
			continue
		}
		if _, done := out[act.Role]; done || act.Role == "" {
			continue
		}
		role := findAccount(list, driver.AccountName{Name: act.Role})
		if role == nil || (t.drv.Engine() == driver.MariaDB && !role.Role) {
			continue // Build reports the unknown role
		}
		info := accounts.RoleInfo{Account: *role}
		if act.Kind == accounts.GrantRole {
			p, err := powerfulRights(ctx, t, db, list, *role, cache)
			if err != nil {
				return nil, dbError(rc, err)
			}
			info.Powerful = p
		}
		out[act.Role] = info
	}
	return out, nil
}

// maxRoleWalk limits how many roles powerfulRights looks at.
const maxRoleWalk = 500

// powerfulRights reports whether an account holds powerful rights itself or
// through any role it is a member of, at any depth: a member can switch to
// every role of that chain. cache keeps the answer per account for one
// request, so MariaDB reads each role's grants only once.
func powerfulRights(ctx context.Context, t *target, db *sql.DB, list []driver.Account, acct driver.Account, cache map[string]bool) (bool, error) {
	e := t.drv.Engine()
	seen := map[string]bool{}
	queue := []driver.Account{acct}
	for walked := 0; len(queue) > 0 && walked < maxRoleWalk; walked++ {
		a := queue[0]
		queue = queue[1:]
		key := accountLabel(a.AccountName)
		direct, known := cache[key]
		if !known {
			var grants []driver.Grant
			if e == driver.MariaDB {
				g, _, err := t.drv.AccountGrants(ctx, db, a.AccountName)
				if err != nil {
					return false, err
				}
				grants = g
			}
			direct = accounts.PowerfulRole(e, a, grants)
			cache[key] = direct
		}
		if direct {
			return true, nil
		}
		for _, m := range a.MemberOf {
			if seen[m.Role] {
				continue
			}
			seen[m.Role] = true
			if r := findAccount(list, driver.AccountName{Name: m.Role}); r != nil {
				queue = append(queue, *r)
			}
		}
	}
	// A chain longer than the limit counts as powerful, so it is confirmed.
	return len(queue) > 0, nil
}

// opensSignIn reports whether a change gives a way to sign in as the
// account: a new password, LOGIN or unlocking it.
func opensSignIn(actions []accounts.Action) bool {
	for _, a := range actions {
		if a.Kind == accounts.SetPassword {
			return true
		}
		if a.Kind == accounts.SetAttributes && (a.Attributes[driver.AttrLogin] || (hasKey(a.Attributes, driver.AttrLocked) && !a.Attributes[driver.AttrLocked])) {
			return true
		}
	}
	return false
}

func hasKey(m map[string]bool, k string) bool {
	_, ok := m[k]
	return ok
}

// accountFingerprint binds a preview to its statements and to the
// database they run in.
func accountFingerprint(database string, shown []sqlgen.Statement) string {
	return sqlgen.Fingerprint(append([]sqlgen.Statement{{SQL: "-- database " + database, Params: []any{}}}, shown...))
}

// planAccount checks access and builds the statements of an account change.
func (a *API) planAccount(ctx context.Context, r *http.Request, rc *Req, in *accountRequest) (*accountPlan, error) {
	t, db, err := a.wholeConnectionTarget(ctx, r, rc, in.Database)
	if err != nil {
		return nil, err
	}
	ch := in.Change
	rc.Target += " account:" + accountLabel(ch.Account)
	list, err := t.drv.Accounts(ctx, db)
	if err != nil {
		return nil, dbError(rc, err)
	}
	current := findAccount(list, ch.Account)
	if current == nil && ch.Create == nil {
		return nil, errNotFound
	}
	cache := map[string]bool{}
	roles, err := roleInfos(ctx, rc, t, db, list, ch.Actions, cache)
	if err != nil {
		return nil, err
	}
	input := accounts.Input{Engine: t.drv.Engine(), Database: t.database, Target: current, Roles: roles}
	if current != nil && opensSignIn(ch.Actions) {
		if input.TargetPowerful, err = powerfulRights(ctx, t, db, list, *current, cache); err != nil {
			return nil, dbError(rc, err)
		}
	}
	res, err := accounts.Build(input, ch)
	if err != nil {
		return nil, accountError(err)
	}
	p := &accountPlan{t: t, db: db, res: res, name: ch.Account.Name}
	// The server quotes names and literals, the password hash included.
	if p.conn, err = db.Conn(ctx); err != nil {
		return nil, dbError(rc, err)
	}
	values, err := t.drv.QuoteValues(ctx, p.conn, res.Pending)
	if errors.Is(err, driver.ErrPasswordWouldBeLogged) {
		p.close()
		return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "password_logged", Field: "password", Message: err.Error()}
	}
	if err != nil {
		p.close()
		return nil, dbError(rc, p.redact(err))
	}
	if p.shown, err = accounts.Fill(res, values, true); err != nil {
		p.close()
		return nil, err
	}
	if p.run, err = accounts.Fill(res, values, false); err != nil {
		p.close()
		return nil, err
	}
	rc.Statement = joinStatements(p.shown)
	p.confirm = len(res.Powerful) > 0 || (res.Destructive && t.conn.Environment == data.EnvProduction)
	return p, nil
}

func (a *API) postAccountPreview(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in accountRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	p, err := a.planAccount(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	powerful := p.res.Powerful
	if powerful == nil {
		powerful = []accounts.Powerful{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"statements":       p.shown,
		"fingerprint":      accountFingerprint(p.t.database, p.shown),
		"confirm_required": p.confirm,
		"powerful":         powerful,
		"transactional":    !p.t.drv.DDLCommits(),
	})
	return nil
}

func (a *API) postAccountApply(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in accountRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout+accountTimeout+15*time.Second)
	defer cancel()
	p, err := a.planAccount(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	if in.Fingerprint != accountFingerprint(p.t.database, p.shown) {
		return errorf(http.StatusConflict, "preview_outdated", "the statements differ from the preview; show the preview again")
	}
	if p.confirm && in.Confirm != p.name {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_account", Field: "confirm",
			Message: "type the account name to confirm powerful rights or dropping the account"}
	}
	if err := p.t.drv.SessionTimeout(ctx, p.conn, accountTimeout); err != nil {
		return dbError(rc, err)
	}
	applied, err := runDDL(ctx, p.conn, p.t.drv.DDLCommits(), p.run)
	rc.note("applied", applied)
	if err != nil {
		err = p.redact(err)
		if applied > 0 {
			rc.Result = "error"
			return &Error{Status: http.StatusBadGateway, Code: "ddl_partly_applied", Message: fmt.Sprintf(
				"statement %d of %d failed, the ones before it are saved: %s", applied+1, len(p.run), truncate(err.Error(), 900))}
		}
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"applied": applied})
	return nil
}
