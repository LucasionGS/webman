package nginx

import (
	"context"
	"io/fs"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/nginx/parser"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/webserver"
)

// fakeExec serves directory listings and files from memory; everything else panics through the nil embedded Executor.
type fakeExec struct {
	priv.Executor
	dirs     map[string][]priv.FileInfo
	files    map[string]string
	existing map[string]bool
}

func (f *fakeExec) ReadDir(ctx context.Context, path string) ([]priv.FileInfo, error) {
	entries, ok := f.dirs[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return entries, nil
}

func (f *fakeExec) Stat(ctx context.Context, path string) (*priv.FileInfo, error) {
	if f.existing[path] {
		return &priv.FileInfo{Path: path}, nil
	}
	return nil, fs.ErrNotExist
}

func (f *fakeExec) Glob(ctx context.Context, pattern string) ([]string, error) { return nil, nil }

func (f *fakeExec) ReadFile(ctx context.Context, path string) ([]byte, error) {
	data, ok := f.files[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(data), nil
}

func TestSitesLayoutFiles(t *testing.T) {
	cfg := config.Defaults()
	exec := &fakeExec{dirs: map[string][]priv.FileInfo{
		cfg.Nginx.AvailableDir: {{Name: "a.com"}, {Name: "b.com"}, {Name: ".hidden"}, {Name: "c.com.bak"}},
		cfg.Nginx.EnabledDir:   {{Name: "a.com", Link: "/etc/nginx/sites-available/a.com"}, {Name: "legacy", Link: "/srv/legacy.conf"}},
	}}
	files, err := (&SitesLayout{cfg: cfg}).Files(context.Background(), exec)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]SiteFile{}
	for _, f := range files {
		got[f.Name] = f
	}
	if len(got) != 3 {
		t.Fatalf("want 3 sites, got %d: %+v", len(got), files)
	}
	if !got["a.com"].Enabled || got["a.com"].EnabledPath != "/etc/nginx/sites-enabled/a.com" {
		t.Errorf("a.com should be enabled: %+v", got["a.com"])
	}
	if got["b.com"].Enabled {
		t.Errorf("b.com should be disabled")
	}
	if got["legacy"].Path != "/srv/legacy.conf" || !got["legacy"].Enabled {
		t.Errorf("legacy should resolve to its link target: %+v", got["legacy"])
	}
}

func TestDirLayoutFiles(t *testing.T) {
	cfg := config.Defaults()
	cfg.Nginx.Layout, cfg.Nginx.Naming, cfg.Nginx.SitesDir = config.LayoutConfD, "{domain}.conf", "/etc/nginx/conf.d"
	exec := &fakeExec{dirs: map[string][]priv.FileInfo{
		"/etc/nginx/conf.d": {{Name: "a.com.conf"}, {Name: "b.com.conf.disabled"}, {Name: "notes.txt"}},
	}}
	l := &DirLayout{cfg: cfg, name: config.LayoutConfD}
	files, err := l.Files(context.Background(), exec)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Name != "a.com" || !files[0].Enabled || files[1].Name != "b.com" || files[1].Enabled {
		t.Fatalf("unexpected files: %+v", files)
	}

	tx := priv.NewTransaction("t", "t")
	l.Enable(tx, files[1])
	l.Disable(tx, files[0])
	want := []priv.Op{
		{Kind: priv.OpRename, Path: "/etc/nginx/conf.d/b.com.conf.disabled", Target: "/etc/nginx/conf.d/b.com.conf"},
		{Kind: priv.OpRename, Path: "/etc/nginx/conf.d/a.com.conf", Target: "/etc/nginx/conf.d/a.com.conf.disabled"},
	}
	if !reflect.DeepEqual(tx.Ops, want) {
		t.Errorf("ops = %+v, want %+v", tx.Ops, want)
	}
}

func TestSitesLayoutOps(t *testing.T) {
	cfg := config.Defaults()
	l := &SitesLayout{cfg: cfg}
	tx := priv.NewTransaction("t", "t")
	l.Create(tx, "a.com", []byte("x"), true)
	avail := filepath.Join(cfg.Nginx.AvailableDir, "a.com")
	if len(tx.Ops) != 2 || tx.Ops[0].Kind != priv.OpWrite || tx.Ops[0].Path != avail ||
		tx.Ops[1].Kind != priv.OpSymlink || tx.Ops[1].Target != avail {
		t.Errorf("create ops: %+v", tx.Ops)
	}

	tx = priv.NewTransaction("t", "t")
	l.Remove(tx, SiteFile{Name: "x", Path: "/srv/x.conf", EnabledPath: "/etc/nginx/sites-enabled/x", Enabled: true})
	if len(tx.Ops) != 1 || tx.Ops[0].Path != "/etc/nginx/sites-enabled/x" {
		t.Errorf("remove must not delete a link target outside the available dir: %+v", tx.Ops)
	}
}

func TestSiteFromFile(t *testing.T) {
	src := `# webman: template=default/php-fpm
server {
  listen 443 ssl;
  listen [::]:443 ssl;
  server_name example.com www.example.com;
  root /var/www/example.com/public;
  ssl_certificate /etc/letsencrypt/live/example.com/fullchain.pem;
  ssl_certificate_key /etc/letsencrypt/live/example.com/privkey.pem;
  access_log /var/log/nginx/example.com.access.log combined;
  access_log off;
  error_log /var/log/nginx/example.com.error.log warn;
  location ~ \.php$ { fastcgi_pass unix:/run/php/php8.4-fpm.sock; }
  location /api { proxy_pass http://127.0.0.1:3000; }
}
`
	file, err := parser.Parse("a.conf", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	s := SiteFromFile(SiteFile{Name: "example.com", Path: "/etc/nginx/sites-available/example.com", Enabled: true}, file)
	if !reflect.DeepEqual(s.ServerNames, []string{"example.com", "www.example.com"}) {
		t.Errorf("server names: %v", s.ServerNames)
	}
	if s.Root != "/var/www/example.com/public" || !s.SSL || !s.PHP || s.Template != "default/php-fpm" {
		t.Errorf("site: %+v", s)
	}
	if len(s.AccessLogs) != 1 || s.AccessLogs[0].Format != "combined" || len(s.ErrorLogs) != 1 || s.ErrorLogs[0].Format != "warn" {
		t.Errorf("logs: %+v %+v", s.AccessLogs, s.ErrorLogs)
	}
	if !reflect.DeepEqual(s.ProxyPass, []string{"http://127.0.0.1:3000"}) || s.SSLCertificate == "" {
		t.Errorf("proxy/cert: %+v", s)
	}
}

func TestParseBuildInfo(t *testing.T) {
	out := "nginx version: nginx/1.26.3\nbuilt with OpenSSL 3.0\nconfigure arguments: --prefix=/usr/share/nginx --conf-path=/etc/nginx/nginx.conf --with-cc-opt='-O2 -g' --user=www-data --with-http_ssl_module --add-module=/src/x\n"
	info := ParseBuildInfo(out)
	if info.Version != "1.26.3" || info.Prefix != "/usr/share/nginx" || info.ConfPath != "/etc/nginx/nginx.conf" || info.User != "www-data" {
		t.Errorf("info: %+v", info)
	}
	if !reflect.DeepEqual(info.Modules, []string{"http_ssl_module", "/src/x"}) {
		t.Errorf("modules: %v", info.Modules)
	}
}

// removedPaths returns the paths and recursive flags of the remove ops in tx.
func removedPaths(tx *priv.Transaction) map[string]bool {
	out := map[string]bool{}
	for _, op := range tx.Ops {
		if op.Kind == priv.OpRemove {
			out[op.Path] = op.Recursive
		}
	}
	return out
}

func TestRemoveLogOps(t *testing.T) {
	cfg := config.Defaults()
	cfg.Logs.AccessPattern = "/var/www/log/{domain}/access.log"
	cfg.Logs.ErrorPattern = "/var/www/log/{domain}/error.log"
	cfg.Web.Root = "/var/www/{domain}"
	exec := &fakeExec{existing: map[string]bool{
		"/var/www/example.com/access.log":    true,
		"/var/www/log/example.com":           true,
		"/var/www/log/example.com/error.log": true,
		"/var/log/nginx/access.log":          true,
	}}
	n := &Nginx{cfg: cfg, exec: exec}

	// Logs inside the web root must only lose the log file, never the root directory.
	tx := priv.NewTransaction("t", "t")
	n.removeLogOps(context.Background(), tx, &siteEntry{file: SiteFile{Name: "example.com"}, site: webserver.Site{
		Name: "example.com", Root: "/var/www/example.com",
		AccessLogs: []webserver.LogRef{{Path: "/var/www/example.com/access.log"}},
		ErrorLogs:  []webserver.LogRef{{Path: "/var/log/nginx/access.log"}},
	}})
	for _, op := range tx.Ops {
		if !op.SkipSnapshot {
			t.Errorf("log removal must skip the snapshot: %+v", op)
		}
	}
	got := removedPaths(tx)
	if recursive, ok := got["/var/www/example.com/access.log"]; !ok || recursive {
		t.Errorf("want only the log file removed, got %v", got)
	}
	if _, ok := got["/var/www/example.com"]; ok {
		t.Errorf("web root must survive: %v", got)
	}
	if _, ok := got["/var/log/nginx/access.log"]; ok {
		t.Errorf("shared log must survive: %v", got)
	}

	// The per-site dir of the configured pattern is removed as a whole.
	tx = priv.NewTransaction("t", "t")
	n.removeLogOps(context.Background(), tx, &siteEntry{file: SiteFile{Name: "example.com"}, site: webserver.Site{
		Name: "example.com", Root: "/var/www/example.com",
		AccessLogs: []webserver.LogRef{{Path: "/var/www/log/example.com/access.log"}},
		ErrorLogs:  []webserver.LogRef{{Path: "/var/www/log/example.com/error.log"}},
	}})
	if got := removedPaths(tx); len(got) != 1 || !got["/var/www/log/example.com"] {
		t.Errorf("want the per-site log dir removed recursively, got %v", got)
	}

	// A pattern dir that contains the site root is never removed recursively.
	cfg.Logs.AccessPattern = "/var/www/{domain}/access.log"
	tx = priv.NewTransaction("t", "t")
	n.removeLogOps(context.Background(), tx, &siteEntry{file: SiteFile{Name: "example.com"}, site: webserver.Site{
		Name: "example.com", Root: "/var/www/example.com/public",
		AccessLogs: []webserver.LogRef{{Path: "/var/www/example.com/access.log"}},
	}})
	if got := removedPaths(tx); got["/var/www/example.com"] {
		t.Errorf("web root removed recursively: %v", got)
	}
}

func TestDirLayoutConflict(t *testing.T) {
	cfg := config.Defaults()
	cfg.Nginx.Layout, cfg.Nginx.Naming, cfg.Nginx.SitesDir = config.LayoutConfD, "{domain}.conf", "/etc/nginx/conf.d"
	exec := &fakeExec{dirs: map[string][]priv.FileInfo{
		"/etc/nginx/conf.d": {{Name: "a.com.conf"}, {Name: "a.com.conf.disabled"}, {Name: "b.com.conf"}},
	}}
	files, err := (&DirLayout{cfg: cfg, name: config.LayoutConfD}).Files(context.Background(), exec)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Name != "a.com" || files[0].Path != "/etc/nginx/conf.d/a.com.conf" ||
		files[0].Conflict != "/etc/nginx/conf.d/a.com.conf.disabled" || files[1].Conflict != "" {
		t.Fatalf("unexpected files: %+v", files)
	}
	n := &Nginx{cfg: cfg, exec: exec, layout: &DirLayout{cfg: cfg, name: config.LayoutConfD}}
	for name, call := range map[string]func(context.Context, string) (*priv.Result, error){"enable": n.EnableSite, "disable": n.DisableSite} {
		if _, err := call(context.Background(), "a.com"); apperr.CodeOf(err) != apperr.BadArgs {
			t.Errorf("%s on a conflicting pair: want exit 2, got %v", name, err)
		}
	}
}

func TestPathBelongsTo(t *testing.T) {
	cases := []struct {
		path, name string
		want       bool
	}{
		{"/var/log/nginx/a.com.access.log", "a.com", true},
		{"/var/log/nginx/a.com-error.log", "a.com", true},
		{"/var/log/a.com/access.log", "a.com", true},
		{"/var/log/nginx/data.com.access.log", "a.com", false},
		{"/var/log/nginx/xa.com.access.log", "a.com", false},
		{"/var/log/nginx/a.community.log", "a.com", false},
		{"/var/log/nginx/access.log", "a.com", false},
	}
	for _, c := range cases {
		if got := pathBelongsTo(c.path, c.name); got != c.want {
			t.Errorf("pathBelongsTo(%q, %q) = %v, want %v", c.path, c.name, got, c.want)
		}
	}
}
