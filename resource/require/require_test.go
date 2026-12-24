package require

import (
	"errors"
	"strings"
	"testing"

	"git.buetow.org/gonf/internal/declerr"
	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/internal/runners"
	"git.buetow.org/gonf/internal/testapply"
	"git.buetow.org/gonf/internal/testutil"
	"git.buetow.org/gonf/resource"
	opt "git.buetow.org/gonf/resource/options"
)

// answering fakes the check: every probe answers the same.
func answering(stdout, stderr string, exit int, err error) (*runners.Set, *int) {
	asked := 0
	return &runners.Set{Command: &runners.CommandRunners{Probe: func(string, ...string) (string, string, int, error) {
		asked++
		return stdout, stderr, exit, err
	}}}, &asked
}

func reset(t *testing.T) {
	t.Helper()
	resource.ResetForTest()
	t.Cleanup(resource.ResetForTest)
}

// A requirement is checked by an apply and by a dry run alike, and never
// counts as a change.
func TestRequireChecksInADryRunToo(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		reset(t)
		resource.SetDryRun(dryRun)
		id := Present("the uplink must be configured", "grep", []string{"-q", "x", "/etc/rc.conf"}).ID()
		if id != "Require[the uplink must be configured]" {
			t.Errorf("ID = %s", id)
		}
		met, asked := answering("", "", 0, nil)
		if err := testapply.ApplyWithRunners(met); err != nil {
			t.Fatalf("dry run %v: %v", dryRun, err)
		}
		if *asked != 1 || resource.AnyChanged(id) {
			t.Errorf("dry run %v: asked %d times, reported a change: %v", dryRun, *asked, resource.AnyChanged(id))
		}
		unmet, _ := answering("", "grep: /etc/rc.conf: gone\n", 2, nil)
		err := testapply.ApplyWithRunners(unmet)
		want := "requirement not met: the uplink must be configured (grep -q x /etc/rc.conf exited 2, want 0: grep: /etc/rc.conf: gone)"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("dry run %v: err = %v, want %q", dryRun, err, want)
		}
	}
}

func TestRequireExpectations(t *testing.T) {
	for name, tc := range map[string]struct {
		opts   []opt.RequireOption
		stdout string
		exit   int
		met    bool
	}{
		"must find nothing":  {[]opt.RequireOption{opt.ExpectExit(1)}, "", 1, true},
		"found something":    {[]opt.RequireOption{opt.ExpectExit(1)}, "x", 0, false},
		"lists no problem":   {[]opt.RequireOption{opt.ExpectNoStdout()}, "", 0, true},
		"lists a problem":    {[]opt.RequireOption{opt.ExpectNoStdout()}, "broken", 0, false},
		"line and exit code": {[]opt.RequireOption{opt.ExpectStdoutLine("ok"), opt.ExpectExit(3)}, "a\nok\n", 3, true},
	} {
		t.Run(name, func(t *testing.T) {
			reset(t)
			Present("m", "check", nil, tc.opts...)
			set, _ := answering(tc.stdout, "", tc.exit, nil)
			if err := testapply.ApplyWithRunners(set); (err == nil) != tc.met {
				t.Errorf("err = %v, want met = %v", err, tc.met)
			}
		})
	}
}

// What the check looks at may still change when something the requirement
// depends on is only previewed. The apply then has to decide, not the preview.
func TestRequireAfterAPreviewedChange(t *testing.T) {
	unusable := errors.New("no such interpreter")
	for name, tc := range map[string]struct {
		dryRun  bool
		before  resource.Status
		noted   string
		check   error
		wantErr bool
	}{
		"previewed change":           {true, resource.StatusWouldChange, "File[/etc/x]", nil, false},
		"previewed nothing":          {true, resource.StatusOK, "File[/etc/x]", nil, true},
		"real change":                {false, resource.StatusChanged, "File[/etc/x]", nil, true},
		"applied elsewhere":          {true, resource.StatusOK, "", nil, false},
		"applied elsewhere for real": {false, resource.StatusOK, "", nil, true},
		"cannot be checked yet":      {true, resource.StatusWouldChange, "File[/etc/x]", unusable, false},
		"cannot be checked":          {true, resource.StatusOK, "File[/etc/x]", unusable, true},
	} {
		t.Run(name, func(t *testing.T) {
			reset(t)
			resource.SetDryRun(tc.dryRun)
			log := testutil.CaptureLog(t, logger.LevelInfo)
			noted := []string{tc.noted}
			if tc.noted == "" {
				noted = nil
			}
			before := testapply.Register("File", "/etc/x", testapply.Noting(tc.before, noted...))
			Present("x must be loaded", "check", nil, opt.DependsOn(before))
			set, _ := answering("", "", 1, tc.check)
			if err := testapply.ApplyWithRunners(set); (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want one: %v", err, tc.wantErr)
			}
			if said := strings.Contains(log(), "dry-run: does not hold yet, would check after what it depends on: x must be loaded"); said == tc.wantErr {
				t.Errorf("log:\n%s", log())
			}
		})
	}
}

func TestGatedRequire(t *testing.T) {
	for status, want := range map[resource.Status]int{resource.StatusOK: 0, resource.StatusChanged: 1} {
		reset(t)
		watched := testapply.Register("File", "/etc/x", testapply.Noting(status, "File[/etc/x]"))
		Present("m", "check", nil, opt.OnChange(watched))
		set, asked := answering("", "", 0, nil)
		if err := testapply.ApplyWithRunners(set); err != nil || *asked != want {
			t.Errorf("status %v: asked %d times, want %d (%v)", status, *asked, want, err)
		}
	}
}

func TestSensitiveRequireWithholdsTheCheck(t *testing.T) {
	reset(t)
	Present("the key must match", "check", []string{"hunter2"}, opt.WithName("key"), opt.WithSensitive)
	set, _ := answering("hunter2", "", 1, nil)
	err := testapply.ApplyWithRunners(set)
	if err == nil || strings.Contains(err.Error(), "hunter2") || !strings.Contains(err.Error(), "the key must match (check exited 1, want 0)") {
		t.Errorf("err = %v", err)
	}
}

func TestRequireFailuresToCheck(t *testing.T) {
	reset(t)
	Present("m", "/no/such/check", nil)
	if err := testapply.Apply(); err == nil || !strings.Contains(err.Error(), "requirement not met: m (/no/such/check is not installed)") {
		t.Errorf("missing program: %v", err)
	}
	set, _ := answering("", "", -1, errors.New("no memory"))
	if err := testapply.ApplyWithRunners(set); err == nil || !strings.Contains(err.Error(), "Require[m]: cannot check: no memory") {
		t.Errorf("unusable program: %v", err)
	}
}

func TestRefusedRequire(t *testing.T) {
	for want, declare := range map[string]func(){
		"must say what is wrong": func() { Present(" ", "true", nil) },
		"must be a single line":  func() { Present("a\nb", "true", nil) },
		"missing the command":    func() { Present("m", "", nil) },
		"needs a line to look":   func() { Present("m", "true", nil, opt.ExpectStdoutLine(" ")) },
	} {
		reset(t)
		declare()
		if err := declerr.First(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("declaration error = %v, want %q", err, want)
		}
		if ids := resource.RegisteredIDs(); len(ids) != 0 {
			t.Errorf("a refused requirement was registered: %v", ids)
		}
	}
}
