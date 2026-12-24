// Package require implements the Require resource: a condition the host must
// meet before the recipe goes on.
//
// It is the native form of Command("sh", List("-c", "test || { echo why;
// exit 1; }")), which reports a change on every apply and is skipped by a dry
// run, so that a preview promises what the apply then refuses. A Require
// only looks: it never reports a change, and a dry run checks it for real.
package require

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"git.buetow.org/gonf/internal/exec"
	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/internal/probe"
	"git.buetow.org/gonf/internal/runners"
	"git.buetow.org/gonf/resource"
	"git.buetow.org/gonf/resource/embed"
	opt "git.buetow.org/gonf/resource/options"
)

// requireType is the Require resource's type label: its ID is Require[name].
const requireType = "Require"

// Require is one condition, decided by a probe.
type Require struct {
	embed.DependsOn
	embed.Misuse
	embed.ChangeGate
	embed.Sensitivity
	name    string
	message string
	check   *opt.Guard
	elevate bool
	run     probe.Runner
}

// SetName overrides the registry name, which otherwise is the message.
func (r *Require) SetName(name string) { r.name = name }

// SetElevate marks the check for privileged execution.
func (r *Require) SetElevate() { r.elevate = true }

// SetExpectation changes what the check has to answer (opt.GuardOption).
func (r *Require) SetExpectation(change opt.GuardOption) { change(r.check) }

// Present registers the requirement that bin with args exits 0, or does what
// the guard options among opts expect instead. message tells the operator
// what is wrong when it does not.
func Present(message, bin string, args []string, opts ...opt.RequireOption) resource.Resource {
	r := newRequire(nil, message, bin, args, opts)
	if err := r.validate(); err != nil {
		return resource.Refuse(requireType, r.name, err)
	}
	res, ok := resource.Register(requireType, r.name, r, r.DependsOn.IDs...)
	if ok {
		resource.RecordPlanDraft(r.planDraft(res.ID()))
	}
	return res
}

// Ensure checks a requirement without registering it.
func Ensure(message, bin string, args []string, opts ...opt.RequireOption) error {
	return newRequire(nil, message, bin, args, opts).ensure()
}

func newRequire(cr *runners.CommandRunners, message, bin string, args []string, opts []opt.RequireOption) *Require {
	r := &Require{message: message, check: &opt.Guard{Name: bin, Args: slices.Clone(args)}, run: exec.Run}
	if cr != nil && cr.Probe != nil {
		r.run = cr.Probe
	}
	for _, o := range opts {
		o.Apply(r)
	}
	if r.name == "" {
		r.name = message
	}
	return r
}

func (r *Require) validate() error {
	switch {
	case r.MisuseErr() != nil:
		return r.MisuseErr()
	case strings.TrimSpace(r.message) == "":
		return errors.New("require: the message must say what is wrong when the check fails")
	case strings.ContainsAny(r.message, "\n\r"):
		return fmt.Errorf("require %q: the message must be a single line", r.message)
	case r.check.Name == "":
		return fmt.Errorf("require %q: missing the command to check with", r.message)
	}
	if err := r.check.Validate(); err != nil {
		return fmt.Errorf("require %q: %w", r.message, err)
	}
	return nil
}

func (r *Require) planDraft(id string) resource.PlanDraft {
	d := resource.PlanDraft{
		Kind:      "require",
		ID:        id,
		Name:      r.name,
		Payload:   Payload{Message: r.message, Check: probe.Draft(r.check)},
		Deps:      r.DependsOn.SortedIDs(),
		Elevate:   r.elevate,
		Sensitive: r.Sensitive,
	}
	d.IfChanged, d.Watch = r.DraftGate()
	return d
}

func (r *Require) ensure() error {
	if err := r.validate(); err != nil {
		return err
	}
	id := resource.FormatID(requireType, r.name)
	if r.Holds(resource.AnyChanged) {
		logger.Info("skipping %s: no watched dependency changed", id)
		resource.Note(id, resource.StatusSkipped)
		return nil
	}
	answer, err := probe.Run(r.run, r.check)
	switch {
	case err == nil && answer.Holds:
		logger.Debug("%s holds", id)
		resource.Note(id, resource.StatusOK)
		return nil
	case r.isPremature():
		logger.Info("dry-run: does not hold yet, would check after what it depends on: %s", r.message)
		resource.Note(id, resource.StatusSkipped)
		return nil
	case err != nil:
		return fmt.Errorf("%s: cannot check: %w", id, err)
	}
	return r.failure(answer)
}

// isPremature reports whether this is a dry run in which something the
// requirement depends on or watches would change first, or may do so: what
// needs other privileges is applied on its own, and this run cannot tell what
// it would do. The check then looks at a state that may be gone by the time it
// counts.
func (r *Require) isPremature() bool {
	return resource.DryRun() && (resource.AnyChanged(r.IDs...) || resource.AnyChanged(r.Watch...) || !resource.AllNoted(r.IDs...))
}

func (r *Require) failure(answer probe.Result) error {
	command := strings.Join(append([]string{r.check.Name}, r.check.Args...), " ")
	output := answer.Output
	if r.Sensitive {
		command, output = r.check.Name, ""
	}
	if output != "" {
		output = ": " + strings.Join(strings.Fields(output), " ")
	}
	return fmt.Errorf("requirement not met: %s (%s %s%s)", r.message, command, answer.Why, output)
}
