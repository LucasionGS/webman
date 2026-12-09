package cli

import (
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/db"
	"github.com/spf13/cobra"
)

// cellWidth is the longest cell shown in human tables; --json is never truncated.
const cellWidth = 60

// newDBCmd is `webman db ...`. Every subcommand takes -p/--profile. Commands
// the profile's engine can't do (db.Capabilities) fail with BadArgs.
func newDBCmd(e *Env) *cobra.Command {
	var profile string
	cmd := group("db", "Browse and administer databases")
	cmd.PersistentFlags().StringVarP(&profile, "profile", "p", "", "Connection `PROFILE` (default from config)")

	// run wraps a command body with the App.
	run := func(fn func(cmd *cobra.Command, a *app.App, args []string) error) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) error {
			a, err := e.App()
			if err != nil {
				return err
			}
			return fn(cmd, a, args)
		}
	}

	//#region Profiles
	var add struct {
		Engine, Auth, Host, Socket, User, PasswordCmd, Database string
		Port                                                    int
		PasswordStdin, NoTest                                   bool
		Options                                                 map[string]string
	}
	addCmd := &cobra.Command{Use: "add <NAME>", Short: "Add or replace a connection profile", Args: Args(1, 1),
		RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
			p := db.Profile{Name: args[0], Engine: add.Engine, Auth: add.Auth, Host: add.Host, Port: add.Port, Socket: add.Socket,
				User: add.User, PasswordCmd: add.PasswordCmd, Database: add.Database, Options: add.Options}
			if p.Auth == config.DBAuthPassword && p.PasswordCmd == "" {
				pw, err := e.readSecret(add.PasswordStdin, "Password for "+p.User, "--password-stdin or --password-cmd")
				if err != nil {
					return err
				}
				p.Password = pw
			}
			if err := a.DB.AddProfile(cmd.Context(), p, !add.NoTest); err != nil {
				return err
			}
			info := findProfile(a.DB.Profiles(), p.Name)
			return e.Print.Result(info, func() {
				if add.NoTest {
					e.Print.Done("Saved profile %s (connection not tested).", p.Name)
					return
				}
				e.Print.Done("Saved profile %s; the connection works.", p.Name)
			})
		})}
	af := addCmd.Flags()
	af.StringVar(&add.Engine, "engine", db.DefaultEngine, "Database `ENGINE`")
	af.StringVar(&add.Auth, "auth", config.DBAuthSocket, "Auth `MODE`: socket, password or mycnf")
	af.StringVar(&add.Host, "host", "", "Server `HOST` (default: the local socket)")
	af.IntVar(&add.Port, "port", 0, "Server `PORT`")
	af.StringVar(&add.Socket, "socket", "", "Unix socket `PATH`")
	af.StringVarP(&add.User, "user", "u", "", "`USER` (default: the OS user for socket auth)")
	af.StringVar(&add.PasswordCmd, "password-cmd", "", "Shell `COMMAND` that prints the password")
	af.BoolVar(&add.PasswordStdin, "password-stdin", false, "Read the password from stdin")
	af.StringVarP(&add.Database, "database", "d", "", "Default `DB`")
	af.StringToStringVarP(&add.Options, "option", "o", nil, "Engine option `KEY=VALUE` (mariadb: tls, charset, timeout)")
	af.BoolVar(&add.NoTest, "no-test", false, "Save without testing the connection")

	profileCmd := group("profile", "Manage connection profiles")
	profileCmd.AddCommand(
		addCmd,
		&cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List profiles", Args: Args(0, 0),
			RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
				list := a.DB.Profiles()
				return e.Print.Result(list, func() { e.printProfiles(list) })
			})},
		&cobra.Command{Use: "remove <NAME>", Aliases: []string{"rm"}, Short: "Remove a profile", Args: Args(1, 1),
			RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
				if _, err := a.DB.Profile(args[0]); err != nil {
					return err
				}
				if ok, err := e.Prompt.Confirm(fmt.Sprintf("Remove database profile %s?", args[0])); err != nil || !ok {
					return e.cancelled(err)
				}
				if err := a.DB.RemoveProfile(args[0]); err != nil {
					return err
				}
				return e.Print.Result(map[string]string{"removed": args[0]}, func() { e.Print.Done("Removed profile %s.", args[0]) })
			})},
		&cobra.Command{Use: "test [NAME]", Short: "Test a profile's connection", Args: Args(0, 1),
			RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
				name := profile
				if len(args) == 1 {
					name = args[0]
				}
				info, err := a.DB.Test(cmd.Context(), name)
				if err != nil {
					return err
				}
				return e.Print.Result(info, func() {
					e.Print.KeyValues([][2]string{{"Server", info.Product + " " + info.Version}, {"User", info.User}, {"Engine", info.Engine}})
				})
			})},
	)
	//#endregion

	//#region Browse
	var listOpts struct{ All bool }
	listCmd := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List databases", Args: Args(0, 0),
		RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
			all, err := a.DB.Databases(cmd.Context(), profile)
			if err != nil {
				return err
			}
			list := []db.Database{}
			for _, d := range all {
				if listOpts.All || !d.System {
					list = append(list, d)
				}
			}
			return e.Print.Result(list, func() {
				rows := [][]string{}
				for _, d := range list {
					name := d.Name
					if d.System {
						name += " (system)"
					}
					rows = append(rows, []string{name, strconv.Itoa(d.Tables), dbSize(d.SizeBytes)})
				}
				e.Print.Table([]string{"Database", "Tables", "Size"}, rows)
			})
		})}
	listCmd.Flags().BoolVarP(&listOpts.All, "all", "a", false, "Include system databases")

	tablesCmd := &cobra.Command{Use: "tables <DB>", Short: "List tables", Args: Args(1, 1),
		RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
			list, err := a.DB.Tables(cmd.Context(), profile, args[0])
			if err != nil {
				return err
			}
			return e.Print.Result(list, func() {
				if len(list) == 0 {
					e.Print.Line("Database %s has no tables.", args[0])
					return
				}
				rows := [][]string{}
				for _, t := range list {
					key := "no (read-only)"
					if t.HasKey {
						key = "yes"
					}
					if t.Kind == "view" {
						key = "-"
					}
					rows = append(rows, []string{t.Name, t.Kind, t.Engine, "~" + strconv.FormatInt(t.Rows, 10), dbSize(t.SizeBytes), t.Collation, key})
				}
				e.Print.Table([]string{"Table", "Kind", "Engine", "Rows", "Size", "Collation", "Row key"}, rows)
			})
		})}

	var describeOpts struct{ SQL bool }
	describeCmd := &cobra.Command{Use: "describe <DB> <TABLE>", Aliases: []string{"desc"}, Short: "Show columns, keys and indexes", Args: Args(2, 2),
		RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
			s, err := a.DB.Describe(cmd.Context(), profile, args[0], args[1])
			if err != nil {
				return err
			}
			return e.Print.Result(s, func() { e.printSchema(s, describeOpts.SQL) })
		})}
	describeCmd.Flags().BoolVar(&describeOpts.SQL, "sql", false, "Also print the CREATE statement")

	var rows struct {
		Where  string
		Search string
		Sort   []string // "col", "col:desc" or "-col"
		Limit  int
		Offset int
	}
	rowsCmd := &cobra.Command{Use: "rows <DB> <TABLE>", Short: "Show rows of a table", Args: Args(2, 2),
		RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
			q := db.RowsQuery{DB: args[0], Table: args[1], Where: rows.Where, Search: rows.Search, Limit: rows.Limit, Offset: rows.Offset}
			for _, s := range rows.Sort {
				srt, err := parseSort(s)
				if err != nil {
					return err
				}
				q.Sort = append(q.Sort, srt)
			}
			page, err := a.DB.Rows(cmd.Context(), profile, q)
			if err != nil {
				return err
			}
			return e.Print.Result(page, func() {
				e.printValues(page.Columns, page.Rows)
				total := "?"
				if page.Total >= 0 {
					total = strconv.FormatInt(page.Total, 10)
				}
				key := "read-only: no primary or unique key"
				if len(page.Key) > 0 {
					key = "key: " + strings.Join(page.Key, ", ")
				}
				if len(page.Rows) == 0 {
					e.Print.Step("No rows (%s total; %s).", total, key)
					return
				}
				e.Print.Step("Rows %d-%d of %s (%s).", page.Offset+1, page.Offset+len(page.Rows), total, key)
			})
		})}
	rf := rowsCmd.Flags()
	rf.StringVarP(&rows.Where, "where", "w", "", "SQL `CONDITION` (runs in a read-only transaction)")
	rf.StringVarP(&rows.Search, "search", "s", "", "Substring `TEXT` in any text column")
	rf.StringSliceVar(&rows.Sort, "sort", nil, "Sort by `COLUMN`, or COLUMN:desc (repeatable)")
	rf.IntVarP(&rows.Limit, "limit", "n", 0, "Rows per page `N` (default db.page_size)")
	rf.IntVar(&rows.Offset, "offset", 0, "Skip `N` rows")
	//#endregion

	//#region Query
	var query struct {
		Multi   bool
		MaxRows int
	}
	queryCmd := &cobra.Command{Use: "query <DB> <SQL>", Short: "Run SQL (\"-\" reads it from stdin; DB may be \"\")", Args: Args(2, 2),
		RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
			return e.runDBQuery(cmd, a, profile, args[0], args[1], query.Multi, query.MaxRows)
		})}
	queryCmd.Flags().BoolVarP(&query.Multi, "multi", "m", false, "Allow several statements, run one after another")
	queryCmd.Flags().IntVar(&query.MaxRows, "max-rows", db.DefaultMaxRows, "Show at most `N` rows per result set")

	var historyOpts struct{ Limit int }
	historyCmd := &cobra.Command{Use: "history", Short: "Show the SQL history of `db query`", Args: Args(0, 0),
		RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
			items, err := a.DB.History(historyOpts.Limit)
			if err != nil {
				return err
			}
			return e.Print.Result(items, func() {
				rows := [][]string{}
				for _, it := range items {
					ok := "ok"
					if !it.OK {
						ok = "failed"
					}
					rows = append(rows, []string{it.Time.Local().Format("2006-01-02 15:04:05"), it.Profile, it.DB, ok, cell(db.Str(it.SQL))})
				}
				e.Print.Table([]string{"Time", "Profile", "DB", "Result", "SQL"}, rows)
			})
		})}
	historyCmd.Flags().IntVarP(&historyOpts.Limit, "limit", "n", 20, "Show the newest `N` entries (0 = all)")
	//#endregion

	//#region Row editing
	var rowOpts struct {
		Keys, Sets, Nulls []string
		DryRun            bool
	}
	rowCmd := group("row", "Insert, update or delete one row (identified by its primary or unique key)")
	for _, kind := range []db.ChangeKind{db.ChangeUpdate, db.ChangeInsert, db.ChangeDelete} {
		short := map[db.ChangeKind]string{
			db.ChangeUpdate: "Update one row: --key COL=VAL ... --set COL=VAL ...",
			db.ChangeInsert: "Insert one row: --set COL=VAL ...",
			db.ChangeDelete: "Delete one row: --key COL=VAL ...",
		}[kind]
		c := &cobra.Command{Use: string(kind) + " <DB> <TABLE>", Short: short, Args: Args(2, 2),
			RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
				ch := db.RowChange{Kind: kind, DB: args[0], Table: args[1]}
				var err error
				if ch.Key, err = parseAssignments(rowOpts.Keys, nil, "--key"); err != nil {
					return err
				}
				if ch.Values, err = parseAssignments(rowOpts.Sets, rowOpts.Nulls, "--set"); err != nil {
					return err
				}
				return e.runRowChange(cmd, a, profile, ch, rowOpts.DryRun)
			})}
		f := c.Flags()
		if kind != db.ChangeInsert {
			f.StringArrayVarP(&rowOpts.Keys, "key", "k", nil, "Key column `COL=VALUE` identifying the row (repeatable)")
		}
		if kind != db.ChangeDelete {
			f.StringArrayVarP(&rowOpts.Sets, "set", "s", nil, "Column `COL=VALUE` to write (repeatable)")
			f.StringArrayVar(&rowOpts.Nulls, "null", nil, "Set `COL` to NULL (repeatable)")
		}
		f.BoolVar(&rowOpts.DryRun, "dry-run", false, "Only print the SQL")
		rowCmd.AddCommand(c)
	}
	//#endregion

	//#region Admin
	var createOpts db.DatabaseOptions
	createCmd := &cobra.Command{Use: "create <DB>", Short: "Create a database", Args: Args(1, 1),
		RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
			if err := a.DB.CreateDatabase(cmd.Context(), profile, args[0], createOpts); err != nil {
				return err
			}
			return e.Print.Result(map[string]string{"created": args[0]}, func() { e.Print.Done("Created database %s.", args[0]) })
		})}
	createCmd.Flags().StringVar(&createOpts.Charset, "charset", "", "Character `SET` (default utf8mb4)")
	createCmd.Flags().StringVar(&createOpts.Collation, "collation", "", "`COLLATION` (default utf8mb4_unicode_ci)")

	dropCmd := &cobra.Command{Use: "drop <DB>", Short: "Drop a database (asks for the name)", Args: Args(1, 1),
		RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
			name := args[0]
			if !e.Flags.Yes {
				if !e.Interactive() {
					return apperr.BadArg("Confirmation needed: drop database %s and all its tables?", name).WithHint("Pass --yes to confirm without a prompt.")
				}
				e.Print.Step("This deletes database %s and every table in it.", name)
				typed, err := e.Prompt.Input("Type the database name to confirm", "", "--yes")
				if err != nil {
					return err
				}
				if typed != name {
					return apperr.Failed("The name didn't match, so nothing was dropped.")
				}
			}
			if err := a.DB.DropDatabase(cmd.Context(), profile, name); err != nil {
				return err
			}
			return e.Print.Result(map[string]string{"dropped": name}, func() { e.Print.Done("Dropped database %s.", name) })
		})}

	userCmd := e.newDBUserCmd(&profile, run)
	//#endregion

	//#region Dump + import
	var dump struct{ Output string }
	dumpCmd := &cobra.Command{Use: "dump <DB>", Short: "Write an SQL dump (stdout by default; .gz files are gzipped)", Args: Args(1, 1),
		RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
			return e.runDBDump(cmd, a, profile, args[0], dump.Output)
		})}
	dumpCmd.Flags().StringVarP(&dump.Output, "output", "o", "", "Write to `FILE`")

	importCmd := &cobra.Command{Use: "import <DB> <FILE>", Short: "Load an SQL file (\"-\" for stdin; .gz files are gunzipped)", Args: Args(2, 2),
		RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
			return e.runDBImport(cmd, a, profile, args[0], args[1])
		})}
	//#endregion

	cmd.AddCommand(
		profileCmd,
		listCmd,
		tablesCmd,
		describeCmd,
		rowsCmd,
		queryCmd,
		historyCmd,
		rowCmd,
		createCmd,
		dropCmd,
		userCmd,
		dumpCmd,
		importCmd,
	)
	return cmd
}

// newDBUserCmd is `webman db user ...`.
func (e *Env) newDBUserCmd(profile *string, run func(func(*cobra.Command, *app.App, []string) error) func(*cobra.Command, []string) error) *cobra.Command {
	var opts struct {
		Host       string
		Password   string
		Privileges []string
	}
	// user parses USER or USER@HOST (--host wins when given).
	user := func(cmd *cobra.Command, arg string) db.User {
		u := db.User{Name: arg, Host: opts.Host}
		if i := strings.LastIndex(arg, "@"); i > 0 && !cmd.Flags().Changed("host") {
			u = db.User{Name: arg[:i], Host: arg[i+1:]}
		}
		return u
	}
	newPassword := func(u db.User) (*db.NewPassword, error) {
		res := &db.NewPassword{User: u, Password: opts.Password}
		if res.Password == "" && e.Interactive() {
			pw, err := e.Prompt.Password("Password (empty = generate one)", "--password")
			if err != nil {
				return nil, err
			}
			res.Password = pw
		}
		if res.Password == "" {
			pw, err := db.GeneratePassword(0)
			if err != nil {
				return nil, err
			}
			res.Password, res.Generated = pw, true
		}
		return res, nil
	}
	printPassword := func(res *db.NewPassword, done string) error {
		return e.Print.Result(res, func() {
			e.Print.Done("%s %s.", done, userLabel(res.User))
			if res.Generated {
				e.Print.Line("Password: %s", res.Password)
				e.Print.Line("It is shown only once and is not stored by %s.", e.Name)
			}
		})
	}

	userCmd := group("user", "Manage database users and grants")
	for _, c := range []*cobra.Command{
		{Use: "list", Aliases: []string{"ls"}, Short: "List users", Args: Args(0, 0),
			RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
				list, err := a.DB.Users(cmd.Context(), *profile)
				if err != nil {
					return err
				}
				return e.Print.Result(list, func() {
					rows := [][]string{}
					for _, u := range list {
						rows = append(rows, []string{u.Name, u.Host})
					}
					e.Print.Table([]string{"User", "Host"}, rows)
				})
			})},
		{Use: "create <USER>", Short: "Create a user (password generated unless given)", Args: Args(1, 1),
			RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
				u := user(cmd, args[0])
				res, err := newPassword(u)
				if err != nil {
					return err
				}
				if err := a.DB.CreateUser(cmd.Context(), *profile, u, res.Password); err != nil {
					return err
				}
				return printPassword(res, "Created user")
			})},
		{Use: "drop <USER>", Short: "Drop a user", Args: Args(1, 1),
			RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
				u := user(cmd, args[0])
				if ok, err := e.Prompt.Confirm(fmt.Sprintf("Drop database user %s?", userLabel(u))); err != nil || !ok {
					return e.cancelled(err)
				}
				if err := a.DB.DropUser(cmd.Context(), *profile, u); err != nil {
					return err
				}
				return e.Print.Result(u, func() { e.Print.Done("Dropped user %s.", userLabel(u)) })
			})},
		{Use: "grants <USER>", Short: "Show a user's grants", Args: Args(1, 1),
			RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
				lines, err := a.DB.Grants(cmd.Context(), *profile, user(cmd, args[0]))
				if err != nil {
					return err
				}
				return e.Print.Result(lines, func() {
					for _, l := range lines {
						e.Print.Line("%s", l)
					}
				})
			})},
		{Use: "grant <USER> <DB>", Short: "Grant privileges on DB.* (\"*\" = all databases)", Args: Args(2, 2),
			RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
				g := db.GrantSpec{User: user(cmd, args[0]), Database: args[1], Privileges: opts.Privileges}
				if err := a.DB.Grant(cmd.Context(), *profile, g); err != nil {
					return err
				}
				return e.printGrants(cmd, a, *profile, g.User, fmt.Sprintf("Granted %s on %s.* to %s.", strings.Join(g.Privileges, ", "), g.Database, userLabel(g.User)))
			})},
		{Use: "revoke <USER> <DB>", Short: "Revoke privileges on DB.*", Args: Args(2, 2),
			RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
				g := db.GrantSpec{User: user(cmd, args[0]), Database: args[1], Privileges: opts.Privileges}
				if ok, err := e.Prompt.Confirm(fmt.Sprintf("Revoke %s on %s.* from %s?", strings.Join(g.Privileges, ", "), g.Database, userLabel(g.User))); err != nil || !ok {
					return e.cancelled(err)
				}
				if err := a.DB.Revoke(cmd.Context(), *profile, g); err != nil {
					return err
				}
				return e.printGrants(cmd, a, *profile, g.User, fmt.Sprintf("Revoked %s on %s.* from %s.", strings.Join(g.Privileges, ", "), g.Database, userLabel(g.User)))
			})},
		{Use: "passwd <USER>", Short: "Change a user's password (generated unless given)", Args: Args(1, 1),
			RunE: run(func(cmd *cobra.Command, a *app.App, args []string) error {
				u := user(cmd, args[0])
				res, err := newPassword(u)
				if err != nil {
					return err
				}
				if err := a.DB.SetPassword(cmd.Context(), *profile, u, res.Password); err != nil {
					return err
				}
				return printPassword(res, "Changed the password of")
			})},
	} {
		if c.Name() != "list" {
			c.Flags().StringVar(&opts.Host, "host", "localhost", "Account `HOST` (or pass USER@HOST)")
		}
		switch c.Name() {
		case "create", "passwd":
			c.Flags().StringVar(&opts.Password, "password", "", "`PASSWORD` (default: prompt in a terminal, else generate)")
		case "grant", "revoke":
			c.Flags().StringSliceVar(&opts.Privileges, "privileges", []string{"ALL"}, "`PRIVS` to grant or revoke")
		}
		userCmd.AddCommand(c)
	}
	return userCmd
}

//#region Command bodies

// runDBQuery runs `db query`: split, refuse several statements without --multi, confirm destructive ones, run.
func (e *Env) runDBQuery(cmd *cobra.Command, a *app.App, profile, database, sqlText string, multi bool, maxRows int) error {
	if sqlText == "-" {
		data, err := io.ReadAll(e.In)
		if err != nil {
			return apperr.Wrap(apperr.General, err, "Failed to read SQL from stdin.")
		}
		sqlText = string(data)
	}
	stmts, err := a.DB.Statements(profile, sqlText)
	if err != nil {
		return err
	}
	if len(stmts) == 0 {
		return apperr.BadArg("No SQL statement given.").WithUsage()
	}
	if len(stmts) > 1 && !multi {
		return apperr.BadArg("The SQL has %d statements, but only one is run at a time.", len(stmts)).
			WithHint("Pass --multi to run them one after another.")
	}
	reasons, err := a.DB.Destructive(profile, sqlText)
	if err != nil {
		return err
	}
	var flagged []string
	for i, r := range reasons {
		if r != "" {
			flagged = append(flagged, fmt.Sprintf("  %d. %s: %s", i+1, r, cell(db.Str(stmts[i]))))
		}
	}
	if len(flagged) > 0 {
		if !e.Flags.Yes {
			e.Print.Step("Destructive SQL:\n%s", strings.Join(flagged, "\n"))
		}
		if ok, err := e.Prompt.Confirm("Run it?"); err != nil || !ok {
			return e.cancelled(err)
		}
	}

	results := []*db.QueryResult{}
	for i, st := range stmts {
		res, err := a.DB.Query(cmd.Context(), profile, database, st, maxRows)
		if err != nil {
			if len(stmts) > 1 {
				ae := apperr.From(err)
				cp := *ae
				cp.Message = fmt.Sprintf("Statement %d of %d failed. %s", i+1, len(stmts), ae.Message)
				return &cp
			}
			return err
		}
		results = append(results, res)
		if !e.Print.JSON {
			if i > 0 {
				e.Print.Line("")
			}
			e.printQueryResult(res, maxRows)
		}
	}
	if !e.Print.JSON {
		return nil
	}
	if multi {
		return e.Print.JSONValue(results)
	}
	return e.Print.JSONValue(results[0])
}

// runRowChange plans a row change, shows the SQL, confirms and applies it.
func (e *Env) runRowChange(cmd *cobra.Command, a *app.App, profile string, ch db.RowChange, dryRun bool) error {
	st, err := a.DB.PlanChange(cmd.Context(), profile, ch)
	if err != nil {
		return err
	}
	if dryRun {
		return e.Print.Result(st, func() { e.Print.Line("%s;", st.Preview) })
	}
	e.Print.Step("SQL: %s;", st.Preview)
	if ok, err := e.Prompt.Confirm(fmt.Sprintf("Run this %s?", ch.Kind)); err != nil || !ok {
		return e.cancelled(err)
	}
	res, err := a.DB.ApplyChange(cmd.Context(), profile, st)
	if err != nil {
		return err
	}
	return e.Print.Result(res, func() {
		switch ch.Kind {
		case db.ChangeInsert:
			if res.LastInsertID > 0 {
				e.Print.Done("Inserted 1 row into %s (id %d).", ch.Table, res.LastInsertID)
				return
			}
			e.Print.Done("Inserted 1 row into %s.", ch.Table)
		case db.ChangeUpdate:
			e.Print.Done("Updated 1 row in %s.", ch.Table)
		default:
			e.Print.Done("Deleted 1 row from %s.", ch.Table)
		}
	})
}

// dbDumpResult is the --json result of `db dump -o FILE`.
type dbDumpResult struct {
	Database string `json:"database"`
	File     string `json:"file"`
	Bytes    int64  `json:"bytes"`
	Gzip     bool   `json:"gzip"`
}

// runDBDump writes a dump to stdout or a file. A file is written to a temp name and renamed when complete.
func (e *Env) runDBDump(cmd *cobra.Command, a *app.App, profile, database, output string) error {
	ctx := cmd.Context()
	if output == "" || output == "-" {
		if e.Print.JSON {
			return apperr.BadArg("--json needs --output, because the dump itself goes to stdout.").WithUsage()
		}
		return a.DB.Dump(ctx, profile, database, e.Out, e.Print.Sink())
	}
	if _, err := os.Stat(output); err == nil {
		if ok, err := e.Prompt.Confirm(fmt.Sprintf("Overwrite %s?", output)); err != nil || !ok {
			return e.cancelled(err)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(output), "."+filepath.Base(output)+".*.part") // mode 0600: dumps hold data
	if err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to create %s.", output)
	}
	defer os.Remove(tmp.Name())
	bw := bufio.NewWriterSize(tmp, 1<<20)
	var w io.Writer = bw
	gz := strings.HasSuffix(output, ".gz")
	var zw *gzip.Writer
	if gz {
		zw = gzip.NewWriter(bw)
		w = zw
	}
	dumpErr := a.DB.Dump(ctx, profile, database, w, e.Print.Sink())
	var closeErrs []error
	if zw != nil {
		closeErrs = append(closeErrs, zw.Close())
	}
	closeErrs = append(closeErrs, bw.Flush(), tmp.Close())
	if dumpErr != nil {
		return dumpErr
	}
	if err := errors.Join(closeErrs...); err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to write %s.", output)
	}
	if err := os.Rename(tmp.Name(), output); err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to move the dump to %s.", output)
	}
	fi, err := os.Stat(output)
	if err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to read %s.", output)
	}
	res := dbDumpResult{Database: database, File: output, Bytes: fi.Size(), Gzip: gz}
	return e.Print.Result(res, func() { e.Print.Done("Dumped %s to %s (%s).", database, output, dbSize(res.Bytes)) })
}

// runDBImport loads a file (or stdin) into a database after confirming.
func (e *Env) runDBImport(cmd *cobra.Command, a *app.App, profile, database, file string) error {
	var r io.Reader = e.In
	label := "stdin"
	if file != "-" {
		f, err := os.Open(file)
		if errors.Is(err, fs.ErrNotExist) {
			return apperr.BadArg("File %s does not exist.", file)
		}
		if err != nil {
			return apperr.Wrap(apperr.General, err, "Failed to open %s.", file)
		}
		defer f.Close()
		r, label = f, file
	}
	if strings.HasSuffix(file, ".gz") {
		zr, err := gzip.NewReader(bufio.NewReader(r))
		if err != nil {
			return apperr.Wrap(apperr.BadArgs, err, "%s is not a valid gzip file.", label)
		}
		defer zr.Close()
		r = zr
	}
	if ok, err := e.Prompt.Confirm(fmt.Sprintf("Import %s into database %s? Tables in the file replace existing tables with the same names.", label, database)); err != nil || !ok {
		return e.cancelled(err)
	}
	if err := a.DB.Import(cmd.Context(), profile, database, r, e.Print.Sink()); err != nil {
		return err
	}
	return e.Print.Result(map[string]string{"database": database, "file": label}, func() { e.Print.Done("Imported %s into %s.", label, database) })
}

// printGrants prints a success line and the user's grants after a grant change (--json: the grant lines).
func (e *Env) printGrants(cmd *cobra.Command, a *app.App, profile string, u db.User, done string) error {
	lines, err := a.DB.Grants(cmd.Context(), profile, u)
	if err != nil {
		return err
	}
	return e.Print.Result(lines, func() {
		e.Print.Done("%s", done)
		for _, l := range lines {
			e.Print.Line("  %s", l)
		}
	})
}

//#endregion

//#region Helpers

// cancelled returns err, or prints "Cancelled." for a declined confirmation.
func (e *Env) cancelled(err error) error {
	if err != nil {
		return err
	}
	e.Print.Line("Cancelled.")
	return nil
}

// readSecret reads a secret from stdin (fromStdin) or prompts for it without echo.
func (e *Env) readSecret(fromStdin bool, prompt, flagHint string) (string, error) {
	if !fromStdin {
		return e.Prompt.Password(prompt, flagHint)
	}
	data, err := io.ReadAll(e.In)
	if err != nil {
		return "", apperr.Wrap(apperr.General, err, "Failed to read the password from stdin.")
	}
	pw := strings.TrimRight(string(data), "\r\n")
	if pw == "" {
		return "", apperr.BadArg("No password on stdin.")
	}
	return pw, nil
}

// findProfile returns the listed profile with name (the zero value when missing).
func findProfile(list []db.ProfileInfo, name string) db.ProfileInfo {
	for _, p := range list {
		if p.Name == name {
			return p
		}
	}
	return db.ProfileInfo{}
}

// parseSort parses "col", "col:asc", "col:desc" or "-col".
func parseSort(s string) (db.Sort, error) {
	if col, ok := strings.CutPrefix(s, "-"); ok && col != "" {
		return db.Sort{Column: col, Desc: true}, nil
	}
	col, dir, _ := strings.Cut(s, ":")
	switch strings.ToLower(dir) {
	case "", "asc":
		return db.Sort{Column: col}, nil
	case "desc":
		return db.Sort{Column: col, Desc: true}, nil
	}
	return db.Sort{}, apperr.BadArg("Invalid sort %q. Use COLUMN, COLUMN:asc or COLUMN:desc.", s).WithUsage()
}

// parseAssignments parses COL=VALUE pairs (values may contain "=" and commas) plus columns set to NULL.
func parseAssignments(pairs, nulls []string, flag string) (map[string]db.Value, error) {
	if len(pairs) == 0 && len(nulls) == 0 {
		return nil, nil
	}
	out := map[string]db.Value{}
	for _, p := range pairs {
		col, val, ok := strings.Cut(p, "=")
		if !ok || col == "" {
			return nil, apperr.BadArg("Invalid %s %q. Use COLUMN=VALUE.", flag, p).WithUsage()
		}
		out[col] = db.Str(val)
	}
	for _, col := range nulls {
		out[col] = db.Null
	}
	return out, nil
}

// cell renders a value for human tables: NULL is shown as NULL and the text
// "NULL" quoted, line breaks are marked, and long values are cut.
func cell(v db.Value) string {
	if v.Null {
		return "NULL"
	}
	if v.Text == "NULL" {
		return "'NULL'"
	}
	s := strings.NewReplacer("\r\n", "↵", "\n", "↵", "\r", "↵", "\t", " ").Replace(v.Text)
	if utf8.RuneCountInString(s) > cellWidth {
		s = string([]rune(s)[:cellWidth-1]) + "…"
	}
	return s
}

// printValues prints a result grid as an aligned table.
func (e *Env) printValues(cols []string, values [][]db.Value) {
	rows := make([][]string, len(values))
	for i, r := range values {
		rows[i] = make([]string, len(r))
		for j, v := range r {
			rows[i][j] = cell(v)
		}
	}
	e.Print.Table(cols, rows)
}

// printQueryResult prints one result set or the affected-rows line.
func (e *Env) printQueryResult(res *db.QueryResult, maxRows int) {
	secs := res.Duration.Seconds()
	if len(res.Columns) == 0 {
		line := fmt.Sprintf("Query OK, %d %s affected (%.3f s)", res.RowsAffected, plural(res.RowsAffected, "row", "rows"), secs)
		if res.LastInsertID > 0 {
			line += fmt.Sprintf(", last insert id %d", res.LastInsertID)
		}
		e.Print.Line("%s", line)
		return
	}
	e.printValues(res.Columns, res.Rows)
	n := int64(len(res.Rows))
	e.Print.Step("%d %s in set (%.3f s)", n, plural(n, "row", "rows"), secs)
	if res.Truncated {
		e.Print.Warn("Only the first %d rows are shown. Raise --max-rows to see more.", maxRows)
	}
}

// printSchema prints columns, keys and indexes of a table.
func (e *Env) printSchema(s *db.TableSchema, withSQL bool) {
	rows := [][]string{}
	for _, c := range s.Columns {
		null := "no"
		if c.Nullable {
			null = "yes"
		}
		def := ""
		if c.Default != nil {
			def = cell(db.Str(*c.Default))
		}
		rows = append(rows, []string{c.Name, c.Type, null, def, c.Key, c.Extra})
	}
	e.Print.Table([]string{"Column", "Type", "Null", "Default", "Key", "Extra"}, rows)
	e.Print.Line("")
	if key := s.RowKey(); len(key) > 0 {
		e.Print.Line("Row key: %s", strings.Join(key, ", "))
	} else {
		e.Print.Line("Row key: none (rows are read-only)")
	}
	if len(s.Indexes) > 0 {
		e.Print.Line("")
		ix := [][]string{}
		for _, i := range s.Indexes {
			kind := "index"
			switch {
			case i.Primary:
				kind = "primary"
			case i.Unique:
				kind = "unique"
			}
			ix = append(ix, []string{i.Name, kind, strings.Join(i.Columns, ", ")})
		}
		e.Print.Table([]string{"Index", "Kind", "Columns"}, ix)
	}
	if withSQL && s.CreateSQL != "" {
		e.Print.Line("")
		e.Print.Line("%s;", s.CreateSQL)
	}
}

// printProfiles prints the profile table.
func (e *Env) printProfiles(list []db.ProfileInfo) {
	rows := [][]string{}
	for _, p := range list {
		target := p.Socket
		switch {
		case target != "":
		case p.Host != "":
			target = p.Host
			if p.Port != 0 {
				target += ":" + strconv.Itoa(p.Port)
			}
		case p.Auth == config.DBAuthMyCnf:
			target = "(from ~/.my.cnf)"
		default:
			target = "(local socket)"
		}
		user := p.User
		if user == "" {
			user = "(OS user)"
		}
		engine := p.Engine
		if engine == "" {
			engine = db.DefaultEngine
		}
		mark := ""
		if p.Default {
			mark = "*"
		}
		name := p.Name
		if p.Implicit {
			name += " (built-in)"
		}
		rows = append(rows, []string{mark, name, engine, p.Auth, user, target, p.Database})
	}
	e.Print.Table([]string{"", "Profile", "Engine", "Auth", "User", "Server", "Database"}, rows)
	if len(list) == 1 && list[0].Implicit {
		e.Print.Step("No profiles saved; using the local socket as the current OS user. Add one with `%s db profile add NAME`.", e.Name)
	}
}

// userLabel renders 'name'@'host'.
func userLabel(u db.User) string {
	if u.Host == "" {
		return "'" + u.Name + "'"
	}
	return "'" + u.Name + "'@'" + u.Host + "'"
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// dbSize formats a byte count, e.g. "1.5 MB".
func dbSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

//#endregion
