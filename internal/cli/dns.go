package cli

import (
	"github.com/spf13/cobra"
)

// newDNSCmd is `webman dns ...`. Flags that the provider can't honour
// (dns.Capabilities) are rejected with BadArgs at run time.
func newDNSCmd(e *Env) *cobra.Command {
	cmd := group("dns", "Manage DNS records")

	var create struct {
		IP      string
		Type    string
		TTL     int
		Proxied bool // only used when --proxied was passed (boolFlagChanged)
	}
	createCmd := &cobra.Command{Use: "create <NAME>", Short: "Create or update a record", Args: Args(1, 1), RunE: todo}
	f := createCmd.Flags()
	f.StringVar(&create.IP, "ip", "", "Record content `IP` (default: this server's public IP)")
	f.StringVarP(&create.Type, "type", "t", "", "Record `TYPE` (A, AAAA, CNAME, TXT)")
	f.IntVar(&create.TTL, "ttl", 0, "`SECONDS` (default from config)")
	f.BoolVarP(&create.Proxied, "proxied", "p", false, "Proxy the record (when the provider supports it)")

	var del struct{ Type string }
	deleteCmd := &cobra.Command{Use: "delete <NAME>", Aliases: []string{"rm"}, Short: "Delete records with a name", Args: Args(1, 1), RunE: todo}
	deleteCmd.Flags().StringVarP(&del.Type, "type", "t", "", "Only this record `TYPE`")

	cmd.AddCommand(
		&cobra.Command{Use: "list [ZONE]", Aliases: []string{"ls"}, Short: "List zones, or the records of a zone", Args: Args(0, 1), RunE: todo},
		createCmd,
		deleteCmd,
		&cobra.Command{Use: "verify", Short: "Check the DNS provider credentials", Args: Args(0, 0), RunE: todo},
	)
	return cmd
}
