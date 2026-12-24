package plan

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"

	"git.buetow.org/gonf/internal/exec"
	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/internal/pending"
	"git.buetow.org/gonf/internal/runners"
	"git.buetow.org/gonf/resource"
)

// owedActions lets the change gates of an apply outlive it. Package pending
// describes the problem and the markers; this file decides which gates a
// change will fire, and when a gated action counts as done.
//
// It costs an apply that changes nothing one directory listing, and a plan
// without change gates nothing at all. When the markers cannot be written the
// apply says so and goes on: what it was asked to do matters more than what
// a later apply could still catch up on.
type owedActions struct {
	store *pending.Store
	gates []watchGate // in apply order
	stop  func()      // ends the observation of changes
	at    int         // body index of the op being applied
	// mine are the markers made by this apply and not settled yet, each with
	// the ids whose change made it: a watch on a directory covers several.
	// Only the other markers are a debt of an earlier apply.
	mine map[owedPair]map[string]struct{}
	// warned is set once the store failed, so that it warns only once.
	warned bool
}

// watchGate is one change gate of the plan: the op at body index at runs its
// action, named by the op's ID, when one of watch changed.
type watchGate struct {
	at     int
	action string
	watch  []string
	// command is set for a command op, the one kind whose action may take
	// the host down and so must not be repeated after a reboot.
	command bool
}

type owedPair struct{ action, change string }

// PartWatcher is implemented by the Handler of a composite kind that holds
// back one of its own steps until one of its parts changed, as systemd_timer
// reloads systemd only after it wrote a unit file. WatchedParts returns the
// ids those parts are noted under. When an apply stops between the two, the
// next one is told that the parts changed (resource.AnyChanged) and so makes
// up for the step.
type PartWatcher interface {
	WatchedParts(op Op) []string
}

// trackOwed prepares the gates of body. It returns nil, on which every
// method does nothing, when there are none or no place to remember them.
func trackOwed(ctx context.Context, body []planLine, facts Facts) *owedActions {
	gates := armedGates(body, facts)
	if len(gates) == 0 {
		return nil
	}
	loc, ok, err := owedLocation(ctx)
	if err == nil && !ok {
		return nil
	}
	var store *pending.Store
	if err == nil {
		store, err = pending.Open(loc)
	}
	if err != nil {
		warnForgetful(err)
		return nil
	}
	o := &owedActions{store: store, gates: gates, mine: map[owedPair]map[string]struct{}{}}
	o.dropRebooted()
	o.stop = pending.Observe(pending.Observer{Changing: o.changing, Undone: o.undone})
	return o
}

func owedLocation(ctx context.Context) (loc pending.Location, ok bool, err error) {
	if injected := runners.PendingOf(runners.FromContext(ctx)); injected != nil {
		return *injected, true, nil
	}
	return pending.DefaultLocation()
}

func warnForgetful(err error) {
	logger.Warn("cannot remember which gated actions are still to be done: %v; should this apply stop halfway, the next one may miss or repeat one", err)
}

// armedGates returns the change gates in body that this host may reach. A
// block that a host fact rules out is left out right away: a cluster plan
// carries one per host, and none of the others' gates can owe anything here.
// Whether a path exists may change during the apply, so such a block stays in.
func armedGates(body []planLine, facts Facts) []watchGate {
	var gates []watchGate
	var ruledOut []bool // one entry per open when-block
	for i, l := range body {
		out := len(ruledOut) > 0 && ruledOut[len(ruledOut)-1]
		switch {
		case l.op.Op == KindWhenBegin:
			ruledOut = append(ruledOut, out || hostFactFails(l.op.All, facts))
		case l.op.Op == KindWhenEnd:
			if len(ruledOut) > 0 {
				ruledOut = ruledOut[:len(ruledOut)-1]
			}
		case !out && l.op.ID != "":
			if watch := watchedBy(l.op); len(watch) > 0 {
				gates = append(gates, watchGate{at: i, action: l.op.ID, watch: watch, command: l.op.Op == KindCommand})
			}
		}
	}
	return gates
}

// watchedBy returns the ids whose change makes op act: those of its change
// gate and those of its own parts.
func watchedBy(op Op) []string {
	var watch []string
	if op.IfChanged {
		watch = slices.Clone(op.Watch)
	}
	if h, ok := HandlerFor(op.Op); ok {
		if parts, ok := h.(PartWatcher); ok {
			watch = append(watch, parts.WatchedParts(op)...)
		}
	}
	return watch
}

func hostFactFails(preds []Predicate, facts Facts) bool {
	return slices.ContainsFunc(preds, func(p Predicate) bool {
		if p.Fact == "" {
			return false
		}
		ok, err := evalPredicate(p, facts)
		return err == nil && !ok
	})
}

// dropRebooted gives up the actions that probably took the host down.
func (o *owedActions) dropRebooted() {
	for _, action := range o.store.Rebooted() {
		logger.Warn("%s was running when the host went down, which it may have caused; it is not repeated", action)
		o.update(func() error { return o.store.Forget(action) })
	}
}

// changing records, before the resource id changes, which gates that change
// fires. Gates already passed do not see it, exactly as without a memory.
func (o *owedActions) changing(id string) {
	for _, g := range o.gates {
		if g.at < o.at {
			continue
		}
		for _, watch := range g.watch {
			if resource.WatchFires(watch, id) {
				o.mark(g.action, watch, id)
			}
		}
	}
}

// undone drops the markers that only the change of id made, which did not
// last. What an earlier apply still owes stays owed.
func (o *owedActions) undone(id string) {
	for pair, ids := range o.mine {
		if _, made := ids[id]; !made {
			continue
		}
		if delete(ids, id); len(ids) == 0 {
			o.settle(pair.action, pair.change)
		}
	}
}

// mark records that change owes action, because the resource id changes.
func (o *owedActions) mark(action, change, id string) {
	pair := owedPair{action, change}
	if ids, mine := o.mine[pair]; mine {
		ids[id] = struct{}{}
		return
	}
	if o.store.Owed(action, change) {
		return
	}
	if o.update(func() error { return o.store.Mark(action, change) }) {
		o.mine[pair] = map[string]struct{}{id: {}}
	}
}

// update changes the store, except in a dry run, and reports whether that
// worked. One failure does not end the attempts: on a full disk no marker can
// be made, but one that is settled can still be removed, and has to be.
func (o *owedActions) update(change func() error) bool {
	if resource.DryRun() {
		return false
	}
	err := change()
	if err != nil && !o.warned {
		o.warned = true
		warnForgetful(err)
	}
	return err == nil
}

// during applies the active op at body index at with step. What an earlier
// apply still owes the op's action counts as changed while step runs, and is
// settled once it succeeded.
func (o *owedActions) during(ctx context.Context, at int, step func() error) error {
	if o == nil {
		return step()
	}
	o.at = at
	i := slices.IndexFunc(o.gates, func(g watchGate) bool { return g.at == at })
	if i < 0 {
		return step()
	}
	gate := o.gates[i]
	debt, held := o.start(gate)
	err := func() error {
		defer pending.SetOwed(debt)()
		return step()
	}()
	if err == nil && held && !resource.AnyChanged(gate.watch...) {
		return nil // nothing ran, so the action is still owed
	}
	o.end(ctx, gate, err)
	return err
}

// start returns the changes of an earlier apply that still owe g's action,
// and records that a command is about to run when anything owes it.
//
// When that cannot be recorded, what an earlier apply left is held back:
// without the record nobody could tell afterwards that the command took the
// host down, and a gated reboot would follow every apply until the disk has
// room again. A change of this apply still fires the gate, once.
func (o *owedActions) start(g watchGate) (debt []string, held bool) {
	due := false
	for _, change := range g.watch {
		if !o.store.Owed(g.action, change) {
			continue
		}
		due = true
		if _, mine := o.mine[owedPair{g.action, change}]; !mine {
			debt = append(debt, change)
		}
	}
	if due && g.command && !resource.DryRun() {
		started := o.update(func() error { return o.store.Start(g.action) })
		if !started && len(debt) > 0 {
			logger.Warn("%s: not catching up on %s, because it cannot be recorded that it runs", g.action, strings.Join(debt, ", "))
			return nil, true
		}
	}
	if len(debt) > 0 {
		logger.Info("%s: catching up on %s, changed by an earlier apply that stopped before acting on it", g.action, strings.Join(debt, ", "))
	}
	return debt, false
}

// end settles g's action, or keeps it owed when it failed. A command that
// was stopped by something else than its own failure also stays recorded as
// running: when that was the host going down, the next apply must not repeat
// what took it down. The signal of a shutdown can reach the command before it
// reaches gonf, so a command that a signal ended counts as well.
func (o *owedActions) end(ctx context.Context, g watchGate, err error) {
	if err == nil {
		o.settle(g.action, g.watch...)
		return
	}
	for _, change := range g.watch {
		if resource.AnyChanged(change) {
			o.mark(g.action, change, change)
		}
	}
	switch {
	case !g.command:
	case ctx.Err() != nil, errors.Is(err, exec.ErrSignaled):
		o.update(func() error { return o.store.Interrupt(g.action) })
	default:
		o.update(func() error { return o.store.Stop(g.action) })
	}
}

func (o *owedActions) settle(action string, changes ...string) {
	o.update(func() error { return o.store.Settle(action, changes...) })
	for _, change := range changes {
		delete(o.mine, owedPair{action, change})
	}
}

// finish ends the tracking. A marker this apply made for a gate it has
// passed without acting belongs to a block that was not active here, and
// goes. After a failure it names what the next apply will catch up on.
func (o *owedActions) finish(completed bool) {
	if o == nil {
		return
	}
	o.stop()
	if completed {
		o.at = math.MaxInt // past every gate
	}
	for pair := range o.mine {
		if !slices.ContainsFunc(o.gates, func(g watchGate) bool {
			return g.at >= o.at && g.action == pair.action && slices.Contains(g.watch, pair.change)
		}) {
			o.settle(pair.action, pair.change)
		}
	}
	if completed || resource.DryRun() {
		return
	}
	if left := o.left(); len(left) > 0 {
		logger.Info("still to be done, by the next apply that gets there: %s", strings.Join(left, ", "))
	}
}

// left returns the actions of the gates not passed yet that something owes.
func (o *owedActions) left() []string {
	var left []string
	for _, g := range o.gates {
		if g.at < o.at || slices.Contains(left, g.action) {
			continue
		}
		if slices.ContainsFunc(g.watch, func(change string) bool { return o.store.Owed(g.action, change) }) {
			left = append(left, g.action)
		}
	}
	return left
}
