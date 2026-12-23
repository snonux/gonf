package file

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	. "git.buetow.org/gonf/api/options"
	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
)

func readBack(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestBatchAppliesLikeEnsure pins that a Batch writes files exactly as Ensure
// does (content, mode, template facts, report notes, idempotence, dry run).
func TestBatchAppliesLikeEnsure(t *testing.T) {
	resource.ResetRepository()
	dir := t.TempDir()
	b := NewBatch(&plan.Facts{Profile: "rocky"})
	defer b.Close()
	plain, rendered := filepath.Join(dir, "plain"), filepath.Join(dir, "rendered")
	apply := func() {
		t.Helper()
		if err := b.Ensure(plain, WithContent("x\n"), WithMode(0o600), WithGroup(fmt.Sprint(os.Getgid()))); err != nil {
			t.Fatal(err)
		}
		if err := b.Ensure(rendered, WithContent("{{.Gonf.Profile}}"), WithTemplate); err != nil {
			t.Fatal(err)
		}
	}
	resource.SetDryRun(true)
	apply()
	resource.SetDryRun(false)
	if _, err := os.Lstat(plain); !os.IsNotExist(err) {
		t.Fatalf("the dry run wrote %s: %v", plain, err)
	}
	apply()
	if got := readBack(t, rendered); got != "rocky" {
		t.Errorf("rendered = %q, want the batch's facts", got)
	}
	info, err := os.Stat(plain)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	resource.ResetReport()
	apply()
	if resource.AnyChanged("File["+plain+"]", "File["+rendered+"]") {
		t.Error("the second apply changed a file")
	}
	if err := b.Ensure(plain, WithContent("x"), WithGroup("no-such-group-gonf")); err == nil {
		t.Error("an unknown group was accepted")
	}
}

// TestLineEditsRefuseLineBreaks: a "line" with a line break is never found in
// the file again, so WithLine used to append it anew on every apply.
func TestLineEditsRefuseLineBreaks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	for name, opt := range map[string]FileOption{
		"WithLine two lines":   WithLine("a\nb"),
		"WithLine trailing LF": WithLine("a\n"),
		"WithLine trailing CR": WithLine("a\r"),
		"WithLines":            WithLines("ok", "a\nb"),
		"WithoutLine":          WithoutLine("a\n"),
	} {
		if err := Ensure(path, opt); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("%s: the refused edit wrote the file", name)
		}
	}
}

// TestManyKeyedLinesShareOnePass pins that the edits, applied in one pass,
// each keep their own line: neighbouring keys in sort order, a key equal to a
// whole line, dropped duplicates, and missing ones appended in declaration
// order.
func TestManyKeyedLinesShareOnePass(t *testing.T) {
	resource.ResetRepository()
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("ab=1\n# c\n  aa=1\naa\nzz=1\nab=2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Ensure(path,
		WithKeyedLine("zy=", "zy=9"),
		WithKeyedLine("ab=", "ab=9"),
		WithKeyedLine("aa=", "aa=9"),
		WithKeyedLine("a0=", "a0=9"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := readBack(t, path), "ab=9\n# c\naa=9\naa\nzz=1\nzy=9\na0=9\n"; got != want {
		t.Errorf("content = %q, want %q", got, want)
	}
}

// BenchmarkLineEdits measures a file built from many single-line edits.
func BenchmarkLineEdits(b *testing.B) {
	path := filepath.Join(b.TempDir(), "f")
	var opts []FileOption
	for i := range 1000 {
		opts = append(opts, WithLine(fmt.Sprintf("line %d", i)), WithKeyedLine(fmt.Sprintf("k%d=", i), fmt.Sprintf("k%d=v", i)))
	}
	if err := Ensure(path, opts...); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if err := Ensure(path, opts...); err != nil {
			b.Fatal(err)
		}
	}
}
