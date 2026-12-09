package templates

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/nginx/parser"
	"github.com/LucasionGS/webman/internal/system"
	"go.yaml.in/yaml/v3"
)

var variableName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Validate checks a template directory: manifest fields, deps known in
// system.Deps, the vhost template parses and renders with sample data, and
// the result parses with nginx/parser.
func (s *Service) Validate(ctx context.Context, dir string) ([]Problem, error) {
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, apperr.Wrap(apperr.BadArgs, err, "Invalid directory: %s.", dir)
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return nil, apperr.BadArg("Not a directory: %s.", dir)
	}
	problems := []Problem{}
	fatal := func(file, format string, args ...any) {
		problems = append(problems, Problem{File: file, Message: fmt.Sprintf(format, args...), Fatal: true})
	}
	warn := func(file, format string, args ...any) {
		problems = append(problems, Problem{File: file, Message: fmt.Sprintf(format, args...)})
	}

	data, err := os.ReadFile(filepath.Join(abs, ManifestFile))
	if err != nil {
		fatal(ManifestFile, "Missing %s.", ManifestFile)
		return problems, nil
	}
	var m Manifest
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		fatal(ManifestFile, "Invalid manifest: %v", err)
		return problems, nil
	}

	//#region Manifest fields
	switch {
	case !NamePattern.MatchString(m.Name):
		fatal(ManifestFile, "The name %q must be lowercase letters, digits and dashes.", m.Name)
	case m.Name != filepath.Base(abs):
		fatal(ManifestFile, "The name %q must equal the directory name %q.", m.Name, filepath.Base(abs))
	}
	if m.Description == "" {
		warn(ManifestFile, "No description.")
	}
	for _, list := range []struct {
		kind  string
		names []string
	}{{"vhost", m.Requires.Vhost}, {"init", m.Requires.Init}} {
		for _, dep := range list.names {
			if _, ok := system.Deps[dep]; !ok {
				warn(ManifestFile, "requires.%s: %q is not a known dependency, so it is checked as a program name in PATH.", list.kind, dep)
			}
		}
	}
	seen := map[string]bool{}
	for _, v := range m.Variables {
		switch {
		case !variableName.MatchString(v.Name):
			fatal(ManifestFile, "Variable name %q must be lowercase letters, digits and underscores, starting with a letter.", v.Name)
		case seen[v.Name]:
			fatal(ManifestFile, "Variable %s is declared twice.", v.Name)
		}
		seen[v.Name] = true
		if len(v.Choices) > 0 && v.Default != "" && !strings.Contains(v.Default, "{{") && !contains(v.Choices, v.Default) {
			fatal(ManifestFile, "The default of variable %s is not one of its choices.", v.Name)
		}
		if v.Required && v.Default != "" {
			warn(ManifestFile, "Variable %s is required but has a default, so it is never asked for as missing.", v.Name)
		}
	}
	for i, step := range m.Init {
		if strings.TrimSpace(step.Run) == "" {
			fatal(ManifestFile, "Init step %d has no run command.", i+1)
		}
	}
	if m.Database != nil {
		switch {
		case !m.Database.Create:
			warn(ManifestFile, "database is set but create is false, so no database is provisioned.")
		case len(m.Database.Env) > 0 && m.Database.EnvFile == "":
			fatal(ManifestFile, "database.env needs database.env_file.")
		case m.Database.EnvFile != "" && len(m.Database.Env) == 0:
			warn(ManifestFile, "database.env_file is set but database.env is empty.")
		}
	}
	//#endregion

	if len(problems) > 0 && hasFatal(problems) {
		return problems, nil
	}

	//#region Render with sample data
	t := &Template{Manifest: m, Source: SourceLocal, Ref: SourceLocal + "/" + m.Name, Path: abs, FS: os.DirFS(abs)}
	rc, err := s.NewContext(ctx, "example.com", []string{"www.example.com"})
	if err != nil {
		return nil, err
	}
	given := map[string]string{}
	for _, v := range m.Variables {
		if v.Required && v.Default == "" {
			given[v.Name] = "sample"
			if len(v.Choices) > 0 {
				given[v.Name] = v.Choices[0]
			}
		}
	}
	if _, err := s.ResolveVars(t, rc, given, nil); err != nil {
		fatal(ManifestFile, "%s", apperr.From(err).Message)
		return problems, nil
	}
	if m.Database != nil {
		rc.DB = &DBInfo{Engine: "mariadb", Name: "example_com", User: "example_com", Password: "secret", Host: "localhost", Port: 3306}
	}

	if _, err := fs.Stat(t.FS, VhostFile); err != nil {
		fatal(VhostFile, "Missing %s.", VhostFile)
	} else if out, err := s.RenderVhost(t, rc); err != nil {
		ae := apperr.From(err)
		msg := ae.Message
		if ae.Detail != "" {
			msg += " " + ae.Detail
		}
		fatal(VhostFile, "%s", msg)
	} else if f, err := parser.Parse(rc.Domain, out); err == nil && len(f.ServerBlocks()) == 0 {
		fatal(VhostFile, "The rendered vhost has no server block.")
	}

	for i, step := range m.Init {
		if _, err := renderText(rc, fmt.Sprintf("init step %d", i+1), step.Run); err != nil {
			fatal(ManifestFile, "%s", apperr.From(err).Message)
		}
		for k, v := range step.Env {
			if _, err := renderText(rc, fmt.Sprintf("init step %d env %s", i+1, k), v); err != nil {
				fatal(ManifestFile, "%s", apperr.From(err).Message)
			}
		}
	}
	if m.Database != nil {
		for k, v := range m.Database.Env {
			if _, err := renderText(rc, "database env "+k, v); err != nil {
				fatal(ManifestFile, "%s", apperr.From(err).Message)
			}
		}
	}
	if _, err := fs.Stat(t.FS, FilesDir); err == nil {
		_ = fs.WalkDir(t.FS, FilesDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tmpl") {
				return nil
			}
			data, err := fs.ReadFile(t.FS, p)
			if err != nil {
				return nil
			}
			if _, err := renderText(rc, p, string(data)); err != nil {
				fatal(p, "%s", apperr.From(err).Message)
			}
			return nil
		})
	}
	//#endregion
	return problems, nil
}

func hasFatal(problems []Problem) bool {
	for _, p := range problems {
		if p.Fatal {
			return true
		}
	}
	return false
}
