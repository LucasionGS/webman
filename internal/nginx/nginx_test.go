package nginx

import (
	"context"
	"io/fs"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/nginx/parser"
	"github.com/LucasionGS/webman/internal/priv"
)

// fakeExec serves directory listings and files from memory; everything else panics through the nil embedded Executor.
type fakeExec struct {
	priv.Executor
	dirs  map[string][]priv.FileInfo
	files map[string]string
}

func (f *fakeExec) ReadDir(ctx context.Context, path string) ([]priv.FileInfo, error) {
	entries, ok := f.dirs[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return entries, nil
}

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
