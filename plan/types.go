// Package plan defines the versioned JSONL wire types and codec for remote
// gonf plan/apply (encode/decode, version gate).
//
// See the overall design plan (Remote gonf — plan/apply with serialized JSONL).
package plan

import "encoding/json"

// CurrentVersion is the plan wire schema version emitted by gonf plan.
// Version 2 added timer and daemon_reload ops; version 3 added cron and
// service ops; version 4 added owner/group fields to the filesystem ops
// (file, dir, sync_dir, ensure_dir); version 5 added the deps field
// (recorded DependsOn ordering) to resource ops; version 6 added the
// source_dir field to sync_dir ops (the recipe's declared source directory,
// the stable {{.Param}} base for .tmpl files inside the synced tree);
// version 7 added the systemd_timer op (declarative timer + oneshot service
// unit install); version 8 added the "in" field to when_begin predicates
// (an OR-list of acceptable fact values, e.g. WhenProfile(a, b) lowering to
// a single serializable predicate instead of being marked opaque); version 9
// added the template/template_param fields to file ops (a File whose
// WithSource/path declared a ".tmpl" suffix now carries that intent onto the
// wire, so plan apply renders it on the destination instead of writing the
// raw template text — see docs/design/file-dir-link.md); version 10 added the
// latest field to package ops (a Package configured with IsLatest now
// carries that intent onto the wire, so plan apply runs the backend's
// upgrade-check path — dnf update / pkg upgrade / pkg_add -u / pkgin
// install — instead of a plain install); version 11 extended the
// if_changed/watch fields (previously daemon_reload-only) to command,
// service, and timer ops: the OnChange option arms a change gate on those
// resources (skip the command; hold restart/reload until a watched resource
// changed), and an older binary that ignored the fields on the new kinds
// would run the command / restart the service unconditionally every apply —
// the same intent-loss class as previous bumps, so v10 binaries refuse v11
// plans up-front at the header gate instead, while this binary keeps
// applying v1–10 plans. Version 12 adds template_data to file ops for
// structured destination-side template rendering. Version 13 adds
// additive-only user operations and their creation-time account attributes.
// Version 14 adds ensure_file plus ordered batched file line edits. Version
// 15 extends Env from command operations to package operations, so older
// destination binaries reject rather than silently ignore WithEnv. Version
// 16 lets file operations carry an explicit Name identity distinct from Path:
// an older destination would ignore that identity, report changes under
// File[path], and make an OnChange target of File[name] silently never fire.
// It must therefore refuse v16 before any mutation. Version 17 adds
// legacy_command to cron operations. An older destination would leave the
// unmanaged legacy line in place and run it alongside the new managed block,
// so it must refuse v17 before any mutation. Version 18 adds file validator
// argv fields; older binaries would otherwise publish unvalidated content.
// Version 19 adds manage_home to user operations: an older destination would
// ignore it and silently leave an existing account's home field unmanaged
// while reporting success, so it must refuse v19 at the header gate instead.
// Version 20 adds require to when_begin: a failed predicate then refuses the
// whole apply (and dry run) instead of skipping the body. An older binary
// would silently skip a required block, so it must refuse v20 up-front.
// Version 21 adds the config_set and config_set_member kinds and their
// members/validators/chroot/staging_dir/member fields: an older destination
// would reach the unknown kind mid-plan, after earlier ops had already
// mutated the host, so it must refuse v21 at the header gate instead.
// Version 22 adds the sensitive field: an op whose payload holds secret
// material (see VersionSensitive). An older destination would ignore it and
// echo a failing validator's output — possibly the secret — into its error,
// so it must refuse v22 at the header gate; push then installs a current
// gonf first and strict preview refuses (remote.RequireRemoteGonf). A
// recorded plan declares v22 only when it has a sensitive op
// (RequiredVersion); otherwise its header stays v21.
// Version 23 adds keyed_lines to file operations (WithKeyedLine, see
// VersionKeyedLines). An older destination would ignore them: it would
// leave a legacy or conflicting line in place, or skip a keyed-only edit
// entirely, while reporting success, so it must refuse v23 at the header
// gate. Like v22 it is declared on demand: only a plan with a keyed line
// edit needs v23. Version 24 adds glob to sync_dir ops (see
// VersionSyncDirGlob): the op's blob is the flattened match set of a
// WithSourceGlob, and destination apply must prune with glob semantics
// (only non-matching regular files directly under the destination) instead
// of tree semantics (every unmanaged entry, subdirectories included). An
// older destination would ignore the field and tree-prune, deleting
// unmanaged subdirectories, so it must refuse v24 at the header gate. A
// recorded plan declares v24 only when it has a pruning glob sync_dir op
// (RequiredVersion): without prune both semantics install the same files,
// so an older destination still applies it faithfully.
// Version 25 adds flags/has_flags to service ops (WithFlags) and the noop
// kind (see VersionServiceFlags). An older destination would ignore the
// flags and report the service converged with its old flags, or reach the
// unknown noop kind mid-plan after earlier ops had mutated the host, so it
// must refuse v25 at the header gate. A recorded plan declares v25 only
// when it has a service op with WithFlags or a noop op (RequiredVersion).
// Version 26 expands path tokens (${HOME}) in config_set member paths,
// chroot and staging_dir (see VersionHomeToken). An older destination would
// refuse the unexpanded, non-absolute path only when it reached the
// config_set op, after earlier ops had already mutated the host, so it must
// refuse v26 at the header gate. A recorded plan declares v26 only when a
// config_set op carries a token (RequiredVersion); every other destination
// path field has expanded ${HOME} since schema v1, so a plan using DestHome
// elsewhere keeps its older header.
// Version 27 adds blocks to file operations (WithBlock, see VersionBlocks):
// each owns the lines between its "# BEGIN GONF <name>" and "# END GONF
// <name>" markers. An older destination would ignore the field and report a
// block-only edit converged without writing it, so it must refuse v27 at the
// header gate. A recorded plan declares v27 only when a file op carries a
// block (RequiredVersion).
// Version 28 adds sync_dir exclusions: older destinations cannot preserve
// excluded paths during pruning or filter arbitrary supplied blobs.
// Version 29 adds enable_only on service ops: older destinations would
// start or stop the service. Only plans using it declare v29.
// Version 30 adds explicit existing-account login-shell management.
// Version 31 adds negated GOOS predicates; only plans using them declare v31.
// Version 32 adds stdout_fields on command guards (ExpectStdoutFields, see
// VersionGuardStdoutFields): an older destination would compare exactly, so
// an OnlyIf guard would silently skip its command. Only plans using it
// declare v32.
// Version 33 adds the native patterns of gonf v0.28.0 (VersionNativePatterns
// lists them, native_patterns.go decides which op needs them). Only plans
// using one of them declare v33.
const CurrentVersion = 33

// VersionNativePatterns introduced, together, what gonf v0.28.0 made
// expressible without a shell script or a wrapper around the resource:
//
//   - a file op with line edits that leaves out mode, owner or group keeps
//     the edited file's own. An older destination would reset them to 0640
//     and the applying account.
//   - the require kind (Require), unknown to an older destination.
//   - stdout_line and stdout_empty on a guard (ExpectStdoutLine,
//     ExpectNoStdout). An older destination would accept any output.
//   - ${HOME} at the start of the binary or an argument of a command, a guard
//     or a validator. An older destination would pass it on literally.
//   - an absent cron op with legacy_command (NoCron with WithLegacyCommand).
//     An older destination would refuse it halfway through the apply.
//   - if_exists on a file or directory op (IfExists). An older destination
//     would create the missing path.
//   - live_validation on a file op (WithLiveValidation), and a candidate
//     validation of line edits. An older destination would skip the one and
//     refuse the other halfway through the apply.
//   - columns on a keyed line (WithKeyedRow). An older destination would
//     replace every line that merely starts with the key.
//   - parents on a file or ensure_file op (WithParents), and syntax_check on
//     a file op (WithSyntaxCheck). An older destination would fail on the
//     missing directory and install the broken script.
const VersionNativePatterns = 33

// VersionGuardStdoutFields introduced field-wise command guard stdout.
const VersionGuardStdoutFields = 32

// VersionWhenNotOS introduced destination-side negated GOOS task guards.
const VersionWhenNotOS = 31

// VersionServiceEnableOnly introduced runtime-preserving service enablement.
const VersionServiceEnableOnly = 29

// VersionUserManageShell introduced the user manage_shell field.
const VersionUserManageShell = 30

// VersionSyncDirExclude introduced sync_dir exclusion patterns.
const VersionSyncDirExclude = 28

// VersionBlocks is the plan schema version that introduced the file op
// blocks field (WithBlock). Tests pin it so a merge that loses the bump (and
// so lets an older destination silently skip a managed block) fails loudly.
const VersionBlocks = 27

// VersionHomeToken is the plan schema version that made config_set ops
// expand ${HOME} in their member paths, chroot and staging_dir. Tests pin
// it so a merge that loses the bump (and so lets an older destination hit a
// literal "${HOME}" mid-apply) fails loudly.
const VersionHomeToken = 26

// VersionServiceFlags is the plan schema version that introduced the
// service op flags/has_flags fields and the noop kind. Tests pin it so a
// merge that loses the bump (and so lets an older destination silently
// skip a service's flags) fails loudly.
const VersionServiceFlags = 25

// VersionKeyedLines is the plan schema version that introduced the file op
// keyed_lines field. Tests pin it so a merge that loses the bump (and so
// lets an older destination silently ignore a keyed edit) fails loudly.
const VersionKeyedLines = 23

// VersionSyncDirGlob is the plan schema version that introduced the sync_dir
// glob field. Tests pin it so a merge that loses the bump (and so lets an
// older destination tree-prune a glob sync, deleting unmanaged
// subdirectories) fails loudly.
const VersionSyncDirGlob = 24

// VersionSensitive is the plan schema version that introduced the op
// sensitive field. Tests pin it so a merge that loses the bump (and so lets
// an older destination apply a secret-bearing op without honouring it)
// fails loudly.
const VersionSensitive = 22

// VersionConfigSet is the plan schema version that introduced the config_set
// and config_set_member kinds. Tests pin it so a merge that loses the bump
// fails loudly instead of letting older destinations fail mid-apply.
const VersionConfigSet = 21

// VersionUserManageHome is the plan schema version that introduced the user
// op's manage_home field. Tests pin it so a merge that loses the bump (and so
// lets an older destination silently ignore manage_home) fails loudly.
const VersionUserManageHome = 19

// VersionWhenRequire is the plan schema version that introduced when_begin's
// require field (the LoginClass OpenBSD requirement). Pinned by tests for the
// same reason as VersionUserManageHome.
const VersionWhenRequire = 20

// KeyedLine is one file-op keyed line edit on the wire: Line owns the one
// line of the file starting with the literal prefix Key.
type KeyedLine struct {
	Key  string `json:"key"`
	Line string `json:"line"`
	// Columns (schema v33, WithKeyedRow) makes Line a row of a table and Key
	// its first column.
	Columns bool `json:"columns,omitempty"`
}

// Block is one file-op managed block on the wire (WithBlock): Lines are the
// exact lines between the file's "# BEGIN GONF <Name>" and "# END GONF
// <Name>" marker lines.
type Block struct {
	Name  string   `json:"name"`
	Lines []string `json:"lines,omitempty"`
}

// supportedVersions is the set of plan schema versions this binary can apply.
// Apply must refuse plans whose version is not in this set before any mutation.
var supportedVersions = map[int]struct{}{
	1:              {},
	2:              {},
	3:              {},
	4:              {},
	5:              {},
	6:              {},
	7:              {},
	8:              {},
	9:              {},
	10:             {},
	11:             {},
	12:             {},
	13:             {},
	14:             {},
	15:             {},
	16:             {},
	17:             {},
	18:             {},
	19:             {},
	20:             {},
	21:             {},
	22:             {},
	23:             {},
	24:             {},
	25:             {},
	26:             {},
	27:             {},
	28:             {},
	29:             {},
	30:             {},
	31:             {},
	32:             {},
	CurrentVersion: {},
}

// SupportsVersion reports whether version is an apply-supported plan schema.
func SupportsVersion(version int) bool {
	_, ok := supportedVersions[version]
	return ok
}

// Kind is the JSONL "op" discriminator for a plan line.
type Kind string

// Plan op kinds. KindPlan is the header line every plan starts with; every
// other kind is one resource or control op (KindWhenBegin/KindWhenEnd bracket
// a conditional block). Each kind must also be listed in allKinds.
const (
	KindPlan         Kind = "plan"
	KindLink         Kind = "link"
	KindFile         Kind = "file"
	KindDir          Kind = "dir"
	KindPackage      Kind = "package"
	KindCommand      Kind = "command"
	KindSyncDir      Kind = "sync_dir"
	KindEnsureDir    Kind = "ensure_dir"
	KindEnsureFile   Kind = "ensure_file"
	KindLinkIfExists Kind = "link_if_exists"
	KindWhenBegin    Kind = "when_begin"
	KindWhenEnd      Kind = "when_end"
	KindTimer        Kind = "timer"
	KindDaemonReload Kind = "daemon_reload"
	KindCron         Kind = "cron"
	KindService      Kind = "service"
	KindSystemdTimer Kind = "systemd_timer"
	KindUser         Kind = "user"
	// KindConfigSet validates a complete staged multi-file configuration and
	// then publishes its members (see resource/configset).
	KindConfigSet Kind = "config_set"
	// KindConfigSetMember is a report-only handle for one config_set member:
	// it gives the member its own op ID so OnChange can watch it.
	KindConfigSetMember Kind = "config_set_member"
	// KindNoop is a named op that changes nothing and always reports ok
	// (api.Noop), e.g. to verify the push pipeline to a host.
	KindNoop Kind = "noop"
	// KindRequire checks a condition the host must meet (api.Require) and
	// stops the apply, or its dry run, when it does not.
	KindRequire Kind = "require"
)

// allKinds lists every Kind constant in stable declaration order.
var allKinds = []Kind{
	KindPlan,
	KindLink,
	KindFile,
	KindDir,
	KindPackage,
	KindCommand,
	KindSyncDir,
	KindEnsureDir,
	KindEnsureFile,
	KindLinkIfExists,
	KindWhenBegin,
	KindWhenEnd,
	KindTimer,
	KindDaemonReload,
	KindCron,
	KindService,
	KindSystemdTimer,
	KindUser,
	KindConfigSet,
	KindConfigSetMember,
	KindNoop,
	KindRequire,
}

// AllKinds returns a copy of every Kind constant in stable declaration order.
// Encode/decode and tests use this as the exhaustiveness inventory.
func AllKinds() []Kind {
	out := make([]Kind, len(allKinds))
	copy(out, allKinds)
	return out
}

// IsKnownKind reports whether k is one of the declared Kind constants.
// Record-time validation and fitness tests use this to reject unknown ops
// before they reach the wire instead of failing at remote apply time.
func IsKnownKind(k Kind) bool {
	for _, known := range allKinds {
		if known == k {
			return true
		}
	}
	return false
}

// IsControlKind reports whether k is a plan-engine control op — the plan
// header or a when-block boundary — rather than a resource op. Apply sorts
// resource ops by their deps only within contiguous runs between control
// ops, so when-block bodies are never reordered across their boundaries.
func IsControlKind(k Kind) bool {
	switch k {
	case KindPlan, KindWhenBegin, KindWhenEnd:
		return true
	default:
		return false
	}
}

// Predicate is one conjunct in a when_begin "all" list.
// Exactly one of the path/fact forms should be set per predicate, and Eq/In
// are mutually exclusive alternatives for the fact form (In wins if both are
// somehow set). Not negates a valid GOOS fact predicate only.
type Predicate struct {
	// Fact names a host fact: "goos", "profile", or "hostname_contains".
	Fact string `json:"fact,omitempty"`
	// Eq is the expected value for Fact (equality, or substring for hostname_contains).
	Eq string `json:"eq,omitempty"`
	// In is an OR-list of acceptable values for Fact — the fact matches if
	// it equals (or, for hostname_contains, contains) any entry. Used
	// instead of Eq when a task's guard admits more than one value, e.g.
	// WhenProfile(a, b) lowers to {Fact: "profile", In: []string{a, b}}
	// rather than being treated as opaque.
	In []string `json:"in,omitempty"`
	// Not negates the GOOS Eq/In match (schema 31). Other facts, mixed
	// forms and empty or unsupported GOOS values are refused.
	Not bool `json:"not,omitempty"`
	// PathExists succeeds when the expanded path exists on the destination.
	PathExists string `json:"path_exists,omitempty"`
}

// Guard is a command probe: unless and only_if of a KindCommand line, check
// of a KindRequire line.
type Guard struct {
	Bin          string   `json:"bin"`
	Args         []string `json:"args,omitempty"`
	ExpectStdout string   `json:"expect_stdout,omitempty"`
	// StdoutFields compares ExpectStdout field-wise (ExpectStdoutFields,
	// schema 32) instead of trimmed and exact.
	StdoutFields bool `json:"stdout_fields,omitempty"`
	// StdoutLine looks for ExpectStdout among the lines of stdout
	// (ExpectStdoutLine, schema 33).
	StdoutLine bool `json:"stdout_line,omitempty"`
	// StdoutEmpty wants no output (ExpectNoStdout, schema 33).
	StdoutEmpty bool `json:"stdout_empty,omitempty"`
	// ExpectExit is the exit code that makes the probe succeed. Nil means 0.
	ExpectExit *int `json:"expect_exit,omitempty"`
}

// Op is one JSONL plan line. Fields are selected by Kind. Op holds the
// "core" fields — the plan header/control fields, plus every resource field
// two or more kinds genuinely share with identical meaning (Path, Mode,
// Owner, Group, Command, Deps, Sensitive, ...) — while a field EXCLUSIVE to
// one kind lives on that kind's own OpPayload, set on Payload (task yd2,
// "Layer 2" of the PlanDraft/Op god-struct split; see docs/design/plan.md, "The
// PlanDraft/Op split", and resource.PlanDraft's identical Layer 1 rule).
// Unused fields stay zero and are omitted via wireOp's omitempty for a
// stable canonical encoding; Op's own JSON is produced by MarshalJSON /
// UnmarshalJSON (op_payload.go), not by encoding/json's default struct
// reflection over Op itself, so the wire stays byte-for-byte the flat shape
// it always was regardless of this Go-level split — see wireOp's doc
// comment (wire.go) for exactly how.
//
// As of task ae2, the cron, systemd_timer, user, link, link_if_exists,
// package, command, config_set, config_set_member, sync_dir and file kinds
// have migrated their exclusive fields onto a payload (CronPayload,
// SystemdTimerPayload, UserPayload, LinkPayload, LinkIfExistsPayload,
// PackagePayload, CommandPayload, ConfigSetPayload, ConfigSetMemberPayload,
// SyncDirPayload, FilePayload, op_payload.go); every other kind's fields are
// still flat here, unchanged, pending follow-up tasks (see docs/design/plan.md).
// Two exceptions are worth flagging: sync_dir's Prune field did NOT move to
// SyncDirPayload, because KindDir genuinely shares it (see Prune's own
// field doc below); and KindEnsureFile does NOT reuse FilePayload despite
// sharing resource/file's draft-side Payload with KindFile at Layer 1 — see
// FilePayload's own doc comment (op_payload.go) for why the wire side does
// not carry that sharing over. Both are the "exclusive to one kind vs.
// shared by 2+, and wire-side doesn't have to mirror draft-side" rule this
// comment's own precedent (w62's identical resource.PlanDraft split)
// already applies elsewhere.
type Op struct {
	Op      Kind   `json:"op"`
	Version int    `json:"version,omitempty"`
	ID      string `json:"id,omitempty"`

	// Path is the destination path for file/dir/link/sync/ensure ops.
	Path string `json:"path,omitempty"`
	// Symlink (KindLink-exclusive) and Target (KindLinkIfExists-exclusive)
	// and Hardlink (KindLink-exclusive) moved onto LinkPayload/
	// LinkIfExistsPayload (task 5e2, "Layer 2" of the PlanDraft/Op
	// god-struct split — see docs/design/plan.md, "The PlanDraft/Op split"; and
	// CronPayload's doc comment in op_payload.go for why the wire itself is
	// unaffected). Field docs (unchanged from here): LinkPayload.Symlink is
	// the symlink target for KindLink; LinkIfExistsPayload.Target is the
	// existence-checked path for KindLinkIfExists; LinkPayload.Hardlink is
	// the hardlink target when set instead of Symlink.

	// Mode is an octal permission string such as "0640", "0750", or — when
	// setuid/setgid/sticky are set — four digits like "04755", for path
	// metadata.
	Mode string `json:"mode,omitempty"`
	// FileMode (KindSyncDir-exclusive) moved onto SyncDirPayload (task 9e2,
	// "Layer 2" of the PlanDraft/Op god-struct split — see docs/design/plan.md,
	// "The PlanDraft/Op split"; and CronPayload's doc comment in
	// op_payload.go for why the wire itself is unaffected). Field doc
	// (unchanged): SyncDirPayload.FileMode is an octal permission string
	// applied to files copied by KindSyncDir (same format as Mode,
	// including the four-digit special-bit form).

	// Owner is the owning user (name or numeric uid) recorded for the
	// filesystem ops KindFile, KindDir, KindSyncDir, and KindEnsureDir. It is
	// only set when the task explicitly configured ownership via WithOwner;
	// empty means the destination apply leaves the owner as-is.
	Owner string `json:"owner,omitempty"`
	// Group is the owning group (name or numeric gid) recorded for the
	// filesystem ops KindFile, KindDir, KindSyncDir, and KindEnsureDir. It is
	// only set when the task explicitly configured ownership via WithGroup;
	// empty means the destination apply leaves the group as-is.
	Group string `json:"group,omitempty"`
	// ContentB64, HasContent, Template, TemplateParam, TemplateData,
	// ValidationBin and ValidationArgs (KindFile-exclusive) moved onto
	// FilePayload (task ae2, "Layer 2" of the PlanDraft/Op god-struct split
	// — see docs/design/plan.md, "The PlanDraft/Op split"; and CronPayload's doc
	// comment in op_payload.go for why the wire itself is unaffected).
	// Field docs (unchanged from here): FilePayload.ContentB64 is base64
	// file content for KindFile (InstallFile-style) — a legitimately empty
	// file (WithContent("") or an empty WithSource file) also
	// base64-encodes to "", so this alone cannot tell "empty content" apart
	// from "no content recorded", see HasContent.
	// FilePayload.HasContent marks that KindFile's content was explicitly
	// configured (WithContent or WithSource), even when it resolves to zero
	// bytes and ContentB64 is therefore "" — Apply uses it to accept a
	// legitimately empty file while still erroring loudly when both
	// ContentB64 and Blob are unset AND HasContent is false (a record-time
	// bug). FilePayload.Template marks that KindFile's content must be
	// rendered as a text/template on the destination (schema v9).
	// FilePayload.TemplateParam is the recipe's declared source path,
	// recorded alongside Template so the destination render uses the same
	// {{.Param}} default a direct (non-plan) File with the same ".tmpl"
	// source would use. FilePayload.TemplateData is JSON-compatible data
	// supplied by WithTemplateData (schema v12). FilePayload.ValidationBin
	// and FilePayload.ValidationArgs are an optional file validator argv
	// (schema v18); ValidationArgs contains CandidatePath, which
	// destination apply replaces with a private staged filename before
	// starting ValidationBin.

	// Blob is a sidecar blob id/path for KindSyncDir (or large KindFile content).
	Blob string `json:"blob,omitempty"`
	// SourceDir and Glob (KindSyncDir-exclusive) moved onto SyncDirPayload
	// (task 9e2, Layer 2's fifth slice — see SyncDirPayload's own doc
	// comment in op_payload.go and docs/design/plan.md's "Task 9e2" section, both
	// of which agree with 9e2's own landed commit message; this comment
	// previously said "fourth", which was 8e2's ordinal, not 9e2's).
	// Field docs (unchanged from here):
	//
	// SyncDirPayload.SourceDir is the recipe's declared source directory
	// for KindSyncDir (for the glob flavor, the declared glob pattern's
	// directory). Apply passes it to the synced tree so .tmpl files inside
	// render {{.Param}} from the stable declared identity
	// ("source_dir/relative entry path") instead of the ephemeral
	// blob-extraction path, which changes every plan run. Empty on plans
	// recorded before schema v6: apply then keeps the blob-path Param
	// (pre-v6 behavior).
	//
	// SyncDirPayload.Glob (schema v24, VersionSyncDirGlob) marks a
	// KindSyncDir op recorded from WithSourceGlob: its blob is the flat set
	// of counting glob matches, not a tree. Apply then installs the blob's
	// entries by basename and, with Prune, removes only regular files
	// directly under Path that are not among them — subdirectories,
	// symlinks and other non-regular entries are left alone, exactly like
	// the direct WithSourceGlob path (Rex prune_dir). Without Glob, Prune
	// has tree semantics and removes every entry with no counterpart in the
	// blob. Plans recorded before v24 carry no glob field and keep tree
	// semantics.

	// Prune removes destination entries not present in the sync source
	// (glob semantics when SyncDirPayload.Glob is set, tree semantics
	// otherwise). Unlike FileMode/SourceDir/Glob, Prune did NOT move onto
	// SyncDirPayload during task 9e2's migration: KindDir genuinely shares
	// it with identical meaning — a plain "dir" op also prunes its own
	// managed destination (see resource/dir/planwire.go's dirHandler,
	// which reads and writes Prune exactly like syncDirHandler does) — so
	// the "exclusive to one kind vs. shared by 2+" rule (this file's Op
	// doc comment, and op_payload.go's own) keeps it flat here, the same
	// way w62's Layer 1 SyncPayload (resource/dir/payload.go) already kept
	// Prune flat on resource.PlanDraft instead of its own SyncPayload for
	// the identical reason. Task 9e2's own annotation history records
	// verifying this by grepping every Op{...Prune...} literal and every
	// op.Prune read in the repo before assuming otherwise.
	Prune bool `json:"prune,omitempty"`
	// Absent marks NoFile / NoDir / NoLink / NoPackage style removal.
	Absent bool `json:"absent,omitempty"`
	// IfExists (schema v33, the IfExists option) skips a KindFile,
	// KindEnsureFile, KindDir or KindSyncDir op when the destination has
	// nothing at Path.
	IfExists bool `json:"if_exists,omitempty"`
	// Parents (schema v33, WithParents) creates the missing directories above
	// the Path of a KindFile or KindEnsureFile op.
	Parents bool `json:"parents,omitempty"`
	// Latest (KindPackage-exclusive, schema v10) moved onto PackagePayload
	// (task 5e2, "Layer 2" of the PlanDraft/Op god-struct split — see
	// docs/design/plan.md, "The PlanDraft/Op split"). Field doc (unchanged):
	// PackagePayload.Latest marks KindPackage as configured with IsLatest:
	// destination apply must run the backend's upgrade-check path (dnf
	// update / pkg upgrade / pkg_add -u / pkgin install) instead of a plain
	// install, even when the package is already present.

	// AddLines, RemoveLines, KeyedLines, AddLine and RemoveLine
	// (KindFile-exclusive) also moved onto FilePayload (task ae2). Field
	// docs (unchanged from here): FilePayload.AddLines appends lines to a
	// file when missing (line-in-file), in order. FilePayload.RemoveLines
	// removes matching lines from a file, in order. FilePayload.KeyedLines
	// (schema v23, VersionKeyedLines) are WithKeyedLine edits, applied
	// after RemoveLines and before AddLines: each replaces the first line
	// starting with its key in place, drops every further one, and is
	// appended when none exists. An older destination would ignore the
	// field and leave the legacy line (or skip the whole edit), so it must
	// refuse v23 at the header gate. FilePayload.AddLine and
	// FilePayload.RemoveLine are accepted when applying pre-v14 plans;
	// current recording never sets them (resource.PlanDraft has no singular
	// fields), they stay on the wire type only so old recorded plans decode
	// and apply. FilePayload.Blocks (schema v27, VersionBlocks) are
	// WithBlock managed blocks, applied before every other line edit.

	// Name is a package name, command registry name, file resource identity,
	// or similar label. For a named KindFile it keeps the resource ID stable
	// independently of Path, which remains the destination to manage.
	Name string `json:"name,omitempty"`
	// Env is extra environment for KindCommand and KindPackage.
	Env map[string]string `json:"env,omitempty"`
	// Bin, Args, Dir, Creates, Unless and OnlyIf (task 7e2, Layer 2's third
	// slice) moved onto CommandPayload (op_payload.go), set on Payload
	// below: they are exclusive to KindCommand. See CommandPayload's own
	// field docs.

	// Command is the crontab command for KindCron, and the companion
	// oneshot .service ExecStart command for KindSystemdTimer: two kinds
	// genuinely sharing one "the command to run" meaning, so it stays a
	// core field rather than moving onto either kind's own OpPayload (see
	// resource/draft.go's identical note about resource.PlanDraft.Command).
	Command string `json:"command,omitempty"`

	// User selects systemd --user for KindTimer / KindDaemonReload / KindService / KindSystemdTimer.
	User bool `json:"user,omitempty"`
	// Restart restarts KindService / KindTimer / KindSystemdTimer once when
	// it is already running.
	Restart bool `json:"restart,omitempty"`
	// Reload reloads KindService once when it is already running
	// (no restart fallback).
	Reload bool `json:"reload,omitempty"`
	// EnableOnly skips runtime actions for KindService (schema v29),
	// KindTimer / KindSystemdTimer (enable/disable only).
	EnableOnly bool `json:"enable_only,omitempty"`
	// IfChanged gates the op's mutating action on watched dependency
	// outcomes (schema v2 for KindDaemonReload; schema v11 extended the
	// field to KindCommand, KindService, and KindTimer): a gated command is
	// skipped entirely, a service/timer's restart/reload action is held,
	// and a daemon-reload is skipped, unless one of the Watch ids reported
	// a change during this apply. Change reports are chunk-local: the
	// controller-side ValidateChangeGates pre-flight refuses gated ops
	// whose watch ids are recorded in another privilege chunk.
	IfChanged bool `json:"if_changed,omitempty"`
	// Watch lists resource ids consulted when IfChanged is set.
	Watch []string `json:"watch,omitempty"`

	// Sensitive (schema v22, VersionSensitive) marks an op whose payload —
	// content_b64 or its blob, template_data, member content, lines, argv,
	// environment — holds secret material. The controller sets it while
	// recording, when the op contains a value resolved through the secret
	// provider (api.ResolveSecret, MustSecret, OptionalSecret, SecretFile),
	// or when the recipe declared the payload secret with
	// options.WithSensitive (transformed values, synced trees).
	// It is not protection by itself: the payload stays in clear text (base64
	// is an encoding, not encryption). What it changes: `gonf plan -stdout`
	// refuses the plan unless explicitly asked, the redacted preview
	// withholds every payload string of the op, a failing file or config_set
	// validator's output and a file's (or synced tree entry's) template
	// error details are withheld, a command's argv is withheld from its log
	// lines and dry-run description and its output from its failure, a
	// failing package-manager run reports only its output sizes (a failing
	// crontab run does so for every cron op), and a push refuses to stage
	// the op's blob where a less privileged user could read it. It does not
	// hide argv from the destination's process list, or content the op
	// writes (a crontab line, a file). Recording refuses a strong secret
	// (8+ bytes, not word-like) in the op's identity; a weak one there only
	// marks the op and stays visible in destination logs.
	Sensitive bool `json:"sensitive,omitempty"`

	// Elevate marks ops from a Privileged() task (or WithElevate command).
	// Controllers use this to split apply into user vs sudo/doas gonf invocations.
	Elevate bool `json:"elevate,omitempty"`

	// Members, Validators, Chroot, StagingDir (KindConfigSet-exclusive) and
	// Member (KindConfigSetMember-exclusive) moved onto
	// ConfigSetPayload/ConfigSetMemberPayload (task 8e2, "Layer 2" of the
	// PlanDraft/Op god-struct split — see docs/design/plan.md, "The PlanDraft/Op
	// split"; and CronPayload's doc comment in op_payload.go for why the
	// wire itself is unaffected). Field docs (unchanged from here):
	// ConfigSetPayload.Members are the files of a KindConfigSet op, in
	// declaration order (schema v21); content may reference other members'
	// staged or live paths through gonf-owned tokens, see ConfigMember.
	// ConfigSetPayload.Validators are the argv commands a KindConfigSet op
	// runs, in order, against the complete staged candidate set before any
	// live write. ConfigSetPayload.Chroot is the optional chroot directory
	// every KindConfigSet member and its staging directory must live under;
	// chroot-relative member tokens are rendered relative to it.
	// ConfigSetPayload.StagingDir is the KindConfigSet directory that
	// receives the private staging directory (empty means the members'
	// deepest common directory). ConfigSetMemberPayload.Member is the
	// member key of a KindConfigSetMember op; the op's Name is the owning
	// set's name.

	// Deps lists the resource IDs (op IDs such as "File[/etc/foo]") this op
	// depends on, recorded from the resource DependsOn option. Plan apply
	// topologically sorts resource ops by deps within each contiguous run
	// between control ops; ops are never reordered across when_*
	// boundaries. Parent-directory edges (pathdeps.go) are inferred from
	// Path at apply time and never recorded here, so they do not change the
	// plan bytes and the ValidateChunks pre-flight never sees them.
	Deps []string `json:"deps,omitempty"`

	// All is the conjunctive predicate list for KindWhenBegin.
	All []Predicate `json:"all,omitempty"`
	// Require, on KindWhenBegin, turns the block into a requirement: when
	// the block's enclosing scope is active but All does not hold, Apply
	// refuses with this human-readable requirement (plus the host GOOS)
	// instead of skipping the body. A requirement's own predicates and every
	// when_begin enclosing it must be host facts (goos, profile,
	// hostname_contains); a requirement under path_exists or any other
	// condition is refused at record time (ValidateChunks) and by Apply's
	// pre-check. Because host facts cannot change during an apply, Apply
	// decides every requirement before the first mutation, so a refused plan
	// — dry run included — writes and predicts nothing. Schema version 20.
	Require string `json:"require,omitempty"`

	// Payload holds the fields exclusive to Op's own Kind (task yd2, "Layer
	// 2"): nil for a control kind, KindEnsureFile, or a kind that has not
	// migrated any field off Op yet, otherwise a concrete type from
	// op_payload.go (CronPayload for KindCron, SystemdTimerPayload for
	// KindSystemdTimer, UserPayload for KindUser; task 5e2 added LinkPayload
	// for KindLink, LinkIfExistsPayload for KindLinkIfExists, and
	// PackagePayload for KindPackage; task 7e2 added CommandPayload for
	// KindCommand; task 8e2 added ConfigSetPayload/ConfigSetMemberPayload;
	// task 9e2 added SyncDirPayload; task ae2 added FilePayload for
	// KindFile only — see FilePayload's own doc comment for why
	// KindEnsureFile does not also get one). This per-task narrative is
	// historical color, not the authoritative inventory, and it has fallen
	// behind a landed migration before (task qf2); OpPayloadExamples()
	// (below in op_payload.go) is the single, current, exhaustive
	// Kind-to-payload-type mapping — the same one TestWirePayloadTagsMatch,
	// api's TestOpFieldClassesAreExhaustive and payloadFieldOwners (task
	// 2f2) already trust — so check it, not this paragraph, when in doubt.
	// It is
	// json:"-" because Op never marshals itself by default reflection — see
	// MarshalJSON/UnmarshalJSON below — but api's secret-scan reflection
	// walkers (scanOpStrings and redactOpStrings) still reach its fields:
	// each special-cases the "Payload" field by name and descends into it
	// at the SAME path its fields had on the wire, since that is where
	// they still sit (see api/secret_fields.go).
	Payload OpPayload `json:"-"`
}

// MarshalJSON produces the exact flat JSON plan.Op always has, by merging
// Op's core fields with Payload's kind-exclusive ones onto a wireOp and
// marshaling that (see wire.go's doc comment for why this keeps the wire
// byte-for-byte identical to before task yd2's split).
//
// toWire (op_payload.go, task cg2) refuses before merging anything when
// op.Payload's concrete type does not belong to op.Op's own kind — the
// encode-side mirror of UnmarshalJSON's checkForeignPayload refusal below —
// so that error, not a mismatched wire line, is what a caller sees.
func (op Op) MarshalJSON() ([]byte, error) {
	w, err := op.toWire()
	if err != nil {
		return nil, err
	}
	normalizeWire(&w)
	return json.Marshal(w)
}

// UnmarshalJSON is MarshalJSON's mirror: decode the flat JSON into a
// wireOp (one json.Unmarshal reaches every field, core and
// kind-exclusive alike, exactly as it always has), normalize it, refuse a
// line carrying a foreign-kind field (checkForeignPayload, op_payload.go —
// task 2f2; see its doc comment for why this must refuse rather than let
// payloadFromWire silently drop such a field), then split it into Op's
// core fields plus a concrete Payload built by payloadFromWire.
func (op *Op) UnmarshalJSON(data []byte) error {
	var w wireOp
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	normalizeWire(&w)
	if err := checkForeignPayload(w); err != nil {
		return err
	}
	*op = fromWire(w)
	return nil
}
