package file

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	. "git.buetow.org/gonf/api/options"
	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
	opt "git.buetow.org/gonf/resource/options"
)

// everyLineEdit is one option of each line-edit family, each changing the
// file editedFile creates.
var everyLineEdit = map[string]opt.FileOption{
	"WithLine":      WithLine("new=1"),
	"WithoutLine":   WithoutLine("old=1"),
	"WithKeyedLine": WithKeyedLine("old=", "old=2"),
	"WithBlock":     WithBlock("fleet", "new=1"),
}

// editedFile creates a file with mode for a test to edit.
func editedFile(t *testing.T, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rc.conf")
	if err := os.WriteFile(path, []byte("old=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func requireMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode(); got != want {
		t.Errorf("%s mode = %v, want %v", path, got, want)
	}
}

// TestLineEditKeepsMode pins that a line edit without WithMode keeps the
// mode of the file it edits, special bits included, on the direct path and
// through a plan: it used to reset it to 0640 without reporting that.
func TestLineEditKeepsMode(t *testing.T) {
	for name, edit := range everyLineEdit {
		for _, mode := range []os.FileMode{0o644, 0o600, 0o755 | os.ModeSetgid} {
			t.Run(name+"/"+mode.String(), func(t *testing.T) {
				resource.ResetRepository()
				path := editedFile(t, mode)
				if err := Ensure(path, edit); err != nil {
					t.Fatal(err)
				}
				requireMode(t, path, mode)

				planned := editedFile(t, mode)
				applyThroughPlan(t, planned, edit)
				requireMode(t, planned, mode)
				want, _ := os.ReadFile(path)
				if got, _ := os.ReadFile(planned); string(got) != string(want) {
					t.Errorf("plan apply wrote %q, direct %q", got, want)
				}
			})
		}
	}
}

// applyThroughPlan records path's File, encodes and decodes the op as a push
// would and applies it with the plan handler.
func applyThroughPlan(t *testing.T, path string, opts ...opt.FileOption) {
	t.Helper()
	f, err := build(path, opts...)
	if err != nil {
		t.Fatal(err)
	}
	f.resource, _ = resource.Register("File", f.resourceName(), f)
	op, err := planHandler{}.ToOp(f.planDraft())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := plan.EncodeOp(op)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := plan.DecodeOp(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := (planHandler{}).Apply(decoded, plan.ApplyContext{}); err != nil {
		t.Fatal(err)
	}
}

// TestLineEditKeepsGroup is TestLineEditKeepsMode for the ownership: the
// edited file keeps its group, and one the recipe names replaces it.
func TestLineEditKeepsGroup(t *testing.T) {
	resource.ResetRepository()
	gid, ok := supplementaryGroupForTest()
	if !ok {
		t.Skip("the caller has no supplementary group")
	}
	path := editedFile(t, 0o664)
	if err := os.Chown(path, -1, gid); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(path, WithLine("a")); err != nil {
		t.Fatal(err)
	}
	if _, got := fileUIDGid(t, path); got != gid {
		t.Errorf("group = %d, want the kept %d", got, gid)
	}
	requireMode(t, path, 0o664)
	if err := Ensure(path, WithLine("b"), WithGroup(strconv.Itoa(os.Getegid()))); err != nil {
		t.Fatal(err)
	}
	if _, got := fileUIDGid(t, path); got != os.Getegid() {
		t.Errorf("group = %d, want the named %d", got, os.Getegid())
	}
}

// TestLineEditNamedAttributesWin pins that a named mode is still enforced,
// also on a file whose lines are already right.
func TestLineEditNamedAttributesWin(t *testing.T) {
	resource.ResetRepository()
	path := editedFile(t, 0o644)
	if err := Ensure(path, WithLine("a"), WithMode(0o600)); err != nil {
		t.Fatal(err)
	}
	requireMode(t, path, 0o600)
	if err := Ensure(path, WithLine("a"), WithMode(0o640)); err != nil {
		t.Fatal(err)
	}
	requireMode(t, path, 0o640)
}

// TestLineEditCreatesWithDefaults pins that only a file the edit creates
// gets the default mode.
func TestLineEditCreatesWithDefaults(t *testing.T) {
	resource.ResetRepository()
	path := filepath.Join(t.TempDir(), "new.conf")
	if err := Ensure(path, WithLine("a")); err != nil {
		t.Fatal(err)
	}
	requireMode(t, path, 0o640)
}

// TestLineEditThroughSymlinkKeepsTargetMode pins that the regular file which
// replaces an edited symlink carries the mode of the file that was read.
func TestLineEditThroughSymlinkKeepsTargetMode(t *testing.T) {
	resource.ResetRepository()
	target := editedFile(t, 0o604)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(link, WithLine("a")); err != nil {
		t.Fatal(err)
	}
	requireMode(t, link, 0o604)
}

// TestConvergedLineEditLeavesFileAlone pins that a second apply does not even
// touch the file's ctime, so it also works on a file of another account.
func TestConvergedLineEditLeavesFileAlone(t *testing.T) {
	resource.ResetRepository()
	path := editedFile(t, 0o644)
	if err := Ensure(path, WithLine("a")); err != nil {
		t.Fatal(err)
	}
	before := changeTime(t, path)
	time.Sleep(20 * time.Millisecond)
	if err := Ensure(path, WithLine("a")); err != nil {
		t.Fatal(err)
	}
	if after := changeTime(t, path); after != before {
		t.Errorf("a converged line edit changed the ctime from %v to %v", before, after)
	}
}

// changeTime renders path's inode status, whose ctime any chmod or chown moves.
func changeTime(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat := reflect.ValueOf(info.Sys()).Elem()
	for _, field := range []string{"Ctim", "Ctimespec"} { // named per OS
		if v := stat.FieldByName(field); v.IsValid() {
			return fmt.Sprint(v.Interface())
		}
	}
	t.Skip("this OS's stat has no known ctime field")
	return ""
}

// foreignFile is the FileInfo of a file another account owns.
type foreignFile struct {
	fs.FileInfo
	stat syscall.Stat_t
}

func (f foreignFile) Sys() any           { return &f.stat }
func (f foreignFile) Mode() fs.FileMode  { return 0o644 }
func (f foreignFile) ModTime() time.Time { return time.Time{} }

// TestKeptOwnerHint pins that a line edit which may not keep a foreign owner
// fails and says what to do, and that no other failure gets the hint.
func TestKeptOwnerHint(t *testing.T) {
	foreign := foreignFile{stat: syscall.Stat_t{Uid: 4242, Gid: 4343}}
	denied := &fs.PathError{Op: "chown", Path: "/etc/x", Err: syscall.EPERM}
	f := &File{path: "/etc/x"}
	got := f.keptOwnerHint(foreign, denied)
	if !errors.Is(got, fs.ErrPermission) || !strings.Contains(got.Error(), "keeps the file's owner 4242:4343") ||
		!strings.Contains(got.Error(), "WithOwner") {
		t.Errorf("hint = %v", got)
	}
	if err := f.keepAttributes(foreign); err != nil {
		t.Fatal(err)
	}
	if uid, gid, err := f.ownerIDs(); err != nil || uid != 4242 || gid != 4343 {
		t.Errorf("kept owner = %d:%d, %v; want 4242:4343", uid, gid, err)
	}
	named := &File{path: "/etc/x", userSet: true, groupSet: true}
	for name, err := range map[string]error{
		"no error":     f.keptOwnerHint(foreign, nil),
		"other error":  f.keptOwnerHint(foreign, syscall.ENOSPC),
		"named owners": named.keptOwnerHint(foreign, denied),
	} {
		if err != nil && strings.Contains(err.Error(), "keeps the file's owner") {
			t.Errorf("%s: unexpected hint %v", name, err)
		}
	}
}
