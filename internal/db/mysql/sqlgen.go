package mysql

import (
	"encoding/hex"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/db"
)

// quoteIdent backtick-quotes an identifier, doubling embedded backticks.
func quoteIdent(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// quoteTable returns `db`.`table`, or `table` when database is "".
func quoteTable(database, table string) string {
	if database == "" {
		return quoteIdent(table)
	}
	return quoteIdent(database) + "." + quoteIdent(table)
}

// quoteString renders s as a single-quoted string literal. With backslash
// escapes on (the default sql_mode), backslashes and control characters are
// escaped; with NO_BACKSLASH_ESCAPES only quotes are doubled.
func quoteString(s string, noBackslashEscapes bool) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('\'')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'':
			b.WriteString("''")
		case noBackslashEscapes:
			b.WriteByte(c)
		case c == '\\':
			b.WriteString(`\\`)
		case c == 0:
			b.WriteString(`\0`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == 0x1a:
			b.WriteString(`\Z`)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// quoteLiteral renders a value as an SQL literal for Statement.Preview only.
func quoteLiteral(v db.Value) string {
	switch {
	case v.Null:
		return "NULL"
	case v.Binary:
		return v.Text
	}
	return quoteString(v.Text, false)
}

// valueArg converts a cell value to a driver argument: nil for NULL, bytes for binary hex values, else the string.
func valueArg(v db.Value) (any, error) {
	switch {
	case v.Null:
		return nil, nil
	case v.Binary:
		raw, err := decodeHex(v.Text)
		if err != nil {
			return nil, err
		}
		return raw, nil
	}
	return v.Text, nil
}

// decodeHex parses a "0x..." literal.
func decodeHex(s string) ([]byte, error) {
	h, ok := strings.CutPrefix(strings.ToLower(s), "0x")
	if !ok {
		return nil, apperr.BadArg("Binary value %q must be a 0x... hex literal.", s)
	}
	raw, err := hex.DecodeString(h)
	if err != nil {
		return nil, apperr.BadArg("Binary value %q is not valid hex.", s)
	}
	return raw, nil
}

// cellValue converts a scanned column to a db.Value: NULL, UTF-8 text, or a 0x hex literal with Binary set.
func cellValue(b []byte, isNull bool) db.Value {
	if isNull {
		return db.Null
	}
	if utf8.Valid(b) {
		return db.Str(string(b))
	}
	return db.Value{Text: "0x" + hex.EncodeToString(b), Binary: true}
}

// planChange builds the statement for a row change against a known schema.
// Values are placeholders in schema column order; the key follows
// TableSchema.RowKey order. Update and delete end with LIMIT 1.
func planChange(schema *db.TableSchema, ch db.RowChange) (*db.Statement, error) {
	table := quoteTable(ch.DB, ch.Table)
	key := schema.RowKey()
	if len(key) == 0 {
		return nil, apperr.BadArg("Table %s has no primary key or NOT NULL unique key, so its rows are read-only.", ch.Table).
			WithHint("Rows can only be edited when they can be identified exactly. Add a primary key, or change the table with `webman db query`.")
	}
	cols := map[string]bool{}
	for _, c := range schema.Columns {
		cols[c.Name] = true
	}
	for name := range ch.Values {
		if !cols[name] {
			return nil, apperr.BadArg("Table %s has no column %q.", ch.Table, name)
		}
	}
	// Values in schema column order, so the SQL is deterministic
	var setCols []string
	for _, c := range schema.Columns {
		if _, ok := ch.Values[c.Name]; ok {
			setCols = append(setCols, c.Name)
		}
	}

	var sqlText, preview strings.Builder
	var args []any
	addValue := func(v db.Value) error {
		a, err := valueArg(v)
		if err != nil {
			return err
		}
		args = append(args, a)
		sqlText.WriteString("?")
		preview.WriteString(quoteLiteral(v))
		return nil
	}
	both := func(s string) {
		sqlText.WriteString(s)
		preview.WriteString(s)
	}
	where := func() error {
		if err := checkKey(ch, key); err != nil {
			return err
		}
		both(" WHERE ")
		for i, k := range key {
			if i > 0 {
				both(" AND ")
			}
			both(quoteIdent(k) + " = ")
			if err := addValue(ch.Key[k]); err != nil {
				return err
			}
		}
		both(" LIMIT 1")
		return nil
	}

	switch ch.Kind {
	case db.ChangeUpdate:
		if len(setCols) == 0 {
			return nil, apperr.BadArg("Nothing to update: give at least one column to set.").WithUsage()
		}
		both("UPDATE " + table + " SET ")
		for i, c := range setCols {
			if i > 0 {
				both(", ")
			}
			both(quoteIdent(c) + " = ")
			if err := addValue(ch.Values[c]); err != nil {
				return nil, err
			}
		}
		if err := where(); err != nil {
			return nil, err
		}
	case db.ChangeInsert:
		if len(ch.Key) > 0 {
			return nil, apperr.BadArg("An insert takes column values only, not a key.").WithUsage()
		}
		quoted := make([]string, len(setCols))
		for i, c := range setCols {
			quoted[i] = quoteIdent(c)
		}
		both("INSERT INTO " + table + " (" + strings.Join(quoted, ", ") + ") VALUES (")
		for i, c := range setCols {
			if i > 0 {
				both(", ")
			}
			if err := addValue(ch.Values[c]); err != nil {
				return nil, err
			}
		}
		both(")")
	case db.ChangeDelete:
		if len(ch.Values) > 0 {
			return nil, apperr.BadArg("A delete takes a key only, not column values.").WithUsage()
		}
		both("DELETE FROM " + table)
		if err := where(); err != nil {
			return nil, err
		}
	default:
		return nil, apperr.BadArg("Unknown row change kind %q. Use update, insert or delete.", ch.Kind)
	}
	return &db.Statement{Change: ch, SQL: sqlText.String(), Args: args, Preview: preview.String()}, nil
}

// checkKey requires ch.Key to hold exactly the row key columns, none of them NULL.
func checkKey(ch db.RowChange, key []string) error {
	given := make([]string, 0, len(ch.Key))
	for k := range ch.Key {
		given = append(given, k)
	}
	sort.Strings(given)
	want := slices.Clone(key)
	sort.Strings(want)
	if !slices.Equal(given, want) {
		return apperr.BadArg("The row must be identified by exactly the key column(s) %s of table %s.", strings.Join(key, ", "), ch.Table).
			WithHint("Pass one --key COLUMN=VALUE for each of: %s.", strings.Join(key, ", ")).WithUsage()
	}
	for _, k := range key {
		if ch.Key[k].Null {
			return apperr.BadArg("Key column %q can't be NULL.", k)
		}
	}
	return nil
}

// normalizePrivileges upper-cases privileges and checks them against the engine's list. ALL becomes ALL PRIVILEGES.
func normalizePrivileges(privs []string) (string, error) {
	if len(privs) == 0 {
		return "", apperr.BadArg("No privileges given.")
	}
	out := make([]string, 0, len(privs))
	for _, p := range privs {
		norm := strings.Join(strings.Fields(strings.ToUpper(p)), " ")
		if norm == "ALL PRIVILEGES" {
			norm = "ALL"
		}
		if !slices.Contains(privileges, norm) {
			return "", apperr.BadArg("Unknown privilege %q.", p).WithHint("Use one of: %s.", strings.Join(privileges, ", "))
		}
		if norm == "ALL" {
			norm = "ALL PRIVILEGES"
		}
		if !slices.Contains(out, norm) {
			out = append(out, norm)
		}
	}
	return strings.Join(out, ", "), nil
}

// grantTarget returns `db`.* with the LIKE wildcards _ and % escaped (GRANT
// treats them as patterns), or *.* for "*".
func grantTarget(database string) string {
	if database == "*" {
		return "*.*"
	}
	escaped := strings.NewReplacer(`\`, `\\`, "_", `\_`, "%", `\%`).Replace(database)
	return quoteIdent(escaped) + ".*"
}

// validName checks a database or account name for what MariaDB accepts in a quoted identifier.
func validName(kind, name string, max int) error {
	switch {
	case name == "":
		return apperr.BadArg("The %s name is empty.", kind)
	case utf8.RuneCountInString(name) > max:
		return apperr.BadArg("The %s name %q is longer than %d characters.", kind, name, max)
	case strings.ContainsRune(name, 0):
		return apperr.BadArg("The %s name %q contains a NUL character.", kind, name)
	case strings.HasSuffix(name, " "):
		return apperr.BadArg("The %s name %q ends with a space.", kind, name)
	case strings.HasPrefix(name, "-"):
		return apperr.BadArg("The %s name %q starts with a dash.", kind, name)
	}
	return nil
}
