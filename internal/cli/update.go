package cli

import (
	"fmt"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/textx"
	"github.com/LucasionGS/webman/internal/update"
	"github.com/spf13/cobra"
)

// notesPreviewLines is how many lines of release notes `update` shows before asking.
const notesPreviewLines = 6

// newUpdateCmd is `webman update [--check] [--force] [--version X]`.
func newUpdateCmd(e *Env) *cobra.Command {
	var opts struct {
		Check   bool
		Force   bool
		Version string
	}
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update webman to the latest release",
		Long:  "Check GitHub for a newer webman release and install it over this binary, after verifying its checksum and test-running it. When the binary's directory is not writable by you (e.g. /usr/local/bin), the replacement goes through sudo.",
		Args:  Args(0, 0),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := e.App()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			check, err := a.Update.Resolve(ctx, opts.Version)
			if err != nil {
				return err
			}
			if opts.Check {
				return e.Print.Result(check, func() { e.printUpdateCheck(check) })
			}

			cmp := check.Compare()
			if !check.ShouldInstall(opts.Force, opts.Version != "") {
				res := &update.InstallResult{Previous: check.Current, Version: check.Current, Tag: "v" + check.Current}
				return e.Print.Result(res, func() {
					if cmp == 0 {
						e.Print.Line("webman %s is up to date.", check.Current)
					} else {
						e.Print.Line("webman %s is newer than the latest release (%s); nothing to do.", check.Current, textx.Safe(check.Latest))
					}
				})
			}
			if !check.PlatformBuild {
				return apperr.Failed("webman %s has no build for this platform (%s).", check.Latest, check.Platform).
					WithHint("See %s.", textx.Safe(check.URL))
			}

			e.printUpdatePreview(check)
			verb := "Update"
			switch {
			case cmp == 0:
				verb = "Reinstall"
			case cmp < 0:
				verb = "Downgrade"
			}
			ok, err := e.Prompt.Confirm(fmt.Sprintf("%s webman %s → %s?", verb, check.Current, check.Latest))
			if err != nil {
				return err
			}
			if !ok {
				return apperr.Failed("Cancelled.")
			}

			res, err := a.Update.Install(ctx, &update.InstallOptions{Force: opts.Force, Version: check.Tag}, e.Print.Sink())
			if err != nil {
				return err
			}
			return e.Print.Result(res, func() {
				if !res.Updated {
					e.Print.Line("webman %s is up to date.", res.Version)
					return
				}
				past := map[string]string{"Update": "Updated", "Reinstall": "Reinstalled", "Downgrade": "Downgraded"}[verb]
				e.Print.Done("%s webman %s → %s at %s", past, res.Previous, res.Version, res.Path)
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.Check, "check", "c", false, "Only report whether an update is available")
	cmd.Flags().BoolVarP(&opts.Force, "force", "f", false, "Reinstall even when already up to date")
	cmd.Flags().StringVar(&opts.Version, "version", "", "Install this `VERSION` instead of the latest (e.g. 0.2.0)")
	return cmd
}

// printUpdateCheck prints the human `update --check` report.
func (e *Env) printUpdateCheck(c *update.CheckResult) {
	e.Print.KeyValues([][2]string{
		{"Current", c.Current},
		{"Latest", c.Latest + released(c)},
		{"Release", c.URL},
	})
	switch {
	case !c.UpdateAvailable:
		e.Print.Line("webman is up to date.")
	case !c.PlatformBuild:
		e.Print.Line("webman %s is available, but has no build for %s.", textx.Safe(c.Latest), c.Platform)
	default:
		e.Print.Line("An update is available. Run `%s update` to install it.", e.Name)
	}
}

// printUpdatePreview prints `current → latest` and the start of the release notes.
func (e *Env) printUpdatePreview(c *update.CheckResult) {
	e.Print.Line("webman %s → %s%s", c.Current, textx.Safe(c.Latest), released(c))
	if strings.TrimSpace(c.Notes) == "" {
		e.Print.Line("Release notes: %s", textx.Safe(c.URL))
		return
	}
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(strings.TrimSpace(c.Notes), "\r\n", "\n"), "\n") {
		if len(lines) == 0 && strings.TrimSpace(l) == "" {
			continue
		}
		lines = append(lines, l)
	}
	more := len(lines) > notesPreviewLines
	if more {
		lines = lines[:notesPreviewLines]
	}
	e.Print.Line("")
	for _, l := range lines {
		e.Print.Line("  %s", textx.Safe(strings.TrimRight(l, " \t")))
	}
	if more {
		e.Print.Line("  ... (full notes: %s)", textx.Safe(c.URL))
	}
	e.Print.Line("")
}

// released returns " (released 2006-01-02)", or "" when the date is unknown.
func released(c *update.CheckResult) string {
	if c.PublishedAt == nil {
		return ""
	}
	return " (released " + c.PublishedAt.Local().Format("2006-01-02") + ")"
}
