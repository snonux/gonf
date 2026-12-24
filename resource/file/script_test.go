package file

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/internal/selinux"
	"git.buetow.org/gonf/internal/testutil"
	"git.buetow.org/gonf/resource"
	. "git.buetow.org/gonf/resource/options"
)

// scriptHost is a directory to install a script into, with one that is
// already there.
func scriptHost(t *testing.T) (path string) {
	t.Helper()
	resource.ResetForTest()
	t.Cleanup(resource.ResetForTest)
	path = filepath.Join(t.TempDir(), "script")
	if err := os.WriteFile(path, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func holds(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Errorf("%s = %q (%v), want %q", path, got, err, want)
	}
}

// TestSyntaxCheck asks every interpreter there is on this machine: it accepts
// a sound script without running it, and refuses a broken one, in a dry run
// too. The installed script stays as it was.
func TestSyntaxCheck(t *testing.T) {
	const loop = "echo ran >&2; exit 1\nfor i in 1 2; do echo $i; done\n"
	for interpreter, script := range map[string]struct{ sound, broken string }{
		"sh":      {loop, "if true; then\n"},
		"bash":    {loop, "if true; then\n"},
		"dash":    {loop, "if true; then\n"},
		"ksh":     {loop, "if true; then\n"},
		"zsh":     {loop, "if true; then\n"},
		"fish":    {"echo ran >&2; exit 1\nfor i in 1 2; echo $i; end\n", "if true\n"},
		"python3": {"# -*- coding: latin-1 -*-\nraise SystemExit(\"\xe9 ran\")\n", "x = 1\ndef f(:\n"},
		"ruby":    {"BEGIN { abort 'ran' }\n", "def f(\n"},
	} {
		t.Run(interpreter, func(t *testing.T) {
			if _, err := exec.LookPath(interpreter); err != nil {
				t.Skip(err)
			}
			path := scriptHost(t)
			line := "#!/usr/bin/env -S LC_ALL=C " + interpreter + " -x\n"
			for _, dry := range []bool{true, false} {
				resource.SetDryRun(dry)
				err := Ensure(path, WithContent(line+script.broken), WithSyntaxCheck)
				wantError(t, err, "file "+path+": syntax check by "+interpreter+" failed", "validator output: ")
				holds(t, path, "old")
			}
			if err := Ensure(path, WithContent(line+script.sound), WithSyntaxCheck); err != nil {
				t.Error(err)
			}
			holds(t, path, line+script.sound)
		})
	}
}

// bash -n does not run the shopt that makes such a pattern valid.
func TestSyntaxCheckWithExtglob(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip(err)
	}
	path := scriptHost(t)
	const pattern = "case x in !(a|b)) ;; esac\n"
	wantError(t, Ensure(path, WithContent("#!/usr/bin/env bash\n"+pattern), WithSyntaxCheck), "syntax check by bash failed")
	script := "#!/usr/bin/env bash\nshopt -s nullglob extglob\n" + pattern
	if err := Ensure(path, WithContent(script), WithSyntaxCheck); err != nil {
		t.Error(err)
	}
	holds(t, path, script)
	wantError(t, Ensure(path, WithContent(script+"if\n"), WithSyntaxCheck), "syntax check by bash failed")
}

func TestSyntaxCheckMessages(t *testing.T) {
	path := scriptHost(t)
	err := Ensure(path, WithContent("echo hi\n"), WithSyntaxCheck)
	wantError(t, err, "it is no script, its first line names no interpreter (#!/bin/sh)")

	broken := "#!/bin/sh\necho secret; if\n"
	wantError(t, Ensure(path, WithContent(broken), WithSyntaxCheck, WithSensitive), "syntax check by /bin/sh failed", "output withheld")

	if _, err := exec.LookPath("python3"); err == nil {
		err := Ensure(path, WithContent("#!/usr/bin/env python3\n\nx = = 1\n"), WithSyntaxCheck)
		wantError(t, err, "validator output: line 3: invalid syntax")
	}
	holds(t, path, "old")

	// A template is checked as rendered, a line edit as edited.
	const template = "#!/bin/sh\n{{if .X}}if{{else}}exit{{end}}\n"
	wantError(t, Ensure(path, WithContent(template), WithTemplate, WithTemplateData(map[string]any{"X": true}), WithSyntaxCheck), "syntax check by /bin/sh")
	if err := Ensure(path, WithContent(template), WithTemplate, WithTemplateData(map[string]any{"X": false}), WithSyntaxCheck); err != nil {
		t.Error(err)
	}
	wantError(t, Ensure(path, WithLine("if"), WithSyntaxCheck), "syntax check by /bin/sh")
	holds(t, path, "#!/bin/sh\nexit\n")
}

// A script goes in unchecked when its interpreter is missing or unknown.
func TestSyntaxCheckSkipped(t *testing.T) {
	path := scriptHost(t)
	logged := testutil.CaptureLog(t, logger.LevelInfo)
	for script, want := range map[string]string{
		"#!/no/such/bash\nif\n": "cannot check the syntax of " + path + ": /no/such/bash is not installed",
		"#!/usr/bin/awk -f\nif": "",
		"#! /usr/bin/perl\nif(": "",
	} {
		before := logged()
		if err := Ensure(path, WithContent(script), WithSyntaxCheck); err != nil {
			t.Errorf("%s: %v", script, err)
		}
		holds(t, path, script)
		if got := strings.TrimPrefix(logged(), before); !strings.Contains(got, want) || want == "" && strings.Contains(got, "syntax") {
			t.Errorf("%s: logged %s", script, got)
		}
	}
}

func TestInterpreterOf(t *testing.T) {
	for script, want := range map[string]string{
		"":                                  "",
		"echo":                              "",
		"#!":                                "",
		"#!\n/bin/sh":                       "",
		"#!/bin/sh":                         "/bin/sh",
		"#! /bin/sh -eu\nx":                 "/bin/sh",
		"#!/usr/bin/env bash\n":             "bash",
		"#!/usr/bin/env -S A=1 bash -x\n":   "bash",
		"#!/usr/bin/env -Sbash -x":          "bash",
		"#!/usr/bin/env -i -v - bash":       "bash",
		"#!/usr/bin/env --split-string=ksh": "ksh",
		"#!/usr/bin/env -u HOME bash":       "/usr/bin/env",
		"#!/usr/bin/env\n":                  "",
		"#!/usr/bin/python3 -I\r\nimport x": "/usr/bin/python3",
	} {
		if got := interpreterOf([]byte(script)); got != want {
			t.Errorf("interpreterOf(%q) = %q, want %q", script, got, want)
		}
	}
	for interpreter, known := range map[string]bool{
		"/bin/sh": true, "/usr/local/bin/ksh93": true, "/usr/pkg/bin/python3.12": true, "zsh": true,
		"csh": false, "python": false, "perl": false, "/usr/bin/tclsh": false, "/usr/bin/env": false,
	} {
		if got := parseOnly(interpreter, nil) != nil; got != known {
			t.Errorf("parseOnly(%q) known = %v, want %v", interpreter, got, known)
		}
	}
}

// TestParents: only what is missing is created, 0755 whatever the umask is,
// and reported for its SELinux label.
func TestParents(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	for name, install := range map[string]func(path string, opts ...FileOption) error{
		"content":     func(path string, opts ...FileOption) error { return Ensure(path, append(opts, WithContent("x"))...) },
		"line":        func(path string, opts ...FileOption) error { return Ensure(path, append(opts, WithLine("x"))...) },
		"ensure_file": EnsurePresent,
	} {
		t.Run(name, func(t *testing.T) {
			resource.ResetForTest()
			t.Cleanup(resource.ResetForTest)
			var labelled []string
			defer selinux.Observe(func(path string) { labelled = append(labelled, path) })()
			base := filepath.Join(t.TempDir(), "base")
			if err := os.Mkdir(base, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(base, "a", "b", "f")

			if err := install(path); err == nil {
				t.Error("installed below a missing directory without WithParents")
			}
			resource.SetDryRun(true)
			if err := install(path, WithParents); err != nil {
				t.Error(err)
			}
			if _, err := os.Lstat(filepath.Join(base, "a")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the dry run created a directory (%v)", err)
			}
			resource.SetDryRun(false)
			if err := install(path, WithParents); err != nil {
				t.Fatal(err)
			}
			for dir, want := range map[string]os.FileMode{base: 0o700, filepath.Join(base, "a"): 0o755, filepath.Join(base, "a", "b"): 0o755} {
				if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != want {
					t.Errorf("%s: %v (%v), want mode %v", dir, info, err, want)
				}
			}
			if want := []string{filepath.Join(base, "a"), filepath.Join(base, "a", "b")}; len(labelled) < 2 || !slices.Equal(labelled[:2], want) {
				t.Errorf("reported %v, want first %v", labelled, want)
			}
			if err := install(path, WithParents); err != nil {
				t.Errorf("second time: %v", err)
			}
		})
	}
}

// Nothing is created for a file that is not going to be written.
func TestParentsOnlyForAWrite(t *testing.T) {
	resource.ResetForTest()
	t.Cleanup(resource.ResetForTest)
	base := t.TempDir()
	path := filepath.Join(base, "a", "f")
	for name, opts := range map[string][]FileOption{
		"absent":           {IsAbsent},
		"only if there":    {WithContent("x"), IfExists},
		"nothing to edit":  {WithoutLine("x")},
		"a broken script":  {WithContent("#!/bin/sh\nif"), WithSyntaxCheck},
		"a missing script": {WithSource(filepath.Join(base, "none"))},
	} {
		_ = Ensure(path, append(opts, WithParents)...)
		if _, err := os.Lstat(filepath.Join(base, "a")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: created the directory (%v)", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "a"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(path, WithContent("x"), WithParents); err == nil {
		t.Error("a file in place of the directory went unnoticed")
	}
}

// A candidate is staged beside the target, so it needs the parents as well.
func TestParentsBeforeValidation(t *testing.T) {
	resource.ResetForTest()
	t.Cleanup(resource.ResetForTest)
	path := filepath.Join(validationTempDir(t), "a", "f")
	applyThroughPlan(t, path, WithContent("#!/bin/sh\n"), WithParents, WithSyntaxCheck, WithValidation("test", []string{"-s", CandidatePath}))
	holds(t, path, "#!/bin/sh\n")
}

func TestScriptOptionsNeedContent(t *testing.T) {
	wantError(t, EnsurePresent("/f", WithSyntaxCheck), "EnsureFile cannot combine", "WithSyntaxCheck")
	for name, o := range map[string]FileOption{"WithSyntaxCheck": WithSyntaxCheck, "WithParents": WithParents} {
		if _, err := NewTarget("/f", o); err == nil {
			t.Errorf("%s: a publication target would ignore it", name)
		}
	}
}
