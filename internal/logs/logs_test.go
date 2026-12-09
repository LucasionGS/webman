package logs

import (
	"strings"
	"testing"
	"time"
)

func TestCompileFormatErrors(t *testing.T) {
	tests := []struct{ name, spec string }{
		{"empty", ""},
		{"no variables", "just text"},
		{"adjacent variables", "$remote_addr$status"},
		{"unterminated brace", "${remote_addr"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := CompileFormat("x", tt.spec); err == nil {
				t.Fatalf("CompileFormat(%q) succeeded, want an error", tt.spec)
			}
		})
	}
}

func TestParseAccess(t *testing.T) {
	const custom = `$remote_addr [$time_iso8601] "$request" $status $body_bytes_sent $request_time "$upstream_response_time" "$http_user_agent" "$host"`
	const jsonFormat = `escape=json {"time":"$time_iso8601","ip":"$remote_addr","req":"$request","status":$status,"ua":"$http_user_agent","rt":$request_time}`

	tests := []struct {
		name  string
		spec  string
		line  string
		check func(t *testing.T, e Entry)
	}{
		{
			name: "combined",
			spec: CombinedFormat,
			line: `203.0.113.9 - alice [09/Dec/2026:14:47:20 +0100] "GET /index.php?x=1&y=2 HTTP/1.1" 200 512 "https://example.com/a" "Mozilla/5.0 (X11; Linux x86_64) Firefox/120.0"`,
			check: func(t *testing.T, e Entry) {
				eq(t, "remote", e.RemoteAddr, "203.0.113.9")
				eq(t, "method", e.Method, "GET")
				eq(t, "path", e.Path, "/index.php")
				eq(t, "query", e.Query, "x=1&y=2")
				eq(t, "proto", e.Protocol, "HTTP/1.1")
				eq(t, "status", e.Status, 200)
				eq(t, "bytes", e.BytesSent, int64(512))
				eq(t, "referer", e.Referer, "https://example.com/a")
				eq(t, "ua", e.UserAgent, "Mozilla/5.0 (X11; Linux x86_64) Firefox/120.0")
				eq(t, "user", e.Fields["remote_user"], "alice")
				eq(t, "bot", e.Bot, false)
				want := time.Date(2026, 12, 9, 13, 47, 20, 0, time.UTC)
				if !e.Time.Equal(want) {
					t.Errorf("time = %v, want %v", e.Time, want)
				}
			},
		},
		{
			name: "combined dashes and bot",
			spec: CombinedFormat,
			line: `10.0.0.1 - - [09/Dec/2026:14:47:20 +0000] "GET /robots.txt HTTP/1.1" 404 153 "-" "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"`,
			check: func(t *testing.T, e Entry) {
				eq(t, "referer", e.Referer, "")
				eq(t, "status", e.Status, 404)
				eq(t, "bot", e.Bot, true)
			},
		},
		{
			name: "quoted fields with spaces and escaped quotes",
			spec: CombinedFormat,
			line: `10.0.0.1 - - [09/Dec/2026:14:47:20 +0000] "GET /a%20b HTTP/1.1" 200 5 "-" "Agent \x22quoted\x22 with spaces \x5C end"`,
			check: func(t *testing.T, e Entry) {
				eq(t, "ua", e.UserAgent, `Agent "quoted" with spaces \ end`)
				eq(t, "status", e.Status, 200)
			},
		},
		{
			name: "custom with request_time and upstream",
			spec: custom,
			line: `192.0.2.7 [2026-12-09T14:47:20+01:00] "POST /api/login HTTP/2.0" 502 166 0.250 "0.100, 0.150" "curl/8.5.0" "example.com"`,
			check: func(t *testing.T, e Entry) {
				eq(t, "method", e.Method, "POST")
				eq(t, "path", e.Path, "/api/login")
				eq(t, "status", e.Status, 502)
				eq(t, "rt", e.RequestTime, 0.25)
				eq(t, "upstream", e.Fields["upstream_response_time"], "0.100, 0.150")
				eq(t, "host", e.Host, "example.com")
				eq(t, "bot", e.Bot, true)
				want := time.Date(2026, 12, 9, 13, 47, 20, 0, time.UTC)
				if !e.Time.Equal(want) {
					t.Errorf("time = %v, want %v", e.Time, want)
				}
			},
		},
		{
			name: "escape=json",
			spec: jsonFormat,
			line: `{"time":"2026-12-09T14:47:20+00:00","ip":"2001:db8::1","req":"GET /q?s=\"x\" HTTP/1.1","status":301,"ua":"My \"Agent\" \\ café","rt":0.003}`,
			check: func(t *testing.T, e Entry) {
				eq(t, "ip", e.RemoteAddr, "2001:db8::1")
				eq(t, "path", e.Path, "/q")
				eq(t, "query", e.Query, `s="x"`)
				eq(t, "status", e.Status, 301)
				eq(t, "ua", e.UserAgent, `My "Agent" \ café`)
				eq(t, "rt", e.RequestTime, 0.003)
			},
		},
		{
			name: "no match",
			spec: CombinedFormat,
			line: `this is not an access log line`,
			check: func(t *testing.T, e Entry) {
				eq(t, "parsed", e.Parsed, false)
				eq(t, "raw", e.Raw, `this is not an access log line`)
			},
		},
		{
			name:  "bad time is not a match",
			spec:  CombinedFormat,
			line:  `10.0.0.1 - - [yesterday] "GET / HTTP/1.1" 200 5 "-" "x"`,
			check: func(t *testing.T, e Entry) { eq(t, "parsed", e.Parsed, false) },
		},
		{
			name: "garbage request",
			spec: CombinedFormat,
			line: `10.0.0.1 - - [09/Dec/2026:14:47:20 +0000] "\x16\x03\x01" 400 150 "-" "-"`,
			check: func(t *testing.T, e Entry) {
				eq(t, "parsed", e.Parsed, true)
				eq(t, "status", e.Status, 400)
				eq(t, "method", e.Method, "")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := CompileFormat("test", tt.spec)
			if err != nil {
				t.Fatal(err)
			}
			e := f.ParseAccess(tt.line)
			if tt.name != "no match" && tt.name != "bad time is not a match" && !e.Parsed {
				t.Fatalf("line did not parse: %s", tt.line)
			}
			tt.check(t, e)
		})
	}
}

func TestParseError(t *testing.T) {
	tests := []struct {
		name  string
		line  string
		check func(t *testing.T, e Entry)
	}{
		{
			name: "file missing with context",
			line: `2026/12/09 14:47:20 [error] 1234#1235: *56 open() "/var/www/x/favicon.ico" failed (2: No such file or directory), client: 203.0.113.9, server: x.test, request: "GET /favicon.ico HTTP/1.1", host: "x.test", referrer: "https://x.test/"`,
			check: func(t *testing.T, e Entry) {
				eq(t, "level", e.Level, "error")
				eq(t, "message", e.Message, `open() "/var/www/x/favicon.ico" failed (2: No such file or directory)`)
				eq(t, "client", e.Client, "203.0.113.9")
				eq(t, "server", e.Host, "x.test")
				eq(t, "request", e.Request, "GET /favicon.ico HTTP/1.1")
				eq(t, "path", e.Path, "/favicon.ico")
				eq(t, "referer", e.Referer, "https://x.test/")
				eq(t, "pid", e.Fields["pid"], "1234")
				eq(t, "tid", e.Fields["tid"], "1235")
				eq(t, "cid", e.Fields["cid"], "56")
				want := time.Date(2026, 12, 9, 14, 47, 20, 0, time.Local)
				if !e.Time.Equal(want) {
					t.Errorf("time = %v, want %v", e.Time, want)
				}
			},
		},
		{
			name: "upstream refused",
			line: `2026/12/09 14:47:21 [error] 7#7: *3 connect() failed (111: Connection refused) while connecting to upstream, client: 10.0.0.2, server: _, request: "GET /api HTTP/1.1", upstream: "http://127.0.0.1:9/api", host: "localhost"`,
			check: func(t *testing.T, e Entry) {
				eq(t, "message", e.Message, "connect() failed (111: Connection refused) while connecting to upstream")
				eq(t, "upstream", e.Fields["upstream"], "http://127.0.0.1:9/api")
				eq(t, "host", e.Fields["host"], "localhost")
				eq(t, "server", e.Host, "_")
			},
		},
		{
			name: "notice without connection",
			line: `2026/12/09 14:00:00 [notice] 1#1: signal process started`,
			check: func(t *testing.T, e Entry) {
				eq(t, "level", e.Level, "notice")
				eq(t, "message", e.Message, "signal process started")
				eq(t, "client", e.Client, "")
			},
		},
		{
			name: "warn with comma in the message",
			line: `2026/12/09 14:00:00 [warn] 8#8: *1 an upstream response is buffered to a temporary file /var/cache/nginx/1, size: 5, client: 1.2.3.4, server: s`,
			check: func(t *testing.T, e Entry) {
				eq(t, "level", e.Level, "warn")
				eq(t, "client", e.Client, "1.2.3.4")
				if !strings.HasSuffix(e.Message, "/var/cache/nginx/1, size: 5") {
					t.Errorf("message = %q", e.Message)
				}
			},
		},
		{
			name:  "garbage",
			line:  `    at some stack trace line`,
			check: func(t *testing.T, e Entry) { eq(t, "parsed", e.Parsed, false) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := ParseError(tt.line)
			if tt.name != "garbage" && !e.Parsed {
				t.Fatalf("line did not parse: %s", tt.line)
			}
			tt.check(t, e)
		})
	}
}

func TestIsBot(t *testing.T) {
	tests := map[string]bool{
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/120 Safari/537.36": false,
		"Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)":     true,
		"curl/8.5.0":           true,
		"python-requests/2.31": true,
		"Go-http-client/1.1":   true,
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) Mobile/15E148": false,
		"": false,
	}
	for ua, want := range tests {
		if got := IsBot(ua); got != want {
			t.Errorf("IsBot(%q) = %v, want %v", ua, got, want)
		}
	}
}

func TestFilter(t *testing.T) {
	yes, no := true, false
	now := time.Now()
	get := func(status int, path, ip, method, ua string, age time.Duration) *Entry {
		return &Entry{Kind: Access, Parsed: true, Raw: "GET " + path, Status: status, Path: path, RemoteAddr: ip, Method: method,
			UserAgent: ua, Bot: IsBot(ua), Time: now.Add(-age)}
	}
	base := get(404, "/api/users", "10.1.2.3", "GET", "Mozilla/5.0", 5*time.Minute)

	tests := []struct {
		name   string
		filter Filter
		entry  *Entry
		want   bool
	}{
		{"empty", Filter{}, base, true},
		{"status exact", Filter{Status: []string{"404"}}, base, true},
		{"status other", Filter{Status: []string{"200"}}, base, false},
		{"status class", Filter{Status: []string{"4xx"}}, base, true},
		{"status class miss", Filter{Status: []string{"5xx"}}, base, false},
		{"status list", Filter{Status: []string{"5xx,404"}}, base, true},
		{"status negation", Filter{Status: []string{"!404"}}, base, false},
		{"status negation pass", Filter{Status: []string{"!200"}}, base, true},
		{"status range", Filter{Status: []string{"400-403"}}, base, false},
		{"since inside", Filter{Since: time.Hour}, base, true},
		{"since outside", Filter{Since: time.Minute}, base, false},
		{"until before entry", Filter{To: now.Add(-time.Hour)}, base, false},
		{"from after entry", Filter{From: now.Add(-time.Minute)}, base, false},
		{"ip exact", Filter{IP: []string{"10.1.2.3"}}, base, true},
		{"ip cidr", Filter{IP: []string{"10.0.0.0/8"}}, base, true},
		{"ip cidr miss", Filter{IP: []string{"192.168.0.0/16", "172.16.0.1"}}, base, false},
		{"method", Filter{Method: []string{"post", "get"}}, base, true},
		{"method miss", Filter{Method: []string{"POST"}}, base, false},
		{"path regex", Filter{Path: `^/api`}, base, true},
		{"path regex miss", Filter{Path: `^/admin`}, base, false},
		{"ua regex", Filter{UserAgent: "Moz"}, base, true},
		{"grep hit", Filter{Grep: "/api/"}, base, true},
		{"grep miss", Filter{Grep: "nope"}, base, false},
		{"bots only", Filter{Bots: &yes}, base, false},
		{"no bots", Filter{Bots: &no}, base, true},
		{"bots only on a bot", Filter{Bots: &yes}, get(200, "/", "1.1.1.1", "GET", "curl/8", 0), true},
		{"unparsed passes grep only", Filter{Grep: "x"}, &Entry{Raw: "x junk"}, true},
		{"unparsed fails status", Filter{Status: []string{"4xx"}}, &Entry{Raw: "junk"}, false},
		{"error level", Filter{Level: []string{"error", "crit"}}, &Entry{Kind: Error, Parsed: true, Level: "crit"}, true},
		{"error level miss", Filter{Level: []string{"error"}}, &Entry{Kind: Error, Parsed: true, Level: "warn"}, false},
		{"error client ip", Filter{IP: []string{"10.0.0.0/8"}}, &Entry{Kind: Error, Parsed: true, Client: "10.9.9.9"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := tt.filter.Compile()
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Match(tt.entry); got != tt.want {
				t.Errorf("Match = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFilterCompileErrors(t *testing.T) {
	tests := []Filter{
		{Status: []string{"6xx"}},
		{Status: []string{"abc"}},
		{IP: []string{"not-an-ip"}},
		{Path: "(unclosed"},
		{UserAgent: "[bad"},
	}
	for _, f := range tests {
		if _, err := f.Compile(); err == nil {
			t.Errorf("Compile(%+v) succeeded, want an error", f)
		}
	}
}

func TestParseWhen(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		in   string
		want time.Time
		bad  bool
	}{
		{"", time.Time{}, false},
		{"now", now, false},
		{"1h", now.Add(-time.Hour), false},
		{"90m", now.Add(-90 * time.Minute), false},
		{"2d", now.Add(-48 * time.Hour), false},
		{"1d12h", now.Add(-36 * time.Hour), false},
		{"1w", now.Add(-7 * 24 * time.Hour), false},
		{"2026-12-01T10:00:00Z", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), false},
		{"2026-12-01", time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local), false},
		{"yesterday", time.Time{}, true},
		{"5x", time.Time{}, true},
	}
	for _, tt := range tests {
		got, err := ParseWhen(tt.in, now)
		if (err != nil) != tt.bad {
			t.Errorf("ParseWhen(%q) error = %v, want error %v", tt.in, err, tt.bad)
			continue
		}
		if !tt.bad && !got.Equal(tt.want) {
			t.Errorf("ParseWhen(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestPercentile(t *testing.T) {
	ten := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	tests := []struct {
		name   string
		sorted []float64
		p      float64
		want   float64
	}{
		{"empty", nil, 50, 0},
		{"single", []float64{7}, 99, 7},
		{"p50 of ten", ten, 50, 5},
		{"p95 of ten", ten, 95, 10},
		{"p99 of ten", ten, 99, 10},
		{"p0", ten, 0, 1},
		{"p100", ten, 100, 10},
	}
	for _, tt := range tests {
		if got := Percentile(tt.sorted, tt.p); got != tt.want {
			t.Errorf("%s: Percentile(p=%v) = %v, want %v", tt.name, tt.p, got, tt.want)
		}
	}
}

func TestAutoBucket(t *testing.T) {
	tests := []struct {
		span time.Duration
		want time.Duration
	}{
		{0, time.Minute},
		{30 * time.Minute, time.Minute},
		{time.Hour, time.Minute},
		{2 * time.Hour, 5 * time.Minute},
		{24 * time.Hour, 30 * time.Minute},
		{7 * 24 * time.Hour, 3 * time.Hour},
		{365 * 24 * time.Hour, 7 * 24 * time.Hour},
	}
	for _, tt := range tests {
		if got := AutoBucket(tt.span); got != tt.want {
			t.Errorf("AutoBucket(%v) = %v, want %v", tt.span, got, tt.want)
		}
	}
}

func TestBuildSeries(t *testing.T) {
	base := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	min := func(m int) int64 { return base.Add(time.Duration(m)*time.Minute).Unix() / 60 }
	counts := map[int64]bucketCount{
		min(0):  {n: 2},
		min(3):  {n: 1, e5: 1},
		min(6):  {n: 4, e5: 2},
		min(14): {n: 1},
	}
	series := buildSeries(counts, 60, base, base.Add(14*time.Minute), 5*time.Minute)
	want := []Bucket{{Count: 3, Status5xx: 1}, {Count: 4, Status5xx: 2}, {Count: 1}}
	if len(series) != len(want) {
		t.Fatalf("got %d buckets, want %d: %+v", len(series), len(want), series)
	}
	for i, w := range want {
		if series[i].Count != w.Count || series[i].Status5xx != w.Status5xx {
			t.Errorf("bucket %d = %+v, want count %d 5xx %d", i, series[i], w.Count, w.Status5xx)
		}
	}
	if !series[1].Start.Equal(series[0].Start.Add(5 * time.Minute)) {
		t.Errorf("buckets are not contiguous: %v then %v", series[0].Start, series[1].Start)
	}
}

func TestCounterPrunes(t *testing.T) {
	c := &counter{counts: map[string]int{}}
	for i := 0; i < topMaxKeys+10; i++ {
		c.add("rare-" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + time.Duration(i).String())
	}
	for i := 0; i < 5; i++ {
		c.add("hot")
		c.add("hot")
	}
	if len(c.counts) > topMaxKeys {
		t.Fatalf("counter holds %d keys, want at most %d", len(c.counts), topMaxKeys)
	}
	if !c.pruned {
		t.Errorf("counter should report that it pruned")
	}
	top := c.top(1, 100)
	if len(top) != 1 || top[0].Key != "hot" || top[0].Count != 10 {
		t.Errorf("top = %+v, want hot x10", top)
	}
}

func TestSparkline(t *testing.T) {
	if got := Sparkline([]int{0, 1, 4, 8}); got != "▁▂▅█" {
		t.Errorf("Sparkline = %q, want ▁▂▅█", got)
	}
	if got := Sparkline(nil); got != "" {
		t.Errorf("Sparkline(nil) = %q", got)
	}
}

func eq[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %#v, want %#v", what, got, want)
	}
}
