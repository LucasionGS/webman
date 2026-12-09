package nginx

import (
	"context"
	"regexp"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/system"
)

// BuildInfo is what `nginx -V` reports about the binary.
type BuildInfo struct {
	Version   string   `json:"version"`    // e.g. "1.26.3"
	Prefix    string   `json:"prefix"`     // --prefix
	ConfPath  string   `json:"conf_path"`  // --conf-path
	PidPath   string   `json:"pid_path"`   // --pid-path
	AccessLog string   `json:"access_log"` // --http-log-path
	ErrorLog  string   `json:"error_log"`  // --error-log-path
	User      string   `json:"user"`       // --user, the compiled-in worker user
	Group     string   `json:"group"`      // --group
	Modules   []string `json:"modules"`    // --with-*/--add-module names
}

var (
	versionPattern = regexp.MustCompile(`nginx version: (?:\S+/)?(\S+)`)
	configureLine  = regexp.MustCompile(`(?m)^configure arguments:\s*(.*)$`)
)

// ParseBuildInfo parses the output of `nginx -V`.
//
// Example:
// nginx version: nginx/1.26.3
// configure arguments: --prefix=/usr/share/nginx --conf-path=/etc/nginx/nginx.conf --with-http_ssl_module
func ParseBuildInfo(output string) BuildInfo {
	var info BuildInfo
	if m := versionPattern.FindStringSubmatch(output); m != nil {
		info.Version = m[1]
	}
	m := configureLine.FindStringSubmatch(output)
	if m == nil {
		return info
	}
	for _, arg := range splitConfigureArgs(m[1]) {
		key, value, _ := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		switch key {
		case "prefix":
			info.Prefix = value
		case "conf-path":
			info.ConfPath = value
		case "pid-path":
			info.PidPath = value
		case "http-log-path":
			info.AccessLog = value
		case "error-log-path":
			info.ErrorLog = value
		case "user":
			info.User = value
		case "group":
			info.Group = value
		case "add-module", "add-dynamic-module":
			info.Modules = append(info.Modules, value)
		default:
			if strings.HasPrefix(key, "with-") && !strings.HasPrefix(key, "with-cc") && !strings.HasPrefix(key, "with-ld") {
				info.Modules = append(info.Modules, strings.TrimPrefix(key, "with-"))
			}
		}
	}
	return info
}

// splitConfigureArgs splits the configure line on spaces, keeping single-quoted values (flags like --with-cc-opt='-O2 -g') together.
func splitConfigureArgs(line string) []string {
	var args []string
	var cur strings.Builder
	quoted := false
	for _, r := range line {
		switch {
		case r == '\'':
			quoted = !quoted
		case r == ' ' && !quoted:
			if cur.Len() > 0 {
				args = append(args, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		args = append(args, cur.String())
	}
	return args
}

// ReadBuildInfo runs `<binary> -V` (no root needed) and parses it.
func ReadBuildInfo(ctx context.Context, binary string) (*BuildInfo, error) {
	res, err := system.Run(ctx, system.RunOptions{}, binary, "-V")
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to run %s -V.", binary)
	}
	if !res.OK() {
		return nil, apperr.Failed("`%s -V` failed.", binary).WithDetail(res.Combined())
	}
	info := ParseBuildInfo(res.Combined())
	return &info, nil
}

// BuildInfo returns `nginx -V` of the configured binary.
func (n *Nginx) BuildInfo(ctx context.Context) (*BuildInfo, error) {
	bin, err := n.Binary()
	if err != nil {
		return nil, err
	}
	return ReadBuildInfo(ctx, bin)
}
