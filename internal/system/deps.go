package system

// Dependency is a named system requirement, referenced by templates'
// `requires:` lists and by services (certbot, git, mariadb-dump...).
//
// Extension point: a new dependency is a new entry in Deps. Nothing else
// needs to change for templates to be able to require it.
type Dependency struct {
	Name     string            `json:"name"`     // logical name, e.g. "php-fpm"
	Binaries []string          `json:"binaries"` // any one found in PATH satisfies it, e.g. ["php-fpm", "php-fpm8.3"]
	Globs    []string          `json:"globs"`    // alternatively any matching path satisfies it, e.g. "/run/php/php*-fpm.sock"
	Packages map[Family]string `json:"packages"` // package to install per family
}

// DepStatus is the result of checking one dependency.
type DepStatus struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Path      string `json:"path,omitempty"` // what satisfied it
	Hint      string `json:"hint,omitempty"` // install command when missing
}

// Deps is the registry of known dependencies, keyed by Dependency.Name.
var Deps = map[string]Dependency{
	"nginx":     {Name: "nginx", Binaries: []string{"nginx"}, Packages: map[Family]string{FamilyArch: "nginx", FamilyDebian: "nginx"}},
	"certbot":   {Name: "certbot", Binaries: []string{"certbot"}, Packages: map[Family]string{FamilyArch: "certbot certbot-nginx", FamilyDebian: "certbot python3-certbot-nginx"}},
	"git":       {Name: "git", Binaries: []string{"git"}, Packages: map[Family]string{FamilyArch: "git", FamilyDebian: "git"}},
	"php":       {Name: "php", Binaries: []string{"php"}, Packages: map[Family]string{FamilyArch: "php", FamilyDebian: "php-cli"}},
	"php-fpm":   {Name: "php-fpm", Binaries: []string{"php-fpm"}, Globs: []string{"/usr/sbin/php-fpm*", "/run/php/php*-fpm.sock", "/run/php-fpm/php-fpm.sock"}, Packages: map[Family]string{FamilyArch: "php-fpm", FamilyDebian: "php-fpm"}},
	"composer":  {Name: "composer", Binaries: []string{"composer"}, Packages: map[Family]string{FamilyArch: "composer", FamilyDebian: "composer"}},
	"node":      {Name: "node", Binaries: []string{"node"}, Packages: map[Family]string{FamilyArch: "nodejs npm", FamilyDebian: "nodejs npm"}},
	"pm2":       {Name: "pm2", Binaries: []string{"pm2"}},
	"mariadb":   {Name: "mariadb", Binaries: []string{"mariadb", "mysql"}, Packages: map[Family]string{FamilyArch: "mariadb-clients", FamilyDebian: "mariadb-client"}},
	"mysqldump": {Name: "mysqldump", Binaries: []string{"mariadb-dump", "mysqldump"}, Packages: map[Family]string{FamilyArch: "mariadb-clients", FamilyDebian: "mariadb-client"}},
}

// CheckDep checks one dependency by name. Unknown names are checked as a plain binary name.
func CheckDep(name string) DepStatus {
	// TODO(builder): Binaries via Which, then Globs via filepath.Glob; fill Hint via InstallHint when missing.
	panic("not implemented")
}

// CheckDeps checks several dependencies and returns them in order.
func CheckDeps(names []string) []DepStatus {
	out := make([]DepStatus, 0, len(names))
	for _, n := range names {
		out = append(out, CheckDep(n))
	}
	return out
}

// InstallHint returns the command that installs a dependency on this distro,
// e.g. "sudo pacman -S certbot certbot-nginx" or "sudo apt install certbot python3-certbot-nginx".
// Returns a generic sentence when the package or the family is unknown.
func (o OSInfo) InstallHint(dep string) string {
	// TODO(builder): look up Deps[dep].Packages[o.Family]; pm2 → "npm install -g pm2".
	panic("not implemented")
}
