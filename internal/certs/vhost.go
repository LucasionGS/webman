package certs

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/nginx/parser"
)

// Marker is the trailing comment on every line webman adds to a vhost.
const Marker = "# managed by webman"

// OptionsSSLFile and DHParamFile are the TLS settings certbot's nginx plugin installs.
const (
	OptionsSSLFile = "/etc/letsencrypt/options-ssl-nginx.conf"
	DHParamFile    = "/etc/letsencrypt/ssl-dhparams.pem"
)

// vhostOptions tune editVhost.
type vhostOptions struct {
	Lineage  string   // certbot lineage whose files the vhost should use
	Domains  []string // names on the certificate; server blocks naming one of them are edited
	Redirect bool     // move the HTTP listeners to a separate redirect server
	Webroot  string   // when set, the redirect server keeps /.well-known/acme-challenge/ served from here
	HTTP2On  bool     // nginx >= 1.25.1: `http2 on;` instead of `listen ... http2`
	Options  bool     // include OptionsSSLFile
	DHParam  bool     // add ssl_dhparam DHParamFile
	// Inherited is the site's effective ssl_certificate when no server block sets one itself (from an
	// include or the parent context); "" = none.
	Inherited string
}

// vhostEdit is the result of editVhost.
type vhostEdit struct {
	Content  []byte
	Changed  bool
	Redirect bool     // a redirect server was added
	Changes  []string // one sentence per change
}

// CertPath and KeyPath are the lineage's files as a vhost references them.
func (o vhostOptions) certPath() string { return LiveDir + "/" + o.Lineage + "/fullchain.pem" }
func (o vhostOptions) keyPath() string  { return LiveDir + "/" + o.Lineage + "/privkey.pem" }

// coveredBy reports whether a certificate name covers a server_name (exact, or a `*.` wildcard for one label).
func coveredBy(certName, serverName string) bool {
	certName, serverName = strings.ToLower(certName), strings.ToLower(serverName)
	if certName == serverName {
		return true
	}
	if rest, ok := strings.CutPrefix(certName, "*."); ok {
		label, parent, found := strings.Cut(serverName, ".")
		return found && label != "" && parent == rest
	}
	return false
}

// serverNames returns the values of every server_name directive of a server block.
func serverNames(server *parser.Directive) []string {
	var out []string
	for _, d := range parser.Directives(server.Block.Children) {
		if d.Name == "server_name" {
			out = append(out, d.Values()...)
		}
	}
	return out
}

// matchesCert reports whether the server block names a domain of the certificate.
func matchesCert(server *parser.Directive, domains []string) bool {
	for _, n := range serverNames(server) {
		for _, d := range domains {
			if coveredBy(d, n) {
				return true
			}
		}
	}
	return false
}

// isHTTPSRedirect reports whether a `return` sends the visitor to https.
func isHTTPSRedirect(d *parser.Directive) bool {
	return d.Name == "return" && strings.HasPrefix(d.Arg(1), "https://") && slices.Contains([]string{"301", "302", "307", "308"}, d.Arg(0))
}

// isRedirectServer reports whether the block only sends visitors to https: its meaningful children are
// listen/server_name/logs, `return 30x https://...` (also inside `if` blocks, as certbot writes them),
// `return 4xx`, and the ACME challenge location. At least one of them must be a redirect.
func isRedirectServer(server *parser.Directive) bool {
	redirects := false
	for _, d := range parser.Directives(server.Block.Children) {
		switch d.Name {
		case "listen", "server_name", "access_log", "error_log":
		case "return":
			switch {
			case isHTTPSRedirect(d):
				redirects = true
			case len(d.Arg(0)) == 3 && d.Arg(0)[0] == '4':
			default:
				return false
			}
		case "if":
			if d.Block == nil {
				return false
			}
			inner := parser.Directives(d.Block.Children)
			if len(inner) == 0 {
				return false
			}
			for _, c := range inner {
				if !isHTTPSRedirect(c) {
					return false
				}
			}
			redirects = true
		case "location":
			if d.Arg(0) != "^~" || !strings.HasPrefix(d.Arg(1), "/.well-known/acme-challenge") {
				return false
			}
		default:
			return false
		}
	}
	return redirects
}

// terminatesTLS reports whether a server block has its own certificate or a TLS listener.
func terminatesTLS(server *parser.Directive) bool {
	if server.Child("ssl_certificate") != nil {
		return true
	}
	for _, d := range parser.Directives(server.Block.Children) {
		if d.Name == "listen" && len(d.Args) > 0 && (listenPort(d.Arg(0)) == 443 || hasArg(d, "ssl")) {
			return true
		}
	}
	return false
}

// allIn reports whether every name is in set (and there is at least one).
func allIn(names []string, set map[string]bool) bool {
	for _, n := range names {
		if !set[strings.ToLower(n)] {
			return false
		}
	}
	return len(names) > 0
}

// listenPort returns the port of a listen address ("80", "[::]:80", "1.2.3.4:443"); 0 for unix sockets and unknown forms.
func listenPort(spec string) int {
	if strings.HasPrefix(spec, "unix:") {
		return 0
	}
	if i := strings.LastIndex(spec, ":"); i >= 0 && !strings.HasSuffix(spec, "]") {
		spec = spec[i+1:]
	}
	port, err := strconv.Atoi(spec)
	if err != nil {
		return 0
	}
	return port
}

// withPort returns the listen address with its port replaced.
func withPort(spec string, port int) string {
	p := strconv.Itoa(port)
	if i := strings.LastIndex(spec, ":"); i >= 0 && !strings.HasSuffix(spec, "]") {
		return spec[:i+1] + p
	}
	return p
}

// hasArg reports whether a listen directive carries a parameter.
func hasArg(d *parser.Directive, want string) bool {
	for _, a := range d.Values()[1:] {
		if a == want {
			return true
		}
	}
	return false
}

// tlsListen builds the `listen` line that serves the same address as d over TLS.
func tlsListen(d *parser.Directive, o vhostOptions) string {
	args := d.Values()
	parts := []string{"listen", withPort(args[0], 443), "ssl"}
	if !o.HTTP2On {
		parts = append(parts, "http2")
	}
	for _, a := range args[1:] {
		if a != "ssl" && a != "http2" && a != "default_server" && a != "reuseport" {
			parts = append(parts, a)
		}
	}
	return strings.Join(parts, " ") + ";"
}

// editVhost installs the lineage into the matching server blocks of a vhost file.
//
// A block that already uses the lineage is left alone. A block with another
// certificate gets the lineage's paths. A plain HTTP block becomes a TLS
// block and, with o.Redirect, its port 80 listeners move to a new redirect
// server (certbot's layout).
func editVhost(name string, src []byte, o vhostOptions) (*vhostEdit, error) {
	f, err := parser.Parse(name, src)
	if err != nil {
		return nil, apperr.Invalid(err.Error(), "The config for %s has a syntax error, so the certificate was not installed.", name)
	}
	ed := parser.NewEditor(f)
	res := &vhostEdit{}
	matched := 0
	tlsNames := map[string]bool{} // names some block of the file already serves over TLS
	for _, server := range f.ServerBlocks() {
		if terminatesTLS(server) && matchesCert(server, o.Domains) {
			for _, n := range serverNames(server) {
				tlsNames[strings.ToLower(n)] = true
			}
		}
	}
	for _, server := range f.ServerBlocks() {
		if !matchesCert(server, o.Domains) {
			continue
		}
		matched++
		if isRedirectServer(server) || (!terminatesTLS(server) && allIn(serverNames(server), tlsNames)) {
			continue // the HTTP side of a TLS block that is already there
		}
		label := strings.Join(serverNames(server), " ")

		// Already terminating TLS: point it at this lineage.
		if certD := server.Child("ssl_certificate"); certD != nil {
			keyD := server.Child("ssl_certificate_key")
			if certD.Arg(0) == o.certPath() && keyD != nil && keyD.Arg(0) == o.keyPath() {
				continue
			}
			ed.SetArgs(certD, o.certPath())
			if keyD != nil {
				ed.SetArgs(keyD, o.keyPath())
			} else {
				ed.InsertAfter(certD, "ssl_certificate_key "+o.keyPath()+"; "+Marker)
			}
			res.Changes = append(res.Changes, fmt.Sprintf("Replaced the certificate of %s (was %s).", label, certD.Arg(0)))
			continue
		}

		if o.Inherited == o.certPath() && terminatesTLS(server) {
			continue // the certificate comes in through an include and is already ours
		}
		var listens, http80 []*parser.Directive
		has443, hasV6 := false, false
		for _, d := range parser.Directives(server.Block.Children) {
			if d.Name != "listen" || len(d.Args) == 0 {
				continue
			}
			listens = append(listens, d)
			hasV6 = hasV6 || strings.HasPrefix(d.Arg(0), "[")
			switch listenPort(d.Arg(0)) {
			case 80:
				http80 = append(http80, d)
			case 443:
				has443 = true
				if !hasArg(d, "ssl") {
					ed.AddArgs(d, "ssl")
				}
			}
		}

		var lines []string // inserted after the last listen (or at the end of the block)
		redirect := o.Redirect && (len(http80) > 0 || len(listens) == 0)
		if has443 && redirect {
			// Already listening on 443: the port 80 listeners move to the redirect server.
			for _, d := range http80 {
				ed.Remove(d)
			}
		}
		if !has443 {
			switch {
			case redirect && len(http80) > 0:
				for _, d := range http80 {
					ed.Replace(d, tlsListen(d, o)+" "+Marker)
				}
			case len(http80) > 0:
				for _, d := range http80 {
					lines = append(lines, tlsListen(d, o)+" "+Marker)
				}
			default:
				v4 := "listen 443 ssl"
				v6 := "listen [::]:443 ssl"
				if !o.HTTP2On {
					v4, v6 = v4+" http2", v6+" http2"
				}
				lines = append(lines, v4+"; "+Marker)
				if hasV6 {
					lines = append(lines, v6+"; "+Marker)
				}
			}
		}
		lines = append(lines, "ssl_certificate "+o.certPath()+"; "+Marker, "ssl_certificate_key "+o.keyPath()+"; "+Marker)
		if o.HTTP2On {
			lines = append(lines, "http2 on; "+Marker)
		}
		if o.Options {
			lines = append(lines, "include "+OptionsSSLFile+"; "+Marker)
		}
		if o.DHParam {
			lines = append(lines, "ssl_dhparam "+DHParamFile+"; "+Marker)
		}
		inherited := ""
		if o.Inherited != "" && o.Inherited != o.certPath() && has443 {
			inherited = o.Inherited
		}
		text := strings.Join(lines, "\n")
		var anchors []*parser.Directive // listens that stay in the block
		for _, d := range listens {
			if !(has443 && redirect && slices.Contains(http80, d)) {
				anchors = append(anchors, d)
			}
		}
		if len(anchors) > 0 {
			ed.InsertAfter(anchors[len(anchors)-1], text)
		} else {
			ed.Append(server.Block, text)
		}
		res.Changes = append(res.Changes, fmt.Sprintf("Added TLS with certificate %s to %s.", o.Lineage, label))
		switch {
		case inherited != "" && server.Child("include") != nil:
			res.Changes = append(res.Changes, fmt.Sprintf("Warning: %s includes a file that sets ssl_certificate %s; the new certificate was added next to it. Remove the old one by hand.", label, inherited))
		case inherited != "":
			res.Changes = append(res.Changes, fmt.Sprintf("Overrode the certificate %s that %s inherited.", inherited, label))
		}

		if redirect {
			ed.InsertAfter(server, redirectServer(f, server, http80, o))
			res.Redirect = true
			res.Changes = append(res.Changes, fmt.Sprintf("Added a server that redirects http://%s to https.", label))
		}
	}
	if matched == 0 {
		return nil, apperr.BadArg("No server block in %s names a domain of the certificate (%s).", name, strings.Join(o.Domains, ", ")).
			WithHint("Check the site's server_name, or pick another certificate with --cert-name.")
	}
	res.Changed = len(res.Changes) > 0
	if !res.Changed {
		res.Content = src
		return res, nil
	}
	out, err := ed.Bytes()
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to edit the config of %s.", name)
	}
	if _, err := parser.Parse(name, out); err != nil {
		return nil, apperr.Wrap(apperr.General, err, "The edited config of %s would not parse, so nothing was changed.", name)
	}
	res.Content = out
	return res, nil
}

// redirectServer is the text of the server block that answers the HTTP side.
func redirectServer(f *parser.File, server *parser.Directive, http80 []*parser.Directive, o vhostOptions) string {
	var b strings.Builder
	b.WriteString("server { " + Marker + "\n")
	if len(http80) == 0 {
		b.WriteString("    listen 80; " + Marker + "\n")
	}
	for _, d := range http80 {
		b.WriteString("    " + f.Text(d.Span()) + " " + Marker + "\n")
	}
	for _, d := range parser.Directives(server.Block.Children) {
		if d.Name == "server_name" {
			b.WriteString("    " + f.Text(d.Span()) + " " + Marker + "\n")
		}
	}
	if o.Webroot != "" {
		b.WriteString("    location ^~ /.well-known/acme-challenge/ { " + Marker + "\n")
		b.WriteString("        root " + parser.Quote(o.Webroot) + "; " + Marker + "\n")
		b.WriteString("    }\n")
	}
	b.WriteString("    return 301 https://$host$request_uri; " + Marker + "\n}")
	return b.String()
}
