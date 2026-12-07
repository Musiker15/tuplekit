// SPDX-License-Identifier: AGPL-3.0-only

// Package sqlexec runs free SQL from the SQL editor: it classifies a
// statement, finds UPDATE and DELETE without WHERE, and keeps track of
// running queries so they can be cancelled.
package sqlexec

import "strings"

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

// Both servers read every character from U+0080 on as part of an unquoted
// identifier, also spaces such as U+00A0, and only ASCII whitespace as
// whitespace.
func isWordStart(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80
}
func isWordPart(c rune) bool { return isWordStart(c) || isDigit(c) || c == '$' }
func isSpace(c rune) bool    { return c == 0x20 || c >= 0x09 && c <= 0x0d }

// Tokens splits SQL into words and symbols and skips string literals,
// quoted identifiers, dollar-quoted strings and comments. MariaDB's
// executable comments are read as code, because the server runs them.
func Tokens(sql string, syn Syntax) []Token {
	toks, _ := tokens(sql, syn, false, Mode{})
	return toks
}

func isDigit(c rune) bool { return c >= '0' && c <= '9' }

// tokens reads versioned executable comments (/*!99999 ... */) as code, or
// with skipVersioned as comments: the server runs them only from that
// version on, so the classifier must consider both readings. nested reports
// a comment inside an executable comment, which the server reads by rules
// of its own. mode says how the session reads strings.
func tokens(sql string, syn Syntax, skipVersioned bool, mode Mode) (out []Token, nested bool) {
	r := []rune(sql)
	depth := 0
	inExec := 0 // open MariaDB executable comments
	// word adds a word. After "." it is a name on both servers, also a
	// keyword, and so is any word after AS on PostgreSQL.
	word := func(text string) {
		if n := len(out); n > 0 && (out[n-1].Text == "." || syn == Postgres && out[n-1].Text == "AS") {
			text = "<name>"
		}
		out = append(out, Token{Text: text, Depth: depth})
	}
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case isSpace(c):
			i++
		// MariaDB starts a "--" comment only before a space or a control
		// character: 1--1 is 1 - -1.
		case c == '-' && i+1 < len(r) && r[i+1] == '-' &&
			(syn == Postgres || i+2 >= len(r) || r[i+2] <= ' ' || r[i+2] == 0x7f),
			c == '#' && syn == MariaDB:
			for i < len(r) && r[i] != '\n' {
				i++
			}
		case c == '*' && i+1 < len(r) && r[i+1] == '/' && inExec > 0:
			inExec--
			i += 2
		case c == '/' && i+1 < len(r) && r[i+1] == '*':
			if syn == MariaDB && inExec > 0 {
				nested = true
			}
			if syn == MariaDB && i+2 < len(r) && (r[i+2] == '!' || (r[i+2] == 'M' && i+3 < len(r) && r[i+3] == '!')) {
				// /*!50110 KEY_BLOCK_SIZE=1024 */ and /*M!100100 ... */ run as
				// code. The server reads five or six digits as a version;
				// fewer digits belong to the code.
				j := i + 3
				if r[j-1] == 'M' {
					j++
				}
				digits := 0
				for j+digits < len(r) && isDigit(r[j+digits]) {
					digits++
				}
				if digits >= 5 {
					if skipVersioned {
						end, inner := skipVersionedComment(r, j)
						nested = nested || inner
						i = end
						continue
					}
					j += min(digits, 6)
				}
				i = j
				inExec++
				continue
			}
			i = skipBlockComment(r, i, syn == Postgres)
		case syn == MariaDB && (isDigit(c) ||
			c == '.' && i+1 < len(r) && isDigit(r[i+1]) && (i == 0 || !isWordPart(r[i-1]) && r[i-1] != '`')):
			j := mariaNumber(r, i)
			word(strings.ToUpper(string(r[i:j])))
			i = j
		case syn == Postgres && (isDigit(c) ||
			c == '.' && i+1 < len(r) && isDigit(r[i+1]) && (i == 0 || !isWordPart(r[i-1]) && r[i-1] != '"' && r[i-1] != ')')):
			// A number is one token, so "1. INTO" is 1. and INTO, not a
			// name after a dot.
			i = pgNumber(r, i)
			// Letters right after a number are its exponent, a 0x prefix or
			// an error on the server ("trailing junk"); keep them with the
			// number, as Split does.
			if i < len(r) && isWordStart(r[i]) {
				for i < len(r) && isWordPart(r[i]) {
					i++
				}
			}
			out = append(out, Token{Text: "<number>", Depth: depth})
		case syn == MariaDB && mode.Brackets && c == '[':
			// MSSQL mode quotes names in brackets.
			i = skipQuotedTo(r, i, ']', false)
			out = append(out, Token{Text: "<literal>", Depth: depth})
		case syn == MariaDB && c == '@':
			// @@x is a system variable; @x and @x.y are one user variable,
			// so a keyword in them is no keyword.
			if i+1 < len(r) && r[i+1] == '@' {
				out = append(out, Token{Text: "@", Depth: depth}, Token{Text: "@", Depth: depth})
				i += 2
				continue
			}
			j := i + 1
			for j < len(r) && (isWordPart(r[j]) || r[j] == '.') {
				j++
			}
			if j == i+1 {
				out = append(out, Token{Text: "@", Depth: depth})
				i++
				continue
			}
			out = append(out, Token{Text: "<var>", Depth: depth})
			i = j
		case c == '\'' || c == '"' || c == '`' && syn == MariaDB:
			var backslash bool
			switch {
			case syn == MariaDB && c == '\'':
				backslash = !mode.NoBackslashEscapes
			case syn == MariaDB && c == '"':
				backslash = !mode.NoBackslashEscapes && !mode.AnsiQuotes
			case syn == Postgres && c == '\'':
				backslash = mode.BackslashStrings
			}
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
			if j < len(r) && isDigit(r[j]) {
				for j < len(r) && isDigit(r[j]) {
					j++
				}
				out = append(out, Token{Text: "$", Depth: depth})
				i = j
				continue
			}
			for j < len(r) && (isWordStart(r[j]) || isDigit(r[j])) {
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
		case isWordStart(c) || c == '$' && syn == MariaDB:
			// MariaDB lets a name start with "$".
			j := i + 1
			for j < len(r) && isWordPart(r[j]) {
				j++
			}
			word(strings.ToUpper(string(r[i:j])))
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
	return out, nested
}

// mariaNumber returns the index after the number or identifier that starts
// with a digit or a decimal point at i, read the way MariaDB reads it:
// 1where and 0x1fg are identifiers, while 1e5where and 1.5where are a
// number followed by WHERE.
func mariaNumber(r []rune, i int) int {
	j := i
	digits := func() {
		for j < len(r) && isDigit(r[j]) {
			j++
		}
	}
	digits()
	decimal := false
	if j < len(r) && r[j] == '.' {
		decimal = true
		j++
		digits()
	}
	if j < len(r) && (r[j] == 'e' || r[j] == 'E') {
		k := j + 1
		if k < len(r) && (r[k] == '+' || r[k] == '-') {
			k++
		}
		if k < len(r) && isDigit(r[k]) {
			j = k
			digits()
			return j
		}
	}
	if !decimal && j < len(r) && isWordPart(r[j]) {
		for j < len(r) && isWordPart(r[j]) {
			j++
		}
	}
	return j
}

// pgNumber returns the index after the digits and decimal point of a
// PostgreSQL number at i. An exponent or a 0x prefix is left to the letters
// that follow, which the caller keeps with the number, as Split does.
func pgNumber(r []rune, i int) int {
	j := i
	for j < len(r) && isDigit(r[j]) {
		j++
	}
	if j < len(r) && r[j] == '.' && (j+1 >= len(r) || r[j+1] != '.') {
		j++
		for j < len(r) && isDigit(r[j]) {
			j++
		}
	}
	return j
}

// skipVersionedComment returns the index after a versioned comment the
// server skips, from i after its version. Like the server, it lets one
// comment nest inside; nested tells whether one did.
func skipVersionedComment(r []rune, i int) (end int, nested bool) {
	level := 0
	for i < len(r) {
		if level == 0 && i+1 < len(r) && r[i] == '/' && r[i+1] == '*' {
			level, nested = 1, true
			i += 2
			continue
		}
		if i+1 < len(r) && r[i] == '*' && r[i+1] == '/' {
			i += 2
			if level == 0 {
				return i, nested
			}
			level--
			continue
		}
		i++
	}
	return len(r), nested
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
	return skipQuotedTo(r, i, r[i], backslash)
}

// skipQuotedTo is skipQuoted for text that ends with q, as [name] does.
func skipQuotedTo(r []rune, i int, q rune, backslash bool) int {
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
func Classify(sql string, syn Syntax) Info { return ClassifyIn(sql, syn, Mode{}) }

// ClassifyIn classifies sql as a session in mode reads it. A statement that
// names the settings behind the mode may change how the server reads it,
// so it is read in every mode.
func ClassifyIn(sql string, syn Syntax, mode Mode) Info {
	modes := []Mode{mode}
	if mentionsMode(sql, syn) {
		modes = append(modes, allModes(syn)...)
	}
	return classifyModes(sql, syn, modes)
}

// classifyModes reads sql in each mode and keeps what needs more rights.
func classifyModes(sql string, syn Syntax, modes []Mode) Info {
	// A versioned executable comment runs only on servers from its version
	// on. Read it both ways too, so "/*!999999 SELECT */ DROP TABLE t" does
	// not pass as a read.
	skips := []bool{false}
	if syn == MariaDB && (strings.Contains(sql, "/*!") || strings.Contains(sql, "/*M!")) {
		skips = append(skips, true)
	}
	var info Info
	nested, first := false, true
	for _, mode := range modes {
		for _, skip := range skips {
			toks, inner := tokens(sql, syn, skip, mode)
			nested = nested || inner
			other := classifyTokens(toks, syn)
			if first {
				info, first = other, false
				continue
			}
			// Nothing left in a reading means nothing runs there.
			if !other.Empty && other.Kind > info.Kind {
				info.Kind, info.Keyword, info.Returns = other.Kind, other.Keyword, other.Returns
			}
			info.Unbounded = info.Unbounded || other.Unbounded
			info.Server = info.Server || other.Server
			info.Discard = (info.Discard || other.Discard) && info.Kind == Write
			info.Statements = max(info.Statements, other.Statements)
			info.Empty = info.Empty && other.Empty
		}
	}
	// A comment inside an executable comment can hide code from both
	// readings: the server lets one level nest where the comment is
	// skipped. Such SQL needs the strongest right.
	if nested {
		info.Kind, info.Server, info.Discard, info.Empty = Structure, true, false, false
		info.Statements = max(info.Statements, 1)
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
	// EXPLAIN ANALYZE and MariaDB's ANALYZE <statement> run the statement
	// they explain.
	runs := (info.Keyword == "EXPLAIN" && (has("ANALYZE") || has("ANALYSE") || quotedOption(first[k+1:]))) ||
		(info.Keyword == "ANALYZE" && syn == MariaDB && mariaAnalyzeStatement(first[k+1:]))
	switch {
	case runs:
		stmt := explained(first[k+1:])
		info.Kind = explainedKind(stmt, syn)
		info.Returns = true
		// An UPDATE or DELETE without WHERE asks first here too.
		info.Unbounded = unbounded(stmt)
	case readWords[info.Keyword]:
		info.Kind = Read
		info.Returns = true
		// WITH ... can end in INSERT, UPDATE or DELETE (PostgreSQL).
		if info.Keyword == "WITH" && changesRows(first) {
			info.Kind = Write
			info.Unbounded = unbounded(first)
		}
		// SELECT ... INTO creates a table (PostgreSQL).
		if into := topLevel(first, "INTO"); into >= 0 && syn == Postgres {
			info.Kind = Structure
		}
		// MariaDB refuses EXPLAIN of a change in a read-only transaction,
		// and may run parts of it while planning; it runs in a transaction
		// that is rolled back.
		if syn == MariaDB && (info.Keyword == "EXPLAIN" || info.Keyword == "DESCRIBE" || info.Keyword == "DESC") &&
			explainedKind(explained(first[k+1:]), syn) == Write {
			info.Kind, info.Discard = Write, true
		}
	case info.Keyword == "DO" && syn == MariaDB:
		// MariaDB's DO evaluates expressions and returns nothing.
		info.Kind = Write
	case writeWords[info.Keyword]:
		info.Kind = Write
		info.Returns = info.Keyword == "CALL" || has("RETURNING")
		if info.Keyword == "UPDATE" || info.Keyword == "DELETE" {
			info.Unbounded = unbounded(first[k:])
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

// writeAt tells whether toks[j] starts a change of rows. REPLACE( and
// INSERT( are string functions on MariaDB; FOR [NO KEY] UPDATE locks rows;
// ON DUPLICATE KEY UPDATE, ON CONFLICT ... DO UPDATE and MERGE's
// THEN UPDATE are parts of the change around them.
func writeAt(toks []Token, j int) bool {
	w := toks[j].Text
	if !writeWords[w] {
		return false
	}
	if (w == "INSERT" || w == "REPLACE") && j+1 < len(toks) && toks[j+1].Text == "(" {
		return false
	}
	word := func(i int) string {
		if i >= 0 {
			return toks[i].Text
		}
		return ""
	}
	earlier := func(kw string) bool {
		for _, t := range toks[:j] {
			if t.Text == kw {
				return true
			}
		}
		return false
	}
	switch word(j - 1) {
	case "FOR":
		return false
	case "KEY":
		return word(j-2) != "DUPLICATE" && (word(j-2) != "NO" || word(j-3) != "FOR")
	case "DO":
		return !earlier("CONFLICT")
	case "THEN":
		return !earlier("MERGE")
	}
	return true
}

// changesRows tells whether a change of rows appears anywhere in toks.
func changesRows(toks []Token) bool {
	for j := range toks {
		if writeAt(toks, j) {
			return true
		}
	}
	return false
}

// unbounded tells whether an UPDATE or DELETE in toks, at any depth, has
// no WHERE of its own.
func unbounded(toks []Token) bool {
	for j, t := range toks {
		if (t.Text != "UPDATE" && t.Text != "DELETE") || !writeAt(toks, j) {
			continue
		}
		where := false
		for _, u := range toks[j+1:] {
			if u.Depth < t.Depth {
				break
			}
			if u.Depth == t.Depth && u.Text == "WHERE" {
				where = true
				break
			}
		}
		if !where {
			return true
		}
	}
	return false
}

// quotedOption tells whether PostgreSQL's option list of EXPLAIN holds a
// quoted name, as in EXPLAIN ("analyze"); it may be ANALYZE.
func quotedOption(rest []Token) bool {
	if len(rest) < 2 || rest[0].Text != "(" || statementStart(rest[1].Text) {
		return false
	}
	for _, t := range rest[1:] {
		if t.Text == ")" && t.Depth == rest[0].Depth {
			return false
		}
		if t.Text == "<literal>" {
			return true
		}
	}
	return false
}

// statementStart tells whether a word can begin the statement that
// EXPLAIN explains in parentheses, as in EXPLAIN (SELECT 1).
func statementStart(word string) bool {
	switch word {
	case "SELECT", "WITH", "VALUES", "TABLE", "(":
		return true
	}
	return false
}

// explained returns the statement after EXPLAIN or ANALYZE and their
// options: ANALYZE, VERBOSE, EXTENDED, PARTITIONS, FORMAT=JSON and
// PostgreSQL's option list in parentheses.
func explained(rest []Token) []Token {
	i := 0
options:
	for i < len(rest) {
		switch rest[i].Text {
		case "ANALYZE", "ANALYSE", "VERBOSE", "EXTENDED", "PARTITIONS":
			i++
		case "FORMAT":
			i++
			if i < len(rest) && rest[i].Text == "=" {
				i++
			}
			i++ // the format's name
		case "(":
			if i+1 < len(rest) && statementStart(rest[i+1].Text) {
				break options
			}
			d := rest[i].Depth
			for i++; i < len(rest) && (rest[i].Text != ")" || rest[i].Depth != d); i++ {
			}
			i++
		default:
			break options
		}
	}
	return rest[min(i, len(rest)):]
}

// explainedKind tells what the statement explained by EXPLAIN ANALYZE or
// MariaDB's ANALYZE does when it runs. Anything else than a query or a
// change of rows counts as a structure change.
func explainedKind(stmt []Token, syn Syntax) Kind {
	k := 0
	for k < len(stmt) && stmt[k].Text == "(" {
		k++
	}
	if k == len(stmt) {
		return Structure
	}
	switch word := stmt[k].Text; {
	case word == "SELECT" || word == "WITH" || word == "VALUES" || word == "TABLE":
		if syn == Postgres && topLevel(stmt, "INTO") >= 0 {
			return Structure // SELECT ... INTO creates a table
		}
		if changesRows(stmt) {
			return Write
		}
		return Read
	case writeAt(stmt, k):
		return Write
	}
	return Structure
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
