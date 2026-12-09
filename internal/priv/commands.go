package priv

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
func (pol *policy) resolveCommand(cmd Command, osInfo system.OSInfo) (string, error) {
	if !AllowedCommands[cmd.Name] {
		return "", apperr.BadArg("Command %q is not allowed to run as root.", cmd.Name).
			WithHint("Allowed: %s.", strings.Join(allowedNames(), ", "))
	}
	for _, a := range cmd.Args {
		if strings.ContainsRune(a, 0) {
			return "", apperr.BadArg("An argument for %s contains a NUL byte.", cmd.Name)
		}
	}
	if check := pol.argRules(cmd.Name); check != nil {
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
	return "", apperr.Missing(cmd.Name, osInfo.InstallHint(cmd.Name))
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

// argRules returns the argument check that blocks arguments that would turn an allowlisted command into
// arbitrary code execution (hooks, alternate configs, inline directives).
func (pol *policy) argRules(name string) func(args []string) error {
	switch name {
	case "nginx":
		return nginxArgs
	case "systemctl":
		return systemctlArgs
	case "certbot":
		return pol.certbotArgs
	case "journalctl":
		return journalctlArgs
	}
	return nil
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
var systemctlVerbs = []string{"start", "stop", "restart", "reload", "status", "is-active", "show"}

// systemctlUnit matches the units webman manages.
var systemctlUnit = regexp.MustCompile(`^(nginx|php[0-9.]*-fpm|mariadb|mysql)(\.service)?$|^certbot(\.service|\.timer)?$`)

// systemctlArgs allows one verb from systemctlVerbs on the managed units, plus
// a few output options.
func systemctlArgs(args []string) error {
	verb := ""
	units := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			switch {
			case slices.Contains([]string{"--quiet", "-q", "--no-pager", "--no-block", "--value", "--plain", "--no-legend", "--full"}, a):
			case strings.HasPrefix(a, "--property=") && a != "--property=":
			case a == "-p" && i+1 < len(args):
				i++
			default:
				return refuse("systemctl", a, "unsupported option")
			}
			continue
		}
		if verb == "" {
			if !slices.Contains(systemctlVerbs, a) {
				return refuse("systemctl", a, "only "+strings.Join(systemctlVerbs, ", ")+" are allowed")
			}
			verb = a
			continue
		}
		if !systemctlUnit.MatchString(a) {
			return refuse("systemctl", a, "only the nginx, php-fpm, certbot and MariaDB/MySQL units are managed")
		}
		units++
	}
	if verb == "" || units == 0 {
		return apperr.BadArg("systemctl needs a command and a unit, e.g. `reload nginx`.")
	}
	return nil
}

// certbotCommands are the certbot subcommands webman runs.
var certbotCommands = []string{"certonly", "renew", "delete", "certificates"}

// certbotFlags are the allowed certbot options without a value.
var certbotFlags = []string{
	"--nginx", "--webroot", "-n", "--non-interactive", "--agree-tos", "--no-eff-email", "--expand",
	"--dry-run", "--staging", "--redirect", "--no-redirect", "--keep-until-expiring", "--force-renewal", "--quiet",
	"--no-random-sleep-on-renew", // only skips the delay certbot adds without a TTY
}

// certbotValues are the allowed certbot options with a value, and the value's shape.
var certbotValues = map[string]*regexp.Regexp{
	"-d":             regexp.MustCompile(`^[A-Za-z0-9*][A-Za-z0-9*.,-]*$`),
	"--domains":      regexp.MustCompile(`^[A-Za-z0-9*][A-Za-z0-9*.,-]*$`),
	"--cert-name":    regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`),
	"-m":             regexp.MustCompile(`^[^\s@-][^\s@]*@[^\s@]+$`),
	"--email":        regexp.MustCompile(`^[^\s@-][^\s@]*@[^\s@]+$`),
	"--server":       regexp.MustCompile(`^https://[A-Za-z0-9.:/_-]+$`),
	"-w":             nil, // a managed path, checked with the write policy
	"--webroot-path": nil,
}

// certbotArgs is an exact-match allowlist: one subcommand from
// certbotCommands, options from certbotFlags and certbotValues (long options
// also as --opt=value). Anything else, including abbreviations, is refused.
func (pol *policy) certbotArgs(args []string) error {
	sub := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			if sub != "" || !slices.Contains(certbotCommands, a) {
				return refuse("certbot", a, "only one of "+strings.Join(certbotCommands, ", ")+" is allowed")
			}
			sub = a
			continue
		}
		if slices.Contains(certbotFlags, a) {
			continue
		}
		name, val, hasVal := strings.Cut(a, "=")
		shape, ok := certbotValues[name]
		if !ok || (hasVal && !strings.HasPrefix(name, "--")) {
			return refuse("certbot", a, "option not allowed")
		}
		if !hasVal {
			if i+1 >= len(args) {
				return refuse("certbot", a, "missing value")
			}
			i++
			val = args[i]
		}
		if shape != nil && !shape.MatchString(val) {
			return refuse("certbot", val, "invalid value for "+name)
		}
		if shape == nil {
			if err := pol.checkWrite(val); err != nil {
				return err
			}
		}
	}
	if sub == "" {
		return apperr.BadArg("certbot needs a subcommand: %s.", strings.Join(certbotCommands, ", "))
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
func (pol *policy) runCommand(ctx context.Context, cmd Command, osInfo system.OSInfo, sink progress.Sink) (*CommandOutput, error) {
	bin, err := pol.resolveCommand(cmd, osInfo)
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
