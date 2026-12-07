// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import (
	"regexp"
	"strings"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// rawConfigValue is what a driver may write into SET GLOBAL itself: a
// number or ON and OFF. Anything else must be a literal the server quotes.
var rawConfigValue = regexp.MustCompile(`^(-?[0-9]+(\.[0-9]+)?|ON|OFF)$`)

// WriteConfig builds the statements that set a server setting, or reset
// it to the server's default. The caller found s in the server's list and
// checked the values with the driver.
func WriteConfig(d driver.Driver, s driver.ConfigSetting, values []driver.ConfigValue, reset bool) (Result, error) {
	b := &builder{d: d, engine: d.Engine()}
	if s.Name == "" {
		return Result{}, bad("invalid_name", "name", "name is required")
	}
	if !reset && len(values) == 0 {
		return Result{}, bad("invalid_value", "value", "a value is required")
	}
	value := func(v driver.ConfigValue) (string, error) {
		if !v.Raw {
			return b.pend(driver.QuoteLiteral, v.Text), nil
		}
		if b.engine != driver.MariaDB || !rawConfigValue.MatchString(v.Text) {
			return "", bad("invalid_value", "value", "the value must be quoted")
		}
		return v.Text, nil
	}
	switch b.engine {
	case driver.Postgres:
		// A setting of an extension has a dot in its name: two identifiers.
		parts := strings.Split(s.Name, ".")
		for i, p := range parts {
			parts[i] = b.pend(driver.QuoteIdent, p)
		}
		name := strings.Join(parts, ".")
		if reset {
			b.add("ALTER SYSTEM RESET " + name)
		} else {
			list := make([]string, len(values))
			for i, v := range values {
				var err error
				if list[i], err = value(v); err != nil {
					return Result{}, err
				}
			}
			b.add("ALTER SYSTEM SET " + name + " = " + strings.Join(list, ", "))
		}
		// ALTER SYSTEM only writes postgresql.auto.conf; the reload makes
		// settings that need no restart take effect.
		b.add("SELECT pg_reload_conf()")
	default:
		name := b.pend(driver.QuoteIdent, s.Name)
		if reset {
			b.add("SET GLOBAL " + name + " = DEFAULT")
			break
		}
		if len(values) != 1 {
			return Result{}, bad("invalid_value", "value", "a variable takes one value")
		}
		v, err := value(values[0])
		if err != nil {
			return Result{}, err
		}
		b.add("SET GLOBAL " + name + " = " + v)
	}
	res := Result{Statements: b.out, Pending: b.pending}
	if err := checkPlaceholders(res); err != nil {
		return Result{}, err
	}
	return res, nil
}
