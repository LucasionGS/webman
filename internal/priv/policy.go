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

// Anchor kinds: how a root directory is opened.
const (
	anchorFixed = iota // a DefaultRoots or readOnlyRoots family; root-owned symlinks to it are resolved
	anchorHome         // a configured root below /home/$SUDO_USER; no symlink at any element
	anchorLog          // a log directory below /var/log from a log pattern; no symlinks, owned by the web user
)

// webUsers are the accounts nginx runs as on the supported distros.
var webUsers = []string{"www-data", "http", "nginx"}

// policy holds the roots one executor accepts.
type policy struct {
	writeRoots   map[string]int // anchor → kind, for changes
	readRoots    map[string]int // anchor → kind, for the helper's reads
	logTemplates []string       // log dirs with a {domain} element, e.g. /var/log/sites/{domain}
	home         string         // /home/$SUDO_USER, or ""
	writeReal    []string       // where a fixed write anchor may resolve to: DefaultRoots and their resolved forms
	readReal     []string       // the same for reads, plus readOnlyRoots
	webUIDs      []int          // uids of webUsers that exist
}

// newPolicy builds the roots. sudoUser is the invoking user (from sudo's own
// SUDO_USER, never from the request); configured roots below their home
// become write roots. logPatterns may add log directories below /var/log
// (see logRoot). Everything else in roots is already covered or ignored.
func newPolicy(roots, logPatterns []string, sudoUser string) *policy {
	pol := &policy{writeRoots: map[string]int{}, readRoots: map[string]int{}}
	for _, r := range DefaultRoots {
		pol.writeRoots[r] = anchorFixed
	}
	if sudoUser != "root" && userName.MatchString(sudoUser) {
		pol.home = "/home/" + sudoUser
	}
	for _, name := range webUsers {
		if uid, err := lookupUID(name, -1); err == nil && uid > 0 {
			pol.webUIDs = append(pol.webUIDs, uid)
		}
	}
	for _, r := range roots {
		if checkPathSyntax(r) != nil || checkDotfiles(r) != nil || pol.home == "" {
			continue
		}
		if within(r, pol.home) && r != pol.home {
			pol.writeRoots[r] = anchorHome
		}
	}
	for _, p := range logPatterns {
		pol.addLogPattern(p)
	}
	for r, kind := range pol.writeRoots {
		if kind != anchorLog {
			pol.readRoots[r] = kind
		}
	}
	for _, r := range readOnlyRoots {
		pol.readRoots[r] = anchorFixed
	}
	pol.writeReal = withResolved(DefaultRoots)
	pol.readReal = withResolved(append(slices.Clone(DefaultRoots), readOnlyRoots...))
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

// addLogPattern accepts a log path pattern with a {domain} element. Its
// directory is either inside /var/log/nginx (already managed), a per-site
// template like /var/log/sites/{domain} (each concrete dir must be missing
// or owned by the web user when used), or a fixed dir below /var/log that
// does not exist yet or is owned by the web user. A root-owned dir such as
// /var/log/audit never qualifies.
func (pol *policy) addLogPattern(p string) {
	if !strings.Contains(p, "{domain}") || checkPathSyntax(p) != nil || checkDotfiles(p) != nil {
		return
	}
	dir := filepath.Dir(p)
	if !within(dir, "/var/log") || dir == "/var/log" || within(dir, "/var/log/nginx") {
		return
	}
	if strings.Contains(dir, "{") {
		pol.logTemplates = append(pol.logTemplates, dir)
		return
	}
	if fi, err := os.Lstat(dir); err == nil && !pol.webOwned(fi) {
		return
	}
	pol.writeRoots[dir] = anchorLog
}

// webOwned reports whether fi is a real directory owned by the web user.
func (pol *policy) webOwned(fi fs.FileInfo) bool {
	uid, _ := history.Owner(fi)
	return fi.IsDir() && fi.Mode()&fs.ModeSymlink == 0 && slices.Contains(pol.webUIDs, uid)
}

// templateAnchor returns the concrete per-site log dir for p when p lies
// below a log template, e.g. /var/log/sites/a.com for /var/log/sites/a.com/access.log.
func (pol *policy) templateAnchor(p string) string {
	parts := strings.Split(p, "/")
	for _, t := range pol.logTemplates {
		tparts := strings.Split(t, "/")
		if len(parts) < len(tparts) {
			continue
		}
		ok := true
		for i, tp := range tparts {
			if !strings.Contains(tp, "{domain}") {
				ok = tp == parts[i]
			} else {
				pre, suf, _ := strings.Cut(tp, "{domain}")
				dom := strings.TrimSuffix(strings.TrimPrefix(parts[i], pre), suf)
				ok = strings.HasPrefix(parts[i], pre) && strings.HasSuffix(parts[i], suf) && domainName.MatchString(dom)
			}
			if !ok {
				break
			}
		}
		if ok {
			return strings.Join(parts[:len(tparts)], "/")
		}
	}
	return ""
}

// domainName is what a {domain} element may expand to.
var domainName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)

// anchor returns the deepest root containing p and its kind ("" when none).
func (pol *policy) anchor(p string, write bool) (string, int) {
	roots := pol.readRoots
	if write {
		roots = pol.writeRoots
	}
	best, kind := "", 0
	for r, k := range roots {
		if within(p, r) && len(r) > len(best) {
			best, kind = r, k
		}
	}
	if write {
		if t := pol.templateAnchor(p); t != "" && len(t) > len(best) {
			best, kind = t, anchorLog
		}
	}
	return best, kind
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
	if a, _ := pol.anchor(p, true); inRoots(p, neverWritable) || a == "" {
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
	if a, _ := pol.anchor(p, false); inRoots(p, neverWritable) || a == "" {
		return apperr.New(apperr.General, "Refusing to read %s as root: it is outside the directories webman manages.", p).
			WithHint("Read it yourself with sudo if you need it.")
	}
	return nil
}

// open checks p and returns a Loc for it: its anchor is opened (see
// openAnchor), then everything below it is resolved without following any
// symlink. create makes missing anchors and parent directories (writes only).
// A missing path without create returns an error matching fs.ErrNotExist.
func (pol *policy) open(p string, write, create bool) (*history.Loc, error) {
	check := pol.checkRead
	if write {
		check = pol.checkWrite
	}
	if err := check(p); err != nil {
		return nil, err
	}
	a, kind := pol.anchor(p, write)
	base, real, err := pol.openAnchor(a, kind, write, create && write)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	if p == a {
		// The anchor itself (snapshots, mkdir, chown): open its parent, then name it.
		parentPath := filepath.Dir(real)
		parent, err := openDirNoFollow(parentPath)
		if err != nil {
			return nil, err
		}
		defer parent.Close()
		return history.NewLoc(parent, parentPath, filepath.Base(real), false)
	}
	rel, err := filepath.Rel(a, p)
	if err != nil {
		return nil, err
	}
	return history.NewLoc(base, real, rel, create && write)
}

// resolver adapts open to history.Resolver (snapshots, restores and diffs
// use the write policy).
func (pol *policy) resolver() history.Resolver {
	return func(p string, create bool) (*history.Loc, error) { return pol.open(p, true, create) }
}

// openAnchor opens a root directory and returns it with its real path.
//   - fixed: root-owned symlinks are resolved once; the result must lie in a
//     DefaultRoots family (for writes; read-only families count for reads).
//   - home: opened as written, no symlink at any element, inside /home/$SUDO_USER.
//   - log: opened as written, no symlinks, and it must be owned by the web
//     user; a missing one is created owned by the web user.
//
// The real path is then opened element by element with O_NOFOLLOW, so a swap
// in between fails instead of escaping.
func (pol *policy) openAnchor(a string, kind int, write, create bool) (*os.File, string, error) {
	real := a
	switch kind {
	case anchorFixed:
		r, err := filepath.EvalSymlinks(a)
		if errors.Is(err, fs.ErrNotExist) && create {
			if err = createAnchor(a, -1, -1); err == nil {
				r, err = filepath.EvalSymlinks(a)
			}
		}
		if err != nil {
			return nil, "", err
		}
		allowed := pol.readReal
		if write {
			allowed = pol.writeReal
		}
		if !inRoots(r, allowed) || inRoots(r, neverWritable) {
			return nil, "", apperr.BadArg("Refusing %s: it resolves to %s, outside the directories webman may change.", a, r)
		}
		real = r
	case anchorHome:
		if pol.home == "" || !within(a, pol.home) {
			return nil, "", outside(a)
		}
	case anchorLog:
		fi, err := os.Lstat(a)
		if errors.Is(err, fs.ErrNotExist) && create && len(pol.webUIDs) > 0 {
			err = createAnchor(a, pol.webUIDs[0], -1)
			if err == nil {
				fi, err = os.Lstat(a)
			}
		}
		if err != nil {
			return nil, "", err
		}
		if !pol.webOwned(fi) {
			return nil, "", apperr.BadArg("Refusing %s: a log directory below /var/log must be owned by the web server user (%s).", a, strings.Join(webUsers, ", "))
		}
	}
	f, err := openDirNoFollow(real)
	if err != nil {
		return nil, "", err
	}
	return f, real, nil
}

// createAnchor creates a missing root directory (0755) when its nearest
// existing ancestor is trusted, owned by uid/gid (-1 = root).
func createAnchor(a string, uid, gid int) error {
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
	if err := os.MkdirAll(a, 0o755); err != nil {
		return err
	}
	if uid >= 0 {
		return os.Lchown(a, uid, gid)
	}
	return nil
}

// openDirNoFollow opens an absolute directory path without following any
// symlink on the way.
func openDirNoFollow(dir string) (*os.File, error) {
	base, err := os.Open("/")
	if err != nil {
		return nil, err
	}
	defer base.Close()
	return history.OpenDirBeneath(base, "/", strings.TrimPrefix(dir, "/"), false)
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
