// Package progress is how long-running service calls (certbot, init steps,
// dumps, git clones) report what they are doing. The CLI prints steps as
// plain sentences to stderr; the TUI forwards them into a streaming modal.
// It is a leaf package: anything may import it.
package progress

import (
	"bufio"
	"io"
	"strings"
	"sync"
)

// Sink receives progress from a service call. Implementations must be safe
// for concurrent use (command output may arrive from a goroutine).
type Sink interface {
	// Step reports a new phase as a plain sentence, e.g. "Issuing certificate for example.com...".
	Step(msg string)
	// Output reports one line of raw output from an external tool (no trailing newline).
	Output(line string)
}

// Discard is a Sink that ignores everything. Services use it when given a nil Sink.
var Discard Sink = Funcs{}

// Funcs adapts two callbacks to a Sink. Nil callbacks are ignored.
type Funcs struct {
	OnStep   func(msg string)
	OnOutput func(line string)
}

// Step implements Sink.
func (f Funcs) Step(msg string) {
	if f.OnStep != nil {
		f.OnStep(msg)
	}
}

// Output implements Sink.
func (f Funcs) Output(line string) {
	if f.OnOutput != nil {
		f.OnOutput(line)
	}
}

// Or returns s, or Discard when s is nil.
func Or(s Sink) Sink {
	if s == nil {
		return Discard
	}
	return s
}

// Writer returns an io.WriteCloser that splits written bytes into lines and
// sends each to s.Output. Close flushes a trailing partial line. Use it as
// `cmd.Stdout`/`cmd.Stderr` for external tools.
func Writer(s Sink) io.WriteCloser {
	pr, pw := io.Pipe()
	w := &lineWriter{pw: pw}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			Or(s).Output(strings.TrimRight(sc.Text(), "\r"))
		}
		_, _ = io.Copy(io.Discard, pr)
	}()
	return w
}

type lineWriter struct {
	pw *io.PipeWriter
	wg sync.WaitGroup
}

func (w *lineWriter) Write(p []byte) (int, error) { return w.pw.Write(p) }

func (w *lineWriter) Close() error {
	err := w.pw.Close()
	w.wg.Wait()
	return err
}
