package views

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/db"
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

// runDump writes the dump through the service (temp file, atomic rename, gzip by
// extension). An existing file is only replaced after a confirmation.
func (v *Databases) runDump(output string) tea.Cmd {
	return v.dumpTo(output, false)
}

// dumpTo runs the dump task; overwrite replaces an existing file.
func (v *Databases) dumpTo(output string, overwrite bool) tea.Cmd {
	v.form = nil
	a, profile, database := v.ctx.App, v.profile, v.database
	return ui.Msg(ui.TaskMsg{
		Title: "Dumping " + database,
		Run: func(ctx context.Context, sink progress.Sink) error {
			res, err := a.DB.DumpToFile(ctx, profile, database, output, overwrite, sink)
			if err != nil {
				return err
			}
			sink.Step("Wrote " + res.File)
			return nil
		},
		Done: func(err error) tea.Msg {
			if errors.Is(err, db.ErrFileExists) {
				return ui.ConfirmMsg{
					Question: fmt.Sprintf("Overwrite %s?", output),
					Detail:   "The file already exists.",
					OnYes:    func() tea.Cmd { return v.dumpTo(output, true) },
				}
			}
			return dbDoneMsg{text: "Dumped " + database + " to " + output + ".", err: err}
		},
	})
}

// runImport confirms, then loads the file (.gz is decompressed) in the task modal.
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
					return a.DB.ImportFile(ctx, profile, database, file, db.ImportOptions{}, sink)
				},
				Done: func(err error) tea.Msg {
					return dbDoneMsg{text: "Imported " + file + " into " + database + ".", err: err, reload: "tables"}
				},
			})
		},
	})
}
