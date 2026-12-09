package cli

import (
	"github.com/spf13/cobra"
)

// newDBCmd is `webman db ...`. Every subcommand takes -P/--profile. Commands
// the profile's engine can't do (db.Capabilities) fail with BadArgs.
func newDBCmd(e *Env) *cobra.Command {
	var profile string
	cmd := group("db", "Browse and administer databases")
	cmd.PersistentFlags().StringVarP(&profile, "profile", "P", "", "Connection `PROFILE` (default from config)")

	// Profiles
	var add struct {
		Engine, Auth, Host, Socket, User, PasswordCmd string
		Port                                          int
		NoTest                                        bool
	}
	addCmd := &cobra.Command{Use: "add <NAME>", Short: "Add or replace a connection profile", Args: Args(1, 1), RunE: todo}
	af := addCmd.Flags()
	af.StringVar(&add.Engine, "engine", "mariadb", "Database `ENGINE`")
	af.StringVar(&add.Auth, "auth", "socket", "Auth `MODE`: socket, password or mycnf")
	af.StringVar(&add.Host, "host", "", "`HOST`")
	af.IntVar(&add.Port, "port", 0, "`PORT`")
	af.StringVar(&add.Socket, "socket", "", "Unix socket `PATH`")
	af.StringVarP(&add.User, "user", "u", "", "`USER`")
	af.StringVar(&add.PasswordCmd, "password-cmd", "", "Shell `COMMAND` that prints the password")
	af.BoolVar(&add.NoTest, "no-test", false, "Save without testing the connection")
	profileCmd := group("profile", "Manage connection profiles")
	profileCmd.AddCommand(
		addCmd,
		&cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List profiles", Args: Args(0, 0), RunE: todo},
		&cobra.Command{Use: "remove <NAME>", Aliases: []string{"rm"}, Short: "Remove a profile", Args: Args(1, 1), RunE: todo},
		&cobra.Command{Use: "test [NAME]", Short: "Test a profile's connection", Args: Args(0, 1), RunE: todo},
	)

	// Browse
	var rows struct {
		Where  string
		Search string
		Sort   []string // "col" or "-col"
		Limit  int
		Offset int
	}
	rowsCmd := &cobra.Command{Use: "rows <DB> <TABLE>", Short: "Show rows of a table", Args: Args(2, 2), RunE: todo}
	rf := rowsCmd.Flags()
	rf.StringVarP(&rows.Where, "where", "w", "", "SQL `CONDITION`")
	rf.StringVarP(&rows.Search, "search", "s", "", "Substring `TEXT` in any text column")
	rf.StringSliceVar(&rows.Sort, "sort", nil, "Sort `COLUMN` (prefix - for descending)")
	rf.IntVarP(&rows.Limit, "limit", "n", 0, "Rows per page `N`")
	rf.IntVar(&rows.Offset, "offset", 0, "Skip `N` rows")

	var dump struct{ Output string }
	dumpCmd := &cobra.Command{Use: "dump <DB>", Short: "Write an SQL dump (stdout by default)", Args: Args(1, 1), RunE: todo}
	dumpCmd.Flags().StringVarP(&dump.Output, "output", "o", "", "Write to `FILE`")

	// Users
	var userOpts struct {
		Host       string
		Password   string // only for scripts; prompts when empty and interactive
		Privileges []string
	}
	userCmd := group("user", "Manage database users and grants")
	for _, c := range []*cobra.Command{
		{Use: "list", Aliases: []string{"ls"}, Short: "List users", Args: Args(0, 0), RunE: todo},
		{Use: "create <USER>", Short: "Create a user", Args: Args(1, 1), RunE: todo},
		{Use: "drop <USER>", Short: "Drop a user", Args: Args(1, 1), RunE: todo},
		{Use: "grant <USER> <DB>", Short: "Grant privileges on a database", Args: Args(2, 2), RunE: todo},
		{Use: "revoke <USER> <DB>", Short: "Revoke privileges on a database", Args: Args(2, 2), RunE: todo},
		{Use: "passwd <USER>", Short: "Change a user's password", Args: Args(1, 1), RunE: todo},
	} {
		c.Flags().StringVar(&userOpts.Host, "host", "localhost", "Account `HOST` (engines with user@host accounts)")
		switch c.Name() {
		case "create", "passwd":
			c.Flags().StringVar(&userOpts.Password, "password", "", "`PASSWORD` (prompted when omitted in a terminal)")
		case "grant", "revoke":
			c.Flags().StringSliceVar(&userOpts.Privileges, "privileges", []string{"ALL"}, "`PRIVS` to grant or revoke")
		}
		userCmd.AddCommand(c)
	}

	cmd.AddCommand(
		profileCmd,
		&cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List databases", Args: Args(0, 0), RunE: todo},
		&cobra.Command{Use: "tables <DB>", Short: "List tables", Args: Args(1, 1), RunE: todo},
		&cobra.Command{Use: "describe <DB> <TABLE>", Short: "Show columns and keys", Args: Args(2, 2), RunE: todo},
		&cobra.Command{Use: "query <DB> <SQL>", Short: "Run SQL (\"-\" reads it from stdin)", Args: Args(2, 2), RunE: todo},
		rowsCmd,
		&cobra.Command{Use: "create <DB>", Short: "Create a database", Args: Args(1, 1), RunE: todo},
		&cobra.Command{Use: "drop <DB>", Short: "Drop a database", Args: Args(1, 1), RunE: todo},
		userCmd,
		dumpCmd,
		&cobra.Command{Use: "import <DB> <FILE>", Short: "Load an SQL file (\"-\" for stdin)", Args: Args(2, 2), RunE: todo},
	)
	return cmd
}
