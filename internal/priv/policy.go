package priv

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/history"
)

// The root side refuses paths outside a small set of areas. This is defence
// in depth against bugs and careless input: a user allowed to run the helper
// can still write nginx config, which is root-equivalent by itself.

// DefaultRoots are the write roots every executor allows, on top of
// Options.Roots (derived from config).
var DefaultRoots = []string{
	"/etc/nginx",
	"/etc/letsencrypt",
	"/var/www",
	"/srv",
	"/var/log/nginx",
	"/usr/share/nginx",
}

// readOnlyRoots may additionally be read through the helper.
var readOnlyRoots = []string{"/var/log", "/etc/letsencrypt", "/etc/nginx"}

// forbiddenTrees are never written to, whatever the roots say.
var forbiddenTrees = []string{
	"/bin", "/boot", "/dev", "/lib", "/lib32", "/lib64", "/libx32", "/proc",
	"/root", "/run", "/sbin", "/sys", "/tmp", "/var/tmp", "/snap",
}

// protectedTrees may only be written below one of the listed subtrees.
var protectedTrees = map[string][]string{
	"/etc": {"/etc/nginx", "/etc/letsencrypt", "/etc/php", "/etc/webman"},
	"/usr": {"/usr/share/nginx", "/usr/local/nginx", "/usr/local/etc/nginx", "/usr/local/openresty"},
	"/var": {"/var/www", "/var/log", "/var/lib/webman", "/var/cache/nginx"},
}

// within reports whether p is root or below it.
func within(p, root string) bool {
	if root == "/" {
		return true
	}
	return p == root || strings.HasPrefix(p, root+"/")
}

// checkPathSyntax requires an absolute, clean path without NUL bytes or `..`.
func checkPathSyntax(p string) error {
	switch {
	case p == "":
		return apperr.BadArg("Empty path in a privileged request.")
	case strings.ContainsRune(p, 0):
		return apperr.BadArg("Path %q contains a NUL byte.", p)
	case !filepath.IsAbs(p):
		return apperr.BadArg("Path %q is not absolute; privileged operations need absolute paths.", p)
	case filepath.Clean(p) != p || slices.Contains(strings.Split(p, "/"), ".."):
		return apperr.BadArg("Path %q is not clean (contains `..`, `.`, `//` or a trailing slash).", p)
	}
	return nil
}

// checkSafe rejects system locations that webman never writes, whatever the
// configured roots are: system binaries and libraries, /etc outside the web
// server's dirs, dotfiles directly in a home directory, and SSH key dirs.
func checkSafe(p string) error {
	if err := checkPathSyntax(p); err != nil {
		return err
	}
	if p == "/" {
		return apperr.BadArg("Refusing to change /.")
	}
	for _, t := range forbiddenTrees {
		if within(p, t) {
			return apperr.BadArg("Refusing to change %s: webman never writes below %s.", p, t)
		}
	}
	for tree, allowed := range protectedTrees {
		if !within(p, tree) {
			continue
		}
		ok := false
		for _, a := range allowed {
			if within(p, a) {
				ok = true
				break
			}
		}
		if !ok {
			return apperr.BadArg("Refusing to change %s: below %s webman only writes to %s.", p, tree, strings.Join(allowed, ", "))
		}
	}
	parts := strings.Split(p, "/")
	if len(parts) >= 4 && parts[1] == "home" && strings.HasPrefix(parts[3], ".") {
		return apperr.BadArg("Refusing to change %s: webman never writes dotfiles in a home directory.", p)
	}
	if slices.Contains(parts, ".ssh") || slices.Contains(parts, ".gnupg") {
		return apperr.BadArg("Refusing to change %s: webman never writes key directories.", p)
	}
	return nil
}

// policy holds the roots one executor accepts.
type policy struct {
	writeRoots []string // cleaned roots plus their symlink-resolved forms
	readRoots  []string
	historyDir string
	err        error // invalid configuration; every privileged call fails with it
}

// newPolicy builds the roots from DefaultRoots plus extra (from config). An
// extra root must be absolute, at least two levels deep and pass checkSafe.
func newPolicy(extra []string, historyDir string) *policy {
	pol := &policy{historyDir: historyDir}
	roots := slices.Clone(DefaultRoots)
	for _, r := range extra {
		if r == "" {
			continue
		}
		if err := checkSafe(r); err != nil {
			pol.err = apperr.BadArg("Configured path %s cannot be managed by webman.", r).WithDetail(apperr.From(err).Message)
			return pol
		}
		if strings.Count(r, "/") < 2 {
			pol.err = apperr.BadArg("Configured path %s is too broad to be managed by webman; use a dedicated directory.", r)
			return pol
		}
		roots = append(roots, r)
	}
	if historyDir != "" {
		if err := checkSafe(historyDir); err != nil {
			pol.err = apperr.BadArg("The history directory %s is not allowed.", historyDir).
				WithDetail(apperr.From(err).Message).
				WithHint("Use the default: webman config set history.dir /var/lib/webman/history")
			return pol
		}
	}
	pol.writeRoots = withResolved(roots)
	pol.readRoots = withResolved(append(roots, readOnlyRoots...))
	return pol
}

// withResolved adds the symlink-resolved form of each root (e.g. /var/www → /data/www).
func withResolved(roots []string) []string {
	out := slices.Clone(roots)
	for _, r := range roots {
		if real, err := filepath.EvalSymlinks(r); err == nil && real != r {
			out = append(out, real)
		}
	}
	return out
}

// resolveParent resolves symlinks in the directories leading to p (not in p
// itself) using its deepest existing ancestor.
func resolveParent(p string) string {
	dir, rest := filepath.Dir(p), filepath.Base(p)
	for {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return p
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

// inRoots reports whether p is within one of roots.
func inRoots(p string, roots []string) bool {
	for _, r := range roots {
		if within(p, r) {
			return true
		}
	}
	return false
}

// checkWrite allows a change to p: syntax, safe location, inside a write
// root and outside the history dir, both as written and with the parent
// directories' symlinks resolved. Called before snapshotting and again right
// before each operation.
func (pol *policy) checkWrite(p string) error {
	if pol.err != nil {
		return pol.err
	}
	if err := checkSafe(p); err != nil {
		return err
	}
	real := resolveParent(p)
	for _, q := range []string{p, real} {
		if q != p {
			if err := checkSafe(q); err != nil {
				return apperr.BadArg("Refusing to change %s: it resolves through a symlink to %s.", p, q)
			}
		}
		if !inRoots(q, pol.writeRoots) {
			return apperr.BadArg("Refusing to change %s: it is outside the directories webman manages.", p).
				WithHint("Managed: %s, and the nginx, web root and log directories from your config.", strings.Join(DefaultRoots, ", "))
		}
		if pol.historyDir != "" && within(q, pol.historyDir) {
			return apperr.BadArg("Refusing to change %s inside the history directory.", p)
		}
	}
	return nil
}

// checkRead allows the helper to read p (symlinks fully resolved) for an unprivileged caller.
func (pol *policy) checkRead(p string) error {
	if pol.err != nil {
		return pol.err
	}
	if err := checkPathSyntax(p); err != nil {
		return err
	}
	real := p
	if r, err := filepath.EvalSymlinks(p); err == nil {
		real = r
	} else {
		real = resolveParent(p)
	}
	if !inRoots(p, pol.readRoots) || !inRoots(real, pol.readRoots) {
		return apperr.New(apperr.General, "Refusing to read %s as root: it is outside the directories webman manages.", p).
			WithHint("Read it yourself with sudo if you need it.")
	}
	if pol.historyDir != "" && (within(p, pol.historyDir) || within(real, pol.historyDir)) {
		return apperr.New(apperr.General, "Refusing to read %s: use `webman history` instead.", p)
	}
	return nil
}

// checkMode refuses modes that could create a privilege escalation: no
// setuid/setgid on files (setgid and sticky are fine on directories).
func checkMode(p string, mode fs.FileMode, dir bool) error {
	allowed := fs.ModePerm
	if dir {
		allowed |= fs.ModeSetgid | fs.ModeSticky
	}
	if mode&^allowed != 0 {
		return apperr.BadArg("Refusing mode %v for %s: only permission bits are allowed (no setuid/setgid on files).", mode, p)
	}
	return nil
}

// trustedFile reports an error unless p (resolved) and every ancestor are
// owned by root and not writable by group or others. Used for files that
// commands load as root (`nginx -c`, certbot's --nginx-server-root, binaries).
func trustedFile(p string) error {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return err
	}
	for q := real; ; q = filepath.Dir(q) {
		fi, err := os.Lstat(q)
		if err != nil {
			return err
		}
		uid, _ := history.Owner(fi)
		if uid != 0 {
			return fmt.Errorf("%s is not owned by root", q)
		}
		if fi.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s is writable by group or others", q)
		}
		if q == "/" {
			return nil
		}
	}
}

// errno classifies a filesystem error for the helper protocol.
func errno(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "not_exist"
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EACCES):
		return "permission"
	case errors.Is(err, fs.ErrExist):
		return "exist"
	}
	return ""
}

// errnoErr is the inverse of errno, so errors.Is works across the helper boundary.
func errnoErr(code string) error {
	switch code {
	case "not_exist":
		return fs.ErrNotExist
	case "permission":
		return fs.ErrPermission
	case "exist":
		return fs.ErrExist
	}
	return nil
}
