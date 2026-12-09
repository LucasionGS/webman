// Package api exposes app services by method name for `webman api <method>
// [JSON]` (and, later, remote use). A method takes one JSON params object
// and returns one JSON result; errors are *apperr.Error.
//
// Naming: "<area>.<verb>", lowercase, e.g. "site.list", "db.rows",
// "template.source.add". Params and results are the same structs the
// services use, so `--json` output of a CLI command and the api result of the
// same operation are identical.
//
// Extension point: each area registers its methods in its own file
// (site.go, logs.go, ...) via a registerX(r, a) function listed in New.
package api

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
)

// None is the params type of methods without parameters.
type None struct{}

// Handler is a type-erased method.
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// Method is a registered method.
type Method struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Params      reflect.Type `json:"-"`
	Result      reflect.Type `json:"-"`
	// Mutating is true for methods that change state; `webman api` requires --yes for them without a TTY.
	Mutating bool    `json:"mutating"`
	Handler  Handler `json:"-"`
}

// MethodInfo is the JSON description of a method for `webman api` (no args) / `api.list`.
type MethodInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Mutating    bool   `json:"mutating"`
	Params      any    `json:"params"` // zero value of the params type, as an example shape
}

// Registry maps method names to handlers.
type Registry struct {
	methods map[string]*Method
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{methods: map[string]*Method{}}
}

// Options for Register.
type Options struct {
	Mutating bool
}

// Register adds a typed method. Params are decoded strictly (unknown fields
// are apperr.BadArgs); empty params decode to the zero P. Panics on duplicate names.
func Register[P, R any](r *Registry, name, description string, opts Options, fn func(ctx context.Context, p P) (R, error)) {
	if _, dup := r.methods[name]; dup {
		panic("api: method registered twice: " + name)
	}
	r.methods[name] = &Method{
		Name:        name,
		Description: description,
		Params:      reflect.TypeFor[P](),
		Result:      reflect.TypeFor[R](),
		Mutating:    opts.Mutating,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p P
			if err := decodeParams(raw, &p); err != nil {
				return nil, err
			}
			return fn(ctx, p)
		},
	}
}

func decodeParams(raw json.RawMessage, into any) error {
	// TODO(builder): skip empty/"null"; json.Decoder with DisallowUnknownFields; map errors to apperr.BadArg("Invalid params: ...").
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return apperr.Wrap(apperr.BadArgs, err, "Invalid params.")
	}
	return nil
}

// Get returns a method by name, or nil.
func (r *Registry) Get(name string) *Method {
	return r.methods[name]
}

// Call invokes a method. Unknown names are apperr.BadArgs with a hint to run `webman api`.
func (r *Registry) Call(ctx context.Context, name string, params json.RawMessage) (any, error) {
	m := r.methods[name]
	if m == nil {
		return nil, apperr.BadArg("Unknown API method: %s.", name).
			WithHint("Run `webman api` to list the available methods.")
	}
	return m.Handler(ctx, params)
}

// List returns all methods sorted by name.
func (r *Registry) List() []MethodInfo {
	out := make([]MethodInfo, 0, len(r.methods))
	for _, m := range r.methods {
		out = append(out, MethodInfo{
			Name:        m.Name,
			Description: m.Description,
			Mutating:    m.Mutating,
			Params:      reflect.New(m.Params).Elem().Interface(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// New builds the registry with every area's methods bound to a.
func New(a *app.App) *Registry {
	r := NewRegistry()
	registerSystem(r, a)
	registerSite(r, a)
	registerNginx(r, a)
	registerHistory(r, a)
	registerTemplate(r, a)
	registerLogs(r, a)
	registerCert(r, a)
	registerDNS(r, a)
	registerDB(r, a)
	return r
}
