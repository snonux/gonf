# Payload migration history

[Back to plan and apply](../plan.md#adding-a-resource-kind-checklist) ·
[Current resource checklist](checklist.md)

These notes describe the code at each stage of the migration. Later
changes superseded the intermediate designs and field lists.

After [cron and systemd timers](wire-history.md), six tasks completed
the split. For today's payloads see [`OpPayloadExamples()`](../../../plan/op_payload.go).

## Users

**Layer 2 follow-up (task 6e2): `user`.** The second of six sibling
follow-up tasks (5e2, 6e2, 7e2, 8e2, 9e2, ae2) migrated `user`'s exclusive
fields onto `UserPayload` (`PrimaryGroup`, `SupplementaryGroups`, `Home`,
`CreateHome`, `Shell`, `LoginClass`, `System`, `ManageHome`, `ManageShell`), the same
pattern yd2's first slice established: `wireOp`'s field block keeps its
frozen wire position (only a comment was added there, since reordering it
would break the byte-for-byte invariant), `payloadFromWire` and
`OpPayloadExamples` gained a `KindUser` case, and the one non-test call
site (`resource/user/planwire.go`'s `draftOp`/`opOptions`) now builds and
reads a `plan.UserPayload` instead of flat `Op` fields — `opOptions`
follows cron/systemd_timer's comma-ok assertion (an op decoded from an
arbitrary `plan.jsonl` degrades to a zero `UserPayload`, i.e. a bare
account request, rather than erroring). `ManageHome` (schema v19,
`VersionUserManageHome`) moved with the rest of the block: the version gate
is purely about which wire BYTES an older destination refuses, not which Go
type holds the field, so it needed no change. No dedicated call-site
gotcha surfaced this time — the secret-scan walker fix and
`TestWirePayloadTagsMatch`/`TestOpFieldClassesAreExhaustive` from yd2's
first slice are generic over `OpPayloadExamples`, so `user` was covered
automatically once it was added there.

## Links and packages

**Layer 2 (task 5e2): `plan.Op`, second slice.** Migrated three more kinds'
exclusive fields off `Op` onto a payload, following yd2's pattern exactly —
`link` (`LinkPayload`: `Symlink`, `Hardlink`), `link_if_exists`
(`LinkIfExistsPayload`: `Target`), and `package` (`PackagePayload`:
`Latest`) — chosen (like yd2's first slice) for small field clusters with
exactly one non-test call site each beyond the shared infrastructure:
`resource/link/planwire.go` owns both the `linkHandler` and
`linkIfExistsHandler`, and `resource/pkg/planwire.go` owns `planHandler`.
Both files' `Apply` now read their kind's payload through the same
comma-ok `op.Payload.(plan.XPayload)` assertion `resource/cron/planwire.go`
established (never a bare type assertion or a nil check that panics on a
decoded op from an arbitrary `plan.jsonl` — a nil or mistyped `Payload`
degrades cleanly to the zero payload, which each kind's existing
required-field checks already turn into a clean apply-time error or a
harmless no-op). `wireOp` itself (`plan/wire.go`) is unchanged in field
order and json tags — only its doc comments now say which payload owns
`Symlink`/`Target`/`Hardlink`/`Latest` — so the wire stays byte-for-byte
identical to before this slice, the same invariant yd2 pinned.

One consequence worth recording for the remaining follow-ups: once a
kind's exclusive field moves off `Op`'s core, `payloadFromWire` (called
unconditionally by `fromWire`/`UnmarshalJSON` for every op of that kind, see
`plan/op_payload.go`) always builds a non-nil, possibly-zero-value payload
for that kind, even when nothing on the wire carried a non-default value —
this is exactly what yd2's own `CronPayload`/`SystemdTimerPayload` already
did, but a hand-built `plan.Op{Op: plan.KindPackage, Name: "x"}` test
literal that predates a kind's migration (i.e. omits `Payload` entirely)
will decode-then-re-encode to a value with a non-nil `Payload`, breaking a
`reflect.DeepEqual` round-trip comparison against the original nil-`Payload`
literal. Migrating a kind therefore means grep'ing every hand-built
`plan.Op{...}` literal of that kind across `plan/*_test.go` and
`api/*_test.go` (not just the ones naming the migrated field) and adding an
explicit `Payload: XPayload{}` to each, matching the convention every
`KindCron`/`KindSystemdTimer` literal already followed from yd2 onward; two
such gaps (`plan/codec_test.go`'s `sampleOps` and
`plan/types_test.go`'s `TestOpJSONTagsMatchPlanExamples` "package" case)
surfaced immediately as `TestEncodeDecodePlanRoundTrip` /
`TestEncodeDecodeOpRoundTrip` / `TestOpJSONTagsMatchPlanExamples` failures
during this slice and were fixed the same way.

`plan.OpPayloadExamples()` gained `KindLink`, `KindLinkIfExists`, and
`KindPackage` entries; `api`'s `TestOpFieldClassesAreExhaustive` and
`plan`'s `TestWirePayloadTagsMatch` (see [wire history](wire-history.md)) needed no other
change — `opFieldClasses` (`api/secret_fields.go`) already classified
`"symlink"`, `"target"`, and `"hardlink"` as `classIdentity` from before
this split (their JSON path is unchanged, since `walkStruct` computes it
from the payload's own json tag, not from Go struct nesting), and `Latest`
is a bool, which the walker never classifies at all (it holds no string).

## Commands

**Task 7e2: `command`, Layer 2's third slice.** Following yd2's pattern
exactly, `KindCommand`'s exclusive fields — `Bin`, `Args`, `Dir`, `Creates`,
`Unless`, `OnlyIf` — moved off `Op` onto `CommandPayload`
(`plan/op_payload.go`), leaving `Name`/`Env`/`Deps`/`Watch`/`IfChanged`/
`Sensitive`/`Elevate` flat on `Op`'s core (shared with other kinds — `Env`
is also `KindPackage`'s, `Watch`/`IfChanged` are shared by the whole
change-gate family). `wireOp` itself (wire.go) is UNCHANGED in shape (frozen,
append-only field order); only its doc comments were updated to mark the
Bin/Args/Dir/Creates/Unless/OnlyIf block as Command-exclusive, the same way
the Cron-exclusive and SystemdTimer-exclusive blocks already were.
`resource/cmd/planwire.go` (the one non-test call site) was updated so
`ToOp` sets `Op.Payload = plan.CommandPayload{...}` instead of the flat
fields, and `Apply` type-asserts `op.Payload.(plan.CommandPayload)`
comma-ok (degrading to the zero value for an arbitrary decoded plan, never
erroring, mirroring `resource/cron/planwire.go`'s `Apply`).
The one genuinely delicate part: `Unless`/`OnlyIf` are `*Guard` pointers
that may be shared across `Op` values encoding the SAME plan concurrently
for multiple hosts (`internal/remote/fleet.go`'s Fanout; see
`TestEncodePlanConcurrentSharedGuardNoRace`, plan/codec_test.go). Moving
them onto `CommandPayload` changes nothing about the copy-before-mutate
contract `wireOp`'s `normalizeWire` already enforced pre-7e2:
`CommandPayload.applyToWire` (op_payload.go) copies only the POINTER VALUE
onto `wireOp` (`w.Unless = p.Unless`), never dereferencing or mutating
`*p.Unless`/`*p.OnlyIf`; `normalizeWire` still does its own
copy-before-mutate on ITS OWN `wireOp` copy of that pointer, exactly as
before. The race test (updated to build its fixture op via
`Payload: CommandPayload{...}` instead of flat fields, same assertions)
continues to pass under `-race`, including run repeatedly and against a
saved pre-migration patch reverted and reapplied, as direct proof the fix
was preserved rather than merely re-typed.

## Configuration sets

**Task 8e2: `config_set`/`config_set_member`, Layer 2's fourth slice.**
The fourth of six sibling follow-up tasks (5e2, 6e2, 7e2, 8e2, 9e2, ae2)
migrated `KindConfigSet`'s exclusive fields — `Members`, `Validators`,
`Chroot`, `StagingDir` — onto `ConfigSetPayload`, and
`KindConfigSetMember`'s one exclusive field — `Member` — onto
`ConfigSetMemberPayload` (both `plan/op_payload.go`), the first slice to
split TWO kinds sharing one package in one task. This is the `plan.Op`
("Layer 2") counterpart of a split `resource/configset` already had at
"Layer 1" (task w62): `resource/configset/payload.go`'s `SetPayload` and
`MemberPayload` already carried these same fields on the DRAFT side before
this task touched anything; 8e2 only added the WIRE-side twin, following
the exact two-kinds-one-package shape that file already established, and
changed nothing about the draft-side types. `wireOp` itself (wire.go) is
UNCHANGED in shape (frozen, append-only field order); only its doc comment
on the `Members`/`Validators`/`Chroot`/`StagingDir`/`Member` block now marks
which of the two new payload types owns which field, the same way every
earlier slice's doc comments were updated.
`resource/configset/planwire.go` (the one non-test call site, already
shaped around the Layer 1 `SetPayload`/`MemberPayload` split) was updated
so `setHandler.ToOp` builds `Op.Payload = plan.ConfigSetPayload{...}` and
`memberHandler.ToOp` builds `Op.Payload = plan.ConfigSetMemberPayload{...}`
instead of the flat `Op` fields; `specFromOp` (shared by `setHandler.Apply`
and `setHandler.ToOp`'s own re-validation) and `memberHandler.Apply` now
read their kind's payload through the same comma-ok
`op.Payload.(plan.XPayload)` assertion every earlier slice established,
degrading to the zero payload (an empty set, or a member with an empty key
refused by the existing "missing set name or member key" check) for an op
decoded from an arbitrary `plan.jsonl`, never panicking.
`plan.OpPayloadExamples()` gained `KindConfigSet` and
`KindConfigSetMember` entries; `api`'s `TestOpFieldClassesAreExhaustive`
and `plan`'s `TestWirePayloadTagsMatch` needed no other change — like 6e2's
`user` slice, this surfaced no new call-site gotcha, since `opFieldClasses`
(`api/secret_fields.go`) already classified `"members[].key"`/
`"members[].path"`/`"chroot"`/`"staging_dir"`/`"member"` as `classIdentity`,
`"members[].mode"`/`"members[].owner"`/`"members[].group"` as
`classMetadata`, `"members[].content_b64"` as `classContent`, and
`"validators[].bin"`/`"validators[].args[]"` as
`classIdentity`/`classPayload` from before this split — the JSON path is
unchanged either way, since `walkStruct` computes it from the payload's own
json tag, not from Go struct nesting. Call sites hand-building a
`plan.Op{Op: plan.KindConfigSet, ...}` or
`plan.Op{Op: plan.KindConfigSetMember, ...}` literal directly (a handful of
tests in `api/configset_test.go` and `resource/configset/*_test.go`) moved
their `Members`/`Member` values onto an explicit
`Payload: plan.ConfigSetPayload{...}`/`Payload: plan.ConfigSetMemberPayload{...}`,
the same literal-migration 5e2's note above describes.

## Directory sync

**Task 9e2: `sync_dir`, Layer 2's fifth slice.** The fifth of six sibling
follow-ups (5e2, 6e2, 7e2, 8e2, 9e2, ae2) migrated `sync_dir`'s exclusive
fields — but NOT all four the task description started from. Its own
annotation required verifying, before designing anything, whether `Prune`
is genuinely `sync_dir`-exclusive on the `Op` side or shared with
`KindDir`/`KindEnsureDir` — the same question w62's Layer 1 had already
answered for `resource.PlanDraft` (`resource/dir/payload.go`'s `SyncPayload`
doc comment: "Prune stays a flat `resource.PlanDraft` field because the
plain `dir` kind ... reuses it with the identical meaning"). Grepping every
`Op{...Prune...}` literal and every `op.Prune` read confirmed the same is
true on the `Op` side: `resource/dir/planwire.go`'s `dirHandler.ToOp` sets
`Prune: d.Prune` and `dirHandler.Apply` reads `op.Prune` for the plain
`"dir"` kind exactly like `syncDirHandler` does for `"sync_dir"` — the only
non-test call site the task's own annotation named turned out to hold TWO
kinds' worth of evidence, not one. `KindEnsureDir`'s handler, by contrast,
never touches `Prune`/`Glob`/`SourceDir`/`FileMode` at all (`ensureDirHandler`
has no payload either, matching w62's finding for that kind).
So `SourceDir`, `Glob`, and `FileMode` moved onto a new `SyncDirPayload`
(`plan/op_payload.go`), while `Prune` stayed flat on `Op`'s core — the
`Op` struct's own doc comment and `Prune`'s field doc (`plan/types.go`)
now record this explicitly, so the next reader does not have to re-derive
it from a repo-wide grep. `wireOp` itself (`plan/wire.go`) is UNCHANGED in
field order and json tags — only doc comments mark the
`FileMode`/`SourceDir`/`Glob` block as `SyncDir`-exclusive and note that
`Prune` stays core because `KindDir` shares it.

This slice's other gotcha: `plan/sensitive.go`'s `RequiredVersion` reads
`op.Glob` directly (`op.Op == KindSyncDir && op.Glob && op.Prune`, deciding
whether a plan needs to declare schema v24) — a genuine non-test call site
inside the `plan` package itself that the task's own annotation, which
named only `resource/dir/planwire.go`, did not mention. Since `plan` can
declare its own `OpPayload` types (unlike a `resource/<kind>` package), the
fix is a direct, in-package comma-ok assertion:
`p, _ := op.Payload.(SyncDirPayload); if op.Op == KindSyncDir && p.Glob && op.Prune`.
No prior Layer 2 slice (yd2, 6e2, 5e2, 7e2) had a payload field read
anywhere outside `op_payload.go`/`wire.go` themselves, so this is worth
flagging for a future slice: grepping a kind's moved field names is not
enough on its own once a kind's `Op`-side field feeds plan-level logic like
`RequiredVersion`, not just its own handler's `ToOp`/`Apply`.

A smaller consequence surfaced in `plan/sensitive_test.go`'s
`TestRequiredVersion`: one existing case built a `KindDir` op literal with a
stray `Glob: true` to pin that "glob is only meaningful on sync_dir; a
stray flag elsewhere does not raise the header." Once `Glob` moved onto
`SyncDirPayload`, `Op` has no `Glob` field at all outside it any more, so
that literal stopped compiling — not a regression to work around, but the
type system now enforcing at compile time what the test used to prove at
run time. The case was rewritten to decode the equivalent raw wire bytes
(`{"op":"dir","path":"/d","glob":true,"prune":true}`) instead: `payloadFromWire`
only builds a `SyncDirPayload` for `KindSyncDir`, so a decoded `"dir"` op's
wire-level `glob` field is silently dropped, preserving the exact scenario
(an old or forged `plan.jsonl` line) the case existed to pin, reached via
decode instead of a now-impossible Go literal.

**Update (task 2f2):** the "silently dropped" behaviour the paragraph above
documents was itself a genuine encode/decode fidelity regression, the same
"an older destination would ignore the field ... so it must refuse" class
CurrentVersion's own schema history rejects everywhere else in this
package — just reached by a hand-edited or forged plan line instead of an
unsupported schema version, and confirmed by a probe carrying a "cron" line
with stray `systemd_timer`-exclusive fields (`on_calendar`, `persistent`,
`description`, `after`) and a "file" line with stray `cron`-exclusive
fields (`cron_user`, `on_calendar`): both round-tripped losslessly before
task yd2 and silently dropped the foreign fields after it. `plan/op_payload.go`'s
`checkForeignPayload`, called from `Op.UnmarshalJSON` before
`payloadFromWire` ever runs, now refuses such a line outright instead of
building an incomplete `OpPayload` from it — it is built once, by
reflecting `OpPayloadExamples()`, so it covers every kind that has migrated
exclusive fields off `Op` without a second hand-maintained field list. The
`{"op":"dir",...,"glob":true,...}` fixture above is refused (not decoded)
as of this task; `plan/op_payload_test.go`'s
`TestDecodeRefusesForeignKindFields`/`TestDecodeNormalLinesUnaffected` are
its pin, and `plan/sensitive_test.go`'s `TestRequiredVersion` dropped its
now-impossible "glob on dir" `RequiredVersion` case accordingly.

`resource/dir/planwire.go`'s three handlers were touched narrowly, matching
the task's own scoping note: `syncDirHandler.ToOp` now builds
`Payload: plan.SyncDirPayload{SourceDir, Glob, FileMode}` alongside the
still-flat `Prune: d.Prune`; `syncDirHandler.Apply`, `syncDirOptions`, and
`syncDirSourceOption` each take a comma-ok `op.Payload.(plan.SyncDirPayload)`
(mirroring `resource/cmd/planwire.go`'s established pattern) for the fields
that moved, while continuing to read `op.Mode`/`op.Prune`/`op.Sensitive`
and the owner/group helpers directly from `op`. `dirHandler` and
`ensureDirHandler` were NOT touched at all — confirming the task's
narrowed scope held: only `sync_dir` needed a payload.

`plan.OpPayloadExamples()` gained a `KindSyncDir` entry;
`TestWirePayloadTagsMatch` and `TestOpFieldClassesAreExhaustive` needed no
other change (`source_dir` was already `classIdentity` and `file_mode`
already `classMetadata` in `api/secret_fields.go` from before this split —
classification keys off the json tag, not Go struct nesting, the same
reason 5e2's `Symlink`/`Target`/`Hardlink` needed none either; `Glob` is a
bool, which the walker never classifies, same as `PackagePayload.Latest`).
Every hand-built `sync_dir` `Op{...}` literal across `plan/*_test.go`,
`api/*_test.go`, and `resource/dir/*_test.go` that set `FileMode`,
`SourceDir`, or `Glob` was migrated to `Payload: SyncDirPayload{...}`
(`plan/codec_test.go`'s `sampleOps`, `plan/content_test.go`,
`plan/types_test.go`'s `TestOpJSONTagsMatchPlanExamples` "sync_dir" cases,
`plan/sensitive_test.go`'s `TestRequiredVersion`, `resource/dir/
planwire_glob_test.go`, `resource/dir/plan_facts_test.go`), following the
same "grep every hand-built literal of the migrated kind" discipline 5e2's
write-up above already documents; `api/plan_lower_test.go` and `api/
sync_glob_prune_test.go` read `.SourceDir`/`.Glob` off recorded ops
directly and gained a small `syncDirPayloadOf` helper (comma-ok, degrading
to the zero payload for a `dir`/`file` op) instead.

## Files

**Task ae2: `file`, Layer 2's sixth and largest slice.** The last of six
sibling follow-up tasks (5e2, 6e2, 7e2, 8e2, 9e2, ae2) migrated `KindFile`'s
exclusive fields — `ContentB64`, `HasContent`, `Template`, `TemplateParam`,
`TemplateData`, `ValidationBin`, `ValidationArgs`, `AddLines`, `RemoveLines`,
`KeyedLines`, `AddLine`, `RemoveLine` (twelve fields, several multi-schema-
version: `Template`/`TemplateParam` is v9, `TemplateData` is v12,
`ValidationBin`/`ValidationArgs` is v18, `KeyedLines` is v23/
`VersionKeyedLines`) — onto `FilePayload` (`plan/op_payload.go`), the
largest single payload this split has produced, matching the task's own
"largest test-file blast radius of the six" flag: file is gonf's most-used
resource kind, and the migration touched roughly 30 test files across
`plan`, `api`, `internal/remote`, `internal/cli`, `internal/testapply`,
`resource/dir` and `resource/file`. `wireOp` itself (`plan/wire.go`) is
UNCHANGED in field order and json tags — only doc comments mark the
`ContentB64`/`HasContent`/`Template`/`TemplateParam`/`TemplateData`/
`ValidationBin`/`ValidationArgs` and `AddLines`/`RemoveLines`/`KeyedLines`/
`AddLine`/`RemoveLine` blocks as File-exclusive; `Blob` stays core (`sync_dir`
reuses it, same as before).

The task's own annotation required verifying, before assuming anything,
whether `KindEnsureFile` reuses the same `FilePayload` the way `resource/
file.Payload` (the Layer 1, draft-side payload) is reused UNMODIFIED for
both `file` and `ensure_file` per the w62 Layer 1 session — explicitly
warning not to assume the draft-side precedent carries over to the wire
side. It does not: `resource/file/planwire.go`'s `ensureFileHandler.ToOp`
never reads the draft's `Payload` at all (an `ensure_file` op carries no
content, template, validation, or line-edit intent), and
`ensureFileHandler.Apply` never reads any of `FilePayload`'s fields either.
`payloadFromWire` therefore has no `KindEnsureFile` case — an `ensure_file`
op's `Payload` stays `nil`, exactly like `KindEnsureDir`'s (`ensureDirHandler`
has no payload either, per w62's identical finding for that kind). This is
recorded directly on `FilePayload`'s own doc comment so a later reader does
not have to re-derive it.

Two non-test call sites outside `resource/file/planwire.go` mutated
`op.ContentB64` directly AFTER a draft's `ToOp` already ran, packaging a
file source's bytes once the size (inline vs. blob) was known:
`api/packager.go`'s `packageSourceFile` and `internal/testapply/
testapply.go`'s `packageSource`. Neither was named by the task's own
"only non-test call site" note — the same class of gap 9e2's write-up
flagged for `plan/sensitive.go`. Both gained an identical small
`setFileContentB64` helper (comma-ok asserting `plan.FilePayload`, no-op for
an `ensure_file` op — matching its pre-ae2 behavior exactly, since
`ensureFileHandler.Apply` never read `ContentB64` either) instead of a
direct field assignment. A third genuine non-test call site,
`plan/sensitive.go`'s `RequiredVersion`, read `op.KeyedLines` directly to
decide the v23 header bump — the exact "a payload field read outside
`op_payload.go`/`wire.go`" class 9e2's write-up flagged as worth watching
for; fixed with the same comma-ok `FilePayload` assertion pattern
`SyncDirPayload`'s `Glob` read already used there. A fourth,
`api/secret_plan.go`'s `redactOp`, wholesale-replaced a sensitive op's
`TemplateData` with a redacted JSON marker by mutating the flat field
directly; now it comma-ok asserts `plan.FilePayload`, mutates the LOCAL
copy's `TemplateData`, and writes the copy BACK onto `out.Payload` — a value
type, so forgetting that last write-back would compile cleanly and even
pass the pre-existing secret-substring tests (the generic per-leaf-string
redaction walk still finds and redacts each secret value), while silently
leaving the original JSON shape on the wire instead of collapsing it to one
opaque marker. `TestRedactOpCollapsesSensitiveTemplateDataWholesale`
(`api/secret_plan_test.go`) pins the stronger, shape-collapsing contract
directly against `redactOp`'s output; a revert-and-retest confirmed it (a)
fails to compile against the pre-ae2 flat-`Op` code (it names
`plan.FilePayload`), and (b) fails at runtime, with the exact wrong-shape
symptom predicted, when the `out.Payload = fp` write-back is deliberately
dropped from the fixed code — while the pre-existing secrets tests kept
passing in that second case, confirming they would not have caught this
regression on their own.

`resource/file/planwire.go`'s `planHandler.ToOp`/`Apply` and every helper
(`planLines`, `applyFileLines`, `applyFileContent`, `fileContentOptions`,
`fileContent`) now build or take a `plan.FilePayload`
instead of reading/writing the twelve fields on `Op` directly, following the
same comma-ok-in-`Apply` contract every earlier slice established.
`plan.OpPayloadExamples()` gained a `KindFile` entry (not `KindEnsureFile`);
`api`'s `TestOpFieldClassesAreExhaustive` and `plan`'s
`TestWirePayloadTagsMatch` needed no other change — every field's json tag
(`content_b64`, `has_content`, `template`, `template_param`, `template_data`,
`validation_bin`, `validation_args`, `add_lines`, `remove_lines`,
`keyed_lines`, `add_line`, `remove_line`) was already classified in
`api/secret_fields.go`'s `opFieldClasses` from before this split, the same
"classification keys off the json tag, not Go struct nesting" reason every
earlier slice's write-up gives. Every hand-built `file`/`ensure_file`
`Op{...}` literal across `plan/*_test.go`, `api/*_test.go`,
`internal/remote/*_test.go`, `internal/cli/*_test.go`,
`internal/testapply/*_test.go`, `resource/dir/*_test.go` and
`resource/file/*_test.go` that set one of the twelve fields moved it onto an
explicit `Payload: plan.FilePayload{...}` (or a comma-ok read where the test
only reads a recorded/decoded op), the same literal-migration discipline
5e2's write-up first documented.

Task ae2 completed the resource migration. The engine retained the
control fields `All` and `Require` on `Op` for `when_begin`.
The separate `require` resource has its own `RequirePayload`.
