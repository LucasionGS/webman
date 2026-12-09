package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/spf13/cobra"
)

// handleError prints err and returns the exit code.
//
// Human: "<message>", then "<hint>" and an indented detail block, then the
// command usage when ShowUsage is set. --trace adds the cause chain.
// --json: {"error": <apperr.Error>} on stderr; stdout stays empty.
// Ctrl+C: no message, exit 1.
func (e *Env) handleError(cmd *cobra.Command, err error) int {
	if err == nil {
		return 0
	}
	if apperr.IsCanceled(err) {
		return int(apperr.General)
	}
	var ec exitCode
	if errors.As(err, &ec) {
		return int(ec)
	}
	ae := apperr.From(err)

	if e.Flags.JSON {
		enc := json.NewEncoder(e.Err)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(map[string]*apperr.Error{"error": ae})
		return int(ae.Code)
	}

	fmt.Fprintln(e.Err, ae.Message)
	if ae.Detail != "" {
		for _, line := range strings.Split(strings.TrimRight(ae.Detail, "\n"), "\n") {
			fmt.Fprintf(e.Err, "  %s\n", line)
		}
	}
	if ae.Hint != "" {
		fmt.Fprintln(e.Err, ae.Hint)
	}
	if e.Flags.Trace {
		for cause := errors.Unwrap(error(ae)); cause != nil; cause = errors.Unwrap(cause) {
			fmt.Fprintf(e.Err, "  caused by: %v\n", cause)
		}
	}
	if ae.ShowUsage && cmd != nil {
		fmt.Fprintln(e.Err)
		e.writeCommandUsage(e.Err, cmd)
	}
	return int(ae.Code)
}
