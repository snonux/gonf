package api

import (
	"path/filepath"
	"slices"
	"testing"

	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
)

// TestScriptPlan pins what Script stands for, and that its extra options win.
func TestScriptPlan(t *testing.T) {
	src := filepath.Join(t.TempDir(), "backup")
	writeFixtureFile(t, src, "#!/bin/sh\n")
	requireSamePlan(t, func() {
		Script("/usr/local/sbin/backup", src)
		Script(DestHome("bin/backup"), src, WithMode(0o700), WithName("mine"))
	}, func() {
		File("/usr/local/sbin/backup", WithSource(src), WithMode(0o755), WithParents, WithSyntaxCheck)
		File(DestHome("bin/backup"), WithSource(src), WithMode(0o700), WithParents, WithSyntaxCheck, WithName("mine"))
	})
	requireHeaderVersion(t, plan.VersionNativePatterns, func() { Script("/x", src) })
}

// TestUnitFilesPlan pins that SystemdUnits installs unit files the way a
// recipe would that declares them itself and passes them to FanIn.
func TestUnitFilesPlan(t *testing.T) {
	dir := t.TempDir()
	service, timer, dropIn := filepath.Join(dir, "a.service.tmpl"), filepath.Join(dir, "a.timer"), filepath.Join(dir, "sync.conf")
	for _, path := range []string{service, timer, dropIn} {
		writeFixtureFile(t, path, "[Unit]\n")
	}
	data := map[string]any{"X": 1}
	unit := func(path string, opts ...FileOption) Resource {
		return File(path, append(opts, WithMode(0o644), WithParents)...)
	}
	for name, bus := range map[string]struct {
		dir  string
		opts []SystemdUnitsOption
	}{
		"system": {"/etc/systemd/system/", nil},
		"user":   {DestHome(".config/systemd/user") + "/", []SystemdUnitsOption{WithUserBus()}},
	} {
		t.Run(name, func(t *testing.T) {
			requireSamePlan(t, func() {
				pkg := Package("a")
				script := Script("/usr/local/sbin/a", timer)
				SystemdUnits(append([]SystemdUnitsOption{
					ActivateTimer("a", WithRestart),
					UnitFile(service, WithTemplateData(data), DependsOn(pkg)),
					FanIn(script),
					UnitFile(timer),
					UnitFileAs("b@1.service.d/10-sync.conf", dropIn),
					UnitContent("a.socket", "[Socket]\n", WithSensitive),
				}, bus.opts...)...)
			}, func() {
				pkg := Package("a")
				script := Script("/usr/local/sbin/a", timer)
				SystemdUnits(append([]SystemdUnitsOption{
					FanIn(script,
						unit(bus.dir+"a.service", WithSource(service), WithTemplateData(data), DependsOn(pkg)),
						unit(bus.dir+"a.timer", WithSource(timer)),
						unit(bus.dir+"b@1.service.d/10-sync.conf", WithSource(dropIn)),
						unit(bus.dir+"a.socket", WithContent("[Socket]\n"), WithSensitive),
					),
					ActivateTimer("a", WithRestart),
				}, bus.opts...)...)
			})
		})
	}
}

// TestUnitFilesAreMembers: depending on the composition is depending on the
// files it installs. Without an activation it only installs and reloads.
func TestUnitFilesAreMembers(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	got := SystemdUnits(UnitContent("a.service", "x"), UnitContent("a.timer", "y")).Dependencies()
	want := []string{"File[/etc/systemd/system/a.service]", "File[/etc/systemd/system/a.timer]", "DaemonReload[system]"}
	if !slices.Equal(got, want) {
		t.Errorf("members %v, want %v", got, want)
	}
}

func TestUnitFileNames(t *testing.T) {
	for name, ok := range map[string]bool{
		"a.service": true, "a-b@1.timer": true, `dev-disk-by\x2did.swap`: true, "a.b.mount": true,
		"a.service.d/x.conf": true, "service.d/x.conf": true, "wg-quick@wg0.service.d/10-firewalld.conf": true,
		"": false, "a": false, "a.conf": false, "service": false, ".service": false, "a.service.tmpl": false,
		"a.service.d": false, "a.service.d/x": false, "a.service.d/x.service": false,
		"/etc/systemd/system/a.service": false, "../a.service": false, "a.service.d/../x.conf": false, "a b.service": false,
	} {
		if got := unitFileName.MatchString(name); got != ok {
			t.Errorf("%q accepted = %v, want %v", name, got, ok)
		}
	}
	requireDeclErr(t, `SystemdUnits: "a.conf" names neither a unit (backup.timer) nor a drop-in (backup.service.d/local.conf)`, func() {
		SystemdUnits(UnitContent("a.service", "x"), UnitFile("/assets/a.conf"))
	})
	if ids := resource.RegisteredIDs(); len(ids) != 0 {
		t.Errorf("a refused composition registered %v", ids)
	}
}
