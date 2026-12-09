// Package certs is the Let's Encrypt / certbot dashboard: it reads
// /etc/letsencrypt/live/* through priv, parses the certificates with
// crypto/x509, maps them to vhosts by ssl_certificate path, and runs certbot
// issue/renew/delete through priv.
//
// certs imports webserver (Site), priv, system, config, progress and apperr.
package certs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/system"
	"github.com/LucasionGS/webman/internal/webserver"
)

// LiveDir is where certbot keeps the current certificate of each lineage.
const LiveDir = "/etc/letsencrypt/live"

// ExpiringDays is the threshold for StatusExpiring.
const ExpiringDays = 21

// Certbot methods for IssueRequest.Method.
const (
	MethodNginx   = "nginx"
	MethodWebroot = "webroot"
)

// EnvACMEServer names the environment variable that sets the ACME directory URL when a request has none (test CAs).
const EnvACMEServer = "WEBMAN_ACME_SERVER"

// Cert statuses.
const (
	StatusValid    = "valid"
	StatusExpiring = "expiring" // fewer than ExpiringDays left
	StatusExpired  = "expired"
	StatusInvalid  = "invalid" // unreadable or unparsable
)

// Cert is one certbot lineage.
type Cert struct {
	Name      string    `json:"name"`    // lineage directory name, e.g. "example.com"
	Domains   []string  `json:"domains"` // SANs
	Issuer    string    `json:"issuer"`  // issuer CN/O, e.g. "R11"
	Serial    string    `json:"serial"`  // hex
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
	DaysLeft  int       `json:"days_left"` // negative when expired
	Status    string    `json:"status"`    // Status* constant
	Staging   bool      `json:"staging"`   // issued by a staging/test CA

	KeyType  string `json:"key_type,omitempty"` // e.g. "ECDSA P-256", "RSA 2048"
	External bool   `json:"external,omitempty"` // referenced by a vhost but not managed by certbot; Name is then the certificate path

	Path    string `json:"path"`     // fullchain.pem
	KeyPath string `json:"key_path"` // privkey.pem

	Sites []string `json:"sites"`           // names of vhosts whose ssl_certificate points into this lineage
	Error string   `json:"error,omitempty"` // why Status is invalid
}

// SiteCert is the cert state of one site (for `site list --certs` and `cert status SITE`).
type SiteCert struct {
	Site     string `json:"site"`
	SSL      bool   `json:"ssl"`
	Cert     *Cert  `json:"cert,omitempty"` // nil when the site has no certbot cert
	External bool   `json:"external"`       // ssl_certificate points outside LiveDir
}

// Status is `cert status`: the cert state of sites, the renewal timer and whether certbot is installed.
type Status struct {
	Installed   bool        `json:"installed"`
	InstallHint string      `json:"install_hint,omitempty"` // install command when certbot is missing
	Timer       *RenewTimer `json:"timer"`
	Sites       []SiteCert  `json:"sites"`
}

// IssueRequest asks certbot for a certificate.
type IssueRequest struct {
	Site    string   `json:"site"`              // vhost name; its Domains() are used when Domains is empty
	Domains []string `json:"domains,omitempty"` // explicit -d list
	Method  string   `json:"method,omitempty"`  // "nginx" | "webroot"; "" = config.Certbot.Method
	Webroot string   `json:"webroot,omitempty"` // for webroot; "" = the site's root
	Email   string   `json:"email,omitempty"`   // "" = config.Certbot.Email; still "" = fails with BadArgs and a hint
	Staging bool     `json:"staging,omitempty"`
	DryRun  bool     `json:"dry_run,omitempty"`
	Server  string   `json:"server,omitempty"` // ACME directory URL (--server), for Pebble in e2e tests; "" = $WEBMAN_ACME_SERVER, then certbot's default

	NoRedirect bool `json:"no_redirect,omitempty"` // don't add an http→https redirect server when installing
	NoInstall  bool `json:"no_install,omitempty"`  // only obtain the certificate; leave the vhost alone
}

// InstallRequest installs an existing lineage into a site's vhost.
type InstallRequest struct {
	Site       string `json:"site"`
	CertName   string `json:"cert_name,omitempty"` // lineage; "" = the one that covers the site's domains
	NoRedirect bool   `json:"no_redirect,omitempty"`
	Webroot    string `json:"webroot,omitempty"` // keep this directory serving /.well-known/acme-challenge/ in the redirect server
}

// InstallResult reports what Install changed in the vhost.
type InstallResult struct {
	Site     string   `json:"site"`
	Cert     string   `json:"cert"`    // lineage name
	Changed  bool     `json:"changed"` // false = the vhost already used the certificate
	Redirect bool     `json:"redirect"`
	Changes  []string `json:"changes"`
}

// RenewRequest asks certbot to renew certificates.
type RenewRequest struct {
	Name   string `json:"name,omitempty"` // lineage; "" = all
	DryRun bool   `json:"dry_run,omitempty"`
	Server string `json:"server,omitempty"` // ACME directory URL (--server), for Pebble in e2e tests
}

// RenewTimer describes the automatic renewal setup.
type RenewTimer struct {
	Found  bool   `json:"found"`
	Kind   string `json:"kind"` // "systemd" | "snap" | "cron" | ""
	Unit   string `json:"unit"` // timer unit or cron file
	Active bool   `json:"active"`
}

// Service is the certs API.
type Service struct {
	cfg    *config.Config
	exec   priv.Executor
	server webserver.Server
	os     system.OSInfo
}

// NewService creates the certs service.
func NewService(cfg *config.Config, exec priv.Executor, server webserver.Server, os system.OSInfo) *Service {
	return &Service{cfg: cfg, exec: exec, server: server, os: os}
}

// Installed reports whether certbot is installed; the hint is the install command when it is not.
func (s *Service) Installed() (bool, string) {
	st := system.CheckDep("certbot")
	return st.Installed, st.Hint
}

// requireCertbot fails with exit 5 and the install hint when certbot is missing.
func (s *Service) requireCertbot() error {
	if ok, _ := s.Installed(); !ok {
		return apperr.Missing("certbot", s.os.InstallHint("certbot"))
	}
	return nil
}

// lineageOf returns the certbot lineage a certificate path belongs to, or "" when it is outside LiveDir.
func lineageOf(path string) string {
	rest, ok := strings.CutPrefix(path, LiveDir+"/")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "/")
	return name
}

// readPEM reads a certificate file. The helper refuses a final symlink, and
// certbot's live/ files are symlinks into archive/, so a link is followed by hand.
func (s *Service) readPEM(ctx context.Context, path string) ([]byte, error) {
	data, err := s.exec.ReadFile(ctx, path)
	if err == nil {
		return data, nil
	}
	fi, statErr := s.exec.Stat(ctx, path)
	if statErr != nil || fi.Link == "" {
		return nil, err
	}
	target := fi.Link
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return s.exec.ReadFile(ctx, target)
}

// lineages reads every certbot lineage, sorted by name.
func (s *Service) lineages(ctx context.Context) ([]Cert, error) {
	matches, err := s.exec.Glob(ctx, LiveDir+"/*/cert.pem")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, apperr.Wrap(apperr.General, err, "Failed to list %s.", LiveDir)
	}
	sort.Strings(matches)
	out := make([]Cert, 0, len(matches))
	for _, m := range matches {
		name := filepath.Base(filepath.Dir(m))
		dir := filepath.Dir(m)
		c := Cert{Name: name, Path: filepath.Join(dir, "fullchain.pem"), KeyPath: filepath.Join(dir, "privkey.pem"), Sites: []string{}}
		data, err := s.readPEM(ctx, m)
		if err == nil {
			err = fillCert(&c, data)
		}
		if err != nil {
			if ae := apperr.As(err); ae != nil && ae.Code == apperr.NeedsSudo {
				return nil, err
			}
			c.Status, c.Error = StatusInvalid, err.Error()
			c.Domains = []string{}
		}
		out = append(out, c)
	}
	return out, nil
}

// load returns the lineages plus certificates that vhosts reference outside
// certbot, with every certificate's Sites filled in, and the sites themselves.
func (s *Service) load(ctx context.Context) ([]Cert, []webserver.Site, error) {
	list, err := s.lineages(ctx)
	if err != nil {
		return nil, nil, err
	}
	sites, err := s.server.Sites(ctx)
	if err != nil {
		return nil, nil, err
	}
	byName := make(map[string]int, len(list))
	for i, c := range list {
		byName[c.Name] = i
	}
	external := map[string]int{} // certificate path → index in list
	for _, site := range sites {
		if site.SSLCertificate == "" {
			continue
		}
		if name := lineageOf(site.SSLCertificate); name != "" {
			if i, ok := byName[name]; ok {
				list[i].Sites = append(list[i].Sites, site.Name)
			}
			continue
		}
		i, ok := external[site.SSLCertificate]
		if !ok {
			c := Cert{Name: site.SSLCertificate, Path: site.SSLCertificate, KeyPath: site.SSLCertificateKey, External: true, Sites: []string{}}
			if data, err := s.readPEM(ctx, site.SSLCertificate); err != nil {
				c.Status, c.Error, c.Domains = StatusInvalid, err.Error(), []string{}
			} else if err := fillCert(&c, data); err != nil {
				c.Status, c.Error, c.Domains = StatusInvalid, err.Error(), []string{}
			}
			list = append(list, c)
			i = len(list) - 1
			external[site.SSLCertificate] = i
		}
		list[i].Sites = append(list[i].Sites, site.Name)
	}
	sort.SliceStable(list, func(i, j int) bool {
		// Unreadable certificates last.
		if (list[i].Status == StatusInvalid) != (list[j].Status == StatusInvalid) {
			return list[j].Status == StatusInvalid
		}
		return list[i].DaysLeft < list[j].DaysLeft
	})
	return list, sites, nil
}

// List returns every lineage with its mapped sites, sorted by DaysLeft ascending.
// Certificates that vhosts reference but certbot doesn't manage are included with External set.
func (s *Service) List(ctx context.Context) ([]Cert, error) {
	list, _, err := s.load(ctx)
	if list == nil {
		list = []Cert{}
	}
	return list, err
}

// Sites returns the cert state for every site (site "" = all) or one site.
func (s *Service) Sites(ctx context.Context, site string) ([]SiteCert, error) {
	list, sites, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if site != "" {
		one, err := s.server.Site(ctx, site)
		if err != nil {
			return nil, err
		}
		sites = []webserver.Site{*one}
	}
	byName := make(map[string]*Cert, len(list))
	for i := range list {
		if !list[i].External {
			byName[list[i].Name] = &list[i]
		}
	}
	out := make([]SiteCert, 0, len(sites))
	for _, st := range sites {
		sc := SiteCert{Site: st.Name, SSL: st.SSL}
		if st.SSLCertificate != "" {
			if name := lineageOf(st.SSLCertificate); name != "" {
				sc.Cert = byName[name]
			} else {
				sc.External = true
			}
		}
		out = append(out, sc)
	}
	return out, nil
}

// Status returns the cert state of sites (site "" = all), the renewal timer and whether certbot is installed.
func (s *Service) Status(ctx context.Context, site string) (*Status, error) {
	sites, err := s.Sites(ctx, site)
	if err != nil {
		return nil, err
	}
	st := &Status{Sites: sites}
	st.Installed, st.InstallHint = s.Installed()
	st.Timer, _ = s.Timer(ctx)
	return st, nil
}

// certbotFailure builds the error for a certbot run that exited non-zero.
func certbotFailure(what string, out *priv.CommandOutput) error {
	lines := strings.Split(strings.TrimSpace(out.Output), "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	return apperr.Failed("certbot failed to %s (exit %d).", what, out.ExitCode).
		WithDetail(strings.Join(lines, "\n")).
		WithHint("See /var/log/letsencrypt/letsencrypt.log for details.")
}

// Issue runs `certbot certonly --nginx|--webroot -n --agree-tos -m ... -d ...`
// via priv, streaming output to sink. Missing certbot is apperr.MissingDep.
// A dry run returns a nil Cert.
func (s *Service) Issue(ctx context.Context, req IssueRequest, sink progress.Sink) (*Cert, error) {
	sink = progress.Or(sink)
	if err := s.requireCertbot(); err != nil {
		return nil, err
	}
	site, err := s.server.Site(ctx, req.Site)
	if err != nil {
		return nil, err
	}
	domains := req.Domains
	if len(domains) == 0 {
		domains = site.Domains()
	}
	if len(domains) == 0 {
		return nil, apperr.BadArg("Site %s has no domain names to certify.", site.Name).
			WithHint("Add a server_name to the site, or pass domains with --domain.")
	}
	email := req.Email
	if email == "" {
		email = s.cfg.Certbot.Email
	}
	if email == "" {
		return nil, apperr.BadArg("No email address for the Let's Encrypt account.").
			WithHint("Pass --email, or set one with `webman config set certbot.email you@example.com`.")
	}
	method := req.Method
	if method == "" {
		method = s.cfg.Certbot.Method
	}
	if method == "" {
		method = MethodNginx
	}

	args := []string{"--non-interactive", "--agree-tos", "--no-eff-email", "-m", email, "--expand", "--cert-name", domains[0]}
	webroot := ""
	switch method {
	case MethodNginx:
		args = append([]string{"certonly", "--nginx"}, args...)
	case MethodWebroot:
		root := req.Webroot
		if root == "" {
			root = site.Root
		}
		if root == "" {
			return nil, apperr.BadArg("Site %s has no web root for the webroot method.", site.Name).
				WithHint("Pass the directory with --webroot-path, or use the nginx method.")
		}
		webroot = root
		args = append([]string{"certonly", "--webroot", "-w", root}, args...)
	default:
		return nil, apperr.BadArg("Unknown certbot method %q.", method).WithHint("Use %q or %q.", MethodNginx, MethodWebroot)
	}
	for _, d := range domains {
		args = append(args, "-d", d)
	}
	if req.Staging {
		args = append(args, "--staging")
	}
	if req.DryRun {
		args = append(args, "--dry-run")
	}
	if req.Server == "" {
		req.Server = os.Getenv(EnvACMEServer)
	}
	if req.Server != "" {
		args = append(args, "--server", req.Server)
	}

	sink.Step(fmt.Sprintf("Requesting a certificate for %s with certbot (%s)...", strings.Join(domains, ", "), method))
	out, err := s.exec.Run(ctx, priv.Command{Name: "certbot", Args: args}, sink)
	if err != nil {
		return nil, err
	}
	if out.ExitCode != 0 {
		return nil, certbotFailure("issue the certificate", out)
	}
	if req.DryRun {
		return nil, nil
	}
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Name != domains[0] || list[i].External {
			continue
		}
		if req.NoInstall {
			return &list[i], nil
		}
		ireq := InstallRequest{Site: site.Name, CertName: list[i].Name, NoRedirect: req.NoRedirect}
		if method == MethodWebroot {
			ireq.Webroot = webroot
		}
		res, err := s.Install(ctx, ireq, sink)
		if err != nil {
			ae := apperr.From(err)
			wrapped := apperr.Wrap(ae.Code, err, "The certificate was issued, but installing it into %s failed: %s", site.Name, ae.Message).
				WithHint("Fix the problem, then run `webman cert install %s`.", site.Name)
			wrapped.Detail = ae.Detail
			return &list[i], wrapped
		}
		list[i].Sites = appendMissing(list[i].Sites, res.Site)
		return &list[i], nil
	}
	return nil, apperr.Failed("certbot finished, but the certificate %s was not found in %s.", domains[0], LiveDir)
}

// appendMissing appends v unless the slice has it.
func appendMissing(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// labeledWriter is implemented by web servers that can record a site write under its own history entry.
type labeledWriter interface {
	WriteSiteAs(ctx context.Context, name string, content []byte, op, summary string) (*priv.Result, error)
}

// nginxVersion matches the version in `nginx -V`.
var nginxVersion = regexp.MustCompile(`nginx/(\d+)\.(\d+)\.(\d+)`)

// http2Directive reports whether nginx is at least 1.25.1, which replaced `listen ... http2` with `http2 on;`.
// An unreadable version counts as older: the listen parameter still works on new releases.
func (s *Service) http2Directive(ctx context.Context) bool {
	bin := s.cfg.Nginx.Binary
	if bin == "" {
		bin = "nginx"
	}
	path, ok := system.Which(bin)
	if !ok {
		return false
	}
	res, err := system.Run(ctx, system.RunOptions{}, path, "-V")
	if err != nil {
		return false
	}
	m := nginxVersion.FindStringSubmatch(res.Combined())
	if m == nil {
		return false
	}
	var v [3]int
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v[0] > 1 || (v[0] == 1 && (v[1] > 25 || (v[1] == 25 && v[2] >= 1)))
}

// exists reports whether a file exists (read through priv, so /etc/letsencrypt works).
func (s *Service) exists(ctx context.Context, path string) bool {
	_, err := s.exec.Stat(ctx, path)
	return err == nil
}

// Install points a site's vhost at a certbot lineage: TLS listeners, certificate lines, and (unless
// NoRedirect) a server redirecting http to https. The edit is one validated transaction ("cert.install" in
// `webman history`), so a config that fails `nginx -t` is restored.
func (s *Service) Install(ctx context.Context, req InstallRequest, sink progress.Sink) (*InstallResult, error) {
	sink = progress.Or(sink)
	site, err := s.server.Site(ctx, req.Site)
	if err != nil {
		return nil, err
	}
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	var cert *Cert
	for i := range list {
		c := &list[i]
		if c.External || c.Status == StatusInvalid {
			continue
		}
		if req.CertName != "" {
			if c.Name == req.CertName {
				cert = c
			}
			continue
		}
		// Several lineages may cover the site; the one named after it wins.
		if coversAll(c.Domains, site.Domains()) && (cert == nil || c.Name == site.Name) {
			cert = c
		}
	}
	if cert == nil {
		if req.CertName != "" {
			return nil, apperr.BadArg("Certificate not found: %s.", req.CertName).WithHint("List the certbot certificates with `webman cert list`.")
		}
		return nil, apperr.BadArg("No certbot certificate covers the domains of %s.", site.Name).
			WithHint("Issue one with `webman cert issue %s`, or name a lineage with --cert-name.", site.Name)
	}

	src, err := s.server.ReadSite(ctx, site.Name)
	if err != nil {
		return nil, err
	}
	edit, err := editVhost(site.Name, src, vhostOptions{
		Lineage:   cert.Name,
		Domains:   cert.Domains,
		Redirect:  !req.NoRedirect,
		Webroot:   req.Webroot,
		HTTP2On:   s.http2Directive(ctx),
		Options:   s.exists(ctx, OptionsSSLFile),
		DHParam:   s.exists(ctx, DHParamFile),
		Inherited: site.SSLCertificate,
	})
	if err != nil {
		return nil, err
	}
	res := &InstallResult{Site: site.Name, Cert: cert.Name, Changed: edit.Changed, Redirect: edit.Redirect, Changes: edit.Changes}
	if res.Changes == nil {
		res.Changes = []string{}
	}
	if !edit.Changed {
		return res, nil
	}
	sink.Step(fmt.Sprintf("Installing certificate %s into site %s...", cert.Name, site.Name))
	summary := fmt.Sprintf("Install certificate %s into site %s", cert.Name, site.Name)
	if w, ok := s.server.(labeledWriter); ok {
		_, err = w.WriteSiteAs(ctx, site.Name, edit.Content, "cert.install", summary)
	} else {
		_, err = s.server.WriteSite(ctx, site.Name, edit.Content)
	}
	if err != nil {
		return nil, err
	}
	for _, c := range res.Changes {
		sink.Output(c)
	}
	return res, nil
}

// coversAll reports whether every wanted name is covered by one of the certificate's names (and wanted is not empty).
func coversAll(certNames, wanted []string) bool {
	if len(wanted) == 0 {
		return false
	}
	for _, w := range wanted {
		ok := false
		for _, c := range certNames {
			ok = ok || coveredBy(c, w)
		}
		if !ok {
			return false
		}
	}
	return true
}

// Renew runs `certbot renew` (name "" = all lineages, else --cert-name).
func (s *Service) Renew(ctx context.Context, name string, dryRun bool, sink progress.Sink) error {
	return s.RenewWith(ctx, RenewRequest{Name: name, DryRun: dryRun}, sink)
}

// RenewWith is Renew with every option.
func (s *Service) RenewWith(ctx context.Context, req RenewRequest, sink progress.Sink) error {
	name, dryRun := req.Name, req.DryRun
	sink = progress.Or(sink)
	if err := s.requireCertbot(); err != nil {
		return err
	}
	// A manual renew has a user waiting; the certbot timer keeps its own random delay
	args := []string{"renew", "--no-random-sleep-on-renew"}
	if name != "" {
		args = append(args, "--cert-name", name)
	}
	if dryRun {
		args = append(args, "--dry-run")
	}
	if req.Server == "" {
		req.Server = os.Getenv(EnvACMEServer)
	}
	if req.Server != "" {
		args = append(args, "--server", req.Server)
	}
	if name != "" {
		sink.Step(fmt.Sprintf("Renewing certificate %s...", name))
	} else {
		sink.Step("Renewing all certificates...")
	}
	out, err := s.exec.Run(ctx, priv.Command{Name: "certbot", Args: args}, sink)
	if err != nil {
		return err
	}
	if out.ExitCode != 0 {
		return certbotFailure("renew", out)
	}
	return nil
}

// Delete runs `certbot delete --cert-name name -n`. Refuses (BadArgs) when an enabled site still references it.
func (s *Service) Delete(ctx context.Context, name string, sink progress.Sink) error {
	sink = progress.Or(sink)
	if err := s.requireCertbot(); err != nil {
		return err
	}
	list, sites, err := s.load(ctx)
	if err != nil {
		return err
	}
	var cert *Cert
	for i := range list {
		if list[i].Name == name && !list[i].External {
			cert = &list[i]
		}
	}
	if cert == nil {
		return apperr.BadArg("Certificate not found: %s.", name).WithHint("List the certbot certificates with `webman cert list`.")
	}
	var enabled, disabled []string
	for _, site := range sites {
		if lineageOf(site.SSLCertificate) != name {
			continue
		}
		if site.Enabled {
			enabled = append(enabled, site.Name)
		} else {
			disabled = append(disabled, site.Name)
		}
	}
	if len(enabled) > 0 {
		return apperr.BadArg("Certificate %s is still used by enabled site(s): %s.", name, strings.Join(enabled, ", ")).
			WithHint("Disable those sites or point them at another certificate first, or nginx will fail to load.")
	}
	if len(disabled) > 0 {
		sink.Step(fmt.Sprintf("Warning: disabled site(s) %s still reference this certificate and were left alone; enabling them will fail until they get another one.", strings.Join(disabled, ", ")))
	}
	sink.Step(fmt.Sprintf("Deleting certificate %s...", name))
	out, err := s.exec.Run(ctx, priv.Command{Name: "certbot", Args: []string{"delete", "--cert-name", name, "-n"}}, sink)
	if err != nil {
		return err
	}
	if out.ExitCode != 0 {
		return certbotFailure("delete the certificate", out)
	}
	return nil
}

// renewTimers are the systemd units that renew certbot certificates, with their Kind.
var renewTimers = []struct{ Unit, Kind string }{
	{"certbot.timer", "systemd"},
	{"certbot-renew.timer", "systemd"},
	{"snap.certbot.renew.timer", "snap"},
}

// renewCrons are cron files that renew certbot certificates.
var renewCrons = []string{"/etc/cron.d/certbot", "/etc/cron.daily/certbot"}

// Timer reports the renewal timer.
func (s *Service) Timer(ctx context.Context) (*RenewTimer, error) {
	if system.Systemd() {
		for _, t := range renewTimers {
			st, err := system.UnitState(ctx, t.Unit)
			if err != nil {
				return nil, err
			}
			if st.Exists {
				return &RenewTimer{Found: true, Kind: t.Kind, Unit: t.Unit, Active: st.Active}, nil
			}
		}
	}
	for _, path := range renewCrons {
		if _, err := os.Stat(path); err == nil {
			return &RenewTimer{Found: true, Kind: "cron", Unit: path, Active: true}, nil
		}
	}
	return &RenewTimer{}, nil
}
