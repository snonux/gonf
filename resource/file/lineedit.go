package file

// Line edits (WithLine(s)/WithoutLine(s)/WithKeyedLine): accumulating the
// requested lines and applying them to the file's current content. The non-blocking read of
// that content lives in read.go; the write goes through ensureFile
// (checksum.go) like every other content change.

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/resource"
)

func (f *File) lineEdit() bool {
	return len(f.addLines.list) != 0 || len(f.removeLines.list) != 0 || len(f.keyedLines) != 0 || len(f.blocks) != 0
}

// lineResult is what the line edits make of the current file.
type lineResult struct {
	path    string
	content []byte
	// noop reports a missing file of which only lines were to be removed:
	// they are absent already, so nothing is written.
	noop bool
	// current describes the file the edits started from (through a symlink:
	// its target); nil when it does not exist yet.
	current os.FileInfo
}

// applyLineEdit reads the file, edits its lines and writes the result. An
// existing file keeps the mode and ownership the recipe did not name
// (keepAttributes); only a file the edit creates gets build's defaults.
func (f *File) applyLineEdit() error {
	edit, err := f.resolveLine()
	if err != nil {
		return fmt.Errorf("failed to resolve line edits for %s: %w", f.path, err)
	}
	if edit.noop {
		logger.Debug("no line edits needed for missing file %s", edit.path)
		resource.Note(f.reportID(edit.path), resource.StatusSkipped)
		return nil
	}
	if edit.current == nil {
		return f.ensureValidatedFile(edit.path, edit.content)
	}
	if err := f.keepAttributes(edit.current); err != nil {
		return err
	}
	return f.keptOwnerHint(edit.current, f.ensureValidatedFile(edit.path, edit.content))
}

// lineSet is an ordered list of distinct, non-empty lines: the lines of one
// kind of whole-line edit in declaration order. The zero value is empty.
type lineSet struct {
	list []string
	seen map[string]struct{}
}

// newLineSet returns the set of lines.
func newLineSet(lines []string) lineSet {
	var s lineSet
	s.add(lines...)
	return s
}

// add appends the lines not in s yet, skipping empty ones.
func (s *lineSet) add(lines ...string) {
	if s.seen == nil {
		s.seen = make(map[string]struct{}, len(lines))
	}
	for _, line := range lines {
		if line == "" || s.has(line) {
			continue
		}
		s.seen[line] = struct{}{}
		s.list = append(s.list, line)
	}
}

// has reports whether line is in s.
func (s *lineSet) has(line string) bool {
	_, ok := s.seen[line]
	return ok
}

// resolveLine applies WithBlock, then WithoutLine, then WithKeyedLine, then
// WithLine to the lines of the on-disk file, in that order. Blocks go first so that the
// other edits only ever see the block's declared lines, which validateBlocks
// keeps disjoint from them: a stale line inside an old block region is
// replaced before a WithoutLine or keyed edit could act on it, so one pass
// converges. The result is a noop when the file is missing and only removal
// was requested (already absent — nothing to write); a missing file with
// blocks, keyed or added lines is created holding exactly those lines. A
// non-regular, non-symlink entry at the target (planted FIFO, socket, device
// node, directory) is a loud user error naming the path and the entry type
// — line edits manage regular files, and unlike the content path there is no
// "replace with new content" semantics to fall back on; see readForLineEdit.
//
// The rebuilt content is joined with term, the file's own dominant line
// terminator (see currentLines/dominantTerminator), instead of a hard-coded
// "\n": otherwise a CRLF-terminated shared file would be silently rewritten
// to LF by any keyed/added/removed-line edit, breaking
// docs/design/file-dir-link.md's "every other line ... left alone" promise for line
// endings too (task bc2 finding (a)). A brand-new file (missing before this
// edit) is written with "\n", matching the prior behavior.
func (f *File) resolveLine() (lineResult, error) {
	path := f.path
	lines, term, current, err := f.currentLines(path)
	if err != nil {
		return lineResult{}, err
	}
	result := lineResult{path: path, current: current}
	if current == nil && len(f.keyedLines) == 0 && len(f.addLines.list) == 0 && len(f.blocks) == 0 {
		result.noop = true
		return result, nil
	}
	if err := refuseNestedBlocks(lines, f.blocks); err != nil {
		return lineResult{}, fmt.Errorf("file %s: %w", path, err)
	}
	for _, block := range f.blocks {
		if lines, err = applyBlock(lines, block); err != nil {
			return lineResult{}, fmt.Errorf("file %s: %w", path, err)
		}
	}

	kept := make([]string, 0, len(lines)+len(f.keyedLines)+len(f.addLines.list))
	for _, line := range lines {
		if !f.removeLines.has(line) {
			kept = append(kept, line)
		}
	}
	kept = applyKeyedLines(path, kept, f.keyedLines)
	kept = appendMissingLines(kept, f.addLines.list)

	result.content = []byte{}
	if len(kept) != 0 {
		result.content = []byte(strings.Join(kept, term) + term)
	}
	return result, nil
}

// appendMissingLines appends every line of add that lines does not hold yet.
func appendMissingLines(lines, add []string) []string {
	if len(add) == 0 {
		return lines
	}
	present := make(map[string]struct{}, len(lines))
	for _, line := range lines {
		present[line] = struct{}{}
	}
	for _, line := range add {
		if _, ok := present[line]; !ok {
			lines = append(lines, line) // add holds no line twice (lineSet)
		}
	}
	return lines
}

// currentLines returns the file's lines, its dominant line terminator (see
// dominantTerminator) and the info of the file they were read from. info is
// nil exactly when the file does not exist: that, and not a nil lines slice
// (an existing empty file has none either), is how a caller tells a missing
// file from an empty one.
func (f *File) currentLines(path string) (lines []string, term string, info os.FileInfo, err error) {
	raw, info, err := readForLineEdit(path)
	if err != nil {
		// errors.Is, not os.IsNotExist: the raw os error is wrapped on the
		// way out of readForLineEdit, and os.IsNotExist does not unwrap %w
		// chains.
		if errors.Is(err, os.ErrNotExist) {
			return nil, "\n", nil, nil
		}
		return nil, "", nil, err
	}
	lines = []string{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	// No line of an existing file may be too long to edit: the default
	// 64 KiB token limit would refuse every line edit of a file holding one
	// longer line. A line is never longer than the whole file.
	scanner.Buffer(make([]byte, 0, bufio.MaxScanTokenSize), len(raw)+1)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		return nil, "", nil, fmt.Errorf("failed to scan file %s: %w", path, err)
	}
	return lines, dominantTerminator(raw), info, nil
}

// dominantTerminator reports the line terminator raw predominantly uses:
// "\r\n" when raw has strictly more CRLF line endings than bare LF ones,
// else "\n". A bare LF is one not immediately preceded by "\r" (bufio's
// ScanLines already strips the CR from a CRLF line when currentLines scans
// raw, so nothing downstream of this needs to know which terminator any
// individual line originally had — the whole file is written back with one,
// uniform terminator). A file with no line breaks, or with equally many of
// each, keeps "\n". A mixed-ending file's minority-style lines are therefore
// normalized to the majority style, same as a homogeneously-terminated file
// keeps its own terminator; see docs/design/file-dir-link.md's keyed-line section.
func dominantTerminator(raw []byte) string {
	crlf := bytes.Count(raw, []byte("\r\n"))
	lf := bytes.Count(raw, []byte("\n")) - crlf
	if crlf > lf {
		return "\r\n"
	}
	return "\n"
}

// applyKeyedLines gives each edit ownership of the lines starting with its
// Key: the first is replaced in place by edit.Line (so the setting keeps its
// position among comments and neighbouring settings), every further one is
// dropped, and edit.Line is appended when none exists.
//
// The match tolerates leading whitespace: a line is owned when edit.Key
// prefixes it after stripping leading spaces/tabs (strings.TrimLeft(line, "
// \t")), so an administrator's indented hand edit, or a line accidentally
// indented by an earlier tool, is still recognized instead of being left
// alone beside a newly appended, conflicting line (task bc2 finding (b)).
// The match stays literal otherwise: extra *internal* whitespace (e.g.
// "export  PKG_PATH=old" with two spaces) and case differences (e.g.
// "EXPORT PKG_PATH=old") are NOT tolerated and are therefore left in place,
// untouched, with edit.Line appended as a second, conflicting line — safely
// normalizing those would need real parsing (word-splitting, case folding a
// key that might itself be case-sensitive shell syntax) this feature does
// not attempt; see docs/design/file-dir-link.md's keyed-line section, which
// documents the gap. An owned, indented line is replaced by edit.Line
// unindented: the key now owns the line's position, not its original
// indentation.
//
// A plain replace (the owned line's value converging to a new one) is the
// common, expected case and stays at Info. A drop is different: it deletes
// a line the key did not narrowly target — declaration-time validation
// (validateKeyedLines) only checks that key/line are shaped correctly, not
// that key is specific enough for THIS file's actual content, so a key that
// is accidentally too broad (e.g. "export " instead of "export
// PKG_PATH=") silently destroys unrelated administrator-written lines that
// merely happen to share the prefix. That must be visible even under
// `-quiet` (which lowers the level to Warn, see internal/logger, so Info
// and below are suppressed), so a drop is logged at Warn instead, naming the
// key and the counts but never the dropped text: a line may hold a value
// that is not necessarily marked sensitive the way a secret-bearing op is,
// so it would not go through gonf's redaction. The dropped lines' text is
// only ever logged at Debug, for local recoverability, never at Warn or
// Info.
//
// The drop is not counted or surfaced separately from an ordinary edit:
// like WithLine/WithoutLine, it relies on ensureFile's content comparison
// against the file's previous content to note the resource StatusChanged
// (a drop always changes the produced content, since it removes a line),
// which is how it reaches the apply summary ("N changed") that an operator
// reviewing output actually reads, rather than only the log.
//
// All edits share one pass over lines. That is the same as one pass per
// edit, because validateKeyedLines guarantees that no key prefixes another
// and that every Line starts with its own key: no line has two owners, and
// no edit's Line is owned by a different edit.
func applyKeyedLines(path string, lines []string, edits []resource.KeyedLine) []string {
	if len(edits) == 0 {
		return lines
	}
	owners := newKeyOwners(edits)
	results := make([]keyedResult, len(edits))
	out := make([]string, 0, len(lines)+len(edits))
	for _, line := range lines {
		i, owned := owners.find(strings.TrimLeft(line, " \t"))
		if !owned {
			out = append(out, line)
			continue
		}
		r := &results[i]
		if r.found {
			r.dropped = append(r.dropped, line)
			continue
		}
		r.found = true
		if line != edits[i].Line {
			r.replaced++
		}
		out = append(out, edits[i].Line)
	}
	for i, r := range results {
		if !r.found {
			out = append(out, edits[i].Line)
		}
		logKeyedLineResult(path, edits[i].Key, r.replaced, len(r.dropped), r.dropped)
	}
	return out
}

// keyedResult is what applyKeyedLines did for one edit.
type keyedResult struct {
	found    bool
	replaced int
	dropped  []string
}

// keyOwners finds the edit owning a line by binary search: the edits'
// indexes sorted by key.
type keyOwners struct {
	edits []resource.KeyedLine
	order []int
}

func newKeyOwners(edits []resource.KeyedLine) keyOwners {
	order := make([]int, len(edits))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return strings.Compare(edits[a].Key, edits[b].Key) })
	return keyOwners{edits: edits, order: order}
}

// find returns the index of the edit whose key prefixes trimmed. Only the
// greatest key not above trimmed can: every string between a prefix of
// trimmed and trimmed itself starts with that prefix, and no key prefixes
// another (validateKeyedLines).
func (o keyOwners) find(trimmed string) (int, bool) {
	at, exact := slices.BinarySearchFunc(o.order, trimmed, func(i int, s string) int {
		return strings.Compare(o.edits[i].Key, s)
	})
	if !exact {
		at--
	}
	if at < 0 || !strings.HasPrefix(trimmed, o.edits[o.order[at]].Key) {
		return 0, false
	}
	return o.order[at], true
}

// logKeyedLineResult reports an applyKeyedLines edit's outcome, phrased by mode:
// resolveLine (and therefore applyKeyedLines) runs before ensureFile's
// dry-run gating (checksum.go), so under `gonf -n` nothing downstream of
// this call actually writes the file — logging the present tense there
// would claim a change dry-run never makes (task bc2 finding (c)). This
// follows the same present/"would ..." distinction resource.Mutate's
// dryRunPrefix draws for every other resource kind's mutation, without
// going through Mutate itself: a keyed-line drop/replace is not gated as
// its own mutation, only as part of the file's eventual content write.
//
// A drop logs at Warn (visible even under -quiet) naming the key and counts
// but never the dropped text (see applyKeyedLines' doc comment); a plain
// replace logs at Info; an edit that changed nothing (already converged, or
// a fresh append with nothing to report) logs nothing.
func logKeyedLineResult(path, key string, replaced, dropped int, droppedLines []string) {
	verb, dropVerb := "replaces", "drops"
	if resource.DryRun() {
		verb, dropVerb = "would replace", "would drop"
	}
	switch {
	case dropped != 0:
		logger.Warn("file %s: keyed line %q %s %d and %s %d existing line(s); a drop deletes content the key matched but did not own — check whether %q is narrow enough for this file", path, key, verb, replaced, dropVerb, dropped, key)
		logger.Debug("file %s: keyed line %q dropped line(s): %q", path, key, droppedLines)
	case replaced != 0:
		logger.Info("file %s: keyed line %q %s %d existing line(s)", path, key, verb, replaced)
	}
}

// validateLines refuses a WithLine/WithoutLine line holding a line break:
// the file is compared line by line, so such a "line" would never be found,
// and a WithLine one would be appended again by every apply.
func (f *File) validateLines(path string) error {
	for _, line := range slices.Concat(f.addLines.list, f.removeLines.list) {
		if strings.ContainsAny(line, "\r\n") {
			return fmt.Errorf("file %s: WithLine/WithoutLine %q must not contain a line break; pass each line on its own", path, line)
		}
	}
	return nil
}

// validateKeyedLines refuses WithKeyedLine declarations whose ownership is
// ambiguous or cannot converge (see opt.WithKeyedLine): an empty key, a key
// starting with whitespace (applyKeyedLines' match strips a matched line's
// own leading whitespace, so such a key could never match and would append
// a duplicate line on every apply), a line not starting with its key or
// spanning lines, one key declared with two different lines or prefixing
// another key, and a WithLine/WithoutLine line the key would also own.
func (f *File) validateKeyedLines(path string) error {
	var whole, trimmed []string
	if len(f.keyedLines) != 0 {
		// Trimmed once for all keys.
		whole = slices.Concat(f.addLines.list, f.removeLines.list)
		trimmed = make([]string, len(whole))
		for i, line := range whole {
			trimmed[i] = strings.TrimLeft(line, " \t")
		}
	}
	for i, edit := range f.keyedLines {
		if err := validateKeyedLine(edit); err != nil {
			return fmt.Errorf("file %s: %w", path, err)
		}
		for _, other := range f.keyedLines[i+1:] {
			if other.Key == edit.Key {
				return fmt.Errorf("file %s: WithKeyedLine %q is declared with two different lines", path, edit.Key)
			}
			if strings.HasPrefix(other.Key, edit.Key) || strings.HasPrefix(edit.Key, other.Key) {
				return fmt.Errorf("file %s: WithKeyedLine keys %q and %q overlap; one line must have one owner", path, edit.Key, other.Key)
			}
		}
		for i, line := range trimmed {
			// Trimmed the same way applyKeyedLines' own match is (task
			// ld2): an indented WithLine/WithoutLine still starts with
			// the key once its own leading whitespace no longer counts,
			// exactly the shape the keyed line would recognize and own
			// as an existing line to replace. Without this, the two
			// edits were not caught as conflicting — WithKeyedLine
			// silently dropped the indented line as an "unowned" one
			// every apply (a permanent Warn false alarm, since content
			// converges), rather than being refused at declaration time.
			if strings.HasPrefix(line, edit.Key) {
				return fmt.Errorf("file %s: WithLine/WithoutLine %q starts with WithKeyedLine key %q, which already owns it", path, whole[i], edit.Key)
			}
		}
	}
	return nil
}

func validateKeyedLine(edit resource.KeyedLine) error {
	switch {
	case edit.Key == "":
		return fmt.Errorf("WithKeyedLine requires a non-empty key")
	case edit.Key != strings.TrimLeft(edit.Key, " \t"):
		// applyKeyedLines' match strips a candidate line's OWN leading
		// whitespace before comparing it against edit.Key (see its doc
		// comment); if edit.Key itself starts with a space/tab, the
		// trimmed line can never carry that leading-whitespace prefix, so
		// "found" is never true and edit.Line is appended as a brand-new
		// line on every single apply — unbounded duplicate-line growth,
		// with nothing logged (logKeyedLineResult only logs a replace or a
		// drop, never a plain append). Refused here instead of only at
		// apply time, matching every other WithKeyedLine convergence rule.
		return fmt.Errorf("WithKeyedLine %q: the key must not start with whitespace; the match strips a line's own leading whitespace, so an indented key can never match and the edit never converges", edit.Key)
	case strings.ContainsAny(edit.Line, "\r\n"):
		return fmt.Errorf("WithKeyedLine %q: the line must not contain a line break", edit.Key)
	case !strings.HasPrefix(edit.Line, edit.Key):
		return fmt.Errorf("WithKeyedLine %q: the line must start with its key, or the edit never converges", edit.Key)
	}
	return nil
}
