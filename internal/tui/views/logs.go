package views

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/logs"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// Tuning of the Logs view.
const (
	LOG_BUFFER  = 5000 // most lines the live tail keeps in memory
	LOG_BACKLOG = 300  // lines read before following
	LOG_BATCH   = 200  // most entries one update takes from the follower
)

// statsWindows are the periods the Stats tab cycles through; 0 = everything.
var statsWindows = []struct {
	label string
	d     time.Duration
}{{"1h", time.Hour}, {"24h", 24 * time.Hour}, {"7d", 7 * 24 * time.Hour}, {"30d", 30 * 24 * time.Hour}, {"all", 0}}

var logsKeys = struct {
	Up, Down, PageUp, PageDown, Open, Pause, Filter, Clear, Kind, Stats, Tail, Window, Refresh, Back, Bottom key.Binding
}{
	Up:       key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:     key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	PageUp:   key.NewBinding(key.WithKeys("pgup"), key.WithHelp("pgup", "page up")),
	PageDown: key.NewBinding(key.WithKeys("pgdown"), key.WithHelp("pgdn", "page down")),
	Open:     key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open")),
	Pause:    key.NewBinding(key.WithKeys("space", "p"), key.WithHelp("space", "pause/follow")),
	Filter:   key.NewBinding(key.WithKeys("f", "/"), key.WithHelp("f", "filter")),
	Clear:    key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "clear filter")),
	Kind:     key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "access/error")),
	Stats:    key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "stats")),
	Tail:     key.NewBinding(key.WithKeys("l"), key.WithHelp("l", "live tail")),
	Window:   key.NewBinding(key.WithKeys("w"), key.WithHelp("w", "period")),
	Refresh:  key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "refresh")),
	Back:     key.NewBinding(key.WithKeys("esc", "backspace"), key.WithHelp("esc", "sites")),
	Bottom:   key.NewBinding(key.WithKeys("G", "end"), key.WithHelp("G", "latest")),
}

// Messages of the Logs view.
type (
	logSitesMsg struct {
		sites []string
		err   error
	}
	logBacklogMsg struct {
		gen     int
		entries []logs.Entry
		err     error
	}
	logBatchMsg struct {
		gen     int
		entries []logs.Entry
		end     bool
		err     error
	}
	logStatsMsg struct {
		gen   int
		stats *logs.Stats
		err   error
	}
)

// logFollow is a running Follow with the channel its entries arrive on.
type logFollow struct {
	cancel context.CancelFunc
	ch     chan logBatchMsg
}

// Logs is the Logs view: a site picker, then a live tail (follow, filter bar,
// access/error toggle) and a Stats tab.
type Logs struct {
	ctx ui.Context

	sites  []string
	cursor int
	err    error

	site   string // "" = the picker is shown
	kind   logs.Kind
	stats  bool // Stats tab shown
	filter logs.Filter
	// filterText keeps what the user typed so the form reopens as it was.
	filterText map[string]string
	form       *ui.Form

	// Tail
	entries []logs.Entry
	scroll  int // lines above the newest one
	paused  bool
	follow  *logFollow
	gen     int // identifies the current load; older results are dropped

	// Stats
	st        *logs.Stats
	stLoading bool
	window    int
	stScroll  int
}

var _ ui.View = (*Logs)(nil)
var _ ui.Leaver = (*Logs)(nil)

// NewLogs creates the Logs view.
func NewLogs(ctx ui.Context) *Logs {
	return &Logs{ctx: ctx, kind: logs.Access, window: 1, filterText: map[string]string{}}
}

// ID implements ui.View.
func (v *Logs) ID() string { return "logs" }

// Title implements ui.View.
func (v *Logs) Title() string { return "Logs" }

// Init implements ui.View.
func (v *Logs) Init() tea.Cmd {
	if v.site != "" {
		return v.load()
	}
	a, ctx := v.ctx.App, v.ctx.Ctx
	return ui.Priv(func() tea.Cmd {
		return func() tea.Msg {
			sites, err := a.Web.Sites(ctx)
			names := make([]string, len(sites))
			for i, s := range sites {
				names[i] = s.Name
			}
			return logSitesMsg{sites: names, err: err}
		}
	})
}

// Leave implements ui.Leaver: the follow stops when the view is left.
func (v *Logs) Leave() { v.stopFollow() }

func (v *Logs) stopFollow() {
	if v.follow != nil {
		v.follow.cancel()
		v.follow = nil
	}
}

// open selects a site and starts its tail.
func (v *Logs) open(site string) tea.Cmd {
	v.stopFollow()
	v.site, v.stats, v.paused = site, false, false
	v.filter, v.filterText, v.form = logs.Filter{}, map[string]string{}, nil
	v.entries, v.scroll, v.st = nil, 0, nil
	return v.load()
}

// load reads the backlog (after sudo credentials are cached) and then follows.
func (v *Logs) load() tea.Cmd {
	v.stopFollow()
	v.gen++
	gen, site, a, ctx := v.gen, v.site, v.ctx.App, v.ctx.Ctx
	if v.stats {
		return v.loadStats()
	}
	q := logs.Query{Kind: v.kind, Filter: v.filter, Limit: LOG_BACKLOG}
	return ui.Priv(func() tea.Cmd {
		return func() tea.Msg {
			entries, err := a.Logs.Read(ctx, site, q)
			return logBacklogMsg{gen: gen, entries: entries, err: err}
		}
	})
}

// startFollow streams new entries until the view is left, the filter changes or the tail is paused.
func (v *Logs) startFollow() tea.Cmd {
	fctx, cancel := context.WithCancel(v.ctx.Ctx)
	f := &logFollow{cancel: cancel, ch: make(chan logBatchMsg, 8)}
	v.follow = f
	gen, site, a := v.gen, v.site, v.ctx.App
	q := logs.Query{Kind: v.kind, Filter: v.filter}
	go func() {
		pending := make([]logs.Entry, 0, LOG_BATCH)
		flush := func() {
			if len(pending) == 0 {
				return
			}
			select {
			case f.ch <- logBatchMsg{gen: gen, entries: pending}:
			case <-fctx.Done():
			}
			pending = make([]logs.Entry, 0, LOG_BATCH)
		}
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		done := make(chan error, 1)
		entries := make(chan logs.Entry, 256)
		go func() {
			done <- a.Logs.Follow(fctx, site, q, func(e logs.Entry) error {
				select {
				case entries <- e:
					return nil
				case <-fctx.Done():
					return fctx.Err()
				}
			})
		}()
		for {
			select {
			case e := <-entries:
				pending = append(pending, e)
				if len(pending) >= LOG_BATCH {
					flush()
				}
			case <-tick.C:
				flush()
			case err := <-done:
				flush()
				if fctx.Err() == nil {
					select {
					case f.ch <- logBatchMsg{gen: gen, end: true, err: err}:
					case <-fctx.Done():
					}
				}
				return
			case <-fctx.Done():
				return
			}
		}
	}()
	return waitFollow(f)
}

// waitFollow delivers the next batch from a follow.
func waitFollow(f *logFollow) tea.Cmd {
	return func() tea.Msg {
		select {
		case m := <-f.ch:
			return m
		case <-time.After(time.Hour):
			return nil
		}
	}
}

// loadStats aggregates the access log for the Stats tab.
func (v *Logs) loadStats() tea.Cmd {
	v.stLoading = true
	gen, site, a, ctx := v.gen, v.site, v.ctx.App, v.ctx.Ctx
	f := v.filter
	if f.Since == 0 && f.From.IsZero() {
		f.Since = statsWindows[v.window].d
	}
	return ui.Priv(func() tea.Cmd {
		return func() tea.Msg {
			var st *logs.Stats
			err := ui.Guard(func() (err error) {
				st, err = a.Logs.Stats(ctx, site, logs.StatsQuery{Filter: f, Top: 10})
				return err
			})
			return logStatsMsg{gen: gen, stats: st, err: err}
		}
	})
}

// Update implements ui.View.
func (v *Logs) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.RefreshMsg:
		if v.site != "" {
			return v, v.load()
		}
	case ui.SwitchViewMsg:
		if msg.Arg != "" {
			return v, v.open(msg.Arg)
		}
	case logSitesMsg:
		v.err = msg.err
		v.sites = msg.sites
		v.cursor = max(0, min(v.cursor, len(v.sites)-1))
		if msg.err != nil {
			return v, ui.Err(msg.err)
		}
	case logBacklogMsg:
		if msg.gen != v.gen {
			return v, nil
		}
		if msg.err != nil {
			return v, ui.Err(msg.err)
		}
		v.entries, v.scroll = msg.entries, 0
		if !v.paused {
			return v, v.startFollow()
		}
	case logBatchMsg:
		if msg.gen != v.gen || v.follow == nil {
			return v, nil
		}
		v.entries = append(v.entries, msg.entries...)
		if over := len(v.entries) - LOG_BUFFER; over > 0 {
			v.entries = append([]logs.Entry(nil), v.entries[over:]...)
		}
		if v.scroll > 0 {
			v.scroll += len(msg.entries)
		}
		if msg.end {
			v.follow = nil
			if msg.err != nil {
				return v, ui.Err(msg.err)
			}
			return v, nil
		}
		return v, waitFollow(v.follow)
	case logStatsMsg:
		if msg.gen != v.gen {
			return v, nil
		}
		v.stLoading = false
		if msg.err != nil {
			return v, ui.Err(msg.err)
		}
		v.st, v.stScroll = msg.stats, 0
	case tea.PasteMsg:
		if v.form != nil {
			v.form.Update(msg)
		}
	case tea.KeyPressMsg:
		switch {
		case v.form != nil:
			return v, v.formKey(msg)
		case v.site == "":
			return v, v.pickKey(msg)
		}
		return v, v.viewKey(msg)
	}
	return v, nil
}

// pickKey handles keys on the site list.
func (v *Logs) pickKey(msg tea.KeyPressMsg) tea.Cmd {
	k := logsKeys
	switch {
	case key.Matches(msg, k.Up):
		v.cursor = max(0, v.cursor-1)
	case key.Matches(msg, k.Down):
		v.cursor = min(len(v.sites)-1, v.cursor+1)
	case key.Matches(msg, k.Open):
		if v.cursor < len(v.sites) {
			return v.open(v.sites[v.cursor])
		}
	case key.Matches(msg, k.Refresh):
		return v.Init()
	}
	return nil
}

// viewKey handles keys on the tail and stats pages.
func (v *Logs) viewKey(msg tea.KeyPressMsg) tea.Cmd {
	k := logsKeys
	// older moves up (towards older lines) in the tail and down the page in stats.
	older := func(n int) {
		if v.stats {
			v.stScroll = max(0, v.stScroll-n)
		} else {
			v.scroll = max(0, min(len(v.entries)-1, v.scroll+n))
		}
	}
	switch {
	case key.Matches(msg, k.Back):
		v.stopFollow()
		v.gen++
		v.site = ""
		return v.Init()
	case key.Matches(msg, k.Up):
		older(1)
	case key.Matches(msg, k.Down):
		older(-1)
	case key.Matches(msg, k.PageUp):
		older(10)
	case key.Matches(msg, k.PageDown):
		older(-10)
	case key.Matches(msg, k.Bottom):
		v.scroll = 0
	case key.Matches(msg, k.Stats):
		if !v.stats {
			v.stats = true
			v.stopFollow()
			return v.load()
		}
	case key.Matches(msg, k.Tail):
		if v.stats {
			v.stats = false
			return v.load()
		}
	case key.Matches(msg, k.Window):
		if v.stats {
			v.window = (v.window + 1) % len(statsWindows)
			return v.load()
		}
	case key.Matches(msg, k.Kind):
		if v.kind == logs.Access {
			v.kind = logs.Error
		} else {
			v.kind = logs.Access
		}
		v.filter, v.filterText = logs.Filter{}, map[string]string{}
		v.stats = false
		return v.load()
	case key.Matches(msg, k.Pause):
		if v.stats {
			return nil
		}
		v.paused = !v.paused
		if v.paused {
			v.stopFollow()
			return nil
		}
		return v.load()
	case key.Matches(msg, k.Filter):
		v.openForm()
	case key.Matches(msg, k.Clear):
		v.filter, v.filterText = logs.Filter{}, map[string]string{}
		return v.load()
	case key.Matches(msg, k.Refresh):
		return v.load()
	}
	return nil
}

// openForm builds the filter bar for the current kind.
func (v *Logs) openForm() {
	t := v.filterText
	var fields []*ui.Field
	if v.kind == logs.Error {
		fields = []*ui.Field{
			ui.Text("level", "Level", t["level"], "error, warn, crit... (comma separated)"),
			ui.Text("since", "Since", t["since"], "e.g. 15m, 2h, 1d"),
			ui.Text("grep", "Contains", t["grep"], "text in the line"),
		}
	} else {
		fields = []*ui.Field{
			ui.Text("status", "Status", t["status"], "404, 5xx, 400-499, !200 (comma separated)"),
			ui.Text("since", "Since", t["since"], "e.g. 15m, 2h, 1d"),
			ui.Text("ip", "IP", t["ip"], "address or CIDR (comma separated)"),
			ui.Text("path", "Path", t["path"], "regular expression"),
			ui.Text("grep", "Contains", t["grep"], "text in the line"),
			ui.Choice("bots", "Bots", []string{"both", "only bots", "no bots"}, t["bots"]),
		}
	}
	v.form = ui.NewForm("Filter", fields...)
}

// formKey handles the filter bar.
func (v *Logs) formKey(msg tea.KeyPressMsg) tea.Cmd {
	submit, cancel := v.form.Update(msg)
	if cancel {
		v.form = nil
		return nil
	}
	if !submit {
		return nil
	}
	f, err := v.parseForm()
	if err == nil {
		_, err = f.Compile()
	}
	if err != nil {
		msg, _, hint := ui.ErrorParts(err)
		v.form.Err = strings.TrimSpace(msg + " " + hint)
		return nil
	}
	for _, fl := range v.form.Fields {
		v.filterText[fl.Key] = v.form.Value(fl.Key)
	}
	v.filter, v.form = f, nil
	return v.load()
}

// parseForm turns the typed filter into a logs.Filter.
func (v *Logs) parseForm() (logs.Filter, error) {
	list := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	}
	f := logs.Filter{
		Status: list(v.form.Value("status")),
		IP:     list(v.form.Value("ip")),
		Path:   v.form.Value("path"),
		Level:  list(v.form.Value("level")),
		Grep:   v.form.Value("grep"),
	}
	if s := v.form.Value("since"); s != "" {
		d, err := logs.ParseDuration(s)
		if err != nil {
			return f, err
		}
		f.Since = d
	}
	switch v.form.Value("bots") {
	case "only bots":
		t := true
		f.Bots = &t
	case "no bots":
		t := false
		f.Bots = &t
	}
	return f, nil
}

// filterSummary describes the active filter in one line.
func (v *Logs) filterSummary() string {
	var parts []string
	add := func(k, val string) {
		if val != "" {
			parts = append(parts, k+"="+val)
		}
	}
	for _, k := range []string{"status", "level", "since", "ip", "path", "grep"} {
		add(k, v.filterText[k])
	}
	if b := v.filterText["bots"]; b != "" && b != "both" {
		parts = append(parts, b)
	}
	if len(parts) == 0 {
		return "no filter"
	}
	return strings.Join(parts, " ")
}

// Render implements ui.View.
func (v *Logs) Render(width, height int) string {
	t := v.ctx.Theme
	if v.site == "" {
		return v.renderPicker(width, height)
	}
	if v.form != nil {
		return strings.Join(v.form.View(t, width), "\n")
	}

	tab := t.Header.Render("Live tail")
	other := t.Muted.Render("Stats")
	if v.stats {
		tab, other = t.Muted.Render("Live tail"), t.Header.Render("Stats")
	}
	state := t.OK.Render("● following")
	switch {
	case v.paused:
		state = t.Warn.Render("⏸ paused")
	case v.follow == nil:
		state = t.Muted.Render("○ idle")
	}
	head := fmt.Sprintf("%s  %s · %s   %s · %s", t.Title.Render(v.site), t.Accent.Render(string(v.kind)), tab, other, t.Muted.Render(v.filterSummary()))
	if !v.stats {
		head += "  " + state
	}
	lines := []string{ui.Truncate(head, width), ""}
	room := max(1, height-len(lines))
	if v.stats {
		lines = append(lines, v.renderStats(width, room)...)
	} else {
		lines = append(lines, v.renderTail(width, room)...)
	}
	return strings.Join(lines, "\n")
}

// renderPicker draws the site list.
func (v *Logs) renderPicker(width, height int) string {
	t := v.ctx.Theme
	switch {
	case v.err != nil:
		return t.Error.Render(ui.Truncate("Could not load the sites: "+v.err.Error(), width))
	case len(v.sites) == 0:
		return t.Title.Render("Logs") + "\n\n" + t.Muted.Render("No sites found.")
	}
	lines := []string{t.Title.Render("Logs") + t.Muted.Render("  pick a site (enter opens its live tail)"), ""}
	room := max(1, height-len(lines))
	off := max(0, min(ui.KeepVisible(0, v.cursor, room), len(v.sites)-room))
	for i := off; i < min(len(v.sites), off+room); i++ {
		line := ui.PadRight("  "+v.sites[i], width)
		if i == v.cursor {
			line = t.Selected.Render(line)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// renderTail draws the newest lines that fit, ending scroll lines above the newest one.
func (v *Logs) renderTail(width, height int) []string {
	t := v.ctx.Theme
	if len(v.entries) == 0 {
		msg := "No matching lines yet. New lines show up here as they are written."
		if v.follow == nil && !v.paused {
			msg = "Loading..."
		}
		return []string{t.Muted.Render(msg)}
	}
	end := len(v.entries) - min(v.scroll, len(v.entries)-1)
	start := max(0, end-height)
	out := make([]string, 0, height)
	for _, e := range v.entries[start:end] {
		out = append(out, ui.Truncate(v.entryLine(e, width), width))
	}
	if v.scroll > 0 {
		out[len(out)-1] = t.Muted.Render(fmt.Sprintf("-- %d newer lines below, G jumps to the latest --", v.scroll))
	}
	return out
}

// entryLine formats one log entry.
func (v *Logs) entryLine(e logs.Entry, width int) string {
	t := v.ctx.Theme
	if !e.Parsed {
		return t.Muted.Render(ui.Safe(e.Raw))
	}
	when := t.Muted.Render(e.Time.Local().Format("15:04:05"))
	if e.Kind == logs.Error {
		lvl := t.Warn
		switch e.Level {
		case "error", "crit", "alert", "emerg":
			lvl = t.Error
		}
		return fmt.Sprintf("%s %s %s", when, lvl.Render(ui.PadRight(strings.ToUpper(e.Level), 6)), ui.Safe(e.Message))
	}
	st := ui.ToneStyle(t, ui.ToneNormal)
	switch {
	case e.Status >= 500:
		st = t.Error
	case e.Status >= 400:
		st = t.Warn
	case e.Status >= 300:
		st = t.Accent
	case e.Status >= 200:
		st = t.OK
	}
	line := fmt.Sprintf("%s %s %s %s", when, st.Render(fmt.Sprint(e.Status)), ui.PadRight(ui.Safe(e.Method), 6), ui.Safe(e.Path))
	if e.Query != "" {
		line += t.Muted.Render("?" + ui.Safe(e.Query))
	}
	if ip := ui.PadRight(ui.Safe(e.RemoteAddr), 15); width > 70 {
		pad := max(0, width-ui.PlainWidth(line)-17)
		line += strings.Repeat(" ", pad) + "  " + t.Muted.Render(ip)
	}
	return line
}

// renderStats draws the aggregation, scrolled by stScroll.
func (v *Logs) renderStats(width, height int) []string {
	t := v.ctx.Theme
	if v.stLoading && v.st == nil {
		return []string{t.Muted.Render("Aggregating the access log...")}
	}
	s := v.st
	if s == nil {
		return []string{t.Muted.Render("No statistics yet. Press R to compute them.")}
	}
	var out []string
	section := func(title string) {
		out = append(out, "", t.Title.Render(title))
	}
	period := statsWindows[v.window].label
	if v.filter.Since > 0 || !v.filter.From.IsZero() {
		period = "filter"
	}
	out = append(out, fmt.Sprintf("Period %s  (%s to %s)", t.Accent.Render(period), s.From.Local().Format("01-02 15:04"), s.To.Local().Format("01-02 15:04")))
	if v.stLoading {
		out[0] += t.Muted.Render("  refreshing...")
	}
	bots := ""
	if s.Total > 0 {
		bots = fmt.Sprintf(" (%d%%)", s.Bots*100/s.Total)
	}
	out = append(out, fmt.Sprintf("Requests %s   Sent %s   Bots %d%s   Unparsed %d", t.Accent.Render(fmt.Sprint(s.Total)), ui.Bytes(s.BytesSent), s.Bots, bots, s.Unparsed))

	section("Status")
	barW := max(8, min(40, width-30))
	for _, row := range []struct {
		label string
		n     int
		style func(...string) string
	}{
		{"2xx", s.Status2xx, t.OK.Render}, {"3xx", s.Status3xx, t.Accent.Render},
		{"4xx", s.Status4xx, t.Warn.Render}, {"5xx", s.Status5xx, t.Error.Render},
	} {
		pct := 0
		if s.Total > 0 {
			pct = row.n * 100 / s.Total
		}
		out = append(out, fmt.Sprintf("  %s  %s %s", row.label, row.style(ui.PadRight(ui.Bar(row.n, s.Total, barW), barW)), t.Muted.Render(fmt.Sprintf("%d (%d%%)", row.n, pct))))
	}
	if len(s.ErrorLevels) > 0 {
		var parts []string
		for _, lvl := range []string{"emerg", "alert", "crit", "error", "warn", "notice", "info"} {
			if n := s.ErrorLevels[lvl]; n > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", lvl, n))
			}
		}
		out = append(out, "  "+t.Muted.Render("error log: "+strings.Join(parts, ", ")))
	}
	if s.P50RequestTime > 0 || s.AvgRequestTime > 0 {
		section("Latency")
		out = append(out, fmt.Sprintf("  avg %s   p50 %s   p95 %s   p99 %s", ms(s.AvgRequestTime), ms(s.P50RequestTime), ms(s.P95RequestTime), ms(s.P99RequestTime)))
	}
	if len(s.Series) > 0 {
		counts := make([]int, len(s.Series))
		for i, b := range s.Series {
			counts[i] = b.Count
		}
		section(fmt.Sprintf("Requests over time (%s per bar)", bucketText(time.Duration(s.BucketSeconds)*time.Second)))
		out = append(out, "  "+t.Accent.Render(logs.Sparkline(ui.Downsample(counts, max(10, width-4)))))
	}
	for _, g := range []struct {
		by    logs.GroupBy
		title string
	}{{logs.ByPath, "Top paths"}, {logs.ByIP, "Top IPs"}, {logs.ByUA, "Top user agents"}} {
		rows := s.Top[g.by]
		if len(rows) == 0 {
			continue
		}
		section(g.title)
		for _, c := range rows {
			out = append(out, ui.Truncate(fmt.Sprintf("  %7d  %5.1f%%  %s", c.Count, c.Percent, ui.Safe(c.Key)), width))
		}
	}
	if s.Truncated {
		out = append(out, "", t.Warn.Render("Note: the top lists are approximate (pruned to bound memory), so their counts may be too low."))
	}
	shown, off := ui.Window(out, v.stScroll, height)
	v.stScroll = off
	return shown
}

// ms formats seconds as milliseconds.
func ms(sec float64) string {
	return fmt.Sprintf("%.0fms", sec*1000)
}

// Keys implements ui.View.
func (v *Logs) Keys() []key.Binding {
	k := logsKeys
	switch {
	case v.form != nil:
		return nil
	case v.site == "":
		return []key.Binding{k.Up, k.Down, k.Open}
	case v.stats:
		return []key.Binding{k.Back, k.Tail, k.Window, k.Filter, k.Refresh, k.Up, k.Down}
	}
	return []key.Binding{k.Back, k.Pause, k.Filter, k.Clear, k.Kind, k.Stats, k.Bottom}
}

// Commands implements ui.View.
func (v *Logs) Commands() []ui.Command {
	return []ui.Command{
		{Title: "Logs: filter", Run: func() tea.Cmd {
			if v.site != "" {
				v.openForm()
			}
			return nil
		}},
		{Title: "Logs: show statistics", Run: func() tea.Cmd {
			if v.site == "" || v.stats {
				return nil
			}
			v.stats = true
			v.stopFollow()
			return v.load()
		}},
		{Title: "Logs: switch between access and error log", Run: func() tea.Cmd {
			if v.site == "" {
				return nil
			}
			return v.viewKey(tea.KeyPressMsg{Code: 't', Text: "t"})
		}},
	}
}

// Capturing implements ui.View: the filter form edits text.
func (v *Logs) Capturing() bool { return v.form != nil }

// bucketText formats a duration without the trailing zero units ("30m0s" -> "30m").
func bucketText(d time.Duration) string {
	return strings.NewReplacer("m0s", "m", "h0m", "h").Replace(d.String())
}
