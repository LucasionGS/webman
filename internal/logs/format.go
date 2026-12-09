package logs

// CombinedFormat is nginx's built-in "combined" log_format.
const CombinedFormat = `$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent"`

// Format is a compiled nginx log_format.
//
// Example:
// log_format main '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent';
// 203.0.113.9 - - [09/Dec/2026:14:47:20 +0100] "GET /index.php?x=1 HTTP/1.1" 200 512
type Format struct {
	Name string   // log_format name
	Spec string   // the format string with nginx's concatenated quoted parts joined
	Vars []string // variable names in order, without "$"
	// TODO(builder): compiled matcher (literal separators between variables; no regexp needed).
}

// CompileFormat compiles a log_format string. Unsupported constructs
// (escape=json is fine; variables adjacent with no separator) return an error.
func CompileFormat(name, spec string) (*Format, error) {
	// TODO(builder)
	panic("not implemented")
}

// ParseAccess parses one access log line. Returns an Entry with Parsed=false when it doesn't match.
// Known variables fill the typed fields ($time_local/$time_iso8601, $request, $status, $body_bytes_sent/$bytes_sent, ...).
func (f *Format) ParseAccess(line string) Entry {
	// TODO(builder)
	panic("not implemented")
}

// ParseError parses one nginx error log line.
//
// Example:
// 2026/12/09 14:47:20 [error] 1234#1234: *56 open() "/var/www/x/favicon.ico" failed (2: No such file or directory), client: 203.0.113.9, server: x, request: "GET /favicon.ico HTTP/1.1"
func ParseError(line string) Entry {
	// TODO(builder)
	panic("not implemented")
}

// IsBot reports whether a user agent looks like a crawler or tool.
func IsBot(userAgent string) bool {
	// TODO(builder): small keyword list (bot, crawl, spider, curl, wget, python-requests, ...).
	panic("not implemented")
}
