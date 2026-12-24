package api

import (
	"testing"

	"git.buetow.org/gonf/internal/declerr"
	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
)

// TestConfFilesPlan pins what the three helpers record: what a recipe wrote
// by hand before, under a name of its own.
func TestConfFilesPlan(t *testing.T) {
	requireSamePlan(t, func() {
		RcConf(List("pf_enable", "YES", "pf_rules", "/etc/pf.conf", "pf_enable", "YES"))
		RcConf(List("greeting", `say "$5"`), WithoutLine("old=1"), WithMode(0o600), WithName("greeting"))
		LoaderConf(List("net.inet.carp.allow", "0", "hw.usb.quirk.0", "0x1d6b 0x0104 ${x}"))
		Newsyslog(List("/var/log/a root:wheel 600 5 1024 * Z", "/var/log/b 600 5 1024 *"))
	}, func() {
		File("/etc/rc.conf", RootOwned, WithName("/etc/rc.conf:pf_enable,pf_rules"),
			WithShellVars("pf_enable", "YES", "pf_rules", "/etc/pf.conf"))
		File("/etc/rc.conf", Perm(0o600, Root), WithName("greeting"),
			WithKeyedLine("greeting=", `greeting="say \"\$5\""`), WithoutLine("old=1"))
		File("/boot/loader.conf", RootOwned, WithName("/boot/loader.conf:net.inet.carp.allow,hw.usb.quirk.0"),
			WithKeyedLine("net.inet.carp.allow=", `net.inet.carp.allow="0"`),
			WithKeyedLine("hw.usb.quirk.0=", `hw.usb.quirk.0="0x1d6b 0x0104 ${x}"`))
		File("/etc/newsyslog.conf", RootOwned, WithName("/etc/newsyslog.conf:/var/log/a,/var/log/b"),
			WithKeyedRow("/var/log/a root:wheel 600 5 1024 * Z"), WithKeyedRow("/var/log/b 600 5 1024 *"))
	})
	requireHeaderVersion(t, plan.VersionKeyedLines, func() { RcConf(List("a", "b")) })
	requireHeaderVersion(t, plan.VersionNativePatterns, func() { Newsyslog(List("/a 600 1 1 *")) })
}

// TestConfFilesWatchedByDirectory: a gate on the directory covers them, as it
// covers any other file in there.
func TestConfFilesWatchedByDirectory(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	id := RcConf(List("a", "b")).ID()
	if !resource.WatchFires("Directory[/etc]", id) || resource.WatchFires("Directory[/boot]", id) {
		t.Errorf("Directory[/etc] does not cover %s", id)
	}
}

func TestConfFilesMisuse(t *testing.T) {
	for want, declare := range map[string]func(){
		"RcConf: ParseKV: odd number of elements (1)":          func() { RcConf(List("a")) },
		`"net.inet.x" is no rc.conf variable (LoaderConf and`:  func() { RcConf(List("net.inet.x", "1")) },
		"RcConf: the value of a must be a single line":         func() { RcConf(List("a", "x\ny")) },
		`RcConf: conflicting values for "a"`:                   func() { RcConf(List("a", "1", "a", "2")) },
		`LoaderConf: "a b" is no loader.conf variable`:         func() { LoaderConf(List("a b", "1")) },
		"the value of a must not contain any of \"\\":          func() { LoaderConf(List("a", `say "x"`)) },
		`Newsyslog: "/var/log/a 600 5" is no row of newsyslog`: func() { Newsyslog(List("/var/log/a 600 5")) },
		`"relative 600 5 1 *" is no row`:                       func() { Newsyslog(List("relative 600 5 1 *")) },
		"declared with two different lines":                    func() { Newsyslog(List("/a 600 5 1 *", "/a 600 6 1 *")) },
		"cannot be combined with WithContent":                  func() { RcConf(List("a", "1"), WithContent("x")) },
		"IsAbsent would remove all of /etc/rc.conf":            func() { RcConf(List("a", "1"), IsAbsent) },
		"IsAbsent would remove all of /boot/loader.conf":       func() { LoaderConf(List("a", "1"), IsAbsent) },
		"IsAbsent would remove all of /etc/newsyslog.conf":     func() { Newsyslog(List("/a 600 5 1 *"), WithName("n"), IsAbsent) },
	} {
		requireDeclErr(t, want, declare)
		if ids := resource.RegisteredIDs(); len(ids) != 0 {
			t.Errorf("%s: registered %v", want, ids)
		}
	}
}

func TestConfFilesWithNothingToSet(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	for _, r := range []Resource{RcConf(nil), LoaderConf(nil), Newsyslog(nil)} {
		if len(r.Dependencies()) != 0 {
			t.Errorf("a dependency on nothing: %v", r.Dependencies())
		}
	}
	if len(resource.RegisteredIDs()) != 0 || declerr.First() != nil {
		t.Errorf("registered %v (%v)", resource.RegisteredIDs(), declerr.First())
	}
}
