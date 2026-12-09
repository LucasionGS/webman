package mysql

import (
	"bufio"
	"slices"
	"strings"
	"testing"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/db"
)

func schemaWith(pk []string, unique [][]string, cols ...string) *db.TableSchema {
	s := &db.TableSchema{DB: "shop", Table: "t", PrimaryKey: pk, UniqueKeys: unique}
	for _, c := range cols {
		s.Columns = append(s.Columns, db.Column{Name: c})
	}
	return s
}

func TestQuoteIdent(t *testing.T) {
	cases := map[string]string{
		"users":        "`users`",
		"we`ird":       "`we``ird`",
		"``":           "``````",
		"a b; DROP x":  "`a b; DROP x`",
		"`; DROP x; `": "```; DROP x; ```",
	}
	for in, want := range cases {
		if got := quoteIdent(in); got != want {
			t.Errorf("quoteIdent(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestQuoteString(t *testing.T) {
	if got := quoteString(`it's a \ test`+"\n", false); got != `'it''s a \\ test\n'` {
		t.Errorf("backslash mode: %s", got)
	}
	if got := quoteString(`it's a \ test`, true); got != `'it''s a \ test'` {
		t.Errorf("no-backslash mode: %s", got)
	}
}

func TestPlanUpdate(t *testing.T) {
	s := schemaWith([]string{"id"}, nil, "id", "na`me", "email")
	st, err := planChange(s, db.RowChange{
		Kind: db.ChangeUpdate, DB: "shop", Table: "t",
		Key:    map[string]db.Value{"id": db.Str("7")},
		Values: map[string]db.Value{"email": db.Str("a@b"), "na`me": db.Null},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantSQL := "UPDATE `shop`.`t` SET `na``me` = ?, `email` = ? WHERE `id` = ? LIMIT 1"
	if st.SQL != wantSQL {
		t.Errorf("SQL:\n got %s\nwant %s", st.SQL, wantSQL)
	}
	// Placeholders follow schema column order, then the key
	if want := []any{nil, "a@b", "7"}; !slices.Equal(st.Args, want) {
		t.Errorf("args = %#v, want %#v", st.Args, want)
	}
	if want := "UPDATE `shop`.`t` SET `na``me` = NULL, `email` = 'a@b' WHERE `id` = '7' LIMIT 1"; st.Preview != want {
		t.Errorf("preview = %s", st.Preview)
	}
}

func TestPlanCompositeKeyOrder(t *testing.T) {
	s := schemaWith([]string{"b", "a"}, nil, "a", "b", "v")
	st, err := planChange(s, db.RowChange{
		Kind: db.ChangeDelete, DB: "shop", Table: "t",
		Key: map[string]db.Value{"a": db.Str("1"), "b": db.Str("2")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "DELETE FROM `shop`.`t` WHERE `b` = ? AND `a` = ? LIMIT 1"; st.SQL != want {
		t.Errorf("SQL = %s", st.SQL)
	}
	if want := []any{"2", "1"}; !slices.Equal(st.Args, want) {
		t.Errorf("args = %#v", st.Args)
	}
}

func TestPlanUniqueKeyFallback(t *testing.T) {
	s := schemaWith(nil, [][]string{{"slug"}}, "slug", "v")
	st, err := planChange(s, db.RowChange{Kind: db.ChangeUpdate, Table: "t",
		Key: map[string]db.Value{"slug": db.Str("x")}, Values: map[string]db.Value{"v": db.Str("it's")}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "UPDATE `t` SET `v` = ? WHERE `slug` = ? LIMIT 1"; st.SQL != want {
		t.Errorf("SQL = %s", st.SQL)
	}
	if !strings.Contains(st.Preview, `'it''s'`) {
		t.Errorf("preview = %s", st.Preview)
	}
}

func TestPlanInsert(t *testing.T) {
	s := schemaWith([]string{"id"}, nil, "id", "name", "data")
	st, err := planChange(s, db.RowChange{Kind: db.ChangeInsert, DB: "shop", Table: "t",
		Values: map[string]db.Value{"data": {Text: "0x00ff", Binary: true}, "name": db.Str("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "INSERT INTO `shop`.`t` (`name`, `data`) VALUES (?, ?)"; st.SQL != want {
		t.Errorf("SQL = %s", st.SQL)
	}
	if b, ok := st.Args[1].([]byte); !ok || len(b) != 2 || b[1] != 0xff {
		t.Errorf("binary arg = %#v", st.Args[1])
	}
	if !strings.HasSuffix(st.Preview, "('x', 0x00ff)") {
		t.Errorf("preview = %s", st.Preview)
	}
}

func TestPlanRefusals(t *testing.T) {
	noKey := schemaWith(nil, nil, "a", "b")
	withKey := schemaWith([]string{"id"}, nil, "id", "a")
	cases := []struct {
		name   string
		schema *db.TableSchema
		ch     db.RowChange
		want   string
	}{
		{"no key update", noKey, db.RowChange{Kind: db.ChangeUpdate, Table: "t", Key: map[string]db.Value{"a": db.Str("1")}, Values: map[string]db.Value{"b": db.Str("2")}}, "read-only"},
		{"no key insert", noKey, db.RowChange{Kind: db.ChangeInsert, Table: "t", Values: map[string]db.Value{"b": db.Str("2")}}, "read-only"},
		{"no key delete", noKey, db.RowChange{Kind: db.ChangeDelete, Table: "t", Key: map[string]db.Value{"a": db.Str("1")}}, "read-only"},
		{"missing key", withKey, db.RowChange{Kind: db.ChangeDelete, Table: "t"}, "exactly the key"},
		{"wrong key column", withKey, db.RowChange{Kind: db.ChangeDelete, Table: "t", Key: map[string]db.Value{"a": db.Str("1")}}, "exactly the key"},
		{"extra key column", withKey, db.RowChange{Kind: db.ChangeDelete, Table: "t", Key: map[string]db.Value{"id": db.Str("1"), "a": db.Str("1")}}, "exactly the key"},
		{"null key", withKey, db.RowChange{Kind: db.ChangeDelete, Table: "t", Key: map[string]db.Value{"id": db.Null}}, "NULL"},
		{"unknown column", withKey, db.RowChange{Kind: db.ChangeUpdate, Table: "t", Key: map[string]db.Value{"id": db.Str("1")}, Values: map[string]db.Value{"nope": db.Str("1")}}, "no column"},
		{"empty update", withKey, db.RowChange{Kind: db.ChangeUpdate, Table: "t", Key: map[string]db.Value{"id": db.Str("1")}}, "Nothing to update"},
	}
	for _, c := range cases {
		_, err := planChange(c.schema, c.ch)
		if err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if ae := apperr.As(err); ae == nil || ae.Code != apperr.BadArgs || !strings.Contains(ae.Message, c.want) {
			t.Errorf("%s: got %v, want BadArgs containing %q", c.name, err, c.want)
		}
	}
}

func TestPrivilegesAndGrantTarget(t *testing.T) {
	got, err := normalizePrivileges([]string{"select", "insert ", "all privileges"})
	if err != nil || got != "SELECT, INSERT, ALL PRIVILEGES" {
		t.Errorf("normalizePrivileges = %q, %v", got, err)
	}
	if _, err := normalizePrivileges([]string{"SELECT; DROP DATABASE x"}); err == nil {
		t.Error("unknown privilege accepted")
	}
	if got := grantTarget("example_com"); got != "`example\\_com`.*" {
		t.Errorf("grantTarget = %s", got)
	}
	if got := grantTarget("*"); got != "*.*" {
		t.Errorf("grantTarget(*) = %s", got)
	}
}

func TestParseMyCnf(t *testing.T) {
	in := "[mysqld]\nuser=mysql\n[client]\nuser = app\npassword = \"p#ss word\"\nsocket=/run/x.sock # comment\n"
	got := parseMyCnf(newScanner(in))
	if got["user"] != "app" || got["password"] != "p#ss word" || got["socket"] != "/run/x.sock" {
		t.Errorf("parseMyCnf = %#v", got)
	}
}

func newScanner(s string) *bufio.Scanner { return bufio.NewScanner(strings.NewReader(s)) }

func TestOptionFileRoundTrip(t *testing.T) {
	for _, pw := range []string{"plain", `back\slash`, `dq"uote`, "sq'uote", "ha#sh", `"mix\'`, " spaced "} {
		enc, err := optionValue(pw)
		if err != nil {
			t.Errorf("optionValue(%q): %v", pw, err)
			continue
		}
		if got := optionFileValue(enc); got != pw {
			t.Errorf("round trip %q -> %s -> %q", pw, enc, got)
		}
	}
	if _, err := optionValue(`a"b'c#d`); err == nil {
		t.Error("ambiguous password accepted")
	}
	if got := optionFileValue(`x # comment`); got != "x" {
		t.Errorf("comment: %q", got)
	}
}
