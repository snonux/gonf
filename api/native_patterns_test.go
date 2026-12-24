package api

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/gonf/internal/exec"
	"git.buetow.org/gonf/internal/runners"
	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
	"git.buetow.org/gonf/resource/file"
)

// commandLog fakes every command and probe of an apply and logs them. A
// command answers with what answers holds for its line, or with exit 0.
type commandLog struct {
	ran     []string
	answers map[string]answer
}

type answer struct {
	stdout string
	exit   int
}

func (l *commandLog) runners() *runners.Set {
	run := func(name string, args ...string) (string, string, int, error) {
		line := strings.Join(append([]string{name}, args...), " ")
		l.ran = append(l.ran, line)
		return l.answers[line].stdout, "", l.answers[line].exit, nil
	}
	return &runners.Set{Command: &runners.CommandRunners{
		Probe: run,
		Run:   func(_ exec.Opts, name string, args ...string) (string, string, int, error) { return run(name, args...) },
	}}
}

func (l *commandLog) want(t *testing.T, lines ...string) {
	t.Helper()
	if !slices.Equal(l.ran, lines) {
		t.Errorf("ran %q, want %q", l.ran, lines)
	}
}

func requireHeaderVersion(t *testing.T, want int, body func()) {
	t.Helper()
	encoded := recordEncoded(t, body)
	ops, err := plan.DecodePlanBytes([]byte(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if ops[0].Version != want {
		t.Errorf("header version = %d, want %d:\n%s", ops[0].Version, want, encoded)
	}
}

// TestRequirePlan takes a Require with every option through a recorded,
// encoded and decoded plan.
func TestRequirePlan(t *testing.T) {
	body := func() {
		first := Command("prepare", nil)
		Require("the key must be there", "test", List("-s", "/key"), WithName("key"), DependsOn(first))
		Require("nobody else may own the interface", "grep", List("-q", "other", DestHome("rc.conf")), ExpectExit(1), OnChange(first))
		Require("the module must be loaded", "lsmod", nil, ExpectStdoutLine("wireguard"))
	}
	encoded := recordEncoded(t, body)
	for _, want := range []string{
		`{"op":"require","id":"Require[key]","name":"key","deps":["Command[prepare]"],"message":"the key must be there","check":{"bin":"test","args":["-s","/key"]}}`,
		`"check":{"bin":"grep","args":["-q","other","${HOME}/rc.conf"],"expect_exit":1}}`,
		`"check":{"bin":"lsmod","expect_stdout":"wireguard","stdout_line":true}}`,
	} {
		if !strings.Contains(encoded, want+"\n") {
			t.Errorf("no line %s in\n%s", want, encoded)
		}
	}
	requireHeaderVersion(t, plan.VersionNativePatterns, body)

	t.Setenv("HOME", "/h")
	log := &commandLog{answers: map[string]answer{"grep -q other /h/rc.conf": {exit: 1}, "lsmod": {stdout: "a\nwireguard\n"}}}
	recordApplyOptionWithRunners(t, "require", log.runners(), body)
	log.want(t, "prepare", "test -s /key", "grep -q other /h/rc.conf", "lsmod")
	if resource.AnyChanged("Require[key]") {
		t.Error("a requirement reported a change")
	}
}

// TestRequireElevates: a requirement of a privileged task is checked by the
// privileged apply.
func TestRequireElevates(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	Task("priv", "", func() {
		Require("a", "true", nil, WithElevate)
		Require("b", "true", nil)
	})
	ops, err := RecordPlan("priv", "", "priv")
	if err != nil {
		t.Fatal(err)
	}
	if !ops[1].Elevate || ops[2].Elevate {
		t.Errorf("elevate = %v, %v; want only the first", ops[1].Elevate, ops[2].Elevate)
	}
}

// TestHomeInCommands: ${HOME} is the destination's in the binary and the
// arguments of a command and of its guards, while a script keeps its own.
func TestHomeInCommands(t *testing.T) {
	body := func() {
		Command(DestHome("bin/tool"), List("--in", DestHome("in"), "--out="+DestHome("out")),
			Unless(DestHome("bin/check"), List(DestHome("state"))),
			OnlyIf("test", List("-d", DestHome())))
		Command("sh", List("-c", "echo ${HOME}/x"), WithName("script"))
	}
	requireHeaderVersion(t, plan.VersionNativePatterns, body)
	t.Setenv("HOME", "/h")
	log := &commandLog{answers: map[string]answer{"/h/bin/check /h/state": {exit: 1}}}
	recordApplyOptionWithRunners(t, "home", log.runners(), body)
	log.want(t, "/h/bin/check /h/state", "test -d /h", "/h/bin/tool --in /h/in --out=${HOME}/out", "sh -c echo ${HOME}/x")
}

// TestHomeInValidators: the same holds for the programs that check files.
func TestHomeInValidators(t *testing.T) {
	home := t.TempDir()
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	script := "#!/bin/sh\necho \"$@\" >> " + home + "/log\ntest -e \"$1\"\n"
	if err := os.WriteFile(filepath.Join(home, "check"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	body := func() {
		File(DestHome("a"), WithContent("x"),
			WithValidation(DestHome("check"), List(CandidatePath, DestHome("1"))),
			WithLiveValidation(DestHome("check"), List(DestHome("a"), DestHome("2"))))
		ConfigSet("set", ConfigFile("b", DestHome("b"), WithContent("x")),
			WithSetValidation(DestHome("check"), List(DestHome("a"), DestHome("3"))))
	}
	requireHeaderVersion(t, plan.VersionNativePatterns, body)
	recordApplyOption(t, "validators", body)
	log, err := os.ReadFile(filepath.Join(home, "log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range List(home+"/1\n", home+"/a "+home+"/2\n", home+"/a "+home+"/3\n") {
		if !strings.Contains(string(log), want) {
			t.Errorf("checks ran with\n%s\nwant %q", log, want)
		}
	}
}

// TestGuardStdoutPlan pins the two new answers a guard can want, and that
// ExpectStdout("") still is no condition at all.
func TestGuardStdoutPlan(t *testing.T) {
	body := func() {
		Command("allow", nil, Unless("list", nil, ExpectStdoutLine("httpd_t")))
		Command("relabel", nil, Unless("wrong", nil, ExpectNoStdout()))
		Command("anything", nil, Unless("wrong", nil, ExpectStdout("")))
	}
	requireHeaderVersion(t, plan.VersionNativePatterns, body)
	for name, tc := range map[string]struct {
		answers map[string]answer
		want    []string
	}{
		"converged": {map[string]answer{"list": {stdout: "a_t\nhttpd_t\n"}}, []string{"list", "wrong", "wrong"}},
		"to do": {
			map[string]answer{"list": {stdout: "my_httpd_t\n"}, "wrong": {stdout: "/x\n"}},
			[]string{"list", "allow", "wrong", "relabel", "wrong"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			log := &commandLog{answers: tc.answers}
			recordApplyOptionWithRunners(t, "guards", log.runners(), body)
			log.want(t, tc.want...)
		})
	}
}

// olderPlan is a plan as gonf 0.27 recorded it for files in dir, all of which
// means something else in a plan of today. Both validators are dir/check.
func olderPlan(version int, dir string) []plan.Op {
	at := func(name string) string { return filepath.Join(dir, name) }
	const content = "eA==" // x
	return []plan.Op{
		{Op: plan.KindPlan, Version: version, ID: "older"},
		{Op: plan.KindCommand, ID: "Command[run]", Name: "run", Payload: plan.CommandPayload{
			Bin: "run", Args: List("${HOME}/a"), OnlyIf: &plan.Guard{Bin: "guard", Args: List("${HOME}")},
		}},
		{Op: plan.KindFile, ID: "File[lines]", Path: at("lines"), Payload: plan.FilePayload{AddLines: List("new")}},
		{Op: plan.KindFile, ID: "File[checked]", Path: at("checked"), Payload: plan.FilePayload{
			ContentB64: content, ValidationBin: at("check"), ValidationArgs: List(CandidatePath, "${HOME}"),
		}},
		{Op: plan.KindConfigSet, ID: "ConfigSet[set]", Name: "set", Payload: plan.ConfigSetPayload{
			Members:    []plan.ConfigMember{{Key: "m", Path: at("member"), ContentB64: content}},
			Validators: []plan.Argv{{Bin: at("check"), Args: List(MemberPath("m"), "${HOME}")}},
		}},
	}
}

// TestOlderPlansKeepTheirMeaning: a plan that was recorded before arguments
// could start with ${HOME}, and before a line edit kept the attributes of the
// file, is applied as it was meant.
func TestOlderPlansKeepTheirMeaning(t *testing.T) {
	t.Setenv("HOME", "/home/gonfy")
	for version, want := range map[int]struct {
		home string
		mode os.FileMode
	}{
		plan.VersionNativePatterns - 1: {"${HOME}", 0o640},
		plan.VersionNativePatterns:     {"/home/gonfy", 0o604},
	} {
		t.Run(fmt.Sprintf("schema %d", version), func(t *testing.T) {
			dir := t.TempDir()
			mustWriteMode(t, filepath.Join(dir, "lines"), "old\n", 0o604)
			seen := filepath.Join(dir, "seen")
			mustWriteMode(t, filepath.Join(dir, "check"), "#!/bin/sh\necho \"$2\" >> "+seen+"\n", 0o700)
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			log := &commandLog{}
			ctx := runners.WithSet(context.Background(), log.runners())
			if err := plan.ApplyWithContext(ctx, olderPlan(version, dir), plan.Facts{}, ""); err != nil {
				t.Fatal(err)
			}
			log.want(t, "guard "+want.home, "run "+want.home+"/a")
			if got, _ := os.ReadFile(seen); string(got) != want.home+"\n"+want.home+"\n" {
				t.Errorf("the validators were called with %q, want twice %s", got, want.home)
			}
			if info, err := os.Stat(filepath.Join(dir, "lines")); err != nil || info.Mode().Perm() != want.mode {
				t.Errorf("mode after the line edit = %v (%v), want %v", info.Mode(), err, want.mode)
			}
		})
	}
}

// mustWriteMode writes a file with exactly that mode, whatever the umask is.
func mustWriteMode(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	mustWrite(t, path, []byte(content))
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// TestNoCronWithLegacyCommandPlan: the legacy line of a retired job reaches
// the destination.
func TestNoCronWithLegacyCommandPlan(t *testing.T) {
	const keep = "0 3 * * * /bin/keep\n"
	tab := "*/5 * * * * /bin/old\n" + keep
	set := &runners.Set{Cron: &runners.CronRunners{
		Read:  func(string, ...string) (string, string, int, error) { return tab, "", 0, nil },
		Write: func(stdin, _ string, _ ...string) (string, string, int, error) { tab = stdin; return "", "", 0, nil },
	}}
	body := func() { NoCron("old", WithLegacyCommand("/bin/old")) }
	requireHeaderVersion(t, plan.VersionNativePatterns, body)
	recordApplyOptionWithRunners(t, "nocron", set, body)
	if tab != keep {
		t.Errorf("crontab = %q, want %q", tab, keep)
	}
}

// TestIfExistsPlan: a missing path stays missing and counts as skipped, an
// existing one is managed as without the option. The destination decides.
func TestIfExistsPlan(t *testing.T) {
	requireHeaderVersion(t, plan.VersionNativePatterns, func() { Dir("/d", IfExists) })
	source := t.TempDir()
	mustWrite(t, filepath.Join(source, "new"), []byte("new"))
	for name, exists := range map[string]bool{"missing": false, "existing": true} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			at := func(name string) string { return filepath.Join(root, name) }
			body := func() {
				EnsureFile(at("ensure"), WithMode(0o600), IfExists)
				File(at("content"), WithContent("new"), WithMode(0o600), IfExists)
				File(at("lines"), WithLine("new"), WithMode(0o600), WithName("lines"), IfExists)
				Dir(at("dir"), WithMode(0o700), IfExists)
				Dir(at("tree"), WithSource(source), WithMode(0o700), IfExists)
				Dir(at("glob"), WithSourceGlob(filepath.Join(source, "*")), WithMode(0o700), IfExists)
			}
			if exists {
				for _, file := range List("ensure", "content", "lines") {
					mustWrite(t, at(file), []byte("old\n"))
				}
				for _, dir := range List("dir", "tree", "glob") {
					if err := os.Mkdir(at(dir), 0o755); err != nil {
						t.Fatal(err)
					}
				}
			}
			recordApplyOption(t, "if_exists", body)
			if !exists {
				entries, err := os.ReadDir(root)
				if err != nil || len(entries) != 0 {
					t.Errorf("created %v (%v)", entries, err)
				}
				var summary strings.Builder
				if resource.PrintSummary(&summary); summary.String() != "summary: 0 ok, 0 changed, 6 skipped, 0 would-change\n" {
					t.Error(summary.String())
				}
				return
			}
			for file, want := range map[string]string{
				"ensure": "old\n", "content": "new", "lines": "old\nnew\n", "tree/new": "new", "glob/new": "new",
			} {
				if got, err := os.ReadFile(at(file)); err != nil || string(got) != want {
					t.Errorf("%s = %q (%v), want %q", file, got, err, want)
				}
			}
			for path, want := range map[string]os.FileMode{"ensure": 0o600, "content": 0o600, "lines": 0o600, "dir": 0o700, "tree": 0o700, "glob": 0o700} {
				if info, err := os.Stat(at(path)); err != nil || info.Mode().Perm() != want {
					t.Errorf("%s: %v (%v), want %v", path, info.Mode(), err, want)
				}
			}
		})
	}
}

// TestIfExistsLooksAtTheDestinationTime: a path an earlier op of the same
// apply creates counts, and what the check cannot see is an error.
func TestIfExistsLooksAtTheDestinationTime(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "f")
	recordApplyOption(t, "created_before", func() {
		created := File(path, WithContent("x"), WithName("create"))
		EnsureFile(path, WithMode(0o600), IfExists, DependsOn(created))
	})
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v (%v)", info.Mode(), err)
	}
	if err := file.EnsurePresent(filepath.Join(path, "below"), IfExists); err == nil {
		t.Error("a path below a file is not a missing one")
	}
}

func TestEnsureDirRefusesIfExists(t *testing.T) {
	requireDeclErr(t, "use Dir(..., IfExists)", func() { EnsureDir(t.TempDir(), IfExists) })
	ResetForTest()
	t.Cleanup(ResetForTest)
	Task("ensure", "", func() { EnsureDir("/d", IfExists) })
	if _, err := RecordPlan("ensure", "", "ensure"); err == nil || !strings.Contains(err.Error(), "use Dir(..., IfExists)") {
		t.Errorf("err = %v", err)
	}
}
