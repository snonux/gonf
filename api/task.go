package api

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"git.buetow.org/gonf/internal/declerr"
	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
)

// TaskInfo is an activated task's name and description for listing.
type TaskInfo struct {
	Name        string
	Description string
	// AliasOf is the target task name when Name was registered with Alias,
	// and empty for ordinary tasks and aggregates.
	AliasOf string
	// DestinationGuard is non-empty for a destination-guarded task: its
	// serializable When* guard (for an alias, its target's) does not hold
	// for the facts the registry was activated with, e.g.
	// "hostname_contains=rocky". Such a task is still listed and still
	// joins pattern aggregates; its ops are recorded inside a when_begin
	// that each destination evaluates, so it applies only where the guard
	// holds (task 8h2). Empty when the task has no serializable guard or
	// the guard holds here.
	DestinationGuard string
}

// task is one activated entry of the public task map. Aliases are activated
// too (they are public names) but carry no body: aliasOf names the task they
// record instead.
type task struct {
	name        string
	description string
	fn          func()
	aliasOf     string
	// destinationGuard is the rendered serializable guard when it does not
	// hold for the activation facts (see TaskInfo.DestinationGuard).
	destinationGuard string
}

type taskCandidate struct {
	name        string
	description string
	fn          func()
	// planWhen is the AND list of serializable guards (WhenLinux,
	// WhenProfile, WhenHostnameContains). They travel in the plan as a
	// when_begin around the task's ops and are evaluated per destination, so
	// they never decide activation (task 8h2): a task whose guard does not
	// hold on the controller is still listed and still a pattern member. On
	// the controller they only mark the -list row (unmetGuard) and, for a
	// local Run, resolve aggregate membership at record time
	// (skippedOnLocalDestination).
	planWhen []plan.Predicate
	// opaque holds the controller-only predicates, those with no
	// serializable form: a custom When(func), a RegisterMethods WhenX
	// companion, and a WhenProfile() without profiles. They alone decide
	// activation, and recording refuses a task whose opaque predicates fail
	// on the controller (planWhenForCandidate).
	opaque []func(Facts) bool
	// privileged tags recorded ops with elevate=true for split apply.
	privileged bool
	// cluster is the inventory cluster name for ClusterHosts() (WithCluster).
	cluster string
	// operational marks an explicit operational action (Operational) that
	// pattern aggregates must never pick up automatically.
	operational bool
	// aliasOf is set only for Alias registrations: the candidate has no fn
	// and records the named target task instead (see resolveAlias).
	aliasOf string
	// aggregate is set for Aggregate and AggregateTasks registrations; their
	// bodies share the aggregate dedupe scope (enterAggregateScope).
	aggregate bool
	// members is AggregateTasks' explicit member list (nil for a pattern
	// Aggregate), used by the registration checks and containsOperational.
	members []string
	// needs lists the task names given to Needs, as written; needsPrefix is
	// the RegisterMethods WithPrefix they are resolved relative to first
	// (resolveNeedName). Both are resolved at record time, since a needed
	// task may be registered after its dependent.
	needs       []string
	needsPrefix string
}

// TaskOption configures a deferred task candidate.
type TaskOption func(*taskCandidate)

// nilOptionIndex returns the 1-based position of the first nil TaskOption
// in opts, or 0 when there is none. Applying a nil option would panic, so
// every path that collects options (Task, RegisterMethods' group options
// and its companions) refuses one with a declaration error naming it.
func nilOptionIndex(opts []TaskOption) int {
	for i, o := range opts {
		if o == nil {
			return i + 1
		}
	}
	return 0
}

// TaskOptions is a list of task options; an alias for []TaskOption so
// signatures read concisely (e.g. OptsHelix() TaskOptions in the
// RegisterMethods companion convention). Being an alias, it is the
// identical type — []TaskOption remains fully interchangeable everywhere.
type TaskOptions = []TaskOption

// candidates/tasks/activated are deliberately package-level global state,
// unlike the exec/network runner seams in internal/remote (SSHRunner,
// SCPRunner, GoBuildRunner, Pusher's fields): this is the DSL task registry
// a user's gonf config populates by calling api.Task(...) (and friends) at
// plain top-level init-time, before any controller/CLI wiring exists to
// inject a struct into. There is exactly one task registry per process, by
// design — a gonf config IS the process's task set, the same way inventory's
// hosts/clusters/fleets registry (internal/inventory) is process-wide — and
// every read/write already goes through the tasksMu mutex below, so
// concurrent registration/activation and lookup are safe. This is not an
// oversight left over from the runner-seam refactor; it is the intentional
// DSL/config half of the codebase, left alone on purpose (see task p5's
// annotations).
var (
	tasksMu    sync.Mutex
	candidates []taskCandidate
	// candidateIndex maps a queued candidate's name to its position in
	// candidates: Needs resolution, aggregates and task recording look
	// candidates up by name, repeatedly for every registered task.
	candidateIndex = map[string]int{}
	tasks          = map[string]task{}
	activated      bool
)

// Privileged marks the task so recorded plan ops get elevate=true.
// Controllers split apply into a sudo/doas gonf invocation for those ops.
func Privileged() TaskOption {
	return func(c *taskCandidate) { c.privileged = true }
}

// Unprivileged clears Privileged: the task's ops record without elevation.
// It is the per-method opt-out for a struct whose default is privileged
// (RequiresRoot or Privileged() in Opts()), because an OptsX companion adds
// to the struct default instead of replacing it:
//
//	func (Unattended) OptsSmoke() TaskOptions { return TaskOptions{Unprivileged()} }
//
// Options apply in order, so Unprivileged wins over an earlier Privileged
// and loses to a later one.
func Unprivileged() TaskOption {
	return func(c *taskCandidate) { c.privileged = false }
}

// WithTaskCluster associates an inventory fleet with this task so ClusterHosts()
// returns that fleet's hosts while the body runs. Prefer RegisterMethods'
// WithCluster so every method on a struct shares one fleet.
func WithTaskCluster(name string) TaskOption {
	return func(c *taskCandidate) { c.cluster = name }
}

// Operational marks the task as an explicit operational action — for example
// requesting certificates, a one-shot invocation, or a diagnostic — rather
// than part of converging a host's configuration. A pattern Aggregate never
// includes an operational task, an Alias of one, or an AggregateTasks that
// (transitively) lists one, so a broad pattern such as "^frontends_" cannot
// pick such an action up by name. The check covers registrations only: task
// bodies are Go code and are not inspected, so an ordinary task whose body
// calls Run("op") still records op wherever that task is recorded, pattern
// aggregates included — do not wrap an operational action in a plain task
// that a setup pattern matches. The task stays callable by its own name, and
// AggregateTasks may still list it: explicit membership is a deliberate
// decision, not an accident of naming.
func Operational() TaskOption {
	return func(c *taskCandidate) { c.operational = true }
}

// When skips activating the task unless pred(facts) is true on the
// controller. A custom predicate is opaque: it cannot travel in a plan, so it
// is the one kind of When* option evaluated on the controller — it decides
// whether the task is listed (-list, Tasks, Matching), whether pattern
// aggregates pick it up, and whether it may be recorded at all (naming it
// while the predicate fails is a record error). Prefer WhenLinux,
// WhenProfile, or WhenHostnameContains, which are evaluated on each
// destination instead. A When(func) combined with a serializable guard still
// ships that guard — the opaque predicate is only an extra controller-side
// filter, it never suppresses the serializable one (the serializable guard
// is not evaluated on the controller: task 8h2). A task whose When is opaque
// ONLY (no serializable guard at all) records fine for local Run/gonf plan,
// but PushTo/PushClusterRun/PushFleetRun refuse it: shipping such a plan
// would silently drop the guard and apply the task unconditionally on the
// destination.
func When(pred func(Facts) bool) TaskOption {
	return func(c *taskCandidate) {
		if pred != nil {
			c.opaque = append(c.opaque, pred)
		}
	}
}

// WhenProfile guards the task with Facts.Profile being one of profiles,
// evaluated on each destination like WhenOS. A single profile lowers to
// a plan fact predicate with Eq; multiple profiles lower to the same
// predicate with In (OR-of-values) — both forms are fully serializable. With
// no profiles at all nothing can match and nothing can be lowered, so the
// option becomes an opaque controller-side predicate that never holds: the
// task is never activated, and naming it fails the record instead of
// applying it unguarded.
func WhenProfile(profiles ...string) TaskOption {
	return func(c *taskCandidate) {
		if len(profiles) == 0 {
			c.opaque = append(c.opaque, ProfileIs())
			return
		}
		c.planWhen = append(c.planWhen, factPredicate("profile", profiles))
	}
}

// WhenHostnameContains guards the task with Facts.Hostname containing substr
// (case insensitive), evaluated on each destination like WhenLinux.
//
// An empty or whitespace-only substr is a declaration error: every hostname
// contains "", so it would silently turn the guard into match-all (task 8b).
// The task then gets a controller-side predicate that never holds, like
// WhenOS, so it is never activated rather than applied unguarded.
func WhenHostnameContains(substr string) TaskOption {
	return hostnameGuard("WhenHostnameContains", []string{substr})
}

// WhenHostnameIn guards a task to the destinations whose hostname contains
// any of hosts (case insensitive), the multi-host WhenHostnameContains: a
// task of an OnCluster struct that applies to only part of the cluster
// narrows with it in its WhenX companion instead of wrapping its body:
//
//	func (Carp) WhenFailback() TaskOption { return WhenHostnameIn("f0") }
//	func (Carp) WhenScript() TaskOption   { return WhenHostnameIn("f0", "f1") }
//
// It records the same predicate OnCluster does (Eq for one host, In for
// several), travels in the plan and is evaluated on each destination. It
// adds to OnCluster's guard, so the task applies where both hold. No hosts,
// or any empty or whitespace-only entry (e.g. an unset config value), is a
// declaration error, handled like WhenHostnameContains("") (task 8b).
func WhenHostnameIn(hosts ...string) TaskOption {
	return hostnameGuard("WhenHostnameIn", hosts)
}

// hostnameGuard lowers "hostname contains any of hosts" to one
// hostname_contains predicate (factPredicate: Eq for one entry, In for
// several). hosts is checked when the option is BUILT, so a declaration
// error points at the recipe line that wrote the guard (a Task call or a
// WhenX/OptsX companion) rather than at the RegisterMethods call that
// later applies it. A refused list then applies as a never-holding opaque
// predicate instead of the match-all guard a blank fragment would lower
// to, so the task stays inert even once the error is cleared.
func hostnameGuard(fn string, hosts []string) TaskOption {
	if err := checkHostnameFragments(fn, hosts); err != nil {
		declerr.Report(err)
		return func(c *taskCandidate) {
			c.opaque = append(c.opaque, func(Facts) bool { return false })
		}
	}
	hosts = slices.Clone(hosts) // the caller may reuse its slice
	return func(c *taskCandidate) {
		c.planWhen = append(c.planWhen, factPredicate("hostname_contains", hosts))
	}
}

// checkHostnameFragments refuses an empty list and any blank entry
// (checkBlankHostnameFragments): an option-level guard with no hosts would
// otherwise lower to the same match-all predicate.
func checkHostnameFragments(fn string, hosts []string) error {
	if len(hosts) == 0 {
		return fmt.Errorf("%s: no hosts", fn)
	}
	return checkBlankHostnameFragments(fn, hosts)
}

// checkBlankHostnameFragments refuses any empty or whitespace-only entry:
// the destination matches with strings.Contains, which is true for "" on
// every host, so a blank fragment would guard nothing (inventory's
// WithHostnameMatch refuses one for the same reason). It is shared by the
// option-level guards (hostnameGuard) and the body-level WhenHostname, so
// both refuse the same spellings with the same message.
func checkBlankHostnameFragments(fn string, hosts []string) error {
	for i, h := range hosts {
		if strings.TrimSpace(h) == "" {
			return fmt.Errorf("%s: hostname fragment %d (%q) must not be empty or whitespace-only: it would match every host", fn, i+1, h)
		}
	}
	return nil
}

// Task queues a named unit of work for activation. Call from init() or
// RegisterMethods. An empty name, a nil fn, a nil option or a duplicate
// name — tasks, aggregates and aliases share one namespace — is
// registration-time misuse, always a recipe bug: it is reported as a
// declaration error (internal/declerr), the task is not queued, and
// RecordPlan, Run, Apply and the CLI refuse to run with the error; so is a
// bad Needs list (checkNeeds).
// Activation (filtering by the opaque When predicates only) happens in
// Activate / CLI / Run.
func Task(name, description string, fn func(), opts ...TaskOption) {
	if name == "" {
		declerr.Reportf("Task: name must not be empty")
		return
	}
	if fn == nil {
		declerr.Reportf("Task %q: fn must not be nil", name)
		return
	}

	if i := nilOptionIndex(opts); i != 0 {
		// Refuse the whole task rather than skip the option: a nil option
		// may stand for a guard or Privileged() the recipe failed to build,
		// and running the task without it could widen where or how it runs.
		declerr.Reportf("Task %q: option %d is a nil TaskOption", name, i)
		return
	}

	c := taskCandidate{name: name, description: description, fn: fn}
	for _, o := range opts {
		o(&c)
	}
	if err := checkNeeds(c); err != nil {
		declerr.Report(err)
		return
	}
	if c.cluster != "" {
		clusterName := c.cluster
		inner := c.fn
		c.fn = func() {
			pushTaskCluster(clusterName)
			defer popTaskCluster()
			inner()
		}
	}
	queueCandidate(c)
}

// queueCandidate appends c to the candidate list after the duplicate-name
// check shared by Task and Alias, and marks the registry for re-activation. A
// duplicate is reported as a declaration error and not queued, so the first
// registration keeps the name.
func queueCandidate(c taskCandidate) {
	tasksMu.Lock()
	defer tasksMu.Unlock()

	if _, queued := candidateIndex[c.name]; queued {
		declerr.Reportf("Task %q already queued", c.name)
		return
	}
	if activated {
		if _, exists := tasks[c.name]; exists {
			declerr.Reportf("Task %q already registered", c.name)
			return
		}
	}
	candidateIndex[c.name] = len(candidates)
	candidates = append(candidates, c)
	activated = false // new candidates require re-activation
}

// Activate commits queued candidates whose opaque When predicates pass for
// facts. Serializable guards (WhenLinux, WhenProfile, WhenHostnameContains)
// do not filter: they are evaluated per destination, and facts only decide
// which activated tasks are marked destination-guarded
// (TaskInfo.DestinationGuard). It is safe to call multiple times; each call
// rebuilds the active task map from the full candidate list.
func Activate(facts Facts) {
	tasksMu.Lock()
	defer tasksMu.Unlock()
	activateLocked(facts)
}

// Matching returns activated task names matching pattern (sorted),
// destination-guarded tasks included (see Activate). An invalid
// pattern is recipe misuse: it is reported as a declaration error
// (internal/declerr) and Matching returns nil.
func Matching(pattern string) []string {
	ensureActivated()

	re, err := regexp.Compile(pattern)
	if err != nil {
		declerr.Reportf("Matching: invalid pattern %q: %w", pattern, err)
		return nil
	}

	tasksMu.Lock()
	defer tasksMu.Unlock()

	names := make([]string, 0)
	for name := range tasks {
		if re.MatchString(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// Tasks returns all activated tasks sorted by name, destination-guarded ones
// included and marked (TaskInfo.DestinationGuard).
func Tasks() []TaskInfo {
	ensureActivated()

	tasksMu.Lock()
	defer tasksMu.Unlock()

	out := make([]TaskInfo, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, TaskInfo{Name: t.name, Description: t.description, AliasOf: t.aliasOf,
			DestinationGuard: t.destinationGuard})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Run records the named tasks into a plan and applies it locally in one shot.
// This is the same engine as remote plan→JSONL→apply; local just skips shipping.
//
// Nested Run while a RecordPlan session is active (a task body that runs
// other tasks) only appends child task ops into the current plan — it does
// not apply mid-flight. A nested failure (unknown task, a child's record
// error, a cycle) is returned AND fails the enclosing record, so ignoring the
// returned error (`_ = Run("x")`) cannot silently drop the child's ops. To
// expose a task under a second public name, prefer Alias over a body that
// only calls Run: aggregates then record the target once.
//
// Run itself is not context-aware (equivalent to RunContext(context.Background(),
// ...)): task bodies call Run directly (e.g. a task that fans out to other
// tasks), so its signature is kept exactly as-is for API stability. The CLI
// entry point uses RunContext instead so SIGINT/SIGTERM can cancel an
// in-flight elevated re-exec; see ApplyChunks/ApplyChunksContext's doc
// comment for the same tradeoff one layer down.
func Run(names ...string) error {
	return RunContext(context.Background(), names...)
}

// RunContext is Run bounded/cancelable by ctx.
func RunContext(ctx context.Context, names ...string) error {
	if len(names) == 0 {
		return fmt.Errorf("Run: no tasks specified")
	}

	if plan.Recording() || resource.PlanDraftRecording() {
		// Nested session: bodies append into the current plan. Packaging
		// failures are shared through recordingPackErr, so the nested Run
		// surfaces the real error (not a misleading secondary one), and
		// recordNestedRun stashes any other failure for the enclosing body.
		return recordNestedRun(names)
	}

	planDir, removePlanDir, err := tempPlanDir("gonf-plan-*")
	if err != nil {
		return fmt.Errorf("Run: temp plan dir: %w", err)
	}
	defer removePlanDir()

	// Record straight into the private temp dir (no RecordPlan staging): the
	// directory is removed on return whether the record succeeds or not (DSL
	// misuse in a task body is a returned record error, not a process exit),
	// so nothing survives a refusal and staging would only copy large blobs
	// twice.
	// The plan applies on this machine, so ForHosts only resolves the hosts
	// whose destination guard this hostname satisfies (localHostSelection),
	// and aggregates resolve their members' serializable guards against this
	// host's facts, the ones the apply below evaluates when_begin with
	// (setLocalDestination; see api/destination_guard.go for why).
	defer setLocalDestination(DetectFacts())()
	ops, err := recordPlanForHosts(localHostSelection(), "local", plan.NewStore(planDir), names...)
	if err != nil {
		return err
	}
	// The record already ran the dependency/change-gate pre-flight; the one in
	// ApplyChunksContext repeats it on purpose (see validateRecordedPlan) and
	// cannot fail here because both run the same plan.ValidateChunks.
	return ApplyChunksContext(ctx, ops, planDir, processPrivilege)
}

// ResetTasks clears candidates and activated tasks. It is part of the
// canonical api.ResetForTest seam, which also resets the profile override
// (SetProfileOverride), the plan recording session, and the resource
// package state; ResetTasks itself only owns the task registry.
func ResetTasks() {
	tasksMu.Lock()
	defer tasksMu.Unlock()
	candidates = nil
	candidateIndex = map[string]int{}
	tasks = map[string]task{}
	activated = false
	resetTaskCluster()
	resetMethodTasks()
}

// activateLocked rebuilds the active task map. Real tasks are activated by
// their own opaque When predicates only; a serializable guard never hides a
// task (it travels to the destination as a when_begin, task 8h2) and only
// sets the task's destinationGuard mark when it does not hold for facts. An
// alias has no conditions of its own: it is active exactly when its target
// is an active real task, and carries the target's mark, so -list and
// Matching never offer an alias that could not record. A broken alias
// (unknown target, or an alias of an alias) is therefore absent from the
// list, and naming it explicitly fails the record with the reason
// (resolveAlias).
func activateLocked(facts Facts) {
	tasks = map[string]task{}
	var aliases []taskCandidate
	for _, c := range candidates {
		if c.aliasOf != "" {
			aliases = append(aliases, c)
			continue
		}
		if !whenPasses(c.opaque, facts) {
			continue
		}
		tasks[c.name] = task{name: c.name, description: c.description, fn: c.fn,
			destinationGuard: unmetGuard(c.planWhen, facts)}
	}
	// Aliases go in only after every real task so registration order does
	// not matter. They are inserted as this loop runs, so the aliasOf check
	// is what keeps an alias of an (earlier) alias from being activated.
	for _, c := range aliases {
		target, ok := tasks[c.aliasOf]
		if !ok || target.aliasOf != "" {
			continue
		}
		tasks[c.name] = task{name: c.name, description: c.description, aliasOf: c.aliasOf,
			destinationGuard: target.destinationGuard}
	}
	activated = true
}

// whenPasses reports whether every controller-side (opaque) predicate holds
// for facts.
func whenPasses(preds []func(Facts) bool, facts Facts) bool {
	for _, p := range preds {
		if !p(facts) {
			return false
		}
	}
	return true
}

// hasOpaqueWhen reports whether c carries a controller-only predicate (see
// taskCandidate.opaque).
func (c taskCandidate) hasOpaqueWhen() bool { return len(c.opaque) > 0 }

func ensureActivated() {
	tasksMu.Lock()
	defer tasksMu.Unlock()
	if !activated {
		activateLocked(DetectFacts())
	}
}

func findCandidate(name string) (taskCandidate, bool) {
	tasksMu.Lock()
	defer tasksMu.Unlock()
	i, ok := candidateIndex[name]
	if !ok {
		return taskCandidate{}, false
	}
	return candidates[i], true
}
