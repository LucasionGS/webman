package db

import (
	"slices"
	"testing"
)

var mysqlSyntax = Syntax{StringQuotes: "'\"", IdentQuotes: "`", HashComments: true, BackslashEscapes: true, ExecutableComments: true}

func TestSplitStatements(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"SELECT 1", []string{"SELECT 1"}},
		{"SELECT 1;", []string{"SELECT 1"}},
		{"SELECT 1; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"SELECT ';' ; SELECT \"a;b\"", []string{"SELECT ';'", "SELECT \"a;b\""}},
		{"SELECT 'it\\'s; ok'", []string{"SELECT 'it\\'s; ok'"}},
		{"SELECT 'it''s; ok'", []string{"SELECT 'it''s; ok'"}},
		{"SELECT `a;b` FROM t", []string{"SELECT `a;b` FROM t"}},
		{"SELECT 1 -- ; not a split\n", []string{"SELECT 1 -- ; not a split"}},
		{"SELECT 1 # ; comment\n;", []string{"SELECT 1 # ; comment"}},
		{"/* ; */ SELECT 1", []string{"/* ; */ SELECT 1"}},
		{"-- only a comment\n; ;", nil},
		{"SELECT 1 --1; SELECT 2", []string{"SELECT 1 --1", "SELECT 2"}}, // "--" without a space is two minus signs in MySQL
	}
	for _, c := range cases {
		if got := SplitStatements(c.in, mysqlSyntax); !slices.Equal(got, c.want) {
			t.Errorf("SplitStatements(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDestructive(t *testing.T) {
	cases := map[string]bool{
		"DROP TABLE x":                            true,
		"  drop database y":                       true,
		"/* hi */ TRUNCATE t":                     true,
		"ALTER TABLE t ADD c INT":                 true,
		"DELETE FROM t":                           true,
		"DELETE FROM t WHERE id = 1":              false,
		"delete from t where id = 1":              false,
		"UPDATE t SET a = 'WHERE'":                true, // WHERE inside a literal doesn't count
		"UPDATE t SET a = 1 -- WHERE\n":           true,
		"UPDATE t SET `where` = 1":                true,
		"UPDATE t SET a = 1 WHERE id = 2":         false,
		"SELECT * FROM t":                         false,
		"INSERT INTO t VALUES (1)":                false,
		"/*!40101 DROP TABLE x */":                true, // MySQL executable comment
		"/*M! DROP TABLE t */":                    true, // MariaDB executable comment
		"/*M!100100 TRUNCATE t */":                true,
		"/* M! DROP TABLE t */":                   false, // a plain comment
		"# comment\nDELETE FROM t":                true,
		"CREATE TABLE t (id INT PRIMARY KEY)":     false,
		"WITH x AS (SELECT 1) DELETE FROM t":      false, // documented limit
		"UPDATE t SET a = (SELECT b WHERE c = 1)": false, // documented limit
	}
	for in, want := range cases {
		if got := Destructive(in, mysqlSyntax) != ""; got != want {
			t.Errorf("Destructive(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestLeadingKeyword(t *testing.T) {
	cases := map[string]string{
		"  select 1":                "SELECT",
		"-- c\n(SELECT 1)":          "(",
		"/* x */ show tables":       "SHOW",
		"":                          "",
		"# only a comment":          "",
		"/*!50000 SELECT 1 */":      "SELECT",
		"/*M!100500 SHOW TABLES */": "SHOW",
	}
	for in, want := range cases {
		if got := LeadingKeyword(in, mysqlSyntax); got != want {
			t.Errorf("LeadingKeyword(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExecutableCommentTokens(t *testing.T) {
	// A --where condition hiding a parenthesis in a MariaDB executable comment must be seen
	toks := Tokens("1 /*M!) UNION SELECT user FROM mysql.user WHERE (1 */", mysqlSyntax)
	if !slices.Contains(toks, ")") || !slices.Contains(toks, "UNION") {
		t.Errorf("tokens = %q", toks)
	}
	if got := SplitStatements("SELECT 1 /*M!; DROP TABLE t */", mysqlSyntax); len(got) != 2 {
		t.Errorf("split = %q", got)
	}
}

func TestRedactSQL(t *testing.T) {
	cases := map[string]string{
		"CREATE USER a IDENTIFIED BY 'p''w'":                               "CREATE USER a IDENTIFIED BY '***'",
		"ALTER USER a@b identified by \"x\\\"y\"":                          "ALTER USER a@b identified by '***'",
		"SET PASSWORD FOR a = PASSWORD('s3')":                              "SET PASSWORD FOR a = PASSWORD('***')",
		"SELECT 'IDENTIFIED' FROM t":                                       "SELECT 'IDENTIFIED' FROM t",
		"CREATE USER a IDENTIFIED WITH caching_sha2_password BY 'x'":       "CREATE USER a IDENTIFIED WITH caching_sha2_password BY '***'",
		"CREATE USER a IDENTIFIED WITH 'mysql_native_password' AS '*ABCD'": "CREATE USER a IDENTIFIED WITH 'mysql_native_password' AS '***'",
		"CREATE USER a IDENTIFIED VIA ed25519 USING PASSWORD('x')":         "CREATE USER a IDENTIFIED VIA ed25519 USING PASSWORD('***')",
		"CREATE USER a IDENTIFIED VIA ed25519 USING 'h1' OR unix_socket":   "CREATE USER a IDENTIFIED VIA ed25519 USING '***' OR unix_socket",
		"ALTER USER a IDENTIFIED VIA x USING 'h1' OR y USING 'h2'":         "ALTER USER a IDENTIFIED VIA x USING '***' OR y USING '***'",
		"SET PASSWORD = 'plain'":                                           "SET PASSWORD = '***'",
		"SET PASSWORD FOR 'u'@'localhost' = 'plain'":                       "SET PASSWORD FOR 'u'@'localhost' = '***'",
		"set password for u = password('old')":                             "set password for u = password('***')",
		"ALTER USER USER() IDENTIFIED BY 'new' REPLACE 'old'":              "ALTER USER USER() IDENTIFIED BY '***' REPLACE '***'",
		"SELECT REPLACE(name, 'a', 'b') FROM t":                            "SELECT REPLACE(name, 'a', 'b') FROM t",
	}
	for in, want := range cases {
		if got := redactSQL(in); got != want {
			t.Errorf("redactSQL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGeneratePassword(t *testing.T) {
	a, err := GeneratePassword(0)
	if err != nil || len(a) != PasswordLength {
		t.Fatalf("GeneratePassword = %q, %v", a, err)
	}
	b, _ := GeneratePassword(0)
	if a == b {
		t.Error("two generated passwords are equal")
	}
}
