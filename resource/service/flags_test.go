package service

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/gonf/internal/runners"
	"git.buetow.org/gonf/resource"
	"git.buetow.org/gonf/resource/systemd"
)

// fakeFlagBackend is fakeBackend plus the flagger capability: its stored
// flags start as current, and setFlags records a "flags" pseudo-verb in
// done so a test sees where it ran among the verbs.
type fakeFlagBackend struct {
	fakeBackend
	current string
	probed  int
}

func (f *fakeFlagBackend) flagsMatch(_ unit, want string) (bool, error) {
	f.probed++
	return f.current == want, nil
}

func (f *fakeFlagBackend) setFlags(_ unit, flags string) error {
	f.current = flags
	f.done = append(f.done, "flags")
	return nil
}

func (f *fakeFlagBackend) describeFlags(u unit, flags string) (would, did string) {
	return "fake flags " + flags, "fake flags " + flags
}

// withFlagsSvc returns s with WithFlags(flags) applied.
func withFlagsSvc(s Service, flags string) Service { s.SetFlags(flags); return s }

// TestApplyWithFlagsPolicy pins the flags policy: flags are set after an
// enable and before start/restart, a flags change fires the restart even
// while the change gate holds it, a match changes nothing (so a gated
// restart stays held), and a not-yet-enabled service always gets its flags
// without a probe.
func TestApplyWithFlagsPolicy(t *testing.T) {
	gated := withRestartSvc(Service{name: "d"})
	gated.Gated = true
	for _, tt := range []struct {
		name             string
		svc              Service
		running, enabled bool
		current          string
		wantDone         []verb
		wantProbed       int
		wantNote         resource.Status
	}{
		{name: "enable, flags, start", svc: withFlagsSvc(Service{name: "d"}, "-v"),
			wantDone: []verb{verbEnable, "flags", verbStart}, wantNote: resource.StatusChanged},
		{name: "flags before start", svc: withFlagsSvc(Service{name: "d"}, "-v"), enabled: true,
			wantDone: []verb{"flags", verbStart}, wantProbed: 1, wantNote: resource.StatusChanged},
		{name: "flags change fires a held restart", svc: withFlagsSvc(gated, "-v"), running: true, enabled: true,
			wantDone: []verb{"flags", verbRestart}, wantProbed: 1, wantNote: resource.StatusChanged},
		{name: "flags change without restart only sets flags", svc: withFlagsSvc(Service{name: "d"}, "-v"), running: true, enabled: true,
			wantDone: []verb{"flags"}, wantProbed: 1, wantNote: resource.StatusChanged},
		{name: "matching flags keep the gate holding", svc: withFlagsSvc(gated, "-v"), running: true, enabled: true, current: "-v",
			wantProbed: 1, wantNote: resource.StatusSkipped},
		{name: "matching empty flags are converged", svc: withFlagsSvc(Service{name: "d"}, ""), running: true, enabled: true,
			wantProbed: 1, wantNote: resource.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resource.ResetReport()
			fb := &fakeFlagBackend{fakeBackend: fakeBackend{isRunning: tt.running, isEnabled: tt.enabled}, current: tt.current}
			if err := tt.svc.applyWith(fb); err != nil {
				t.Fatalf("applyWith: %v", err)
			}
			if !slices.Equal(fb.done, tt.wantDone) || fb.probed != tt.wantProbed {
				t.Errorf("done = %v probed %d, want %v probed %d", fb.done, fb.probed, tt.wantDone, tt.wantProbed)
			}
			assertStatus(t, "Service[d]", tt.wantNote)
		})
	}
}

// TestFlagsRefusedOnSystemd pins that WithFlags on a backend without a
// flagger (systemd) fails before any probe or action.
func TestFlagsRefusedOnSystemd(t *testing.T) {
	var calls [][]string
	fake := func(name string, args ...string) (string, string, int, error) {
		calls = append(calls, append([]string{name}, args...))
		return "", "", 0, nil
	}
	s := withFlagsSvc(Service{name: "httpd"}, "")
	err := s.applyWith(systemdBackend{client: systemd.NewClient(&runners.SystemdRunners{Run: fake})})
	if !errors.Is(err, errFlagsUnsupported) || !strings.Contains(err.Error(), "service[httpd]: WithFlags is only supported on the BSD rc backends") {
		t.Fatalf("err = %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("systemctl ran before the refusal: %v", calls)
	}
}

// recordingRunner fakes a BSD runner: out answers each probe (keyed by the
// joined argv), and every other call is recorded as a mutation.
func recordingRunner(out map[string]string, calls *[][]string) runner {
	return func(name string, args ...string) (string, string, int, error) {
		argv := strings.Join(append([]string{name}, args...), " ")
		if stdout, ok := out[argv]; ok {
			return stdout, "", 0, nil
		}
		*calls = append(*calls, append([]string{name}, args...))
		return "", "", 0, nil
	}
}

// TestRcctlFlags pins the OpenBSD flags commands: rcctl get NAME flags as
// the probe, and rcctl set NAME flags with the flags as one argument, or
// none for empty flags (rcctl then writes the plain NAME_flags= line).
func TestRcctlFlags(t *testing.T) {
	for _, tt := range []struct {
		flags, current string
		want           [][]string
	}{
		{"", "", nil},
		{"", "-v", [][]string{{"rcctl", "set", "httpd", "flags"}}},
		{"-d -v", "", [][]string{{"rcctl", "set", "httpd", "flags", "-d -v"}}},
		{"-d -v", "-d -v", nil},
	} {
		resource.ResetReport()
		var calls [][]string
		run := recordingRunner(map[string]string{
			"rcctl check httpd": "", "rcctl get httpd status": "", "rcctl get httpd flags": tt.current + "\n",
		}, &calls)
		s := withFlagsSvc(Service{name: "httpd"}, tt.flags)
		if err := s.applyWith(rcctlBackend{run: run}); err != nil {
			t.Fatalf("applyWith(%q over %q): %v", tt.flags, tt.current, err)
		}
		if !reflect.DeepEqual(calls, tt.want) {
			t.Fatalf("flags %q over %q: calls %v, want %v", tt.flags, tt.current, calls, tt.want)
		}
	}
}

// TestFreeBSDFlags pins the FreeBSD flags commands: sysrc -n -i NAME_flags
// as the probe (an unset variable prints nothing, matching empty flags) and
// sysrc NAME_flags=FLAGS as one argv.
func TestFreeBSDFlags(t *testing.T) {
	for _, tt := range []struct {
		flags, current string
		want           [][]string
	}{
		{"", "", nil},
		{"-4", "", [][]string{{"sysrc", "nginx_flags=-4"}}},
		{"", "-4", [][]string{{"sysrc", "nginx_flags="}}},
	} {
		resource.ResetReport()
		var calls [][]string
		run := recordingRunner(map[string]string{
			"service nginx status": "", "service nginx enabled": "", "sysrc -n -i nginx_flags": tt.current + "\n",
		}, &calls)
		s := withFlagsSvc(Service{name: "nginx"}, tt.flags)
		if err := s.applyWith(freebsdBackend{run: run}); err != nil {
			t.Fatalf("applyWith: %v", err)
		}
		if !reflect.DeepEqual(calls, tt.want) {
			t.Fatalf("flags %q over %q: calls %v, want %v", tt.flags, tt.current, calls, tt.want)
		}
	}
	s := withFlagsSvc(Service{name: "my-daemon"}, "-v")
	err := s.applyWith(freebsdBackend{run: recordingRunner(map[string]string{
		"service my-daemon status": "", "service my-daemon enabled": ""}, new([][]string))})
	if err == nil || !strings.Contains(err.Error(), "shell identifier") {
		t.Fatalf("a non-identifier service name must be refused, err = %v", err)
	}
}
