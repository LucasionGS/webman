package cli

// EditBytes writes content to a temp file named after name (keeping its
// extension for syntax highlighting), opens the editor (config.Editor →
// $VISUAL → $EDITOR → vim → nano → vi) attached to the terminal and returns
// the edited bytes. changed is false when the content is identical.
// Without Interactive() it returns apperr.BadArgs ("Editing needs a terminal.").
//
// Used by `site edit` (visudo-style loop: on apperr.Validation, print the
// detail and ask "Edit again? [y/N]") and `config edit`.
func (e *Env) EditBytes(name string, content []byte) (edited []byte, changed bool, err error) {
	// TODO(builder)
	panic("not implemented")
}
