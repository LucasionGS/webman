package cli

import (
	"github.com/spf13/cobra"
)

// newSiteCreateCmd is `webman site create <DOMAIN>`.
func newSiteCreateCmd(e *Env) *cobra.Command {
	var create struct {
		Template string
		Init     bool
		Aliases  []string
		Vars     []string // k=v
		Cert     bool
		DNS      bool
		Enable   bool
		Proxied  bool // only used when --proxied was passed (boolFlagChanged)
	}
	createCmd := &cobra.Command{
		Use:   "create <DOMAIN>",
		Short: "Create a site from a template",
		Args:  Args(1, 1),
		RunE:  todo, // TODO(builder): app.CreateSite with a PromptFunc when interactive.
	}
	cf := createCmd.Flags()
	cf.StringVarP(&create.Template, "template", "t", "", "Template to use (`NAME` or source/name)")
	cf.BoolVarP(&create.Init, "init", "i", false, "Also create the web root, run init steps and provision the database")
	cf.StringSliceVarP(&create.Aliases, "alias", "a", nil, "Extra server `NAME` (repeatable)")
	cf.StringArrayVar(&create.Vars, "var", nil, "Template variable `K=V` (repeatable)")
	cf.BoolVar(&create.Cert, "cert", false, "Issue a certificate after creating")
	cf.BoolVar(&create.DNS, "dns", false, "Create the DNS record first")
	cf.BoolVarP(&create.Enable, "enable", "e", false, "Enable the site")
	cf.BoolVar(&create.Proxied, "proxied", false, "Proxy the DNS record (when the provider supports it)")
	return createCmd
}
