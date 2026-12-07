// SPDX-License-Identifier: AGPL-3.0-only

// Package sqlexec runs free SQL from the SQL editor: it classifies a
// statement, finds UPDATE and DELETE without WHERE, and keeps track of
// running queries so they can be cancelled.
package sqlexec

import (
	"strings"
	"unicode"
)

// Kind is what a statement does, as far as the first keyword tells.
type Kind int

// Statement kinds, in order of the rights they need.
const (
	Read      Kind = iota // SELECT, SHOW, EXPLAIN, ...
	Write                 // INSERT, UPDATE, DELETE, ...
	Structure             // CREATE, ALTER, DROP, GRANT, ... and anything unknown
)

func (k Kind) String() string {
	switch k {
	case Read:
		return "read"
	case Write:
		return "write"
	}
	return "structure"
}

// Syntax selects the lexical rules of an engine.
type Syntax int

// Supported syntaxes.
const (
	// Postgres: nested block comments, dollar quoting, backslash escapes only in E'...'.
	Postgres Syntax = iota
	// MariaDB: # comments, executable comments /*! ... */, backslash escapes in strings.
	MariaDB
)

var readWords = map[string]bool{
	"SELECT": true, "WITH": true, "SHOW": true, "EXPLAIN": true, "VALUES": true, "TABLE": true,
	"DESCRIBE": true, "DESC": true, "HELP": true,
}

// writeWords change rows. COPY and LOAD are missing on purpose: they read or
// write files on the database server, so they count as structure changes.
// So does DO: its PL/pgSQL can run any statement, including DDL and roles.
var writeWords = map[string]bool{
	"INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true, "REPLACE": true,
	"CALL": true, "UPSERT": true,
}

// Token is a word or symbol outside strings and comments, in upper case.
type Token struct {
	Text  string
	Depth int // parenthesis depth
}

func isWordStart(c rune) bool { return unicode.IsLetter(c) || c == '_' }
func isWordPart(c rune) bool {
	return unicode.IsLetter(c) || unicode.IsDigit(c) || c == '_' || c == '$'
}

// Tokens splits SQL into words and symbols and skips string literals,
// quoted identifiers, dollar-quoted strings and comments. MariaDB's
// executable comments are read as code, because the server runs them.
func Tokens(sql string, syn Syntax) []Token { return tokens(sql, syn, false) }

// tokens reads versioned executable comments (/*!99999 ... */) as code, or
// with skipVersioned as comments: the server runs them only from that
// version on, so the classifier must consider both readings.
func tokens(sql string, syn Syntax, skipVersioned bool) []Token {
	var out []Token
	r := []rune(sql)
	depth := 0
	inExec := 0 // open MariaDB executable comments
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case unicode.IsSpace(c):
			i++
		case c == '-' && i+1 < len(r) && r[i+1] == '-', c == '#' && syn == MariaDB:
			for i < len(r) && r[i] != '\n' {
				i++
			}
		case c == '*' && i+1 < len(r) && r[i+1] == '/' && inExec > 0:
			inExec--
			i += 2
		case c == '/' && i+1 < len(r) && r[i+1] == '*':
			if syn == MariaDB && i+2 < len(r) && (r[i+2] == '!' || (r[i+2] == 'M' && i+3 < len(r) && r[i+3] == '!')) {
				// /*!50110 KEY_BLOCK_SIZE=1024 */ and /*M!100100 ... */ run as code.
				j := i + 3
				if r[j-1] == 'M' {
					j++
				}
				versioned := j < len(r) && unicode.IsDigit(r[j])
				if versioned && skipVersioned {
					i = skipBlockComment(r, i, false)
					continue
				}
				for j < len(r) && unicode.IsDigit(r[j]) {
					j++
				}
				i = j
				inExec++
				continue
			}
			i = skipBlockComment(r, i, syn == Postgres)
		case c == '\'' || c == '"' || c == '`':
			backslash := c != '`' && syn == MariaDB
			if syn == Postgres && c == '\'' && i > 0 && (r[i-1] == 'E' || r[i-1] == 'e') && (i < 2 || !isWordPart(r[i-2])) {
				backslash = true // E'...' escape string
				if n := len(out); n > 0 && out[n-1].Text == "E" {
					out = out[:n-1]
				}
			}
			i = skipQuoted(r, i, backslash)
			out = append(out, Token{Text: "<literal>", Depth: depth})
		case c == '$' && syn == Postgres:
			// Dollar quoting: $tag$ ... $tag$. $1 is a parameter: only its
			// digits belong to it, so "$0A$$" is $0 followed by the name A$$.
			j := i + 1
			if j < len(r) && unicode.IsDigit(r[j]) {
				for j < len(r) && unicode.IsDigit(r[j]) {
					j++
				}
				out = append(out, Token{Text: "$", Depth: depth})
				i = j
				continue
			}
			for j < len(r) && (isWordStart(r[j]) || unicode.IsDigit(r[j])) {
				j++
			}
			if j < len(r) && r[j] == '$' {
				tag := r[i : j+1]
				if end := indexRunes(r[j+1:], tag); end < 0 {
					i = len(r)
				} else {
					i = j + 1 + end + len(tag)
				}
				out = append(out, Token{Text: "<literal>", Depth: depth})
				continue
			}
			out = append(out, Token{Text: "$", Depth: depth})
			i++
		case isWordStart(c):
			j := i
			for j < len(r) && isWordPart(r[j]) {
				j++
			}
			out = append(out, Token{Text: strings.ToUpper(string(r[i:j])), Depth: depth})
			i = j
		case c == '(':
			out = append(out, Token{Text: "(", Depth: depth})
			depth++
			i++
		case c == ')':
			if depth > 0 {
				depth--
			}
			out = append(out, Token{Text: ")", Depth: depth})
			i++
		default:
			out = append(out, Token{Text: string(c), Depth: depth})
			i++
		}
	}
	return out
}

// skipBlockComment returns the index after the comment starting at i.
// PostgreSQL block comments nest.
func skipBlockComment(r []rune, i int, nested bool) int {
	level := 0
	for i < len(r) {
		// Inside a comment, "/*" opens another one only where comments nest
		// (PostgreSQL); in MariaDB the "*" may be the start of the closing "*/".
		if i+1 < len(r) && r[i] == '/' && r[i+1] == '*' && (level == 0 || nested) {
			level++
			i += 2
			continue
		}
		if i+1 < len(r) && r[i] == '*' && r[i+1] == '/' {
			level--
			i += 2
			if level == 0 {
				return i
			}
			continue
		}
		i++
	}
	return len(r)
}

// skipQuoted returns the index after the quoted text starting at i. A
// doubled quote stands for itself; backslash escapes the next character.
func skipQuoted(r []rune, i int, backslash bool) int {
	q := r[i]
	i++
	for i < len(r) {
		if backslash && r[i] == '\\' && i+1 < len(r) {
			i += 2
			continue
		}
		if r[i] == q {
			if i+1 < len(r) && r[i+1] == q {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return len(r)
}

// Info describes a statement.
type Info struct {
	Kind Kind
	// Keyword is the first word, for example SELECT.
	Keyword string
	// Unbounded is true for UPDATE or DELETE without a WHERE clause.
	Unbounded bool
	// Returns is true when the statement can return rows.
	Returns bool
	// Statements counts the statements separated by top-level semicolons.
	Statements int
	// Empty is true when there is nothing but comments and whitespace.
	Empty bool
	// Discard runs the statement in a transaction that is rolled back.
	Discard bool
	// Server is true for statements that act on the whole database server
	// rather than one database: settings, roles and users, databases and
	// tablespaces (ADR 0009).
	Server bool
}

// serverObjects are what CREATE, ALTER and DROP change for the whole server.
var serverObjects = map[string]bool{
	"ROLE": true, "USER": true, "GROUP": true, "DATABASE": true, "TABLESPACE": true,
}

// Classify tells what sql does. Anything it does not recognize counts as a
// structure change, so it needs the strongest right.
func Classify(sql string, syn Syntax) Info {
	info := classifyTokens(tokens(sql, syn, false), syn)
	// A versioned executable comment runs only on servers from its version
	// on. Read it both ways and keep what needs more rights, so
	// "/*!999999 SELECT */ DROP TABLE t" does not pass as a read.
	if syn == MariaDB && (strings.Contains(sql, "/*!") || strings.Contains(sql, "/*M!")) {
		other := classifyTokens(tokens(sql, syn, true), syn)
		// Nothing left without the comments means nothing runs there.
		if !other.Empty && other.Kind > info.Kind {
			info.Kind, info.Keyword = other.Kind, other.Keyword
		}
		info.Unbounded = info.Unbounded || other.Unbounded
		info.Server = info.Server || other.Server
		info.Discard = info.Discard || other.Discard
		info.Statements = max(info.Statements, other.Statements)
		info.Empty = info.Empty && other.Empty
	}
	return info
}

// mariaAnalyzeStatement tells whether MariaDB's ANALYZE runs a statement
// (ANALYZE [FORMAT=JSON] SELECT ...) rather than ANALYZE TABLE(S).
func mariaAnalyzeStatement(rest []Token) bool {
	i := 0
	if i+2 < len(rest) && rest[i].Text == "FORMAT" && rest[i+1].Text == "=" {
		i += 3
	}
	if i >= len(rest) {
		return false
	}
	switch rest[i].Text {
	case "SELECT", "INSERT", "UPDATE", "DELETE", "REPLACE", "WITH", "(":
		return true
	}
	return false
}

func classifyTokens(toks []Token, syn Syntax) Info {
	info := Info{Kind: Structure}
	// Split on top-level semicolons and ignore empty pieces.
	var parts [][]Token
	cur := []Token{}
	for _, t := range toks {
		if t.Text == ";" && t.Depth == 0 {
			if len(cur) > 0 {
				parts = append(parts, cur)
			}
			cur = []Token{}
			continue
		}
		cur = append(cur, t)
	}
	if len(cur) > 0 {
		parts = append(parts, cur)
	}
	info.Statements = len(parts)
	if len(parts) == 0 {
		info.Empty = true
		return info
	}
	first := parts[0]
	// Skip leading parentheses, as in "(SELECT 1) UNION ...".
	k := 0
	for k < len(first) && first[k].Text == "(" {
		k++
	}
	if k == len(first) {
		return info
	}
	info.Keyword = first[k].Text
	has := func(word string) bool {
		for _, t := range first {
			if t.Text == word {
				return true
			}
		}
		return false
	}
	switch {
	case readWords[info.Keyword]:
		info.Kind = Read
		info.Returns = true
		// WITH ... can end in INSERT, UPDATE or DELETE (PostgreSQL).
		if info.Keyword == "WITH" {
			for _, t := range first {
				if writeWords[t.Text] {
					info.Kind = Write
					break
				}
			}
		}
		// EXPLAIN ANALYZE runs the statement.
		if info.Keyword == "EXPLAIN" && (has("ANALYZE") || has("ANALYSE")) {
			info.Kind = classifyAfterExplain(first[k+1:])
		}
		// SELECT ... INTO creates a table (PostgreSQL) or writes a file on
		// the server (MariaDB: INTO OUTFILE, INTO DUMPFILE).
		if into := topLevel(first, "INTO"); into >= 0 && syn == Postgres {
			info.Kind = Structure
		}
		// OUTFILE and DUMPFILE are reserved words, so they mean a file at
		// any depth, also in "(SELECT ... INTO OUTFILE ...)".
		if syn == MariaDB && (has("OUTFILE") || has("DUMPFILE")) {
			info.Kind = Structure
		}
	case info.Keyword == "ANALYZE" && syn == MariaDB && mariaAnalyzeStatement(first[k+1:]):
		// MariaDB's ANALYZE <statement> runs the statement and reports its
		// plan, like EXPLAIN ANALYZE; ANALYZE TABLE(S) stays a structure
		// change.
		info.Kind = classifyAfterExplain(first[k+1:])
		info.Returns = true
	case info.Keyword == "DO" && syn == MariaDB:
		// MariaDB's DO evaluates expressions and returns nothing.
		info.Kind = Write
	case writeWords[info.Keyword]:
		info.Kind = Write
		info.Returns = info.Keyword == "CALL" || has("RETURNING")
	}
	if info.Keyword == "UPDATE" || info.Keyword == "DELETE" {
		info.Unbounded = topLevel(first, "WHERE") < 0
	}
	// EXPLAIN ANALYZE and MariaDB's ANALYZE run the statement they explain,
	// so an UPDATE or DELETE without WHERE asks first there too.
	runs := (info.Keyword == "EXPLAIN" && (has("ANALYZE") || has("ANALYSE"))) ||
		(info.Keyword == "ANALYZE" && syn == MariaDB && info.Kind != Structure)
	if runs {
		for j := k + 1; j < len(first); j++ {
			if first[j].Depth == 0 && (first[j].Text == "UPDATE" || first[j].Text == "DELETE") {
				info.Unbounded = topLevel(first[j:], "WHERE") < 0
				break
			}
		}
	}
	// MariaDB refuses EXPLAIN of a change in a read-only transaction, and
	// may run parts of it while planning; it runs in a transaction that is
	// rolled back.
	if syn == MariaDB && (info.Keyword == "EXPLAIN" || info.Keyword == "DESCRIBE" || info.Keyword == "DESC") && !runs {
		for _, t := range first[k+1:] {
			if t.Depth == 0 && writeWords[t.Text] {
				info.Kind, info.Discard = Write, true
				break
			}
		}
	}
	// OUTFILE and DUMPFILE are reserved words: a file on the server, at any
	// depth and behind any first keyword.
	if syn == MariaDB && (has("OUTFILE") || has("DUMPFILE")) {
		info.Kind = Structure
	}
	info.Server = serverWide(first[k:], syn)
	return info
}

// serverWide tells whether a statement acts on the whole server or its
// host. It looks at the top-level statement only: code inside DO blocks,
// functions and procedures is limited by the database account's grants.
func serverWide(toks []Token, syn Syntax) bool {
	word := func(i int) string {
		if i < len(toks) {
			return toks[i].Text
		}
		return ""
	}
	has := func(w string) bool { return topLevel(toks, w) >= 0 }
	anywhere := func(w string) bool {
		for _, t := range toks {
			if t.Text == w {
				return true
			}
		}
		return false
	}
	if syn == MariaDB && (anywhere("OUTFILE") || anywhere("DUMPFILE") || anywhere("SONAME")) {
		return true
	}
	// CREATE OR REPLACE USER (MariaDB) names the object after OR REPLACE.
	obj := 1
	if word(1) == "OR" && word(2) == "REPLACE" {
		obj = 3
	}
	switch word(0) {
	case "ALTER":
		// ALTER SYSTEM changes the server's settings.
		if word(1) == "SYSTEM" {
			return true
		}
		return serverObject(word(obj), word(obj+1)) || (syn == MariaDB && word(obj) == "SCHEMA")
	case "CREATE", "DROP":
		switch {
		case serverObject(word(obj), word(obj+1)), syn == MariaDB && (word(obj) == "SCHEMA" || word(obj) == "SERVER"):
			return true
		case word(1) == "OWNED":
			// DROP OWNED also revokes rights on shared objects.
			return true
		}
		// A function in C loads code from a file on the server.
		lang := topLevel(toks, "LANGUAGE")
		return syn == Postgres && lang >= 0 && word(lang+1) == "C"
	case "RENAME":
		return word(1) == "USER"
	case "REASSIGN":
		// REASSIGN OWNED BY ... TO ... hands objects to another role.
		return true
	case "COMMENT", "SECURITY":
		// COMMENT ON ROLE, SECURITY LABEL ON DATABASE: shared objects.
		on := topLevel(toks, "ON")
		return on >= 0 && serverObjects[word(on+1)]
	case "SET":
		if syn != MariaDB {
			return false
		}
		// SET STATEMENT x = 1 FOR <statement> runs the statement.
		if word(1) == "STATEMENT" {
			if f := topLevel(toks, "FOR"); f >= 0 {
				return serverWide(toks[f+1:], syn)
			}
		}
		// SET GLOBAL, SET @@global.x, SET PASSWORD (also of the connection's
		// own account, which every user of the connection shares), SET
		// DEFAULT ROLE ... FOR.
		return has("GLOBAL") || has("PERSIST") || has("PERSIST_ONLY") || word(1) == "PASSWORD" ||
			(word(1) == "DEFAULT" && word(2) == "ROLE" && has("FOR"))
	case "INSTALL", "UNINSTALL", "SHUTDOWN", "FLUSH", "KILL":
		return syn == MariaDB
	case "CHECKPOINT":
		return true
	case "DO":
		// A PL/pgSQL block can run any statement, so it counts as acting on
		// the whole server.
		return syn == Postgres
	case "COPY":
		// COPY to or from a file or a program reaches the server's host.
		// FROM and TO are reserved words, so a table named stdin cannot
		// pose as the client stream.
		for i := 1; i < len(toks); i++ {
			if toks[i].Depth == 0 && (toks[i].Text == "FROM" || toks[i].Text == "TO") {
				next := word(i + 1)
				return next != "STDIN" && next != "STDOUT"
			}
		}
		return true
	case "LOAD":
		// LOAD 'library' loads code into the server (PostgreSQL); LOAD DATA
		// reads a file on the server unless LOCAL stands before INFILE.
		if syn == Postgres {
			return true
		}
		in := topLevel(toks, "INFILE")
		return in >= 0 && word(in-1) != "LOCAL"
	case "GRANT", "REVOKE":
		// Without ON it grants a role, which holds on the whole server.
		on := topLevel(toks, "ON")
		if on < 0 {
			return true
		}
		if syn == Postgres {
			// Parameters, databases and tablespaces are shared objects.
			switch word(on + 1) {
			case "PARAMETER", "DATABASE", "TABLESPACE":
				return true
			}
			return false
		}
		// MariaDB: ON *.* covers every database, with an optional object type.
		at := on + 1
		if w := word(at); w == "TABLE" || w == "FUNCTION" || w == "PROCEDURE" || w == "PACKAGE" {
			at++
		}
		return word(at) == "*" && word(at+1) == "." && word(at+2) == "*" || word(1) == "PROXY"
	}
	return false
}

// serverObject tells whether CREATE, ALTER or DROP of kind acts on the
// whole server. A user mapping belongs to one database.
func serverObject(kind, next string) bool {
	return serverObjects[kind] && (kind != "USER" || next != "MAPPING")
}

func topLevel(toks []Token, word string) int {
	for i, t := range toks {
		if t.Depth == 0 && t.Text == word {
			return i
		}
	}
	return -1
}

func classifyAfterExplain(rest []Token) Kind {
	for _, t := range rest {
		if writeWords[t.Text] {
			return Write
		}
	}
	for _, t := range rest {
		if t.Text == "CREATE" || t.Text == "ALTER" || t.Text == "DROP" {
			return Structure
		}
	}
	return Read
}

func indexRunes(s, sub []rune) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		match := true
		for k := range sub {
			if s[i+k] != sub[k] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}
