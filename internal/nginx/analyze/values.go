package analyze

import (
	"strings"

	"github.com/LucasionGS/webman/internal/nginx/parser"
)

// found builds a Value that was detected.
func found[T any](v T, ev ...Evidence) Value[T] {
	if ev == nil {
		ev = []Evidence{}
	}
	return Value[T]{Value: v, Found: true, Evidence: ev}
}

// fallback builds a Value that was not detected and carries the default.
func fallback[T any](v T, why string) Value[T] {
	return Value[T]{Value: v, Evidence: []Evidence{{Source: "default", Detail: why}}}
}

// directiveEvidence points at the line a directive was read from.
func directiveEvidence(d *parser.Directive) Evidence {
	ev := Evidence{Line: d.Line}
	if d.File != nil {
		ev.Source = d.File.Name
		ev.Detail = strings.TrimSpace(d.File.LineText(d.Line))
	}
	return ev
}

// firstEvidence keeps at most n evidence entries so the output stays readable.
func firstEvidence(ev []Evidence, n int) []Evidence {
	if len(ev) > n {
		return ev[:n]
	}
	return ev
}
