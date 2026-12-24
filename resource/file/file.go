// Package file implements the file resource: regular files from literal
// content or a source file, with optional template rendering.
//
// Layout: file.go holds the File type, its option setters, build, identity,
// the apply dispatch and the Present/Ensure constructors. The rest is split
// by responsibility: template.go (content resolution and rendering for a
// destination-rendered File), render.go (controller-side
// RenderTemplate/RenderTemplateFile, for a recipe that must fully resolve
// content before it becomes a File resource — see RenderTemplate's doc
// comment), lineedit.go (WithLine(s)/WithoutLine(s)/WithKeyedLine), blockedit.go
// (WithBlock), read.go
// (non-blocking reads of existing and source content), checksum.go (atomic
// content writes), validation.go (WithValidation candidates), attributes.go
// (mode and ownership), ensure.go (absence and EnsureFile), planwire.go (plan draft,
// ToOp and plan apply) and target.go (unregistered Target for composites).
//
// Safety: RenderTemplate and RenderTemplateFile (render.go) return a raw,
// unredacted error on a parse or execute failure unless an ErrorRedactor is
// installed with SetErrorRedactor — a returned error may otherwise quote
// the rendered template or its data verbatim, including a resolved secret
// value. api installs the secret registry as that redactor at init
// (api/secret_provider.go), which is what makes api.RenderTemplate, this
// package's one production caller, safe. A caller that links this package
// directly without also linking api, or that calls
// RenderTemplateFile/RenderTemplate before any redactor is installed, gets
// the raw error — see RenderTemplateFile's doc comment, the package's
// actual leaking entry point.
package file

import (
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"

	"git.buetow.org/gonf/internal/atomicfile"
	"git.buetow.org/gonf/internal/pathtoken"
	"git.buetow.org/gonf/resource"
	"git.buetow.org/gonf/resource/embed"
	opt "git.buetow.org/gonf/resource/options"
)

// File reconciles a regular file's existence, content (literal, source
// file, or rendered template), mode, ownership, and optional line edits.
//
// It embeds embed.Sensitivity (the WithSensitive option): sensitive content
// is secret material, so a failing validator's output and template
// parse/execute details are withheld from errors, since either can quote
// the content. Plan apply sets it from a sensitive file op
// (plan.Op.Sensitive) by passing WithSensitive.
type File struct {
	embed.DependsOn
	embed.Absence
	embed.Existing
	embed.Sensitivity
	embed.Misuse
	resource resource.Resource
	name     string
	path     string
	content  string
	source   string // bare path, no "source://" prefix
	// contentSet marks that WithContent or WithSource was called explicitly,
	// even with an empty value (WithContent("") or a source resolving to
	// zero bytes). It distinguishes legitimately empty content from a File
	// with neither configured, mirroring userSet/groupSet below.
	contentSet bool
	// param, when set, overrides the {{.Param}} value rendered into
	// template content (opt.WithParam). Callers that know a more stable
	// identity than this resource's mechanical source path — dir's tree
	// copies on the plan path, which would otherwise derive the ephemeral
	// blob-extraction path — use it; unset, Param stays the derived default.
	param string
	// template forces shouldRenderTemplate to report true regardless of any
	// ".tmpl" suffix on path/source (opt.WithTemplate). Plan apply sets it on
	// the destination-side File built from a file op recorded with
	// template:true: by then the wire content_b64/blob is raw template text
	// with no source set and a path already stripped of ".tmpl" (planDraft
	// records the stripped targetPath), so neither suffix check would fire
	// on its own.
	template bool
	// templateData is the JSON encoding of the WithTemplateData value, taken
	// by SetTemplateData; templateDataErr is the encoding error when that
	// value is not JSON-compatible. Encoding once at option time means a
	// recipe mutating or reusing its value afterwards changes neither the
	// plan draft (lowered later by api.Apply) nor a direct render.
	templateData    []byte
	templateDataErr error
	templateDataSet bool
	// templateFacts feeds {{.Gonf.*}}: plan apply sets it to the plan's
	// facts (ensureWithFacts) so -profile is honored; nil means "detect
	// locally", which only a template render does (facts), because it reads
	// the hostname and /etc/os-release.
	templateFacts *templateFacts
	// defaultUID is the uid of build()'s default owner, so that applying the
	// default ownership needs no user database lookup.
	defaultUID string
	// ids caches the resolved ownership (ownerIDs) for the rest of one apply.
	ids *atomicfile.Owner
	// batch, when set, shares owner lookups and directory syncs between the
	// files of one synced directory (Batch).
	batch       *Batch
	user        string
	group       string
	userSet     bool // WithOwner was called explicitly (build()'s default does not count)
	groupSet    bool // WithGroup was called explicitly (build()'s default does not count)
	addLines    lineSet
	removeLines lineSet
	// keyedLines are the WithKeyedLine edits in declaration order; exact
	// repeats are dropped, conflicts are refused by validateKeyedLines.
	keyedLines []resource.KeyedLine
	// blocks are the WithBlock managed blocks in declaration order; exact
	// repeats are dropped, conflicts are refused by validateBlocks.
	blocks          []resource.Block
	mode            os.FileMode
	modeSet         bool
	preserveContent bool
	validationBin   string
	validationArgs  []string
	validationSet   bool
	// live is the WithLiveValidation check (live.go), nil without one.
	live *resource.PlanArgv
	// syntaxCheck and parents are set by WithSyntaxCheck and WithParents
	// (script.go).
	syntaxCheck bool
	parents     bool
	// resetsAttributes is set for the line edits of an older plan
	// (resetAttributes).
	resetsAttributes bool
}

// SetName implements opt.Named. It overrides this resource's identity but
// never its on-disk target path.
func (f *File) SetName(name string) { f.name = name }

// SetContent implements opt.Contented. Setting literal content clears any
// previously configured source, as the two are mutually exclusive.
func (f *File) SetContent(content string) {
	f.content = content
	f.source = ""
	f.contentSet = true
}

// SetSource implements opt.Sourced. Setting a source clears any previously
// configured literal content, as the two are mutually exclusive.
func (f *File) SetSource(source string) {
	f.source = source
	f.content = ""
	f.contentSet = true
}

// SetParam implements opt.Paramable. It overrides the {{.Param}} value used
// when rendering template content; the default remains the derived source
// path (or literal content).
func (f *File) SetParam(param string) { f.param = param }

// SetTemplate implements opt.Templateable. It forces shouldRenderTemplate to
// report true even when neither path nor source ends in ".tmpl" — see the
// template field comment for why plan apply needs this.
func (f *File) SetTemplate() { f.template = true }

// SetTemplateData implements opt.TemplateDataable. Template data always
// implies template rendering, including for literal content without .tmpl.
// The value is JSON-encoded here, once (see the templateData field); an
// encoding error is kept and reported by the render or the plan lowering.
func (f *File) SetTemplateData(data any) {
	f.templateData, f.templateDataErr = json.Marshal(data)
	f.templateDataSet = true
	f.template = true
}

// SetValidation implements opt.Validatable. The arguments are copied because
// callers commonly reuse List values for command declarations.
func (f *File) SetValidation(bin string, args []string) {
	f.validationBin = bin
	f.validationArgs = slices.Clone(args)
	f.validationSet = true
}

// SetAddLine implements opt.LineAddable.
func (f *File) SetAddLine(line string) {
	f.AddLines(line)
}

// SetRemoveLine implements opt.LineRemovable.
func (f *File) SetRemoveLine(line string) {
	f.RemoveLines(line)
}

// AddLines implements opt.LinesAddable.
func (f *File) AddLines(lines ...string) { f.addLines.add(lines...) }

// RemoveLines implements opt.LinesRemovable.
func (f *File) RemoveLines(lines ...string) {
	f.removeLines.add(lines...)
}

// SetKeyedLine implements opt.KeyedLineSettable. An exact repeat of an
// already declared key and line is dropped; any other overlap is left for
// build (validateKeyedLines) to refuse, naming the path.
func (f *File) SetKeyedLine(key, line string) {
	f.addKeyedLine(resource.KeyedLine{Key: key, Line: line})
}

// SetKeyedRow implements opt.KeyedRowSettable.
func (f *File) SetKeyedRow(row string) {
	f.addKeyedLine(resource.KeyedLine{Key: resource.FirstColumn(row), Line: row, Columns: true})
}

func (f *File) addKeyedLine(edit resource.KeyedLine) {
	if !slices.Contains(f.keyedLines, edit) {
		f.keyedLines = append(f.keyedLines, edit)
	}
}

// SetBlock implements opt.BlockSettable. An exact repeat of an already
// declared block is dropped; any other overlap is left for build
// (validateBlocks) to refuse, naming the path.
func (f *File) SetBlock(name string, lines []string) {
	for _, b := range f.blocks {
		if b.Name == name && slices.Equal(b.Lines, lines) {
			return
		}
	}
	f.blocks = append(f.blocks, resource.Block{Name: name, Lines: lines})
}

// SetOwner implements opt.Owner. It marks ownership as explicitly configured
// so plan recording carries it to the destination (build()'s user.Current()
// default stays unrecorded to avoid churning remote hosts to the ssh user).
func (f *File) SetOwner(user string) {
	f.user = user
	f.userSet = true
}

// SetGroup implements opt.Grouped. It marks group ownership as explicitly
// configured so plan recording carries it to the destination.
func (f *File) SetGroup(group string) {
	f.group = group
	f.groupSet = true
}

// SetMode implements opt.Moded.
func (f *File) SetMode(mode os.FileMode) {
	f.mode = mode
	f.modeSet = true
}

var (
	_ opt.LineAddable       = (*File)(nil)
	_ opt.LineRemovable     = (*File)(nil)
	_ opt.LinesAddable      = (*File)(nil)
	_ opt.LinesRemovable    = (*File)(nil)
	_ opt.KeyedLineSettable = (*File)(nil)
	_ opt.KeyedRowSettable  = (*File)(nil)
	_ opt.BlockSettable     = (*File)(nil)
	_ opt.Named             = (*File)(nil)
	_ opt.Paramable         = (*File)(nil)
	_ opt.Templateable      = (*File)(nil)
	_ opt.TemplateDataable  = (*File)(nil)
	_ opt.Validatable       = (*File)(nil)
	_ opt.LiveValidatable   = (*File)(nil)
	_ opt.SyntaxCheckable   = (*File)(nil)
	_ opt.Parentable        = (*File)(nil)
	_ opt.Existable         = (*File)(nil)
	_ opt.Sensitivable      = (*File)(nil)
	_ opt.MisuseReporter    = (*File)(nil)
)

func build(path string, opts ...opt.FileOption) (*File, error) {
	curr, err := user.Current()
	if err != nil {
		return nil, fmt.Errorf("failed to get current user for default: %w", err)
	}

	f := &File{
		path:       path,
		mode:       0o640,
		user:       curr.Username,
		group:      curr.Gid,
		defaultUID: curr.Uid,
	}

	for _, o := range opts {
		o.Apply(f)
	}
	// An option misuse (e.g. WithRestart on a file) is this build's error.
	if err := f.MisuseErr(); err != nil {
		return nil, err
	}

	if f.lineEdit() && (f.contentSet || f.source != "") {
		return nil, fmt.Errorf("file %s: WithLine(s)/WithoutLine(s)/WithKeyedLine/WithBlock cannot be combined with WithContent/WithSource", path)
	}
	if err := f.validateLines(path); err != nil {
		return nil, err
	}
	if err := f.validateKeyedLines(path); err != nil {
		return nil, err
	}
	if err := f.validateBlocks(path); err != nil {
		return nil, err
	}
	if err := f.checkLiveValidation(path); err != nil {
		return nil, err
	}
	if err := f.validateConfiguration(path); err != nil {
		return nil, err
	}

	return f, nil
}

// validateConfiguration refuses a WithValidation that cannot work: there must
// be new content to stage (a content-managed or a line-edited file), and one
// place to put the candidate's path.
func (f *File) validateConfiguration(path string) error {
	if !f.validationSet {
		return nil
	}
	if f.validationBin == "" {
		return fmt.Errorf("file %s: WithValidation requires a validator binary", path)
	}
	if f.Absent {
		return fmt.Errorf("file %s: WithValidation cannot combine with IsAbsent", path)
	}
	if !f.contentSet && !f.lineEdit() {
		return fmt.Errorf("file %s: WithValidation requires WithContent, WithSource or a line edit", path)
	}
	// A path below ${HOME} (DestHome) is absolute once the destination has
	// expanded it, which it does before it builds the file.
	if !filepath.IsAbs(f.targetPath()) && !pathtoken.LeadsWithHome(f.targetPath()) {
		return fmt.Errorf("file %s: WithValidation requires an absolute target path", path)
	}
	if _, err := validationPathComponents(f.targetPath()); err != nil {
		return fmt.Errorf("file %s: invalid validation target path: %w", path, err)
	}
	count := 0
	for _, arg := range f.validationArgs {
		if arg == opt.CandidatePath {
			count++
		}
	}
	if count != 1 {
		return fmt.Errorf("file %s: WithValidation arguments must contain CandidatePath exactly once", path)
	}
	return nil
}

// checkPreserving refuses the options that contradict EnsureFile, which never
// writes the content of an existing file.
func (f *File) checkPreserving(path string) error {
	if f.contentSet || f.lineEdit() || f.Absent || f.validationSet || f.live != nil || f.syntaxCheck {
		return fmt.Errorf("file %s: EnsureFile cannot combine WithContent/WithSource, WithLine(s)/WithoutLine(s)/WithKeyedLine/WithBlock, "+
			"WithValidation/WithLiveValidation/WithSyntaxCheck, or IsAbsent", path)
	}
	return nil
}

func (f *File) reportID(path string) string {
	if f.name != "" {
		if f.preserveContent {
			return resource.FormatID("EnsureFile", f.name)
		}
		return resource.FormatID("File", f.name)
	}
	if f.preserveContent {
		return resource.FormatID("EnsureFile", path)
	}
	return resource.FormatID("File", path)
}

func (f *File) resourceName() string {
	if f.name != "" {
		return f.name
	}
	return f.targetPath()
}

// apply performs the idempotent OS work for f without registering a
// resource.
func (f *File) apply() error {
	if f.IfExists && !f.Absent {
		path := f.targetPath()
		if missing, err := resource.SkipMissing(f.reportID(path), path); missing || err != nil {
			return err
		}
	}
	if f.live != nil && !resource.DryRun() {
		return f.convergeLive()
	}
	return f.converge()
}

// converge brings the file into the declared state, whichever way its content
// comes about.
func (f *File) converge() error {
	if f.Absent {
		return ensureAbsentWithID(f.targetPath(), f.reportID(f.targetPath()))
	}
	if f.preserveContent {
		return f.ensurePresent()
	}
	if f.lineEdit() {
		return f.applyLineEdit()
	}

	finalPath, content, err := f.resolveFromSourceOrContent()
	if err != nil {
		return fmt.Errorf("failed to resolve content for %s: %w", f.path, err)
	}

	return f.ensureValidatedFile(finalPath, content)
}

// targetPath returns the actual on-disk path f writes to. It strips a
// trailing ".tmpl" suffix from the caller-given path whenever templating was
// triggered by a ".tmpl"-suffixed source, so a source foo.conf.tmpl never
// leaves a foo.conf.tmpl behind on disk — whether that source is written via
// a direct Have/Ensure call or delegated to from a directory source-tree
// copy, since both routes go through this same function.
func (f *File) targetPath() string {
	if strings.HasSuffix(f.source, ".tmpl") {
		return strings.TrimSuffix(f.path, ".tmpl")
	}
	return f.path
}

// Ensure builds and applies the file resource described by opts, without
// registering it. Used by other resource packages (e.g. dir) to write an
// individual file without it becoming its own top-level resource.
func Ensure(path string, opts ...opt.FileOption) error {
	f, err := build(path, opts...)
	if err != nil {
		return err
	}
	return f.apply()
}

// EnsurePresent applies EnsureFile semantics without registering a resource.
// It is used by the ensure_file plan handler.
func EnsurePresent(path string, opts ...opt.FileOption) error {
	f, err := build(path, opts...)
	if err != nil {
		return err
	}
	if err := f.checkPreserving(path); err != nil {
		return err
	}
	f.preserveContent = true
	return f.apply()
}

// ensureWithFacts is Ensure for plan apply: {{.Gonf.GOOS/.Profile/.Hostname}}
// render from facts (plan.ApplyContext.Facts — what the destination's
// plan.Apply caller detected, honoring api.SetProfileOverride and the CLI
// -profile flag) instead of Ensure's own local detection, which knows
// nothing about that override. Every plan handler that writes a
// possibly-templated file must render with the plan's facts — the file
// handler through here, dir's sync_dir handler through NewBatch — so
// identical template text renders identically within one apply.
// A sensitive op's content arrives with WithSensitive among opts.
func ensureWithFacts(path string, facts templateFacts, opts ...opt.FileOption) error {
	f, err := build(path, opts...)
	if err != nil {
		return err
	}
	f.templateFacts = &facts
	return f.apply()
}

// Present registers a file resource that ensures path exists with the
// configured content, mode, and ownership, and records a plan draft for
// remote apply. A build failure (invalid option combination, option misuse)
// is recipe misuse: it is reported as a declaration error (resource.Refuse)
// and nothing is registered.
func Present(path string, opts ...opt.FileOption) resource.Resource {
	f, err := build(path, opts...)
	if err != nil {
		// build's error already names the path.
		return resource.Refuse("File", path, err)
	}

	r, ok := resource.Register("File", f.resourceName(), f, f.DependsOn.IDs...)
	f.resource = r
	if ok {
		resource.RecordPlanDraft(f.planDraft())
	}
	return f.resource
}

// PresentSecret is Present for a file whose content is exactly the secret
// bytes content (api.SecretFile): it registers the resource and records its
// draft. The mode defaults to 0600 rather than 0640; an explicit WithMode
// wins. opts must not configure the content: WithContent, WithSource,
// WithTemplate, WithTemplateData (or a ".tmpl" path, which would render the
// secret as a template), line edits and IsAbsent are recipe misuse, reported
// as a declaration error (resource.Refuse) like every other invalid option
// combination.
func PresentSecret(path string, content []byte, opts ...opt.FileOption) resource.Resource {
	f, err := buildSecret(path, content, opts...)
	if err != nil {
		return resource.Refuse("File", path, err)
	}
	r, ok := resource.Register("File", f.resourceName(), f, f.DependsOn.IDs...)
	f.resource = r
	if ok {
		resource.RecordPlanDraft(f.planDraft())
	}
	return f.resource
}

// buildSecret is PresentSecret's checked core. The caller's options are
// first applied to a bare probe File, only to see whether they touch the
// content; the real File is then built with the secret as its content.
func buildSecret(path string, content []byte, opts ...opt.FileOption) (*File, error) {
	probe := &File{path: path}
	for _, o := range opts {
		o.Apply(probe)
	}
	if err := probe.MisuseErr(); err != nil {
		return nil, err
	}
	if probe.contentSet || probe.shouldRenderTemplate() || probe.lineEdit() || probe.Absent {
		return nil, fmt.Errorf("file %s: SecretFile sets the content itself; it cannot combine WithContent/WithSource, "+
			"WithTemplate/WithTemplateData or a .tmpl path, WithLine(s)/WithoutLine(s)/WithKeyedLine/WithBlock or IsAbsent", path)
	}
	f, err := build(path, append([]opt.FileOption{opt.WithContent(string(content))}, opts...)...)
	if err != nil {
		return nil, err
	}
	if !f.modeSet {
		f.mode = 0o600
	}
	// The content is a resolved secret: the scan marks the recorded op
	// anyway, and marking the File itself also withholds validator output
	// on the direct (non-plan) path.
	f.SetSensitive()
	return f, nil
}

// PresentEnsure registers an EnsureFile resource. It creates an empty file
// only when absent and otherwise preserves file content. Content, line-edit,
// validation and IsAbsent options are recipe misuse, reported as a declaration
// error (resource.Refuse).
func PresentEnsure(path string, opts ...opt.FileOption) resource.Resource {
	f, err := build(path, opts...)
	if err != nil {
		return resource.Refuse("EnsureFile", path, err)
	}
	if err := f.checkPreserving(path); err != nil {
		return resource.Refuse("EnsureFile", path, err)
	}
	f.preserveContent = true
	r, ok := resource.Register("EnsureFile", f.resourceName(), f, f.DependsOn.IDs...)
	f.resource = r
	if ok {
		resource.RecordPlanDraft(f.planDraft())
	}
	return f.resource
}

// Absent registers a file resource that ensures path does not exist.
func Absent(path string, opts ...opt.FileOption) resource.Resource {
	opts = append(slices.Clone(opts), opt.IsAbsent)
	return Present(path, opts...)
}
