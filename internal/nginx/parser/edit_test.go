package parser

import (
	"errors"
	"os"
	"strings"
	"testing"
)

const editSrc = `server {
    listen 80;
    server_name example.com www.example.com;
    root /var/www/old;
    ssl_certificate /etc/ssl/a.pem; # managed by Certbot

    location / {
        try_files $uri $uri/ =404;
    }
}
`

// first returns the first directive named name in f.
func first(t *testing.T, f *File, name string) *Directive {
	t.Helper()
	ds := f.Find(name)
	if len(ds) == 0 {
		t.Fatalf("no %q directive", name)
	}
	return ds[0]
}

func TestEditor(t *testing.T) {
	tests := []struct {
		name string
		src  string
		edit func(t *testing.T, f *File) *Editor
		want string
	}{
		{
			"set args", editSrc,
			func(t *testing.T, f *File) *Editor {
				return NewEditor(f).SetArgs(first(t, f, "root"), "/var/www/new site")
			},
			strings.Replace(editSrc, "root /var/www/old;", `root "/var/www/new site";`, 1),
		},
		{
			"set args keeps alignment", "worker_processes  1;\n",
			func(t *testing.T, f *File) *Editor {
				return NewEditor(f).SetArgs(first(t, f, "worker_processes"), "auto")
			},
			"worker_processes  auto;\n",
		},
		{
			"set args on a directive without args", "ssl_stapling;\n",
			func(t *testing.T, f *File) *Editor { return NewEditor(f).SetArgs(first(t, f, "ssl_stapling"), "on") },
			"ssl_stapling on;\n",
		},
		{
			"set no args", "a 1 2;\n",
			func(t *testing.T, f *File) *Editor { return NewEditor(f).SetArgs(first(t, f, "a")) },
			"a;\n",
		},
		{
			"add server_name", editSrc,
			func(t *testing.T, f *File) *Editor {
				return NewEditor(f).AddArgs(first(t, f, "server_name"), "api.example.com")
			},
			strings.Replace(editSrc, "www.example.com;", "www.example.com api.example.com;", 1),
		},
		{
			"remove server_name", editSrc,
			func(t *testing.T, f *File) *Editor {
				return NewEditor(f).RemoveArgs(first(t, f, "server_name"), "example.com")
			},
			strings.Replace(editSrc, "server_name example.com www", "server_name www", 1),
		},
		{
			"remove directive line", editSrc,
			func(t *testing.T, f *File) *Editor { return NewEditor(f).Remove(first(t, f, "root")) },
			strings.Replace(editSrc, "    root /var/www/old;\n", "", 1),
		},
		{
			"remove takes trailing comment", editSrc,
			func(t *testing.T, f *File) *Editor { return NewEditor(f).Remove(first(t, f, "ssl_certificate")) },
			strings.Replace(editSrc, "    ssl_certificate /etc/ssl/a.pem; # managed by Certbot\n", "", 1),
		},
		{
			"remove block", editSrc,
			func(t *testing.T, f *File) *Editor { return NewEditor(f).Remove(first(t, f, "location")) },
			strings.Replace(editSrc, "    location / {\n        try_files $uri $uri/ =404;\n    }\n", "", 1),
		},
		{
			"remove first of two on a line", "a 1; b 2;\n",
			func(t *testing.T, f *File) *Editor { return NewEditor(f).Remove(first(t, f, "a")) },
			"b 2;\n",
		},
		{
			"remove second of two on a line", "a 1; b 2;\n",
			func(t *testing.T, f *File) *Editor { return NewEditor(f).Remove(first(t, f, "b")) },
			"a 1;\n",
		},
		{
			"remove comment", "# drop me\na 1;\n",
			func(t *testing.T, f *File) *Editor { return NewEditor(f).Remove(f.Children[0]) },
			"a 1;\n",
		},
		{
			"insert before", editSrc,
			func(t *testing.T, f *File) *Editor {
				return NewEditor(f).InsertBefore(first(t, f, "root"), "index index.html;")
			},
			strings.Replace(editSrc, "    root", "    index index.html;\n    root", 1),
		},
		{
			"insert after skips trailing comment", editSrc,
			func(t *testing.T, f *File) *Editor {
				return NewEditor(f).InsertAfter(first(t, f, "ssl_certificate"), "ssl_certificate_key /etc/ssl/a.key;")
			},
			strings.Replace(editSrc, "Certbot\n", "Certbot\n    ssl_certificate_key /etc/ssl/a.key;\n", 1),
		},
		{
			"insert after, mid-line", "a 1; b 2;\n",
			func(t *testing.T, f *File) *Editor { return NewEditor(f).InsertAfter(first(t, f, "a"), "c 3;") },
			"a 1;\nc 3;\nb 2;\n",
		},
		{
			"insert before, mid-line", "x {\n  a 1; b 2;\n}\n",
			func(t *testing.T, f *File) *Editor { return NewEditor(f).InsertBefore(first(t, f, "b"), "c 3;") },
			"x {\n  a 1;\n  c 3;\n  b 2;\n}\n",
		},
		{
			"insert after last line without newline", "a 1;",
			func(t *testing.T, f *File) *Editor { return NewEditor(f).InsertAfter(first(t, f, "a"), "b 2;") },
			"a 1;\nb 2;\n",
		},
		{
			"append to block", editSrc,
			func(t *testing.T, f *File) *Editor {
				return NewEditor(f).Append(first(t, f, "location").Block, "expires 1h;")
			},
			strings.Replace(editSrc, "=404;\n", "=404;\n        expires 1h;\n", 1),
		},
		{
			"append re-indents a nested block", editSrc,
			func(t *testing.T, f *File) *Editor {
				return NewEditor(f).Append(first(t, f, "server").Block, "location /api {\n  proxy_pass http://127.0.0.1:3000;\n}")
			},
			strings.Replace(editSrc, "    }\n}\n", "    }\n    location /api {\n        proxy_pass http://127.0.0.1:3000;\n    }\n}\n", 1),
		},
		{
			"append twice to a one-line block", "server { listen 80; }\n",
			func(t *testing.T, f *File) *Editor {
				b := first(t, f, "server").Block
				return NewEditor(f).Append(b, "root /a;").Append(b, "index i;")
			},
			"server { listen 80;\n    root /a;\n    index i;\n}\n",
		},
		{
			"append to empty block uses tab unit", "http {\n\tserver {\n\t\tlisten 80;\n\t}\n\tupstream x {}\n}\n",
			func(t *testing.T, f *File) *Editor {
				return NewEditor(f).Append(first(t, f, "upstream").Block, "server 127.0.0.1;")
			},
			"http {\n\tserver {\n\t\tlisten 80;\n\t}\n\tupstream x {\n\t\tserver 127.0.0.1;\n\t}\n}\n",
		},
		{
			"append keeps CRLF", "server {\r\n  listen 80;\r\n}\r\n",
			func(t *testing.T, f *File) *Editor {
				return NewEditor(f).Append(first(t, f, "server").Block, "location / {\n    return 204;\n}")
			},
			"server {\r\n  listen 80;\r\n  location / {\r\n    return 204;\r\n  }\r\n}\r\n",
		},
		{
			"append file", "a 1;\n",
			func(t *testing.T, f *File) *Editor { return NewEditor(f).AppendFile("b 2;").AppendFile("c 3;") },
			"a 1;\nb 2;\nc 3;\n",
		},
		{
			"append file without final newline", "a 1;",
			func(t *testing.T, f *File) *Editor { return NewEditor(f).AppendFile("b 2;").AppendFile("c 3;") },
			"a 1;\nb 2;\nc 3;\n",
		},
		{
			"replace", "a 1;\n",
			func(t *testing.T, f *File) *Editor { return NewEditor(f).Replace(first(t, f, "a"), "b 2;") },
			"b 2;\n",
		},
		{
			"several edits from one parse", editSrc,
			func(t *testing.T, f *File) *Editor {
				return NewEditor(f).
					SetArgs(first(t, f, "listen"), "443", "ssl").
					Remove(first(t, f, "ssl_certificate")).
					InsertAfter(first(t, f, "ssl_certificate"), "http2 on;").
					Append(first(t, f, "server").Block, "client_max_body_size 64m;")
			},
			"server {\n    listen 443 ssl;\n    server_name example.com www.example.com;\n    root /var/www/old;\n    http2 on;\n\n    location / {\n        try_files $uri $uri/ =404;\n    }\n    client_max_body_size 64m;\n}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse("edit.conf", []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			out, err := tt.edit(t, f).Bytes()
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != tt.want {
				t.Fatalf("got:\n%s\nwant:\n%s", out, tt.want)
			}
		})
	}
}

func TestEditorErrors(t *testing.T) {
	f, err := Parse("edit.conf", []byte(editSrc))
	if err != nil {
		t.Fatal(err)
	}
	other, err := Parse("other.conf", []byte("root /x;\n"))
	if err != nil {
		t.Fatal(err)
	}
	root := first(t, f, "root")

	if _, err := NewEditor(f).SetArgs(root, "a").Remove(root).Bytes(); err == nil || !strings.Contains(err.Error(), "overlapping edits") {
		t.Fatalf("overlap: got %v", err)
	}
	if _, err := NewEditor(f).Remove(first(t, other, "root")).Bytes(); err == nil || !strings.Contains(err.Error(), "another file") {
		t.Fatalf("foreign node: got %v", err)
	}
	_, err = NewEditor(f).Append(first(t, f, "server").Block, "broken {").Bytes()
	var se *SyntaxError
	if !errors.As(err, &se) {
		t.Fatalf("invalid result: want *SyntaxError, got %v", err)
	}
	lua, err := Parse("lua.conf", []byte("content_by_lua_block { ngx.say(1) }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewEditor(lua).Append(lua.Find("content_by_lua_block")[0].Block, "x;").Bytes(); err == nil {
		t.Fatal("append to raw block: want error")
	}
}

func TestEditCertbotVhost(t *testing.T) {
	src, err := os.ReadFile("testdata/vhosts/certbot.conf")
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse("certbot.conf", src)
	if err != nil {
		t.Fatal(err)
	}
	// Strip every Certbot-managed directive from the TLS server and drop the redirect server.
	ed := NewEditor(f)
	servers := f.ServerBlocks()
	for _, d := range Directives(servers[0].Block.Children) {
		if strings.HasSuffix(f.LineText(f.Position(d.Sp.End).Line), "# managed by Certbot") {
			ed.Remove(d)
		}
	}
	ed.Remove(servers[1]).Append(servers[0].Block, "listen 80;")
	out, err := ed.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "Certbot") || strings.Count(string(out), "server {") != 1 || !strings.HasSuffix(string(out), "    }\n\n\n    listen 80;\n}\n") {
		t.Fatalf("unexpected result:\n%s", out)
	}
}

func TestQuote(t *testing.T) {
	tests := []struct{ in, want string }{
		{"/var/www", "/var/www"},
		{"", `""`},
		{"a b", `"a b"`},
		{"a;b", `"a;b"`},
		{"${host}", `"${host}"`},
		{"#x", `"#x"`},
		{`say "hi"`, `"say \"hi\""`},
		{`^/(a|b)\.php$`, `^/(a|b)\.php$`},
		{`C:\temp`, `"C:\\temp"`},
		{`end\`, `"end\\"`},
		{`it's`, `"it's"`},
	}
	for _, tt := range tests {
		got := Quote(tt.in)
		if got != tt.want {
			t.Errorf("Quote(%q) = %s, want %s", tt.in, got, tt.want)
			continue
		}
		f, err := Parse("q.conf", []byte("x "+got+";"))
		if err != nil {
			t.Errorf("Quote(%q) does not parse: %v", tt.in, err)
			continue
		}
		if v := f.Find("x")[0].Arg(0); v != tt.in {
			t.Errorf("Quote(%q) parses back as %q", tt.in, v)
		}
	}
	if got := Statement("add_header", "X-Frame-Options", "SAMEORIGIN always"); got != `add_header X-Frame-Options "SAMEORIGIN always";` {
		t.Errorf("Statement = %s", got)
	}
	if got := Statement("ssl_stapling"); got != "ssl_stapling;" {
		t.Errorf("Statement = %s", got)
	}
}
