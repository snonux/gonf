package api

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"git.buetow.org/gonf/plan"
)

// TestLargeFileWithUnusualNameTravelsAsBlob records and applies files over
// the inline limit whose names used to break their blob: ".." inside the name
// was refused as an invalid blob id, and a name near the 255-byte limit left
// no room for the blob's hash.
func TestLargeFileWithUnusualNameTravelsAsBlob(t *testing.T) {
	content := strings.Repeat("0123456789abcdef", 64<<10)
	for name, base := range map[string]string{
		"dots":     "a..b",
		"ellipsis": "foo...conf",
		"long":     strings.Repeat("x", 250),
		"runes":    strings.Repeat("ä", 125),
	} {
		t.Run(name, func(t *testing.T) {
			ResetForTest()
			t.Cleanup(ResetForTest)
			target, source := filepath.Join(t.TempDir(), base), filepath.Join(t.TempDir(), "source")
			if err := os.WriteFile(source, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			Task("big", "big", func() { File(target, WithSource(source)) })
			planDir := t.TempDir()
			ops, err := RecordPlan("big", planDir, "big")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(ops, func(op plan.Op) bool { return op.Blob != "" }) {
				t.Fatal("no op carries a blob")
			}
			if err := ApplyPlan(ops, planDir); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != content {
				t.Error("the applied content differs")
			}
		})
	}
}

func TestTruncateName(t *testing.T) {
	for _, tc := range []struct {
		in    string
		limit int
		want  string
	}{{"abc", 3, "abc"}, {"abcd", 3, "abc"}, {"aää", 4, "aä"}, {"ä", 1, ""}} {
		got := truncateName(tc.in, tc.limit)
		if got != tc.want || !utf8.ValidString(got) {
			t.Errorf("truncateName(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
		}
	}
}

// TestElevatedChunkFileIsRemoved: the chunk file can hold secret content. It
// used to stay in the plan directory, and without a plan directory it was
// written to the filesystem root.
func TestElevatedChunkFileIsRemoved(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	for name, planDir := range map[string]string{"plan dir": t.TempDir(), "no plan dir": ""} {
		t.Run(name, func(t *testing.T) {
			path, remove, err := writeElevatedChunk(planDir, []byte("x"))
			if err != nil {
				t.Fatal(err)
			}
			if planDir != "" && filepath.Dir(path) != planDir {
				t.Errorf("chunk file %s is not beside the blobs in %s", path, planDir)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Errorf("mode = %v, want 0600", info.Mode().Perm())
			}
			remove()
			parent := planDir
			if parent == "" {
				parent = os.TempDir()
			}
			if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
				t.Errorf("left behind: %v, %v", entries, err)
			}
		})
	}
}

func TestBlobRefStillRefusesTraversal(t *testing.T) {
	for _, ref := range []string{"blobs/../x", "../blobs/x", "blobs/..", "/blobs/x"} {
		if _, err := plan.Resolve(t.TempDir(), ref); err == nil || !strings.Contains(err.Error(), "invalid blob id") {
			t.Errorf("Resolve(%q) = %v, want it refused", ref, err)
		}
	}
}
