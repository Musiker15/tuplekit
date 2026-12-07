// SPDX-License-Identifier: AGPL-3.0-only

package driver

import (
	"context"
	"errors"
	"regexp"
)

// When a changed setting takes effect.
const (
	AppliesNow         = "now"          // at once (PostgreSQL after the reload Tuplekit runs)
	AppliesNewSessions = "new_sessions" // for sessions that start afterwards
	AppliesRestart     = "restart"      // after the server restarts
	AppliesNever       = "never"        // cannot be changed while the server runs
)

// ConfigSetting is one setting of the database server.
type ConfigSetting struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Unit of Value, such as "kB" or "ms"; empty when it has none.
	Unit     string `json:"unit"`
	Category string `json:"category"`
	// Description is the server's own explanation.
	Description string `json:"description"`
	// Type is bool, integer, real, string or enum.
	Type    string   `json:"type"`
	Options []string `json:"options"`
	Min     string   `json:"min"`
	Max     string   `json:"max"`
	Default string   `json:"default"`
	// Source tells where the value comes from (PostgreSQL: pg_settings.source,
	// MariaDB: GLOBAL_VALUE_ORIGIN).
	Source string `json:"source"`
	// Changed is true when the value is not the server's default.
	Changed bool   `json:"changed"`
	Applies string `json:"applies"`
	// PendingRestart is true when a saved value waits for a restart.
	PendingRestart bool `json:"pending_restart"`
	// List settings take several values separated by commas.
	List bool `json:"list"`
	// Sensitive settings can hold credentials; their value is masked.
	Sensitive bool `json:"sensitive"`
}

// ConfigValue is one value of a setting as it goes into the statement:
// a literal the server quotes, or a keyword or number that the driver
// formatted itself (Raw).
type ConfigValue struct {
	Text string
	Raw  bool
}

// sensitiveName matches setting names that suggest credentials, such as
// wsrep_sst_auth, app.jwt_secret or a key management token.
// Settings about passwords (password_encryption, old_passwords) do not
// match: only a name that ends in password does.
var sensitiveName = regexp.MustCompile(`(?i)(secret|token|passphrase|conninfo|credential|sst_auth|filekey|(^|[._])passw(or)?d$)`)

// SensitiveName tells whether a setting's name suggests it holds
// credentials. Drivers add settings they know of.
func SensitiveName(name string) bool { return sensitiveName.MatchString(name) }

// SensitiveSetting applies SensitiveName to text settings only: a number,
// switch or choice never holds a credential (innodb_ft_min_token_size,
// disconnect_on_expired_password).
func SensitiveSetting(s ConfigSetting) bool { return s.Type == "string" && SensitiveName(s.Name) }

// ErrInvalidValue is a value a setting does not accept.
var ErrInvalidValue = errors.New("invalid value")

// ConfigManager reads the server's settings and checks new values.
type ConfigManager interface {
	// Settings lists the settings the account may see.
	Settings(ctx context.Context, q Querier) ([]ConfigSetting, error)
	// ConfigValues checks a new value for s and returns the values the
	// statement writes. It returns ErrInvalidValue for values that cannot
	// be right; the server checks the rest when the statement runs.
	ConfigValues(s ConfigSetting, value string) ([]ConfigValue, error)
	// ConfigPersists tells whether a change survives a restart (ALTER
	// SYSTEM does, SET GLOBAL does not).
	ConfigPersists() bool
}
