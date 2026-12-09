package nginx

import (
	"context"

	"github.com/LucasionGS/webman/internal/nginx/parser"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/webserver"
)

// Sites implements webserver.Server.
func (n *Nginx) Sites(ctx context.Context) ([]webserver.Site, error) {
	// TODO(builder): layout.Files → read + parse each → SiteFromFile.
	panic("not implemented")
}

// Site implements webserver.Server (match by name, then by server_name).
func (n *Nginx) Site(ctx context.Context, name string) (*webserver.Site, error) {
	// TODO(builder)
	panic("not implemented")
}

// ReadSite implements webserver.Server.
func (n *Nginx) ReadSite(ctx context.Context, name string) ([]byte, error) {
	// TODO(builder)
	panic("not implemented")
}

// WriteSite implements webserver.Server. Parses content first and returns
// apperr.Validation with the syntax error before touching sudo.
func (n *Nginx) WriteSite(ctx context.Context, name string, content []byte) (*priv.Result, error) {
	// TODO(builder)
	panic("not implemented")
}

// CreateSite implements webserver.Server.
func (n *Nginx) CreateSite(ctx context.Context, req webserver.CreateRequest) (*webserver.Site, *priv.Result, error) {
	// TODO(builder)
	panic("not implemented")
}

// EnableSite implements webserver.Server.
func (n *Nginx) EnableSite(ctx context.Context, name string) (*priv.Result, error) {
	// TODO(builder)
	panic("not implemented")
}

// DisableSite implements webserver.Server.
func (n *Nginx) DisableSite(ctx context.Context, name string) (*priv.Result, error) {
	// TODO(builder)
	panic("not implemented")
}

// RemoveSite implements webserver.Server.
func (n *Nginx) RemoveSite(ctx context.Context, name string, opts webserver.RemoveOptions) (*priv.Result, error) {
	// TODO(builder)
	panic("not implemented")
}

// LogFormats implements webserver.Server (all `log_format` directives in the tree plus built-in "combined").
func (n *Nginx) LogFormats(ctx context.Context) (map[string]string, error) {
	// TODO(builder)
	panic("not implemented")
}

// DefaultLogs implements webserver.Server (http-level access_log/error_log, else the compiled-in paths from `nginx -V`).
func (n *Nginx) DefaultLogs(ctx context.Context) ([]webserver.LogRef, []webserver.LogRef, error) {
	// TODO(builder)
	panic("not implemented")
}

// SiteFromFile extracts a webserver.Site from a parsed vhost file. Exported
// for analyze and tests.
func SiteFromFile(f SiteFile, file *parser.File) webserver.Site {
	// TODO(builder): server_name/listen/root/ssl_*/access_log/error_log/proxy_pass/fastcgi_pass + marker comment.
	panic("not implemented")
}
