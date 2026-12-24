package plan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	gexec "git.buetow.org/gonf/internal/exec"
	"git.buetow.org/gonf/internal/platform"
	"git.buetow.org/gonf/internal/runners"
	"git.buetow.org/gonf/internal/sealeddir"
	"git.buetow.org/gonf/resource"
	opt "git.buetow.org/gonf/resource/options"
)

// Facts are live host values used to evaluate when_begin fact predicates.
type Facts struct {
	GOOS     string
	Profile  string
	Hostname string
}

// Apply interprets ops against live host facts and the local filesystem.
// ops[0] must be a plan header that passes ValidateHeader. Stackable
// when_begin/when_end blocks skip inactive bodies without mutation, except
// requirement blocks (when_begin with Require, schema 20): before the first
// mutation — in dry runs too — Apply refuses the whole plan when a
// requirement's scope uses a non-host-fact condition, or when its enclosing
// scope is active but its predicates fail (see require.go).
// Resource ops are topologically sorted by their deps within each contiguous
// run between control ops (plan header, when_begin, when_end), plus an
// inferred edge from a directory op to every op creating something inside it
// (pathdeps.go); plans with neither keep recorded order.
// Deps recorded in this body earlier, or applied by an earlier privilege
// chunk or invocation, count as satisfied; a dep recorded later in this body
// (later when-block) is refused before any mutation. A dep recorded nowhere
// in this body is deliberately NOT an error here: Apply also executes single
// privilege chunks (the elevated re-exec child, `gonf apply <chunk>`), whose
// deps legitimately live in an earlier chunk, and chunk boundaries are
// invisible to it. Apply therefore does NOT catch typo'd/dangling deps itself;
// that is the job of the callers that see the whole plan and run the
// ValidateChunks pre-flight before anything is applied or uploaded:
// api.RecordPlanTo at record time (so Run, `gonf plan`, push, cluster and fleet
// never produce such a plan), api.ApplyChunks (local apply),
// remote.Delivery.ToHost (SSH push and strict preview) and api.Apply
// (registered resources, privilege-split like Run). Entries that execute or
// ship an already-recorded chunk or file unprotected are api.ApplyPlan, `gonf
// apply <plan.jsonl|->` (which cannot tell a whole plan from one chunk of a
// mixed-privilege plan) and api.PushPayload / api.PushPayloadContext (they
// stream one already-encoded payload with an elevate flag, so they too are
// chunk-level): they rely on the plan having been recorded — and thus checked
// — by a current gonf. A hand-written or older plan file applied or pushed
// that way gets no dangling-dependency protection.
//
// planDir is the directory containing blobs/ sidecars (usually next to the
// plan JSONL). Pass "" when the plan only uses content_b64 and no blobs.
// After applying (or refusing) the ops, the collected resource summary is
// printed to stderr — one summary per Apply invocation; chunked applies
// therefore print one summary per chunk.
//
// Apply is not cancelable (ApplyWithContext with context.Background()); its
// signature is kept for API stability.
func Apply(ops []Op, facts Facts, planDir string) error {
	return ApplyWithContext(context.Background(), ops, facts, planDir)
}

// ApplyWithContext is Apply canceled by ctx. For the duration of the apply
// ctx is bound as the parent of every backend command (internal/exec
// BindContext), so canceling it (the CLI's SIGINT/SIGTERM context) stops the
// command in flight (SIGTERM, SIGKILL after its grace); ctx is also checked
// before each plan line, so no further op starts once it is done. Either
// way the apply stops with an error wrapping ctx.Err() (context.Canceled or
// DeadlineExceeded), and the summary of what did apply is still printed.
// File and ConfigSet validators (internal/validator) are not bound to ctx:
// they stay limited by the process-wide command timeout, which also kills
// their process tree (api.ApplyPlanContext tells the operator it waits for
// one). Once ctx is done no validator starts, and one that finishes
// afterwards fails its op, so no candidate is published after an interrupt
// (internal/validator reads the binding via internal/exec BoundErr).
func ApplyWithContext(ctx context.Context, ops []Op, facts Facts, planDir string) error {
	if len(ops) == 0 {
		return fmt.Errorf("plan: apply: empty plan")
	}
	if err := ValidateHeader(ops[0]); err != nil {
		return err
	}
	if err := validateNegatedOSChunks([][]Op{ops}); err != nil {
		return err
	}
	for _, op := range ops {
		if requiresWhenNotOS(op) {
			if err := platform.Check(facts.GOOS); err != nil {
				return fmt.Errorf("negated OS destination fact: %w", err)
			}
			break
		}
	}
	if err := ValidateServiceEnableOnly([][]Op{ops}); err != nil {
		return err
	}
	// A direct `gonf apply` receives one privilege chunk (or an unsplit local
	// plan), so it must enforce the same change-gate safety contract as the
	// controller record/chunk/push paths. In particular, a manually supplied
	// schema-11 plan may not silently turn an empty or dangling watch into a
	// permanently skipped command. Cross-chunk watches are rejected by the
	// controller before chunks are written or sent; within this invocation all
	// watched IDs must therefore be present here.
	if err := ValidateChangeGates([][]Op{ops}); err != nil {
		return err
	}

	resource.ResetReport()
	// The summary is what the report machinery exists for: every apply ends
	// with the collected outcomes, and a refused plan (sort errors) prints an
	// empty summary making clear nothing was applied. Deferred so partial
	// results are reported on error paths too. PrintApplySummary names the
	// changed ids only under -quiet: otherwise each change already logged
	// its own line, and listing the ids again showed every change twice.
	defer resource.PrintApplySummary(os.Stderr)

	// Sorting (and its dangling/cycle checks) runs before any mutation so a
	// refused plan leaves the destination untouched.
	body, err := sortedApplyOrder(ops[1:])
	if err != nil {
		return err
	}
	// Requirement blocks (when_begin with require) refuse before any
	// mutation and regardless of dry-run, so an unsupported destination
	// never gets a partial apply or a misleading "would change" preview.
	if err := checkRequirements(body, facts); err != nil {
		return err
	}

	defer gexec.BindContext(ctx)()
	return applyBody(ctx, body, facts, planDir)
}

// applyBody applies the sorted, pre-flighted plan body line by line. ctx is
// checked before each line so a canceled apply starts no further op; a
// command already running is stopped through the internal/exec binding set
// up by ApplyWithContext. ctx also carries this run's injected backend
// runners, if any (internal/runners.WithSet), which applyLine reads back out
// (internal/runners.FromContext) to populate each op's ApplyContext.Runners
// — a value scoped to this one call, never a package-global. The change gates
// it fires, or stops short of, are remembered across applies (owed.go), and
// what an op creates gets its SELinux label (labels.go).
func applyBody(ctx context.Context, body []planLine, facts Facts, planDir string) error {
	owed := trackOwed(ctx, body, facts)
	completed := false // stays false when an op fails or panics
	defer func() { owed.finish(completed) }()
	relabel := trackLabels(ctx)
	defer relabel.finish()

	var stack []bool
	for i, l := range body {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("plan: apply %s before line %d: %w", stopCause(err), l.line, err)
		}
		step := func() error {
			return relabel.during(func() error { return applyLine(ctx, l.op, facts, planDir, &stack) })
		}
		apply := step
		if whenActive(stack) {
			apply = func() error { return owed.during(ctx, i, step) }
		}
		if err := apply(); err != nil {
			return fmt.Errorf("plan: apply line %d: %w", l.line, err)
		}
	}
	if len(stack) != 0 {
		return fmt.Errorf("plan: apply: %d unclosed when_begin", len(stack))
	}
	completed = true
	return nil
}

// stopCause words why a ctx stopped an apply: "canceled" for a cancellation
// (SIGINT/SIGTERM), "deadline exceeded" for a deadline.
func stopCause(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline exceeded"
	}
	return "canceled"
}

// planLine pairs an op with its original 1-based JSONL line number so
// apply-time errors name the recorded line even after dependency reordering.
type planLine struct {
	op   Op
	line int
}

// sortedApplyOrder returns the plan body in apply order: contiguous runs of
// resource ops between control ops (plan header, when_begin, when_end) are
// topologically sorted by their dep lists and the parent-directory edges
// inferred from their paths within the run (see pathdeps.go).
// Control ops keep their recorded position, so resource ops are never
// reordered across when_* boundaries. A dep outside the current run is
// classified: recorded earlier in this body → satisfied (placed); recorded
// later in this body (first occurrence after the run) → refused, apply
// cannot reorder across the when_* boundary in between; recorded nowhere in
// this body → satisfied (an earlier privilege chunk or invocation may have
// applied it, and chunk boundaries are invisible to a chunk-level Apply).
// Whether such a dep is legitimate or dangling cannot be decided from one
// chunk; only callers holding the whole plan (api.RecordPlanTo,
// api.ApplyChunks, remote.Delivery.ToHost, api.Apply) can, via the
// ValidateChunks pre-flight.
func sortedApplyOrder(body []Op) ([]planLine, error) {
	// bodyIDs maps an op ID to its first recorded index in the body, so an
	// unmatched dep can be classified as later-in-body or absent entirely.
	bodyIDs := map[string]int{}
	for i, op := range body {
		if op.ID != "" {
			if _, seen := bodyIDs[op.ID]; !seen {
				bodyIDs[op.ID] = i
			}
		}
	}

	out := make([]planLine, 0, len(body))
	var run []planLine
	runEnd := 0 // body index just past the current run's last op
	// placed holds the op IDs of runs already emitted: their deps are
	// satisfied, because earlier segments and chunks always apply first.
	placed := map[string]bool{}
	flush := func() error {
		if len(run) == 0 {
			return nil
		}
		sorted, err := sortRunByDeps(run, placed, bodyIDs, runEnd)
		if err != nil {
			return err
		}
		out = append(out, sorted...)
		for _, l := range sorted {
			if l.op.ID != "" {
				placed[l.op.ID] = true
			}
		}
		run = run[:0]
		return nil
	}

	for i, op := range body {
		if IsControlKind(op.Op) {
			if err := flush(); err != nil {
				return nil, err
			}
			out = append(out, planLine{op: op, line: i + 2})
			continue
		}
		run = append(run, planLine{op: op, line: i + 2})
		runEnd = i + 1
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return out, nil
}

// sortRunByDeps topologically orders one contiguous resource-op run by the
// ops' dep lists plus the inferred parent-directory edges (addParentDirDeps),
// with Kahn's algorithm, stable: among ready ops the earliest recorded one is
// emitted first. Deps are matched against op IDs. A dep on an op applied by
// an earlier run is satisfied. A dep whose first body
// occurrence is after this run (bodyIDs first index >= runEnd) is refused —
// apply cannot reorder it across the when_* boundary in between. A dep
// recorded nowhere in this body is treated as satisfied: an earlier privilege
// chunk or invocation may have applied it, and chunk boundaries are invisible
// to a chunk-level Apply. This function cannot tell that case from a typo'd
// dep; the ValidateChunks pre-flight of the whole-plan callers
// (api.RecordPlanTo, api.ApplyChunks, remote.Delivery.ToHost, api.Apply) is
// what refuses dangling deps before anything is applied.
func sortRunByDeps(run []planLine, placed map[string]bool, bodyIDs map[string]int, runEnd int) ([]planLine, error) {
	// inRun maps an op ID to every run position carrying it (IDs repeat when
	// a diamond include records the same resource twice).
	inRun := map[string][]int{}
	for pos, l := range run {
		if l.op.ID != "" {
			inRun[l.op.ID] = append(inRun[l.op.ID], pos)
		}
	}

	indeg := make([]int, len(run))
	waiters := make([][]int, len(run)) // dep position → dependent positions
	for pos, l := range run {
		for _, dep := range l.op.Deps {
			at, inCurrent := inRun[dep]
			if !inCurrent {
				if placed[dep] {
					continue // satisfied by an earlier run
				}
				if first, inBody := bodyIDs[dep]; inBody && first >= runEnd {
					return nil, fmt.Errorf(
						"plan: op %s depends on %s which is not ordered before it; later when-block dependencies cannot be reordered before it",
						l.op.ID, dep)
				}
				// Recorded nowhere in this body: satisfied by an earlier
				// privilege chunk or invocation (chunks never reorder).
				continue
			}
			for _, p := range at {
				indeg[pos]++
				waiters[p] = append(waiters[p], pos)
			}
		}
	}
	addParentDirDeps(run, indeg, waiters)
	return kahnStable(run, indeg, waiters)
}

// addParentDirDeps adds the run's inferred parent-directory edges
// (InferParentDirDeps, pathdeps.go) to indeg and waiters, after the recorded
// deps. The inference only accepts edges that close no cycle with the
// recorded deps, so a run the recorded deps order still sorts, and a run
// whose recorded deps are cyclic is still refused as circular. Scoping it to
// one run keeps it inside one when-block body and one privilege chunk.
func addParentDirDeps(run []planLine, indeg []int, waiters [][]int) {
	ops := make([]Op, len(run))
	for pos, l := range run {
		ops[pos] = l.op
	}
	next := func(u int, visit func(v int)) {
		for _, v := range waiters[u] {
			visit(v)
		}
	}
	for _, e := range InferParentDirDeps(ops, next) {
		indeg[e.Dependent]++
		waiters[e.Dep] = append(waiters[e.Dep], e.Dependent)
	}
}

// kahnStable emits the run's ops in dependency order, breaking ties by
// recorded position: among the currently ready ops, the earliest recorded one
// always goes first. A leftover indegree at the end means the run has a
// dependency cycle, reported as a circular dependency naming one of its ops.
func kahnStable(run []planLine, indeg []int, waiters [][]int) ([]planLine, error) {
	ready := make([]int, 0, len(run))
	for pos, n := range indeg {
		if n == 0 {
			ready = append(ready, pos) // ascending: pos is appended in order
		}
	}

	sorted := make([]planLine, 0, len(run))
	for len(ready) > 0 {
		pos := ready[0]
		ready = ready[1:]
		sorted = append(sorted, run[pos])
		for _, w := range waiters[pos] {
			indeg[w]--
			if indeg[w] == 0 {
				// Keep ready ascending by recorded position (stable Kahn).
				at := sort.SearchInts(ready, w)
				ready = append(ready, 0)
				copy(ready[at+1:], ready[at:])
				ready[at] = w
			}
		}
	}
	for pos, n := range indeg {
		if n > 0 {
			return nil, fmt.Errorf("plan: circular dependency involving %s", run[pos].op.ID)
		}
	}
	return sorted, nil
}

func applyLine(ctx context.Context, op Op, facts Facts, planDir string, stack *[]bool) error {
	active := whenActive(*stack)

	switch op.Op {
	case KindWhenBegin:
		ok := false
		if active {
			var err error
			ok, err = evalAll(op.All, facts)
			if err != nil {
				return err
			}
			// checkRequirements already refused this before any mutation
			// (requirement scopes are host-fact only, so the outcome cannot
			// change mid-apply); this is a defensive second check.
			if !ok && op.Require != "" {
				return requirementError(op, facts)
			}
		}
		*stack = append(*stack, active && ok)
		return nil

	case KindWhenEnd:
		if len(*stack) == 0 {
			return fmt.Errorf("when_end without matching when_begin")
		}
		*stack = (*stack)[:len(*stack)-1]
		return nil

	case KindPlan:
		return fmt.Errorf("duplicate plan header")
	}

	if !active {
		return nil
	}
	return applyActiveWithFacts(ctx, op, planDir, facts)
}

func whenActive(stack []bool) bool {
	if len(stack) == 0 {
		return true
	}
	return stack[len(stack)-1]
}

// applyActive dispatches an active (non-control) op to its resource kind's
// registered plan.Handler (see handler.go). Every resource kind registers
// one from its own package's init() — see docs/design/plan.md, "Adding a resource
// kind" — so this package needs no resource/<kind> imports: it only knows
// the Handler interface, never a concrete resource kind. (plan does import
// the kind-neutral resource core and resource/options, e.g. for the apply
// report and PathOptions/GuardOptions below; see Handler in
// handler.go for the layering.)
func applyActive(op Op, planDir string) error {
	return applyActiveWithFacts(context.Background(), op, planDir, Facts{})
}

// applyActiveWithFacts builds op's ApplyContext and dispatches to its
// handler. Runners comes from ctx (internal/runners.FromContext): nil in
// every real apply, or the *runners.Set a test attached to ctx via
// internal/runners.WithSet before calling ApplyWithContext, scoped to this
// one call only.
//
// PlanDir is planDir, except for an op whose blob is a sealed sticky-dir
// ref an elevated push chunk decrypted into its private run dir
// (internal/cli, task 0g2): internal/sealeddir.Resolve maps exactly those
// refs to that private directory, so they are never read from the login
// user's sticky dir, while the chunk's other refs still are. Without such
// an override on ctx, Resolve returns planDir unchanged.
func applyActiveWithFacts(ctx context.Context, op Op, planDir string, facts Facts) error {
	if h, ok := HandlerFor(op.Op); ok {
		dir := sealeddir.Resolve(ctx, op.Blob, planDir)
		return h.Apply(op, ApplyContext{PlanDir: dir, Facts: facts, Runners: runners.FromContext(ctx)})
	}
	return fmt.Errorf("unknown op %q", op.Op)
}

// PathOptions converts what every op with a destination path shares (mode,
// owner, group, if_exists) into options. An omitted field adds none: it must
// leave the apply-side defaults alone instead of forcing WithOwner(""). The
// handlers of all these kinds (file, dir, sync_dir, ensure_dir, ensure_file)
// use it, so the "empty means unset" rule cannot drift between them.
func PathOptions(op Op) ([]opt.FileDirOption, error) {
	var opts []opt.FileDirOption
	if op.Mode != "" {
		mode, err := ParseMode(op.Mode)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op.Op, err)
		}
		opts = append(opts, opt.WithMode(mode))
	}
	if op.Owner != "" {
		opts = append(opts, opt.WithOwner(op.Owner))
	}
	if op.Group != "" {
		opts = append(opts, opt.WithGroup(op.Group))
	}
	if op.IfExists {
		opts = append(opts, opt.IfExists)
	}
	return opts, nil
}

// GuardOptions converts a recorded Guard into the single Unless or OnlyIf
// option a command resource expects, selected by unless. It is the plan-wire
// counterpart of resource/cmd's own guard option builders, exported so
// resource/cmd's plan.Handler.Apply (the only current caller) does not
// duplicate the field mapping.
func GuardOptions(g *Guard, unless bool) []opt.CommandOption {
	gopts := GuardExpectations(g)
	if unless {
		return []opt.CommandOption{opt.Unless(g.Bin, append([]string(nil), g.Args...), gopts...)}
	}
	return []opt.CommandOption{opt.OnlyIf(g.Bin, append([]string(nil), g.Args...), gopts...)}
}

// GuardExpectations converts what a recorded Guard expects of its probe into
// options. An empty expect_stdout alone means any output: only a schema 33
// plan can say that it wants none (StdoutEmpty).
func GuardExpectations(g *Guard) []opt.GuardOption {
	var expect []opt.GuardOption
	switch {
	case g.StdoutEmpty:
		expect = append(expect, opt.ExpectNoStdout())
	case g.StdoutLine:
		expect = append(expect, opt.ExpectStdoutLine(g.ExpectStdout))
	case g.StdoutFields:
		expect = append(expect, opt.ExpectStdoutFields(g.ExpectStdout))
	case g.ExpectStdout != "":
		expect = append(expect, opt.ExpectStdout(g.ExpectStdout))
	}
	if g.ExpectExit != nil {
		expect = append(expect, opt.ExpectExit(*g.ExpectExit))
	}
	return expect
}

// GuardFromDraft converts a package-neutral guard draft to its wire form.
func GuardFromDraft(d *resource.PlanGuardDraft) *Guard {
	if d == nil {
		return nil
	}
	g := &Guard{
		Bin:          d.Bin,
		Args:         slices.Clone(d.Args),
		ExpectStdout: d.ExpectStdout,
		StdoutFields: d.StdoutFields,
		StdoutLine:   d.StdoutLine,
		StdoutEmpty:  d.StdoutEmpty,
	}
	if d.ExpectExit != nil {
		exit := *d.ExpectExit
		g.ExpectExit = &exit
	}
	return g
}

// EvalPredicates reports whether every predicate of preds holds for facts,
// with exactly the semantics a when_begin op's All list has at apply time
// (an empty list holds). It lets a controller ask the question a destination
// will answer — api uses it to mark -list rows whose serializable task guard
// does not hold on this host and, for a local Run, to resolve aggregate
// membership at record time — without a second, drifting copy of the fact
// matching rules. An unknown fact or an unreadable path_exists path is an
// error, as it is at apply time.
func EvalPredicates(preds []Predicate, facts Facts) (bool, error) {
	return evalAll(preds, facts)
}

func evalAll(preds []Predicate, facts Facts) (bool, error) {
	for _, p := range preds {
		ok, err := evalPredicate(p, facts)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func evalPredicate(p Predicate, facts Facts) (bool, error) {
	if p.Not {
		if err := validateNegatedOS(p); err != nil {
			return false, err
		}
		if err := platform.Check(facts.GOOS); err != nil {
			return false, fmt.Errorf("negated OS destination fact: %w", err)
		}
		return !matchesEqOrIn(facts.GOOS, p.Eq, p.In), nil
	}
	switch {
	case p.PathExists != "":
		path, err := ExpandPath(p.PathExists)
		if err != nil {
			return false, err
		}
		return pathExists(path)
	case p.Fact != "":
		return evalFact(p.Fact, p.Eq, p.In, facts)
	default:
		return false, fmt.Errorf("empty predicate")
	}
}

func evalFact(name, eq string, in []string, facts Facts) (bool, error) {
	switch name {
	case "goos":
		return matchesEqOrIn(facts.GOOS, eq, in), nil
	case "profile":
		return matchesEqOrIn(facts.Profile, eq, in), nil
	case "hostname_contains":
		return matchesContainsOrIn(facts.Hostname, eq, in), nil
	default:
		return false, fmt.Errorf("unknown fact %q", name)
	}
}

// matchesEqOrIn reports whether value equals eq, or — when in is non-empty —
// equals any entry of in. In takes precedence over Eq (WhenProfile's
// multi-profile OR lowers to In only, leaving Eq empty).
func matchesEqOrIn(value, eq string, in []string) bool {
	if len(in) > 0 {
		for _, want := range in {
			if value == want {
				return true
			}
		}
		return false
	}
	return value == eq
}

// matchesContainsOrIn reports whether hostname contains eq (case
// insensitive), or — when in is non-empty — contains any entry of in.
func matchesContainsOrIn(hostname, eq string, in []string) bool {
	host := strings.ToLower(hostname)
	if len(in) > 0 {
		for _, want := range in {
			if strings.Contains(host, strings.ToLower(want)) {
				return true
			}
		}
		return false
	}
	return strings.Contains(host, strings.ToLower(eq))
}

func pathExists(path string) (bool, error) {
	if path == "" {
		return false, fmt.Errorf("path_exists: empty path")
	}
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}
