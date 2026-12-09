package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/templates"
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
		DNSOver  bool
		Enable   bool
		Proxied  bool // only used when --proxied was passed (boolFlagChanged)
	}
	createCmd := &cobra.Command{
		Use:   "create <DOMAIN>",
		Short: "Create a site from a template",
		Args:  Args(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			vars, err := parseVars(create.Vars)
			if err != nil {
				return err
			}
			a, err := e.App()
			if err != nil {
				return err
			}
			req := app.CreateSiteRequest{
				Domain:   args[0],
				Aliases:  create.Aliases,
				Template: create.Template,
				Vars:     vars,
				Init:     create.Init,
				Cert:     create.Cert,
				DNS:      create.DNS,

				DNSOverwrite: create.DNSOver,
				Enable:       create.Enable,
			}
			if boolFlagChanged(cmd.Flags(), "proxied") {
				req.Proxied = &create.Proxied
			}
			return runSiteCreate(e, cmd.Context(), a, req)
		},
	}
	cf := createCmd.Flags()
	cf.StringVarP(&create.Template, "template", "t", "", "Template to use (`NAME` or source/name)")
	cf.BoolVarP(&create.Init, "init", "i", false, "Also create the web root, run init steps and provision the database")
	cf.StringSliceVarP(&create.Aliases, "alias", "a", nil, "Extra server `NAME` (repeatable)")
	cf.StringArrayVar(&create.Vars, "var", nil, "Template variable `K=V` (repeatable)")
	cf.BoolVar(&create.Cert, "cert", false, "Issue a certificate after creating")
	cf.BoolVar(&create.DNS, "dns", false, "Create the DNS record first")
	cf.BoolVar(&create.DNSOver, "dns-overwrite", false, "With --dns: replace an existing record that points elsewhere")
	cf.BoolVarP(&create.Enable, "enable", "e", false, "Enable the site")
	cf.BoolVar(&create.Proxied, "proxied", false, "Proxy the DNS record (when the provider supports it)")
	return createCmd
}

// parseVars turns repeated `--var k=v` flags into a map.
func parseVars(pairs []string) (map[string]string, error) {
	vars := map[string]string{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return nil, apperr.BadArg("Invalid --var %q.", p).WithHint("Use --var NAME=VALUE.").WithUsage()
		}
		vars[k] = v
	}
	return vars, nil
}

// variablePrompt asks for template variables on a terminal. nil when prompts are not allowed.
func variablePrompt(e *Env) templates.PromptFunc {
	if !e.Interactive() {
		return nil
	}
	return func(v templates.Variable, def string) (string, error) {
		label := v.Prompt
		if label == "" {
			label = v.Name
		}
		flagHint := fmt.Sprintf("--var %s=VALUE", v.Name)
		if len(v.Choices) == 0 {
			return e.Prompt.Input(label, def, flagHint)
		}
		defIdx := -1
		for i, c := range v.Choices {
			if c == def {
				defIdx = i
			}
		}
		i, err := e.Prompt.Select(label, v.Choices, defIdx)
		if err != nil {
			return "", err
		}
		return v.Choices[i], nil
	}
}

// runSiteCreate creates the site and reports every step. When a step after
// the vhost failed, what was created is printed before the error is returned.
func runSiteCreate(e *Env, ctx context.Context, a *app.App, req app.CreateSiteRequest) error {
	res, err := a.CreateSite(ctx, req, variablePrompt(e), e.Print.Sink())
	if res != nil && res.Site != nil {
		printCreated(e, res, err != nil)
	}
	if err != nil {
		return err
	}
	for _, w := range res.Warnings {
		e.Print.Warn("%s", w)
	}
	printTxResult(e, res.Change)
	return e.Print.Result(res, func() {
		state := "disabled"
		if res.Site.Enabled {
			state = "enabled"
		}
		e.Print.Done("Created site %s (%s) from template %s.", res.Site.Name, state, res.Template)
		e.Print.KeyValues([][2]string{{"Config", res.Site.File}})
		if res.Database != nil {
			printDatabase(e, res.Database.Name, res.Database.User, res.Database.Password)
		}
		switch {
		case !res.Site.Enabled:
			e.Print.Line("Enable it with `%s site enable %s`.", e.Name, res.Site.Name)
		case !req.Init && res.Site.Root != "":
			e.Print.Line("The web root %s was not created. Add --init to create it and run the template's init steps.", res.Site.Root)
		}
	})
}

// printCreated tells a failed creation what exists already (stderr, so --json stays clean).
func printCreated(e *Env, res *app.CreateSiteResult, failed bool) {
	if !failed {
		return
	}
	e.Print.Warn("The site %s was created (%s) but a later step failed.", res.Site.Name, res.Site.File)
	if res.Database != nil {
		e.Print.Warn("The database was created and is not recorded anywhere else:")
		fmt.Fprintf(e.Err, "  database %s, user %s, password %s\n", res.Database.Name, res.Database.User, res.Database.Password)
	}
}

// printDatabase shows the generated credentials once.
func printDatabase(e *Env, name, user, password string) {
	e.Print.Line("Database created (the password is shown only once):")
	e.Print.KeyValues([][2]string{{"  Database", name}, {"  User", user}, {"  Password", password}})
}
