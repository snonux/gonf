package selinux

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func observe(t *testing.T) *[]string {
	t.Helper()
	var paths []string
	t.Cleanup(Observe(func(path string) { paths = append(paths, path) }))
	return &paths
}

func TestMkdirAllReportsWhatItCreated(t *testing.T) {
	seen := observe(t)
	tmp := t.TempDir()
	path := filepath.Join(tmp, "a", "b", "c")
	if err := MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(tmp, "a"), filepath.Join(tmp, "a", "b"), path}
	if !slices.Equal(*seen, want) {
		t.Errorf("reported %v, want %v", *seen, want)
	}
	*seen = nil
	if err := MkdirAll(path, 0o755); err != nil || len(*seen) != 0 {
		t.Errorf("an existing directory was reported: %v, %v", *seen, err)
	}
	file := filepath.Join(tmp, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(filepath.Join(file, "x"), 0o755); err == nil || len(*seen) != 0 {
		t.Errorf("a failed MkdirAll reported %v, %v", *seen, err)
	}
}

func TestCreatedWithoutObserver(t *testing.T) {
	stop := Observe(func(string) { t.Error("called after stop") })
	stop()
	Created("/x")
}

// script writes an executable that stands in for restorecon.
func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "restorecon")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRestore(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	tool := script(t, `echo "$@"; cat > "`+out+`"`)
	report, err := restoreWith(tool, []string{"/etc/hosts", "/srv/a b\nc"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(report) != "-v -i -0 -f -" {
		t.Errorf("arguments: %q", report)
	}
	stdin, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(stdin) != "/etc/hosts\x00/srv/a b\nc" {
		t.Errorf("stdin: %q", stdin)
	}
}

func TestRestoreFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		body        string
		unsupported bool
		want        string
	}{
		"silent":      {"exit 3", false, "exit status 3"},
		"explained":   {"echo 'Could not set context for /x:  Permission denied' >&2; exit 255", false, "Permission denied"},
		"no labels":   {"echo 'Could not set context for /x:  Operation not supported' >&2; exit 255", true, "not supported"},
		"mixed cause": {"printf '/x:  Operation not supported\\n/y:  Permission denied\\n' >&2; exit 255", false, "Permission denied"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := restoreWith(script(t, tc.body), []string{"/x"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if errors.Is(err, ErrUnsupported) != tc.unsupported {
				t.Errorf("ErrUnsupported = %v, want %v: %v", !tc.unsupported, tc.unsupported, err)
			}
		})
	}
	if _, err := restoreWith(filepath.Join(t.TempDir(), "missing"), nil); err == nil {
		t.Error("a missing tool is an error")
	}
}
