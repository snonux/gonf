package resource

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/internal/pathtoken"
	"git.buetow.org/gonf/internal/pending"
)

// Status is the outcome of applying a resource.
type Status int

const (
	// StatusOK means the resource was already in the desired state.
	StatusOK Status = iota
	// StatusChanged means the resource was mutated this apply.
	StatusChanged
	// StatusSkipped means nothing ran (guard passed, target missing, ...).
	StatusSkipped
	// StatusWouldChange is StatusChanged under dry-run: apply would have
	// mutated but made no changes.
	StatusWouldChange
)

// String returns the lowercase report label of s ("ok", "changed",
// "skipped", "would-change").
func (s Status) String() string {
	switch s {
	case StatusOK:
		return "ok"
	case StatusChanged:
		return "changed"
	case StatusSkipped:
		return "skipped"
	case StatusWouldChange:
		return "would-change"
	default:
		return fmt.Sprintf("Status(%d)", int(s))
	}
}

type note struct {
	id string
	st Status
}

var (
	reportMu sync.Mutex
	dryRun   bool
	notes    []note
	// changedAt and changedNotes index the change notes (isChangeStatus) of
	// notes by position, so a change gate costs one map lookup per watched id
	// instead of a scan of the whole outcome log: changedAt holds the last
	// change note of each id, changedNotes every change note in apply order
	// (for the Directory rule, which matches by path prefix).
	changedAt    = map[string]int{}
	changedNotes []int
)

// Like the resource repository, the dry-run flag and report notes are
// process-wide DSL state and deliberately single-goroutine (recipe
// construction happens before fleet fan-out); reportMu only serializes
// individual reads and writes, nothing here is safe for concurrent
// registration/apply sessions.

// SetDryRun enables or disables dry-run mode (no mutating syscalls).
func SetDryRun(v bool) {
	reportMu.Lock()
	defer reportMu.Unlock()
	dryRun = v
}

// DryRun reports whether dry-run mode is active.
func DryRun() bool {
	reportMu.Lock()
	defer reportMu.Unlock()
	return dryRun
}

// ResetReport clears recorded outcomes. Called at the start of each Apply.
func ResetReport() {
	reportMu.Lock()
	defer reportMu.Unlock()
	notes = nil
	changedAt = map[string]int{}
	changedNotes = nil
}

// Changing announces that the resource id is about to change, right before
// its first mutating call. It is what makes a change gate survive a crash or
// a failure: the plan engine records durably which gated actions the change
// will owe, so that a later apply still runs them if this one does not get
// that far (internal/pending). Mutate and Converge announce for their
// callers; a kind that mutates by hand calls it itself, with the id it then
// notes. In a dry run nothing changes and nothing is announced.
func Changing(id string) {
	if !DryRun() {
		pending.Announce(id)
	}
}

// TrackChange remembers where an operation on id starts in the report.
// Call the returned function if the operation fails and the original state
// has been restored. Like Undone, it takes back a change even if it was only
// announced, but it never removes a note from a previous operation.
func TrackChange(id string) (undone func()) {
	reportMu.Lock()
	from := len(notes)
	reportMu.Unlock()
	return func() { undoneSince(id, from) }
}

// Undone takes back the last change of id when it was noted last, or just
// its announcement otherwise. Use TrackChange before an operation that can
// fail before noting anything and follow another change of the same id.
//
// An earlier change of the same id in this apply stands, and so does what the
// gates owe for it: the same file can be declared in two tasks.
func Undone(id string) {
	undoneSince(id, 0)
}

func undoneSince(id string, from int) {
	if !dropLastChange(id, from) {
		pending.Retract(id)
	}
}

// dropLastChange removes the change of id from the report when it is what was
// noted last since from, and reports whether an earlier change of id remains.
func dropLastChange(id string, from int) (earlier bool) {
	reportMu.Lock()
	defer reportMu.Unlock()
	if last := len(notes) - 1; last >= from && notes[last].id == id && isChangeStatus(notes[last].st) {
		notes = notes[:last]
		changedNotes = changedNotes[:len(changedNotes)-1]
		delete(changedAt, id)
		for _, i := range changedNotes {
			if notes[i].id == id {
				changedAt[id] = i
			}
		}
	}
	_, earlier = changedAt[id]
	return earlier
}

// Note records the outcome for a resource id. A change is announced here as
// well (Changing), for a kind that did not do so before it mutated: its gates
// then at least survive a later failure.
func Note(id string, st Status) {
	if st == StatusChanged {
		pending.Announce(id)
	}
	reportMu.Lock()
	defer reportMu.Unlock()
	if isChangeStatus(st) {
		changedAt[id] = len(notes)
		changedNotes = append(changedNotes, len(notes))
	}
	notes = append(notes, note{id: id, st: st})
}

// NoteResult records the apply outcome for a resource id: changed maps to
// StatusChanged, or StatusWouldChange in dry-run mode; otherwise StatusOK.
// It is safe for concurrent use like Note.
func NoteResult(id string, changed bool) {
	st := StatusOK
	if changed {
		st = StatusChanged
		if DryRun() {
			st = StatusWouldChange
		}
	}
	Note(id, st)
}

// NoteIdle notes a resource that had no action to perform this apply. held
// reports that a change gate suppressed its gated action (e.g. a
// restart/reload armed by OnChange with no watched change): that is noted
// StatusSkipped so the summary shows the held action, otherwise the resource
// was simply already converged and is noted StatusOK. Converge calls it for
// every idle resource, so Service, Timer and Package (which is never gated and
// always passes held=false) report an idle or held run identically.
func NoteIdle(id string, held bool) {
	if held {
		Note(id, StatusSkipped)
		return
	}
	NoteResult(id, false)
}

// AnyChanged reports whether any of ids was noted as StatusChanged or
// StatusWouldChange. For a Directory[path] id, File notes under that path
// also count (so SyncDir file updates gate daemon-reload). A change an
// earlier apply made but stopped before acting on counts too, for the gated
// resource that still owes the action (internal/pending).
func AnyChanged(ids ...string) bool {
	if pending.AnyOwed(ids) {
		return true
	}
	reportMu.Lock()
	defer reportMu.Unlock()
	return anyChangedFrom(0, ids)
}

// AllNoted reports whether every one of ids has an outcome in this apply. One
// without is applied elsewhere (each privilege has an apply of its own) or
// belongs to a block that is not active on this host.
func AllNoted(ids ...string) bool {
	reportMu.Lock()
	defer reportMu.Unlock()
	return !slices.ContainsFunc(ids, func(id string) bool {
		forms := watchForms(id)
		return !slices.ContainsFunc(notes, func(n note) bool { return slices.Contains(forms, n.id) })
	})
}

// ChangedSince is AnyChanged restricted to the notes recorded after the
// last change note of anchor in this apply; when anchor has not changed
// yet it is exactly AnyChanged. Daemon-reload uses it with its own ID
// (DaemonReload[system] or DaemonReload[user], which every reload on that
// bus notes under): a change noted before the bus's latest reload is
// already loaded by the manager, so only a later change needs another
// reload. The notes are the apply's ordered outcome log, so "after" is
// apply order. A change owed from an earlier apply (see AnyChanged) came
// before everything this one did, so it only counts while anchor has not
// changed yet.
func ChangedSince(anchor string, ids ...string) bool {
	reportMu.Lock()
	defer reportMu.Unlock()
	at, reloaded := changedAt[anchor]
	if !reloaded {
		return pending.AnyOwed(ids) || anyChangedFrom(0, ids)
	}
	return anyChangedFrom(at+1, ids)
}

// anyChangedFrom reports whether any of ids changed according to the notes
// recorded at position from or later: a change note of the id itself, or
// for a Directory[path] id also of a File under that path (watchCovers).
// The caller holds reportMu.
func anyChangedFrom(from int, ids []string) bool {
	for _, watch := range ids {
		for _, id := range watchForms(watch) {
			if at, ok := changedAt[id]; ok && at >= from {
				return true
			}
			if _, isDir := directoryNotePath(id); isDir && changedUnder(from, id) {
				return true
			}
		}
	}
	return false
}

// changedUnder reports whether a change note at position from or later is
// covered by the Directory[path] id watch. The caller holds reportMu.
func changedUnder(from int, watch string) bool {
	start, _ := slices.BinarySearch(changedNotes, from)
	for _, i := range changedNotes[start:] {
		if watchCovers(watch, notes[i].id) {
			return true
		}
	}
	return false
}

// watchForms returns the ids a watch on id matches: id itself and, when it
// carries a destination path token (a DestHome path, File[${HOME}/x]), its
// expanded form too. A plan records resource ids unexpanded, but the apply
// expands the path before it converges the resource, and every kind notes
// its outcome under the id of the path it actually touched
// (File[/home/paul/x]). Without the expanded form an OnChange on a DestHome
// resource never fired. A token that cannot expand here leaves only id.
func watchForms(id string) []string {
	if !pathtoken.HasToken(id) {
		return []string{id}
	}
	expanded, err := pathtoken.Expand(id)
	if err != nil || expanded == id {
		return []string{id}
	}
	return []string{id, expanded}
}

// WatchFires reports whether a change of id, as a resource notes it, fires a
// change gate watching watch, as a plan records it.
func WatchFires(watch, id string) bool {
	return slices.ContainsFunc(watchForms(watch), func(form string) bool { return watchCovers(form, id) })
}

// watchCovers reports whether a change of id fires a gate watching watch:
// id is watch itself, or watch is Directory[p] and id is File[p] or a
// File[…] under p. It is the single copy of that rule, shared by AnyChanged
// (apply time) and RegisteredWatchTargets (merge-time ordering), so a merged
// daemon-reload is ordered after exactly the resources that can fire it.
func watchCovers(watch, id string) bool {
	if id == watch {
		return true
	}
	dirPath, ok := directoryNotePath(watch)
	if !ok {
		return false
	}
	prefix := idPrefix("File") + dirPath
	return id == prefix+"]" || strings.HasPrefix(id, prefix+"/") || strings.HasPrefix(id, prefix+"\\")
}

func isChangeStatus(st Status) bool {
	return st == StatusChanged || st == StatusWouldChange
}

func directoryNotePath(id string) (string, bool) {
	prefix := idPrefix("Directory")
	if !strings.HasPrefix(id, prefix) || !strings.HasSuffix(id, "]") {
		return "", false
	}
	return id[len(prefix) : len(id)-1], true
}

// PrintSummary writes counts and the ids of every changed or would-change
// resource to w. It is the complete report; an apply prints
// PrintApplySummary instead.
func PrintSummary(w io.Writer) {
	printSummary(w, true)
}

// PrintApplySummary writes the summary that ends an apply: the counts line
// and, only when Info logging is off (-quiet), the changed and would-change
// ids. At Info level and above every change already logged its own line
// while it was applied ("updated /etc/motd", "dry-run: would ..."), so
// repeating the ids below the counts showed each change twice; under -quiet
// those lines are suppressed and the id list is the only place a change is
// named.
func PrintApplySummary(w io.Writer) {
	printSummary(w, logger.GetLevel() < logger.LevelInfo)
}

// printSummary writes the counts line to w, followed by the changed and
// would-change ids when withIDs is set.
func printSummary(w io.Writer, withIDs bool) {
	reportMu.Lock()
	defer reportMu.Unlock()

	var ok, changed, skipped, would int
	var interesting []note
	for _, n := range notes {
		switch n.st {
		case StatusOK:
			ok++
		case StatusChanged:
			changed++
			interesting = append(interesting, n)
		case StatusSkipped:
			skipped++
		case StatusWouldChange:
			would++
			interesting = append(interesting, n)
		}
	}

	_, _ = fmt.Fprintf(w, "summary: %d ok, %d changed, %d skipped, %d would-change\n",
		ok, changed, skipped, would)
	if !withIDs {
		return
	}
	// IDs pass through the logger's redactor (the controller's secret
	// registry, see logger.SetRedactor): recording refuses a strong secret in
	// an identity, but a weak one may remain there.
	for _, n := range interesting {
		_, _ = fmt.Fprint(w, logger.Redact(fmt.Sprintf("  %s %s\n", n.st, n.id)))
	}
}
