package cli

import (
	"github.com/spf13/cobra"
)

// newCertCmd is `webman cert ...`.
func newCertCmd(e *Env) *cobra.Command {
	cmd := group("cert", "Manage Let's Encrypt certificates (certbot)")

	var issue struct {
		Webroot bool
		Email   string
		Domains []string
		Staging bool
		DryRun  bool
		Server  string
	}
	issueCmd := &cobra.Command{Use: "issue <SITE>", Short: "Issue a certificate for a site", Args: Args(1, 1), RunE: todo}
	f := issueCmd.Flags()
	f.BoolVarP(&issue.Webroot, "webroot", "w", false, "Use the webroot method instead of the nginx plugin")
	f.StringVarP(&issue.Email, "email", "m", "", "Account `EMAIL` (default from config)")
	f.StringSliceVarP(&issue.Domains, "domain", "d", nil, "`DOMAIN` to include (default: the site's server names)")
	f.BoolVar(&issue.Staging, "staging", false, "Use the staging CA")
	f.BoolVar(&issue.DryRun, "dry-run", false, "Test without saving a certificate")
	f.StringVar(&issue.Server, "server", "", "ACME directory `URL`")

	var renew struct{ DryRun bool }
	renewCmd := &cobra.Command{Use: "renew [SITE]", Short: "Renew one or all certificates", Args: Args(0, 1), RunE: todo}
	renewCmd.Flags().BoolVar(&renew.DryRun, "dry-run", false, "Test renewal without saving")

	cmd.AddCommand(
		&cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List certificates with expiry", Args: Args(0, 0), RunE: todo},
		&cobra.Command{Use: "status [SITE]", Short: "Show the certificate state of sites", Args: Args(0, 1), RunE: todo},
		issueCmd,
		renewCmd,
		&cobra.Command{Use: "delete <SITE>", Short: "Delete a certificate", Args: Args(1, 1), RunE: todo},
	)
	return cmd
}
