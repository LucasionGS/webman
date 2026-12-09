package cli

import (
	"fmt"
	"strings"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/nginx/analyze"
	"github.com/spf13/cobra"
)

// newInitCmd is `webman init [-y]`: analyze, show each detected value with
// evidence, ask to accept/edit (pre-filled), write config.yaml, offer suggestions.
// -y accepts every detected value and no suggestions that change the system
// unless --accept is given.
func newInitCmd(e *Env) *cobra.Command {
	var opts struct {
		Accept []string // suggestion IDs to apply
		Sudo   bool
	}
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Detect the nginx setup and write the webman config",
		Args:  Args(0, 0),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInit(e, cmd, opts.Accept, opts.Sudo)
		},
	}
	cmd.Flags().StringSliceVar(&opts.Accept, "accept", nil, "Apply these suggestion `IDS` (e.g. create-sites-layout)")
	cmd.Flags().BoolVar(&opts.Sudo, "sudo", true, "Use sudo to read the full config with nginx -T")
	return cmd
}

// newAnalyzeCmd is `webman analyze [-j]` (read-only).
func newAnalyzeCmd(e *Env) *cobra.Command {
	var opts struct{ Sudo bool }
	cmd := &cobra.Command{
		Use:   "analyze",
		Short: "Show the detected nginx setup with evidence (read-only)",
		Args:  Args(0, 0),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := e.App()
			if err != nil {
				return err
			}
			e.Print.Step("Analyzing the nginx setup...")
			res, err := a.Analyzer.Run(cmd.Context(), analyze.Options{UseSudo: opts.Sudo})
			if err != nil {
				return err
			}
			return e.Print.Result(res, func() { printAnalysis(e, res) })
		},
	}
	cmd.Flags().BoolVar(&opts.Sudo, "sudo", true, "Use sudo to read the full config with nginx -T")
	return cmd
}

// runInit analyzes the host, asks about each setting (unless -y) and writes the config.
func runInit(e *Env, cmd *cobra.Command, accept []string, sudo bool) error {
	if !e.Flags.Yes && !e.Interactive() {
		return apperr.BadArg("init asks questions and needs a terminal.").
			WithHint("Run `%s init -y` to accept the detected values without prompts.", e.Name)
	}
	a, err := e.App()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	if a.IsConfigured() && !e.Flags.Yes {
		ok, err := e.Prompt.Confirm(fmt.Sprintf("%s already exists. Run init again and overwrite it?", a.Paths.ConfigFile))
		if err != nil {
			return err
		}
		if !ok {
			e.Print.Line("Cancelled.")
			return nil
		}
	}

	e.Print.Step("Analyzing the nginx setup...")
	res, err := a.Analyzer.Run(ctx, analyze.Options{UseSudo: sudo})
	if err != nil {
		return err
	}
	req := app.InitRequest{Result: res, UseSudo: sudo, Accept: accept, Overrides: map[string]string{}}

	if !e.Flags.Yes {
		if err := askSettings(e, res, &req); err != nil {
			return err
		}
	} else {
		for _, w := range res.Warnings {
			e.Print.Warn("%s", w)
		}
	}

	e.Print.Step("Writing %s...", a.Paths.ConfigFile)
	out, err := a.Init(ctx, req)
	if err != nil {
		return err
	}
	for _, change := range out.Changes {
		printTxResult(e, change)
	}
	return e.Print.Result(out, func() {
		if len(out.Applied) > 0 {
			e.Print.Line("Applied: %s", strings.Join(out.Applied, ", "))
		}
		e.Print.Done("Wrote %s.", out.ConfigFile)
	})
}

// askSettings prompts for each detected setting with its evidence and the
// detected value as default, then offers the suggestions.
func askSettings(e *Env, res *analyze.Result, req *app.InitRequest) error {
	if !res.Nginx.Installed {
		fmt.Fprintf(e.Err, "nginx is not installed. Install it with: %s\n\n", res.Nginx.InstallHint)
	}
	for _, w := range res.Warnings {
		e.Print.Warn("%s", w)
	}
	ask := func(key, label string, def string, ev []analyze.Evidence, found bool) error {
		fmt.Fprintf(e.Err, "\n%s\n", label)
		fmt.Fprintf(e.Err, "  %s\n", evidenceText(ev, found))
		v, err := e.Prompt.Input("  "+key, def, "--yes")
		if err != nil {
			return err
		}
		if v != def {
			req.Overrides[key] = v
		}
		return nil
	}

	layout := res.Layout.Layout.Value
	if err := ask("nginx.layout", "Vhost layout (sites, confd or custom)", layout, res.Layout.Layout.Evidence, res.Layout.Layout.Found); err != nil {
		return err
	}
	if v, ok := req.Overrides["nginx.layout"]; ok {
		layout = v
	}
	if layout == config.LayoutSites {
		if err := ask("nginx.available_dir", "Directory holding vhost files", res.Layout.AvailableDir.Value, res.Layout.AvailableDir.Evidence, res.Layout.AvailableDir.Found); err != nil {
			return err
		}
		if err := ask("nginx.enabled_dir", "Directory holding the enable symlinks", res.Layout.EnabledDir.Value, res.Layout.EnabledDir.Evidence, res.Layout.EnabledDir.Found); err != nil {
			return err
		}
	} else if err := ask("nginx.sites_dir", "Directory holding vhost files", res.Layout.SitesDir.Value, res.Layout.SitesDir.Evidence, res.Layout.SitesDir.Found); err != nil {
		return err
	}
	steps := []struct {
		key, label string
		v          analyze.Value[string]
	}{
		{"nginx.naming", "Vhost file name pattern", res.Layout.Naming},
		{"web.root", "Web root for new sites", res.WebRoot},
		{"logs.access_pattern", "Access log path for new sites", res.AccessPattern},
		{"logs.error_pattern", "Error log path for new sites", res.ErrorPattern},
		{"web.user", "Web server user", res.User},
		{"web.group", "Web server group", res.Group},
		{"php.socket_pattern", "PHP-FPM socket path", res.PHP.SocketPattern},
	}
	for _, s := range steps {
		if err := ask(s.key, s.label, s.v.Value, s.v.Evidence, s.v.Found); err != nil {
			return err
		}
	}
	if res.Certbot.Email.Found {
		if err := ask("certbot.email", "Certbot account email", res.Certbot.Email.Value, res.Certbot.Email.Evidence, true); err != nil {
			return err
		}
	}

	fmt.Fprintln(e.Err)
	for _, s := range res.Suggestions {
		if s.ID == analyze.SuggestInstall {
			continue
		}
		ok, err := e.Prompt.Confirm(s.Message)
		if err != nil {
			return err
		}
		if ok {
			req.Accept = append(req.Accept, s.ID)
		}
	}
	return nil
}

// evidenceText renders the first evidence entry as a short "found in ..." sentence.
func evidenceText(ev []analyze.Evidence, found bool) string {
	if len(ev) == 0 {
		return "(no evidence)"
	}
	x := ev[0]
	loc := x.Source
	if x.Line > 0 {
		loc = fmt.Sprintf("%s:%d", x.Source, x.Line)
	}
	if !found {
		if x.Detail != "" {
			return "Not detected, using the default (" + x.Detail + ")"
		}
		return "Not detected, using the default"
	}
	if x.Detail != "" {
		return fmt.Sprintf("Detected from %s: %s", loc, x.Detail)
	}
	return "Detected from " + loc
}

// shortEvidence is the inline form used by the analyze table.
func shortEvidence(ev []analyze.Evidence, found bool) string {
	if len(ev) == 0 {
		return ""
	}
	if !found {
		return "(default)"
	}
	x := ev[0]
	if x.Line > 0 {
		return fmt.Sprintf("(%s:%d)", x.Source, x.Line)
	}
	return "(" + x.Source + ")"
}

// valueRow formats one detected value for the analyze table.
func valueRow[T any](label string, v analyze.Value[T]) [2]string {
	text := fmt.Sprint(v.Value)
	if text == "" {
		text = "-"
	}
	if ev := shortEvidence(v.Evidence, v.Found); ev != "" {
		text += "  " + ev
	}
	return [2]string{label, text}
}

// printAnalysis renders the human form of `webman analyze`.
func printAnalysis(e *Env, r *analyze.Result) {
	section := func(title string, pairs [][2]string) {
		fmt.Fprintf(e.Out, "\n%s\n", title)
		for i := range pairs {
			pairs[i][0] = "  " + pairs[i][0]
		}
		e.Print.KeyValues(pairs)
	}
	fmt.Fprintf(e.Out, "System: %s (%s)\n", r.OS.PrettyName, r.OS.Family)

	section("nginx", [][2]string{
		{"Installed", siteYesNo(r.Nginx.Installed)},
		valueRow("Binary", r.Nginx.Binary),
		valueRow("Version", r.Nginx.Version),
		valueRow("Config", r.Nginx.ConfPath),
		valueRow("Service", r.Nginx.Service),
		{"Source", map[bool]string{true: "nginx -T", false: "config files"}[r.Nginx.UsedDump]},
	})
	section("Layout", [][2]string{
		valueRow("Layout", r.Layout.Layout),
		valueRow("Available dir", r.Layout.AvailableDir),
		valueRow("Enabled dir", r.Layout.EnabledDir),
		valueRow("Sites dir", r.Layout.SitesDir),
		valueRow("Included", r.Layout.Included),
		valueRow("File naming", r.Layout.Naming),
	})
	section("New sites", [][2]string{
		valueRow("Web root", r.WebRoot),
		valueRow("Access log", r.AccessPattern),
		valueRow("Error log", r.ErrorPattern),
		valueRow("User", r.User),
		valueRow("Group", r.Group),
	})
	section("PHP-FPM", [][2]string{
		valueRow("Latest", r.PHP.Latest),
		valueRow("Socket pattern", r.PHP.SocketPattern),
	})
	section("Certbot", [][2]string{
		{"Installed", siteYesNo(r.Certbot.Installed)},
		valueRow("Binary", r.Certbot.Binary),
		{"Certificates", fmt.Sprint(r.Certbot.Certs)},
		valueRow("Renew timer", r.Certbot.RenewTimer),
		valueRow("Email", r.Certbot.Email),
	})
	section("MariaDB/MySQL", [][2]string{
		valueRow("Running", r.MySQL.Running),
		valueRow("Socket", r.MySQL.Socket),
		valueRow("Client", r.MySQL.Client),
		valueRow("Dump tool", r.MySQL.DumpTool),
	})

	if len(r.Servers) > 0 {
		fmt.Fprintf(e.Out, "\nServer blocks (%d)\n", len(r.Servers))
		rows := make([][]string, 0, len(r.Servers))
		for _, s := range r.Servers {
			names := strings.Join(s.ServerNames, " ")
			if names == "" {
				names = "-"
			}
			rows = append(rows, []string{fmt.Sprintf("%s:%d", s.File, s.Line), names, s.Root})
		}
		e.Print.Table([]string{"location", "server names", "root"}, rows)
	}
	if len(r.Suggestions) > 0 {
		fmt.Fprintln(e.Out, "\nSuggestions")
		for _, s := range r.Suggestions {
			fmt.Fprintf(e.Out, "  %s: %s\n", s.ID, s.Message)
		}
	}
	for _, w := range r.Warnings {
		e.Print.Warn("%s", w)
	}
}
