package templates

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/system"
	builtin "github.com/LucasionGS/webman/templates"
)

// newTestService builds a Service over a temp config dir with the embedded built-ins and no git sources.
func newTestService(t *testing.T) *Service {
	t.Helper()
	paths := config.PathsIn(t.TempDir())
	cfg := config.Defaults()
	cfg.Templates.Sources = nil
	cfg.PHP.SocketPattern = "/run/php/php{version}-fpm.sock"
	return NewService(cfg, paths, nil, system.DetectOS(), builtin.FS, func() error { return nil })
}

func writeTemplate(t *testing.T, root, name, manifest, vhost string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, VhostFile), []byte(vhost), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestBuiltinTemplatesValidate(t *testing.T) {
	s := newTestService(t)
	for _, name := range []string{"static", "php", "proxy", "spa"} {
		problems, err := s.Validate(context.Background(), filepath.Join("..", "..", "templates", name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, p := range problems {
			t.Errorf("%s: %s: %s", name, p.File, p.Message)
		}
	}
}

func TestRenderBuiltinVhosts(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	for _, name := range []string{"static", "php", "proxy", "spa"} {
		tpl, err := s.Get(ctx, "builtin/"+name)
		if err != nil {
			t.Fatal(err)
		}
		rc, err := s.NewContext(ctx, "my-site.example.com", []string{"www.example.com"})
		if err != nil {
			t.Fatal(err)
		}
		rc.PhpSocket = "/run/php/php8.4-fpm.sock"
		if _, err := s.ResolveVars(tpl, rc, nil, nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out, err := s.RenderVhost(tpl, rc)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		text := string(out)
		if !strings.HasPrefix(text, "# webman: template=builtin/"+name+"\n") {
			t.Errorf("%s: missing marker: %q", name, text[:40])
		}
		if !strings.Contains(text, "server_name my-site.example.com www.example.com;") {
			t.Errorf("%s: server_name not rendered", name)
		}
	}
}

func TestResolveVars(t *testing.T) {
	s := newTestService(t)
	tpl := &Template{Ref: "local/x", Manifest: Manifest{Name: "x", Variables: []Variable{
		{Name: "a", Default: "one"},
		{Name: "b", Default: `{{ .Vars.a }}-two`},
		{Name: "mode", Default: "dev", Choices: []string{"dev", "prod"}},
		{Name: "need", Required: true},
		{Name: "upstream_port", Default: "3000"},
	}}}
	newRC := func() *RenderContext {
		rc, err := s.NewContext(context.Background(), "a.test", nil)
		if err != nil {
			t.Fatal(err)
		}
		return rc
	}

	rc := newRC()
	vars, err := s.ResolveVars(tpl, rc, map[string]string{"need": "yes", "a": "uno"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if vars["a"] != "uno" || vars["b"] != "uno-two" || vars["mode"] != "dev" || rc.UpstreamPort != 3000 {
		t.Errorf("unexpected vars: %v port=%d", vars, rc.UpstreamPort)
	}

	for name, given := range map[string]map[string]string{
		"missing required": {},
		"unknown variable": {"need": "x", "nope": "1"},
		"bad choice":       {"need": "x", "mode": "staging"},
		"bad port":         {"need": "x", "upstream_port": "abc"},
	} {
		_, err := s.ResolveVars(tpl, newRC(), given, nil)
		if ae := apperr.As(err); ae == nil || ae.Code != apperr.BadArgs {
			t.Errorf("%s: want BadArgs, got %v", name, err)
		}
	}

	// A prompt is asked for variables that have a prompt text, and for required ones without a default.
	tpl.Variables[0].Prompt = "A"
	asked := []string{}
	_, err = s.ResolveVars(tpl, newRC(), nil, func(v Variable, def string) (string, error) {
		asked = append(asked, v.Name)
		return "typed", nil
	})
	if err != nil || strings.Join(asked, ",") != "a,need" {
		t.Errorf("asked %v, err %v", asked, err)
	}
}

func TestInvalidVhostIsRefused(t *testing.T) {
	s := newTestService(t)
	dir := writeTemplate(t, t.TempDir(), "broken", "name: broken\ndescription: x\n", "server {\n  listen 80;\n")
	tpl, err := loadTemplateFS(os.DirFS(dir), "broken", SourceLocal, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	rc, _ := s.NewContext(context.Background(), "a.test", nil)
	_, err = s.RenderVhost(tpl, rc)
	if ae := apperr.As(err); ae == nil || ae.Code != apperr.Validation {
		t.Fatalf("want a validation error, got %v", err)
	}
	problems, err := s.Validate(context.Background(), dir)
	if err != nil || !hasFatal(problems) {
		t.Errorf("Validate should report a fatal problem: %v %v", problems, err)
	}
}

func TestResolutionOrder(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	writeTemplate(t, s.paths.TemplatesDir, "static", "name: static\ndescription: mine\n", "server { listen 80; }\n")
	tpl, err := s.Get(ctx, "static")
	if err != nil || tpl.Source != SourceLocal {
		t.Fatalf("local should win: %v %v", tpl, err)
	}
	tpl, err = s.Get(ctx, "builtin/static")
	if err != nil || tpl.Source != SourceBuiltin {
		t.Fatalf("source/name should force the source: %v %v", tpl, err)
	}
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	shadowed := 0
	for _, l := range list {
		if l.Shadowed {
			shadowed++
			if l.Template.Source != SourceBuiltin || l.Template.Name != "static" {
				t.Errorf("unexpected shadowed template %s", l.Template.Ref)
			}
		}
	}
	if shadowed != 1 {
		t.Errorf("want 1 shadowed template, got %d", shadowed)
	}
	if _, err := s.Get(ctx, "nope/static"); apperr.CodeOf(err) != apperr.BadArgs {
		t.Errorf("unknown source: %v", err)
	}
}

func TestUpsertEnv(t *testing.T) {
	in := "APP_NAME=x\n# DB_HOST=127.0.0.1\nDB_DATABASE=old\n"
	out := string(upsertEnv([]byte(in), []string{"DB_DATABASE", "DB_HOST", "DB_PASSWORD"}, map[string]string{
		"DB_DATABASE": "shop", "DB_HOST": "localhost", "DB_PASSWORD": `pa ss"$`,
	}))
	want := "APP_NAME=x\nDB_HOST=localhost\nDB_DATABASE=shop\nDB_PASSWORD=\"pa ss\\\"\\$\"\n"
	if out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestVersionLess(t *testing.T) {
	if !versionLess("8.3", "8.10") || versionLess("8.4", "8.4") || versionLess("8.4", "7.4") {
		t.Error("versionLess is wrong")
	}
}

func TestNewTemplate(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	dir, err := s.New(ctx, "mine", "")
	if err != nil {
		t.Fatal(err)
	}
	// The skeleton is a valid starting point, apart from its placeholder description.
	problems, err := s.Validate(ctx, dir)
	if err != nil || hasFatal(problems) {
		t.Fatalf("skeleton is invalid: %v %v", problems, err)
	}
	if _, err := s.New(ctx, "mine", ""); apperr.CodeOf(err) != apperr.BadArgs {
		t.Errorf("creating twice should fail: %v", err)
	}
	if _, err := s.New(ctx, "copy", "builtin/php"); err != nil {
		t.Fatal(err)
	}
	if tpl, err := s.Get(ctx, "local/copy"); err != nil || tpl.Name != "copy" {
		t.Errorf("copied template: %v %v", tpl, err)
	}
}

func TestShquote(t *testing.T) {
	for in, want := range map[string]string{"plain": `'plain'`, "it's": `'it'\''s'`, "a b;$(x)": `'a b;$(x)'`} {
		if got := shquote(in); got != want {
			t.Errorf("shquote(%q) = %s, want %s", in, got, want)
		}
	}
}
