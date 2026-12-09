package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/certs"
	"github.com/LucasionGS/webman/internal/system"
	"github.com/spf13/cobra"
)

// warnDays is the number of days left at and below which `cert list` shows a certificate in yellow.
const warnDays = 14

// newCertCmd is `webman cert ...`.
func newCertCmd(e *Env) *cobra.Command {
	cmd := group("cert", "Manage Let's Encrypt certificates (certbot)")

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

	listCmd := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List certificates with expiry", Args: Args(0, 0), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		list, err := a.Certs.List(ctx)
		if err != nil {
			return err
		}
		return e.Print.Result(list, func() { printCertTable(e, list) })
	})}

	statusCmd := &cobra.Command{Use: "status [SITE]", Short: "Show the certificate state of sites", Args: Args(0, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		site := ""
		if len(args) == 1 {
			site = args[0]
		}
		st, err := a.Certs.Status(ctx, site)
		if err != nil {
			return err
		}
		return e.Print.Result(st, func() { printCertStatus(e, st, site != "") })
	})}

	var issue struct {
		Webroot     bool
		WebrootPath string
		Email       string
		Domains     []string
		Staging     bool
		DryRun      bool
		Server      string
		NoRedirect  bool
		NoInstall   bool
	}
	issueCmd := &cobra.Command{Use: "issue <SITE>", Short: "Issue a certificate for a site", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		if ok, _ := a.Certs.Installed(); !ok {
			return apperr.Missing("certbot", a.OS.InstallHint("certbot"))
		}
		req := certs.IssueRequest{
			Site:    args[0],
			Domains: issue.Domains,
			Method:  certs.MethodNginx,
			Webroot: issue.WebrootPath,
			Email:   issue.Email,
			Staging: issue.Staging,
			DryRun:  issue.DryRun,
			Server:  issue.Server,

			NoRedirect: issue.NoRedirect,
			NoInstall:  issue.NoInstall,
		}
		if issue.Webroot || issue.WebrootPath != "" {
			req.Method = certs.MethodWebroot
		}
		if req.Email == "" && a.Config.Certbot.Email == "" {
			email, err := e.Prompt.Input("Email address for the Let's Encrypt account", "", "--email")
			if err != nil {
				return err
			}
			req.Email = email
		}
		cert, err := a.Certs.Issue(ctx, req, e.Print.Sink())
		if err != nil {
			return err
		}
		return e.Print.Result(cert, func() {
			if cert == nil {
				e.Print.Done("The dry run for %s succeeded; no certificate was saved.", args[0])
				return
			}
			e.Print.Done("Issued certificate %s for %s, valid until %s (%d days).", cert.Name, strings.Join(cert.Domains, ", "), cert.NotAfter.Format("2006-01-02"), cert.DaysLeft)
		})
	})}
	f := issueCmd.Flags()
	f.BoolVarP(&issue.Webroot, "webroot", "w", false, "Use the webroot method instead of the nginx plugin")
	f.StringVar(&issue.WebrootPath, "webroot-path", "", "Webroot `DIR` (default: the site's root; implies --webroot)")
	f.StringVarP(&issue.Email, "email", "m", "", "Account `EMAIL` (default from config)")
	f.StringSliceVarP(&issue.Domains, "domain", "d", nil, "`DOMAIN` to include (default: the site's server names)")
	f.BoolVar(&issue.Staging, "staging", false, "Use the staging CA")
	f.BoolVar(&issue.DryRun, "dry-run", false, "Test without saving a certificate")
	f.StringVar(&issue.Server, "server", "", "ACME directory `URL`")
	_ = f.MarkHidden("server")
	f.BoolVar(&issue.NoRedirect, "no-redirect", false, "Don't add an http to https redirect")
	f.BoolVar(&issue.NoInstall, "no-install", false, "Only obtain the certificate; leave the vhost alone")

	var install struct {
		CertName   string
		NoRedirect bool
	}
	installCmd := &cobra.Command{Use: "install <SITE>", Short: "Install a certificate into a site's vhost", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		res, err := a.Certs.Install(ctx, certs.InstallRequest{Site: args[0], CertName: install.CertName, NoRedirect: install.NoRedirect}, e.Print.Sink())
		if err != nil {
			return err
		}
		return e.Print.Result(res, func() {
			if !res.Changed {
				e.Print.Done("Site %s already uses certificate %s.", res.Site, res.Cert)
				return
			}
			e.Print.Done("Installed certificate %s into site %s.", res.Cert, res.Site)
		})
	})}
	installCmd.Flags().StringVar(&install.CertName, "cert-name", "", "Certificate `NAME` (default: the one covering the site's domains)")
	installCmd.Flags().BoolVar(&install.NoRedirect, "no-redirect", false, "Don't add an http to https redirect")

	var renew struct {
		DryRun bool
		Server string
	}
	renewCmd := &cobra.Command{Use: "renew [SITE]", Short: "Renew one or all certificates", Args: Args(0, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		name := ""
		if len(args) == 1 {
			cert, err := siteCert(ctx, e, a, args[0])
			if err != nil {
				return err
			}
			name = cert.Name
		}
		if err := a.Certs.RenewWith(ctx, certs.RenewRequest{Name: name, DryRun: renew.DryRun, Server: renew.Server}, e.Print.Sink()); err != nil {
			return err
		}
		return e.Print.Result(certAction{Name: name, Action: "renewed", DryRun: renew.DryRun}, func() {
			if renew.DryRun {
				e.Print.Done("The renewal dry run succeeded.")
				return
			}
			e.Print.Done("Renewal finished.")
		})
	})}
	renewCmd.Flags().BoolVar(&renew.DryRun, "dry-run", false, "Test renewal without saving")
	renewCmd.Flags().StringVar(&renew.Server, "server", "", "ACME directory `URL`")
	_ = renewCmd.Flags().MarkHidden("server")

	deleteCmd := &cobra.Command{Use: "delete <SITE>", Aliases: []string{"rm"}, Short: "Delete a certificate", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		cert, err := siteCert(ctx, e, a, args[0])
		if err != nil {
			return err
		}
		question := fmt.Sprintf("Delete certificate %s?", cert.Name)
		if len(cert.Sites) > 0 {
			question = fmt.Sprintf("Delete certificate %s (used by %s)?", cert.Name, strings.Join(cert.Sites, ", "))
		}
		ok, err := e.Prompt.Confirm(question)
		if err != nil {
			return err
		}
		if !ok {
			e.Print.Line("Cancelled.")
			return nil
		}
		if err := a.Certs.Delete(ctx, cert.Name, e.Print.Sink()); err != nil {
			return err
		}
		return e.Print.Result(certAction{Name: cert.Name, Action: "deleted"}, func() { e.Print.Done("Deleted certificate %s.", cert.Name) })
	})}

	cmd.AddCommand(listCmd, statusCmd, issueCmd, installCmd, renewCmd, deleteCmd)
	return cmd
}

// certAction is the --json result of renew and delete.
type certAction struct {
	Name   string `json:"name"` // "" when every certificate was renewed
	Action string `json:"action"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// siteCert resolves a site name, or else a certbot lineage name, to its certificate.
func siteCert(ctx context.Context, e *Env, a *app.App, name string) (*certs.Cert, error) {
	if sc, err := a.Certs.Sites(ctx, name); err == nil && len(sc) == 1 {
		if sc[0].Cert != nil {
			return sc[0].Cert, nil
		}
		if sc[0].External {
			return nil, apperr.BadArg("Site %s uses a certificate that certbot doesn't manage.", name)
		}
	}
	list, err := a.Certs.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Name == name && !list[i].External {
			return &list[i], nil
		}
	}
	return nil, apperr.BadArg("No certbot certificate belongs to %s.", name).
		WithHint("List them with `%s cert list`.", e.Name)
}

// colorize wraps s in an ANSI color when stdout is a terminal that wants color.
func colorize(e *Env, code, s string) string {
	f, ok := e.Out.(*os.File)
	if !ok || !system.IsTerminal(f) || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// expiryCell is "2026-12-01 (12d)" colored yellow near expiry and red when expired. Keep it the last column
// of a table, since escape codes would throw off the width of a column that is followed by others.
func expiryCell(e *Env, c *certs.Cert) string {
	if c.NotAfter.IsZero() {
		return "-"
	}
	text := fmt.Sprintf("%s (%dd)", c.NotAfter.Format("2006-01-02"), c.DaysLeft)
	switch {
	case c.Status == certs.StatusExpired || c.DaysLeft < 0:
		return colorize(e, "31", strings.Replace(text, "(", "(expired ", 1))
	case c.DaysLeft <= warnDays:
		return colorize(e, "33", text)
	}
	return text
}

// printCertTable prints `cert list`.
func printCertTable(e *Env, list []certs.Cert) {
	if len(list) == 0 {
		e.Print.Line("No certificates found.")
		return
	}
	rows := make([][]string, 0, len(list))
	for i := range list {
		c := &list[i]
		name := c.Name
		if c.External {
			name += " (external)"
		}
		if c.Staging {
			name += " (test CA)"
		}
		expires := expiryCell(e, c)
		if c.Status == certs.StatusInvalid {
			expires = "unreadable: " + c.Error
		}
		rows = append(rows, []string{name, joinOr(c.Domains, "-"), joinOr(c.Sites, "-"), orDash(c.Issuer), c.Status, expires})
	}
	e.Print.Table([]string{"name", "domains", "sites", "issuer", "status", "expires"}, rows)
}

// printCertStatus prints `cert status [SITE]`.
func printCertStatus(e *Env, st *certs.Status, single bool) {
	if !st.Installed {
		e.Print.Line("certbot is not installed. Install it with: %s", st.InstallHint)
	}
	if single && len(st.Sites) == 1 {
		sc := st.Sites[0]
		pairs := [][2]string{{"Site", sc.Site}, {"SSL", yesNo(sc.SSL)}}
		switch {
		case sc.Cert != nil:
			c := sc.Cert
			pairs = append(pairs,
				[2]string{"Certificate", c.Name},
				[2]string{"Domains", strings.Join(c.Domains, ", ")},
				[2]string{"Issuer", orDash(c.Issuer)},
				[2]string{"Key", orDash(c.KeyType)},
				[2]string{"Valid from", c.NotBefore.Format("2006-01-02")},
				[2]string{"Expires", expiryCell(e, c)},
				[2]string{"Status", c.Status},
			)
		case sc.External:
			pairs = append(pairs, [2]string{"Certificate", "not managed by certbot"})
		default:
			pairs = append(pairs, [2]string{"Certificate", "none"})
		}
		pairs = append(pairs, [2]string{"Renewal", timerText(st.Timer)})
		e.Print.KeyValues(pairs)
		return
	}
	if len(st.Sites) == 0 {
		e.Print.Line("No sites found.")
	} else {
		rows := make([][]string, 0, len(st.Sites))
		for _, sc := range st.Sites {
			cert, expires := "-", "-"
			switch {
			case sc.Cert != nil:
				cert, expires = sc.Cert.Name, expiryCell(e, sc.Cert)
			case sc.External:
				cert = "external"
			}
			rows = append(rows, []string{sc.Site, yesNo(sc.SSL), cert, expires})
		}
		e.Print.Table([]string{"site", "ssl", "certificate", "expires"}, rows)
	}
	e.Print.Line("")
	e.Print.Line("Renewal: %s", timerText(st.Timer))
}

// timerText describes the renewal timer in one phrase.
func timerText(t *certs.RenewTimer) string {
	switch {
	case t == nil || !t.Found:
		return "no automatic renewal found (add a certbot.timer or a cron job)"
	case t.Active:
		return fmt.Sprintf("automatic (%s %s, active)", t.Kind, t.Unit)
	}
	return fmt.Sprintf("%s %s is installed but not active", t.Kind, t.Unit)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func joinOr(items []string, empty string) string {
	if len(items) == 0 {
		return empty
	}
	return strings.Join(items, ",")
}
