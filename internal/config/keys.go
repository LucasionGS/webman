package config

// Key access for `webman config get|set`. Keys are dotted yaml paths, e.g.
// "nginx.conf_dir", "web.root", "dns.providers.cloudflare.account_id".
// Slices (templates.sources) are not settable by key; they have their own
// commands (`template source add|remove`).

// KeyInfo describes one settable config key.
type KeyInfo struct {
	Key   string `json:"key"`   // dotted path, e.g. "nginx.layout"
	Type  string `json:"type"`  // "string" | "int" | "bool" | "map"
	Value string `json:"value"` // current value, formatted
}

// Keys lists every scalar key with its current value, in struct order.
func (c *Config) Keys() []KeyInfo {
	// TODO(builder): walk the struct by reflection using yaml tags; include map entries under dns.providers.
	panic("not implemented")
}

// Get returns the formatted value of a dotted key.
// Fails with apperr.BadArgs for unknown keys, listing the closest key in the hint.
func (c *Config) Get(key string) (string, error) {
	// TODO(builder): reflection lookup by yaml tag path.
	panic("not implemented")
}

// Set parses value for the key's type and stores it. Does not save; call Save.
// Fails with apperr.BadArgs for unknown keys or values that don't parse (`nginx.layout` must be one of the Layout* constants).
func (c *Config) Set(key, value string) error {
	// TODO(builder): reflection set by yaml tag path + per-key validation.
	panic("not implemented")
}
