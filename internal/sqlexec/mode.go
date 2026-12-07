// SPDX-License-Identifier: AGPL-3.0-only

package sqlexec

import (
	"regexp"
	"strconv"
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
	// Brackets: MariaDB's sql_mode MSSQL, where [...] quotes a name.
	Brackets bool
}

// allModes lists every mode that reads SQL differently.
func allModes(syn Syntax) []Mode {
	if syn == Postgres {
		return []Mode{{}, {BackslashStrings: true}}
	}
	// MSSQL, the only mode with brackets, always brings ANSI_QUOTES.
	return []Mode{{}, {NoBackslashEscapes: true}, {AnsiQuotes: true}, {NoBackslashEscapes: true, AnsiQuotes: true},
		{AnsiQuotes: true, Brackets: true}, {NoBackslashEscapes: true, AnsiQuotes: true, Brackets: true}}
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
		case "ANSI_QUOTES", "ANSI", "DB2", "MAXDB", "ORACLE", "POSTGRESQL":
			m.AnsiQuotes = true
		case "MSSQL":
			m.AnsiQuotes, m.Brackets = true, true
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
	// The whole statement must be a SET of the session's sql_mode to plain
	// strings, perhaps with a saved copy as mariadb-dump writes it:
	// /*!40101 SET @OLD_SQL_MODE=@@SQL_MODE, SQL_MODE='NO_AUTO_VALUE_ON_ZERO' */
	// Comments, other values and strings next to each other ('' 'X' is one
	// string) do not match.
	mariaModeAssign = `(?:@\w+\s*:?=\s*@@(?:SESSION\.)?SQL_MODE|(?:SESSION\s+|LOCAL\s+|@@(?:SESSION\.|LOCAL\.)?)?SQL_MODE\s*:?=\s*'[A-Za-z_,]*')`
	mariaModeSet    = regexp.MustCompile(`(?is)^\s*(?:/\*!\d{5,6}\s*)?SET\s+` + mariaModeAssign +
		`(?:\s*,\s*` + mariaModeAssign + `)*\s*(?:\*/)?\s*;?\s*$`)
	mariaModeVersion = regexp.MustCompile(`^\s*/\*!(\d{5,6})`)
	mariaModeValue   = regexp.MustCompile(`'([A-Za-z_,]*)'`)
	pgModeSet        = regexp.MustCompile(`(?is)^\s*SET\s+(?:SESSION\s+)?standard_conforming_strings\s*(?:=|TO)\s*'?(on|off|true|false|yes|no|1|0)'?\s*;?\s*$`)
)

// ModesAfter returns the modes a session may be in after stmt ran in a
// session in one of modes. A statement that sets the mode to a plain value
// leaves that mode; any other mention of the setting leaves every mode.
func ModesAfter(stmt string, syn Syntax, modes []Mode) []Mode {
	if syn == Postgres {
		// RESET, DISCARD and a rollback may undo an earlier SET.
		if toks := Tokens(stmt, syn); len(toks) > 0 {
			switch toks[0].Text {
			case "RESET", "DISCARD", "ROLLBACK", "ABORT":
				return allModes(syn)
			}
		}
	}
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
	if !mariaModeSet.MatchString(stmt) {
		return allModes(syn)
	}
	// A versioned comment runs only from its version on; every supported
	// server (10.6 and newer) runs versions up to 10.6, except 50700 to
	// 99999, which MariaDB leaves to MySQL 5.7 and newer.
	if v := mariaModeVersion.FindStringSubmatch(stmt); v != nil {
		if n, err := strconv.Atoi(v[1]); err != nil || n > 100600 || n >= 50700 && n <= 99999 {
			return allModes(syn)
		}
	}
	values := mariaModeValue.FindAllStringSubmatch(stmt, -1)
	if len(values) == 0 {
		return allModes(syn)
	}
	return []Mode{ParseSQLMode(values[len(values)-1][1])}
}

// LexSensitive tells whether the session may change how the server reads
// stmt: it holds bytes beyond ASCII, which a client character set other
// than UTF-8 reads differently, or it reads differently in some mode.
func LexSensitive(stmt string, syn Syntax) bool {
	for i := 0; i < len(stmt); i++ {
		if stmt[i] >= 0x80 {
			return true
		}
	}
	modes := allModes(syn)
	first := classifyModes(stmt, syn, modes[:1])
	for _, m := range modes[1:] {
		if classifyModes(stmt, syn, []Mode{m}) != first {
			return true
		}
	}
	return false
}
