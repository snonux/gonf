package file

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
	. "git.buetow.org/gonf/resource/options"
)

// liveHost is a directory with a "configuration" that a script checks: the
// check fails while any file in it holds the word broken.
type liveHost struct {
	dir, check string
}

func newLiveHost(t *testing.T) liveHost {
	t.Helper()
	resource.ResetForTest()
	t.Cleanup(resource.ResetForTest)
	dir := validationTempDir(t)
	return liveHost{dir: dir, check: writeValidationScript(t, `! grep -rq broken "`+dir+`" || { echo "refused: broken"; exit 3; }`)}
}

func (h liveHost) path(name string) string { return filepath.Join(h.dir, name) }
func (h liveHost) live() FileOption        { return WithLiveValidation(h.check, nil) }

func (h liveHost) write(t *testing.T, name, content string, mode os.FileMode) string {
	t.Helper()
	path := h.path(name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// wantOnly checks that the directory holds nothing but name with content.
func (h liveHost) wantOnly(t *testing.T, name, content string, mode os.FileMode) {
	t.Helper()
	entries, err := os.ReadDir(h.dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("directory holds %v (%v), want only %s", entries, err, name)
	}
	got, err := os.ReadFile(h.path(name))
	if err != nil || string(got) != content {
		t.Errorf("%s = %q (%v), want %q", name, got, err, content)
	}
	if info, _ := os.Stat(h.path(name)); info.Mode().Perm() != mode {
		t.Errorf("mode of %s = %v, want %v", name, info.Mode(), mode)
	}
}

func wantError(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want one with %q", parts)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("err = %v, want %q in it", err, part)
		}
	}
}

func TestLiveValidationKeepsAnAcceptedChange(t *testing.T) {
	h := newLiveHost(t)
	path := h.write(t, "a.conf", "old", 0o600)
	// The check only passes with the new content in place.
	check := writeValidationScript(t, `grep -q new "$1"`)
	if err := Ensure(path, WithContent("new"), WithMode(0o644), WithLiveValidation(check, []string{path})); err != nil {
		t.Fatal(err)
	}
	h.wantOnly(t, "a.conf", "new", 0o644)
}

func TestLiveValidationUndoesARefusedChange(t *testing.T) {
	for name, opts := range map[string][]FileOption{
		"content": {WithContent("broken"), WithMode(0o644)},
		"line":    {WithLine("broken")},
		"both":    {WithLine("broken"), WithMode(0o644)},
	} {
		t.Run(name, func(t *testing.T) {
			h := newLiveHost(t)
			path := h.write(t, "a.conf", "old\n", 0o604)
			err := Ensure(path, append(opts, h.live())...)
			wantError(t, err, "file "+path+": live validation by "+h.check+" failed", "refused: broken", "the previous "+path+" is back in place")
			h.wantOnly(t, "a.conf", "old\n", 0o604)
		})
	}
	t.Run("new file", func(t *testing.T) {
		h := newLiveHost(t)
		err := Ensure(h.path("a.conf"), WithContent("broken"), h.live())
		wantError(t, err, "the new "+h.path("a.conf")+" was removed again")
		if entries, _ := os.ReadDir(h.dir); len(entries) != 0 {
			t.Errorf("left %v", entries)
		}
	})
}

// A check can refuse the attributes alone, or the file being gone.
func TestLiveValidationUndoesEveryKindOfChange(t *testing.T) {
	h := newLiveHost(t)
	path := h.write(t, "key", "k", 0o600)
	private := writeValidationScript(t, `[ "$(ls -l "$1" | cut -c1-10)" = "-rw-------" ]`)
	wantError(t, Ensure(path, WithContent("k"), WithMode(0o644), WithLiveValidation(private, []string{path})), "is back in place")
	h.wantOnly(t, "key", "k", 0o600)

	needed := writeValidationScript(t, `test -e "$1"`)
	wantError(t, Ensure(path, IsAbsent, WithLiveValidation(needed, []string{path})), "is back in place")
	h.wantOnly(t, "key", "k", 0o600)
	if err := Ensure(path, IsAbsent, h.live()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("not removed: %v", err)
	}
}

func TestLiveValidationPutsASymlinkBack(t *testing.T) {
	h := newLiveHost(t)
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(elsewhere, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := h.path("a.conf")
	if err := os.Symlink(elsewhere, path); err != nil {
		t.Fatal(err)
	}
	for _, change := range []FileOption{WithContent("broken"), WithLine("broken")} {
		wantError(t, Ensure(path, change, h.live()), "is back in place")
		if target, err := os.Readlink(path); err != nil || target != elsewhere {
			t.Errorf("symlink to %q (%v), want %q", target, err, elsewhere)
		}
	}
	h.wantOnly(t, "a.conf", "old\n", 0o600)
}

// The check is due on every apply: the previous one may have been killed
// between writing the file and checking it.
func TestLiveValidationOfAnUnchangedFile(t *testing.T) {
	h := newLiveHost(t)
	path := h.write(t, "a.conf", "broken", 0o640)
	before, _ := os.Stat(path)
	wantError(t, Ensure(path, WithContent("broken"), h.live()), "refused: broken", "this operation had not changed "+path)
	if after, _ := os.Stat(path); !os.SameFile(before, after) {
		t.Error("the unchanged file was written")
	}
	wantError(t, Ensure(h.path("gone"), IsAbsent, h.live()), "this operation had not changed")
}

func TestLiveValidationWhenTheChangeItselfFails(t *testing.T) {
	h := newLiveHost(t)
	path := h.write(t, "a.conf", "old", 0o600)
	wantError(t, Ensure(path, WithContent("new"), WithOwner("no-such-user"), h.live()), "no-such-user", "this operation had not changed")
	h.wantOnly(t, "a.conf", "old", 0o600)
}

func TestLiveValidationNeedsAWayBack(t *testing.T) {
	h := newLiveHost(t)
	path := h.path("fifo")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skip(err)
	}
	wantError(t, Ensure(path, WithContent("x"), h.live()), "undo a change", "is a FIFO")
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("the FIFO was replaced: %v (%v)", info, err)
	}
}

func TestLiveValidationReportsAFailedUndo(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes to a read-only directory")
	}
	h := newLiveHost(t)
	path := h.write(t, "a.conf", "old", 0o600)
	t.Cleanup(func() { _ = os.Chmod(h.dir, 0o700) })
	locks := writeValidationScript(t, `chmod 0500 "$1"; exit 1`)
	wantError(t, Ensure(path, WithContent("new"), WithLiveValidation(locks, []string{h.dir})),
		"undoing the change of "+path+" failed: ")
}

// Another account's file is refused before it changes: only root could give
// it back.
func TestLiveValidationNeedsToRestoreTheOwner(t *testing.T) {
	for name, tc := range map[string]struct {
		uid, gid int
		refused  bool
	}{
		"own":            {os.Geteuid(), os.Getegid(), false},
		"foreign owner":  {4242, os.Getegid(), true},
		"foreign group":  {os.Geteuid(), 4343, true},
		"foreign as all": {4242, 4343, true},
	} {
		p := previousFile{path: "/etc/x", info: foreignFile{stat: syscall.Stat_t{Uid: uint32(tc.uid), Gid: uint32(tc.gid)}}}
		err := p.checkOwner()
		if want := tc.refused && os.Geteuid() != 0; (err != nil) != want {
			t.Errorf("%s: %v, want refused = %v", name, err, want)
		}
	}
	if gid, ok := supplementaryGroupForTest(); ok {
		p := previousFile{path: "/etc/x", info: foreignFile{stat: syscall.Stat_t{Uid: uint32(os.Geteuid()), Gid: uint32(gid)}}}
		if err := p.checkOwner(); err != nil {
			t.Errorf("a group of this account: %v", err)
		}
	}
}

// Where not even root may set the owner, the content comes back at least.
func TestLiveValidationRestoresTheContentAnyway(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may set every owner")
	}
	h := newLiveHost(t)
	path := h.write(t, "a.conf", "broken", 0o600)
	p := previousFile{path: path, content: []byte("old"), info: foreignFile{stat: syscall.Stat_t{Uid: 4242, Gid: 4343}}}
	wantError(t, p.restore(), "its content is back, but not its owner 4242:4343")
	h.wantOnly(t, "a.conf", "old", 0o644)
}

func TestLiveValidationInADryRun(t *testing.T) {
	h := newLiveHost(t)
	resource.SetDryRun(true)
	path := h.write(t, "a.conf", "broken", 0o600)
	if err := Ensure(path, WithContent("new"), h.live()); err != nil {
		t.Fatal(err)
	}
	h.wantOnly(t, "a.conf", "broken", 0o600)
}

func TestLiveValidationWithholdsSensitiveOutput(t *testing.T) {
	h := newLiveHost(t)
	err := Ensure(h.path("a.conf"), WithContent("broken"), WithSensitive, h.live())
	wantError(t, err, "live validation by")
	if strings.Contains(err.Error(), "refused: broken") {
		t.Errorf("the output of the check is in the error: %v", err)
	}
}

func TestLiveValidationRefusals(t *testing.T) {
	for want, opts := range map[string][]FileOption{
		"requires a validator binary":              {WithLiveValidation("", nil)},
		"CandidatePath belongs to WithValidation":  {WithLiveValidation("x", []string{CandidatePath})},
		"requires WithContent, WithSource or a li": {WithValidation("x", []string{CandidatePath})},
	} {
		_, err := build("/f", opts...)
		wantError(t, err, want)
	}
	wantError(t, EnsurePresent("/f", WithLiveValidation("true", nil)), "EnsureFile cannot combine")
}

// Both validators and a leading ${HOME} in their arguments survive the plan,
// for a present, an edited and an absent file.
func TestLiveValidationThroughAPlan(t *testing.T) {
	h := newLiveHost(t)
	t.Setenv("HOME", h.dir)
	sees := writeValidationScript(t, `grep -q "$2" "$1"`)
	path := h.path("a.conf")
	live := func(want string) FileOption {
		return WithLiveValidation(sees, []string{"${HOME}/a.conf", want})
	}
	candidate := func(want string) FileOption { return WithValidation(sees, []string{CandidatePath, want}) }

	applyThroughPlan(t, path, WithContent("one\n"), candidate("one"), live("one"))
	applyThroughPlan(t, path, WithLine("two"), WithName("edit"), candidate("two"), live("two"))
	h.wantOnly(t, "a.conf", "one\ntwo\n", 0o640)

	op := plan.Op{Op: plan.KindFile, Path: path, Absent: true, Payload: plan.FilePayload{
		LiveValidation: &plan.Argv{Bin: sees, Args: []string{path, "one"}},
	}}
	wantError(t, planHandler{}.Apply(op, plan.ApplyContext{}), "is back in place")
	h.wantOnly(t, "a.conf", "one\ntwo\n", 0o640)
}

// TestValidationOfLineEdits: the candidate is the edited file, and a refused
// one never becomes the file.
func TestValidationOfLineEdits(t *testing.T) {
	h := newLiveHost(t)
	path := h.write(t, "a.conf", "keep\nold=1\n", 0o604)
	accept := func(want string) FileOption {
		return WithValidation(writeValidationScript(t, `[ "$(cat "$1")" = "`+want+`" ]`), []string{CandidatePath})
	}
	wantError(t, Ensure(path, WithKeyedLine("old=", "old=2"), accept("something else")), "validation by")
	h.wantOnly(t, "a.conf", "keep\nold=1\n", 0o604)
	if err := Ensure(path, WithKeyedLine("old=", "old=2"), WithBlock("b", "x"),
		accept("keep\nold=2\n# BEGIN GONF b\nx\n# END GONF b")); err != nil {
		t.Fatal(err)
	}
	h.wantOnly(t, "a.conf", "keep\nold=2\n# BEGIN GONF b\nx\n# END GONF b\n", 0o604)
}
