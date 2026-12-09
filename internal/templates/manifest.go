// Package templates resolves, checks and renders project templates. A
// template is a directory: template.yaml (Manifest) + vhost.conf.tmpl +
// optional files/ (scaffold copied on --init).
//
// Sources (extension point: the Source interface): the local dir
// (Paths.TemplatesDir), git sources cloned to Paths.SourcesDir/<name>, extra
// dir sources, and the built-ins embedded from the repo's templates/ dir
// (passed in by app as an fs.FS). Resolution order: local > config sources
// in order > builtin. "source/name" forces a source.
//
// templates imports system (deps, running init steps), priv (creating the
// web root), nginx/parser (validating rendered vhosts; pure), config,
// progress and apperr. It does not import db or
// webserver: app.CreateSite orchestrates provisioning and vhost creation.
package templates

// File names inside a template directory.
const (
	ManifestFile = "template.yaml"
	VhostFile    = "vhost.conf.tmpl"
	FilesDir     = "files"
)

// Manifest is template.yaml.
type Manifest struct {
	Name        string `yaml:"name" json:"name"` // [a-z0-9-]+, equal to the directory name
	Description string `yaml:"description" json:"description"`

	Requires  Requires      `yaml:"requires" json:"requires"`
	Variables []Variable    `yaml:"variables" json:"variables"`
	Init      []InitStep    `yaml:"init" json:"init"`
	Database  *DatabaseSpec `yaml:"database,omitempty" json:"database,omitempty"` // nil = no database
}

// Requires lists system.Deps names.
type Requires struct {
	Vhost []string `yaml:"vhost" json:"vhost"` // needed to use the vhost at all (else unavailable)
	Init  []string `yaml:"init" json:"init"`   // needed only for --init (else vhost-only)
}

// Variable is a user-supplied template variable, available as `.Vars.<name>`.
type Variable struct {
	Name     string   `yaml:"name" json:"name"`
	Prompt   string   `yaml:"prompt,omitempty" json:"prompt,omitempty"`     // "" = Name
	Default  string   `yaml:"default,omitempty" json:"default,omitempty"`   // text/template; may use {{ detect.<key> }} and built-in vars
	Required bool     `yaml:"required,omitempty" json:"required,omitempty"` // no default and not given → BadArgs without a TTY
	Choices  []string `yaml:"choices,omitempty" json:"choices,omitempty"`
}

// InitStep is one command run in the web root on --init, as the invoking user via `sh -c`.
type InitStep struct {
	Run  string            `yaml:"run" json:"run"`                       // text/template, rendered with the RenderContext
	Dir  string            `yaml:"dir,omitempty" json:"dir,omitempty"`   // relative to Root; "" = Root
	Env  map[string]string `yaml:"env,omitempty" json:"env,omitempty"`   // values are text/template
	Name string            `yaml:"name,omitempty" json:"name,omitempty"` // progress label; "" = Run
}

// DatabaseSpec asks for a project database on --init.
type DatabaseSpec struct {
	Create  bool              `yaml:"create" json:"create"`
	EnvFile string            `yaml:"env_file,omitempty" json:"env_file,omitempty"` // relative to Root, e.g. ".env"; keys are upserted
	Env     map[string]string `yaml:"env,omitempty" json:"env,omitempty"`           // values are text/template using .DB
}
