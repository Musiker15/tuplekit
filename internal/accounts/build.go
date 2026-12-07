// SPDX-License-Identifier: AGPL-3.0-only

package accounts

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// Error is a problem with the request.
type Error struct {
	Code  string
	Field string
	Msg   string
}

func (e *Error) Error() string { return e.Msg }

func bad(code, field, format string, args ...any) *Error {
	return &Error{Code: code, Field: field, Msg: fmt.Sprintf(format, args...)}
}

// Action kinds.
const (
	SetAttributes  = "set_attributes"
	SetPassword    = "set_password"
	GrantPrivs     = "grant"
	RevokePrivs    = "revoke"
	GrantRole      = "grant_role"
	RevokeRole     = "revoke_role"
	SetDefaultRole = "set_default_role"
)

// Spec describes a new account.
type Spec struct {
	// Role creates an account that cannot sign in: a PostgreSQL role without
	// LOGIN or a MariaDB role.
	Role     bool   `json:"role"`
	Password string `json:"password"`
	// Attributes are switched on; the others of the engine are off. LOGIN on
	// PostgreSQL follows Role.
	Attributes []string `json:"attributes"`
	// ConnectionLimit is -1 or missing for no limit.
	ConnectionLimit *int `json:"connection_limit"`
	// ValidUntil ends the password's validity (PostgreSQL, RFC 3339).
	ValidUntil string `json:"valid_until"`
}

// Action is one change to an existing (or just created) account.
type Action struct {
	Kind string `json:"kind"`
	// SetAttributes: attributes to switch on (true) or off (false), the
	// connection limit (-1 for none) and the validity ("" for no end).
	Attributes      map[string]bool `json:"attributes,omitempty"`
	ConnectionLimit *int            `json:"connection_limit,omitempty"`
	ValidUntil      *string         `json:"valid_until,omitempty"`
	// SetPassword.
	Password string `json:"password,omitempty"`
	// Grant and Revoke. On Revoke, GrantOption takes back only the right to
	// pass the privileges on.
	Privileges  []string         `json:"privileges,omitempty"`
	Object      driver.ObjectRef `json:"object"`
	GrantOption bool             `json:"grant_option,omitempty"`
	// GrantRole, RevokeRole and SetDefaultRole ("" for none). On RevokeRole,
	// AdminOption takes back only the admin option.
	Role        string `json:"role,omitempty"`
	AdminOption bool   `json:"admin_option,omitempty"`
}

// Change is what the interface sends: create, drop or change one account.
type Change struct {
	Account driver.AccountName `json:"account"`
	Create  *Spec              `json:"create,omitempty"`
	Drop    bool               `json:"drop,omitempty"`
	Actions []Action           `json:"actions,omitempty"`
}

// RoleInfo is a role named in a membership action, looked up by the caller.
type RoleInfo struct {
	Account driver.Account
	// Powerful is true when membership gives powerful rights (PowerfulRole).
	Powerful bool
}

// Input is everything Build needs besides the change.
type Input struct {
	Engine driver.Engine
	// Database is the PostgreSQL database the statements run in; privileges
	// on schemas, tables and sequences apply there.
	Database string
	// Target is the existing account; nil when the change creates it.
	Target *driver.Account
	// Roles holds every existing role by name (on MariaDB: roles only).
	Roles map[string]RoleInfo
	// TargetPowerful is true when the existing account already holds
	// powerful rights, directly or through its roles. Giving it a password,
	// LOGIN or unlocking it then hands those rights to whoever signs in.
	TargetPowerful bool
}

// Powerful names something in a change that needs confirmation.
type Powerful struct {
	// Kind is attribute, privilege or role for rights being granted,
	// takeover for a way to sign in as an account that already holds
	// powerful rights, and current for changes that can lock the
	// connection's own account out.
	Kind   string            `json:"kind"`
	Name   string            `json:"name"`
	Object *driver.ObjectRef `json:"object,omitempty"`
}

// Result holds the statements of a change.
type Result struct {
	// Statements contain placeholders until Fill puts in the server's text
	// for Pending.
	Statements []sqlgen.Statement
	Pending    []driver.QuoteItem
	// Secret marks the pending values that are password hashes; they are
	// masked in everything shown or logged.
	Secret []bool
	// Powerful lists what gives rights over the server or other accounts.
	Powerful []Powerful
	// Destructive is true when the account is dropped.
	Destructive bool
}

// Mask replaces password hashes in shown and logged statements.
const Mask = "'********'"

// Limits of a change.
const (
	maxActions     = 100
	maxPrivileges  = 50
	maxPasswordLen = 1024
	maxConnLimit   = 1000000
	pgMaxName      = 63 // NAMEDATALEN - 1; longer names are truncated by the server
	mariaMaxName   = 128
	mariaMaxHost   = 255
)

type builder struct {
	in  Input
	cat Catalog
	res Result
	// acct is the SQL of the account, with placeholders.
	acct string
}

func placeholder(i int) string { return "\x00" + strconv.Itoa(i) + "\x00" }

func (b *builder) pend(kind driver.QuoteKind, v string, secret bool) string {
	b.res.Pending = append(b.res.Pending, driver.QuoteItem{Kind: kind, Value: v})
	b.res.Secret = append(b.res.Secret, secret)
	return placeholder(len(b.res.Pending) - 1)
}

func (b *builder) add(sql string) {
	b.res.Statements = append(b.res.Statements, sqlgen.Statement{SQL: sql, Params: []any{}})
}

func checkText(s, field string, maxLen int) error {
	if s == "" {
		return bad("invalid_value", field, "%s is required", field)
	}
	if strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
		return bad("invalid_value", field, "%s contains a NUL character or invalid UTF-8", field)
	}
	if utf8.RuneCountInString(s) > maxLen {
		return bad("invalid_value", field, "%s is longer than %d characters", field, maxLen)
	}
	return nil
}

func (b *builder) ident(s, field string) (string, error) {
	if err := checkText(s, field, mariaMaxName); err != nil {
		return "", err
	}
	if b.in.Engine == driver.Postgres && len(s) > pgMaxName {
		return "", bad("invalid_value", field, "%s is longer than %d bytes", field, pgMaxName)
	}
	return b.pend(driver.QuoteIdent, s, false), nil
}

func (b *builder) literal(s string) string { return b.pend(driver.QuoteLiteral, s, false) }

// roleRef is how a role is named in GRANT role and SET DEFAULT ROLE.
func (b *builder) roleRef(name, field string) (string, error) {
	if b.in.Engine == driver.MariaDB {
		if err := checkText(name, field, mariaMaxName); err != nil {
			return "", err
		}
		return b.literal(name), nil
	}
	return b.ident(name, field)
}

// account checks the account name and sets b.acct.
func (b *builder) account(n driver.AccountName, role bool) error {
	if b.in.Engine == driver.Postgres {
		if n.Host != "" {
			return bad("invalid_value", "host", "PostgreSQL accounts have no host")
		}
		q, err := b.ident(n.Name, "name")
		b.acct = q
		return err
	}
	if err := checkText(n.Name, "name", mariaMaxName); err != nil {
		return err
	}
	if role {
		if n.Host != "" {
			return bad("invalid_value", "host", "MariaDB roles have no host")
		}
		b.acct = b.literal(n.Name)
		return nil
	}
	if err := checkText(n.Host, "host", mariaMaxHost); err != nil {
		return err
	}
	b.acct = b.literal(n.Name) + "@" + b.literal(n.Host)
	return nil
}

func (b *builder) password(pw string) (string, error) {
	if pw == "" {
		return "", bad("invalid_value", "password", "password is required")
	}
	if len(pw) > maxPasswordLen || strings.ContainsRune(pw, 0) {
		return "", bad("invalid_value", "password", "the password is longer than %d bytes or contains a NUL character", maxPasswordLen)
	}
	if b.in.Engine == driver.MariaDB {
		// MariaDB computes the mysql_native_password hash itself, on a
		// connection kept out of its logs.
		return b.pend(driver.QuotePassword, pw, true), nil
	}
	v, err := ScramVerifier(pw)
	if err != nil {
		return "", err
	}
	return b.pend(driver.QuoteLiteral, v, true), nil
}

func (b *builder) connLimit(n int) (int, error) {
	if n < -1 || n > maxConnLimit {
		return 0, bad("invalid_value", "connection_limit", "the connection limit must be between -1 and %d", maxConnLimit)
	}
	return n, nil
}

// validUntil turns an RFC 3339 time (or "" for no end) into SQL.
func (b *builder) validUntil(s string) (string, error) {
	if s == "" {
		return "'infinity'", nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "", bad("invalid_value", "valid_until", "valid_until must be a time like 2027-01-31T23:59:59Z")
	}
	return b.literal(t.UTC().Format("2006-01-02 15:04:05Z07:00")), nil
}

func (b *builder) powerful(kind, name string, obj *driver.ObjectRef) {
	b.res.Powerful = append(b.res.Powerful, Powerful{Kind: kind, Name: name, Object: obj})
}

// Build checks a change and returns its statements.
func Build(in Input, ch Change) (Result, error) {
	b := &builder{in: in, cat: CatalogFor(in.Engine)}
	if in.Engine != driver.Postgres && in.Engine != driver.MariaDB {
		return Result{}, bad("invalid_value", "engine", "unknown engine")
	}
	if len(ch.Actions) > maxActions {
		return Result{}, bad("invalid_value", "actions", "at most %d changes at once", maxActions)
	}
	switch {
	case ch.Create != nil:
		if ch.Drop {
			return Result{}, bad("invalid_value", "drop", "an account cannot be created and dropped at once")
		}
		if in.Target != nil {
			return Result{}, bad("account_exists", "name", "an account with this name already exists")
		}
		if err := b.account(ch.Account, ch.Create.Role && in.Engine == driver.MariaDB); err != nil {
			return Result{}, err
		}
		if err := b.create(ch.Create); err != nil {
			return Result{}, err
		}
		in.Target = &driver.Account{AccountName: ch.Account, Role: ch.Create.Role}
		b.in.Target = in.Target
	case in.Target == nil:
		return Result{}, bad("unknown_account", "name", "the account does not exist")
	default:
		if in.Target.System {
			return Result{}, bad("system_account", "name", "accounts of the server itself cannot be changed here")
		}
		if err := b.account(in.Target.AccountName, in.Target.Role && in.Engine == driver.MariaDB); err != nil {
			return Result{}, err
		}
	}
	if ch.Drop {
		if len(ch.Actions) > 0 {
			return Result{}, bad("invalid_value", "actions", "an account that is dropped cannot be changed")
		}
		b.drop()
		return b.res, nil
	}
	if ch.Create == nil && len(ch.Actions) == 0 {
		return Result{}, bad("invalid_value", "actions", "nothing to change")
	}
	for i, a := range ch.Actions {
		if err := b.action(a); err != nil {
			var e *Error
			if errors.As(err, &e) {
				e.Msg = fmt.Sprintf("change %d: %s", i+1, e.Msg)
			}
			return Result{}, err
		}
	}
	return b.res, nil
}

func (b *builder) create(s *Spec) error {
	on := map[string]bool{}
	for _, a := range s.Attributes {
		if !b.cat.hasAttribute(a) || a == driver.AttrLogin {
			return bad("invalid_attribute", "attributes", "unknown attribute %q", a)
		}
		on[a] = true
	}
	limit := -1
	if s.ConnectionLimit != nil {
		var err error
		if limit, err = b.connLimit(*s.ConnectionLimit); err != nil {
			return err
		}
	}
	if b.in.Engine == driver.Postgres {
		on[driver.AttrLogin] = !s.Role
		sql := "CREATE ROLE " + b.acct + " WITH " + b.pgAttributes(on, true)
		if limit != -1 {
			sql += " CONNECTION LIMIT " + strconv.Itoa(limit)
		}
		if s.ValidUntil != "" {
			v, err := b.validUntil(s.ValidUntil)
			if err != nil {
				return err
			}
			sql += " VALID UNTIL " + v
		}
		if s.Password != "" {
			pw, err := b.password(s.Password)
			if err != nil {
				return err
			}
			sql += " PASSWORD " + pw
		}
		b.add(sql)
		return nil
	}
	if s.ValidUntil != "" {
		return bad("invalid_value", "valid_until", "MariaDB has no validity date for accounts")
	}
	if s.Role {
		if s.Password != "" || len(on) > 0 || limit != -1 {
			return bad("invalid_value", "role", "a MariaDB role has no password, attributes or connection limit")
		}
		b.add("CREATE ROLE " + b.acct)
		return nil
	}
	sql := "CREATE USER " + b.acct
	if s.Password != "" {
		pw, err := b.password(s.Password)
		if err != nil {
			return err
		}
		sql += " IDENTIFIED BY PASSWORD " + pw
	}
	sql += mariaOptions(limit, on)
	b.add(sql)
	return nil
}

// pgAttributes writes role attributes; all of them on creation, only the
// changed ones otherwise.
func (b *builder) pgAttributes(set map[string]bool, all bool) string {
	var parts []string
	for _, a := range b.cat.Attributes {
		v, ok := set[a.Name]
		if !ok && !all {
			continue
		}
		if v && b.cat.Powerful[a.Name] {
			b.powerful("attribute", a.Name, nil)
		}
		kw := strings.ToUpper(a.Name)
		if !v {
			kw = "NO" + kw
		}
		parts = append(parts, kw)
	}
	return strings.Join(parts, " ")
}

// mariaOptions writes the resource and lock options of CREATE USER.
func mariaOptions(limit int, set map[string]bool) string {
	var sql string
	if limit != -1 {
		sql += " WITH MAX_USER_CONNECTIONS " + strconv.Itoa(limit)
	}
	if set[driver.AttrLocked] {
		sql += " ACCOUNT LOCK"
	}
	if set[driver.AttrPasswordExpired] {
		sql += " PASSWORD EXPIRE"
	}
	return sql
}

func (b *builder) drop() {
	b.res.Destructive = true
	b.current()
	switch {
	case b.in.Engine == driver.Postgres:
		b.add("DROP ROLE " + b.acct)
	case b.in.Target.Role:
		b.add("DROP ROLE " + b.acct)
	default:
		b.add("DROP USER " + b.acct)
	}
}

func (b *builder) action(a Action) error {
	t := b.in.Target
	mariaRole := b.in.Engine == driver.MariaDB && t.Role
	switch a.Kind {
	case SetAttributes:
		return b.setAttributes(a, mariaRole)
	case SetPassword:
		if mariaRole {
			return bad("invalid_value", "password", "a MariaDB role has no password")
		}
		var chain []string
		if b.in.Engine == driver.MariaDB {
			for _, p := range t.AuthPlugins {
				switch p {
				case "mysql_native_password":
					chain = append(chain, "mysql_native_password USING ")
				case "unix_socket":
					chain = append(chain, "unix_socket")
				default:
					return bad("unsupported_auth", "password", "the account signs in with %s; change its password in the SQL editor", p)
				}
			}
			if len(chain) == 0 {
				chain = []string{"mysql_native_password USING "}
			}
		}
		pw, err := b.password(a.Password)
		if err != nil {
			return err
		}
		b.takeover()
		b.current()
		if b.in.Engine == driver.Postgres {
			b.add("ALTER ROLE " + b.acct + " PASSWORD " + pw)
		} else {
			// ALTER USER IDENTIFIED replaces the whole chain of sign-in
			// methods, so the chain is written again as it is, with the new
			// hash. That keeps unix_socket for root on Debian.
			for i, c := range chain {
				if strings.HasSuffix(c, "USING ") {
					chain[i] = c + pw
				}
			}
			if !strings.Contains(strings.Join(chain, " OR "), pw) {
				chain = append(chain, "mysql_native_password USING "+pw)
			}
			b.add("ALTER USER " + b.acct + " IDENTIFIED VIA " + strings.Join(chain, " OR "))
		}
		return nil
	case GrantPrivs, RevokePrivs:
		return b.privileges(a)
	case GrantRole, RevokeRole:
		return b.membership(a)
	case SetDefaultRole:
		if b.in.Engine != driver.MariaDB || t.Role {
			return bad("invalid_value", "role", "only MariaDB users have a default role")
		}
		if a.Role == "" {
			b.add("SET DEFAULT ROLE NONE FOR " + b.acct)
			return nil
		}
		if _, ok := b.in.Roles[a.Role]; !ok {
			return bad("unknown_role", "role", "the role does not exist")
		}
		r, err := b.roleRef(a.Role, "role")
		if err != nil {
			return err
		}
		b.add("SET DEFAULT ROLE " + r + " FOR " + b.acct)
		return nil
	}
	return bad("invalid_value", "kind", "unknown change %q", a.Kind)
}

// takeover marks a way to sign in as an account with powerful rights.
func (b *builder) takeover() {
	if b.in.TargetPowerful {
		b.powerful("takeover", b.in.Target.Name, nil)
	}
}

// current marks a change that can lock the connection out of its own account.
func (b *builder) current() {
	if b.in.Target != nil && b.in.Target.Current {
		b.powerful("current", b.in.Target.Name, nil)
	}
}

func (b *builder) setAttributes(a Action, mariaRole bool) error {
	if len(a.Attributes) == 0 && a.ConnectionLimit == nil && a.ValidUntil == nil {
		return bad("invalid_value", "attributes", "nothing to change")
	}
	for name := range a.Attributes {
		if !b.cat.hasAttribute(name) {
			return bad("invalid_attribute", "attributes", "unknown attribute %q", name)
		}
	}
	limit := -2 // unchanged
	if a.ConnectionLimit != nil {
		var err error
		if limit, err = b.connLimit(*a.ConnectionLimit); err != nil {
			return err
		}
	}
	if login, ok := a.Attributes[driver.AttrLogin]; ok && b.in.Engine == driver.Postgres {
		if login {
			b.takeover()
		} else {
			b.current()
		}
	}
	if locked, ok := a.Attributes[driver.AttrLocked]; ok && b.in.Engine == driver.MariaDB {
		if locked {
			b.current()
		} else {
			b.takeover()
		}
	}
	if b.in.Engine == driver.Postgres {
		sql := "ALTER ROLE " + b.acct + " WITH"
		if attrs := b.pgAttributes(a.Attributes, false); attrs != "" {
			sql += " " + attrs
		}
		if limit != -2 {
			sql += " CONNECTION LIMIT " + strconv.Itoa(limit)
		}
		if a.ValidUntil != nil {
			v, err := b.validUntil(*a.ValidUntil)
			if err != nil {
				return err
			}
			sql += " VALID UNTIL " + v
		}
		b.add(sql)
		return nil
	}
	if mariaRole {
		return bad("invalid_value", "attributes", "a MariaDB role has no attributes or connection limit")
	}
	if a.ValidUntil != nil {
		return bad("invalid_value", "valid_until", "MariaDB has no validity date for accounts")
	}
	if v, ok := a.Attributes[driver.AttrPasswordExpired]; ok && !v {
		return bad("invalid_attribute", "attributes", "an expired password ends with a new password")
	}
	sql := "ALTER USER " + b.acct
	if limit != -2 {
		if limit == -1 {
			limit = 0
		}
		sql += " WITH MAX_USER_CONNECTIONS " + strconv.Itoa(limit)
	}
	if v, ok := a.Attributes[driver.AttrLocked]; ok {
		if v {
			sql += " ACCOUNT LOCK"
		} else {
			sql += " ACCOUNT UNLOCK"
		}
	}
	if a.Attributes[driver.AttrPasswordExpired] {
		sql += " PASSWORD EXPIRE"
	}
	b.add(sql)
	return nil
}

// object writes the ON part of GRANT and REVOKE.
func (b *builder) object(o driver.ObjectRef) (string, error) {
	pg := b.in.Engine == driver.Postgres
	inDatabase := func() error {
		if o.Database != "" && o.Database != b.in.Database {
			return bad("invalid_object", "object", "privileges on schemas, tables and sequences can only be changed in the database that is open")
		}
		return nil
	}
	switch {
	case o.Kind == driver.ObjGlobal && !pg:
		return "*.*", nil
	case o.Kind == driver.ObjDatabase:
		db, err := b.ident(o.Database, "object.database")
		if err != nil {
			return "", err
		}
		if pg {
			return "DATABASE " + db, nil
		}
		return db + ".*", nil
	case o.Kind == driver.ObjTable && !pg:
		db, err := b.ident(o.Database, "object.database")
		if err != nil {
			return "", err
		}
		t, err := b.ident(o.Name, "object.name")
		if err != nil {
			return "", err
		}
		return db + "." + t, nil
	case pg && (o.Kind == driver.ObjSchema || o.Kind == driver.ObjAllTables || o.Kind == driver.ObjAllSequences):
		if err := inDatabase(); err != nil {
			return "", err
		}
		s, err := b.ident(o.Schema, "object.schema")
		if err != nil {
			return "", err
		}
		switch o.Kind {
		case driver.ObjSchema:
			return "SCHEMA " + s, nil
		case driver.ObjAllTables:
			return "ALL TABLES IN SCHEMA " + s, nil
		}
		return "ALL SEQUENCES IN SCHEMA " + s, nil
	case pg && (o.Kind == driver.ObjTable || o.Kind == driver.ObjSequence):
		if err := inDatabase(); err != nil {
			return "", err
		}
		s, err := b.ident(o.Schema, "object.schema")
		if err != nil {
			return "", err
		}
		t, err := b.ident(o.Name, "object.name")
		if err != nil {
			return "", err
		}
		kw := "TABLE "
		if o.Kind == driver.ObjSequence {
			kw = "SEQUENCE "
		}
		return kw + s + "." + t, nil
	}
	return "", bad("invalid_object", "object", "unknown object kind %q", o.Kind)
}

func (b *builder) privileges(a Action) error {
	grant := a.Kind == GrantPrivs
	if len(a.Privileges) > maxPrivileges {
		return bad("invalid_privilege", "privileges", "at most %d privileges at once", maxPrivileges)
	}
	mariaGrantOption := !grant && a.GrantOption && b.in.Engine == driver.MariaDB
	if len(a.Privileges) == 0 && !mariaGrantOption {
		return bad("invalid_privilege", "privileges", "choose at least one privilege")
	}
	if mariaGrantOption && len(a.Privileges) > 0 {
		return bad("invalid_privilege", "privileges", "MariaDB takes back the grant option for all privileges of an object at once")
	}
	seen := map[string]bool{}
	var names []string
	for _, requested := range a.Privileges {
		p, ok := b.cat.privilege(a.Object.Kind, requested)
		if !ok {
			return bad("invalid_privilege", "privileges", "%q cannot be granted on this kind of object", requested)
		}
		if !seen[p] {
			seen[p] = true
			names = append(names, p)
		}
	}
	if _, ok := driver.DefaultKinds[a.Object.Kind]; ok {
		return b.defaultPrivileges(a, names, grant)
	}
	on, err := b.object(a.Object)
	if err != nil {
		return err
	}
	if grant {
		obj := a.Object
		for _, p := range names {
			if PowerfulGrant(b.in.Engine, driver.Grant{Object: obj, Privilege: p, GrantOption: a.GrantOption}) {
				b.powerful("privilege", p, &obj)
			}
		}
		sql := "GRANT " + strings.Join(names, ", ") + " ON " + on + " TO " + b.acct
		if a.GrantOption {
			sql += " WITH GRANT OPTION"
		}
		b.add(sql)
		return nil
	}
	switch {
	case mariaGrantOption:
		b.add("REVOKE GRANT OPTION ON " + on + " FROM " + b.acct)
	case a.GrantOption:
		b.add("REVOKE GRANT OPTION FOR " + strings.Join(names, ", ") + " ON " + on + " FROM " + b.acct)
	default:
		b.add("REVOKE " + strings.Join(names, ", ") + " ON " + on + " FROM " + b.acct)
	}
	return nil
}

// defaultPrivileges grants or revokes privileges on objects a role creates
// from now on (ALTER DEFAULT PRIVILEGES, PostgreSQL). They hold in the
// database that is open, in one schema or, without a schema, in all of them.
func (b *builder) defaultPrivileges(a Action, names []string, grant bool) error {
	o := a.Object
	if b.in.Engine != driver.Postgres {
		return bad("invalid_object", "object", "default privileges exist on PostgreSQL only")
	}
	if o.Database != "" && o.Database != b.in.Database {
		return bad("invalid_object", "object", "default privileges can only be changed in the database that is open")
	}
	if _, ok := b.in.Roles[o.Name]; !ok {
		return bad("unknown_role", "object.name", "the role whose new objects get the privileges does not exist")
	}
	owner, err := b.roleRef(o.Name, "object.name")
	if err != nil {
		return err
	}
	sql := "ALTER DEFAULT PRIVILEGES FOR ROLE " + owner
	if o.Schema != "" {
		if o.Kind == driver.ObjDefaultSchemas {
			return bad("invalid_object", "object.schema", "default privileges on schemas hold in the whole database")
		}
		s, err := b.ident(o.Schema, "object.schema")
		if err != nil {
			return err
		}
		sql += " IN SCHEMA " + s
	}
	on := driver.DefaultKinds[o.Kind]
	switch {
	case grant:
		sql += " GRANT " + strings.Join(names, ", ") + " ON " + on + " TO " + b.acct
		if a.GrantOption {
			sql += " WITH GRANT OPTION"
		}
	case a.GrantOption:
		sql += " REVOKE GRANT OPTION FOR " + strings.Join(names, ", ") + " ON " + on + " FROM " + b.acct
	default:
		sql += " REVOKE " + strings.Join(names, ", ") + " ON " + on + " FROM " + b.acct
	}
	b.add(sql)
	return nil
}

func (b *builder) membership(a Action) error {
	info, ok := b.in.Roles[a.Role]
	if !ok {
		return bad("unknown_role", "role", "the role does not exist")
	}
	if info.Account.AccountName == b.in.Target.AccountName {
		return bad("invalid_value", "role", "an account cannot be a member of itself")
	}
	r, err := b.roleRef(a.Role, "role")
	if err != nil {
		return err
	}
	if a.Kind == GrantRole {
		if info.Powerful {
			b.powerful("role", a.Role, nil)
		}
		sql := "GRANT " + r + " TO " + b.acct
		if a.AdminOption {
			sql += " WITH ADMIN OPTION"
		}
		b.add(sql)
		return nil
	}
	if a.AdminOption {
		b.add("REVOKE ADMIN OPTION FOR " + r + " FROM " + b.acct)
	} else {
		b.add("REVOKE " + r + " FROM " + b.acct)
	}
	return nil
}

// Fill puts the server's text for the pending values into the statements.
// With mask, password hashes become Mask, for everything that is shown or
// logged.
func Fill(res Result, values []string, mask bool) ([]sqlgen.Statement, error) {
	if len(values) != len(res.Pending) {
		return nil, fmt.Errorf("the server returned %d values for %d", len(values), len(res.Pending))
	}
	vals := values
	if mask {
		vals = make([]string, len(values))
		for i, v := range values {
			if res.Secret[i] {
				v = Mask
			}
			vals[i] = v
		}
	}
	out := make([]sqlgen.Statement, len(res.Statements))
	for i, st := range res.Statements {
		var sb strings.Builder
		rest := st.SQL
		for {
			start := strings.IndexByte(rest, 0)
			if start < 0 {
				sb.WriteString(rest)
				break
			}
			end := strings.IndexByte(rest[start+1:], 0)
			if end < 0 {
				return nil, fmt.Errorf("broken placeholder")
			}
			n, err := strconv.Atoi(rest[start+1 : start+1+end])
			if err != nil || n < 0 || n >= len(vals) {
				return nil, fmt.Errorf("broken placeholder")
			}
			sb.WriteString(rest[:start])
			sb.WriteString(vals[n])
			rest = rest[start+1+end+1:]
		}
		out[i] = sqlgen.Statement{SQL: sb.String(), Params: []any{}}
	}
	return out, nil
}
