package templates

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	osuser "os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"text/template"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/nginx/parser"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/system"
	"github.com/LucasionGS/webman/internal/webserver"
)

// RenderContext is the data passed to vhost.conf.tmpl, variable defaults,
// init steps and database env values (text/template).
//
//	server_name {{ .Domain }}{{ range .Aliases }} {{ . }}{{ end }};
//	root {{ .Root }}/{{ .Vars.root_subdir }};
//	fastcgi_pass unix:{{ .PhpSocket }};
//
// Template funcs: `detect` (map of detected host facts, e.g. {{ detect.php_latest }}),
// `var` ({{ var "name" }}), `default`, `quote` (nginx argument quoting), `slug` (name → identifier, e.g. for nginx variable names), `shquote` (POSIX shell quoting).
type RenderContext struct {
	Domain       string            `json:"domain"`
	Aliases      []string          `json:"aliases"`
	Root         string            `json:"root"`       // site web root (config.SiteRoot)
	LogDir       string            `json:"log_dir"`    // dir of AccessLog
	AccessLog    string            `json:"access_log"` // config.AccessLog
	ErrorLog     string            `json:"error_log"`  // config.ErrorLog
	NginxDir     string            `json:"nginx_dir"`  // config.Nginx.ConfDir
	PhpSocket    string            `json:"php_socket"` // config.PHPSocket(Vars.php_version)
	UpstreamPort int               `json:"upstream_port"`
	User         string            `json:"user"`  // invoking user (owner of the web root on --init)
	Group        string            `json:"group"` // web group
	Vars         map[string]string `json:"vars"`  // manifest variables + --var k=v
	DB           *DBInfo           `json:"db"`    // nil unless provisioned
	Detect       map[string]string `json:"detect"`
}

// DBInfo is the provisioned database for `.DB` in templates (from db.Provisioned, copied by app).
type DBInfo struct {
	Engine   string `json:"engine"`
	Name     string `json:"name"`
	User     string `json:"user"`
	Password string `json:"password"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Socket   string `json:"socket,omitempty"`
}

// PromptFunc asks the user for a variable. nil means non-interactive: use defaults, fail on required ones.
type PromptFunc func(v Variable, def string) (string, error)

var (
	phpVersionPattern = regexp.MustCompile(`php-?(\d+(?:\.\d+)*)`)
	domainPattern     = regexp.MustCompile(`^(?i:[a-z0-9]([a-z0-9-]*[a-z0-9])?)(\.(?i:[a-z0-9]([a-z0-9-]*[a-z0-9])?))*$`)
	aliasPattern      = regexp.MustCompile(`^(\*\.)?(?i:[a-z0-9]([a-z0-9-]*[a-z0-9])?)(\.(?i:[a-z0-9]([a-z0-9-]*[a-z0-9])?))*$`)
	nonIdentifier     = regexp.MustCompile(`[^a-z0-9]+`)
	nginxPlainArg     = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)
)

// Detect returns host facts for `detect` (php_latest, php_socket, web_user, web_group, os_family...).
// Every key is always present; a fact that could not be found is "".
func (s *Service) Detect(ctx context.Context) map[string]string {
	latest := s.cfg.PHP.DefaultVersion
	if latest == "" {
		latest = latestPHPVersion()
	}
	socket := s.cfg.PHPSocket(latest)
	if _, err := os.Stat(socket); err != nil && latest != "" {
		// The configured pattern does not point at a socket: fall back to the Debian-style one on disk.
		if found, _ := filepath.Glob("/run/php/php" + latest + "-fpm.sock"); len(found) > 0 {
			socket = found[0]
		}
	}
	user, group := s.cfg.Web.User, s.cfg.Web.Group
	if user == "" || group == "" {
		du, dg := system.DetectWebAccount()
		if user == "" {
			user = du
		}
		if group == "" {
			group = dg
		}
	}
	return map[string]string{
		"php_latest": latest,
		"php_socket": socket,
		"web_user":   user,
		"web_group":  group,
		"os_family":  string(s.os.Family),
		"os_id":      s.os.ID,
	}
}

// latestPHPVersion returns the highest PHP-FPM version found from sockets and binaries ("" = none, or unversioned).
func latestPHPVersion() string {
	var candidates []string
	for _, pattern := range []string{"/run/php/php*-fpm.sock", "/usr/sbin/php-fpm*", "/usr/local/sbin/php-fpm*"} {
		matches, _ := filepath.Glob(pattern)
		candidates = append(candidates, matches...)
	}
	latest := ""
	for _, c := range candidates {
		if m := phpVersionPattern.FindStringSubmatch(filepath.Base(c)); m != nil && (latest == "" || versionLess(latest, m[1])) {
			latest = m[1]
		}
	}
	return latest
}

// versionLess compares dotted numeric versions ("8.3" < "8.10").
func versionLess(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// NewContext builds the RenderContext with the built-in variables for a new
// site. Domain and aliases are validated here, since they end up in the vhost.
func (s *Service) NewContext(ctx context.Context, domain string, aliases []string) (*RenderContext, error) {
	if !domainPattern.MatchString(domain) || len(domain) > 253 {
		return nil, apperr.BadArg("Invalid domain: %q.", domain).WithHint("Use a host name such as example.com (letters, digits, dots and dashes).")
	}
	for _, a := range aliases {
		if !aliasPattern.MatchString(a) {
			return nil, apperr.BadArg("Invalid alias: %q.", a).WithHint("Use a host name such as www.example.com, or a wildcard such as *.example.com.")
		}
	}
	detect := s.Detect(ctx)
	user := invokingUser(detect["web_user"])
	access := s.cfg.AccessLog(domain)
	rc := &RenderContext{
		Domain:    domain,
		Aliases:   append([]string{}, aliases...),
		Root:      s.cfg.SiteRoot(domain),
		LogDir:    filepath.Dir(access),
		AccessLog: access,
		ErrorLog:  s.cfg.ErrorLog(domain),
		NginxDir:  s.cfg.Nginx.ConfDir,
		PhpSocket: detect["php_socket"],
		User:      user,
		Group:     detect["web_group"],
		Vars:      map[string]string{},
		Detect:    detect,
	}
	return rc, nil
}

// invokingUser is the user who owns the project files and runs the init steps:
// the current user, or $SUDO_USER when running as root. Root itself is never
// used; fallback (the web user) takes its place.
func invokingUser(fallback string) string {
	name := ""
	if os.Geteuid() == 0 {
		name = os.Getenv("SUDO_USER")
	} else if u, err := osuser.Current(); err == nil {
		name = u.Username
	}
	if name == "" || name == "root" {
		return fallback
	}
	return name
}

//#region Rendering

// funcs is the template function map for one render.
func funcs(rc *RenderContext) template.FuncMap {
	return template.FuncMap{
		"detect": func() map[string]string { return rc.Detect },
		"var": func(name string) (string, error) {
			v, ok := rc.Vars[name]
			if !ok {
				return "", fmt.Errorf("unknown variable %q", name)
			}
			return v, nil
		},
		"default": func(def, val string) string {
			if val == "" {
				return def
			}
			return val
		},
		"quote":   nginxQuote,
		"slug":    slug,
		"shquote": shquote,
	}
}

// slug turns a name into an identifier: "my-site.example.com" → "my_site_example_com" (for nginx variable names).
func slug(v string) string {
	return strings.Trim(nonIdentifier.ReplaceAllString(strings.ToLower(v), "_"), "_")
}

// shquote quotes a value as one POSIX shell word (single quotes, embedded single quotes escaped). Use it for every
// value rendered into an init step's `run`. Secrets must not be rendered there
// at all: read them from the WEBMAN_DB_* environment variables instead.
func shquote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// nginxQuote quotes a value as one nginx argument when it needs it.
func nginxQuote(v string) string {
	if nginxPlainArg.MatchString(v) {
		return v
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
}

// renderText renders a template text. what names it in error messages.
func renderText(rc *RenderContext, what, text string) (string, error) {
	tmpl, err := template.New(what).Funcs(funcs(rc)).Option("missingkey=error").Parse(text)
	if err != nil {
		return "", apperr.Failed("Template error in %s: %v", what, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, rc); err != nil {
		return "", apperr.Failed("Template error in %s: %v", what, err)
	}
	return buf.String(), nil
}

// ResolveVars fills manifest variables: given (--var) wins, else prompt (when
// non-nil), else the rendered default. Unknown given names are BadArgs.
func (s *Service) ResolveVars(t *Template, rc *RenderContext, given map[string]string, prompt PromptFunc) (map[string]string, error) {
	known := map[string]bool{}
	names := make([]string, 0, len(t.Variables))
	for _, v := range t.Variables {
		known[v.Name] = true
		names = append(names, v.Name)
	}
	var unknown []string
	for k := range given {
		if !known[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		err := apperr.BadArg("Unknown variable %s for template %s.", strings.Join(unknown, ", "), t.Ref)
		if len(names) == 0 {
			return nil, err.WithHint("This template has no variables.")
		}
		return nil, err.WithHint("Its variables: %s.", strings.Join(names, ", "))
	}

	vars := map[string]string{}
	rc.Vars = vars // filled in manifest order, so defaults can use earlier variables
	for _, v := range t.Variables {
		val, isGiven := given[v.Name]
		if !isGiven {
			def, err := renderText(rc, "the default of variable "+v.Name, v.Default)
			if err != nil {
				return nil, err
			}
			val = def
			if prompt != nil && (v.Prompt != "" || (def == "" && v.Required)) {
				if val, err = prompt(v, def); err != nil {
					return nil, err
				}
			}
		}
		if val == "" && v.Required {
			return nil, apperr.BadArg("Missing required variable: %s.", v.Name).
				WithHint("Pass it with --var %s=VALUE.", v.Name)
		}
		if len(v.Choices) > 0 && val != "" && !contains(v.Choices, val) {
			return nil, apperr.BadArg("Invalid value %q for variable %s.", val, v.Name).
				WithHint("Choose one of: %s.", strings.Join(v.Choices, ", "))
		}
		vars[v.Name] = val
	}

	// Variables that feed built-ins.
	if v := vars["php_version"]; v != "" {
		rc.PhpSocket = s.cfg.PHPSocket(v)
	}
	if v, ok := vars["upstream_port"]; ok && v != "" {
		port, err := strconv.Atoi(v)
		if err != nil || port < 1 || port > 65535 {
			return nil, apperr.BadArg("Invalid value %q for variable upstream_port.", v).WithHint("Use a port number from 1 to 65535.")
		}
		rc.UpstreamPort = port
	}
	return vars, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// RenderVhost renders vhost.conf.tmpl and prepends the marker comment
// (webserver.MarkerPrefix + "template=<ref>").
func (s *Service) RenderVhost(t *Template, rc *RenderContext) ([]byte, error) {
	src, err := fs.ReadFile(t.FS, VhostFile)
	if err != nil {
		return nil, apperr.Failed("Template %s has no %s.", t.Ref, VhostFile).WithHint("Check it with `webman template validate`.")
	}
	body, err := renderText(rc, t.Ref+"/"+VhostFile, string(src))
	if err != nil {
		return nil, err
	}
	out := []byte(webserver.MarkerPrefix + "template=" + t.Ref + "\n" + strings.TrimLeft(body, "\n"))
	if !bytes.HasSuffix(out, []byte("\n")) {
		out = append(out, '\n')
	}
	if _, err := parser.Parse(rc.Domain, out); err != nil {
		return nil, apperr.Invalid(err.Error(), "The vhost rendered by template %s is not valid nginx config, so nothing was written.", t.Ref).
			WithHint("Fix %s in the template, or check it with `webman template validate`.", VhostFile)
	}
	return out, nil
}

//#endregion

//#region Scaffold and init

// account is the user the project files belong to and init steps run as.
type account struct {
	user     *osuser.User
	uid, gid int
	groups   []uint32
}

// account resolves rc.User and rc.Group. Root is refused.
func (rc *RenderContext) account() (*account, error) {
	if rc.User == "" || rc.User == "root" {
		return nil, apperr.Failed("Cannot create project files as root.").
			WithHint("Run webman as a normal user, or as root with sudo so the invoking user is known.")
	}
	u, err := osuser.Lookup(rc.User)
	if err != nil {
		return nil, apperr.Failed("Unknown user: %s.", rc.User)
	}
	a := &account{user: u}
	a.uid, _ = strconv.Atoi(u.Uid)
	a.gid, _ = strconv.Atoi(u.Gid)
	if rc.Group != "" {
		g, err := osuser.LookupGroup(rc.Group)
		if err != nil {
			return nil, apperr.Failed("Unknown group: %s.", rc.Group).WithHint("Set the web group with `webman config set web.group <group>`.")
		}
		a.gid, _ = strconv.Atoi(g.Gid)
	}
	if ids, err := u.GroupIds(); err == nil {
		for _, id := range ids {
			if n, err := strconv.Atoi(id); err == nil {
				a.groups = append(a.groups, uint32(n))
			}
		}
	}
	return a, nil
}

// Exit codes of the file helper scripts below.
const (
	exitNotFound = 2
	exitSkipped  = 3
	exitSymlink  = 4
)

// sh runs a short `sh -c` script as the account and returns its stdout and exit code.
// All writes into the web root go through here: when webman runs as root the
// script runs with the account's credentials, so symlinks planted inside a
// project directory cannot make root read or write files outside of it.
func (a *account) sh(ctx context.Context, stdin []byte, script string, args ...string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, "sh", append([]string{"-c", script, "sh"}, args...)...)
	cmd.Dir = "/"
	cmd.Stdin = bytes.NewReader(stdin)
	if err := a.drop(cmd); err != nil {
		return nil, 0, err
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return stdout.Bytes(), 0, nil
	case errors.As(err, &exitErr):
		if code := exitErr.ExitCode(); code == exitNotFound || code == exitSkipped || code == exitSymlink {
			return stdout.Bytes(), code, nil
		}
		return nil, exitErr.ExitCode(), errors.New(strings.TrimSpace(stderr.String()))
	}
	return nil, 0, err
}

// drop makes cmd run as the account when webman runs as another user (root).
func (a *account) drop(cmd *exec.Cmd) error {
	cmd.Env = os.Environ()
	if os.Geteuid() == a.uid {
		return nil
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("cannot run as %s without root", a.user.Username)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(a.uid), Gid: uint32(a.gid), Groups: a.groups}}
	cmd.Env = append(cmd.Env, "HOME="+a.user.HomeDir, "USER="+a.user.Username, "LOGNAME="+a.user.Username)
	return nil
}

// mkdir creates dir (and parents) group-writable, refusing a symlink at dir.
// An existing directory is left alone, and no chmod is done: the setgid bit
// comes from the parent, and an unprivileged chmod would strip it again.
func (a *account) mkdir(ctx context.Context, dir string) error {
	_, code, err := a.sh(ctx, nil, `[ -L "$1" ] && exit 4; [ -d "$1" ] && exit 0; umask 002; mkdir -p -- "$1"`, dir)
	if code == exitSymlink {
		return apperr.Failed("Refusing to use %s: it is a symlink.", dir)
	}
	if err != nil {
		return apperr.Failed("Failed to create %s: %v", dir, err)
	}
	return nil
}

// readFile returns the content of a file, or fs.ErrNotExist. A symlink is refused.
func (a *account) readFile(ctx context.Context, path string) ([]byte, error) {
	out, code, err := a.sh(ctx, nil, `[ -L "$1" ] && exit 4; [ -e "$1" ] || exit 2; cat -- "$1"`, path)
	switch {
	case code == exitSymlink:
		return nil, apperr.Failed("Refusing to read %s: it is a symlink.", path)
	case code == exitNotFound:
		return nil, fs.ErrNotExist
	case err != nil:
		return nil, apperr.Failed("Failed to read %s: %v", path, err)
	}
	return out, nil
}

// writeFile writes data to path. A new file gets mode; an existing one keeps
// its mode. With skipExisting an existing file is left alone (written = false).
// A symlink is refused.
func (a *account) writeFile(ctx context.Context, path string, data []byte, mode string, skipExisting bool) (written bool, err error) {
	skip := "no"
	if skipExisting {
		skip = "yes"
	}
	script := `[ -L "$1" ] && exit 4
[ -e "$1" ] && [ "$3" = yes ] && exit 3
umask 0
[ -e "$1" ] || { : > "$1" && chmod "$2" "$1"; } || exit 1
cat > "$1"`
	_, code, err := a.sh(ctx, data, script, path, mode, skip)
	switch {
	case code == exitSymlink:
		return false, apperr.Failed("Refusing to write %s: it is a symlink.", path)
	case code == exitSkipped:
		return false, nil
	case err != nil:
		return false, apperr.Failed("Failed to write %s: %v", path, err)
	}
	return true, nil
}

// rootDirMode is the web root mode: group-writable with the group inherited by new files.
const rootDirMode = 0o775 | fs.ModeSetgid

// Scaffold creates rc.Root through priv (owned by rc.User:rc.Group) and copies files/ into it (rendering *.tmpl files).
func (s *Service) Scaffold(ctx context.Context, t *Template, rc *RenderContext, sink progress.Sink) error {
	sink = progress.Or(sink)
	acct, err := rc.account()
	if err != nil {
		return err
	}
	sink.Step(fmt.Sprintf("Creating web root %s...", rc.Root))
	tx := priv.NewTransaction("site.create-root", "Create web root of "+rc.Domain).
		Mkdir(rc.Root, rootDirMode, rc.User, rc.Group)
	if _, err := s.exec.Apply(ctx, tx); err != nil {
		return err
	}
	if _, err := fs.Stat(t.FS, FilesDir); err != nil {
		return nil
	}
	sink.Step("Copying the template files...")
	return fs.WalkDir(t.FS, FilesDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, FilesDir), "/")
		if rel == "" {
			return nil
		}
		dest := filepath.Join(rc.Root, filepath.FromSlash(rel))
		if d.IsDir() {
			return acct.mkdir(ctx, dest)
		}
		data, err := fs.ReadFile(t.FS, p)
		if err != nil {
			return err
		}
		if strings.HasSuffix(dest, ".tmpl") {
			dest = strings.TrimSuffix(dest, ".tmpl")
			text, err := renderText(rc, t.Ref+"/"+p, string(data))
			if err != nil {
				return err
			}
			data = []byte(text)
		}
		mode := "664"
		if info, err := d.Info(); err == nil && info.Mode()&0o111 != 0 {
			mode = "775"
		}
		written, err := acct.writeFile(ctx, dest, data, mode, true)
		if err != nil {
			return err
		}
		if !written {
			sink.Output("skipped " + rel + " (already exists)")
		}
		return nil
	})
}

// RunInit runs the init steps in rc.Root as the invoking user, streaming output. Missing init deps are apperr.MissingDep.
func (s *Service) RunInit(ctx context.Context, t *Template, rc *RenderContext, sink progress.Sink) error {
	sink = progress.Or(sink)
	if err := s.CheckInitDeps(t); err != nil {
		return err
	}
	if len(t.Init) == 0 {
		return nil
	}
	acct, err := rc.account()
	if err != nil {
		return err
	}
	for i, step := range t.Init {
		run, err := renderText(rc, fmt.Sprintf("init step %d", i+1), step.Run)
		if err != nil {
			return err
		}
		label := step.Name
		if label == "" {
			label = strings.TrimSpace(strings.SplitN(run, "\n", 2)[0])
		}
		dir, err := stepDir(rc.Root, step.Dir)
		if err != nil {
			return err
		}
		env := stepEnv(rc)
		keys := make([]string, 0, len(step.Env))
		for k := range step.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v, err := renderText(rc, fmt.Sprintf("init step %d env %s", i+1, k), step.Env[k])
			if err != nil {
				return err
			}
			env = append(env, k+"="+v)
		}
		sink.Step(fmt.Sprintf("Running init step %d/%d: %s", i+1, len(t.Init), label))
		if err := runStep(ctx, acct, dir, run, env, sink); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return apperr.Failed("Init step %d/%d failed: %s (%v).", i+1, len(t.Init), label, err).
				WithHint("Fix the problem and run the step again in %s, or remove the site with `webman site remove %s`.", rc.Root, rc.Domain)
		}
	}
	return nil
}

// stepEnv is the environment every init step gets. Secrets (the database
// password) are only passed this way, never rendered into the command line.
func stepEnv(rc *RenderContext) []string {
	env := []string{"WEBMAN_DOMAIN=" + rc.Domain, "WEBMAN_ROOT=" + rc.Root}
	if rc.DB != nil {
		env = append(env,
			"WEBMAN_DB_NAME="+rc.DB.Name,
			"WEBMAN_DB_USER="+rc.DB.User,
			"WEBMAN_DB_PASSWORD="+rc.DB.Password,
			"WEBMAN_DB_HOST="+rc.DB.Host,
			"WEBMAN_DB_PORT="+strconv.Itoa(rc.DB.Port),
		)
	}
	return env
}

// CheckInitDeps returns apperr.MissingDep for the first missing `requires.init` dependency.
func (s *Service) CheckInitDeps(t *Template) error {
	for _, d := range system.CheckDeps(t.Requires.Init) {
		if !d.Installed {
			return apperr.Missing(d.Name, d.Hint)
		}
	}
	return nil
}

// stepDir resolves an init step's directory inside root.
func stepDir(root, rel string) (string, error) {
	if rel == "" {
		return root, nil
	}
	dir := filepath.Join(root, rel)
	if dir != root && !strings.HasPrefix(dir, root+string(filepath.Separator)) {
		return "", apperr.Failed("Init step directory %q is outside the web root.", rel)
	}
	return dir, nil
}

// runStep runs `sh -c run` in dir as the account, streaming output lines to sink.
func runStep(ctx context.Context, acct *account, dir, run string, extraEnv []string, sink progress.Sink) error {
	if err := acct.mkdir(ctx, dir); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", run)
	cmd.Dir = dir
	if err := acct.drop(cmd); err != nil {
		return err
	}
	cmd.Env = append(cmd.Env, extraEnv...)
	w := progress.Writer(sink)
	cmd.Stdout, cmd.Stderr = w, w
	err := cmd.Run()
	_ = w.Close()
	return err
}

// WriteDatabaseEnv renders Database.Env with rc.DB and upserts the keys into Root/EnvFile.
func (s *Service) WriteDatabaseEnv(t *Template, rc *RenderContext) error {
	if t.Database == nil || len(t.Database.Env) == 0 || t.Database.EnvFile == "" {
		return nil
	}
	if rc.DB == nil {
		return apperr.Failed("No database was provisioned, so %s cannot be written.", t.Database.EnvFile)
	}
	file := filepath.Join(rc.Root, filepath.FromSlash(t.Database.EnvFile))
	if file != rc.Root && !strings.HasPrefix(file, rc.Root+string(filepath.Separator)) {
		return apperr.Failed("The database env file %q is outside the web root.", t.Database.EnvFile)
	}
	values := map[string]string{}
	keys := make([]string, 0, len(t.Database.Env))
	for k, v := range t.Database.Env {
		out, err := renderText(rc, "database env "+k, v)
		if err != nil {
			return err
		}
		values[k] = out
		keys = append(keys, k)
	}
	sort.Strings(keys)

	acct, err := rc.account()
	if err != nil {
		return err
	}
	ctx := context.Background()
	existing, err := acct.readFile(ctx, file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := acct.mkdir(ctx, filepath.Dir(file)); err != nil {
		return err
	}
	_, err = acct.writeFile(ctx, file, upsertEnv(existing, keys, values), "640", false)
	return err
}

// upsertEnv sets KEY=value lines in dotenv content: an existing line (also a
// commented-out one) is replaced in place, missing keys are appended.
func upsertEnv(content []byte, keys []string, values map[string]string) []byte {
	lines := strings.Split(strings.TrimRight(string(content), "\n"), "\n")
	if len(content) == 0 {
		lines = nil
	}
	done := map[string]bool{}
	for _, k := range keys {
		// Prefer an active assignment over a commented-out one.
		active := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(k) + `\s*=`)
		commented := regexp.MustCompile(`^\s*#\s*` + regexp.QuoteMeta(k) + `\s*=`)
		for _, re := range []*regexp.Regexp{active, commented} {
			for i, l := range lines {
				if re.MatchString(l) {
					lines[i] = k + "=" + envValue(values[k])
					done[k] = true
					break
				}
			}
			if done[k] {
				break
			}
		}
	}
	for _, k := range keys {
		if !done[k] {
			lines = append(lines, k+"="+envValue(values[k]))
		}
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

// envValue quotes a dotenv value when it contains characters dotenv parsers treat specially.
func envValue(v string) string {
	if !strings.ContainsAny(v, " \t#\"'$\\`") {
		return v
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`).Replace(v) + `"`
}

//#endregion
