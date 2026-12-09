package config

// Key access for `webman config get|set`. Keys are dotted yaml paths, e.g.
// "nginx.conf_dir", "web.root", "dns.providers.cloudflare.account_id".
// Slices of structs (templates.sources) are not settable by key; they have
// their own commands (`template source add|remove`).

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"go.yaml.in/yaml/v3"
)

// KeyInfo describes one settable config key.
type KeyInfo struct {
	Key   string `json:"key"`   // dotted path, e.g. "nginx.layout"
	Type  string `json:"type"`  // "string" | "int" | "bool" | "list" (comma-separated strings)
	Value string `json:"value"` // current value, formatted
}

// keySegment is what a map key (provider name, option name) may look like.
var keySegment = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// hiddenKeys are top-level fields that are not user settings.
var hiddenKeys = map[string]bool{"version": true}

// validators check the value of specific keys, on top of the type check.
var validators = map[string]func(key, value string) error{
	"nginx.layout":        oneOf(LayoutSites, LayoutConfD, LayoutCustom),
	"certbot.method":      oneOf("nginx", "webroot"),
	"dns.ttl":             atLeast(1),
	"db.history_limit":    atLeast(0),
	"db.page_size":        atLeast(1),
	"nginx.naming":        contains("{domain}"),
	"logs.access_pattern": contains("{domain}"),
	"logs.error_pattern":  contains("{domain}"),
}

func oneOf(allowed ...string) func(key, value string) error {
	return func(key, value string) error {
		for _, a := range allowed {
			if value == a {
				return nil
			}
		}
		return apperr.BadArg("Invalid value for %s: %q.", key, value).
			WithHint("Allowed values: %s.", strings.Join(allowed, ", "))
	}
}

func atLeast(min int) func(key, value string) error {
	return func(key, value string) error {
		n, err := strconv.Atoi(value)
		if err != nil || n < min {
			return apperr.BadArg("Invalid value for %s: %q.", key, value).
				WithHint("It must be a whole number of at least %d.", min)
		}
		return nil
	}
}

func contains(placeholder string) func(key, value string) error {
	return func(key, value string) error {
		if !strings.Contains(value, placeholder) {
			return apperr.BadArg("Invalid value for %s: %q.", key, value).
				WithHint("It must contain %s.", placeholder)
		}
		return nil
	}
}

// leaf is a resolved scalar (or string list) setting.
type leaf struct {
	typ string
	get func() (reflect.Value, bool)
	put func(reflect.Value)
}

var (
	errUnknown     = errors.New("unknown key")
	errGroup       = errors.New("not a setting")
	errNotSettable = errors.New("not settable by key")
)

// yamlName returns a struct field's yaml key, or "" when it is not serialised.
func yamlName(f reflect.StructField) string {
	if !f.IsExported() {
		return ""
	}
	tag := f.Tag.Get("yaml")
	if tag == "-" {
		return ""
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "" {
		name = strings.ToLower(f.Name)
	}
	return name
}

// leafType maps a Go type to a KeyInfo type, or "" when it is not a scalar.
func leafType(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Int:
		return "int"
	case reflect.Bool:
		return "bool"
	case reflect.Slice:
		if t.Elem().Kind() == reflect.String {
			return "list"
		}
	}
	return ""
}

// resolve walks v along parts. With create it adds missing map entries (for Set).
func resolve(v reflect.Value, parts []string, create bool) (*leaf, error) {
	if typ := leafType(v.Type()); typ != "" {
		if len(parts) > 0 {
			return nil, errUnknown
		}
		return &leaf{
			typ: typ,
			get: func() (reflect.Value, bool) { return v, true },
			put: func(nv reflect.Value) { v.Set(nv) },
		}, nil
	}
	switch v.Kind() {
	case reflect.Struct:
		if len(parts) == 0 {
			return nil, errGroup
		}
		for i := range v.NumField() {
			if yamlName(v.Type().Field(i)) == parts[0] {
				return resolve(v.Field(i), parts[1:], create)
			}
		}
		return nil, errUnknown
	case reflect.Map:
		if len(parts) == 0 {
			return nil, errGroup
		}
		if v.Type().Key().Kind() != reflect.String || !keySegment.MatchString(parts[0]) {
			return nil, errUnknown
		}
		key := reflect.ValueOf(parts[0]).Convert(v.Type().Key())
		elem := v.Type().Elem()
		cur := v.MapIndex(key)
		if elem.Kind() == reflect.Map {
			if !cur.IsValid() || cur.IsNil() {
				if !create {
					return nil, errUnknown
				}
				cur = reflect.MakeMap(elem)
				if v.IsNil() {
					v.Set(reflect.MakeMap(v.Type()))
				}
				v.SetMapIndex(key, cur)
			}
			return resolve(cur, parts[1:], create)
		}
		typ := leafType(elem)
		if typ == "" || len(parts) > 1 {
			return nil, errUnknown
		}
		if !cur.IsValid() && !create {
			return nil, errUnknown
		}
		return &leaf{
			typ: typ,
			get: func() (reflect.Value, bool) {
				got := v.MapIndex(key)
				return got, got.IsValid()
			},
			put: func(nv reflect.Value) {
				if v.IsNil() {
					v.Set(reflect.MakeMap(v.Type()))
				}
				v.SetMapIndex(key, nv.Convert(elem))
			},
		}, nil
	case reflect.Slice:
		return nil, errNotSettable
	}
	return nil, errUnknown
}

// format renders a leaf value the way `config get` prints it.
func format(v reflect.Value) string {
	switch v.Kind() {
	case reflect.String:
		return v.String()
	case reflect.Int:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Slice:
		parts := make([]string, v.Len())
		for i := range parts {
			parts[i] = v.Index(i).String()
		}
		return strings.Join(parts, ",")
	}
	return fmt.Sprint(v.Interface())
}

// walk appends every scalar key under v to out, in struct order (map entries sorted).
func walk(v reflect.Value, prefix string, out *[]KeyInfo) {
	if typ := leafType(v.Type()); typ != "" {
		*out = append(*out, KeyInfo{Key: prefix, Type: typ, Value: format(v)})
		return
	}
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			name := yamlName(v.Type().Field(i))
			if name == "" || (prefix == "" && hiddenKeys[name]) {
				continue
			}
			walk(v.Field(i), joinKey(prefix, name), out)
		}
	case reflect.Map:
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		for _, k := range keys {
			walk(v.MapIndex(k), joinKey(prefix, k.String()), out)
		}
	}
}

func joinKey(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

// Keys lists every scalar key with its current value, in struct order.
func (c *Config) Keys() []KeyInfo {
	out := []KeyInfo{}
	walk(reflect.ValueOf(c).Elem(), "", &out)
	return out
}

// Lookup returns the type and current value of a dotted key.
// Fails with apperr.BadArgs for unknown keys, listing the closest keys in the hint.
func (c *Config) Lookup(key string) (KeyInfo, error) {
	l, err := c.resolveKey(key, false)
	if err != nil {
		return KeyInfo{}, err
	}
	v, ok := l.get()
	if !ok {
		return KeyInfo{}, c.keyError(key, errUnknown)
	}
	return KeyInfo{Key: key, Type: l.typ, Value: format(v)}, nil
}

// Get returns the formatted value of a dotted key.
// Fails with apperr.BadArgs for unknown keys, listing the closest key in the hint.
func (c *Config) Get(key string) (string, error) {
	info, err := c.Lookup(key)
	if err != nil {
		return "", err
	}
	return info.Value, nil
}

// Set parses value for the key's type and stores it. Does not save; call Save.
// Fails with apperr.BadArgs for unknown keys or values that don't parse (`nginx.layout` must be one of the Layout* constants).
func (c *Config) Set(key, value string) error {
	l, err := c.resolveKey(key, true)
	if err != nil {
		return err
	}
	nv, err := parseValue(key, l.typ, value)
	if err != nil {
		return err
	}
	if check := validators[key]; check != nil {
		if err := check(key, value); err != nil {
			return err
		}
	}
	l.put(nv)
	return nil
}

func (c *Config) resolveKey(key string, create bool) (*leaf, error) {
	parts := strings.Split(key, ".")
	if hiddenKeys[parts[0]] {
		return nil, c.keyError(key, errUnknown)
	}
	l, err := resolve(reflect.ValueOf(c).Elem(), parts, create)
	if err != nil {
		return nil, c.keyError(key, err)
	}
	return l, nil
}

func parseValue(key, typ, value string) (reflect.Value, error) {
	switch typ {
	case "int":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return reflect.Value{}, apperr.BadArg("Invalid value for %s: %q is not a whole number.", key, value)
		}
		return reflect.ValueOf(n), nil
	case "bool":
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "yes", "on", "1":
			return reflect.ValueOf(true), nil
		case "false", "no", "off", "0":
			return reflect.ValueOf(false), nil
		}
		return reflect.Value{}, apperr.BadArg("Invalid value for %s: %q is not true or false.", key, value)
	case "list":
		items := []string{}
		for _, item := range strings.Split(value, ",") {
			if item = strings.TrimSpace(item); item != "" {
				items = append(items, item)
			}
		}
		return reflect.ValueOf(items), nil
	}
	return reflect.ValueOf(value), nil
}

// keyError builds the BadArgs error for a key that did not resolve.
func (c *Config) keyError(key string, cause error) error {
	switch cause {
	case errGroup:
		var under []string
		for _, k := range c.Keys() {
			if strings.HasPrefix(k.Key, key+".") {
				under = append(under, k.Key)
			}
		}
		e := apperr.BadArg("%s is a group of settings, not a setting.", key)
		if len(under) > 0 {
			e.WithHint("Settings under it: %s.", strings.Join(under, ", "))
		}
		return e
	case errNotSettable:
		return apperr.BadArg("%s is a list and can't be changed by key.", key).
			WithHint("Edit it with `webman config edit`.")
	}
	e := apperr.BadArg("Unknown setting: %s.", key)
	if near := c.CloseKeys(key); len(near) > 0 {
		return e.WithHint("Did you mean: %s?", strings.Join(near, ", "))
	}
	return e.WithHint("Run `webman config get` to list the settings.")
}

// CloseKeys returns up to three existing keys that resemble key, best first.
func (c *Config) CloseKeys(key string) []string {
	type scored struct {
		key     string
		overlap int
		dist    int
	}
	words := func(s string) map[string]bool {
		set := map[string]bool{}
		for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == '_' || r == '-' }) {
			set[w] = true
		}
		return set
	}
	want := words(strings.ToLower(key))
	var found []scored
	for _, k := range c.Keys() {
		overlap := 0
		for w := range words(k.Key) {
			if want[w] {
				overlap++
			}
		}
		dist := levenshtein(strings.ToLower(key), k.Key)
		if overlap > 0 || dist <= len(key)/3+1 {
			found = append(found, scored{k.Key, overlap, dist})
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].overlap != found[j].overlap {
			return found[i].overlap > found[j].overlap
		}
		return found[i].dist < found[j].dist
	})
	var out []string
	for _, f := range found[:min(len(found), 3)] {
		out = append(out, f.key)
	}
	return out
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// Validate parses config.yaml content strictly (unknown fields are an error)
// and checks every known key's value. It returns the parsed Config.
func Validate(data []byte) (*Config, error) {
	cfg := Defaults()
	data = dropObsoleteKeys(data)
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, apperr.Wrap(apperr.General, err, "The config is not valid.").WithDetail(err.Error())
	}
	for _, k := range cfg.Keys() {
		check := validators[k.Key]
		if check == nil || k.Value == "" {
			continue
		}
		if err := check(k.Key, k.Value); err != nil {
			ae := apperr.From(err)
			return nil, apperr.Failed("The config is not valid: %s", ae.Message).WithDetail(ae.Hint)
		}
	}
	return cfg, nil
}

// obsoleteKeys are top-level sections that older builds wrote and that are
// now ignored, so a strict decode of an old config.yaml doesn't fail on them.
var obsoleteKeys = []string{
	"history", // history dir and keep moved root-side (/etc/webman/helper.yaml)
}

// dropObsoleteKeys removes obsoleteKeys from the top level of a YAML
// document. Input that doesn't parse as a mapping is returned unchanged, so
// the strict decode reports the real error.
func dropObsoleteKeys(data []byte) []byte {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return data
	}
	root := doc.Content[0]
	kept := root.Content[:0]
	dropped := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		if slices.Contains(obsoleteKeys, root.Content[i].Value) {
			dropped = true
			continue
		}
		kept = append(kept, root.Content[i], root.Content[i+1])
	}
	if !dropped {
		return data
	}
	root.Content = kept
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return data
	}
	return out
}
