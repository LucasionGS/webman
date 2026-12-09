package db

import (
	"strings"
)

// Syntax describes the lexical rules of an engine's SQL dialect. The service
// uses it to split statements and inspect them without a server round trip.
type Syntax struct {
	StringQuotes       string // characters that open string literals, e.g. "'\""
	IdentQuotes        string // characters that open quoted identifiers, e.g. "`"
	HashComments       bool   // "# ..." is a line comment
	BackslashEscapes   bool   // a backslash escapes the next character inside strings
	ExecutableComments bool   // "/*! ... */" and "/*M! ... */" bodies are code (MySQL, MariaDB), not comments
}

// ANSISyntax is used for engines that don't implement SyntaxProvider.
var ANSISyntax = Syntax{StringQuotes: "'", IdentQuotes: "\""}

// SyntaxProvider is implemented by engines whose SQL syntax differs from ANSISyntax.
type SyntaxProvider interface {
	Syntax() Syntax
}

// SyntaxOf returns the engine's syntax, or ANSISyntax.
func SyntaxOf(e Engine) Syntax {
	if sp, ok := e.(SyntaxProvider); ok {
		return sp.Syntax()
	}
	return ANSISyntax
}

// Token kinds returned by Tokens besides upper-cased words and punctuation.
const (
	TokenString = "'" // a string literal
	TokenIdent  = "`" // a quoted identifier
)

// scan walks sql and calls emit for every token outside comments: words
// (letters, digits, _ and $) upper-cased, string literals as TokenString,
// quoted identifiers as TokenIdent, and any other non-space byte as itself.
// start is the byte offset of the token. An unterminated literal or comment
// runs to the end of the input.
func scan(sql string, syn Syntax, emit func(tok string, start int)) {
	inExec := false // inside a /*! ... */ executable comment
	n := len(sql)
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '-' && i+1 < n && sql[i+1] == '-' && (i+2 >= n || isSpace(sql[i+2])):
			i = skipLine(sql, i)
		case c == '#' && syn.HashComments:
			i = skipLine(sql, i)
		case c == '/' && i+1 < n && sql[i+1] == '*':
			if open := execCommentOpen(sql[i:]); syn.ExecutableComments && open > 0 && !inExec {
				i += open
				for i < n && sql[i] >= '0' && sql[i] <= '9' { // version number, e.g. /*!50003 or /*M!100100
					i++
				}
				inExec = true
				continue
			}
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				i = n
			} else {
				i += end + 4
			}
		case inExec && c == '*' && i+1 < n && sql[i+1] == '/':
			inExec = false
			i += 2
		case strings.IndexByte(syn.StringQuotes, c) >= 0:
			emit(TokenString, i)
			i = skipQuoted(sql, i, syn.BackslashEscapes)
		case strings.IndexByte(syn.IdentQuotes, c) >= 0:
			emit(TokenIdent, i)
			i = skipQuoted(sql, i, false)
		case isWordByte(c):
			start := i
			for i < n && isWordByte(sql[i]) {
				i++
			}
			emit(strings.ToUpper(sql[start:i]), start)
		default:
			emit(string(c), i)
			i++
		}
	}
}

// execCommentOpen returns the length of an executable comment opener at the
// start of s ("/*!" for MySQL and MariaDB, "/*M!" for MariaDB only), or 0.
func execCommentOpen(s string) int {
	switch {
	case strings.HasPrefix(s, "/*!"):
		return 3
	case strings.HasPrefix(s, "/*M!"), strings.HasPrefix(s, "/*m!"):
		return 4
	}
	return 0
}

// skipLine returns the offset after the end of the line at i.
func skipLine(sql string, i int) int {
	if nl := strings.IndexByte(sql[i:], '\n'); nl >= 0 {
		return i + nl + 1
	}
	return len(sql)
}

// skipQuoted returns the offset after the quoted literal starting at i. A doubled quote is an escaped quote.
func skipQuoted(sql string, i int, backslash bool) int {
	q := sql[i]
	n := len(sql)
	for i++; i < n; i++ {
		switch {
		case backslash && sql[i] == '\\':
			i++
		case sql[i] == q:
			if i+1 < n && sql[i+1] == q {
				i++
				continue
			}
			return i + 1
		}
	}
	return n
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func isWordByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// Tokens returns the tokens of sql outside comments: words upper-cased, string
// literals as TokenString, quoted identifiers as TokenIdent and other
// characters as themselves.
func Tokens(sql string, syn Syntax) []string {
	var out []string
	scan(sql, syn, func(tok string, _ int) { out = append(out, tok) })
	return out
}

// SplitStatements splits sql on top-level semicolons, ignoring semicolons in
// literals, quoted identifiers and comments. Statements are trimmed, and
// empty or comment-only statements are dropped. Client-side commands such as
// `DELIMITER` are not understood, so compound statements with semicolons in a
// BEGIN ... END body (procedures, functions, triggers) split into pieces; run
// those with the engine's own client.
func SplitStatements(sql string, syn Syntax) []string {
	var out []string
	start := 0
	hasCode := false
	flush := func(end int) {
		if hasCode {
			out = append(out, strings.TrimSpace(sql[start:end]))
		}
		hasCode = false
	}
	scan(sql, syn, func(tok string, pos int) {
		if tok == ";" {
			flush(pos)
			start = pos + 1
			return
		}
		hasCode = true
	})
	flush(len(sql))
	return out
}

// LeadingKeyword returns the first token of a statement (an upper-cased word,
// or a character such as "("), skipping comments. "" for an empty statement.
func LeadingKeyword(stmt string, syn Syntax) string {
	first := ""
	scan(stmt, syn, func(tok string, _ int) {
		if first == "" {
			first = tok
		}
	})
	return first
}

// Destructive reports why a statement needs confirmation, or "" when it
// doesn't. It is a simple leading-keyword check:
//
//   - DROP, TRUNCATE and ALTER statements are always destructive.
//   - DELETE and UPDATE are destructive when the statement contains no WHERE
//     word outside literals and comments.
//
// Limits: a WHERE that only appears in a subquery counts as a WHERE (so
// `DELETE FROM t WHERE 1` and `UPDATE t SET a = (SELECT b FROM u WHERE c)` are
// not flagged), statements that start with something else (`WITH ... DELETE`,
// `CALL proc()`, `REPLACE`, `RENAME`, `GRANT`, `SET`, `LOAD DATA`) are never
// flagged, and the check knows nothing about triggers or foreign key cascades.
// It is a guard against slips, not a security boundary.
func Destructive(stmt string, syn Syntax) string {
	toks := Tokens(stmt, syn)
	if len(toks) == 0 {
		return ""
	}
	switch toks[0] {
	case "DROP", "TRUNCATE", "ALTER":
		return toks[0] + " statement"
	case "DELETE", "UPDATE":
		for _, t := range toks[1:] {
			if t == "WHERE" {
				return ""
			}
		}
		return toks[0] + " without WHERE"
	}
	return ""
}
