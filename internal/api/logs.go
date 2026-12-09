package api

import (
	"context"
	"time"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/logs"
)

// registerLogs registers the logs area. Methods: log.read, log.stats, log.files. (Follow is CLI/TUI only.)
func registerLogs(r *Registry, a *app.App) {
	Register(r, "log.read", "Read the newest matching log entries of a site, oldest first.", Options{}, func(ctx context.Context, p LogReadParams) ([]logs.Entry, error) {
		if err := p.apply(&p.Query.Filter); err != nil {
			return nil, err
		}
		entries, err := a.Logs.Read(ctx, p.Site, p.Query)
		if entries == nil {
			entries = []logs.Entry{}
		}
		return entries, err
	})
	Register(r, "log.stats", "Aggregate a site's access log: totals, status classes, top lists, a time series and request time percentiles.", Options{}, func(ctx context.Context, p LogStatsParams) (*logs.Stats, error) {
		if err := p.apply(&p.StatsQuery.Filter); err != nil {
			return nil, err
		}
		return a.Logs.Stats(ctx, p.Site, p.StatsQuery)
	})
	Register(r, "log.files", "List a site's log files, optionally with rotated ones.", Options{}, func(ctx context.Context, p LogFilesParams) ([]logs.LogFile, error) {
		files, err := a.Logs.Files(ctx, p.Site, p.Kind, p.Rotated)
		if files == nil {
			files = []logs.LogFile{}
		}
		return files, err
	})
}

// LogTimes are the human friendly time bounds shared by the log methods.
type LogTimes struct {
	// Since and Until accept "1h", "2d", an RFC 3339 time or a date; they override filter.from and filter.to.
	Since string `json:"since,omitempty"`
	Until string `json:"until,omitempty"`
}

// apply parses Since and Until into the filter's bounds.
func (t LogTimes) apply(f *logs.Filter) error {
	now := time.Now()
	if t.Since != "" {
		from, err := logs.ParseWhen(t.Since, now)
		if err != nil {
			return err
		}
		f.From = from
	}
	if t.Until != "" {
		to, err := logs.ParseWhen(t.Until, now)
		if err != nil {
			return err
		}
		f.To = to
	}
	return nil
}

// LogReadParams are the params of log.read.
type LogReadParams struct {
	Site string `json:"site"`
	logs.Query
	LogTimes
}

// LogStatsParams are the params of log.stats.
type LogStatsParams struct {
	Site string `json:"site"`
	logs.StatsQuery
	LogTimes
}

// LogFilesParams are the params of log.files.
type LogFilesParams struct {
	Site    string    `json:"site"`
	Kind    logs.Kind `json:"kind"` // default access
	Rotated bool      `json:"rotated"`
}
