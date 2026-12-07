// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Musiker15/tuplekit/internal/driver"
)

var _ driver.ConfigManager = Driver{}

// sensitiveSettings can hold passwords or commands with credentials.
var sensitiveSettings = map[string]bool{
	"primary_conninfo": true, "ssl_passphrase_command": true, "archive_command": true,
	"restore_command": true, "archive_cleanup_command": true, "recovery_end_command": true,
}

// configQuery reads reset_val, the value the server gives a new session,
// so settings that Tuplekit's own connection changes (search_path, time
// zone, timeouts) show the server's value.
const configQuery = `
SELECT name, coalesce(reset_val, ''), coalesce(unit, ''), coalesce(category, ''),
       coalesce(short_desc, '') || coalesce(' ' || extra_desc, ''),
       vartype, coalesce(to_json(enumvals)::text, '[]'),
       coalesce(min_val, ''), coalesce(max_val, ''), coalesce(boot_val, ''),
       CASE WHEN source IN ('client', 'session') THEN '' ELSE source END,
       context, pending_restart
FROM pg_settings
ORDER BY name`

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
		var options, context string
		if err := rows.Scan(&s.Name, &s.Value, &s.Unit, &s.Category, &s.Description, &s.Type, &options,
			&s.Min, &s.Max, &s.Default, &s.Source, &context, &s.PendingRestart); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(options), &s.Options); err != nil {
			return nil, err
		}
		if s.Options == nil {
			s.Options = []string{}
		}
		s.Changed = s.Value != s.Default
		s.List = listSettings[s.Name]
		s.Sensitive = sensitiveSettings[s.Name] || driver.SensitiveName(s.Name)
		if s.Sensitive && s.Value != "" {
			s.Value = "********"
		}
		switch context {
		case "internal":
			s.Applies = driver.AppliesNever
		case "postmaster":
			s.Applies = driver.AppliesRestart
		case "backend", "superuser-backend":
			s.Applies = driver.AppliesNewSessions
		default: // sighup, superuser, user: Tuplekit reloads the configuration
			s.Applies = driver.AppliesNow
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

var pgBool = map[string]string{
	"on": "on", "true": "on", "yes": "on", "1": "on",
	"off": "off", "false": "off", "no": "off", "0": "off",
}

// ConfigValues implements driver.ConfigManager. ALTER SYSTEM takes every
// value as a string literal and the server checks numbers and units.
func (Driver) ConfigValues(s driver.ConfigSetting, value string) ([]driver.ConfigValue, error) {
	if len(value) > 4096 || strings.ContainsRune(value, 0) || !utf8.ValidString(value) {
		return nil, fmt.Errorf("%w: at most 4096 bytes of text", driver.ErrInvalidValue)
	}
	switch {
	case s.List:
		names, ok := splitGUCList(value)
		if !ok {
			return nil, fmt.Errorf("%w: write the names separated by commas, in double quotes when they contain capitals", driver.ErrInvalidValue)
		}
		// An empty list would be written as "" (one empty name), which
		// a preload setting cannot load at startup.
		if len(names) == 0 {
			return nil, fmt.Errorf("%w: name at least one entry, or reset the setting to its default", driver.ErrInvalidValue)
		}
		out := make([]driver.ConfigValue, len(names))
		for i, n := range names {
			out[i] = driver.ConfigValue{Text: n}
		}
		return out, nil
	case s.Type == "bool":
		v, ok := pgBool[strings.ToLower(strings.TrimSpace(value))]
		if !ok {
			return nil, fmt.Errorf("%w: on or off", driver.ErrInvalidValue)
		}
		return []driver.ConfigValue{{Text: v}}, nil
	case s.Type == "enum":
		i := slices.IndexFunc(s.Options, func(o string) bool { return strings.EqualFold(o, strings.TrimSpace(value)) })
		if i < 0 {
			return nil, fmt.Errorf("%w: one of %s", driver.ErrInvalidValue, strings.Join(s.Options, ", "))
		}
		return []driver.ConfigValue{{Text: s.Options[i]}}, nil
	}
	return []driver.ConfigValue{{Text: value}}, nil
}

// ConfigPersists implements driver.ConfigManager: ALTER SYSTEM writes
// postgresql.auto.conf.
func (Driver) ConfigPersists() bool { return true }
