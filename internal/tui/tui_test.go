package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// newTestModel builds a model on a throwaway config dir (configured, so no wizard).
func newTestModel(t *testing.T, w, h int) *model {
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
	m := newModel(ui.Context{App: a, Theme: ui.NewPlainTheme(), Ctx: context.Background()})
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

// view returns the rendered screen without styling.
func view(m *model) string { return ui.Plain(m.render()) }

// press delivers a key press by its string form ("tab", "ctrl+p", "q"...).
func press(m *model, k string) tea.Cmd {
	var msg tea.KeyPressMsg
	switch k {
	case "tab":
		msg = tea.KeyPressMsg{Code: tea.KeyTab}
	case "esc":
		msg = tea.KeyPressMsg{Code: tea.KeyEscape}
	case "ctrl+p":
		msg = tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}
	default:
		msg = tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
	}
	_, cmd := m.Update(msg)
	return cmd
}

func TestLayoutWideAndNarrow(t *testing.T) {
	wide := view(newTestModel(t, 120, 35))
	if !strings.Contains(wide, "Dashboard") || !strings.Contains(wide, "│") {
		t.Errorf("wide layout lacks the sidebar:\n%s", wide)
	}
	narrow := newTestModel(t, 70, 24)
	out := view(narrow)
	if strings.Contains(out, "│") || !strings.Contains(out, "webman · Dashboard (1/9)") {
		t.Errorf("narrow layout should collapse the sidebar into a header:\n%s", out)
	}
	if n := len(strings.Split(out, "\n")); n != 24 {
		t.Errorf("narrow layout is %d lines, want 24", n)
	}
}

func TestSwitchViewsAndHelp(t *testing.T) {
	m := newTestModel(t, 120, 35)
	press(m, "tab")
	if m.active != 1 {
		t.Fatalf("tab: active = %d, want 1", m.active)
	}
	press(m, "?")
	if m.overlay != overlayHelp || !strings.Contains(view(m), "command palette") {
		t.Errorf("? did not open the help overlay")
	}
	press(m, "esc")
	if m.overlay != overlayNone {
		t.Errorf("esc did not close the help overlay")
	}
}

func TestPaletteFuzzy(t *testing.T) {
	m := newTestModel(t, 120, 35)
	press(m, "ctrl+p")
	for _, r := range "gohist" {
		press(m, string(r))
	}
	if len(m.palette.shown) == 0 || m.palette.entries[m.palette.shown[0]].title != "Go to History" {
		t.Fatalf("palette top match = %v, want Go to History", m.palette.shown)
	}
}

func TestTaskModalStreamsAndCloses(t *testing.T) {
	m := newTestModel(t, 100, 30)
	release := make(chan struct{})
	started := make(chan struct{})
	done := false
	m.Update(taskStartMsg{def: ui.TaskMsg{
		Title: "Long operation",
		Run: func(ctx context.Context, sink progress.Sink) error {
			sink.Step("First step")
			sink.Output("tool says hello")
			close(started)
			<-release
			return apperr.Failed("it broke").WithHint("try again")
		},
		Done: func(err error) tea.Msg {
			done = true
			return nil
		},
	}})
	<-started
	// Drain the two progress events.
	for i := 0; i < 2; i++ {
		m.Update(<-m.task.events)
	}
	out := view(m)
	for _, want := range []string{"Long operation", "First step", "tool says hello", "esc cancels"} {
		if !strings.Contains(out, want) {
			t.Errorf("task modal lacks %q:\n%s", want, out)
		}
	}
	close(release)
	_, cmd := m.Update(<-m.task.events)
	if m.modal != nil || m.task != nil {
		t.Errorf("the modal should close when the task is done")
	}
	if cmd == nil {
		t.Fatal("expected the Done command")
	}
	cmd()
	if !done {
		t.Errorf("Done was not called")
	}
}

func TestErrorBannerShowsHintAndDismisses(t *testing.T) {
	m := newTestModel(t, 100, 30)
	m.Update(ui.ErrMsg{Err: apperr.Invalid("nginx: [emerg] bad directive", "The nginx config test failed.").WithHint("Fix the directive.")})
	out := view(m)
	for _, want := range []string{"The nginx config test failed.", "[emerg] bad directive", "Fix the directive."} {
		if !strings.Contains(out, want) {
			t.Errorf("banner lacks %q:\n%s", want, out)
		}
	}
	press(m, "esc")
	if m.banner != nil {
		t.Errorf("esc did not dismiss the banner")
	}
}

func TestSafeTurnsPanicIntoError(t *testing.T) {
	msg := safe(func() tea.Msg { panic("boom") })()
	em, ok := msg.(ui.ErrMsg)
	if !ok || !strings.Contains(em.Err.Error(), "boom") {
		t.Errorf("safe returned %#v, want an ErrMsg mentioning the panic", msg)
	}
}

func TestFuzzy(t *testing.T) {
	if _, ok := ui.Fuzzy("nr", "Nginx: reload"); !ok {
		t.Errorf("nr should match Nginx: reload")
	}
	if _, ok := ui.Fuzzy("zz", "Nginx: reload"); ok {
		t.Errorf("zz should not match")
	}
}
