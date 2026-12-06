// SPDX-License-Identifier: AGPL-3.0-only

package sqlexec

import "strings"

// Definition describes a CREATE statement of a view, routine, trigger or
// event, as the definition editor accepts it.
type Definition struct {
	// Kind is view, function, procedure, trigger or event; empty when the
	// statement creates something else or is no CREATE statement.
	Kind string
	// Replace is true for CREATE OR REPLACE.
	Replace bool
	// Schema and Name are the object's name as the server reads it:
	// unquoted PostgreSQL names in lower case, quotes removed. Schema is
	// empty when the name has no qualifier (on MariaDB the qualifier is the
	// database); Name is empty when it could not be read.
	Schema, Name string
	// TableSchema and Table are the table of a PostgreSQL trigger (ON ...).
	TableSchema, Table string
	// Unclear is true when the server may read the name differently than
	// this parser: PostgreSQL Unicode escapes (U&"..."), MariaDB executable
	// comments, which run only on some versions, or a backslash before the
	// name, whose meaning depends on the sql_mode.
	Unclear bool
}

var definitionKinds = map[string]string{
	"VIEW": "view", "FUNCTION": "function", "PROCEDURE": "procedure", "TRIGGER": "trigger", "EVENT": "event",
}

// definitionModifiers may stand between CREATE and the kind: OR REPLACE,
// MariaDB's ALGORITHM = ..., SQL SECURITY ..., AGGREGATE, PostgreSQL's
// RECURSIVE view and CONSTRAINT trigger. TEMPORARY is missing on purpose:
// a temporary object would vanish with the editor's connection.
var definitionModifiers = map[string]bool{
	"OR": true, "REPLACE": true, "ALGORITHM": true, "=": true, "UNDEFINED": true, "MERGE": true,
	"TEMPTABLE": true, "SQL": true, "SECURITY": true, "INVOKER": true, "AGGREGATE": true,
	"CONSTRAINT": true, "RECURSIVE": true,
}

// ParseDefinition reads the start of a CREATE statement: which kind of
// object it creates, whether it replaces one, and its name. It does not
// check the rest; the server does.
func ParseDefinition(sql string, syn Syntax) Definition {
	toks := Tokens(sql, syn)
	if len(toks) < 2 || toks[0].Text != "CREATE" {
		return Definition{}
	}
	var def Definition
	if syn == MariaDB && (strings.Contains(sql, "/*!") || strings.Contains(sql, "/*M!")) {
		def.Unclear = true
	}
	for i := 1; i < len(toks); i++ {
		if syn == Postgres && toks[i].Text == "&" && toks[i-1].Text == "U" && toks[i-1].End == toks[i].Pos {
			def.Unclear = true
		}
	}
	for i := 1; i < len(toks); i++ {
		w := toks[i].Text
		if kind, ok := definitionKinds[w]; ok {
			def.Kind = kind
			readName(&def, []rune(sql), toks, i+1, syn)
			return def
		}
		switch {
		case w == "DEFINER" && i+1 < len(toks) && toks[i+1].Text == "=":
			// MariaDB: DEFINER = user[@host], CURRENT_USER[()] or a role.
			i += 2
			if i < len(toks) && toks[i].Text == "CURRENT_USER" {
				if i+2 < len(toks) && toks[i+1].Text == "(" && toks[i+2].Text == ")" {
					i += 2
				}
				continue
			}
			if i+2 < len(toks) && toks[i+1].Text == "@" {
				i += 2
			}
		case w == "DEFINER" && i > 0 && toks[i-1].Text == "SECURITY":
			// SQL SECURITY DEFINER
		case w == "REPLACE" && toks[i-1].Text == "OR":
			def.Replace = true
		case !definitionModifiers[w]:
			return Definition{}
		}
	}
	return Definition{}
}

// readName reads the object's name after the kind and, for a PostgreSQL
// trigger, the table after ON.
func readName(def *Definition, r []rune, toks []Token, i int, syn Syntax) {
	// MariaDB: CREATE FUNCTION IF NOT EXISTS ...
	if i+2 < len(toks) && toks[i].Text == "IF" && toks[i+1].Text == "NOT" && toks[i+2].Text == "EXISTS" {
		i += 3
	}
	schema, name, next, ok := qualifiedName(r, toks, i, syn)
	if !ok {
		return
	}
	def.Schema, def.Name = schema, name
	if syn == MariaDB && strings.ContainsRune(string(r[:toks[next-1].End]), '\\') {
		def.Unclear = true
	}
	if def.Kind != "trigger" || syn != Postgres {
		return
	}
	for j := next; j < len(toks); j++ {
		if toks[j].Text == "ON" && toks[j].Depth == 0 {
			if s, t, _, ok := qualifiedName(r, toks, j+1, syn); ok {
				def.TableSchema, def.Table = s, t
			}
			return
		}
	}
}

// qualifiedName reads name or qualifier.name starting at token i.
func qualifiedName(r []rune, toks []Token, i int, syn Syntax) (schema, name string, next int, ok bool) {
	first, ok := identifier(r, toks, i, syn)
	if !ok {
		return "", "", i, false
	}
	if i+2 < len(toks) && toks[i+1].Text == "." {
		second, ok := identifier(r, toks, i+2, syn)
		if !ok || (i+3 < len(toks) && toks[i+3].Text == ".") {
			return "", "", i, false
		}
		return first, second, i + 3, true
	}
	return "", first, i + 1, true
}

// identifier reads one name: a word, or a quoted name without its quotes.
func identifier(r []rune, toks []Token, i int, syn Syntax) (string, bool) {
	if i >= len(toks) {
		return "", false
	}
	t := toks[i]
	raw := string(r[t.Pos:t.End])
	if t.Text == "<literal>" {
		if len(raw) < 2 {
			return "", false
		}
		q := raw[0]
		if q != '"' && (syn != MariaDB || q != '`') || raw[len(raw)-1] != q {
			return "", false
		}
		return strings.ReplaceAll(raw[1:len(raw)-1], string([]byte{q, q}), string(q)), true
	}
	if raw == "" || !isWordStart([]rune(raw)[0]) {
		return "", false
	}
	if syn == Postgres {
		// PostgreSQL folds unquoted names to lower case.
		return strings.Map(func(c rune) rune {
			if c >= 'A' && c <= 'Z' {
				return c + 'a' - 'A'
			}
			return c
		}, raw), true
	}
	return raw, true
}
