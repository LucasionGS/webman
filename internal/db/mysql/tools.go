package mysql

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/db"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/system"
)

// progressEvery is how often (in bytes) dump/import report their progress.
const progressEvery = 16 << 20

// findTool returns the first of names in PATH, or apperr.Missing for dep.
func findTool(dep string, names ...string) (string, error) {
	for _, n := range names {
		if p, ok := system.Which(n); ok {
			return p, nil
		}
	}
	return "", apperr.Missing(dep, system.DetectOS().InstallHint(dep))
}

// optionValue quotes a value for an option file. The reader strips one pair
// of enclosing quotes and turns \\ into \, so only backslashes need escaping.
func optionValue(v string) (string, error) {
	if strings.ContainsAny(v, "\n\r") {
		return "", apperr.BadArg("The database password contains a line break, which the client tools can't read from an option file.")
	}
	v = strings.ReplaceAll(v, `\`, `\\`)
	switch {
	case !strings.Contains(v, `"`):
		return `"` + v + `"`, nil
	case !strings.Contains(v, `'`):
		return `'` + v + `'`, nil
	case !strings.Contains(v, "#"):
		return v, nil
	}
	return "", apperr.BadArg("The database password contains both quote characters and #, which the client tools can't read from an option file.").
		WithHint("Use a password without one of them for dumps and imports.")
}

// defaultsFile renders the connection settings as an option file and returns
// the read end of a pipe holding it. The tool reads it as fd 3
// (--defaults-file=/dev/fd/3), so the password never touches the disk or argv
// and nothing is left behind if webman is killed.
func (c *Conn) defaultsFile(ctx context.Context, tool string) (*os.File, error) {
	ep := c.ep
	var b strings.Builder
	b.WriteString("[client]\n")
	write := func(key, value string) error {
		q, err := optionValue(value)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s=%s\n", key, q)
		return nil
	}
	if err := write("user", ep.User); err != nil {
		return nil, err
	}
	if ep.Password != "" {
		if err := write("password", ep.Password); err != nil {
			return nil, err
		}
	}
	if ep.Net == "unix" {
		if err := write("socket", ep.Addr); err != nil {
			return nil, err
		}
		b.WriteString("protocol=SOCKET\n")
	} else {
		host, port, err := net.SplitHostPort(ep.Addr)
		if err != nil {
			return nil, apperr.Wrap(apperr.General, err, "Invalid server address %s.", ep.Addr)
		}
		if err := write("host", host); err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "port=%s\nprotocol=TCP\n", port)
	}
	fmt.Fprintf(&b, "default-character-set=%s\n", ep.Charset)
	if ep.TLS != "" {
		b.WriteString(tlsOptions(ctx, tool, ep.TLS))
	}

	r, w, err := os.Pipe()
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to create a pipe for the client options.")
	}
	// A few hundred bytes always fit in the pipe buffer, so this never blocks
	_, werr := w.WriteString(b.String())
	if cerr := w.Close(); werr != nil || cerr != nil {
		r.Close()
		return nil, apperr.Wrap(apperr.General, errors.Join(werr, cerr), "Failed to pass the client options.")
	}
	return r, nil
}

// tlsOptions returns option-file lines for the profile's tls option. MariaDB
// and MySQL client tools spell them differently, so the tool is asked which it is.
func tlsOptions(ctx context.Context, tool, mode string) string {
	res, _ := system.Run(ctx, system.RunOptions{}, tool, "--version")
	if res != nil && strings.Contains(res.Combined(), "MariaDB") {
		switch mode {
		case "true":
			return "ssl\nssl-verify-server-cert\n"
		case "skip-verify", "preferred":
			return "ssl\ndisable-ssl-verify-server-cert\n"
		}
		return "skip-ssl\n"
	}
	switch mode {
	case "true":
		return "ssl-mode=VERIFY_IDENTITY\n"
	case "skip-verify":
		return "ssl-mode=REQUIRED\n"
	case "preferred":
		return "ssl-mode=PREFERRED\n"
	}
	return "ssl-mode=DISABLED\n"
}

// countingWriter reports progress every progressEvery bytes.
type countingWriter struct {
	w     io.Writer
	n     int64
	next  int64
	sink  progress.Sink
	label string
}

func (cw *countingWriter) Write(p []byte) (int, error) {
	n, err := cw.w.Write(p)
	cw.add(n)
	return n, err
}

func (cw *countingWriter) add(n int) {
	cw.n += int64(n)
	if cw.n >= cw.next {
		cw.sink.Output(fmt.Sprintf("%s %d MB...", cw.label, cw.n>>20))
		cw.next = cw.n + progressEvery
	}
}

// countingReader is countingWriter for imports.
type countingReader struct {
	r io.Reader
	countingWriter
}

func (cr *countingReader) Read(p []byte) (int, error) {
	n, err := cr.r.Read(p)
	cr.add(n)
	return n, err
}

// tailBuffer keeps the last lines written to it (tool stderr for error details) and forwards each line to a sink.
type tailBuffer struct {
	mu    sync.Mutex
	lines []string
}

func (t *tailBuffer) add(line string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lines = append(t.lines, line)
	if len(t.lines) > 20 {
		t.lines = t.lines[len(t.lines)-20:]
	}
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.Join(t.lines, "\n")
}

// runTool runs a client tool with the option file and stdio wired up.
func (c *Conn) runTool(ctx context.Context, tool string, args []string, stdin io.Reader, stdout io.Writer, sink progress.Sink) error {
	cnf, err := c.defaultsFile(ctx, tool)
	if err != nil {
		return err
	}
	defer cnf.Close()

	tail := &tailBuffer{}
	stderr := progress.Writer(progress.Funcs{OnOutput: func(line string) {
		tail.add(line)
		sink.Output(line)
	}})
	cmd := exec.CommandContext(ctx, tool, append([]string{"--defaults-file=/dev/fd/3"}, args...)...)
	cmd.ExtraFiles = []*os.File{cnf} // fd 3
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err = cmd.Run()
	_ = stderr.Close()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return apperr.Wrap(apperr.General, ctx.Err(), "%s was canceled.", tool)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return apperr.Wrap(apperr.General, err, "%s failed with exit code %d.", tool, exitErr.ExitCode()).WithDetail(tail.String())
	}
	return apperr.Wrap(apperr.General, err, "Failed to run %s.", tool)
}

// Dump implements db.Conn (mariadb-dump | mysqldump --single-transaction --routines --triggers).
func (c *Conn) Dump(ctx context.Context, database string, w io.Writer, sink progress.Sink) error {
	if err := validName("database", database, 64); err != nil {
		return err
	}
	tool, err := findTool("mysqldump", "mariadb-dump", "mysqldump")
	if err != nil {
		return err
	}
	if err := c.requireDatabase(ctx, database); err != nil {
		return err
	}
	sink.Step(fmt.Sprintf("Dumping %s with %s...", database, tool))
	out := &countingWriter{w: w, sink: sink, label: "Written", next: progressEvery}
	args := []string{"--single-transaction", "--routines", "--triggers", "--hex-blob", "--no-tablespaces", database}
	if err := c.runTool(ctx, tool, args, nil, out, sink); err != nil {
		return err
	}
	sink.Step(fmt.Sprintf("Dumped %s (%.1f MB).", database, float64(out.n)/(1<<20)))
	return nil
}

// clientGuard returns the flag that stops the client from running client
// commands from its input (`\!` shell, `\.` source, ...), or "" when this
// client has none: --sandbox on MariaDB 10.5.25+ / 11.x, --system-command=OFF
// on MySQL 8.0.40+.
func clientGuard(ctx context.Context, tool string) string {
	res, err := system.Run(ctx, system.RunOptions{}, tool, "--help")
	if err != nil || res == nil {
		return ""
	}
	help := res.Combined()
	switch {
	case strings.Contains(help, "--sandbox"):
		return "--sandbox"
	case strings.Contains(help, "--system-command"):
		return "--system-command=OFF"
	}
	return ""
}

// Import implements db.Conn (mariadb | mysql <db> < r). The client runs with
// its client commands disabled, because a dump can contain `\! <shell command>`
// lines that would otherwise run as the importing user. A client that can't
// disable them is refused unless opts.AllowClientCommands is set.
func (c *Conn) Import(ctx context.Context, database string, r io.Reader, opts db.ImportOptions, sink progress.Sink) error {
	if err := validName("database", database, 64); err != nil {
		return err
	}
	tool, err := findTool("mariadb", "mariadb", "mysql")
	if err != nil {
		return err
	}
	if err := c.requireDatabase(ctx, database); err != nil {
		return err
	}
	args := []string{"--batch"}
	if guard := clientGuard(ctx, tool); guard != "" {
		args = append(args, guard)
	} else if !opts.AllowClientCommands {
		return apperr.BadArg("%s can't be told to ignore client commands, so an SQL file containing `\\! <command>` would run that shell command as you.", tool).
			WithHint("Upgrade the client (MariaDB 10.5.25+ or MySQL 8.0.40+), or pass --allow-client-commands if you trust the file.")
	} else {
		sink.Step(fmt.Sprintf("Warning: %s can't disable client commands; shell commands (\\!) in the file will run as you.", tool))
	}
	args = append(args, database)
	sink.Step(fmt.Sprintf("Importing into %s with %s...", database, tool))
	in := &countingReader{r: r, countingWriter: countingWriter{sink: sink, label: "Read", next: progressEvery}}
	if err := c.runTool(ctx, tool, args, in, io.Discard, sink); err != nil {
		return err
	}
	sink.Step(fmt.Sprintf("Imported %.1f MB into %s.", float64(in.n)/(1<<20), database))
	return nil
}
