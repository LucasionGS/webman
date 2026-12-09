package logs

import (
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
)

// statusRange is an inclusive status code range.
type statusRange struct{ lo, hi int }

// Compiled is a Filter with its regexps compiled.
type Compiled struct {
	statusPos []statusRange
	statusNeg []statusRange
	from, to  time.Time
	ips       []netip.Prefix
	path, ua  *regexp.Regexp
	methods   map[string]bool
	bots      *bool
	levels    map[string]bool
	grep      string

	needsParsed bool // some criterion needs parsed fields, so unparsed lines can't match
}

var statusPattern = regexp.MustCompile(`^(!)?(?:(\d{3})|([1-5])[xX]{2}|(\d{3})-(\d{3}))$`)

// Compile validates and compiles f. Bad regexps or statuses are apperr.BadArgs.
func (f Filter) Compile() (*Compiled, error) {
	c := &Compiled{grep: f.Grep, bots: f.Bots}
	for _, spec := range splitList(f.Status) {
		m := statusPattern.FindStringSubmatch(spec)
		if m == nil {
			return nil, apperr.BadArg("Invalid status filter %q.", spec).
				WithHint("Use codes like 404, classes like 5xx, ranges like 400-499, or a negation like !200.")
		}
		var r statusRange
		switch {
		case m[2] != "":
			n, _ := strconv.Atoi(m[2])
			r = statusRange{n, n}
		case m[3] != "":
			n, _ := strconv.Atoi(m[3])
			r = statusRange{n * 100, n*100 + 99}
		default:
			r.lo, _ = strconv.Atoi(m[4])
			r.hi, _ = strconv.Atoi(m[5])
		}
		if m[1] == "!" {
			c.statusNeg = append(c.statusNeg, r)
		} else {
			c.statusPos = append(c.statusPos, r)
		}
	}

	if !f.From.IsZero() {
		c.from = f.From
	} else if f.Since > 0 {
		c.from = time.Now().Add(-f.Since)
	}
	c.to = f.To

	for _, spec := range splitList(f.IP) {
		p, err := parsePrefix(spec)
		if err != nil {
			return nil, apperr.BadArg("Invalid IP filter %q: expected an IP address or a CIDR such as 10.0.0.0/8.", spec)
		}
		c.ips = append(c.ips, p)
	}
	var err error
	if c.path, err = compileRegexp("path", f.Path); err != nil {
		return nil, err
	}
	if c.ua, err = compileRegexp("user agent", f.UserAgent); err != nil {
		return nil, err
	}
	if methods := splitList(f.Method); len(methods) > 0 {
		c.methods = map[string]bool{}
		for _, m := range methods {
			c.methods[strings.ToUpper(m)] = true
		}
	}
	if levels := splitList(f.Level); len(levels) > 0 {
		c.levels = map[string]bool{}
		for _, l := range levels {
			c.levels[strings.ToLower(l)] = true
		}
	}

	c.needsParsed = len(c.statusPos)+len(c.statusNeg)+len(c.ips) > 0 || c.path != nil || c.ua != nil ||
		c.methods != nil || c.bots != nil || c.levels != nil || !c.from.IsZero() || !c.to.IsZero()
	return c, nil
}

// Bounds returns the time window of the filter; a zero time means unbounded on that side.
func (c *Compiled) Bounds() (from, to time.Time) {
	return c.from, c.to
}

// Match reports whether e passes the filter. Unparsed lines only pass a
// filter that has no criteria besides grep. Status, user agent and bot
// criteria don't apply to error log entries, and level criteria don't apply
// to access log entries.
func (c *Compiled) Match(e *Entry) bool {
	if c.grep != "" && !strings.Contains(e.Raw, c.grep) {
		return false
	}
	if !e.Parsed {
		return !c.needsParsed
	}
	if !c.from.IsZero() && e.Time.Before(c.from) {
		return false
	}
	if !c.to.IsZero() && e.Time.After(c.to) {
		return false
	}
	if c.methods != nil && !c.methods[e.Method] {
		return false
	}
	if c.path != nil && !c.path.MatchString(e.Path) {
		return false
	}
	if len(c.ips) > 0 && !c.matchIP(e) {
		return false
	}
	if e.Kind == Error {
		return c.levels == nil || c.levels[e.Level]
	}
	if len(c.statusPos) > 0 && !inRanges(c.statusPos, e.Status) {
		return false
	}
	if len(c.statusNeg) > 0 && inRanges(c.statusNeg, e.Status) {
		return false
	}
	if c.ua != nil && !c.ua.MatchString(e.UserAgent) {
		return false
	}
	if c.bots != nil && e.Bot != *c.bots {
		return false
	}
	return true
}

// matchIP checks the client address (access) or client (error) against the IP filters.
func (c *Compiled) matchIP(e *Entry) bool {
	raw := e.RemoteAddr
	if e.Kind == Error {
		raw = e.Client
	}
	addr, ok := parseAddr(raw)
	if !ok {
		return false
	}
	for _, p := range c.ips {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func inRanges(rs []statusRange, status int) bool {
	for _, r := range rs {
		if status >= r.lo && status <= r.hi {
			return true
		}
	}
	return false
}

// parseAddr parses an address that may carry a port or brackets.
func parseAddr(s string) (netip.Addr, bool) {
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap(), true
	}
	return netip.Addr{}, false
}

// parsePrefix parses an IP address (a /32 or /128) or a CIDR.
func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return p, err
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func compileRegexp(what, expr string) (*regexp.Regexp, error) {
	if expr == "" {
		return nil, nil
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, apperr.BadArg("Invalid %s regex %q: %v.", what, expr, err)
	}
	return re, nil
}

// splitList flattens values that may hold comma separated lists.
func splitList(values []string) []string {
	var out []string
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

var durationPart = regexp.MustCompile(`(\d+(?:\.\d+)?)(ms|s|m|h|d|w)`)

// ParseDuration parses durations like Go's time.ParseDuration plus the units
// `d` (24h) and `w` (7d), e.g. "90m", "2d", "1d12h".
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	parts := durationPart.FindAllStringSubmatchIndex(s, -1)
	covered := 0
	for _, p := range parts {
		covered += p[1] - p[0]
	}
	if len(parts) == 0 || covered != len(s) {
		return 0, apperr.BadArg("Invalid duration %q.", s).WithHint("Use values like 30m, 1h, 2d or 1w.")
	}
	var total time.Duration
	for _, p := range parts {
		n, _ := strconv.ParseFloat(s[p[2]:p[3]], 64)
		unit := map[string]time.Duration{
			"ms": time.Millisecond, "s": time.Second, "m": time.Minute,
			"h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour,
		}[s[p[4]:p[5]]]
		total += time.Duration(n * float64(unit))
	}
	return total, nil
}

// ParseWhen parses a point in time: a relative duration ("1h", "2d", meaning
// that long before now), "now", an RFC 3339 timestamp, or a local date or
// date and time ("2026-12-09", "2026-12-09 14:30"). An empty string is the zero time.
func ParseWhen(s string, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	if s == "now" {
		return now, nil
	}
	if d, err := ParseDuration(s); err == nil {
		return now.Add(-d), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, apperr.BadArg("Invalid time %q.", s).
		WithHint("Use a duration like 1h or 2d, an RFC 3339 time like 2026-12-09T14:30:00+01:00, or a date like 2026-12-09.")
}
