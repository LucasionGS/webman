package logs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/webserver"
)

// source is one readable log of a site: the current file plus the format that parses it.
type source struct {
	kind   Kind
	file   LogFile
	format *Format // nil for error logs
}

// accessOffPattern finds a disabled access log in a site's config.
var accessOffPattern = regexp.MustCompile(`(?m)^[^#\n]*\baccess_log\s+off\s*;`)

// Files locates a site's logs from its access_log/error_log directives
// (falling back to the server defaults), plus rotated siblings when rotated is true.
func (s *Service) Files(ctx context.Context, site string, kind Kind, rotated bool) ([]LogFile, error) {
	srcs, err := s.sources(ctx, site, kind)
	if err != nil {
		return nil, err
	}
	var out []LogFile
	for _, src := range srcs {
		out = append(out, src.file)
		if rotated {
			out = append(out, s.rotatedFiles(ctx, src)...)
		}
	}
	return out, nil
}

// sources resolves the readable current log files of a site for one kind.
func (s *Service) sources(ctx context.Context, siteName string, kind Kind) ([]source, error) {
	if kind == "" {
		kind = Access
	}
	if kind != Access && kind != Error {
		return nil, apperr.BadArg("Unknown log kind %q.", string(kind)).WithHint("Use access or error.")
	}
	site, err := s.server.Site(ctx, siteName)
	if err != nil {
		return nil, err
	}
	refs := site.AccessLogs
	if kind == Error {
		refs = site.ErrorLogs
	}
	if len(refs) == 0 {
		if kind == Access && s.accessLogOff(ctx, site) {
			return nil, offError(site.Name)
		}
		defAccess, defErrs, err := s.server.DefaultLogs(ctx)
		if err != nil {
			return nil, err
		}
		refs = defAccess
		if kind == Error {
			refs = defErrs
		}
		if len(refs) == 0 {
			if kind == Access {
				return nil, offError(site.Name)
			}
			return nil, apperr.Failed("No error_log is configured for %s.", site.Name).
				WithHint("Set `error_log /var/log/nginx/error.log;` in the site or the http block.")
		}
	}

	formats, err := s.server.LogFormats(ctx)
	if err != nil {
		return nil, err
	}
	compiled := map[string]*Format{}
	var out []source
	var unsupported []string
	seen := map[string]bool{}
	for _, ref := range refs {
		if reason := unsupportedTarget(ref.Path); reason != "" {
			unsupported = append(unsupported, fmt.Sprintf("%s (%s)", ref.Path, reason))
			continue
		}
		if seen[ref.Path] {
			continue
		}
		seen[ref.Path] = true
		src := source{kind: kind, file: LogFile{Path: ref.Path, Kind: kind}}
		if kind == Access {
			name := ref.Format
			if name == "" || strings.Contains(name, "=") { // an option such as buffer=32k, not a format name
				name = "combined"
			}
			src.file.Format = name
			if compiled[name] == nil {
				spec, ok := formats[name]
				if !ok {
					return nil, apperr.Failed("The log_format %q used by %s is not defined in the nginx config.", name, ref.Path).
						WithHint("Check the `log_format` directive, or point `access_log` at a defined format.")
				}
				if compiled[name], err = CompileFormat(name, spec); err != nil {
					return nil, err
				}
			}
			src.format = compiled[name]
		}
		fi, err := s.exec.Stat(ctx, ref.Path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		src.file.Size, src.file.ModTime = fi.Size, fi.ModTime
		out = append(out, src)
	}
	if len(out) > 0 {
		return out, nil
	}
	if len(unsupported) > 0 {
		return nil, apperr.Failed("The %s log of %s is not a file webman can read: %s.", kind, site.Name, strings.Join(unsupported, ", ")).
			WithHint("Only logs written to a file are supported. Log to a file with `%s_log /var/log/nginx/%s.%s.log;`, or read your syslog or journal directly.", kind, site.Name, kind)
	}
	return nil, apperr.Failed("The %s log of %s does not exist yet: %s.", kind, site.Name, refs[0].Path).
		WithHint("Nothing has been logged yet, or the directory is missing. Check `webman site logpath %s`.", site.Name)
}

// accessLogOff reports whether the site's own config disables access logging.
func (s *Service) accessLogOff(ctx context.Context, site *webserver.Site) bool {
	data, err := s.server.ReadSite(ctx, site.Name)
	return err == nil && accessOffPattern.Match(data)
}

func offError(site string) error {
	return apperr.Failed("Access logging is off for %s.", site).
		WithHint("Remove `access_log off;` from the site config to log requests again.")
}

// unsupportedTarget returns why an access_log/error_log target can't be read as a file, or "".
func unsupportedTarget(path string) string {
	switch {
	case strings.HasPrefix(path, "syslog:"):
		return "syslog target"
	case path == "stderr" || strings.HasPrefix(path, "memory:"):
		return "not a file"
	case strings.HasPrefix(path, "|"):
		return "pipe"
	case strings.Contains(path, "$"):
		return "path with variables"
	case !filepath.IsAbs(path):
		return "relative path"
	}
	return ""
}

// rotatedSuffix matches the suffixes logrotate gives rotated files: `.1`,
// `.2.gz`, `-20261209`, `-20261209.gz`, `.20261209`.
const rotatedSuffix = `(?:\.\d+|-\d{8}(?:-\d+)?|\.\d{8}|-\d{4}-\d{2}-\d{2})(?:\.gz)?`

// rotatedFiles lists the rotated siblings of a log, newest first. Compressed
// formats other than gzip are ignored.
func (s *Service) rotatedFiles(ctx context.Context, src source) []LogFile {
	dir, name := filepath.Split(src.file.Path)
	infos, err := s.exec.ReadDir(ctx, dir)
	if err != nil {
		return nil
	}
	pattern := regexp.MustCompile(`^` + regexp.QuoteMeta(name) + rotatedSuffix + `$`)
	var out []LogFile
	for _, fi := range infos {
		if fi.IsDir || !pattern.MatchString(fi.Name) {
			continue
		}
		out = append(out, LogFile{
			Path: fi.Path, Kind: src.kind, Format: src.file.Format, Rotated: true,
			Size: fi.Size, ModTime: fi.ModTime,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.After(out[j].ModTime)
		}
		return out[i].Path > out[j].Path
	})
	return out
}
