package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/webserver"
	"github.com/spf13/cobra"
)

// newSiteCmd is `webman site ...`.
func newSiteCmd(e *Env) *cobra.Command {
	cmd := group("site", "Manage nginx sites")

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

	var list struct{ Certs bool }
	listCmd := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List sites", Args: Args(0, 0), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		sites, err := a.ListSites(ctx, list.Certs)
		if err != nil {
			return err
		}
		return e.Print.Result(sites, func() { printSiteTable(e, sites, list.Certs) })
	})}
	listCmd.Flags().BoolVarP(&list.Certs, "certs", "c", false, "Include certificate expiry")

	createCmd := newSiteCreateCmd(e)

	var remove struct {
		KeepLogs   bool
		RemoveRoot bool
		RemoveCert bool
		NoSnapshot bool
	}
	removeCmd := &cobra.Command{Use: "remove <SITE>", Aliases: []string{"rm"}, Short: "Delete a site", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		return runSiteRemove(e, ctx, a, args[0], remove.KeepLogs, remove.RemoveRoot, remove.RemoveCert, remove.NoSnapshot)
	})}
	removeCmd.Flags().BoolVar(&remove.KeepLogs, "keep-logs", false, "Keep the site's log files")
	removeCmd.Flags().BoolVar(&remove.RemoveRoot, "remove-root", false, "Also delete the site's web root")
	removeCmd.Flags().BoolVar(&remove.NoSnapshot, "no-snapshot", false, "With --remove-root: don't save the web root to history first (the removal can't be rolled back)")
	removeCmd.Flags().BoolVar(&remove.RemoveCert, "remove-cert", false, "Also delete the site's certbot certificate")

	showCmd := &cobra.Command{Use: "show <SITE>", Short: "Show a site's details", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		site, err := a.Web.Site(ctx, args[0])
		if err != nil {
			return err
		}
		return e.Print.Result(site, func() { printSite(e, site) })
	})}

	whereCmd := &cobra.Command{Use: "where <SITE>", Short: "Print the path of a site's config file", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		site, err := a.Web.Site(ctx, args[0])
		if err != nil {
			return err
		}
		return e.Print.Result(site.File, func() { fmt.Fprintln(e.Out, site.File) })
	})}

	rootCmd := &cobra.Command{Use: "root <SITE>", Short: "Print a site's web root", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		site, err := a.Web.Site(ctx, args[0])
		if err != nil {
			return err
		}
		if site.Root == "" {
			return apperr.Failed("Site %s has no root directive.", site.Name).WithHint("It may be a pure proxy. Show its details with `%s site show %s`.", e.Name, site.Name)
		}
		return e.Print.Result(site.Root, func() { fmt.Fprintln(e.Out, site.Root) })
	})}

	logpathCmd := &cobra.Command{Use: "logpath <SITE>", Short: "Print a site's log file paths", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		logs, err := a.SiteLogPaths(ctx, args[0])
		if err != nil {
			return err
		}
		return e.Print.Result(logs, func() {
			for _, p := range logs.Access {
				fmt.Fprintf(e.Out, "access\t%s\n", p)
			}
			for _, p := range logs.Error {
				fmt.Fprintf(e.Out, "error\t%s\n", p)
			}
		})
	})}

	editCmd := &cobra.Command{Use: "edit <SITE>", Short: "Edit a site's config (validated, rolled back on error)", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		return runSiteEdit(e, ctx, a, args[0])
	})}

	toggle := func(use, short string, enable bool) *cobra.Command {
		return &cobra.Command{Use: use + " <SITE>", Short: short, Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
			site, err := a.Web.Site(ctx, args[0])
			if err != nil {
				return err
			}
			word, past := "Disabling", "Disabled"
			if enable {
				word, past = "Enabling", "Enabled"
			}
			if site.Enabled == enable && site.Warning == "" {
				return e.Print.Result(nil, func() { e.Print.Line("Site %s is already %s.", site.Name, strings.ToLower(past)) })
			}
			e.Print.Step("%s site %s...", word, site.Name)
			apply := a.Web.DisableSite
			if enable {
				apply = a.Web.EnableSite
			}
			change, err := apply(ctx, site.Name)
			if err != nil {
				return err
			}
			printTxResult(e, change)
			return e.Print.Result(change, func() { e.Print.Done("%s site %s.", past, site.Name) })
		})}
	}

	cmd.AddCommand(
		listCmd,
		showCmd,
		whereCmd,
		rootCmd,
		logpathCmd,
		createCmd,
		editCmd,
		toggle("enable", "Enable a site", true),
		toggle("disable", "Disable a site", false),
		removeCmd,
	)
	return cmd
}

// printSiteTable renders `site list`.
func printSiteTable(e *Env, sites []app.SiteSummary, withCerts bool) {
	if len(sites) == 0 {
		e.Print.Line("No sites found. Create one with `%s site create <DOMAIN>`.", e.Name)
		return
	}
	for _, s := range sites {
		if s.Warning != "" {
			e.Print.Warn("%s", s.Warning)
		}
	}
	headers := []string{"name", "enabled", "domains", "target", "ssl"}
	if withCerts {
		headers = append(headers, "cert")
	}
	rows := make([][]string, 0, len(sites))
	for _, s := range sites {
		domains := strings.Join(s.Domains(), ",")
		if domains == "" {
			domains = "-"
		}
		row := []string{s.Name, siteYesNo(s.Enabled), domains, siteTarget(&s.Site), siteYesNo(s.SSL)}
		if withCerts {
			cert := "-"
			if s.Cert != nil && s.Cert.Cert != nil {
				cert = siteCertDays(s.Cert.Cert.DaysLeft)
			} else if s.Cert != nil && s.Cert.External {
				cert = "external"
			}
			row = append(row, cert)
		}
		rows = append(rows, row)
	}
	e.Print.Table(headers, rows)
}

// siteTarget summarises what a site serves: its root, proxy upstream or "php".
func siteTarget(s *webserver.Site) string {
	switch {
	case len(s.ProxyPass) > 0:
		return "proxy " + strings.Join(s.ProxyPass, ",")
	case s.Root != "":
		return s.Root
	}
	return "-"
}

// printSite renders `site show`.
func printSite(e *Env, s *webserver.Site) {
	logs := func(refs []webserver.LogRef) string {
		if len(refs) == 0 {
			return "(server default)"
		}
		paths := make([]string, len(refs))
		for i, r := range refs {
			paths[i] = r.Path
		}
		return strings.Join(paths, ", ")
	}
	orDash := func(v string) string {
		if v == "" {
			return "-"
		}
		return v
	}
	pairs := [][2]string{
		{"Name", s.Name},
		{"File", s.File},
		{"Enabled", siteYesNo(s.Enabled)},
		{"Server names", orDash(strings.Join(s.ServerNames, " "))},
		{"Listen", orDash(strings.Join(s.Listen, ", "))},
		{"Root", orDash(s.Root)},
		{"SSL", siteYesNo(s.SSL)},
	}
	if s.SSLCertificate != "" {
		pairs = append(pairs, [2]string{"Certificate", s.SSLCertificate})
	}
	pairs = append(pairs, [2]string{"Access log", logs(s.AccessLogs)}, [2]string{"Error log", logs(s.ErrorLogs)})
	if len(s.ProxyPass) > 0 {
		pairs = append(pairs, [2]string{"Proxy", strings.Join(s.ProxyPass, ", ")})
	}
	if s.PHP {
		pairs = append(pairs, [2]string{"PHP", "yes"})
	}
	if s.Template != "" {
		pairs = append(pairs, [2]string{"Template", s.Template})
	}
	if s.Warning != "" {
		pairs = append(pairs, [2]string{"Warning", s.Warning})
	}
	e.Print.KeyValues(pairs)
}

// runSiteEdit edits a site in $EDITOR. When validation fails it shows the
// error and offers to edit again (visudo-style); the failed edit is kept as the new starting point.
func runSiteEdit(e *Env, ctx context.Context, a *app.App, name string) error {
	site, err := a.Web.Site(ctx, name)
	if err != nil {
		return err
	}
	content, err := a.Web.ReadSite(ctx, site.Name)
	if err != nil {
		return err
	}
	for {
		edited, changed, err := e.EditBytes(site.Name+".conf", content)
		if err != nil {
			return err
		}
		if !changed {
			e.Print.Line("No changes made to %s.", site.Name)
			return nil
		}
		e.Print.Step("Saving site %s...", site.Name)
		change, err := a.Web.WriteSite(ctx, site.Name, edited)
		if err == nil {
			printTxResult(e, change)
			e.Print.Done("Saved site %s.", site.Name)
			return nil
		}
		ae := apperr.As(err)
		if ae == nil || ae.Code != apperr.Validation || e.Flags.Yes {
			return err
		}
		fmt.Fprintln(e.Err, ae.Message)
		for _, line := range strings.Split(strings.TrimRight(ae.Detail, "\n"), "\n") {
			fmt.Fprintf(e.Err, "  %s\n", line)
		}
		again, cerr := e.Prompt.Confirm("Edit again?")
		if cerr != nil {
			return cerr
		}
		if !again {
			return err
		}
		content = edited
	}
}

// runSiteRemove confirms and removes a site. The web root and the certificate
// are only deleted when asked for with a flag or answered "y" interactively.
func runSiteRemove(e *Env, ctx context.Context, a *app.App, name string, keepLogs, removeRoot, removeCert, noSnapshot bool) error {
	site, err := a.Web.Site(ctx, name)
	if err != nil {
		return err
	}
	ok, err := e.Prompt.Confirm(fmt.Sprintf("Delete site %s (%s)?", site.Name, site.File))
	if err != nil {
		return err
	}
	if !ok {
		e.Print.Line("Cancelled.")
		return nil
	}
	if e.Interactive() && !e.Flags.Yes {
		if !removeRoot && site.Root != "" {
			if removeRoot, err = e.Prompt.Confirm(fmt.Sprintf("Also delete the web root of %s?", site.Name)); err != nil {
				return err
			}
		}
		if !removeCert && site.SSLCertificate != "" {
			if removeCert, err = e.Prompt.Confirm(fmt.Sprintf("Also delete the certificate of %s?", site.Name)); err != nil {
				return err
			}
		}
	}
	if noSnapshot && !removeRoot {
		return apperr.BadArg("--no-snapshot only applies together with --remove-root.").WithUsage()
	}
	if noSnapshot {
		e.Print.Warn("The web root is deleted without a history snapshot, so this removal can't be rolled back.")
	}
	if !keepLogs && a.Nginx != nil {
		if logs, err := a.Nginx.LogRemovals(ctx, site.Name); err == nil && len(logs) > 0 {
			e.Print.Step("Logs are removed without a snapshot.")
		}
	}
	res, err := a.RemoveSite(ctx, app.RemoveSiteRequest{Site: site.Name, KeepLogs: keepLogs, RemoveRoot: removeRoot, RemoveCert: removeCert, NoSnapshot: noSnapshot}, e.Print.Sink())
	if err != nil {
		return err
	}
	for _, w := range res.Warnings {
		e.Print.Warn("%s", w)
	}
	printTxResult(e, res.Change)
	return e.Print.Result(res, func() { e.Print.Done("Removed site %s.", site.Name) })
}
