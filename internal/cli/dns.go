package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/dns"
	"github.com/spf13/cobra"
)

// newDNSCmd is `webman dns ...`. Flags that the provider can't honour
// (dns.Capabilities) are rejected with BadArgs at run time.
func newDNSCmd(e *Env) *cobra.Command {
	cmd := group("dns", "Manage DNS records")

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

	listCmd := &cobra.Command{Use: "list [ZONE]", Aliases: []string{"ls"}, Short: "List zones, or the records of a zone", Args: Args(0, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		if len(args) == 0 {
			zones, err := a.DNS.Zones(ctx)
			if err != nil {
				return err
			}
			return e.Print.Result(zones, func() {
				rows := make([][]string, 0, len(zones))
				for _, z := range zones {
					rows = append(rows, []string{z.Name, z.Status, z.ID})
				}
				if len(rows) == 0 {
					e.Print.Line("No zones found.")
					return
				}
				e.Print.Table([]string{"zone", "status", "id"}, rows)
			})
		}
		recs, err := a.DNS.List(ctx, args[0])
		if err != nil {
			return err
		}
		return e.Print.Result(recs, func() { printRecordTable(e, a.DNS.Capabilities(), recs) })
	})}

	var create struct {
		IP      string
		Content string
		Type    string
		TTL     int
		Replace bool
		Proxied bool // only used when --proxied was passed (boolFlagChanged)
	}
	var createCmd *cobra.Command
	createCmd = &cobra.Command{Use: "create <NAME>", Short: "Create or update a record", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		if create.IP != "" && create.Content != "" && create.IP != create.Content {
			return apperr.BadArg("--ip and --content differ.").WithHint("Use one of them: --ip for A and AAAA records, --content for any type.").WithUsage()
		}
		req := dns.CreateRequest{Name: args[0], Type: create.Type, Content: create.Content, TTL: create.TTL, Replace: create.Replace}
		if req.Content == "" {
			req.Content = create.IP
		}
		if boolFlagChanged(createCmd.Flags(), "proxied") {
			req.Proxied = &create.Proxied
		}
		res, err := a.DNS.Upsert(ctx, req)
		if err != nil {
			return err
		}
		return e.Print.Result(res, func() {
			r := res.Record
			verb := map[string]string{"created": "Created", "updated": "Updated", "unchanged": "Already up to date:"}[res.Action]
			e.Print.Done("%s %s", verb, describeRecord(r))
		})
	})}
	f := createCmd.Flags()
	f.StringVar(&create.IP, "ip", "", "Record content `IP` (default: this server's public IP)")
	f.StringVar(&create.Content, "content", "", "Record `CONTENT` for any type (a CNAME target, TXT text...)")
	f.StringVarP(&create.Type, "type", "t", "", "Record `TYPE` (A, AAAA, CNAME, TXT)")
	f.IntVar(&create.TTL, "ttl", 0, "`SECONDS` (default from config)")
	f.BoolVar(&create.Replace, "replace", false, "Take over several existing records of this name and type")
	f.BoolVarP(&create.Proxied, "proxied", "p", false, "Proxy the record (when the provider supports it)")

	var del struct{ Type string }
	deleteCmd := &cobra.Command{Use: "delete <NAME>", Aliases: []string{"rm"}, Short: "Delete records with a name", Args: Args(1, 1), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		recs, _, err := a.DNS.Find(ctx, args[0], del.Type)
		if err != nil {
			return err
		}
		if len(recs) == 0 {
			return apperr.BadArg("No matching DNS record named %s.", args[0]).WithHint("List records with `%s dns list <ZONE>`.", e.Name)
		}
		for _, r := range recs {
			e.Print.Step("  %s", describeRecord(&r))
		}
		ok, err := e.Prompt.Confirm(fmt.Sprintf("Delete %d record(s) named %s?", len(recs), args[0]))
		if err != nil {
			return err
		}
		if !ok {
			e.Print.Line("Cancelled.")
			return nil
		}
		results, err := a.DNS.Delete(ctx, args[0], del.Type)
		if err != nil {
			return err
		}
		return e.Print.Result(results, func() { e.Print.Done("Deleted %d record(s) named %s.", len(results), args[0]) })
	})}
	deleteCmd.Flags().StringVarP(&del.Type, "type", "t", "", "Only this record `TYPE`")

	verifyCmd := &cobra.Command{Use: "verify", Short: "Check the DNS provider credentials", Args: Args(0, 0), RunE: run(func(ctx context.Context, a *app.App, args []string) error {
		msg, err := a.DNS.Verify(ctx)
		if err != nil {
			return err
		}
		return e.Print.Result(struct {
			Provider string `json:"provider"`
			Message  string `json:"message"`
		}{a.Config.DNS.Provider, msg}, func() { e.Print.Done("%s.", msg) })
	})}

	cmd.AddCommand(listCmd, createCmd, deleteCmd, verifyCmd)
	return cmd
}

// describeRecord is "A app.example.com -> 1.2.3.4 (ttl 1, proxied)".
func describeRecord(r *dns.Record) string {
	var extra []string
	extra = append(extra, "ttl "+ttlText(r.TTL))
	if r.Proxied != nil && *r.Proxied {
		extra = append(extra, "proxied")
	}
	return fmt.Sprintf("%s %s -> %s (%s)", r.Type, r.Name, r.Content, strings.Join(extra, ", "))
}

// ttlText shows 1 as "auto".
func ttlText(ttl int) string {
	if ttl == 1 {
		return "auto"
	}
	return strconv.Itoa(ttl)
}

// printRecordTable prints the records of a zone; the proxied column only exists when the provider can proxy.
func printRecordTable(e *Env, caps dns.Capabilities, recs []dns.Record) {
	if len(recs) == 0 {
		e.Print.Line("No records found.")
		return
	}
	headers := []string{"type", "name", "ttl"}
	if caps.Proxied {
		headers = append(headers, "proxied")
	}
	headers = append(headers, "content")
	rows := make([][]string, 0, len(recs))
	for _, r := range recs {
		row := []string{r.Type, r.Name, ttlText(r.TTL)}
		if caps.Proxied {
			cell := "-"
			if r.Proxied != nil {
				cell = yesNo(*r.Proxied)
			}
			row = append(row, cell)
		}
		rows = append(rows, append(row, r.Content))
	}
	e.Print.Table(headers, rows)
}
