package selinux

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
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
	// One that fails halfway leaves directories behind.
	half := filepath.Join(tmp, "half")
	if err := MkdirAll(filepath.Join(half, strings.Repeat("x", 300), "y"), 0o755); err == nil {
		t.Fatal("a name of 300 bytes should not be possible")
	}
	if !slices.Equal(*seen, []string{half}) {
		t.Errorf("reported %v, want %s", *seen, half)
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
	report, err := restoreWith(tool, []string{"/etc/hosts", "/srv/a b\nc", `/x/a\b[1]{2}~*?`})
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
	if want := "/etc/hosts\x00/srv/a b\nc\x00" + `/x/a\\b\[1\]\{2\}\~\*\?` + "\x00"; string(stdin) != want {
		t.Errorf("stdin: %q, want %q", stdin, want)
	}
}

// The real tool has to understand the input. setfiles is the same program as
// restorecon, but takes the policy from a file and needs no SELinux for it.
func TestRestoreInputIsUnderstood(t *testing.T) {
	setfiles, err := exec.LookPath("setfiles")
	if err != nil {
		t.Skip("setfiles is not installed")
	}
	dir := t.TempDir()
	policy := filepath.Join(t.TempDir(), "file_contexts")
	if err := os.WriteFile(policy, []byte(regexp.QuoteMeta(dir)+"(/.*)?  system_u:object_r:etc_t:s0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var paths []string
	// The plain names next to the special ones are what a pattern would hit.
	for _, name := range []string{"a[1].conf", "a1.conf", "x*", "xs", "q?", "qs", "b{c,d}", "bc", `back\slash`, "~t", "new\nline", "last"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains([]string{"a1.conf", "xs", "qs", "bc"}, name) {
			paths = append(paths, path)
		}
	}
	// -n only reports what it would do.
	report, err := restoreWith(script(t, `exec "`+setfiles+`" -n "$@" "`+policy+`"`), paths)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if !strings.Contains(report, "Would relabel "+path+" ") {
			t.Errorf("%q is not labelled", path)
		}
	}
	if n := strings.Count(report, "Would relabel "); n != len(paths) {
		t.Errorf("%d paths are labelled, want %d:\n%s", n, len(paths), report)
	}
}

// Ctrl-C in a terminal signals its whole foreground process group.
func TestRestoreHasItsOwnProcessGroup(t *testing.T) {
	// A minimal Linux has no ps, and other systems have no /proc.
	report, err := restoreWith(script(t, `if [ -r /proc/$$/stat ]; then
	cut -d ' ' -f 5 "/proc/$$/stat"
else
	ps -o pgid= -p $$ | tr -d ' '
fi`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(report); got == "" || got == strconv.Itoa(syscall.Getpgrp()) {
		t.Errorf("restorecon runs in process group %q, gonf's own", got)
	}
}

func TestRestoreTimesOut(t *testing.T) {
	defer func(old time.Duration) { timeout = old }(timeout)
	timeout = 50 * time.Millisecond
	if _, err := restoreWith(script(t, "exec sleep 60"), nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want a deadline error", err)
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
