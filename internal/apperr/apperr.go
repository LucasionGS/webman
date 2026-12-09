// Package apperr is the error model shared by every layer. Services return
// *Error (or wrap one) for failures the user can act on; the CLI maps the Code
// to the process exit code and prints Message + Hint, and `--json` prints the
// struct itself. It is a leaf package: anything may import it.
package apperr

import (
	"context"
	"errors"
	"fmt"
)

// Code is a process exit code. The values are part of the stable CLI contract.
type Code int

const (
	// OK is success (exit 0). Never stored in an *Error.
	OK Code = 0
	// General is any failure without a more specific class (exit 1).
	General Code = 1
	// BadArgs is a usage error: missing/invalid arguments or flags, unknown site, missing confirmation without a TTY (exit 2).
	BadArgs Code = 2
	// Validation means a config validation failed (`nginx -t`) and the change was rolled back (exit 3).
	Validation Code = 3
	// NeedsSudo means a privileged step needed a sudo password and no TTY was available (exit 4).
	NeedsSudo Code = 4
	// MissingDep means a required system tool or package is not installed (exit 5).
	MissingDep Code = 5
)

// String returns the snake_case name of the code, used as `kind` in JSON errors.
func (c Code) String() string {
	switch c {
	case OK:
		return "ok"
	case BadArgs:
		return "bad_args"
	case Validation:
		return "validation"
	case NeedsSudo:
		return "needs_sudo"
	case MissingDep:
		return "missing_dependency"
	default:
		return "general"
	}
}

// Error is a user-facing failure with an exit code and an optional fix hint.
type Error struct {
	Code    Code   `json:"code"`
	Kind    string `json:"kind"`             // Code.String(), filled by the constructors
	Message string `json:"message"`          // one readable sentence, including the failing value
	Hint    string `json:"hint,omitempty"`   // how to fix it, e.g. "Install it with: sudo pacman -S certbot"
	Detail  string `json:"detail,omitempty"` // multi-line tool output, e.g. the `nginx -t` output
	Err     error  `json:"-"`                // wrapped cause; printed only with --trace

	// ShowUsage asks the CLI to print the command's usage block after the message (bad arguments).
	ShowUsage bool `json:"-"`
}

// Error implements the error interface. It returns the message, followed by the cause if there is one.
func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Err)
	}
	return e.Message
}

// Unwrap returns the wrapped cause.
func (e *Error) Unwrap() error { return e.Err }

// WithHint sets the fix hint and returns the error.
func (e *Error) WithHint(format string, args ...any) *Error {
	e.Hint = fmt.Sprintf(format, args...)
	return e
}

// WithDetail sets multi-line detail output (tool output) and returns the error.
func (e *Error) WithDetail(detail string) *Error {
	e.Detail = detail
	return e
}

// WithUsage marks the error so the CLI prints the command's usage after it.
func (e *Error) WithUsage() *Error {
	e.ShowUsage = true
	return e
}

// New creates an *Error with the given code and a formatted message.
func New(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Kind: code.String(), Message: fmt.Sprintf(format, args...)}
}

// Wrap creates an *Error with the given code that wraps err. Returns nil when err is nil.
func Wrap(code Code, err error, format string, args ...any) *Error {
	if err == nil {
		return nil
	}
	e := New(code, format, args...)
	e.Err = err
	return e
}

// Failed is a General error (exit 1).
func Failed(format string, args ...any) *Error { return New(General, format, args...) }

// BadArg is a usage error (exit 2).
func BadArg(format string, args ...any) *Error { return New(BadArgs, format, args...) }

// Invalid is a validation error (exit 3). Pass the validator's output as detail.
func Invalid(detail string, format string, args ...any) *Error {
	return New(Validation, format, args...).WithDetail(detail)
}

// Sudo is a needs-sudo error (exit 4) with the standard hint.
func Sudo(format string, args ...any) *Error {
	return New(NeedsSudo, format, args...).
		WithHint("Run the command in a terminal so sudo can ask for your password, run `sudo -v` first, or add a NOPASSWD sudoers rule for `webman __priv` (see STRUCTURE.md).")
}

// Missing is a missing-dependency error (exit 5). hint should be the install command from system.InstallHint.
func Missing(dep string, hint string) *Error {
	e := New(MissingDep, "%s is not installed.", dep)
	if hint != "" {
		e.Hint = hint
	}
	return e
}

// As returns the *Error in err's chain, or nil.
func As(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return nil
}

// CodeOf returns the exit code for err: OK for nil, the *Error's code when
// one is in the chain, General otherwise.
func CodeOf(err error) Code {
	if err == nil {
		return OK
	}
	if e := As(err); e != nil {
		return e.Code
	}
	return General
}

// IsCanceled reports whether err is a context cancellation (Ctrl+C), which
// the CLI reports without a message.
func IsCanceled(err error) bool {
	return errors.Is(err, context.Canceled)
}

// From converts any error to an *Error (General for unknown errors), for JSON output.
func From(err error) *Error {
	if err == nil {
		return nil
	}
	if e := As(err); e != nil {
		return e
	}
	return &Error{Code: General, Kind: General.String(), Message: err.Error(), Err: err}
}
