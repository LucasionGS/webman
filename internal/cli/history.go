package cli

import (
	"fmt"
	"strings"

	"github.com/LucasionGS/webman/internal/history"
	"github.com/spf13/cobra"
)

// newHistoryCmd is `webman history [ID]`.
func newHistoryCmd(e *Env) *cobra.Command {
	var opts struct{ Diff bool }
	cmd := &cobra.Command{
		Use:   "history [ID]",
		Short: "List recorded changes, or show one with its diff",
		Args:  Args(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := e.App()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if len(args) == 1 {
				d, err := a.History.Get(ctx, args[0])
				if err != nil {
					return err
				}
				return e.Print.Result(d, func() { e.printHistoryDetail(d) })
			}
			entries, err := a.History.List(ctx)
			if err != nil {
				return err
			}
			if !opts.Diff {
				return e.Print.Result(entries, func() { e.printHistoryList(entries) })
			}
			details := []*history.Detail{}
			for _, en := range entries {
				d, err := a.History.Get(ctx, en.ID)
				if err != nil {
					return err
				}
				details = append(details, d)
			}
			return e.Print.Result(details, func() {
				if len(details) == 0 {
					e.Print.Line("No changes recorded yet.")
				}
				for i, d := range details {
					if i > 0 {
						e.Print.Line("")
					}
					e.printHistoryDetail(d)
				}
			})
		},
	}
	cmd.Flags().BoolVarP(&opts.Diff, "diff", "d", false, "Show diffs when listing")
	return cmd
}

// newRollbackCmd is `webman rollback [ID]` (asks unless -y).
func newRollbackCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "rollback [ID]",
		Short: "Restore the files of a recorded change (default: the latest)",
		Args:  Args(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := e.App()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			id := ""
			if len(args) == 1 {
				id = args[0]
			}
			id, err = a.History.Resolve(ctx, id, true)
			if err != nil {
				return err
			}
			d, err := a.History.Get(ctx, id)
			if err != nil {
				return err
			}

			e.Print.Step("Rolling back %s (%s).", d.ID, d.Summary)
			if d.Partial {
				e.Print.Warn("This change was made with --no-snapshot; the contents of directories it removed can't be restored.")
			}
			changes := rollbackPreview(d)
			if len(changes) == 0 {
				e.Print.Step("The files already match this snapshot; the validation and post commands still run.")
			}
			for _, c := range changes {
				fmt.Fprint(e.Err, c)
			}
			ok, err := e.Prompt.Confirm(fmt.Sprintf("Restore %d path(s) to their state before %s?", len(d.Files), d.ID))
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			entry, err := a.History.Rollback(ctx, d.ID)
			if err != nil {
				return err
			}
			return e.Print.Result(entry, func() {
				for _, n := range entry.Notes {
					e.Print.Warn("%s", n)
				}
				e.Print.Done("Rolled back %s. The rollback is recorded as %s.", d.ID, entry.ID)
			})
		},
	}
}

// rollbackPreview returns diffs from the current files to the snapshot (what a rollback changes).
func rollbackPreview(d *history.Detail) []string {
	snaps := map[string]history.FileSnapshot{}
	for _, f := range d.Files {
		snaps[f.Path] = f
	}
	var out []string
	for _, fd := range d.Diffs {
		if fd.Unified == "" {
			continue
		}
		if fd.Binary || (fd.Before == "" && fd.After == "") {
			f := snaps[fd.Path]
			switch f.Kind {
			case history.KindMissing:
				out = append(out, fmt.Sprintf("Remove %s\n", fd.Path))
			case history.KindSymlink:
				out = append(out, fmt.Sprintf("Restore %s as a symlink to %s\n", fd.Path, f.Target))
			case history.KindDir:
				out = append(out, fmt.Sprintf("Restore the directory %s (mode %04o, owner %d:%d)\n", fd.Path, f.Mode, f.UID, f.GID))
			default:
				out = append(out, fmt.Sprintf("Restore %s (%d bytes, mode %04o)\n", fd.Path, f.Size, f.Mode))
			}
			continue
		}
		diff := history.UnifiedDiff(fd.After, fd.Before, fd.Path+" (current)", fd.Path+" (restored)")
		if diff == "" {
			diff = fd.Unified
		}
		out = append(out, diff)
	}
	return out
}

// printHistoryList prints the entries table.
func (e *Env) printHistoryList(entries []history.Entry) {
	if len(entries) == 0 {
		e.Print.Line("No changes recorded yet.")
		return
	}
	rows := make([][]string, 0, len(entries))
	for _, en := range entries {
		rows = append(rows, []string{en.ID, en.Time.Local().Format("2006-01-02 15:04"), en.User, en.Status, en.Summary})
	}
	e.Print.Table([]string{"ID", "Time", "User", "Status", "Summary"}, rows)
}

// printHistoryDetail prints one entry, its files and the diffs since it.
func (e *Env) printHistoryDetail(d *history.Detail) {
	pairs := [][2]string{
		{"ID", d.ID},
		{"Time", d.Time.Local().Format("2006-01-02 15:04:05")},
		{"Change", d.Summary},
		{"User", d.User},
		{"Status", d.Status},
	}
	if d.RollbackOf != "" {
		pairs = append(pairs, [2]string{"Rollback of", d.RollbackOf})
	}
	if d.Partial {
		pairs = append(pairs, [2]string{"Note", "made with --no-snapshot; removed directory contents were not saved"})
	}
	e.Print.KeyValues(pairs)
	for _, n := range d.Notes {
		e.Print.Line("Note: %s", n)
	}
	e.Print.Line("\nFiles before the change:")
	for _, f := range d.Files {
		desc := f.Kind
		switch f.Kind {
		case history.KindSymlink:
			desc = "symlink -> " + f.Target
		case history.KindFile:
			desc = fmt.Sprintf("file, %d bytes, mode %04o", f.Size, f.Mode)
			if f.Skipped {
				desc += ", content not snapshotted"
			}
		case history.KindMissing:
			desc = "did not exist"
		}
		e.Print.Line("  %s (%s)", f.Path, desc)
	}
	changed := false
	for _, fd := range d.Diffs {
		if fd.Unified == "" {
			continue
		}
		if !changed {
			e.Print.Line("\nDifferences between the snapshot and the current files:")
			changed = true
		}
		e.Print.Line("%s", strings.TrimRight(fd.Unified, "\n"))
	}
	if !changed {
		e.Print.Line("\nThe current files match the snapshot.")
	}
}
