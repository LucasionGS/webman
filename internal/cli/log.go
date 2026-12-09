package cli

import (
	"time"

	"github.com/spf13/cobra"
)

// newLogCmd is `webman log <SITE> [access|error] ...` and `webman log stats <SITE>`.
func newLogCmd(e *Env) *cobra.Command {
	var opts struct {
		Follow  bool
		Lines   int
		Status  []string
		Since   time.Duration
		IP      []string
		Path    string
		Method  []string
		UA      string
		Bots    string // "", "only", "none"
		Grep    string
		Rotated bool
	}
	cmd := &cobra.Command{
		Use:   "log <SITE> [access|error]",
		Short: "Show a site's access or error log",
		Args:  Args(1, 2),
		RunE:  todo, // TODO(builder): app.Logs.Read / Follow (only with -f); NDJSON with --json -f.
	}
	f := cmd.Flags()
	f.BoolVarP(&opts.Follow, "follow", "f", false, "Keep printing new lines")
	f.IntVarP(&opts.Lines, "lines", "n", 100, "Number of `N` newest matching lines")
	f.StringSliceVar(&opts.Status, "status", nil, "Status `CODES`, e.g. 5xx,404,!200")
	f.DurationVar(&opts.Since, "since", 0, "Only entries newer than `DURATION`, e.g. 1h")
	f.StringSliceVar(&opts.IP, "ip", nil, "Client `IP` or CIDR")
	f.StringVar(&opts.Path, "path", "", "Path `REGEX`")
	f.StringSliceVar(&opts.Method, "method", nil, "HTTP `METHOD`")
	f.StringVar(&opts.UA, "ua", "", "User agent `REGEX`")
	f.StringVar(&opts.Bots, "bots", "", "Bots `MODE`: only or none")
	f.StringVarP(&opts.Grep, "grep", "g", "", "Substring `TEXT` on the raw line")
	f.BoolVarP(&opts.Rotated, "rotated", "r", false, "Also read rotated (.1, .gz) files")

	var stats struct {
		Since time.Duration
		By    []string
		Top   int
	}
	statsCmd := &cobra.Command{
		Use:   "stats <SITE>",
		Short: "Summarise a site's access log",
		Args:  Args(1, 1),
		RunE:  todo, // TODO(builder): app.Logs.Stats.
	}
	statsCmd.Flags().DurationVar(&stats.Since, "since", 24*time.Hour, "Window `DURATION`")
	statsCmd.Flags().StringSliceVar(&stats.By, "by", nil, "Group by `path|ip|status|ua|method` (default all)")
	statsCmd.Flags().IntVar(&stats.Top, "top", 10, "Rows per group `N`")
	cmd.AddCommand(statsCmd)
	return cmd
}
