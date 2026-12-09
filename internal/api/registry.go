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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"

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
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return apperr.Wrap(apperr.BadArgs, err, "Invalid params: %s.", describeDecodeError(err)).
			WithHint("Run `webman api` to see the params each method takes.")
	}
	if _, err := dec.Token(); err != io.EOF {
		return apperr.BadArg("Invalid params: unexpected data after the JSON value.")
	}
	return nil
}

// describeDecodeError turns a json error into a short sentence.
func describeDecodeError(err error) string {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		if typeErr.Field != "" {
			return fmt.Sprintf("%q must be %s, not %s", typeErr.Field, typeErr.Type, typeErr.Value)
		}
		return fmt.Sprintf("expected %s, got %s", typeErr.Type, typeErr.Value)
	}
	msg := err.Error()
	if field, ok := strings.CutPrefix(msg, "json: unknown field "); ok {
		return "unknown field " + field
	}
	return msg
}

// Get returns a method by name, or nil.
func (r *Registry) Get(name string) *Method {
	return r.methods[name]
}

// Call invokes a method. Unknown names are apperr.BadArgs with a hint to run `webman api`.
func (r *Registry) Call(ctx context.Context, name string, params json.RawMessage) (any, error) {
	m := r.methods[name]
	if m == nil {
		e := apperr.BadArg("Unknown API method: %s.", name)
		if near := r.suggest(name); len(near) > 0 {
			return nil, e.WithHint("Did you mean: %s? Run `webman api` to list the methods.", strings.Join(near, ", "))
		}
		return nil, e.WithHint("Run `webman api` to list the available methods.")
	}
	return m.Handler(ctx, params)
}

// suggest returns up to three method names that share the area prefix or a word with name.
func (r *Registry) suggest(name string) []string {
	area, _, _ := strings.Cut(name, ".")
	var out []string
	for _, m := range r.List() {
		if strings.HasPrefix(m.Name, area+".") || strings.Contains(m.Name, name) || strings.Contains(name, m.Name) {
			out = append(out, m.Name)
		}
	}
	return out[:min(len(out), 3)]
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
	registerUpdate(r, a)
	return r
}

// Shape describes a params type for humans, e.g. `{site: string, certs?: bool}`.
// `-` means the method takes no params; `?` marks optional (omitempty) fields.
func Shape(t reflect.Type) string {
	if t == nil {
		return "-"
	}
	s := shape(t, 0)
	if s == "{}" {
		return "-"
	}
	return s
}

func shape(t reflect.Type, depth int) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeFor[json.RawMessage]() {
		return "any"
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "bool"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if t.PkgPath() == "time" {
			return "duration"
		}
		return "int"
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Slice, reflect.Array:
		return "[]" + shape(t.Elem(), depth+1)
	case reflect.Map:
		return "map<" + shape(t.Key(), depth+1) + ", " + shape(t.Elem(), depth+1) + ">"
	case reflect.Interface:
		return "any"
	case reflect.Struct:
		if t.PkgPath() == "time" {
			return "string"
		}
		if depth >= 1 {
			return "object"
		}
		var fields []string
		collectFields(t, depth, &fields)
		return "{" + strings.Join(fields, ", ") + "}"
	}
	return "any"
}

func collectFields(t reflect.Type, depth int, out *[]string) {
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" || !f.IsExported() {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
			collectFields(f.Type, depth, out)
			continue
		}
		if name == "" {
			name = f.Name
		}
		if strings.Contains(opts, "omitempty") {
			name += "?"
		}
		*out = append(*out, name+": "+shape(f.Type, depth+1))
	}
}
