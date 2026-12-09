package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/logs"
	"github.com/LucasionGS/webman/internal/textx"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// logFilterFlags are the filter flags shared by `log` and `log stats`.
type logFilterFlags struct {
	Status []string
	IP     []string
	Method []string
	Level  []string
	Since  string
	Until  string
	Path   string
	UA     string
	Bots   string // "", "only", "none"
	Grep   string
}

// bind registers the flags. Stats has no level or grep filter and its own default window.
func (o *logFilterFlags) bind(f *pflag.FlagSet, stats bool) {
	f.StringSliceVar(&o.Status, "status", nil, "Status `CODES`, e.g. 5xx,404,!200")
	if stats {
		f.StringVar(&o.Since, "since", "24h", "Window start: `DURATION` (1h, 2d) or a time")
	} else {
		f.StringVar(&o.Since, "since", "", "Only entries newer than `DURATION` (1h, 2d) or a time (RFC 3339, 2026-12-09)")
	}
	f.StringVar(&o.Until, "until", "", "Only entries older than `DURATION` or a time")
	f.StringSliceVar(&o.IP, "ip", nil, "Client `IP` or CIDR")
	f.StringVar(&o.Path, "path", "", "Path `REGEX`")
	f.StringSliceVar(&o.Method, "method", nil, "HTTP `METHOD`")
	f.StringVar(&o.UA, "ua", "", "User agent `REGEX`")
	f.StringVar(&o.Bots, "bots", "", "Bots `MODE`: only or none")
	if !stats {
		f.StringSliceVar(&o.Level, "level", nil, "Error log `LEVELS`, e.g. error,crit")
		f.StringVarP(&o.Grep, "grep", "g", "", "Substring `TEXT` on the raw line")
	}
}

// filter turns the flags into a logs.Filter.
func (o *logFilterFlags) filter() (logs.Filter, error) {
	now := time.Now()
	f := logs.Filter{Status: o.Status, IP: o.IP, Path: o.Path, Method: o.Method, UserAgent: o.UA, Level: o.Level, Grep: o.Grep}
	var err error
	if f.From, err = logs.ParseWhen(o.Since, now); err != nil {
		return f, err
	}
	if f.To, err = logs.ParseWhen(o.Until, now); err != nil {
		return f, err
	}
	switch o.Bots {
	case "":
	case "only", "none":
		only := o.Bots == "only"
		f.Bots = &only
	default:
		return f, apperr.BadArg("Invalid --bots value %q.", o.Bots).WithHint("Use only or none.")
	}
	return f, nil
}

// newLogCmd is `webman log <SITE> [access|error] ...` and `webman log stats <SITE>`.
func newLogCmd(e *Env) *cobra.Command {
	var filters logFilterFlags
	var opts struct {
		Follow  bool
		Lines   int
		Rotated bool
	}
	cmd := &cobra.Command{
		Use:   "log <SITE> [access|error]",
		Short: "Show a site's access or error log",
		Args:  Args(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := logs.Access
			if len(args) == 2 {
				switch args[1] {
				case "access", "error":
					kind = logs.Kind(args[1])
				default:
					return apperr.BadArg("Unknown log kind: %s.", args[1]).WithHint("Use access or error.").WithUsage()
				}
			}
			filter, err := filters.filter()
			if err != nil {
				return err
			}
			lines := opts.Lines
			if opts.Follow && !cmd.Flags().Changed("lines") {
				lines = 10 // like tail -f
			}
			if lines < 0 || lines == 0 && !opts.Follow {
				lines = -1 // all; with -f, -n 0 means no backlog
			}
			a, err := e.App()
			if err != nil {
				return err
			}
			q := logs.Query{Kind: kind, Filter: filter, Limit: lines, Rotated: opts.Rotated}
			if opts.Follow {
				return e.followLog(cmd.Context(), a.Logs, args[0], q)
			}
			entries, err := a.Logs.Read(cmd.Context(), args[0], q)
			if err != nil {
				return err
			}
			return e.Print.Result(entries, func() {
				w := bufio.NewWriter(e.Out)
				defer w.Flush()
				for _, en := range entries {
					fmt.Fprintln(w, textx.Safe(en.Raw))
				}
			})
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&opts.Follow, "follow", "f", false, "Keep printing new lines")
	f.IntVarP(&opts.Lines, "lines", "n", 100, "Number of `N` newest matching lines (0 = all)")
	filters.bind(f, false)
	f.BoolVarP(&opts.Rotated, "rotated", "r", false, "Also read rotated (.1, .gz) files")

	var stats struct {
		filters logFilterFlags
		By      []string
		Top     int
		Bucket  string
		Rotated bool
	}
	statsCmd := &cobra.Command{
		Use:   "stats <SITE>",
		Short: "Summarise a site's access log",
		Args:  Args(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			filter, err := stats.filters.filter()
			if err != nil {
				return err
			}
			q := logs.StatsQuery{Filter: filter, Top: stats.Top, Rotated: stats.Rotated}
			for _, g := range stats.By {
				q.By = append(q.By, logs.GroupBy(strings.ToLower(g)))
			}
			if stats.Bucket != "" {
				if q.Bucket, err = logs.ParseDuration(stats.Bucket); err != nil {
					return err
				}
			}
			a, err := e.App()
			if err != nil {
				return err
			}
			st, err := a.Logs.Stats(cmd.Context(), args[0], q)
			if err != nil {
				return err
			}
			return e.Print.Result(st, func() { e.printLogStats(st) })
		},
	}
	sf := statsCmd.Flags()
	stats.filters.bind(sf, true)
	sf.StringSliceVar(&stats.By, "by", nil, "Group by `path|ip|status|ua|referer|method` (default all)")
	sf.IntVar(&stats.Top, "top", 10, "Rows per group `N`")
	sf.StringVar(&stats.Bucket, "bucket", "", "Time series bucket `DURATION` (default automatic)")
	sf.BoolVarP(&stats.Rotated, "rotated", "r", false, "Also read rotated (.1, .gz) files")
	cmd.AddCommand(statsCmd)
	return cmd
}

// followLog prints the backlog, then new entries until ctx is cancelled
// (ctrl+c is a normal end for a follow). NDJSON in --json mode.
func (e *Env) followLog(ctx context.Context, svc *logs.Service, site string, q logs.Query) error {
	w := bufio.NewWriter(e.Out)
	defer w.Flush()
	emit := func(en logs.Entry) error {
		if e.Print.JSON {
			return e.Print.JSONLine(en)
		}
		fmt.Fprintln(w, textx.Safe(en.Raw))
		return w.Flush()
	}
	if q.Limit != 0 {
		backlog, err := svc.Read(ctx, site, q)
		if err != nil {
			return err
		}
		for _, en := range backlog {
			if err := emit(en); err != nil {
				return err
			}
		}
	}
	err := svc.Follow(ctx, site, q, emit)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

// groupTitles are the table headings of the stats groups.
var groupTitles = map[logs.GroupBy][2]string{
	logs.ByPath:    {"Top paths", "PATH"},
	logs.ByIP:      {"Top clients", "IP"},
	logs.ByStatus:  {"Status codes", "STATUS"},
	logs.ByUA:      {"Top user agents", "USER AGENT"},
	logs.ByReferer: {"Top referrers", "REFERRER"},
	logs.ByMethod:  {"Methods", "METHOD"},
}

// printLogStats renders a stats result: a summary, the requests-over-time sparkline and the top tables.
func (e *Env) printLogStats(st *logs.Stats) {
	const stamp = "2006-01-02 15:04"
	p := e.Print
	p.Line("%s: %s to %s", st.Site, st.From.Local().Format(stamp), st.To.Local().Format(stamp))
	if st.Total == 0 {
		p.Line("")
		p.Line("No requests in this window.")
		if st.Unparsed > 0 {
			p.Line("%s lines did not match the log format.", thousands(st.Unparsed))
		}
		return
	}
	p.Line("")
	pairs := [][2]string{
		{"Requests", thousands(st.Total)},
		{"Transferred", humanBytes(st.BytesSent)},
		{"Status", fmt.Sprintf("2xx %s   3xx %s   4xx %s   5xx %s",
			share(st.Status2xx, st.Total), share(st.Status3xx, st.Total), share(st.Status4xx, st.Total), share(st.Status5xx, st.Total))},
		{"Bots", share(st.Bots, st.Total)},
	}
	if st.P50RequestTime > 0 || st.P95RequestTime > 0 || st.AvgRequestTime > 0 {
		pairs = append(pairs, [2]string{"Request time", fmt.Sprintf("avg %s   p50 %s   p95 %s   p99 %s",
			humanSeconds(st.AvgRequestTime), humanSeconds(st.P50RequestTime), humanSeconds(st.P95RequestTime), humanSeconds(st.P99RequestTime))})
	}
	if st.Unparsed > 0 {
		pairs = append(pairs, [2]string{"Unparsed lines", thousands(st.Unparsed)})
	}
	if len(st.ErrorLevels) > 0 {
		pairs = append(pairs, [2]string{"Error log", levelCounts(st.ErrorLevels)})
	}
	p.KeyValues(pairs)

	if len(st.Series) > 1 {
		counts := make([]int, len(st.Series))
		peak, e5 := 0, 0
		for i, b := range st.Series {
			counts[i] = b.Count
			peak = max(peak, b.Count)
			e5 += b.Status5xx
		}
		p.Line("")
		p.Line("Requests over time (%s per bar, peak %s)", shortDuration(time.Duration(st.BucketSeconds)*time.Second), thousands(peak))
		p.Line("  %s", logs.Sparkline(counts))
		if e5 > 0 {
			errCounts := make([]int, len(st.Series))
			for i, b := range st.Series {
				errCounts[i] = b.Status5xx
			}
			p.Line("  %s  5xx", logs.Sparkline(errCounts))
		}
	}

	for _, g := range []logs.GroupBy{logs.ByStatus, logs.ByPath, logs.ByIP, logs.ByUA, logs.ByReferer, logs.ByMethod} {
		rows, ok := st.Top[g]
		if !ok || len(rows) == 0 {
			continue
		}
		titles := groupTitles[g]
		table := make([][]string, len(rows))
		for i, r := range rows {
			table[i] = []string{thousands(r.Count), fmt.Sprintf("%.1f%%", r.Percent), clip(r.Key, 90)}
		}
		p.Line("")
		p.Line("%s", titles[0])
		p.Table([]string{"Count", "Share", titles[1]}, table)
	}
	if st.Truncated {
		p.Line("")
		p.Line("Note: the log has so many distinct values that the top lists are approximate.")
	}
}

// levelCounts renders error levels most severe first.
func levelCounts(levels map[string]int) string {
	order := []string{"emerg", "alert", "crit", "error", "warn", "notice", "info", "debug"}
	var parts []string
	for _, l := range order {
		if n := levels[l]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %s", l, thousands(n)))
		}
	}
	return strings.Join(parts, "   ")
}

func share(n, total int) string {
	if total == 0 {
		return "0"
	}
	return fmt.Sprintf("%s (%.1f%%)", thousands(n), float64(n)/float64(total)*100)
}

// thousands formats n with comma separators.
func thousands(n int) string {
	s := fmt.Sprint(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func humanSeconds(s float64) string {
	switch {
	case s <= 0:
		return "0"
	case s < 1:
		return fmt.Sprintf("%.0fms", s*1000)
	default:
		return fmt.Sprintf("%.2fs", s)
	}
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// shortDuration renders 30m0s as 30m and 1h0m0s as 1h.
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
