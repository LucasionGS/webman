package templates

import (
	"context"

	"github.com/LucasionGS/webman/internal/progress"
)

// RenderContext is the data passed to vhost.conf.tmpl, variable defaults,
// init steps and database env values (text/template).
//
//	server_name {{ .Domain }}{{ range .Aliases }} {{ . }}{{ end }};
//	root {{ .Root }}/{{ .Vars.root_subdir }};
//	fastcgi_pass unix:{{ .PhpSocket }};
//
// Template funcs: `detect` (map of detected host facts, e.g. {{ detect.php_latest }}),
// `var` ({{ var "name" }}), `default`, `quote` (nginx argument quoting).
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

// Detect returns host facts for `detect` (php_latest, php_socket, web_user, web_group, os_family...).
func (s *Service) Detect(ctx context.Context) map[string]string {
	// TODO(builder)
	panic("not implemented")
}

// ResolveVars fills manifest variables: given (--var) wins, else prompt (when
// non-nil), else the rendered default. Unknown given names are BadArgs.
func (s *Service) ResolveVars(t *Template, rc *RenderContext, given map[string]string, prompt PromptFunc) (map[string]string, error) {
	// TODO(builder)
	panic("not implemented")
}

// RenderVhost renders vhost.conf.tmpl and prepends the marker comment
// (webserver.MarkerPrefix + "template=<ref>").
func (s *Service) RenderVhost(t *Template, rc *RenderContext) ([]byte, error) {
	// TODO(builder)
	panic("not implemented")
}

// Scaffold creates rc.Root through priv (owned by rc.User:rc.Group) and copies files/ into it (rendering *.tmpl files).
func (s *Service) Scaffold(ctx context.Context, t *Template, rc *RenderContext, sink progress.Sink) error {
	// TODO(builder)
	panic("not implemented")
}

// RunInit runs the init steps in rc.Root as the invoking user, streaming output. Missing init deps are apperr.MissingDep.
func (s *Service) RunInit(ctx context.Context, t *Template, rc *RenderContext, sink progress.Sink) error {
	// TODO(builder)
	panic("not implemented")
}

// WriteDatabaseEnv renders Database.Env with rc.DB and upserts the keys into Root/EnvFile.
func (s *Service) WriteDatabaseEnv(t *Template, rc *RenderContext) error {
	// TODO(builder)
	panic("not implemented")
}
