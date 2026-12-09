package db

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
)

// secretLiteral matches the password literal of account statements:
//
//	IDENTIFIED BY [PASSWORD] '...'                    (MySQL, MariaDB)
//	IDENTIFIED WITH|VIA plugin BY|AS|USING '...'      (MySQL 8 WITH, MariaDB VIA)
//	... OR plugin USING '...'                         (MariaDB auth chains)
//	PASSWORD('...')                                   (old MySQL, MariaDB)
//	SET PASSWORD [FOR account] = '...'
//	ALTER USER ... IDENTIFIED BY '...' REPLACE '...'  (MySQL 8 current password)
var secretLiteral = regexp.MustCompile(`(?i)(IDENTIFIED\s+BY\s+(?:PASSWORD\s+)?|IDENTIFIED\s+(?:VIA|WITH)\s+\S+\s+(?:BY|AS|USING)\s+|\bOR\s+\S+\s+USING\s+|PASSWORD\s*\(\s*|\bSET\s+PASSWORD\b[^=;]*=\s*|\bREPLACE\s+)('(?:[^'\\]|\\.|'')*'|"(?:[^"\\]|\\.|"")*")`)

// redactSQL hides password literals before a statement is written to the history file.
func redactSQL(sql string) string {
	return secretLiteral.ReplaceAllString(sql, "${1}'***'")
}

// appendHistory adds one item to the SQL history file (0600, JSON lines) and
// trims it to the newest limit entries. limit <= 0 disables the history.
func (s *Service) appendHistory(item HistoryItem) error {
	limit := s.cfg.DB.HistoryLimit
	path := s.paths.SQLHistoryFile
	if limit <= 0 || path == "" {
		return nil
	}
	item.SQL = redactSQL(item.SQL)
	line, err := json.Marshal(item)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to create %s.", filepath.Dir(path))
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to open the SQL history file %s.", path)
	}
	_, werr := f.Write(append(line, '\n'))
	cerr := f.Close()
	if werr != nil || cerr != nil {
		return apperr.Wrap(apperr.General, errors.Join(werr, cerr), "Failed to write the SQL history file %s.", path)
	}
	return trimHistory(path, limit)
}

// trimHistory keeps the newest limit lines of the history file, rewriting it atomically when it is longer.
func trimHistory(path string, limit int) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to read the SQL history file %s.", path)
	}
	lines := bytes.SplitAfter(bytes.TrimRight(data, "\n"), []byte("\n"))
	if len(lines) <= limit {
		return nil
	}
	kept := bytes.Join(lines[len(lines)-limit:], nil)
	if !bytes.HasSuffix(kept, []byte("\n")) {
		kept = append(kept, '\n')
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, kept, 0o600); err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to write the SQL history file %s.", tmp)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return apperr.Wrap(apperr.General, err, "Failed to replace the SQL history file %s.", path)
	}
	return nil
}

// readHistory returns every parseable history item, oldest first. A missing file is empty.
func readHistory(path string) ([]HistoryItem, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to read the SQL history file %s.", path)
	}
	defer f.Close()
	var items []HistoryItem
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		var it HistoryItem
		if json.Unmarshal(sc.Bytes(), &it) == nil && !it.Time.Equal(time.Time{}) {
			items = append(items, it)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to read the SQL history file %s.", path)
	}
	return items, nil
}
