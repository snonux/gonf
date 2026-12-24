package file

// What a script needs besides a mode: a check that it parses (WithSyntaxCheck)
// and the directory it goes to (WithParents). api.Script combines them.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/internal/probe"
	"git.buetow.org/gonf/internal/selinux"
	"git.buetow.org/gonf/resource"
)

// parsePython has Python parse its stdin, with a message of one line.
const parsePython = `import ast, sys
try:
    ast.parse(sys.stdin.buffer.read())
except SyntaxError as e:
    sys.exit("line %s: %s" % (e.lineno, e.msg))`

// SetSyntaxCheck implements opt.SyntaxCheckable.
func (f *File) SetSyntaxCheck() { f.syntaxCheck = true }

// SetParents implements opt.Parentable.
func (f *File) SetParents() { f.parents = true }

// checkSyntax hands the script to the interpreter it names, to parse only.
// The script goes through stdin: a dry run may not write a candidate, and a
// directory that is unsafe to stage one in is no reason to refuse a script.
func (f *File) checkSyntax(script []byte) error {
	interpreter := interpreterOf(script)
	if interpreter == "" {
		return fmt.Errorf("file %s: it is no script, its first line names no interpreter (#!/bin/sh)", f.targetPath())
	}
	args := parseOnly(interpreter)
	if args == nil {
		logger.Debug("%s: no syntax check known for %s", f.targetPath(), interpreter)
		return nil
	}
	err := f.runValidator("syntax check", script, interpreter, args)
	if probe.NotInstalled(err) {
		warn := logger.Warn
		if resource.DryRun() {
			warn = logger.Info // the apply may well install it first
		}
		warn("cannot check the syntax of %s: %s is not installed", f.targetPath(), interpreter)
		return nil
	}
	return err
}

// interpreterOf returns the program named by the #! line of script, looking
// through env, or "" without one.
func interpreterOf(script []byte) string {
	line, _, _ := bytes.Cut(script, []byte("\n"))
	command, ok := strings.CutPrefix(string(line), "#!")
	if !ok {
		return ""
	}
	words := strings.Fields(command)
	if len(words) != 0 && filepath.Base(words[0]) == "env" {
		words = slices.DeleteFunc(words[1:], func(w string) bool {
			return strings.HasPrefix(w, "-") || strings.Contains(w, "=")
		})
	}
	if len(words) == 0 {
		return ""
	}
	return words[0]
}

// parseOnly returns the arguments with which interpreter parses its stdin
// without running it, nil when gonf knows none. Perl is not among them: its
// -c runs BEGIN blocks.
func parseOnly(interpreter string) []string {
	switch name := filepath.Base(interpreter); {
	case slices.Contains([]string{"sh", "ash", "bash", "dash", "ksh", "ksh93", "mksh", "oksh", "fish"}, name):
		return []string{"-n"}
	case name == "zsh":
		return []string{"-f", "-n"} // without the startup files
	case strings.HasPrefix(name, "python3"):
		return []string{"-I", "-c", parsePython}
	case name == "ruby":
		return []string{"-c"}
	}
	return nil
}

// makeParents creates dir and whatever is missing above it. The mode is set
// again afterwards because the umask may have taken bits from it.
func makeParents(dir string) error {
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if resource.DryRun() {
		logger.Info("dry-run: would create directory %s", dir)
		return nil
	}
	if err := makeParents(filepath.Dir(dir)); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	selinux.Created(dir)
	logger.Info("created directory %s", dir)
	fd, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { _ = fd.Close() }()
	return fd.Chmod(0o755)
}
