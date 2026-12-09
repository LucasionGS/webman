package textx

import "testing"

func TestSafe(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain", "GET /index.html", "GET /index.html"},
		{"unicode untouched", "caf\u00e9 \u65e5\u672c\u8a9e \U0001f600", "caf\u00e9 \u65e5\u672c\u8a9e \U0001f600"},
		{"escape sequence", "/\x1b[31mred", `/\x1b[31mred`},
		{"osc 52 clipboard", "/\x1b]52;c;ZXZpbA==\x07", `/\x1b]52;c;ZXZpbA==\x07`},
		{"bell", "a\x07b", `a\x07b`},
		{"tab newline cr", "a\tb\nc\rd", `a\tb\nc\rd`},
		{"nul and del", "a\x00b\x7fc", `a\x00b\x7fc`},
		{"c1 control csi", "a\u009bb", `a\x9bb`},
		{"c1 osc", "a\u009db", `a\x9db`},
		{"invalid utf-8", "a\xffb\xc3", `a\xffb\xc3`},
		{"bidi override", "a\u202eb", `a\u202eb`},
		{"zero width", "a\u200bb", `a\u200bb`},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Safe(tt.in); got != tt.want {
				t.Errorf("Safe(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSafeStyled(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"sgr kept", "\x1b[1;31mhi\x1b[0m", "\x1b[1;31mhi\x1b[0m"},
		{"truecolor kept", "\x1b[38;2;1;2;3mx\x1b[m", "\x1b[38;2;1;2;3mx\x1b[m"},
		{"osc escaped", "\x1b]0;title\x07x", `\x1b]0;title\x07x`},
		{"cursor move escaped", "\x1b[2Jx", `\x1b[2Jx`},
		{"unterminated sgr escaped", "\x1b[31", `\x1b[31`},
		{"plain", "ok", "ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SafeStyled(tt.in); got != tt.want {
				t.Errorf("SafeStyled(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
