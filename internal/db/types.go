package db

import (
	"encoding/json"
	"time"
)

// Value is one cell. It marshals to JSON null or a string; binary data is
// shown as text when valid UTF-8, else as a "0x..." hex literal with Binary set.
type Value struct {
	Null   bool
	Text   string
	Binary bool // Text is a hex representation of non-UTF-8 bytes
}

// Str returns a non-null Value.
func Str(s string) Value { return Value{Text: s} }

// Null is the SQL NULL value.
var Null = Value{Null: true}

// MarshalJSON implements json.Marshaler.
func (v Value) MarshalJSON() ([]byte, error) {
	if v.Null {
		return []byte("null"), nil
	}
	return json.Marshal(v.Text)
}

// UnmarshalJSON implements json.Unmarshaler (null or string; numbers and bools are stringified).
func (v *Value) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*v = Null
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*v = Str(s)
		return nil
	}
	*v = Str(string(b))
	return nil
}

// ServerInfo describes the connected server.
type ServerInfo struct {
	Engine  string `json:"engine"`  // registry name
	Product string `json:"product"` // e.g. "MariaDB"
	Version string `json:"version"`
	User    string `json:"user"` // effective user, e.g. "root@localhost"
}

// Database is one database/schema.
type Database struct {
	Name      string `json:"name"`
	Tables    int    `json:"tables"`
	SizeBytes int64  `json:"size_bytes"` // 0 when !Capabilities.Sizes
	System    bool   `json:"system"`     // information_schema, mysql, performance_schema, sys
}

// Table is one table or view.
type Table struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`   // "table" | "view"
	Engine    string `json:"engine"` // storage engine, e.g. "InnoDB"
	Rows      int64  `json:"rows"`   // estimate
	SizeBytes int64  `json:"size_bytes"`
	Collation string `json:"collation,omitempty"` // default collation, e.g. "utf8mb4_unicode_ci"; "" for views
	HasKey    bool   `json:"has_key"`             // has a primary or NOT NULL unique key (row editing allowed)
}

// Column is one table column.
type Column struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"` // full type, e.g. "varchar(255)"
	Nullable bool    `json:"nullable"`
	Default  *string `json:"default"` // nil = no default
	Key      string  `json:"key"`     // "PRI" | "UNI" | "MUL" | ""
	Extra    string  `json:"extra"`   // e.g. "auto_increment"
	Comment  string  `json:"comment,omitempty"`
}

// TableSchema is a table's columns and keys.
type TableSchema struct {
	DB         string     `json:"db"`
	Table      string     `json:"table"`
	Columns    []Column   `json:"columns"`
	PrimaryKey []string   `json:"primary_key"` // empty when none
	UniqueKeys [][]string `json:"unique_keys"` // NOT NULL unique keys only (usable as row keys)
	Indexes    []Index    `json:"indexes"`     // every index, including the primary key
	CreateSQL  string     `json:"create_sql,omitempty"`
}

// Index is one table index.
type Index struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"` // in index order
	Unique  bool     `json:"unique"`
	Primary bool     `json:"primary"`
}

// RowKey returns the column set used to identify rows: the primary key, else the first usable unique key, else nil.
func (s *TableSchema) RowKey() []string {
	if len(s.PrimaryKey) > 0 {
		return s.PrimaryKey
	}
	if len(s.UniqueKeys) > 0 {
		return s.UniqueKeys[0]
	}
	return nil
}

// Sort is one ORDER BY column.
type Sort struct {
	Column string `json:"column"`
	Desc   bool   `json:"desc"`
}

// RowsQuery browses a table.
type RowsQuery struct {
	DB     string `json:"db"`
	Table  string `json:"table"`
	Where  string `json:"where,omitempty"`  // raw SQL condition (the user's own database); "" = none
	Search string `json:"search,omitempty"` // substring match across text columns; "" = none
	Sort   []Sort `json:"sort,omitempty"`   // "" = key order
	Limit  int    `json:"limit"`            // 0 = config.DB.PageSize
	Offset int    `json:"offset"`
}

// RowPage is one page of rows.
type RowPage struct {
	Columns []string  `json:"columns"`
	Rows    [][]Value `json:"rows"`
	Key     []string  `json:"key"`   // row key columns (TableSchema.RowKey); empty = read-only
	Total   int64     `json:"total"` // exact count, or -1 when too expensive
	Offset  int       `json:"offset"`
	Limit   int       `json:"limit"`
}

// QueryResult is the result of Query.
type QueryResult struct {
	Columns      []string      `json:"columns"` // empty for statements without a result set
	Rows         [][]Value     `json:"rows"`
	RowsAffected int64         `json:"rows_affected"`
	LastInsertID int64         `json:"last_insert_id"`
	Truncated    bool          `json:"truncated"` // more rows than maxRows
	Duration     time.Duration `json:"duration_ns"`
}

// ChangeKind is the kind of row change.
type ChangeKind string

const (
	ChangeUpdate ChangeKind = "update"
	ChangeInsert ChangeKind = "insert"
	ChangeDelete ChangeKind = "delete"
)

// RowChange is an edit to one row.
type RowChange struct {
	Kind  ChangeKind `json:"kind"`
	DB    string     `json:"db"`
	Table string     `json:"table"`
	// Key identifies the row (update/delete): exactly the columns of TableSchema.RowKey with their current values.
	Key map[string]Value `json:"key,omitempty"`
	// Values are SET columns (update) or inserted columns (insert).
	Values map[string]Value `json:"values,omitempty"`
}

// Statement is engine SQL planned from a RowChange, shown to the user before Exec.
type Statement struct {
	Change  RowChange `json:"change"`
	SQL     string    `json:"sql"`     // parameterised, engine dialect
	Args    []any     `json:"args"`    // parameters for SQL
	Preview string    `json:"preview"` // SQL with literals inlined, for display only
}

// ExecResult is the outcome of Exec.
type ExecResult struct {
	RowsAffected int64  `json:"rows_affected"`
	LastInsertID int64  `json:"last_insert_id"`
	SQL          string `json:"sql,omitempty"`     // the statement that ran (filled by Service.ApplyChange)
	Preview      string `json:"preview,omitempty"` // SQL with literals inlined, for display only
}

// DatabaseOptions tune CreateDatabase. "" = engine default (utf8mb4 / utf8mb4_unicode_ci for MariaDB).
type DatabaseOptions struct {
	Charset   string `json:"charset,omitempty"`
	Collation string `json:"collation,omitempty"`
}

// User is a database account. Host is "" for engines without UserHosts.
type User struct {
	Name string `json:"name"`
	Host string `json:"host,omitempty"` // e.g. "localhost", "%"
}

// ImportOptions tune Import.
type ImportOptions struct {
	// AllowClientCommands imports with a client that can't disable its client
	// commands (`\! shell`, `\. file`), so such lines in the file would run.
	// Without it, such a client is refused.
	AllowClientCommands bool `json:"allow_client_commands,omitempty"`
}

// DumpFile is the result of Service.DumpToFile.
type DumpFile struct {
	Database string `json:"database"`
	File     string `json:"file"`
	Bytes    int64  `json:"bytes"`
	Gzip     bool   `json:"gzip"`
}

// NewPassword is the result of creating a user or changing a password. The
// password is shown once and never stored by webman.
type NewPassword struct {
	User      User   `json:"user"`
	Password  string `json:"password"`
	Generated bool   `json:"generated"` // the password was generated, not given
}

// GrantSpec grants or revokes privileges on a database.
type GrantSpec struct {
	User       User     `json:"user"`
	Database   string   `json:"database"`   // "*" = all databases
	Privileges []string `json:"privileges"` // e.g. ["ALL"]; must be in Capabilities.Privileges
}

// HistoryItem is one entry of the SQL history (Paths.SQLHistoryFile, JSON lines).
type HistoryItem struct {
	Time    time.Time `json:"time"`
	Profile string    `json:"profile"`
	DB      string    `json:"db"`
	SQL     string    `json:"sql"`
	OK      bool      `json:"ok"`
}
