package history

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnifiedDiffMatchesGNU(t *testing.T) {
	gnu, err := exec.LookPath("diff")
	if err != nil {
		t.Skip("GNU diff not installed")
	}
	cases := [][2]string{
		{"a\nb\nc\n", "a\nB\nc\n"},
		{"", "new\nfile\n"},
		{"gone\n", ""},
		{"x\ny", "x\ny\n"},
		{strings.Repeat("same\n", 20) + "old\n" + strings.Repeat("same\n", 20) + "tail\n",
			strings.Repeat("same\n", 20) + "new\n" + strings.Repeat("same\n", 20) + "tail2\n"},
		{"1\n2\n3\n4\n5\n6\n7\n8\n9\n", "0\n1\n2\n4\n5\n6\n7\n9\n10\n"},
	}
	dir := t.TempDir()
	for i, c := range cases {
		a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
		_ = os.WriteFile(a, []byte(c[0]), 0o644)
		_ = os.WriteFile(b, []byte(c[1]), 0o644)
		out, _ := exec.Command(gnu, "-u", "--label", "A", "--label", "B", a, b).Output()
		got := UnifiedDiff(c[0], c[1], "A", "B")
		if got != string(out) {
			t.Errorf("case %d:\n--- got ---\n%s--- want ---\n%s", i, got, out)
		}
	}
	if UnifiedDiff("same\n", "same\n", "A", "B") != "" {
		t.Error("equal input must give an empty diff")
	}
}

func TestRecorderRestore(t *testing.T) {
	base := t.TempDir()
	store := NewStore(filepath.Join(base, "history"), 2)
	work := filepath.Join(base, "work")
	_ = os.MkdirAll(work, 0o755)

	file := filepath.Join(work, "site.conf")
	link := filepath.Join(work, "enabled")
	newDir := filepath.Join(work, "newdir")
	newFile := filepath.Join(newDir, "index.html")
	oldLink := filepath.Join(work, "old-link")
	_ = os.WriteFile(file, []byte("original\n"), 0o640)
	_ = os.Symlink("/somewhere", oldLink)

	rec, err := store.Begin("site.test", "Test", "tester", [][]string{{"nginx", "-t"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, link, newDir, newFile, oldLink} {
		if err := rec.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	// Mutate everything.
	_ = os.WriteFile(file, []byte("broken\n"), 0o600)
	_ = os.Symlink(file, link)
	_ = os.MkdirAll(newDir, 0o755)
	_ = os.WriteFile(newFile, []byte("hi"), 0o644)
	_ = os.Remove(oldLink)
	_ = os.Symlink("/elsewhere", oldLink)

	if err := rec.Restore(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); !bytes.Equal(data, []byte("original\n")) {
		t.Errorf("content not restored: %q", data)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode not restored: %v", fi.Mode())
	}
	for _, p := range []string{link, newFile, newDir} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s should be removed", p)
		}
	}
	if target, _ := os.Readlink(oldLink); target != "/somewhere" {
		t.Errorf("symlink not restored: %q", target)
	}
	if err := rec.Finish(StatusRestored); err != nil {
		t.Fatal(err)
	}

	d, err := store.Get(rec.Entry().ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Diffs) != 5 || d.Diffs[0].Unified != "" {
		t.Errorf("unexpected diffs after restore: %+v", d.Diffs)
	}

	// Prune keeps 2.
	for range 3 {
		r, err := store.Begin("x", "x", "t", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Finish(StatusApplied)
	}
	if list, _ := store.List(); len(list) != 2 {
		t.Errorf("prune kept %d entries, want 2", len(list))
	}
	if _, _, err := store.Load("../../etc"); err == nil {
		t.Error("Load must reject path-like IDs")
	}
}
