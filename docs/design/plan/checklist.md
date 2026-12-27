# Adding a resource kind

[Back to plan and apply](../plan.md#adding-a-resource-kind-checklist)

Follow [the resource conventions](../../../AGENTS.md) and use
[cron's handler](../../../resource/cron/planwire.go) as a working example.
Both recording and applying use `plan.HandlerFor`. An unregistered kind
fails. Keep the resource backend out of `plan` and the wire codec out of the
`resource` core. Use `package plan_test` for tests that import a backend.

1. **Kind and version.** Add `KindX` and its `allKinds` entry in
   [types.go](../../../plan/types.go). For a new wire kind or intent an older
   destination cannot honor, update `CurrentVersion`, `supportedVersions`
   and [`opVersion`](../../../plan/sensitive.go) so only plans needing the
   feature require that schema. Keep older plans working with
   `ctx.Predates(version)` when existing semantics change. Test the header
   gate and golden JSONL fixtures.
2. **Registration.** Implement the options and their capability interfaces.
   Pass dependency IDs to `resource.Register` and call
   `resource.RecordPlanDraft` only when registration succeeds. Set the
   draft's kind, ID, sorted dependencies, and applicable flags
   such as `Absent` and `Sensitive`. Keep `Ensure` free of registration.
3. **Draft payload.** Put fields exclusive to the kind on its resource
   package's payload. Deep-copy mutable data in `Clone() resource.DraftPayload`
   and extend [`payloadCases`](../../../resource/payload_clone_test.go).
   Keep fields with identical meaning across kinds on the common draft.
   For controller sources, check `d.Kind` before asserting a source interface
   in both [the packager](../../../api/packager.go) and `internal/testapply`.
   Extend `TestSourcePayloadFitness` alongside any change to that set.
4. **Wire payload.** Use [`OpPayloadExamples()`](../../../plan/op_payload.go)
   for the current kind-to-payload mapping. For kind-specific fields, add
   the payload type, `applyToWire`, a `payloadConstructors` entry and an
   example. Keep shared fields on `Op`. Append new JSON fields to
   [`wireOp`](../../../plan/wire.go), preserving field order and matching
   JSON tags. Classify string fields in
   [`opFieldClasses`](../../../api/secret_fields.go) for secret detection
   and redaction.
5. **Handler.** Register a [`plan.Handler`](../../../plan/handler.go) in
   the resource package's `planwire.go` via `plan.RegisterHandler` in
   `init`. In `ToOp`, copy every slice, map and pointer from the draft
   without aliasing. The packager adds task and draft context to errors.
   In `Apply`, read the payload with `plan.PayloadOf`, validate before
   mutation and delegate to the resource's ensure path. Reuse shared
   option decoders and `ctx.Runners` where applicable. Follow the
   [change announcement rules](../change-gates.md#what-a-resource-kind-has-to-do)
   and restore [SELinux labels](../file-dir-link.md#selinux-labels) on creation.
6. **Proof and documentation.** Add a
   [`kindFitnessTable` fixture](../../../api/plan_fitness_test.go), compare
   each option on direct and recorded applies in
   [the option tests](../../../api/plan_option_fitness_test.go), and cover
   lowering, failed inputs, dry runs and real apply effects. Run the
   affected packages including `api` and `plan`. Update the
   [reference](../../reference.md), affected tutorial chapters, changelog,
   plan tables and schema notes. See the
   [release checklist](../README.md#release-checklist).

For a quick check of registration, package boundaries, copying and JSON
tags, run this from the repository root.

```sh
go test ./api ./plan -run '^(TestPlanKindFitness|TestPlanImportsOnlyResourceCore|TestHandlersToOpDoNotAliasDraft|TestWirePayloadTagsMatch)$'
```
