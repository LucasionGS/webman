// Command webman manages nginx vhosts, logs, certbot certificates, DNS,
// databases and project templates. Installed as `webman` with a `wm` symlink;
// the help text uses whichever name it was invoked as.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"syscall"

	"github.com/LucasionGS/webman/internal/cli"
	"github.com/LucasionGS/webman/internal/tui"
)

func main() {
	os.Exit(run())
}

func run() (code int) {
	name := filepath.Base(os.Args[0])
	if name != "wm" {
		name = "webman"
	}
	trace := slices.Contains(os.Args[1:], "--trace")

	// A panic is a bug: print one line (plus the stack with --trace) instead of a crash dump.
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "%s crashed: %v\n", name, r)
			if trace {
				_, _ = os.Stderr.Write(debug.Stack())
			} else {
				fmt.Fprintln(os.Stderr, "Run the command again with --trace and please report this issue.")
			}
			code = 1
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return cli.Execute(ctx, cli.Options{
		Name:   name,
		Args:   os.Args[1:],
		RunTUI: tui.Run,
	})
}
