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
		"  select 1":           "SELECT",
		"-- c\n(SELECT 1)":     "(",
		"/* x */ show tables":  "SHOW",
		"":                     "",
		"# only a comment":     "",
		"/*!50000 SELECT 1 */": "SELECT",
	}
	for in, want := range cases {
		if got := LeadingKeyword(in, mysqlSyntax); got != want {
			t.Errorf("LeadingKeyword(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRedactSQL(t *testing.T) {
	cases := map[string]string{
		"CREATE USER a IDENTIFIED BY 'p''w'":      "CREATE USER a IDENTIFIED BY '***'",
		"ALTER USER a@b identified by \"x\\\"y\"": "ALTER USER a@b identified by '***'",
		"SET PASSWORD FOR a = PASSWORD('s3')":     "SET PASSWORD FOR a = PASSWORD('***')",
		"SELECT 'IDENTIFIED' FROM t":              "SELECT 'IDENTIFIED' FROM t",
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
