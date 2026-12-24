package plan_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/internal/runners"
	"git.buetow.org/gonf/internal/selinux"
	"git.buetow.org/gonf/internal/testutil"
	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
)

// labelledHost is an owedHost that also records which paths were relabelled,
// in one line of ran per call.
func labelledHost(t *testing.T, result error) *owedHost {
	h := newOwedHost(t)
	h.set.Labels = &runners.LabelRunners{Restore: func(paths []string) (string, error) {
		h.ran = append(h.ran, "label "+strings.Join(paths, " "))
		return "", result
	}}
	return h
}

// Every op is labelled before the next one, and only what is new is.
func TestCreatedPathsAreLabelledAfterEachOp(t *testing.T) {
	h := labelledHost(t, nil)
	tmp := t.TempDir()
	at := func(name string) string { return filepath.Join(tmp, name) }
	if err := os.WriteFile(at("old"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	set := plan.Op{Op: plan.KindConfigSet, ID: "ConfigSet[web]", Name: "web", Payload: plan.ConfigSetPayload{
		Members: []plan.ConfigMember{
			{Key: "a", Path: at("set-a"), Mode: "0600", ContentB64: b64("a")},
			{Key: "b", Path: at("set-b"), Mode: "0600", ContentB64: b64("b")},
		},
		Validators: []plan.Argv{{Bin: "true"}},
	}}
	ops := []plan.Op{
		contentOp(at("old"), "new"),
		plainCommand("restart"),
		{Op: plan.KindDir, ID: "Directory[" + at("x/y") + "]", Path: at("x/y"), Mode: "0700"},
		{Op: plan.KindLink, ID: "Symlink[" + at("ln") + "]", Path: at("ln"), Payload: plan.LinkPayload{Symlink: "old"}},
		{Op: plan.KindLink, ID: "Hardlink[" + at("hard") + "]", Path: at("hard"), Payload: plan.LinkPayload{Hardlink: at("old")}},
		set,
	}
	want := []string{
		"label " + at("old"), "restart", "label " + at("x") + " " + at("x/y"), "label " + at("ln"),
		"label " + at("set-a") + " " + at("set-b"),
	}
	resource.SetDryRun(true)
	h.mustRun(nil, ops...)
	resource.SetDryRun(false)
	h.mustRun(want, ops...)
	h.mustRun([]string{"restart"}, ops...)
}

// A failing op labels what it wrote before it failed: the next apply finds
// that converged.
func TestFailedOpIsLabelled(t *testing.T) {
	needsSystemd(t)
	h := labelledHost(t, nil)
	home := t.TempDir()
	t.Setenv("HOME", home)
	h.fail["systemctl --user daemon-reload"] = true
	timer := plan.Op{
		Op: plan.KindSystemdTimer, ID: "SystemdTimer[job]", Name: "job", User: true, Command: "/bin/true",
		Payload: plan.SystemdTimerPayload{OnCalendar: "daily"},
	}
	ran, err := h.apply(context.Background(), timer)
	if err == nil {
		t.Fatal("the apply should have failed")
	}
	units := filepath.Join(home, ".config/systemd/user/job")
	last := ran[len(ran)-1]
	if !strings.HasSuffix(last, units+".service "+units+".timer") {
		t.Errorf("ran %q, want the unit files labelled at the end", ran)
	}
}

func TestLabelFailuresDoNotFailTheApply(t *testing.T) {
	for name, tc := range map[string]struct {
		err   error
		warns int
	}{
		"broken policy": {errors.New("no policy"), 1},
		"nfs":           {fmt.Errorf("restorecon: %w", selinux.ErrUnsupported), 0},
	} {
		t.Run(name, func(t *testing.T) {
			h := labelledHost(t, tc.err)
			tmp := t.TempDir()
			log := testutil.CaptureLog(t, logger.LevelInfo)
			one, two := contentOp(filepath.Join(tmp, "one"), "1"), contentOp(filepath.Join(tmp, "two"), "2")
			h.mustRun([]string{"label " + one.Path, "label " + two.Path}, one, two)
			if n := strings.Count(log(), "cannot restore the SELinux labels"); n != tc.warns {
				t.Errorf("warned %d times, want %d:\n%s", n, tc.warns, log())
			}
		})
	}
}

// A restorecon that hangs costs its timeout once, not after every op, and
// the log names what is left.
func TestHangingLabellerIsAskedOnce(t *testing.T) {
	h := labelledHost(t, fmt.Errorf("restorecon: %w", context.DeadlineExceeded))
	tmp := t.TempDir()
	one, two := contentOp(filepath.Join(tmp, "one"), "1"), contentOp(filepath.Join(tmp, "two"), "2")
	log := testutil.CaptureLog(t, logger.LevelInfo)
	h.mustRun([]string{"label " + one.Path}, one, two)
	if n := strings.Count(log(), "cannot restore the SELinux labels of "+one.Path+" and of whatever else"); n != 1 {
		t.Errorf("warned %d times, want once:\n%s", n, log())
	}
}

// A tree is labelled in one go.
func TestTreeIsLabelledAtOnce(t *testing.T) {
	h := labelledHost(t, nil)
	planDir, dst := t.TempDir(), filepath.Join(t.TempDir(), "dst")
	src := filepath.Join(planDir, "blobs", "tree")
	for _, name := range []string{"a", "sub/b"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(src, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	op := plan.Op{Op: plan.KindSyncDir, ID: "Directory[" + dst + "]", Path: dst, Mode: "0700", Blob: "blobs/tree"}
	ctx := runners.WithSet(context.Background(), h.set)
	if err := plan.ApplyWithContext(ctx, []plan.Op{runnersHeader("tree"), op}, plan.Facts{}, planDir); err != nil {
		t.Fatal(err)
	}
	want := []string{"label " + strings.Join([]string{dst, filepath.Join(dst, "a"), filepath.Join(dst, "sub"), filepath.Join(dst, "sub/b")}, " ")}
	if !slices.Equal(h.ran, want) {
		t.Errorf("ran %q, want %q", h.ran, want)
	}
}
