# Wire payload history

[Back to plan and apply](../plan.md#adding-a-resource-kind-checklist) ·
[Current resource checklist](checklist.md)

These notes describe the code at each stage of the migration. Later
changes superseded the intermediate designs and field lists.

## Keeping JSONL flat

**Layer 2 (task yd2): `plan.Op` itself, first slice.** The design set aside
by [w62](draft-history.md#the-plandraftop-split) turned out simpler than "a draft/wire pair sharing one payload TYPE":
`Op` keeps its own custom `MarshalJSON`/`UnmarshalJSON`, but they merge
into (and split out of) a private, unexported mirror struct, `wireOp`
(`plan/wire.go`) — an exact, frozen copy of Op's OLD flat field list, same
declaration order, same json tags. `MarshalJSON` builds a `wireOp` from
Op's core fields plus `op.Payload.applyToWire`, normalizes it (the same
trimming `plan/codec.go`'s old `normalizeOp` did, moved and renamed
`normalizeWire`, since it now runs once on the merged shape instead of on
Op directly) and marshals THAT; `UnmarshalJSON` is the mirror: one
`json.Unmarshal` into `wireOp` reaches every field exactly as it always
did, then `fromWire` splits it into Op's core fields plus a concrete
`OpPayload` built by `payloadFromWire`. Because `encoding/json.Marshal`
always emits a struct's fields in declaration order, keeping `wireOp`'s
order frozen (append-only, like `Op`'s own pre-split history) makes
byte-for-byte wire stability a property of the type instead of something a
runtime merge step has to get right — no map-based merging, no key-order
risk. `TestGoldenDecodeReencode` (plan/golden_test.go) already did a
literal `bytes.Equal` between a golden fixture and its decode-then-reencode
output, and `TestOpJSONTagsMatchPlanExamples` (plan/types_test.go) already
pinned literal encoded bytes per example op — both caught nothing broken
here, confirming the mirror-struct approach honors them by construction
rather than by luck.

Every concrete `OpPayload` (`CronPayload`, `SystemdTimerPayload`,
`UserPayload`, `plan/op_payload.go`) is declared IN the `plan` package
itself, unlike a `resource.DraftPayload` — decode happens inside `plan`,
which must never import a `resource/<kind>` package (see [handler registration](draft-history.md#from-switches-to-handlers)), so `plan` cannot ask a resource package to build one. `applyToWire`
is the interface's one, unexported method, so only a type declared in
`plan` can implement `OpPayload` — the same closed-set discipline
`TestSourcePayloadFitness` already enforces for `resource.DraftPayload`'s
marker interfaces.

One gotcha this slice hit, worth recording so a later kind's migration
doesn't rediscover it: `api`'s secret-scan reflection walker
(`walkOpStrings`/`opFieldClasses`, api/secret_fields.go) reflects directly
over `plan.Op`'s Go struct, by JSON tag, to classify and (for redaction)
rewrite every string-bearing field. Adding `Op.Payload` without teaching
that walker about it would have been a silent regression, not a compile
error: `Payload`'s `json:"-"` tag makes the walker's normal per-field loop
skip it outright, so every cron/systemd_timer-exclusive field (a cron
job's schedule and environment included) would have stopped being scanned
for secrets and stopped being redacted from a preview — exactly the "a
kind silently missing a checklist step" class of bug task 0e2's marker-
interface gate was written to catch, just in a different mechanism.
`walkStruct` now special-cases the `Payload` field by name (it cannot
type-match `plan.OpPayload`: the interface's one method is unexported, so
`api` cannot even spell it) and descends into its concrete value at the
SAME path its fields had on the wire before the split — not nested under a
"Payload" segment `opFieldClasses` knows nothing about. A second, sharper
gotcha followed: `reflect.Value.Elem()` on an interface field yields the
DYNAMIC value as an unaddressable copy, so the walker's redaction path
(which rewrites a string in place via `SetString`) panicked
(`TestRedactedPreviewWithholdsExplicitPayloads`) until the special case
copies the payload to an addressable local, walks that, and writes the
(possibly rewritten) copy back into the interface field. Both gotchas were
caught by the existing fitness/regression tests immediately, not discovered
later — `TestOpFieldClassesAreExhaustive` now also runs one pass per
`plan.OpPayloadExamples()` entry (Op.Payload is polymorphic: one Op value
holds at most one concrete payload, so a single fill-and-walk pass can no
longer reach every kind's exclusive fields at once), and a new
`TestWirePayloadTagsMatch` (plan/types_test.go) pins that each payload
type's json tags — needed ONLY by this reflection walker, since
`Op.MarshalJSON` never marshals a payload type directly — never drift from
`wireOp`'s own tags for the same field.

This slice migrated exactly two kinds' exclusive fields off `Op` onto a
payload — `cron` (`CronPayload`: `CronUser`, `LegacyCommand`, `Schedule`,
`CronEnv`) and `systemd_timer` (`SystemdTimerPayload`: `OnCalendar`,
`OnBootSec`, `Persistent`, `Description`, `ServiceDescription`, `After`,
`Wants`) — chosen for having small, cleanly contiguous field clusters with
exactly one non-test call site each (`resource/cron/planwire.go`,
`resource/systemdtimer/planwire.go`) to touch beyond the shared
infrastructure, so the split's own machinery (`wireOp`, the merge/split
methods, the secret-scan walker fix) could be proven end to end without
also chasing edits across every kind's call sites in one pass. `Command`
stays flat on Op's core despite reading as cron/systemd_timer-specific,
for the same reason `resource.PlanDraft.Command` does:
both kinds genuinely share its "the command to run" meaning.

The remaining [migrations by kind](kind-history.md) followed in six
tasks so that each group of fields could be checked separately.
