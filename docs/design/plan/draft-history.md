# Handler registration and draft payload history

[Back to plan and apply](../plan.md#adding-a-resource-kind-checklist) ·
[Current resource checklist](checklist.md)

These notes describe the code at each stage of the migration. Later
changes superseded the intermediate designs and field lists.

## From switches to handlers

Adding a systemd timer touched 19 files. Copying fields by hand between
drafts, ops and apply functions had already lost `IsLatest` (m5) and
`.tmpl` rendering (g5). Task j5 introduced `plan.Handler` with `ToOp`
and `Apply`. Package, cron and service used that registry first, with
switches for the kinds still waiting to move. Task i5 finished the
migration and removed both fallback switches. Neither change altered
the wire format.

Moving dispatch into the resource packages kept `plan` independent of
backends. `TestPlanImportsOnlyResourceCore` guards that boundary.
`TestPlanKindFitness` and `TestApplyActiveKnowsEveryResourceKind` check
registration and dispatch. The option tests compare `Ensure` with an
apply after a plan round trip to catch a field lost in translation.

## The PlanDraft/Op split

Task w62 separated kind-specific draft data from the common fields.
Each kind could now implement `resource.DraftPayload` in its own package
and clone its own mutable data. For example, `Command` stayed on
`resource.PlanDraft` because cron and systemd timers shared the same
meaning. The split left the versioned JSONL representation untouched.
Keeping JSON flat while giving `plan.Op` its own typed payload was the
[next stage](wire-history.md).

The controller still needed access to source paths. Small interfaces
on draft payloads made this possible without bringing the backend into
the core. Task 0e2 showed why checking that a payload implements an
interface alone was unsafe. A different kind with a matching method
could package controller files by accident. The packager and test
helper now check the kind before the type assertion, and
`TestSourcePayloadFitness` pins the set of permitted payload types.
