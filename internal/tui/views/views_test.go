package views

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/db"
	"github.com/LucasionGS/webman/internal/logs"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

func testContext(t *testing.T) ui.Context {
	t.Helper()
	dir := t.TempDir()
	paths := config.Paths{Dir: dir, ConfigFile: filepath.Join(dir, "config.yaml"), CredentialsFile: filepath.Join(dir, "credentials.yaml")}
	if err := os.WriteFile(paths.ConfigFile, []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(app.Options{Paths: &paths})
	if err != nil {
		t.Fatal(err)
	}
	return ui.Context{App: a, Theme: ui.NewPlainTheme(), Ctx: context.Background()}
}

func press(k string) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
}

// errOf runs cmd and returns the error of the ErrMsg it produces, or nil.
func errOf(cmd tea.Cmd) error {
	if cmd == nil {
		return nil
	}
	if m, ok := cmd().(ui.ErrMsg); ok {
		return m.Err
	}
	return nil
}

func TestDNSWithoutProviderExplainsSetup(t *testing.T) {
	v := NewDNS(testContext(t))
	out := ui.Plain(v.Render(80, 24))
	for _, want := range []string{"No DNS provider is configured", "dns.provider", "Press s to open Settings"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	_, cmd := v.Update(press("s"))
	if m, ok := cmd().(ui.SwitchViewMsg); !ok || m.ID != "settings" {
		t.Errorf("s should jump to settings, got %#v", cmd())
	}
}

func TestDatabasesRefusesEditingKeylessTables(t *testing.T) {
	v := NewDatabases(testContext(t))
	v.screen, v.profile, v.database, v.table = scrRows, "local", "shop", "nokey"
	v.caps = db.Capabilities{RowEdit: true}
	v.tables = []db.Table{{Name: "nokey", Kind: "table"}}
	v.Update(dbRowsMsg{profile: "local", database: "shop", table: "nokey", page: &db.RowPage{
		Columns: []string{"a"}, Rows: [][]db.Value{{db.Str("1")}}, Total: 1,
	}})
	for _, k := range []string{"e", "D"} {
		_, cmd := v.Update(press(k))
		err := errOf(cmd)
		if err == nil || !strings.Contains(err.Error(), "no primary key") {
			t.Errorf("%s on a keyless table should be refused, got %v", k, err)
		}
	}
	if v.form != nil {
		t.Error("no edit form should open for a keyless table")
	}
}

func TestDatabasesEditPlansUpdateByKey(t *testing.T) {
	v := NewDatabases(testContext(t))
	v.screen, v.profile, v.database, v.table = scrRows, "local", "shop", "items"
	v.caps = db.Capabilities{RowEdit: true}
	v.Update(dbRowsMsg{profile: "local", database: "shop", table: "items", page: &db.RowPage{
		Columns: []string{"id", "name"}, Key: []string{"id"}, Total: 2,
		Rows: [][]db.Value{{db.Str("1"), db.Str("a")}, {db.Str("2"), db.Null}},
	}})
	v.Update(press("j"))
	v.Update(press("l"))
	v.Update(press("e"))
	if v.form == nil || v.action != formEditCell {
		t.Fatal("e should open the cell form")
	}
	if !v.form.On("null") {
		t.Error("the NULL toggle should start on for a NULL cell")
	}
	if got := v.rowKey(1); got["id"].Text != "2" || len(got) != 1 {
		t.Errorf("row key = %#v", got)
	}
}

func TestDbCell(t *testing.T) {
	cases := map[string]db.Value{"NULL": db.Null, "abc": db.Str("abc"), "0xff": {Text: "ff", Binary: true}}
	for want, val := range cases {
		if got := dbCell(val); got != want {
			t.Errorf("dbCell(%#v) = %q, want %q", val, got, want)
		}
	}
}

func TestLogsStatsShowApproximateNote(t *testing.T) {
	v := NewLogs(testContext(t))
	v.site, v.stats = "example.com", true
	v.st = &logs.Stats{
		From: time.Now().Add(-time.Hour), To: time.Now(), Total: 10, Status2xx: 8, Status4xx: 2, Truncated: true, BucketSeconds: 60,
		P50RequestTime: 0.01, P95RequestTime: 0.2, P99RequestTime: 0.5,
		Top:    map[logs.GroupBy][]logs.Count{logs.ByPath: {{Key: "/a", Count: 7, Percent: 70}}},
		Series: []logs.Bucket{{Count: 1}, {Count: 5}, {Count: 4}},
	}
	out := ui.Plain(v.Render(100, 40))
	for _, want := range []string{"2xx", "80%", "p95", "/a", "approximate"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats page lacks %q:\n%s", want, out)
		}
	}
}

func TestLogsBufferStaysBounded(t *testing.T) {
	v := NewLogs(testContext(t))
	v.site, v.gen = "x", 1
	v.follow = &logFollow{cancel: func() {}, ch: make(chan logBatchMsg)}
	batch := make([]logs.Entry, LOG_BUFFER)
	for i := 0; i < 3; i++ {
		v.Update(logBatchMsg{gen: 1, entries: batch})
	}
	if len(v.entries) != LOG_BUFFER {
		t.Errorf("buffer = %d, want %d", len(v.entries), LOG_BUFFER)
	}
}

func TestLogsLeaveStopsFollow(t *testing.T) {
	v := NewLogs(testContext(t))
	stopped := false
	v.follow = &logFollow{cancel: func() { stopped = true }, ch: make(chan logBatchMsg)}
	v.Leave()
	if !stopped || v.follow != nil {
		t.Error("Leave should cancel the follow")
	}
}

func TestFormWindowKeepsFocusVisible(t *testing.T) {
	var fields []*ui.Field
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		fields = append(fields, ui.Text(n, n, "", ""))
	}
	f := ui.NewForm("T", fields...)
	f.Height = 8
	f.Focus = 7
	out := ui.Plain(strings.Join(f.View(ui.NewPlainTheme(), 60), "\n"))
	if !strings.Contains(out, "h ") || strings.Contains(out, "\na ") {
		t.Errorf("window should follow the focus:\n%s", out)
	}
	if len(strings.Split(out, "\n")) > 9 {
		t.Errorf("form exceeds its height:\n%s", out)
	}
}
