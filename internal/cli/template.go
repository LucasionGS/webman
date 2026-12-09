package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/templates"
	"github.com/spf13/cobra"
)

// newTemplateCmd is `webman template ...`.
func newTemplateCmd(e *Env) *cobra.Command {
	cmd := group("template", "Manage project templates")

	// run adapts a handler that needs the App and the command context.
	run := func(fn func(ctx context.Context, a *app.App, args []string) error) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) error {
			a, err := e.App()
			if err != nil {
				return err
			}
			return fn(cmd.Context(), a, args)
		}
	}

	listCmd := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List templates and whether they can be used here", Args: Args(0, 0), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		return runTemplateList(e, ctx, a)
	})}

	showCmd := &cobra.Command{Use: "show <TEMPLATE>", Short: "Show a template's manifest and availability", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		t, err := a.Templates.Get(ctx, args[0])
		if err != nil {
			return err
		}
		l := templates.Listing{Template: t, Availability: a.Templates.Availability(t)}
		return e.Print.Result(l, func() { printTemplate(e, &l) })
	})}

	var newOpts struct{ From string }
	newCmd := &cobra.Command{Use: "new <NAME>", Short: "Create a local template", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		dir, err := a.Templates.New(ctx, args[0], newOpts.From)
		if err != nil {
			return err
		}
		res := templateNewResult{Name: args[0], Path: dir}
		return e.Print.Result(res, func() {
			e.Print.Done("Created the template %s in %s.", args[0], dir)
			e.Print.Line("Edit %s and %s, then check it with `%s template validate %s`.", templates.ManifestFile, templates.VhostFile, e.Name, dir)
		})
	})}
	newCmd.Flags().StringVar(&newOpts.From, "from", "", "Copy an existing `TEMPLATE`")

	validateCmd := &cobra.Command{Use: "validate [DIR]", Short: "Check a template directory", Args: Args(0, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		dir := "."
		if len(args) > 0 {
			dir = args[0]
		}
		problems, err := a.Templates.Validate(ctx, dir)
		if err != nil {
			return err
		}
		fatal := 0
		for _, p := range problems {
			if p.Fatal {
				fatal++
			}
		}
		if perr := e.Print.Result(problems, func() {
			for _, p := range problems {
				kind := "warning"
				if p.Fatal {
					kind = "error"
				}
				e.Print.Line("%s: %s: %s", p.File, kind, p.Message)
			}
		}); perr != nil {
			return perr
		}
		if fatal > 0 {
			return apperr.Failed("The template in %s has %d error(s).", dir, fatal)
		}
		if !e.Flags.JSON {
			e.Print.Done("The template in %s is valid.", dir)
		}
		return nil
	})}

	cmd.AddCommand(listCmd, showCmd, newCmd, validateCmd, newTemplateSourceCmd(e, run))
	return cmd
}

// templateNewResult is the --json result of `template new`.
type templateNewResult struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// newTemplateSourceCmd is `webman template source ...`.
func newTemplateSourceCmd(e *Env, run func(func(context.Context, *app.App, []string) error) func(*cobra.Command, []string) error) *cobra.Command {
	sourceCmd := group("source", "Manage template sources")

	listCmd := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List template sources", Args: Args(0, 0), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		infos, err := a.Templates.Sources(ctx)
		if err != nil {
			return err
		}
		return e.Print.Result(infos, func() { printSources(e, infos) })
	})}

	var add struct {
		Ref  string
		Path string
	}
	addCmd := &cobra.Command{Use: "add <NAME> [URL]", Short: "Add a git source (or a directory with --path)", Args: Args(1, 2), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		src := config.TemplateSource{Name: args[0], Type: templates.KindGit, Ref: add.Ref}
		switch {
		case add.Path != "" && len(args) > 1:
			return apperr.BadArg("Pass either a URL or --path, not both.").WithUsage()
		case add.Path != "":
			src.Type, src.Path, src.Ref = templates.KindDir, add.Path, ""
		case len(args) < 2:
			return apperr.BadArg("Missing argument: URL.").WithHint("Pass a git URL, or use --path DIR for a directory.").WithUsage()
		default:
			src.URL = args[1]
		}
		if err := a.Templates.AddSource(ctx, src, e.Print.Sink()); err != nil {
			return err
		}
		return e.Print.Result(src, func() { e.Print.Done("Added the template source %s.", src.Name) })
	})}
	addCmd.Flags().StringVar(&add.Ref, "ref", "", "Git branch or tag `REF`")
	addCmd.Flags().StringVar(&add.Path, "path", "", "Use a local `DIR` instead of git")

	removeCmd := &cobra.Command{Use: "remove <NAME>", Aliases: []string{"rm"}, Short: "Remove a source", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		ok, err := e.Prompt.Confirm(fmt.Sprintf("Remove the template source %s and its clone?", args[0]))
		if err != nil {
			return err
		}
		if !ok {
			e.Print.Line("Cancelled.")
			return nil
		}
		if err := a.Templates.RemoveSource(ctx, args[0]); err != nil {
			return err
		}
		return e.Print.Result(nil, func() { e.Print.Done("Removed the template source %s.", args[0]) })
	})}

	updateCmd := &cobra.Command{Use: "update [NAME]", Short: "Pull git sources", Args: Args(0, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		if err := a.Templates.UpdateSources(ctx, args, e.Print.Sink()); err != nil {
			return err
		}
		return e.Print.Result(nil, func() { e.Print.Done("Template sources are up to date.") })
	})}

	sourceCmd.AddCommand(listCmd, addCmd, removeCmd, updateCmd)
	return sourceCmd
}

// runTemplateList lists templates. Unreachable or empty sources only warn.
func runTemplateList(e *Env, ctx context.Context, a *app.App) error {
	warned := a.Templates.EnsureSources(ctx, e.Print.Sink())
	for _, w := range warned {
		e.Print.Warn("%s", w)
	}
	infos, err := a.Templates.Sources(ctx)
	if err != nil {
		return err
	}
	for _, info := range infos {
		if info.Error == "" || alreadyWarned(warned, info.Name) {
			continue
		}
		e.Print.Warn("Template source %s: %s.", info.Name, info.Error)
	}
	list, err := a.Templates.List(ctx)
	if err != nil {
		return err
	}
	return e.Print.Result(list, func() {
		if len(list) == 0 {
			e.Print.Line("No templates found.")
			return
		}
		rows := make([][]string, 0, len(list))
		needHints := false
		for _, l := range list {
			source := l.Template.Source
			if l.Shadowed {
				source += " (shadowed)"
			}
			if l.Availability.Status != templates.Available {
				needHints = true
			}
			rows = append(rows, []string{l.Template.Name, source, availabilityText(l.Availability), l.Template.Description})
		}
		e.Print.Table([]string{"template", "source", "status", "description"}, rows)
		if needHints {
			e.Print.Line("Run `%s template show <TEMPLATE>` for install hints.", e.Name)
		}
	})
}

func alreadyWarned(warnings []string, name string) bool {
	for _, w := range warnings {
		if strings.Contains(w, "source "+name+" ") {
			return true
		}
	}
	return false
}

// availabilityText is the status column: "available", "vhost-only (needs composer)", "unavailable (needs php-fpm)".
func availabilityText(av templates.Availability) string {
	switch av.Status {
	case templates.VhostOnly:
		return fmt.Sprintf("%s (--init needs %s)", av.Status, strings.Join(av.MissingInit, ", "))
	case templates.Unavailable:
		return fmt.Sprintf("%s (needs %s)", av.Status, strings.Join(av.MissingVhost, ", "))
	}
	return av.Status
}

// printSources renders `template source list`.
func printSources(e *Env, infos []templates.SourceInfo) {
	rows := make([][]string, 0, len(infos))
	for _, s := range infos {
		where := s.Path
		switch s.Kind {
		case templates.KindGit:
			where = s.URL
			if s.Ref != "" {
				where += "@" + s.Ref
			}
		case templates.KindBuiltin:
			where = "(embedded)"
		}
		status := "ok"
		if s.Error != "" {
			status = s.Error
		}
		rows = append(rows, []string{s.Name, s.Kind, where, fmt.Sprint(s.Templates), status})
	}
	e.Print.Table([]string{"name", "kind", "location", "templates", "status"}, rows)
}

// printTemplate renders `template show`.
func printTemplate(e *Env, l *templates.Listing) {
	t := l.Template
	orDash := func(v string) string {
		if v == "" {
			return "-"
		}
		return v
	}
	pairs := [][2]string{
		{"Name", t.Name},
		{"Ref", t.Ref},
		{"Description", orDash(t.Description)},
	}
	if t.Path != "" {
		pairs = append(pairs, [2]string{"Path", t.Path})
	}
	pairs = append(pairs,
		[2]string{"Status", availabilityText(l.Availability)},
		[2]string{"Requires (vhost)", orDash(strings.Join(t.Requires.Vhost, ", "))},
		[2]string{"Requires (--init)", orDash(strings.Join(t.Requires.Init, ", "))},
	)
	if t.Database != nil && t.Database.Create {
		pairs = append(pairs, [2]string{"Database", "created on --init"})
	}
	e.Print.KeyValues(pairs)
	if len(t.Variables) > 0 {
		e.Print.Line("\nVariables (set with --var NAME=VALUE):")
		for _, v := range t.Variables {
			line := "  " + v.Name
			if v.Default != "" {
				line += " (default: " + v.Default + ")"
			}
			if v.Required {
				line += " (required)"
			}
			if len(v.Choices) > 0 {
				line += " [" + strings.Join(v.Choices, "|") + "]"
			}
			if v.Prompt != "" {
				line += " - " + v.Prompt
			}
			e.Print.Line("%s", line)
		}
	}
	if len(t.Init) > 0 {
		e.Print.Line("\nInit steps (run with --init):")
		for i, s := range t.Init {
			label := s.Name
			if label == "" {
				label = s.Run
			}
			e.Print.Line("  %d. %s", i+1, strings.SplitN(label, "\n", 2)[0])
		}
	}
	if len(l.Availability.Hints) > 0 {
		e.Print.Line("\nInstall the missing dependencies:")
		for _, h := range l.Availability.Hints {
			e.Print.Line("  %s", h)
		}
	}
}
