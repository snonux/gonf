package api

import (
	"slices"
	"strings"
	"testing"

	"git.buetow.org/gonf/internal/exec"
	"git.buetow.org/gonf/internal/runners"
	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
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

// TestGuardStdoutPlan pins the two new answers a guard can want, and that
// ExpectStdout("") is one of them instead of no condition at all.
func TestGuardStdoutPlan(t *testing.T) {
	body := func() {
		Command("allow", nil, Unless("list", nil, ExpectStdoutLine("httpd_t")))
		Command("relabel", nil, Unless("wrong", nil, ExpectNoStdout()))
		Command("empty", nil, Unless("wrong", nil, ExpectStdout("")))
	}
	requireHeaderVersion(t, plan.VersionNativePatterns, body)
	for name, tc := range map[string]struct {
		answers map[string]answer
		want    []string
	}{
		"converged": {map[string]answer{"list": {stdout: "a_t\nhttpd_t\n"}}, []string{"list", "wrong", "wrong"}},
		"to do": {
			map[string]answer{"list": {stdout: "my_httpd_t\n"}, "wrong": {stdout: "/x\n"}},
			[]string{"list", "allow", "wrong", "relabel", "wrong", "empty"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			log := &commandLog{answers: tc.answers}
			recordApplyOptionWithRunners(t, "guards", log.runners(), body)
			log.want(t, tc.want...)
		})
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
