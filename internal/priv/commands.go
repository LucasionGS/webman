package priv

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/system"
)

// searchPath is where the root side looks for allowlisted commands. The
// caller's PATH is never used.
var searchPath = []string{"/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin"}

// commandEnv is the whole environment of a privileged command.
var commandEnv = []string{
	"PATH=" + strings.Join(searchPath, ":"),
	"HOME=/root",
	"LANG=C.UTF-8",
	"TERM=dumb",
	"PAGER=cat",
	"SYSTEMD_PAGER=cat",
	"SYSTEMD_COLORS=0",
}

// maxCapture bounds CommandOutput.Output; streamed lines are not limited.
const maxCapture = 4 << 20

// resolveCommand checks a command against AllowedCommands and its argument
// rules, and returns the absolute path of a root-owned binary.
func resolveCommand(cmd Command, os_ system.OSInfo) (string, error) {
	if !AllowedCommands[cmd.Name] {
		return "", apperr.BadArg("Command %q is not allowed to run as root.", cmd.Name).
			WithHint("Allowed: %s.", strings.Join(allowedNames(), ", "))
	}
	for _, a := range cmd.Args {
		if strings.ContainsRune(a, 0) {
			return "", apperr.BadArg("An argument for %s contains a NUL byte.", cmd.Name)
		}
	}
	if check := argRules[cmd.Name]; check != nil {
		if err := check(cmd.Args); err != nil {
			return "", err
		}
	}
	if cmd.Dir != "" {
		if err := checkPathSyntax(cmd.Dir); err != nil {
			return "", err
		}
	}
	for _, dir := range searchPath {
		p := filepath.Join(dir, cmd.Name)
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
			continue
		}
		if err := trustedFile(p); err != nil {
			return "", apperr.Wrap(apperr.General, err, "Refusing to run %s as root: the binary is not root-owned and protected.", p)
		}
		return p, nil
	}
	return "", apperr.Missing(cmd.Name, os_.InstallHint(cmd.Name))
}

// allowedNames returns the sorted AllowedCommands keys.
func allowedNames() []string {
	var names []string
	for n, ok := range AllowedCommands {
		if ok {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return names
}

// argRules blocks arguments that would turn an allowlisted command into
// arbitrary code execution (hooks, alternate configs, inline directives).
var argRules = map[string]func(args []string) error{
	"nginx":      nginxArgs,
	"systemctl":  systemctlArgs,
	"certbot":    certbotArgs,
	"journalctl": journalctlArgs,
}

// refuse is the error for a blocked argument.
func refuse(name, arg, why string) error {
	return apperr.BadArg("Refusing to run %s with %q as root: %s.", name, arg, why)
}

// nginxArgs allows -t -T -q -v -V -h, -s <signal> and -c <root-owned file>.
// -g (inline directives such as load_module), -p and -e are refused.
func nginxArgs(args []string) error {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			return refuse("nginx", a, "unexpected argument")
		}
		for j := 1; j < len(a); j++ {
			switch c := a[j]; c {
			case 't', 'T', 'q', 'v', 'V', 'h', '?':
				continue
			case 's', 'c':
				val := a[j+1:]
				if val == "" {
					if i+1 >= len(args) {
						return refuse("nginx", a, "missing value")
					}
					i++
					val = args[i]
				}
				if c == 's' && !slices.Contains([]string{"stop", "quit", "reopen", "reload"}, val) {
					return refuse("nginx", val, "unknown signal")
				}
				if c == 'c' {
					if err := checkPathSyntax(val); err != nil {
						return err
					}
					if err := trustedFile(val); err != nil {
						return refuse("nginx", val, err.Error())
					}
				}
				j = len(a)
			default:
				return refuse("nginx", a, "only -t, -T, -q, -v, -V, -s and -c are allowed")
			}
		}
	}
	return nil
}

// systemctlVerbs are the systemctl commands webman may run.
var systemctlVerbs = []string{
	"start", "stop", "restart", "reload", "reload-or-restart", "try-restart", "try-reload-or-restart",
	"status", "is-active", "is-enabled", "is-failed", "enable", "disable", "show", "cat",
	"list-units", "list-unit-files", "list-timers", "daemon-reload",
}

// systemctlArgs allows the verbs above on unit names (never unit file paths)
// and refuses options that leave the local system manager.
func systemctlArgs(args []string) error {
	verb := ""
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			name, _, _ := strings.Cut(a, "=")
			if slices.Contains([]string{"--root", "--image", "-H", "--host", "-M", "--machine", "--user", "--global"}, name) ||
				(len(name) > 1 && name[1] != '-' && strings.ContainsAny(name[1:], "HM")) {
				return refuse("systemctl", a, "only the local system manager may be used")
			}
			continue
		}
		if verb == "" {
			verb = a
			if !slices.Contains(systemctlVerbs, verb) {
				return refuse("systemctl", a, "unsupported systemctl command")
			}
			continue
		}
		if strings.Contains(a, "/") {
			return refuse("systemctl", a, "unit files must be given by name, not path")
		}
	}
	if verb == "" {
		return apperr.BadArg("systemctl needs a command such as reload.")
	}
	return nil
}

// certbotArgs refuses hooks (shell commands run as root), alternate config
// and state directories and custom control binaries.
func certbotArgs(args []string) error {
	blocked := []string{"--config", "-c", "--config-dir", "--work-dir", "--logs-dir"}
	for i, a := range args {
		name, _, _ := strings.Cut(a, "=")
		switch {
		case strings.HasSuffix(name, "-hook"):
			return refuse("certbot", a, "hooks run shell commands as root")
		case strings.HasSuffix(name, "-ctl"):
			return refuse("certbot", a, "custom control binaries are not allowed")
		case slices.Contains(blocked, name):
			return refuse("certbot", a, "alternate certbot directories are not allowed")
		case name == "--nginx-server-root":
			val := strings.TrimPrefix(a, name+"=")
			if val == a {
				if i+1 >= len(args) {
					return refuse("certbot", a, "missing value")
				}
				val = args[i+1]
			}
			if err := trustedFile(val); err != nil {
				return refuse("certbot", val, err.Error())
			}
		}
	}
	return nil
}

// journalctlArgs refuses options that change the journal or write files.
func journalctlArgs(args []string) error {
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		if strings.HasPrefix(name, "--vacuum") || slices.Contains([]string{
			"--rotate", "--flush", "--sync", "--relinquish-var", "--smart-relinquish-var",
			"--setup-keys", "--update-catalog", "--cursor-file", "--new-id128",
		}, name) {
			return refuse("journalctl", a, "only reading the journal is allowed")
		}
	}
	return nil
}

// cappedBuffer keeps the first maxCapture bytes written to it.
type cappedBuffer struct {
	buf       bytes.Buffer
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := maxCapture - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	if c.buf.Len() >= maxCapture {
		c.truncated = true
	}
	return len(p), nil
}

// lockedWriter serialises writes from stdout and stderr copies.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// runCommand runs a resolved, allowlisted command as the current (root)
// user with a fixed environment, no shell and no stdin, streaming combined
// output lines to sink.
func runCommand(ctx context.Context, cmd Command, osInfo system.OSInfo, sink progress.Sink) (*CommandOutput, error) {
	bin, err := resolveCommand(cmd, osInfo)
	if err != nil {
		return nil, err
	}
	c := exec.CommandContext(ctx, bin, cmd.Args...)
	c.Args[0] = cmd.Name
	c.Env = commandEnv
	c.Dir = cmd.Dir
	if c.Dir == "" {
		c.Dir = "/"
	}
	capture := &cappedBuffer{}
	lines := progress.Writer(sink)
	out := &lockedWriter{w: io.MultiWriter(capture, lines)}
	c.Stdout, c.Stderr = out, out

	err = c.Run()
	_ = lines.Close()
	res := &CommandOutput{Argv: cmd.Argv(), ExitCode: 0, Output: capture.buf.String()}
	if capture.truncated {
		res.Output += "\n[output truncated]\n"
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitCode()
	default:
		return nil, apperr.Wrap(apperr.General, err, "Could not run %s.", cmd.Name)
	}
	return res, nil
}
