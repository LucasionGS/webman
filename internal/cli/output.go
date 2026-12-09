package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"text/tabwriter"

	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/system"
	"github.com/LucasionGS/webman/internal/textx"
)

// Printer renders command output.
//
// --json contract: stdout carries exactly one JSON value (the service result,
// unwrapped; nil slices print as []), or one value per line (NDJSON) for
// streaming commands (`log -f`). Human progress goes to stderr in both modes.
type Printer struct {
	Out  io.Writer
	Err  io.Writer
	JSON bool
}

// Result prints v as JSON in --json mode, otherwise calls human.
func (p *Printer) Result(v any, human func()) error {
	if p.JSON {
		return p.JSONValue(v)
	}
	if human != nil {
		human()
	}
	return nil
}

// JSONValue writes v as one JSON document (indented when stdout is a TTY).
func (p *Printer) JSONValue(v any) error {
	enc := json.NewEncoder(p.Out)
	enc.SetEscapeHTML(false)
	if f, ok := p.Out.(*os.File); ok && system.IsTerminal(f) {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(emptySlice(v))
}

// JSONLine writes v as one compact JSON line (NDJSON streaming).
func (p *Printer) JSONLine(v any) error {
	enc := json.NewEncoder(p.Out)
	enc.SetEscapeHTML(false)
	return enc.Encode(emptySlice(v))
}

// emptySlice turns a nil slice into an empty one so it encodes as [].
func emptySlice(v any) any {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Slice && rv.IsNil() {
		return reflect.MakeSlice(rv.Type(), 0, 0).Interface()
	}
	return v
}

// Line prints a formatted line to stdout (human mode only).
func (p *Printer) Line(format string, args ...any) {
	if p.JSON {
		return
	}
	fmt.Fprintf(p.Out, format+"\n", args...)
}

// Step prints a progress sentence to stderr, e.g. "Enabling site example.com...".
func (p *Printer) Step(format string, args ...any) {
	fmt.Fprintf(p.Err, format+"\n", args...)
}

// Done prints the final success sentence ("Done! ...") to stdout in human mode.
func (p *Printer) Done(format string, args ...any) {
	p.Line("Done! "+format, args...)
}

// Warn prints "Warning: ..." to stderr.
func (p *Printer) Warn(format string, args ...any) {
	fmt.Fprintf(p.Err, "Warning: "+format+"\n", args...)
}

// Sink returns a progress.Sink printing steps and tool output to stderr.
func (p *Printer) Sink() progress.Sink {
	return progress.Funcs{
		OnStep:   func(msg string) { p.Step("%s", msg) },
		OnOutput: func(line string) { fmt.Fprintf(p.Err, "  %s\n", line) },
	}
}

// Table prints an aligned table with an upper-case header row (human mode only).
func (p *Printer) Table(headers []string, rows [][]string) {
	if p.JSON {
		return
	}
	tw := tabwriter.NewWriter(p.Out, 0, 0, 2, ' ', 0)
	upper := make([]string, len(headers))
	for i, h := range headers {
		upper[i] = strings.ToUpper(h)
	}
	fmt.Fprintln(tw, strings.Join(upper, "\t"))
	for _, r := range rows {
		safe := make([]string, len(r))
		for i, cell := range r {
			safe[i] = textx.Safe(cell) // cells may hold request data; never let it reach the terminal raw
		}
		fmt.Fprintln(tw, strings.Join(safe, "\t"))
	}
	_ = tw.Flush()
}

// KeyValues prints aligned "key: value" lines (human mode only).
func (p *Printer) KeyValues(pairs [][2]string) {
	if p.JSON {
		return
	}
	tw := tabwriter.NewWriter(p.Out, 0, 0, 2, ' ', 0)
	for _, kv := range pairs {
		fmt.Fprintf(tw, "%s:\t%s\n", kv[0], textx.Safe(kv[1]))
	}
	_ = tw.Flush()
}
