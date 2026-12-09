// Package logs locates, reads, follows, filters and aggregates per-site
// access and error logs. Access lines are parsed by compiling the site's
// nginx `log_format` into a matcher (Format); error lines use nginx's fixed
// error log format.
//
// logs imports webserver (Site, LogFormats), priv (reads), config and apperr.
package logs

import (
	"context"
	"time"

	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/webserver"
)

// Kind is the log kind.
type Kind string

const (
	Access Kind = "access"
	Error  Kind = "error"
)

// Entry is one parsed log line. Access-only and error-only fields are empty for the other kind.
type Entry struct {
	Kind Kind      `json:"kind"`
	Time time.Time `json:"time"`
	File string    `json:"file"` // log file it came from
	Raw  string    `json:"raw"`  // the original line

	// Access
	RemoteAddr  string            `json:"remote_addr,omitempty"`
	Method      string            `json:"method,omitempty"`
	Path        string            `json:"path,omitempty"` // request URI without the query string
	Query       string            `json:"query,omitempty"`
	Protocol    string            `json:"protocol,omitempty"`
	Status      int               `json:"status,omitempty"`
	BytesSent   int64             `json:"bytes_sent,omitempty"`
	Referer     string            `json:"referer,omitempty"`
	UserAgent   string            `json:"user_agent,omitempty"`
	RequestTime float64           `json:"request_time,omitempty"` // seconds; 0 when the format has no $request_time
	Host        string            `json:"host,omitempty"`
	Bot         bool              `json:"bot"`              // user agent matched the bot list
	Fields      map[string]string `json:"fields,omitempty"` // every captured $variable by name, without "$"

	// Error
	Level   string `json:"level,omitempty"`   // e.g. "error", "warn", "crit"
	Message string `json:"message,omitempty"` // text after "*cid "
	Client  string `json:"client,omitempty"`  // ", client: x" part
	Request string `json:"request,omitempty"` // ", request: "..."" part

	Parsed bool `json:"parsed"` // false when the line didn't match the format (only Raw/File/Kind set)
}

// Filter selects entries. Zero values match everything.
type Filter struct {
	Status    []string      `json:"status,omitempty"` // "404", "5xx", "4xx", "!200"; any match
	Since     time.Duration `json:"since,omitempty"`  // relative to now; 0 = no limit (e.g. 1h)
	From      time.Time     `json:"from,omitempty"`   // absolute lower bound (wins over Since)
	To        time.Time     `json:"to,omitempty"`     // absolute upper bound
	IP        []string      `json:"ip,omitempty"`     // exact IPs or CIDRs
	Path      string        `json:"path,omitempty"`   // regexp on Path
	Method    []string      `json:"method,omitempty"`
	UserAgent string        `json:"user_agent,omitempty"` // regexp on UserAgent
	Bots      *bool         `json:"bots,omitempty"`       // nil = both, true = only bots, false = no bots
	Level     []string      `json:"level,omitempty"`      // error log levels
	Grep      string        `json:"grep,omitempty"`       // substring on Raw
}

// Compiled is a Filter with its regexps compiled.
type Compiled struct {
	// TODO(builder): fields
}

// Compile validates and compiles f. Bad regexps or statuses are apperr.BadArgs.
func (f Filter) Compile() (*Compiled, error) {
	// TODO(builder)
	panic("not implemented")
}

// Match reports whether e passes the filter.
func (c *Compiled) Match(e *Entry) bool {
	// TODO(builder)
	panic("not implemented")
}

// Query is a read request.
type Query struct {
	Kind    Kind   `json:"kind"` // default Access
	Filter  Filter `json:"filter"`
	Limit   int    `json:"limit"`   // newest N matching entries; 0 = 100; -1 = all
	Rotated bool   `json:"rotated"` // also read .1 and .N.gz files (newest first)
}

// GroupBy is a stats dimension.
type GroupBy string

const (
	ByPath   GroupBy = "path"
	ByIP     GroupBy = "ip"
	ByStatus GroupBy = "status"
	ByUA     GroupBy = "ua"
	ByMethod GroupBy = "method"
)

// StatsQuery is a stats request.
type StatsQuery struct {
	Filter  Filter        `json:"filter"`
	By      []GroupBy     `json:"by"`     // dimensions to compute; empty = all
	Top     int           `json:"top"`    // entries per dimension; 0 = 10
	Bucket  time.Duration `json:"bucket"` // time series bucket; 0 = auto (~60 buckets)
	Rotated bool          `json:"rotated"`
}

// Stats is an access log aggregation.
type Stats struct {
	Site      string    `json:"site"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Total     int       `json:"total"`
	Unparsed  int       `json:"unparsed"`
	BytesSent int64     `json:"bytes_sent"`
	Status2xx int       `json:"status_2xx"`
	Status3xx int       `json:"status_3xx"`
	Status4xx int       `json:"status_4xx"`
	Status5xx int       `json:"status_5xx"`
	Bots      int       `json:"bots"`

	AvgRequestTime float64 `json:"avg_request_time"` // seconds; 0 when unavailable
	P95RequestTime float64 `json:"p95_request_time"`

	Top    map[GroupBy][]Count `json:"top"`
	Series []Bucket            `json:"series"`
}

// Count is one row of a top-N list.
type Count struct {
	Key     string  `json:"key"`
	Count   int     `json:"count"`
	Percent float64 `json:"percent"` // of Total
}

// Bucket is one time series point.
type Bucket struct {
	Start     time.Time `json:"start"`
	Count     int       `json:"count"`
	Status5xx int       `json:"status_5xx"`
}

// LogFile is a located log file.
type LogFile struct {
	Path    string    `json:"path"`
	Kind    Kind      `json:"kind"`
	Format  string    `json:"format,omitempty"` // log_format name
	Rotated bool      `json:"rotated"`          // .1 / .N.gz
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
}

// Service is the logs API.
type Service struct {
	server webserver.Server
	exec   priv.Executor
}

// NewService creates the logs service.
func NewService(server webserver.Server, exec priv.Executor) *Service {
	return &Service{server: server, exec: exec}
}

// Files locates a site's logs from its access_log/error_log directives
// (falling back to the server defaults), plus rotated siblings when rotated is true.
func (s *Service) Files(ctx context.Context, site string, kind Kind, rotated bool) ([]LogFile, error) {
	// TODO(builder)
	panic("not implemented")
}

// Read returns the newest q.Limit matching entries in chronological order.
// Reads backwards from the end of the current file when no time filter needs older files.
func (s *Service) Read(ctx context.Context, site string, q Query) ([]Entry, error) {
	// TODO(builder)
	panic("not implemented")
}

// Follow streams new matching entries to fn until ctx is cancelled or fn
// returns an error. Only called when the user asked (`-f`, TUI live tail).
func (s *Service) Follow(ctx context.Context, site string, q Query, fn func(Entry) error) error {
	// TODO(builder)
	panic("not implemented")
}

// Stats aggregates access log entries.
func (s *Service) Stats(ctx context.Context, site string, q StatsQuery) (*Stats, error) {
	// TODO(builder)
	panic("not implemented")
}
