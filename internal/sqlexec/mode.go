// SPDX-License-Identifier: AGPL-3.0-only

package sqlexec

import (
	"regexp"
	"strings"
)

// Mode is the part of a session's settings that changes how the server
// reads SQL text. The zero value is the default of both servers.
type Mode struct {
	// BackslashStrings: PostgreSQL with standard_conforming_strings off
	// reads backslash escapes in '...'.
	BackslashStrings bool
	// NoBackslashEscapes: MariaDB's sql_mode NO_BACKSLASH_ESCAPES, where a
	// backslash in a string is an ordinary character.
	NoBackslashEscapes bool
	// AnsiQuotes: MariaDB's sql_mode ANSI_QUOTES, where "..." quotes a name
	// and a backslash in it is an ordinary character.
	AnsiQuotes bool
}

// allModes lists every mode that reads SQL differently.
func allModes(syn Syntax) []Mode {
	if syn == Postgres {
		return []Mode{{}, {BackslashStrings: true}}
	}
	return []Mode{{}, {NoBackslashEscapes: true}, {AnsiQuotes: true}, {NoBackslashEscapes: true, AnsiQuotes: true}}
}

// AllModes is the set of modes to assume when a session's mode is unknown.
func AllModes(syn Syntax) []Mode { return allModes(syn) }

var (
	mariaModeName = regexp.MustCompile(`(?i)\bsql_mode\b`)
	pgModeName    = regexp.MustCompile(`(?i)\bstandard_conforming_strings\b`)
)

// mentionsMode tells whether sql names the setting behind the mode.
func mentionsMode(sql string, syn Syntax) bool {
	if syn == Postgres {
		return pgModeName.MatchString(sql)
	}
	return mariaModeName.MatchString(sql)
}

// ParseSQLMode reads MariaDB's @@sql_mode. The combination modes that
// include ANSI_QUOTES count as well.
func ParseSQLMode(value string) Mode {
	var m Mode
	for _, f := range strings.Split(strings.ToUpper(value), ",") {
		switch strings.TrimSpace(f) {
		case "NO_BACKSLASH_ESCAPES":
			m.NoBackslashEscapes = true
		case "ANSI_QUOTES", "ANSI", "DB2", "MAXDB", "MSSQL", "ORACLE", "POSTGRESQL":
			m.AnsiQuotes = true
		}
	}
	return m
}

// ClassifyAll classifies sql as a session in any of modes may read it and
// keeps what needs more rights.
func ClassifyAll(sql string, syn Syntax, modes []Mode) Info {
	if len(modes) == 0 {
		modes = []Mode{{}}
	}
	if mentionsMode(sql, syn) {
		modes = append(append([]Mode{}, modes...), allModes(syn)...)
	}
	return classifyModes(sql, syn, modes)
}

var (
	// An assignment of sql_mode, and one with a plain string that ends the
	// value: "SET sql_mode = '' 'NO_BACKSLASH_ESCAPES'" joins two strings.
	mariaModeSet     = regexp.MustCompile(`(?i)\bsql_mode\s*:?=`)
	mariaModeLiteral = regexp.MustCompile(`(?i)\bsql_mode\s*:?=\s*'([A-Za-z_,]*)'\s*(?:,|;|\*/|$)`)
	mariaModeScope   = regexp.MustCompile(`(?i)\bglobal\b|\bstatement\b|\bpersist`)
	pgModeSet        = regexp.MustCompile(`(?is)^\s*SET\s+(?:SESSION\s+)?standard_conforming_strings\s*(?:=|TO)\s*'?(on|off|true|false|yes|no|1|0)'?\s*$`)
)

// ModesAfter returns the modes a session may be in after stmt ran in a
// session in one of modes. A statement that sets the mode to a plain value
// leaves that mode; any other mention of the setting leaves every mode.
func ModesAfter(stmt string, syn Syntax, modes []Mode) []Mode {
	if !mentionsMode(stmt, syn) {
		return modes
	}
	if syn == Postgres {
		m := pgModeSet.FindStringSubmatch(stmt)
		if m == nil {
			return allModes(syn)
		}
		switch strings.ToLower(m[1]) {
		case "off", "false", "no", "0":
			return []Mode{{BackslashStrings: true}}
		}
		return []Mode{{}}
	}
	toks := Tokens(stmt, syn)
	sets := mariaModeSet.FindAllStringIndex(stmt, -1)
	lits := mariaModeLiteral.FindAllStringSubmatch(stmt, -1)
	// Only a plain SET of the session's sql_mode to string values is known.
	if len(toks) == 0 || toks[0].Text != "SET" || mariaModeScope.MatchString(stmt) ||
		len(sets) == 0 || len(sets) != len(lits) {
		return allModes(syn)
	}
	return []Mode{ParseSQLMode(lits[len(lits)-1][1])}
}
