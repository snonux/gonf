package require

import (
	"errors"
	"fmt"
	"slices"

	"git.buetow.org/gonf/internal/runners"
	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
	opt "git.buetow.org/gonf/resource/options"
)

// Payload is the require kind's exclusive plan-draft fields.
type Payload struct {
	// Message tells the operator what is wrong when the check fails.
	Message string
	// Check is the probe that decides.
	Check *resource.PlanGuardDraft
}

// Clone implements resource.DraftPayload.
func (p Payload) Clone() resource.DraftPayload {
	p.Check = resource.ClonePlanGuardDraft(p.Check)
	return p
}

// planHandler is the require kind's plan.Handler: see
// resource/pkg/planwire.go for why both directions live in this package.
type planHandler struct{}

func init() {
	plan.RegisterHandler(plan.KindRequire, planHandler{})
}

// ToOp lowers a "require" draft to a plan.Op.
func (planHandler) ToOp(d resource.PlanDraft) (plan.Op, error) {
	p, ok := d.Payload.(Payload)
	if !ok {
		return plan.Op{}, fmt.Errorf("require: draft missing require.Payload (got %T)", d.Payload)
	}
	return plan.Op{
		Op:        plan.KindRequire,
		ID:        d.ID,
		Name:      d.Name,
		IfChanged: d.IfChanged,
		Watch:     slices.Clone(d.Watch),
		Deps:      slices.Clone(d.Deps),
		Payload:   plan.RequirePayload{Message: p.Message, Check: plan.GuardFromDraft(p.Check)},
	}, nil
}

// Apply checks the requirement on the destination, in a dry run too.
func (planHandler) Apply(op plan.Op, ctx plan.ApplyContext) error {
	p := plan.PayloadOf[plan.RequirePayload](op)
	if p.Check == nil {
		return errors.New("require: missing check")
	}
	check, err := ctx.ExpandGuard(p.Check)
	if err != nil {
		return err
	}
	opts := []opt.RequireOption{opt.WithName(op.Name)}
	for _, expect := range plan.GuardExpectations(check) {
		opts = append(opts, expect)
	}
	gate, err := opt.RecordedChangeGate(string(plan.KindRequire), op.IfChanged, op.Watch)
	if err != nil {
		return err
	}
	if gate != nil {
		opts = append(opts, gate)
	}
	if op.Sensitive {
		opts = append(opts, opt.WithSensitive)
	}
	r := newRequire(runners.CommandOf(ctx.Runners), p.Message, check.Bin, check.Args, opts)
	r.IDs = append(r.IDs, op.Deps...)
	return r.ensure()
}
