package parser

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// memLoader serves files from a map.
type memLoader map[string]string

func (m memLoader) ReadFile(path string) ([]byte, error) {
	s, ok := m[path]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	return []byte(s), nil
}

func (m memLoader) Glob(pattern string) ([]string, error) {
	var out []string
	for p := range m {
		if ok, err := filepath.Match(pattern, p); err != nil {
			return nil, err
		} else if ok {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out, nil
}

func readTestdata(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// debianLoader lays the Debian package defaults out like /etc/nginx with the default site enabled.
func debianLoader(t *testing.T) memLoader {
	return memLoader{
		"/etc/nginx/nginx.conf":                  readTestdata(t, "testdata/debian/nginx.conf"),
		"/etc/nginx/mime.types":                  readTestdata(t, "testdata/debian/mime.types"),
		"/etc/nginx/sites-available/default":     readTestdata(t, "testdata/debian/sites-available/default"),
		"/etc/nginx/sites-enabled/default":       readTestdata(t, "testdata/debian/sites-available/default"),
		"/etc/nginx/snippets/fastcgi-php.conf":   readTestdata(t, "testdata/debian/snippets/fastcgi-php.conf"),
		"/etc/nginx/sites-enabled/.default.swp":  "not nginx syntax {",
		"/etc/nginx/conf.d/proxy-ws.conf":        readTestdata(t, "testdata/vhosts/proxy-ws.conf"),
		"/etc/nginx/modules-enabled/50-mod.conf": "load_module modules/ngx_stream_module.so;\n",
	}
}

func TestParseTreeDebian(t *testing.T) {
	tree, err := ParseTree("/etc/nginx/nginx.conf", "/etc/nginx", debianLoader(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Errors) > 0 {
		t.Fatalf("errors: %v", tree.Errors)
	}
	wantOrder := []string{
		"/etc/nginx/nginx.conf",
		"/etc/nginx/modules-enabled/50-mod.conf",
		"/etc/nginx/mime.types",
		"/etc/nginx/conf.d/proxy-ws.conf",
		"/etc/nginx/sites-enabled/default",
	}
	if !reflect.DeepEqual(tree.Order, wantOrder) {
		t.Fatalf("Order = %q", tree.Order)
	}
	if len(tree.Files) != len(wantOrder) {
		t.Fatalf("Files has %d entries", len(tree.Files))
	}

	servers := tree.ServerBlocks()
	if len(servers) != 2 {
		t.Fatalf("got %d server blocks", len(servers))
	}
	def := servers[1]
	if got := def.Context(); !reflect.DeepEqual(got, []string{"http"}) {
		t.Fatalf("Context = %q", got)
	}
	if got := tree.ServerNames(def); !reflect.DeepEqual(got, []string{"_"}) {
		t.Fatalf("ServerNames = %q", got)
	}
	if got := tree.Effective(def, "root"); len(got) != 1 || got[0].Arg(0) != "/var/www/html" {
		t.Fatalf("root = %v", got)
	}
	// access_log and ssl_* are inherited from http{} in nginx.conf.
	if got := tree.Effective(def, "access_log"); len(got) != 1 || got[0].File != tree.Root || got[0].Arg(0) != "/var/log/nginx/access.log" {
		t.Fatalf("access_log = %v", got)
	}
	if got := tree.Effective(def, "ssl_protocols"); len(got) != 1 || got[0].File != tree.Root {
		t.Fatalf("ssl_protocols = %v", got)
	}
	// error_log sits at the main file's top level.
	if got := tree.Effective(def, "error_log"); len(got) != 1 || got[0].Parent != nil {
		t.Fatalf("error_log = %v", got)
	}

	inc := tree.IncludedFrom("/etc/nginx/sites-enabled/default")
	if inc == nil || inc.From != "/etc/nginx/nginx.conf" || inc.Pattern != "/etc/nginx/sites-enabled/*" || !reflect.DeepEqual(inc.Context, []string{"http"}) {
		t.Fatalf("IncludedFrom = %+v", inc)
	}
	if !reflect.DeepEqual(inc.Files, []string{"/etc/nginx/sites-enabled/default"}) {
		t.Fatalf("hidden file not skipped: %q", inc.Files)
	}
	if tree.IncludedFrom("/etc/nginx/nginx.conf") != nil {
		t.Fatal("root has an includer")
	}
	// The `include snippets/...` inside the default site is commented out, so no lookup reaches it.
	for _, i := range tree.Includes {
		if strings.Contains(i.Pattern, "snippets") {
			t.Fatalf("unexpected include %+v", i)
		}
	}
}

func TestParseDumpMatchesTree(t *testing.T) {
	dump := readTestdata(t, "testdata/debian/nginx-T.txt")
	tree, err := ParseDump([]byte("nginx: the configuration file /etc/nginx/nginx.conf syntax is ok\n" + dump))
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Errors) > 0 {
		t.Fatalf("errors: %v", tree.Errors)
	}
	wantOrder := []string{"/etc/nginx/nginx.conf", "/etc/nginx/mime.types", "/etc/nginx/sites-enabled/default"}
	if !reflect.DeepEqual(tree.Order, wantOrder) {
		t.Fatalf("Order = %q", tree.Order)
	}
	// Each section is the file's exact bytes.
	if got, want := string(tree.Root.Src), readTestdata(t, "testdata/debian/nginx.conf"); got != want {
		t.Fatalf("root section differs from nginx.conf:\n%q\n%q", got[len(got)-40:], want[len(want)-40:])
	}
	if got, want := string(tree.Files["/etc/nginx/sites-enabled/default"].Src), readTestdata(t, "testdata/debian/sites-available/default"); got != want {
		t.Fatal("site section differs from sites-available/default")
	}
	servers := tree.ServerBlocks()
	if len(servers) != 1 || !reflect.DeepEqual(servers[0].Context(), []string{"http"}) {
		t.Fatalf("servers = %d", len(servers))
	}
	if inc := tree.IncludedFrom("/etc/nginx/mime.types"); inc == nil || inc.Line != 27 {
		t.Fatalf("IncludedFrom(mime.types) = %+v", inc)
	}

	if _, err := ParseDump([]byte("nginx: [emerg] unknown directive\n")); err == nil {
		t.Fatal("dump without headers: want error")
	}
}

func TestParseDumpSections(t *testing.T) {
	dump := "# configuration file /etc/nginx/nginx.conf:\r\n" +
		"http {\n    include conf.d/*.conf;\n}\n\n" +
		"# configuration file /etc/nginx/conf.d/a.conf:\n" +
		"server { listen 80; }" + "\n"
	tree, err := ParseDump([]byte(dump))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(tree.Files["/etc/nginx/conf.d/a.conf"].Src); got != "server { listen 80; }" {
		t.Fatalf("no-final-newline section = %q", got)
	}
	if got := string(tree.Root.Src); got != "http {\n    include conf.d/*.conf;\n}\n" {
		t.Fatalf("root section = %q", got)
	}
	if len(tree.ServerBlocks()) != 1 {
		t.Fatal("server block not found through the include")
	}
}

func TestParseTreeEdgeCases(t *testing.T) {
	l := memLoader{
		"/conf/nginx.conf":           "http {\n    include missing/*.conf;\n    include absent.conf;\n    include a.conf;\n    include snippets/common.conf;\n}\nstream {\n    include stream.conf;\n}\n",
		"/conf/a.conf":               "include b.conf;\nserver { listen 80; include snippets/common.conf; }\n",
		"/conf/b.conf":               "include a.conf;\n",
		"/conf/stream.conf":          "server { listen 53 udp; proxy_pass dns; }\n",
		"/conf/snippets/common.conf": "server_name shared.example.com;\n",
	}
	tree, err := ParseTree("/conf/nginx.conf", "", l)
	if err != nil {
		t.Fatal(err)
	}
	var msgs []string
	for _, e := range tree.Errors {
		msgs = append(msgs, e.Error())
	}
	joined := strings.Join(msgs, "\n")
	if len(msgs) != 2 ||
		!strings.Contains(joined, `/conf/nginx.conf:3: include "/conf/absent.conf"`) ||
		!strings.Contains(joined, "include cycle: /conf/a.conf -> /conf/b.conf -> /conf/a.conf") {
		t.Fatalf("errors:\n%s", joined)
	}
	var missing *fs.PathError
	if !errors.As(tree.Errors[0], &missing) {
		t.Fatalf("missing file error does not wrap the loader error: %v", tree.Errors[0])
	}
	if inc := tree.Includes[0]; inc.Pattern != "/conf/missing/*.conf" || len(inc.Files) != 0 {
		t.Fatalf("empty glob include = %+v", inc)
	}

	servers := tree.ServerBlocks()
	if len(servers) != 1 || servers[0].File.Name != "/conf/a.conf" {
		t.Fatalf("stream server not filtered: %d servers", len(servers))
	}
	// common.conf is first reached from a.conf's server, then again from http{}.
	if got := tree.ServerNames(servers[0]); !reflect.DeepEqual(got, []string{"shared.example.com"}) {
		t.Fatalf("ServerNames = %q", got)
	}
	if got := tree.Files["/conf/stream.conf"].Find("server")[0].Context(); !reflect.DeepEqual(got, []string{"stream"}) {
		t.Fatalf("stream Context = %q", got)
	}
	if got := tree.Files["/conf/snippets/common.conf"].Find("server_name")[0].Context(); !reflect.DeepEqual(got, []string{"http", "server"}) {
		t.Fatalf("snippet Context = %q", got)
	}

	syntax := memLoader{
		"/c/nginx.conf":  "include broken.conf;\nevents {}\n",
		"/c/broken.conf": "server {\n",
	}
	tree, err = ParseTree("/c/nginx.conf", "/c", syntax)
	if err != nil {
		t.Fatal(err)
	}
	var se *SyntaxError
	if len(tree.Errors) != 1 || !errors.As(tree.Errors[0], &se) || se.File != "/c/broken.conf" || se.Pos.Line != 2 {
		t.Fatalf("errors = %v", tree.Errors)
	}
	if _, err := ParseTree("/c/none.conf", "/c", syntax); err == nil {
		t.Fatal("missing main file: want error")
	}
	if _, err := ParseTree("/c/broken.conf", "/c", syntax); !errors.As(err, &se) {
		t.Fatalf("broken main file: want *SyntaxError, got %v", err)
	}
}

func TestOSLoaderArch(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("nginx.conf", readTestdata(t, "testdata/arch/nginx.conf"))
	write("mime.types", readTestdata(t, "testdata/debian/mime.types"))
	write("modules.d/20-stream.conf", "load_module /usr/lib/nginx/modules/ngx_stream_module.so;\n")
	write("modules.d/10-geoip.conf", "load_module /usr/lib/nginx/modules/ngx_http_geoip2_module.so;\n")

	tree, err := ParseTree(filepath.Join(dir, "nginx.conf"), dir, OSLoader{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Errors) > 0 {
		t.Fatalf("errors: %v", tree.Errors)
	}
	want := []string{"nginx.conf", "modules.d/10-geoip.conf", "modules.d/20-stream.conf", "mime.types"}
	for i, p := range want {
		want[i] = filepath.Join(dir, p)
	}
	if !reflect.DeepEqual(tree.Order, want) {
		t.Fatalf("Order = %q", tree.Order)
	}
	servers := tree.ServerBlocks()
	if len(servers) != 1 {
		t.Fatalf("got %d servers", len(servers))
	}
	if got := tree.Effective(servers[0], "listen"); len(got) != 1 || got[0].Arg(0) != "80" {
		t.Fatalf("listen = %v", got)
	}
	if got := tree.ServerNames(servers[0]); !reflect.DeepEqual(got, []string{"localhost"}) {
		t.Fatalf("ServerNames = %q", got)
	}
	if loc := servers[0].Child("location"); loc == nil || !reflect.DeepEqual(loc.Context(), []string{"http", "server"}) {
		t.Fatal("location / not found")
	}
}
