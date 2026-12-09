package logs

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/LucasionGS/webman/internal/apperr"
)

// CombinedFormat is nginx's built-in "combined" log_format.
const CombinedFormat = `$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent"`

// varKind says which typed Entry field a variable fills.
type varKind uint8

const (
	kindOther varKind = iota // only stored in Entry.Fields
	kindRemoteAddr
	kindRequest // "GET /path?x=1 HTTP/1.1"
	kindMethod
	kindURI  // path and query
	kindPath // path only
	kindArgs
	kindProtocol
	kindStatus
	kindBytes
	kindReferer
	kindUserAgent
	kindRequestTime
	kindTimeLocal
	kindTimeISO
	kindMsec
	kindHost
)

// varKinds maps nginx variable names to the Entry field they fill.
var varKinds = map[string]varKind{
	"remote_addr":     kindRemoteAddr,
	"request":         kindRequest,
	"request_method":  kindMethod,
	"request_uri":     kindURI,
	"uri":             kindPath,
	"document_uri":    kindPath,
	"args":            kindArgs,
	"query_string":    kindArgs,
	"server_protocol": kindProtocol,
	"status":          kindStatus,
	"body_bytes_sent": kindBytes,
	"bytes_sent":      kindBytes,
	"http_referer":    kindReferer,
	"http_user_agent": kindUserAgent,
	"request_time":    kindRequestTime,
	"time_local":      kindTimeLocal,
	"time_iso8601":    kindTimeISO,
	"msec":            kindMsec,
	"host":            kindHost,
	"http_host":       kindHost,
	"server_name":     kindHost,
}

// Format is a compiled nginx log_format.
//
// Example:
// log_format main '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent';
// 203.0.113.9 - - [09/Dec/2026:14:47:20 +0100] "GET /index.php?x=1 HTTP/1.1" 200 512
//
// A line is matched by walking the literal separators between the variables,
// so no regexp is involved. A variable's value ends at the next occurrence of
// the literal that follows it (a quote preceded by a backslash doesn't count,
// which covers `escape=json` as well as the default `\xHH` escaping).
type Format struct {
	Name string   // log_format name
	Spec string   // the format string with nginx's concatenated quoted parts joined
	Vars []string // variable names in order, without "$"

	lead  string    // literal before the first variable
	seps  []string  // seps[i] is the literal after Vars[i]; "" only for a trailing variable
	kinds []varKind // typed field of each variable
}

// HasRequestTime reports whether the format logs `$request_time`.
func (f *Format) HasRequestTime() bool {
	for _, k := range f.kinds {
		if k == kindRequestTime {
			return true
		}
	}
	return false
}

// CompileFormat compiles a log_format string. Unsupported constructs
// (escape=json is fine; variables adjacent with no separator) return an error.
func CompileFormat(name, spec string) (*Format, error) {
	spec = strings.TrimSpace(spec)
	// An `escape=...` parameter is accepted and ignored: both escape styles are decoded.
	if first, rest, ok := strings.Cut(spec, " "); ok && strings.HasPrefix(first, "escape=") {
		spec = strings.TrimSpace(rest)
	}
	f := &Format{Name: name, Spec: spec}
	var lit strings.Builder
	first := true
	for i := 0; i < len(spec); {
		c := spec[i]
		if c != '$' {
			lit.WriteByte(c)
			i++
			continue
		}
		j := i + 1
		braced := j < len(spec) && spec[j] == '{'
		if braced {
			j++
		}
		start := j
		for j < len(spec) && isVarChar(spec[j]) {
			j++
		}
		varName := spec[start:j]
		if braced {
			if j >= len(spec) || spec[j] != '}' {
				return nil, apperr.Failed("Invalid log_format %q: unterminated ${...} variable.", name)
			}
			j++
		}
		if varName == "" { // a lone "$" is literal text
			lit.WriteByte('$')
			i++
			continue
		}
		if first {
			f.lead = lit.String()
			first = false
		} else if lit.Len() == 0 {
			return nil, apperr.Failed("Unsupported log_format %q: $%s directly follows $%s with no separator.", name, varName, f.Vars[len(f.Vars)-1]).
				WithHint("Put a character between the variables, or use a format with separators such as spaces, quotes or brackets.")
		} else {
			f.seps = append(f.seps, lit.String())
		}
		lit.Reset()
		f.Vars = append(f.Vars, varName)
		f.kinds = append(f.kinds, varKinds[varName])
		i = j
	}
	if len(f.Vars) == 0 {
		return nil, apperr.Failed("Unsupported log_format %q: it contains no variables.", name)
	}
	f.seps = append(f.seps, lit.String()) // trailing literal; "" when the format ends with a variable
	return f, nil
}

func isVarChar(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// ParseAccess parses one access log line. Returns an Entry with Parsed=false when it doesn't match.
// Known variables fill the typed fields ($time_local/$time_iso8601, $request, $status, $body_bytes_sent/$bytes_sent, ...).
// Every captured variable is also available in Entry.Fields.
func (f *Format) ParseAccess(line string) Entry {
	return f.parse(line, true)
}

// parse is ParseAccess with the Fields map optional (aggregation doesn't need it).
func (f *Format) parse(line string, withFields bool) Entry {
	e := Entry{Kind: Access, Raw: line}
	rest := strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(rest, f.lead) {
		return e
	}
	rest = rest[len(f.lead):]

	var buf [24]string
	vals := buf[:0]
	last := len(f.Vars) - 1
	for i := range f.Vars {
		sep := f.seps[i]
		switch {
		case sep == "":
			vals = append(vals, rest)
			rest = ""
		case i == last: // the line must end with the trailing literal
			if !strings.HasSuffix(rest, sep) {
				return e
			}
			vals = append(vals, rest[:len(rest)-len(sep)])
			rest = ""
		default:
			idx := indexUnescaped(rest, sep)
			if idx < 0 {
				return e
			}
			vals = append(vals, rest[:idx])
			rest = rest[idx+len(sep):]
		}
	}

	if withFields {
		e.Fields = make(map[string]string, len(vals))
	}
	for i, raw := range vals {
		v := unescape(raw)
		if withFields {
			e.Fields[f.Vars[i]] = v
		}
		if v == "-" {
			v = ""
		}
		if !fillAccess(&e, f.kinds[i], v) {
			e.Fields = nil
			return Entry{Kind: Access, Raw: line}
		}
	}
	e.Parsed = true
	e.Bot = IsBot(e.UserAgent)
	return e
}

// fillAccess stores one variable value in its typed field. It returns false
// when a value that must be well formed (the time) is not.
func fillAccess(e *Entry, kind varKind, v string) bool {
	switch kind {
	case kindRemoteAddr:
		e.RemoteAddr = v
	case kindRequest:
		e.Method, e.Path, e.Query, e.Protocol = splitRequest(v)
	case kindMethod:
		e.Method = v
	case kindURI:
		e.Path, e.Query, _ = strings.Cut(v, "?")
	case kindPath:
		e.Path = v
	case kindArgs:
		if e.Query == "" {
			e.Query = v
		}
	case kindProtocol:
		if e.Protocol == "" {
			e.Protocol = v
		}
	case kindStatus:
		e.Status, _ = strconv.Atoi(v)
	case kindBytes:
		e.BytesSent, _ = strconv.ParseInt(v, 10, 64)
	case kindReferer:
		e.Referer = v
	case kindUserAgent:
		e.UserAgent = v
	case kindRequestTime:
		e.RequestTime, _ = strconv.ParseFloat(v, 64)
	case kindTimeLocal:
		t, err := time.Parse("02/Jan/2006:15:04:05 -0700", v)
		if err != nil {
			return false
		}
		e.Time = t
	case kindTimeISO:
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return false
		}
		e.Time = t
	case kindMsec:
		secs, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return false
		}
		e.Time = time.Unix(int64(secs), int64((secs-float64(int64(secs)))*1e9))
	case kindHost:
		if e.Host == "" {
			e.Host = v
		}
	}
	return true
}

// splitRequest splits a request line ("GET /a?b=1 HTTP/1.1") into its parts.
// Anything that doesn't look like one (a bare "-" or garbage) becomes the path.
func splitRequest(req string) (method, path, query, proto string) {
	first := strings.IndexByte(req, ' ')
	if first < 0 {
		path, query, _ = strings.Cut(req, "?")
		return
	}
	method = req[:first]
	uri := req[first+1:]
	if last := strings.LastIndexByte(uri, ' '); last >= 0 && strings.HasPrefix(uri[last+1:], "HTTP/") {
		proto = uri[last+1:]
		uri = uri[:last]
	}
	path, query, _ = strings.Cut(uri, "?")
	return
}

// indexUnescaped is strings.Index that skips a separator starting with a
// quote when that quote is backslash-escaped.
func indexUnescaped(s, sep string) int {
	off := 0
	for {
		i := strings.Index(s[off:], sep)
		if i < 0 {
			return -1
		}
		i += off
		if sep[0] != '"' || !escapedAt(s, i) {
			return i
		}
		off = i + 1
	}
}

// escapedAt reports whether the byte at i is preceded by an odd number of backslashes.
func escapedAt(s string, i int) bool {
	n := 0
	for j := i - 1; j >= 0 && s[j] == '\\'; j-- {
		n++
	}
	return n%2 == 1
}

// unescape decodes nginx's default `\xHH` escapes and the JSON escapes of `escape=json`.
func unescape(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			b.WriteByte(c)
			continue
		}
		switch n := s[i+1]; n {
		case 'x':
			if i+3 < len(s) {
				if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
					b.WriteByte(byte(v))
					i += 3
					continue
				}
			}
			b.WriteByte(c)
		case 'u':
			if r, size := decodeU(s[i:]); size > 0 {
				b.WriteRune(r)
				i += size - 1
				continue
			}
			b.WriteByte(c)
		case '"', '\\', '/':
			b.WriteByte(n)
			i++
		case 'b':
			b.WriteByte('\b')
			i++
		case 'f':
			b.WriteByte('\f')
			i++
		case 'n':
			b.WriteByte('\n')
			i++
		case 'r':
			b.WriteByte('\r')
			i++
		case 't':
			b.WriteByte('\t')
			i++
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// decodeU decodes a `\uXXXX` escape (and a following low surrogate) at the start of s.
func decodeU(s string) (rune, int) {
	if len(s) < 6 {
		return 0, 0
	}
	v, err := strconv.ParseUint(s[2:6], 16, 16)
	if err != nil {
		return 0, 0
	}
	r := rune(v)
	if utf16.IsSurrogate(r) && len(s) >= 12 && s[6] == '\\' && s[7] == 'u' {
		if v2, err := strconv.ParseUint(s[8:12], 16, 16); err == nil {
			if dec := utf16.DecodeRune(r, rune(v2)); dec != utf8.RuneError {
				return dec, 12
			}
		}
	}
	return r, 6
}

// errorLinePattern matches the fixed part of an nginx error log line.
//
// Example:
// 2026/12/09 14:47:20 [error] 1234#1234: *56 open() "/var/www/x/favicon.ico" failed (2: No such file or directory), client: 203.0.113.9, server: x, request: "GET /favicon.ico HTTP/1.1"
var errorLinePattern = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}) \[(\w+)\] (\d+)#(\d+): (?:\*(\d+) )?(.*)$`)

// errorContextKeys are the ", key: value" trailers nginx appends to error messages.
var errorContextKeys = []string{", client: ", ", server: ", ", request: \"", ", subrequest: \"", ", upstream: \"", ", host: \"", ", referrer: \""}

// ParseError parses one nginx error log line.
//
// Example:
// 2026/12/09 14:47:20 [error] 1234#1234: *56 open() "/var/www/x/favicon.ico" failed (2: No such file or directory), client: 203.0.113.9, server: x, request: "GET /favicon.ico HTTP/1.1"
func ParseError(line string) Entry {
	e := Entry{Kind: Error, Raw: line}
	line = strings.TrimRight(line, "\r\n")
	m := errorLinePattern.FindStringSubmatch(line)
	if m == nil {
		return e
	}
	t, err := time.ParseInLocation("2006/01/02 15:04:05", m[1], time.Local)
	if err != nil {
		return e
	}
	e.Time = t
	e.Level = strings.ToLower(m[2])
	e.Fields = map[string]string{"pid": m[3], "tid": m[4]}
	if m[5] != "" {
		e.Fields["cid"] = m[5]
	}
	body := m[6]

	// The message ends where the first context trailer starts.
	cut := -1
	for _, key := range errorContextKeys {
		if i := strings.Index(body, key); i >= 0 && (cut < 0 || i < cut) {
			cut = i
		}
	}
	if cut < 0 {
		e.Message = body
		e.Parsed = true
		return e
	}
	e.Message = body[:cut]
	rest := body[cut:]
	for strings.HasPrefix(rest, ", ") {
		key, after, ok := strings.Cut(rest[2:], ": ")
		if !ok {
			break
		}
		var val string
		if strings.HasPrefix(after, `"`) {
			end := closingQuote(after[1:])
			if end < 0 {
				val, rest = after[1:], ""
			} else {
				val, rest = after[1:1+end], after[1+end+1:]
			}
		} else if i := strings.Index(after, ", "); i >= 0 {
			val, rest = after[:i], after[i:]
		} else {
			val, rest = after, ""
		}
		switch key {
		case "client":
			e.Client = val
		case "server":
			e.Host = val
		case "request":
			e.Request = val
			e.Method, e.Path, e.Query, e.Protocol = splitRequest(val)
		case "referrer":
			e.Referer = val
		default: // upstream, host, subrequest
			e.Fields[key] = val
		}
	}
	e.Parsed = true
	return e
}

// closingQuote returns the index of the first unescaped quote that ends a
// value (followed by ", " or the end of the line), or -1.
func closingQuote(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '"' && !escapedAt(s, i) && (i+1 == len(s) || strings.HasPrefix(s[i+1:], ", ")) {
			return i
		}
	}
	return -1
}

// botKeywords are lower-case fragments of crawler, scanner and tool user agents.
var botKeywords = []string{
	"bot", "crawl", "spider", "slurp", "scrap", "fetch", "monitor", "uptime", "pingdom", "preview",
	"curl", "wget", "httpie", "python-requests", "python-urllib", "aiohttp", "go-http-client", "okhttp",
	"java/", "libwww", "httpclient", "node-fetch", "axios", "headless", "phantomjs", "lighthouse",
	"zgrab", "masscan", "nmap", "nikto", "sqlmap", "censys", "semrush", "ahrefs", "mj12", "dotbot",
	"+http", "facebookexternalhit", "feedparser",
}

// IsBot reports whether a user agent looks like a crawler or tool.
func IsBot(userAgent string) bool {
	if userAgent == "" {
		return false
	}
	ua := strings.ToLower(userAgent)
	for _, k := range botKeywords {
		if strings.Contains(ua, k) {
			return true
		}
	}
	return false
}

// String describes the format for error messages.
func (f *Format) String() string {
	return fmt.Sprintf("%s: %s", f.Name, f.Spec)
}
