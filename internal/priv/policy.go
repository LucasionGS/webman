package priv

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/history"
)

// The root side only touches paths in an allow list of directory families.
// Every access goes through an os.Root opened on the family (or configured
// root) the path falls under, so a symlink planted below it can never lead
// outside it. This is defence in depth: a user allowed to run the helper can
// still write nginx config, which is root-equivalent by itself.

// DefaultRoots are the directory families webman may change. Configured
// roots (Options.Roots) only count when they fall inside one of these or
// inside the invoking user's home directory.
var DefaultRoots = []string{
	"/etc/nginx",
	"/usr/share/nginx",
	"/usr/local/etc/nginx",
	"/usr/local/openresty",
	"/var/www",
	"/srv",
	"/var/log/nginx",
}

// readOnlyRoots may additionally be read through the helper (certbot writes
// /etc/letsencrypt itself).
var readOnlyRoots = []string{"/var/log", "/etc/letsencrypt"}

// neverWritable are webman's own root-side state; no request may touch them.
var neverWritable = []string{"/etc/webman", "/var/lib/webman"}

// userName is what a SUDO_USER may look like for its home to become a family.
var userName = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)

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

// checkDotfiles refuses any path element starting with "." (dotfiles, .ssh,
// .git…), except `.well-known` (ACME challenges).
func checkDotfiles(p string) error {
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") && part != ".well-known" {
			return apperr.BadArg("Refusing %s: webman never touches hidden files or directories (%s).", p, part)
		}
	}
	return nil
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

// policy holds the roots one executor accepts.
type policy struct {
	writeRoots []string // anchors for changes: DefaultRoots + configured roots in the home family + log roots
	readRoots  []string // writeRoots + readOnlyRoots
	families   []string // DefaultRoots, the home family and readOnlyRoots, plus their symlink-resolved forms
}

// newPolicy builds the roots. sudoUser is the invoking user (from sudo's own
// SUDO_USER, never from the request); their home is a family. roots and
// logPatterns come from the caller's config and are only accepted inside a family.
func newPolicy(roots, logPatterns []string, sudoUser string) *policy {
	pol := &policy{writeRoots: slices.Clone(DefaultRoots)}
	home := ""
	if sudoUser != "root" && userName.MatchString(sudoUser) {
		home = "/home/" + sudoUser
	}
	addRoot := func(r string) {
		if checkPathSyntax(r) != nil || checkDotfiles(r) != nil || inRoots(r, neverWritable) || inRoots(r, pol.writeRoots) {
			return
		}
		if home != "" && within(r, home) && r != home {
			pol.writeRoots = append(pol.writeRoots, r)
		}
	}
	for _, r := range roots {
		addRoot(r)
	}
	// Log patterns with a {domain} element may add a directory below /var/log
	// (e.g. /var/log/sites/{domain}/access.log → /var/log/sites).
	for _, p := range logPatterns {
		if !strings.Contains(p, "{domain}") {
			continue
		}
		for _, r := range RootsFromPatterns(p) {
			if within(r, "/var/log") && strings.Count(r, "/") >= 3 && checkDotfiles(r) == nil && !inRoots(r, pol.writeRoots) {
				pol.writeRoots = append(pol.writeRoots, r)
			}
			addRoot(r)
		}
	}
	pol.readRoots = append(slices.Clone(pol.writeRoots), readOnlyRoots...)

	fams := append(slices.Clone(DefaultRoots), readOnlyRoots...)
	if home != "" {
		fams = append(fams, home)
	}
	for _, f := range slices.Clone(fams) {
		if real, err := filepath.EvalSymlinks(f); err == nil && real != f {
			fams = append(fams, real)
		}
	}
	pol.families = fams
	return pol
}

// anchor returns the deepest root containing p.
func anchor(p string, roots []string) string {
	best := ""
	for _, r := range roots {
		if within(p, r) && len(r) > len(best) {
			best = r
		}
	}
	return best
}

// outside is the error for a path outside the managed directories.
func outside(p string) error {
	return apperr.BadArg("Refusing %s: it is outside the directories webman manages.", p).
		WithHint("Managed: %s, and web roots below your home directory.", strings.Join(DefaultRoots, ", "))
}

// checkWrite allows a change to p: clean syntax, no hidden elements, inside a
// write root and never inside webman's own state.
func (pol *policy) checkWrite(p string) error {
	if err := checkPathSyntax(p); err != nil {
		return err
	}
	if err := checkDotfiles(p); err != nil {
		return err
	}
	if inRoots(p, neverWritable) || anchor(p, pol.writeRoots) == "" {
		return outside(p)
	}
	return nil
}

// checkRead allows the helper to read p for an unprivileged caller.
func (pol *policy) checkRead(p string) error {
	if err := checkPathSyntax(p); err != nil {
		return err
	}
	if err := checkDotfiles(p); err != nil {
		return err
	}
	if inRoots(p, neverWritable) || anchor(p, pol.readRoots) == "" {
		return apperr.New(apperr.General, "Refusing to read %s as root: it is outside the directories webman manages.", p).
			WithHint("Read it yourself with sudo if you need it.")
	}
	return nil
}

// open checks p and returns the os.Root of its anchor plus p relative to it.
// For writes a missing anchor is created when its nearest existing ancestor
// is root-owned and not writable by others.
func (pol *policy) open(p string, write bool) (*os.Root, string, error) {
	roots := pol.readRoots
	check := pol.checkRead
	if write {
		roots, check = pol.writeRoots, pol.checkWrite
	}
	if err := check(p); err != nil {
		return nil, "", err
	}
	a := anchor(p, roots)
	root, err := pol.openAnchor(a, write)
	if err != nil {
		return nil, "", err
	}
	rel, err := filepath.Rel(a, p)
	if err != nil {
		_ = root.Close()
		return nil, "", err
	}
	return root, rel, nil
}

// resolver adapts open to history.Resolver (snapshots, restores and diffs
// use the write policy).
func (pol *policy) resolver() history.Resolver {
	return func(p string) (*os.Root, string, error) { return pol.open(p, true) }
}

// openAnchor opens a root directory: its symlinks are resolved once, the
// result must still lie in a family, and the resolved path is then opened
// element by element with O_NOFOLLOW, so a swap in between fails instead of escaping.
func (pol *policy) openAnchor(a string, create bool) (*os.Root, error) {
	real, err := filepath.EvalSymlinks(a)
	if errors.Is(err, fs.ErrNotExist) && create {
		if err = createAnchor(a); err == nil {
			real, err = filepath.EvalSymlinks(a)
		}
	}
	if err != nil {
		return nil, err
	}
	if !inRoots(real, pol.families) || inRoots(real, neverWritable) {
		return nil, apperr.BadArg("Refusing %s: it resolves to %s, outside the directories webman manages.", a, real)
	}
	return openDirNoFollow(real)
}

// createAnchor creates a missing root directory (root:root 0755) when its
// nearest existing ancestor is trusted.
func createAnchor(a string) error {
	parent := filepath.Dir(a)
	for {
		if _, err := os.Lstat(parent); err == nil {
			break
		}
		parent = filepath.Dir(parent)
	}
	if err := trustedFile(parent); err != nil {
		return apperr.Failed("Cannot create %s: %v.", a, err).WithHint("Create %s yourself first.", a)
	}
	return os.MkdirAll(a, 0o755)
}

// openDirNoFollow opens an absolute directory path without following any
// symlink on the way and returns it as an os.Root.
func openDirNoFollow(dir string) (*os.Root, error) {
	fd, err := syscall.Open("/", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(dir, "/"), "/") {
		if part == "" {
			continue
		}
		next, err := syscall.Openat(fd, part, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		_ = syscall.Close(fd)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: dir, Err: err}
		}
		fd = next
	}
	defer syscall.Close(fd)
	return os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", fd))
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

// checkSnapshot validates one recorded path before it is shown or restored:
// it must be writable under the policy and carry no setuid/setgid bits.
func (pol *policy) checkSnapshot(f history.FileSnapshot) error {
	if err := pol.checkWrite(f.Path); err != nil {
		return apperr.BadArg("History entry lists a path webman does not manage: %s.", f.Path)
	}
	switch f.Kind {
	case history.KindFile, history.KindSymlink:
		return checkMode(f.Path, history.FileMode(f.Mode), false)
	case history.KindDir:
		return checkMode(f.Path, history.FileMode(f.Mode), true)
	case history.KindMissing:
		return nil
	}
	return apperr.BadArg("History entry has an unknown kind %q for %s.", f.Kind, f.Path)
}

// trustedFile reports an error unless p (resolved) and every ancestor are
// owned by root and not writable by group or others. Used for files that
// commands load as root (`nginx -c`, binaries), helper.yaml and new anchors.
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
