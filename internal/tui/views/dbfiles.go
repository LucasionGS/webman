package views

import (
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	Path "path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// openDump asks for the output file of a dump (gzip when it ends in .gz).
func (v *Databases) openDump(database string) tea.Cmd {
	if database == "" {
		return nil
	}
	if !v.caps.Dump {
		return ui.Err(apperr.Failed("This database engine does not support dumps here."))
	}
	v.database = database
	name := fmt.Sprintf("%s-%s.sql.gz", database, time.Now().Format("20060102-150405"))
	file := ui.Text("file", "File", name, "ends in .gz = compressed; relative to the current directory")
	file.Required = true
	v.form = ui.NewForm("Dump "+database, file)
	v.action = formDump
	return nil
}

// openImport asks for the SQL file (.gz is decompressed) to load into a database.
func (v *Databases) openImport(database string) tea.Cmd {
	if database == "" {
		return nil
	}
	if !v.caps.Import {
		return ui.Err(apperr.Failed("This database engine does not support imports here."))
	}
	v.database = database
	file := ui.Text("file", "File", "", "path of an .sql or .sql.gz file")
	file.Required = true
	v.form = ui.NewForm("Import into "+database, file)
	v.action = formImport
	return nil
}

// runDump writes the dump to a temporary file next to the target and renames it when complete.
func (v *Databases) runDump(output string) tea.Cmd {
	v.form = nil
	a, profile, database := v.ctx.App, v.profile, v.database
	return ui.Msg(ui.TaskMsg{
		Title: "Dumping " + database,
		Run: func(ctx context.Context, sink progress.Sink) error {
			tmp, err := os.CreateTemp(Path.Dir(output), "."+Path.Base(output)+".*.part")
			if err != nil {
				return apperr.Wrap(apperr.General, err, "Failed to create %s.", output)
			}
			defer os.Remove(tmp.Name())
			bw := bufio.NewWriterSize(tmp, 1<<20)
			var w io.Writer = bw
			var zw *gzip.Writer
			if strings.HasSuffix(output, ".gz") {
				zw = gzip.NewWriter(bw)
				w = zw
			}
			dumpErr := a.DB.Dump(ctx, profile, database, w, sink)
			if zw != nil {
				if err := zw.Close(); err != nil && dumpErr == nil {
					dumpErr = err
				}
			}
			if err := bw.Flush(); err != nil && dumpErr == nil {
				dumpErr = err
			}
			if err := tmp.Close(); err != nil && dumpErr == nil {
				dumpErr = err
			}
			if dumpErr != nil {
				return dumpErr
			}
			if err := os.Rename(tmp.Name(), output); err != nil {
				return apperr.Wrap(apperr.General, err, "Failed to move the dump to %s.", output)
			}
			sink.Step("Wrote " + output)
			return nil
		},
		Done: func(err error) tea.Msg {
			return dbDoneMsg{text: "Dumped " + database + " to " + output + ".", err: err}
		},
	})
}

// runImport confirms, then loads the file in the task modal.
func (v *Databases) runImport(file string) tea.Cmd {
	v.form = nil
	a, profile, database := v.ctx.App, v.profile, v.database
	return ui.Msg(ui.ConfirmMsg{
		Question: fmt.Sprintf("Import %s into %s?", file, database),
		Detail:   "Tables in the file replace existing tables with the same names.",
		OnYes: func() tea.Cmd {
			return ui.Msg(ui.TaskMsg{
				Title: "Importing into " + database,
				Run: func(ctx context.Context, sink progress.Sink) error {
					f, err := os.Open(file)
					if err != nil {
						return apperr.BadArg("Cannot open %s: %v.", file, err)
					}
					defer f.Close()
					var r io.Reader = bufio.NewReader(f)
					if strings.HasSuffix(file, ".gz") {
						zr, err := gzip.NewReader(r)
						if err != nil {
							return apperr.Wrap(apperr.BadArgs, err, "%s is not a valid gzip file.", file)
						}
						defer zr.Close()
						r = zr
					}
					return a.DB.Import(ctx, profile, database, r, sink)
				},
				Done: func(err error) tea.Msg {
					return dbDoneMsg{text: "Imported " + file + " into " + database + ".", err: err, reload: "tables"}
				},
			})
		},
	})
}
