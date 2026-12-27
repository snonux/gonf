package plan_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"git.buetow.org/gonf/api/options"
	"git.buetow.org/gonf/internal/exec"
	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/internal/pending"
	"git.buetow.org/gonf/internal/runners"
	"git.buetow.org/gonf/internal/testutil"
	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
	"git.buetow.org/gonf/resource/file"
)

// owedHost is a destination whose commands are faked and whose gates have a
// memory, across as many applies as a test makes.
type owedHost struct {
	t    *testing.T
	set  *runners.Set
	boot pending.Boot
	ran  []string        // commands in the order they ran, reset by apply
	fail map[string]bool // commands that fail
	kill map[string]bool // commands that a signal ends
	hook func(name string)
}

func newOwedHost(t *testing.T) *owedHost {
	t.Helper()
	resource.ResetForTest()
	t.Cleanup(resource.ResetForTest)
	h := &owedHost{t: t, fail: map[string]bool{}, kill: map[string]bool{}}
	h.bootAt("boot-1", -time.Hour)
	run := func(name string, args ...string) (string, string, int, error) {
		line := strings.Join(append([]string{name}, args...), " ")
		h.ran = append(h.ran, line)
		if h.hook != nil {
			h.hook(line)
		}
		switch {
		case h.kill[line]:
			return "", "", exec.Signaled, nil
		case h.fail[line]:
			return "", "refused", 1, nil
		}
		return "", "", 0, nil
	}
	h.set = &runners.Set{
		Command: &runners.CommandRunners{Run: func(_ exec.Opts, name string, args ...string) (string, string, int, error) {
			return run(name, args...)
		}},
		Systemd: &runners.SystemdRunners{Run: run},
		Pending: &pending.Location{Base: t.TempDir(), Boot: func() pending.Boot { return h.boot }},
	}
	return h
}

// bootAt makes the host run in the boot id, which began that long from now.
func (h *owedHost) bootAt(id string, fromNow time.Duration) {
	h.boot = pending.Boot{ID: id, Began: time.Now().Add(fromNow)}
}

// apply applies ops and returns the commands that ran.
func (h *owedHost) apply(ctx context.Context, ops ...plan.Op) ([]string, error) {
	h.t.Helper()
	h.ran = nil
	all := append([]plan.Op{runnersHeader("owed")}, ops...)
	err := plan.ApplyWithContext(runners.WithSet(ctx, h.set), all, plan.Facts{GOOS: runtime.GOOS, Hostname: "here"}, "")
	return h.ran, err
}

// mustRun applies ops without an error and expects exactly the commands want.
func (h *owedHost) mustRun(want []string, ops ...plan.Op) {
	h.t.Helper()
	got, err := h.apply(context.Background(), ops...)
	if err != nil {
		h.t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		h.t.Fatalf("ran %q, want %q", got, want)
	}
}

func (h *owedHost) mustFail(ops ...plan.Op) error {
	h.t.Helper()
	_, err := h.apply(context.Background(), ops...)
	if err == nil {
		h.t.Fatal("the apply should have failed")
	}
	return err
}

// mustUndo applies ops and expects a live validation to take a change back.
func (h *owedHost) mustUndo(ops ...plan.Op) {
	h.t.Helper()
	if err := h.mustFail(ops...); !strings.Contains(err.Error(), "live validation by false failed") {
		h.t.Fatalf("the apply failed for another reason: %v", err)
	}
}

// markers returns the files the gates' memory holds.
func (h *owedHost) markers() []string {
	h.t.Helper()
	entries, err := os.ReadDir(filepath.Join(h.set.Pending.Base, "gonf", "pending"))
	if err != nil && !os.IsNotExist(err) {
		h.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (h *owedHost) wantMarkers(n int) {
	h.t.Helper()
	if got := h.markers(); len(got) != n {
		h.t.Fatalf("markers = %v, want %d", got, n)
	}
}

func contentOp(path, content string) plan.Op {
	return plan.Op{Op: plan.KindFile, ID: "File[" + path + "]", Path: path, Mode: "0600", Payload: plan.FilePayload{ContentB64: b64(content)}}
}

func b64(content string) string { return base64.StdEncoding.EncodeToString([]byte(content)) }

func onChange(name string, watch ...string) plan.Op {
	return plan.Op{Op: plan.KindCommand, ID: "Command[" + name + "]", Payload: plan.CommandPayload{Bin: name}, IfChanged: true, Watch: watch}
}

// needsSystemd skips a test of the systemd kinds, which refuse to be applied
// on any other system, whatever its runner is.
func needsSystemd(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("systemd is only supported on Linux")
	}
}

func plainCommand(name string) plan.Op {
	return plan.Op{Op: plan.KindCommand, ID: "Command[" + name + "]", Payload: plan.CommandPayload{Bin: name}}
}

func TestFailedGatedActionIsCaughtUp(t *testing.T) {
	h := newOwedHost(t)
	conf := contentOp(filepath.Join(t.TempDir(), "conf"), "new")
	reload := onChange("reload", conf.ID)

	h.fail["reload"] = true
	h.mustFail(conf, reload)
	h.wantMarkers(1)
	h.mustFail(conf, reload) // the file is converged now, the action is still owed

	h.fail["reload"] = false
	log := testutil.CaptureLog(t, logger.LevelInfo)
	h.mustRun([]string{"reload"}, conf, reload)
	if !strings.Contains(log(), "catching up on "+conf.ID) {
		t.Errorf("the log does not say why the gate fired:\n%s", log())
	}
	h.wantMarkers(0)
	h.mustRun(nil, conf, reload)
}

func TestGateAfterAnotherFailureIsCaughtUp(t *testing.T) {
	h := newOwedHost(t)
	conf := contentOp(filepath.Join(t.TempDir(), "conf"), "new")
	other, reload, notify := plainCommand("other"), onChange("reload", conf.ID), onChange("notify", "Command[reload]")
	ops := []plan.Op{conf, other, reload, notify}

	h.fail["other"] = true
	log := testutil.CaptureLog(t, logger.LevelInfo)
	h.mustFail(ops...)
	if !strings.Contains(log(), "still to be done, by the next apply that gets there: Command[reload]") {
		t.Errorf("the failed apply does not name what it left:\n%s", log())
	}
	h.fail["other"] = false
	h.mustRun([]string{"other", "reload", "notify"}, ops...) // chained gates follow
	h.mustRun([]string{"other"}, ops...)
	h.wantMarkers(0)
}

// Only the gates an apply did not get to are owed: one that already acted on
// the change does not act on it again.
func TestActedGateIsNotRepeated(t *testing.T) {
	h := newOwedHost(t)
	conf := contentOp(filepath.Join(t.TempDir(), "conf"), "new")
	ops := []plan.Op{conf, onChange("first", conf.ID), onChange("second", conf.ID), onChange("third", conf.ID)}
	h.fail["second"] = true
	h.mustFail(ops...)
	h.fail["second"] = false
	h.mustRun([]string{"second", "third"}, ops...)
}

// checkedOp is contentOp with a live validation, which refuses the content or
// accepts it.
func checkedOp(path, content string, refused bool) plan.Op {
	op := contentOp(path, content)
	p := op.Payload.(plan.FilePayload)
	p.LiveValidation = &plan.Argv{Bin: "true"}
	if refused {
		p.LiveValidation.Bin = "false"
	}
	op.Payload = p
	return op
}

// The same file can be declared twice. Taking back the second change leaves
// the first one, which nobody acted on yet.
func TestUndoneChangeKeepsAnEarlierOneOfTheSameFile(t *testing.T) {
	for _, watchDir := range []bool{false, true} {
		h := newOwedHost(t)
		dir := t.TempDir()
		path := filepath.Join(dir, "conf")
		parent := plan.Op{Op: plan.KindDir, ID: "Directory[" + dir + "]", Path: dir, Mode: "0700"}
		first := contentOp(path, "v2")
		watch := first.ID
		if watchDir {
			watch = parent.ID
		}
		reload := onChange("reload", watch)
		h.mustUndo(parent, first, plainCommand("between"), checkedOp(path, "v3", true), reload)
		h.mustRun([]string{"reload"}, parent, first, reload)
		h.wantMarkers(0)
	}
}

// The second op may fail before announcing a change (candidate validation)
// or after announcing it but before noting it (owner lookup during a write).
// In either case the last change note still belongs to the first op.
func TestFailedWriteKeepsAnEarlierChangeOfTheSameFile(t *testing.T) {
	for _, failure := range []string{"candidate", "owner"} {
		t.Run(failure, func(t *testing.T) {
			h := newOwedHost(t)
			path := filepath.Join(t.TempDir(), "conf")
			first, second := contentOp(path, "v2"), checkedOp(path, "v3", false)
			reload := onChange("reload", first.ID)
			want := "validation by false failed"
			if failure == "candidate" {
				p := second.Payload.(plan.FilePayload)
				p.ValidationBin, p.ValidationArgs = "false", []string{options.CandidatePath}
				second.Payload = p
			} else {
				second.Owner = "no-such-user"
				want = "failed to lookup user " + second.Owner
			}
			err := h.mustFail(first, second, reload)
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("unexpected failure: %v", err)
			}
			if !strings.Contains(err.Error(), "this operation had not changed "+path) {
				t.Errorf("error does not describe the second operation: %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "v2" {
				t.Fatalf("file = %q (%v), want v2", got, err)
			}
			var summary strings.Builder
			resource.PrintSummary(&summary)
			if !strings.Contains(summary.String(), " 1 changed") || !resource.AnyChanged(first.ID) {
				t.Errorf("lost the first change: %s", summary.String())
			}
			h.wantMarkers(1)
			h.mustRun([]string{"reload"}, first, reload)
			h.mustRun(nil, first, reload)
			// The same failure on its own has no earlier change to keep.
			if err := h.mustFail(second, reload); !strings.Contains(err.Error(), want) {
				t.Fatalf("unexpected standalone failure: %v", err)
			}
			h.wantMarkers(0)
		})
	}
}

// A change that a live validation took back leaves nothing to act on.
func TestUndoneChangeOwesNothing(t *testing.T) {
	h := newOwedHost(t)
	path := filepath.Join(t.TempDir(), "conf")
	good, bad := checkedOp(path, "good", false), checkedOp(path, "bad", true)
	reload := onChange("reload", good.ID)

	h.mustRun([]string{"reload"}, good, reload)
	log := testutil.CaptureLog(t, logger.LevelInfo)
	h.mustUndo(bad, reload)
	if strings.Contains(log(), "still to be done") {
		t.Errorf("an undone change is still owed:\n%s", log())
	}
	var summary strings.Builder
	resource.PrintSummary(&summary)
	if !strings.Contains(summary.String(), " 0 changed") {
		t.Errorf("an undone change is counted: %s", summary.String())
	}
	h.wantMarkers(0)
	h.mustRun(nil, good, reload)
}

// Only the undone change is forgotten: neither that of another file below the
// watched directory, nor what an earlier apply left.
func TestUndoneChangeKeepsOtherDebts(t *testing.T) {
	h := newOwedHost(t)
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	parent := plan.Op{Op: plan.KindDir, ID: "Directory[" + dir + "]", Path: dir, Mode: "0700"}
	reload := onChange("reload", parent.ID)
	h.mustUndo(parent, contentOp(a, "new"), checkedOp(b, "bad", true), reload)
	h.wantMarkers(1)
	h.mustUndo(parent, checkedOp(b, "bad", true), reload)
	h.wantMarkers(1)
	h.mustRun([]string{"reload"}, parent, contentOp(a, "new"), reload)
	h.wantMarkers(0)
}

func TestOwedActionInADryRun(t *testing.T) {
	h := newOwedHost(t)
	conf := contentOp(filepath.Join(t.TempDir(), "conf"), "new")
	reload := onChange("reload", conf.ID)

	resource.SetDryRun(true)
	h.mustRun(nil, conf, reload)
	h.wantMarkers(0) // nothing changed, so nothing is owed

	resource.SetDryRun(false)
	h.fail["reload"] = true
	h.mustFail(conf, reload)

	resource.SetDryRun(true)
	log := testutil.CaptureLog(t, logger.LevelInfo)
	h.mustRun(nil, conf, reload)
	if !strings.Contains(log(), "dry-run: would run reload") {
		t.Errorf("the preview does not show the owed action:\n%s", log())
	}
	h.wantMarkers(1)

	resource.SetDryRun(false)
	h.fail["reload"] = false
	h.mustRun([]string{"reload"}, conf, reload)
}

// A gate in a block that is not active on this host acts on nothing, so
// nothing stays owed to it.
func TestInactiveBlocksOweNothing(t *testing.T) {
	h := newOwedHost(t)
	dir := t.TempDir()
	conf := contentOp(filepath.Join(dir, "conf"), "new")
	when := func(p plan.Predicate, op plan.Op) []plan.Op {
		return []plan.Op{{Op: plan.KindWhenBegin, All: []plan.Predicate{p}}, op, {Op: plan.KindWhenEnd}}
	}
	elsewhere := when(plan.Predicate{Fact: "hostname_contains", Eq: "elsewhere"}, onChange("elsewhere", conf.ID))
	missing := when(plan.Predicate{PathExists: filepath.Join(dir, "missing")}, onChange("missing", conf.ID))
	last := plainCommand("last")
	ops := slices.Concat([]plan.Op{conf}, elsewhere, missing, []plan.Op{last})

	h.hook = func(string) { h.wantMarkers(1) } // only the one that may still become active
	h.mustRun([]string{"last"}, ops...)
	h.hook = nil
	h.wantMarkers(0)
}

// The memory is a safety net: an apply goes on without it.
func TestUnusableMemoryOnlyWarns(t *testing.T) {
	for name, base := range map[string]func(t *testing.T) string{
		"missing": func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing") },
		"a file": func(t *testing.T) string {
			path := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return path
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newOwedHost(t)
			h.set.Pending.Base = base(t)
			dir := t.TempDir()
			one, two := contentOp(filepath.Join(dir, "one"), "1"), contentOp(filepath.Join(dir, "two"), "2")
			log := testutil.CaptureLog(t, logger.LevelInfo)
			h.mustRun([]string{"reload"}, one, two, onChange("reload", one.ID, two.ID))
			if n := strings.Count(log(), "cannot remember which gated actions"); n != 1 {
				t.Errorf("warned %d times, want once:\n%s", n, log())
			}
		})
	}
}

// A gated reboot never returns to say that it succeeded. It must not be
// repeated by the first apply after the reboot, whoever was hit first by the
// signal of the shutdown. It must be when only the apply was interrupted, also
// when the host rebooted for another reason long after that.
func TestRebootIsNotRepeated(t *testing.T) {
	stops := map[string]func(h *owedHost, cancel func()){
		"gonf gets the signal first": func(h *owedHost, cancel func()) {
			h.fail["reboot"], h.hook = true, func(string) { cancel() }
		},
		"the command gets it first": func(h *owedHost, _ func()) { h.kill["reboot"] = true },
	}
	for name, tc := range map[string]struct {
		boot  string
		began time.Duration
		want  []string
	}{
		"the host went down":     {"boot-2", 3 * time.Minute, nil},
		"only the apply stopped": {"boot-1", -time.Hour, []string{"reboot"}},
		"a boot hours later":     {"boot-2", 5 * time.Hour, []string{"reboot"}},
	} {
		for how, stop := range stops {
			t.Run(name+", "+how, func(t *testing.T) {
				h := newOwedHost(t)
				conf := contentOp(filepath.Join(t.TempDir(), "conf"), "new")
				reboot := onChange("reboot", conf.ID)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				stop(h, cancel)
				if _, err := h.apply(ctx, conf, reboot); err == nil {
					t.Fatal("the apply should have been interrupted")
				}
				h.hook, h.fail["reboot"], h.kill["reboot"] = nil, false, false
				h.bootAt(tc.boot, tc.began)
				h.mustRun(tc.want, conf, reboot)
				h.wantMarkers(0)
				h.mustRun(nil, conf, reboot)
			})
		}
	}
}

// When it cannot be recorded that a command runs, one that an earlier apply
// left is not run: it might be a reboot, and then one after every apply. A
// change of this apply still fires the gate, and what succeeded is settled.
func TestUnrecordedCommandIsNotCaughtUp(t *testing.T) {
	h := newOwedHost(t)
	conf, other := contentOp(filepath.Join(t.TempDir(), "conf"), "new"), plainCommand("other")
	reboot := onChange("reboot", conf.ID)
	h.fail["other"] = true
	h.mustFail(conf, other, reboot)
	h.fail["other"] = false
	h.wantMarkers(1)

	// Something is in the way of the file, which another apply would be.
	sum := sha256.Sum256([]byte(reboot.ID))
	blocker := filepath.Join(h.set.Pending.Base, "gonf", "pending", hex.EncodeToString(sum[:12])+".running")
	h.hook = func(line string) {
		if line == "other" {
			if err := os.Mkdir(blocker, 0o700); err != nil {
				t.Error(err)
			}
		}
	}
	unblock := func() {
		if err := os.Remove(blocker); err != nil {
			t.Fatal(err)
		}
	}
	log := testutil.CaptureLog(t, logger.LevelInfo)
	h.mustRun([]string{"other"}, conf, other, reboot)
	if !strings.Contains(log(), "Command[reboot]: not catching up on "+conf.ID) {
		t.Errorf("the log does not say what is left:\n%s", log())
	}
	unblock()
	h.wantMarkers(1)

	newer := contentOp(conf.Path, "newer")
	h.mustRun([]string{"other", "reboot"}, newer, other, reboot)
	unblock()
	h.wantMarkers(0)
	h.hook = nil
	h.mustRun([]string{"other"}, newer, other, reboot)
}

// Each task body has its own scope, so an id can occur twice in one plan. The
// first gate settling its action must not make the second one forget.
func TestSameActionInTwoScopes(t *testing.T) {
	h := newOwedHost(t)
	conf := contentOp(filepath.Join(t.TempDir(), "conf"), "new")
	reload := onChange("reload", conf.ID)
	calls := 0
	h.hook = func(string) {
		calls++
		h.fail["reload"] = calls == 3 // after the first reload and "between"
	}
	h.mustFail(conf, reload, plainCommand("between"), reload)
	h.hook = nil
	h.fail["reload"] = false
	h.wantMarkers(1)
	h.mustRun([]string{"reload", "between"}, conf, reload, plainCommand("between"), reload)
}

// systemd_timer holds its reload back until a unit file changed: the same
// gate, inside one op.
func TestSystemdTimerCatchesUpOnItsReload(t *testing.T) {
	needsSystemd(t)
	h := newOwedHost(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".config/systemd/user"), 0o700); err != nil {
		t.Fatal(err)
	}
	timer := plan.Op{
		Op: plan.KindSystemdTimer, ID: "SystemdTimer[job]", Name: "job", User: true, Command: "/bin/true",
		Payload: plan.SystemdTimerPayload{OnCalendar: "daily"},
	}
	const reload = "systemctl --user daemon-reload"
	h.fail[reload] = true
	h.mustFail(timer)
	h.wantMarkers(2)
	h.fail[reload] = false
	ran, err := h.apply(context.Background(), timer)
	if err != nil || !slices.Contains(ran, reload) {
		t.Fatalf("ran %q, %v; want the reload to be made up for", ran, err)
	}
	if ran, err = h.apply(context.Background(), timer); err != nil || slices.Contains(ran, reload) {
		t.Fatalf("ran %q, %v; want no further reload", ran, err)
	}
	h.wantMarkers(0)
}

// A reload that already ran in this apply came after everything an earlier
// one changed.
func TestOwedReloadIsShared(t *testing.T) {
	needsSystemd(t)
	h := newOwedHost(t)
	unit := contentOp(filepath.Join(t.TempDir(), "x.service"), "[Unit]")
	reload := func(id string) plan.Op {
		return plan.Op{Op: plan.KindDaemonReload, ID: id, Name: "system", IfChanged: true, Watch: []string{unit.ID}}
	}
	other := plainCommand("other")
	h.fail["other"] = true
	h.mustFail(unit, other, reload("DaemonReload[system]"), reload("DaemonReload[system]"))
	h.fail["other"] = false
	h.mustRun([]string{"other", "systemctl daemon-reload"}, unit, other, reload("DaemonReload[system]"), reload("DaemonReload[system]"))
}

func TestConfigSetGateIsCaughtUp(t *testing.T) {
	h := newOwedHost(t)
	path := filepath.Join(t.TempDir(), "conf")
	resource.ResetRepository()
	set := plan.Op{Op: plan.KindConfigSet, ID: "ConfigSet[web]", Name: "web", Payload: plan.ConfigSetPayload{
		Members:    []plan.ConfigMember{{Key: "conf", Path: path, Mode: "0600", ContentB64: b64("new")}},
		Validators: []plan.Argv{{Bin: "true"}},
	}}
	other, reload := plainCommand("other"), onChange("reload", set.ID)
	h.fail["other"] = true
	h.mustFail(set, other, reload)
	h.fail["other"] = false
	h.mustRun([]string{"other", "reload"}, set, other, reload)
	h.mustRun([]string{"other"}, set, other, reload)
}

// A panicking handler is no completed apply either.
func TestPanicKeepsTheDebt(t *testing.T) {
	h := newOwedHost(t)
	conf := contentOp(filepath.Join(t.TempDir(), "conf"), "new")
	reload := onChange("reload", conf.ID)
	boom := errors.New("boom")
	h.hook = func(string) { panic(boom) }
	func() {
		defer func() {
			if r := recover(); r != boom {
				t.Fatalf("recovered %v", r)
			}
		}()
		_, _ = h.apply(context.Background(), conf, reload)
	}()
	h.hook = nil
	h.mustRun([]string{"reload"}, conf, reload)
}

// Outside a plan apply (the Ensure path) there is nobody to tell.
func TestEnsureWithoutAPlanAnnouncesToNobody(t *testing.T) {
	resource.ResetForTest()
	t.Cleanup(resource.ResetForTest)
	if err := file.Ensure(filepath.Join(t.TempDir(), "f"), options.WithContent("x")); err != nil {
		t.Fatal(err)
	}
}
