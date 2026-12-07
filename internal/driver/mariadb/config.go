// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Musiker15/tuplekit/internal/driver"
)

var _ driver.ConfigManager = Driver{}

// configQuery lists the variables with a global value. SESSION ONLY
// variables belong to one connection and are left out.
const configQuery = `
SELECT LOWER(VARIABLE_NAME), COALESCE(GLOBAL_VALUE, ''), VARIABLE_TYPE, COALESCE(VARIABLE_COMMENT, ''),
       COALESCE(ENUM_VALUE_LIST, ''), COALESCE(NUMERIC_MIN_VALUE, ''), COALESCE(NUMERIC_MAX_VALUE, ''),
       COALESCE(DEFAULT_VALUE, ''), COALESCE(GLOBAL_VALUE_ORIGIN, ''), VARIABLE_SCOPE, READ_ONLY
FROM information_schema.SYSTEM_VARIABLES
WHERE VARIABLE_SCOPE <> 'SESSION ONLY'
ORDER BY VARIABLE_NAME`

// Settings implements driver.ConfigManager.
func (Driver) Settings(ctx context.Context, q driver.Querier) ([]driver.ConfigSetting, error) {
	rows, err := q.QueryContext(ctx, configQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.ConfigSetting{}
	for rows.Next() {
		var s driver.ConfigSetting
		var typ, options, scope, readOnly string
		if err := rows.Scan(&s.Name, &s.Value, &typ, &s.Description, &options, &s.Min, &s.Max,
			&s.Default, &s.Source, &scope, &readOnly); err != nil {
			return nil, err
		}
		s.Type = configType(typ)
		s.Options = []string{}
		if s.Type == "enum" && options != "" {
			s.Options = strings.Split(options, ",")
		}
		if s.Type != "integer" && s.Type != "real" {
			s.Min, s.Max = "", ""
		}
		// SET GLOBAL ... = DEFAULT leaves the origin at SQL, so compare values.
		s.Changed = !strings.EqualFold(s.Value, s.Default)
		// Compare before masking, or every masked setting looks changed.
		if s.Sensitive = driver.SensitiveSetting(s); s.Sensitive && s.Value != "" {
			s.Value = "********"
		}
		switch {
		case readOnly == "YES":
			s.Applies = driver.AppliesNever
		case scope == "SESSION":
			s.Applies = driver.AppliesNewSessions
		default:
			s.Applies = driver.AppliesNow
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func configType(t string) string {
	switch {
	case t == "BOOLEAN":
		return "bool"
	case strings.HasPrefix(t, "INT"), strings.HasPrefix(t, "BIGINT"):
		return "integer"
	case t == "DOUBLE":
		return "real"
	case t == "ENUM":
		return "enum"
	}
	return "string" // VARCHAR, SET, FLAGSET
}

var mariaBool = map[string]string{
	"on": "ON", "true": "ON", "1": "ON", "yes": "ON",
	"off": "OFF", "false": "OFF", "0": "OFF", "no": "OFF",
}

// ConfigValues implements driver.ConfigManager. SET GLOBAL needs numbers
// and ON or OFF unquoted; Tuplekit parses them and writes them itself, so
// no text from the request reaches the statement. Everything else is a
// literal the server quotes.
func (Driver) ConfigValues(s driver.ConfigSetting, value string) ([]driver.ConfigValue, error) {
	if len(value) > 4096 || strings.ContainsRune(value, 0) || !utf8.ValidString(value) {
		return nil, fmt.Errorf("%w: at most 4096 bytes of text", driver.ErrInvalidValue)
	}
	v := strings.TrimSpace(value)
	switch s.Type {
	case "bool":
		b, ok := mariaBool[strings.ToLower(v)]
		if !ok {
			return nil, fmt.Errorf("%w: ON or OFF", driver.ErrInvalidValue)
		}
		return []driver.ConfigValue{{Text: b, Raw: true}}, nil
	case "integer":
		n, ok := new(big.Int).SetString(v, 10)
		if !ok {
			return nil, fmt.Errorf("%w: a whole number", driver.ErrInvalidValue)
		}
		if err := inRange(new(big.Float).SetInt(n), s); err != nil {
			return nil, err
		}
		return []driver.ConfigValue{{Text: n.String(), Raw: true}}, nil
	case "real":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("%w: a number", driver.ErrInvalidValue)
		}
		if err := inRange(big.NewFloat(f), s); err != nil {
			return nil, err
		}
		return []driver.ConfigValue{{Text: strconv.FormatFloat(f, 'f', -1, 64), Raw: true}}, nil
	case "enum":
		i := slices.IndexFunc(s.Options, func(o string) bool { return strings.EqualFold(o, v) })
		if i < 0 {
			return nil, fmt.Errorf("%w: one of %s", driver.ErrInvalidValue, strings.Join(s.Options, ", "))
		}
		return []driver.ConfigValue{{Text: s.Options[i]}}, nil
	}
	return []driver.ConfigValue{{Text: value}}, nil
}

// inRange checks a number against the variable's limits, when it has any.
func inRange(n *big.Float, s driver.ConfigSetting) error {
	for _, l := range []struct {
		bound string
		bad   func(c int) bool
	}{{s.Min, func(c int) bool { return c < 0 }}, {s.Max, func(c int) bool { return c > 0 }}} {
		if l.bound == "" {
			continue
		}
		b, ok := new(big.Float).SetString(l.bound)
		if ok && l.bad(n.Cmp(b)) {
			return fmt.Errorf("%w: from %s to %s", driver.ErrInvalidValue, s.Min, s.Max)
		}
	}
	return nil
}

// ConfigPersists implements driver.ConfigManager: SET GLOBAL lasts until
// the server restarts.
func (Driver) ConfigPersists() bool { return false }
