// Package probe runs the read-only commands a recipe decides by: the Unless
// and OnlyIf guards of a command, and the check of a Require. Both decide by
// the same rules, which live here only.
package probe

import (
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"slices"
	"strings"

	"git.buetow.org/gonf/resource"
	opt "git.buetow.org/gonf/resource/options"
)

// Runner starts one probe (internal/exec.Run's shape).
type Runner func(name string, args ...string) (stdout, stderr string, exitCode int, err error)

// Result is the answer of one probe.
type Result struct {
	// Holds reports whether the probe did what its guard expects.
	Holds bool
	// Missing reports that the program does not exist on this host, so the
	// guard does not hold.
	Missing bool
	// Why explains, after the name of the program, what kept the guard from
	// holding. It never quotes the output, which may be secret.
	Why string
	// Output is what the program printed: stderr, or stdout without any.
	Output string
}

// Run runs g's probe. A program that does not exist is an answer, not an
// error: like in a shell's "if", what it was to confirm is then not the case.
// That is what the first apply on a host meets when a guard asks a tool or a
// script that same apply is about to install. The error is for a probe that
// exists and could not be run.
func Run(run Runner, g *opt.Guard) (Result, error) {
	stdout, stderr, exitCode, err := run(g.Name, g.Args...)
	if NotInstalled(err) {
		return Result{Missing: true, Why: "is not installed"}, nil
	}
	if err != nil {
		return Result{}, err
	}
	r := Result{Output: strings.TrimSpace(stderr)}
	if r.Output == "" {
		r.Output = strings.TrimSpace(stdout)
	}
	switch {
	case exitCode != g.ExpectExit:
		r.Why = fmt.Sprintf("exited %d, want %d", exitCode, g.ExpectExit)
	case !stdoutMatches(g, stdout):
		r.Why = "did not print what is expected"
	default:
		r.Holds = true
	}
	return r, nil
}

// NotInstalled reports whether a command could not start because its program
// does not exist.
func NotInstalled(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist)
}

// stdoutMatches applies g's one constraint on stdout, if it has any.
func stdoutMatches(g *opt.Guard, stdout string) bool {
	switch {
	case g.StdoutEmpty:
		return strings.TrimSpace(stdout) == ""
	case g.StdoutLine:
		return slices.ContainsFunc(strings.Split(stdout, "\n"), func(line string) bool {
			return strings.TrimSpace(line) == strings.TrimSpace(g.ExpectStdout)
		})
	case g.StdoutFields:
		return slices.Equal(strings.Fields(stdout), strings.Fields(g.ExpectStdout))
	case g.ExpectStdout != "":
		return strings.TrimSpace(stdout) == g.ExpectStdout
	default:
		return true
	}
}

// Draft converts g to its plan-draft form (nil stays nil). The default
// expected exit code 0 is left unset.
func Draft(g *opt.Guard) *resource.PlanGuardDraft {
	if g == nil {
		return nil
	}
	d := &resource.PlanGuardDraft{
		Bin:          g.Name,
		Args:         slices.Clone(g.Args),
		ExpectStdout: g.ExpectStdout,
		StdoutFields: g.StdoutFields,
		StdoutLine:   g.StdoutLine,
		StdoutEmpty:  g.StdoutEmpty,
	}
	if g.ExpectExit != 0 {
		exit := g.ExpectExit
		d.ExpectExit = &exit
	}
	return d
}
