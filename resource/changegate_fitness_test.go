package resource_test

import (
	"fmt"
	"strings"
	"testing"

	opt "git.buetow.org/gonf/api/options"
	"git.buetow.org/gonf/internal/declerr"
	"git.buetow.org/gonf/resource"
	"git.buetow.org/gonf/resource/cmd"
	"git.buetow.org/gonf/resource/require"
	"git.buetow.org/gonf/resource/service"
	"git.buetow.org/gonf/resource/systemd"
	"git.buetow.org/gonf/resource/timer"
)

// refusedWith runs register with a clean declaration-error state and returns
// the declaration error it reported (internal/declerr), or nil. Option misuse
// no longer ends the process, so the refusal is asserted in-process.
func refusedWith(t *testing.T, register func()) error {
	t.Helper()
	declerr.Reset()
	t.Cleanup(declerr.Reset)
	register()
	return declerr.First()
}

// TestLegacyGateOptionsRejectedOutsideDaemonReload pins that the legacy
// IfChanged and WithWatch options, passed through the type-erased
// opt.Option path, are refused (a declaration error "does not support ...") by
// Service, Timer and Command, also next to OnChange or WatchChanges (which
// would otherwise give the gate something to watch). IfChanged arms through
// the one SetChangeWatch capability but requires opt.ChangeGated, and
// WithWatch requires opt.Watchable (SetWatch); only daemon-reload
// implements those. DaemonReload accepts them.
func TestLegacyGateOptionsRejectedOutsideDaemonReload(t *testing.T) {
	unit := resource.Resource{Type: "File", Name: "/etc/unit"}
	for _, legacy := range []struct {
		name   string
		erased opt.Option
	}{
		{"IfChanged", opt.IfChanged},
		{"WithWatch", opt.WithWatch("File[/etc/unit]")},
	} {
		for _, tc := range []struct {
			name     string
			register func(opt.Option)
			wantFail bool
		}{
			{name: "Service", wantFail: true, register: func(o opt.Option) {
				service.Present("gonf-s62-fitness", opt.ToServiceOptions(o)...)
			}},
			{name: "Service with OnChange", wantFail: true, register: func(o opt.Option) {
				service.Present("gonf-s62-fitness", append(opt.ToServiceOptions(o), opt.OnChange(unit))...)
			}},
			{name: "Timer with WatchChanges", wantFail: true, register: func(o opt.Option) {
				timer.Present("gonf-s62-fitness", append(opt.ToTimerOptions(o), opt.WatchChanges("File[/etc/unit]"))...)
			}},
			{name: "Command with OnChange", wantFail: true, register: func(o opt.Option) {
				cmd.Present("true", nil, append(opt.ToCommandOptions(o), opt.OnChange(unit))...)
			}},
			{name: "DaemonReload", register: func(o opt.Option) {
				systemd.Present(append(opt.ToDaemonReloadOptions(o), opt.DependsOn(unit))...)
			}},
		} {
			t.Run(legacy.name+"/"+tc.name, func(t *testing.T) {
				// Present only registers (no apply), so nothing touches the host.
				resource.ResetRepository()
				t.Cleanup(resource.ResetRepository)
				err := refusedWith(t, func() { tc.register(legacy.erased) })
				if got := err != nil; got != tc.wantFail {
					t.Fatalf("%s via erased option refused = %t (%v), want %t", legacy.name, got, err, tc.wantFail)
				}
				if err != nil && !strings.Contains(err.Error(), "does not support "+legacy.name) {
					t.Fatalf("refusal = %q, want it to name the unsupported %s", err, legacy.name)
				}
				if err != nil && len(resource.RegisteredIDs()) != 0 {
					t.Fatalf("a refused declaration registered %v", resource.RegisteredIDs())
				}
			})
		}
	}
}

// TestEveryGatedKindImplementsTheOneCapability pins the single change-gate
// family: every ChangeGate embedder satisfies opt.ChangeWatchable, and only
// daemon-reload also satisfies opt.ChangeGated (which embeds opt.Watchable,
// the legacy WithWatch slot the legacy spellings need).
func TestEveryGatedKindImplementsTheOneCapability(t *testing.T) {
	var _ opt.Watchable = opt.ChangeGated(nil)
	for _, tc := range []struct {
		target any
		gated  bool
	}{
		{&service.Service{}, false},
		{&timer.Timer{}, false},
		{&cmd.Cmd{}, false},
		{&require.Require{}, false},
		{&systemd.DaemonReloadResource{}, true},
	} {
		name := strings.TrimPrefix(fmt.Sprintf("%T", tc.target), "*")
		if _, ok := tc.target.(opt.ChangeWatchable); !ok {
			t.Errorf("%s does not implement opt.ChangeWatchable", name)
		}
		if _, ok := tc.target.(opt.ChangeGated); ok != tc.gated {
			t.Errorf("%s implements opt.ChangeGated = %t, want %t", name, ok, tc.gated)
		}
	}
}
