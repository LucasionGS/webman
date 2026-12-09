package parser

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// realisticFiles are configs copied from distro packages plus hand-written vhosts.
var realisticFiles = []string{
	"testdata/debian/nginx.conf",
	"testdata/debian/sites-available/default",
	"testdata/debian/mime.types",
	"testdata/debian/fastcgi_params",
	"testdata/debian/snippets/fastcgi-php.conf",
	"testdata/debian/snippets/snakeoil.conf",
	"testdata/debian/nginx-T.txt",
	"testdata/arch/nginx.conf",
	"testdata/vhosts/php-fpm.conf",
	"testdata/vhosts/proxy-ws.conf",
	"testdata/vhosts/certbot.conf",
}

func TestRoundTrip(t *testing.T) {
	for _, path := range realisticFiles {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		variants := map[string][]byte{
			"lf":         src,
			"crlf":       bytes.ReplaceAll(src, []byte("\n"), []byte("\r\n")),
			"no-newline": bytes.TrimRight(src, "\n"),
		}
		for variant, src := range variants {
			t.Run(filepath.Base(path)+"/"+variant, func(t *testing.T) {
				f, err := Parse(path, src)
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				checkLossless(t, f)
				out, err := NewEditor(f).Bytes()
				if err != nil {
					t.Fatalf("no-op edit: %v", err)
				}
				if !bytes.Equal(out, src) {
					t.Fatal("no-op edit changed the file")
				}
				for i := 1; i <= bytes.Count(src, []byte("\n"))+1; i++ {
					if strings.ContainsAny(f.LineText(i), "\r\n") {
						t.Fatalf("LineText(%d) contains a line break", i)
					}
				}
			})
		}
	}
}

// checkLossless verifies that every byte of Src is accounted for: tokens
// recorded in the AST match their spans, and the gaps between them hold only
// whitespace and comments.
func checkLossless(t *testing.T, f *File) {
	t.Helper()
	src := f.Src
	type piece struct {
		sp   Span
		want string
	}
	var pieces []piece
	var collect func(nodes []Node)
	collect = func(nodes []Node) {
		for _, n := range nodes {
			switch n := n.(type) {
			case *Comment:
				pieces = append(pieces, piece{n.Sp, "#" + n.Text})
			case *Directive:
				if n.File != f {
					t.Errorf("%s: File not set", n.Name)
				}
				if got := f.Text(n.NameSpan); unescape([]byte(got)) != n.Name && got[0] != '"' && got[0] != '\'' {
					t.Errorf("name span %q != %q", got, n.Name)
				}
				pieces = append(pieces, piece{n.NameSpan, ""})
				for _, a := range n.Args {
					if f.Text(a.Sp) != a.Raw {
						t.Errorf("arg span %q != raw %q", f.Text(a.Sp), a.Raw)
					}
					pieces = append(pieces, piece{a.Sp, a.Raw})
				}
				if n.Block == nil {
					if src[n.Sp.End-1] != ';' {
						t.Errorf("%s: simple directive span does not end with ';'", n.Name)
					}
					pieces = append(pieces, piece{Span{n.Sp.End - 1, n.Sp.End}, ";"})
					continue
				}
				pieces = append(pieces, piece{n.Block.Open, "{"})
				if n.Block.Raw {
					pieces = append(pieces, piece{Span{n.Block.Open.End, n.Block.Close.Start}, ""})
				}
				for _, c := range n.Block.Children {
					if d, ok := c.(*Directive); ok && d.Parent != n {
						t.Errorf("%s: Parent not set", d.Name)
					}
				}
				collect(n.Block.Children)
				pieces = append(pieces, piece{n.Block.Close, "}"})
				if n.Sp.End != n.Block.Close.End {
					t.Errorf("%s: span does not end at '}'", n.Name)
				}
			}
		}
	}
	collect(f.Children)

	last := 0
	for _, p := range pieces {
		if p.want != "" && f.Text(p.sp) != p.want {
			t.Errorf("span %v = %q, want %q", p.sp, f.Text(p.sp), p.want)
		}
		if p.sp.Start < last {
			t.Fatalf("span %v overlaps the previous one ending at %d", p.sp, last)
		}
		checkGap(t, f, last, p.sp.Start)
		last = p.sp.End
	}
	checkGap(t, f, last, len(src))
}

// checkGap fails unless src[from:to] is whitespace and comments only.
func checkGap(t *testing.T, f *File, from, to int) {
	t.Helper()
	gap := f.Src[from:to]
	for i := 0; i < len(gap); i++ {
		switch {
		case gap[i] == '#':
			for i < len(gap) && gap[i] != '\n' {
				i++
			}
		case !isSpace(gap[i]):
			pos := f.Position(from + i)
			t.Fatalf("unaccounted byte %q at %d:%d", gap[i], pos.Line, pos.Col)
		}
	}
}

func TestTokens(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want [][]string // per directive: name then arg values
	}{
		{"simple", "worker_processes 4;", [][]string{{"worker_processes", "4"}}},
		{"double quotes with escapes", `add_header X "a \"b\" c\\d";`, [][]string{{"add_header", "X", `a "b" c\d`}}},
		{"single quotes", `log_format main '$remote_addr "$request"';`, [][]string{{"log_format", "main", `$remote_addr "$request"`}}},
		{"hash inside quotes", `return 200 "a # not a comment";`, [][]string{{"return", "200", "a # not a comment"}}},
		{"hash inside word", `set $x a#b;`, [][]string{{"set", "$x", "a#b"}}},
		{"braced variable", `return 301 https://${host}${request_uri};`, [][]string{{"return", "301", "https://${host}${request_uri}"}}},
		{"regex location", `location ~ ^/(a|b)\.php$ { }`, [][]string{{"location", "~", `^/(a|b)\.php$`}}},
		{"regex with braces quoted", `location ~ "^/x{2,3}$" { }`, [][]string{{"location", "~", "^/x{2,3}$"}}},
		{"if condition", `if ($x ~* "y") { return 403; }`, [][]string{{"if", "($x", "~*", "y", ")"}, {"return", "403"}}},
		{"escaped semicolon", `return 200 a\;b;`, [][]string{{"return", "200", `a\;b`}}},
		{"tab escape", `return 200 "a\tb";`, [][]string{{"return", "200", "a\tb"}}},
		{"multi-line args", "log_format x\n  'a'\n  'b';", [][]string{{"log_format", "x", "a", "b"}}},
		{"comment between args", "listen 80 # http\n  default_server;", [][]string{{"listen", "80", "default_server"}}},
		{"no space before brace", "events{worker_connections 1;}", [][]string{{"events"}, {"worker_connections", "1"}}},
		{"closing brace in word", "return 200 a};", [][]string{{"return", "200", "a}"}}},
		{"lua block", "content_by_lua_block { ngx.say(\"}\") -- }\n }\nroot /x;", [][]string{{"content_by_lua_block"}, {"root", "/x"}}},
		{"empty", "", nil},
		{"only comments", "# a\n#b", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Parse("test.conf", []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			checkLossless(t, f)
			var got [][]string
			Walk(f.Children, func(d *Directive, _ int) bool {
				got = append(got, append([]string{d.Name}, d.Values()...))
				return true
			})
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestComments(t *testing.T) {
	src := "# top\nserver { # open\n    listen 80; # inline\n    # own line\n} # after\n"
	f, err := Parse("c.conf", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	type c struct {
		Text   string
		Line   int
		Inline bool
	}
	var got []c
	var collect func([]Node)
	collect = func(nodes []Node) {
		for _, n := range nodes {
			switch n := n.(type) {
			case *Comment:
				got = append(got, c{n.Text, n.Line, n.Inline})
			case *Directive:
				if n.Block != nil {
					collect(n.Block.Children)
				}
			}
		}
	}
	collect(f.Children)
	want := []c{{" top", 1, false}, {" open", 2, true}, {" inline", 3, true}, {" own line", 4, false}, {" after", 5, true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestSyntaxErrors(t *testing.T) {
	tests := []struct {
		name      string
		src       string
		line, col int
		msg       string
	}{
		{"unclosed block", "http {\n    server {\n    }\n", 4, 1, `expecting "}" to close "http" block opened at line 1:6`},
		{"extra close", "events { }\n}\n", 2, 1, `unexpected "}"`},
		{"missing semicolon before close", "server {\n    root /var/www\n}\n", 2, 18, `missing ";" after directive "root" (found "}" at line 3)`},
		{"missing semicolon at eof", "user http", 1, 10, `missing ";" after directive "user" (unexpected end of file)`},
		{"stray semicolon", "events { ; }", 1, 10, `unexpected ";"`},
		{"stray brace", "{ }", 1, 1, `unexpected "{"`},
		{"unterminated string", "return 200 \"oops;\n", 1, 12, "unterminated double-quoted string"},
		{"text after quote", `add_header X "a"b;`, 1, 17, `unexpected "b" after quoted string`},
		{"crlf positions", "a 1;\r\nb {\r\n  c 2\r\n}\r\n", 3, 6, `missing ";" after directive "c"`},
		{"unclosed lua", "content_by_lua_block {\n  ngx.say('}')\n", 3, 1, `"content_by_lua_block" block opened at line 1:22`},
		{"unterminated lua string", "init_by_lua_block { x = \"abc }\n", 1, 25, "unterminated Lua string"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse("bad.conf", []byte(tt.src))
			var se *SyntaxError
			if !errors.As(err, &se) {
				t.Fatalf("want *SyntaxError, got %v", err)
			}
			if se.Pos.Line != tt.line || se.Pos.Col != tt.col || !strings.Contains(se.Msg, tt.msg) {
				t.Fatalf("got %v, want bad.conf:%d:%d: ...%s...", se, tt.line, tt.col, tt.msg)
			}
			if !strings.HasPrefix(se.Error(), "bad.conf:") {
				t.Fatalf("Error() = %q", se.Error())
			}
		})
	}
}

func TestPositionAndLineText(t *testing.T) {
	f, err := Parse("p.conf", []byte("a 1;\r\n\r\n  b 2;"))
	if err != nil {
		t.Fatal(err)
	}
	b := Directives(f.Children)[1]
	if p := f.Position(b.Sp.Start); p != (Pos{3, 3}) || b.Line != 3 {
		t.Fatalf("Position = %+v, Line = %d", p, b.Line)
	}
	if got := f.LineText(1); got != "a 1;" {
		t.Fatalf("LineText(1) = %q", got)
	}
	if got := f.LineText(3); got != "  b 2;" {
		t.Fatalf("LineText(3) = %q", got)
	}
	if got := f.LineText(4); got != "" {
		t.Fatalf("LineText(4) = %q", got)
	}
}

func FuzzParse(f *testing.F) {
	for _, path := range realisticFiles[:3] {
		src, err := os.ReadFile(path)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(src)
	}
	f.Add([]byte("a \"b\\\" ${c}\" 'd' e\\; {\r\n content_by_lua_block { --[[ } ]] '}' } # x\n}"))
	f.Fuzz(func(t *testing.T, src []byte) {
		file, err := Parse("fuzz.conf", src)
		if err != nil {
			var se *SyntaxError
			if !errors.As(err, &se) {
				t.Fatalf("non-syntax error: %v", err)
			}
			return
		}
		checkLossless(t, file)
		ed := NewEditor(file)
		if ds := Directives(file.Children); len(ds) > 0 {
			ed.Remove(ds[len(ds)-1])
		}
		ed.AppendFile("x 1;")
		_, _ = ed.Bytes()
	})
}
