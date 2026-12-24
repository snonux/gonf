package pending

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"
)

const (
	action = "Service[httpd]"
	change = "File[/etc/httpd.conf]"
)

func location(t *testing.T) Location {
	t.Helper()
	loc := Location{Base: t.TempDir()}
	bootAt(&loc, "boot-1", -time.Hour)
	return loc
}

// bootAt makes the host run in the boot id, which began that long from now.
func bootAt(loc *Location, id string, fromNow time.Duration) {
	boot := Boot{ID: id, Began: time.Now().Add(fromNow)}
	loc.Boot = func() Boot { return boot }
}

func open(t *testing.T, loc Location) *Store {
	t.Helper()
	s, err := Open(loc)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func files(t *testing.T, s *Store) []string {
	t.Helper()
	entries, err := os.ReadDir(s.Dir())
	must(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestMarkOutlivesTheProcess(t *testing.T) {
	loc := location(t)
	s := open(t, loc)
	if s.Owed(action, change) {
		t.Fatal("a fresh store owes something")
	}
	if _, err := os.Lstat(filepath.Join(loc.Base, "gonf")); !os.IsNotExist(err) {
		t.Fatalf("opening a store must not create it: %v", err)
	}
	must(t, s.Mark(action, change))
	must(t, s.Mark(action, change)) // a second time is no error

	again := open(t, loc)
	if !again.Owed(action, change) {
		t.Fatal("the marker was not found again")
	}
	if again.Owed(action, "File[/etc/other]") || again.Owed("Service[other]", change) {
		t.Fatal("the marker counts for another pair")
	}
	must(t, again.Settle(action, change, "File[/etc/other]"))
	if again.Owed(action, change) || open(t, loc).Owed(action, change) {
		t.Fatal("a settled action is still owed")
	}
}

func TestMarkerFilesArePrivateAndReadable(t *testing.T) {
	loc := location(t)
	s := open(t, loc)
	must(t, s.Mark(action, change))
	for _, dir := range []string{filepath.Join(loc.Base, "gonf"), s.Dir()} {
		info, err := os.Stat(dir)
		must(t, err)
		if info.Mode().Perm() != 0o700 {
			t.Errorf("%s has mode %v, want 0700", dir, info.Mode().Perm())
		}
	}
	names := files(t, s)
	if len(names) != 1 {
		t.Fatalf("files = %v, want one", names)
	}
	path := filepath.Join(s.Dir(), names[0])
	info, err := os.Stat(path)
	must(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("marker has mode %v, want 0600", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	must(t, err)
	var m marker
	must(t, json.Unmarshal(data, &m))
	if m.Action != action || m.Change != change || m.Time == "" {
		t.Errorf("marker says %+v", m)
	}
}

// A command that was running when the host went down is not owed any more,
// and says so until it is forgotten.
func TestRunningAcrossAReboot(t *testing.T) {
	loc := location(t)
	s := open(t, loc)
	must(t, s.Mark(action, change))
	must(t, s.Mark("Service[other]", change))
	must(t, s.Start(action))

	same := open(t, loc)
	if !same.Owed(action, change) || len(same.Rebooted()) != 0 {
		t.Fatal("within one boot a killed action stays owed")
	}
	must(t, same.Start(action)) // the .running file of the killed one is replaced

	bootAt(&loc, "boot-2", time.Minute)
	after := open(t, loc)
	if got := after.Rebooted(); !slices.Equal(got, []string{action}) {
		t.Fatalf("Rebooted() = %v, want the action", got)
	}
	if after.Owed(action, change) || !after.Owed("Service[other]", change) {
		t.Fatal("only the action that was running is given up")
	}
	must(t, after.Forget(action))
	if len(after.Rebooted()) != 0 || len(files(t, after)) != 1 {
		t.Fatalf("Forget left %v, %v", after.Rebooted(), files(t, after))
	}
	must(t, after.Mark(action, change))
	if !after.Owed(action, change) {
		t.Fatal("a forgotten action can be owed again")
	}
}

func TestStopKeepsTheDebt(t *testing.T) {
	loc := location(t)
	s := open(t, loc)
	must(t, s.Mark(action, change))
	must(t, s.Start(action))
	must(t, s.Stop(action))
	bootAt(&loc, "boot-2", time.Minute)
	if s = open(t, loc); !s.Owed(action, change) || len(s.Rebooted()) != 0 {
		t.Fatal("a failed action must stay owed, also in the next boot")
	}
}

// lastSeen makes action's .running file that much older than now.
func lastSeen(t *testing.T, s *Store, ago time.Duration) {
	t.Helper()
	then := time.Now().Add(-ago)
	must(t, os.Chtimes(filepath.Join(s.Dir(), runningName(action)), then, then))
}

// A command was running, and much later the host rebooted for another reason:
// the command has not done its work yet. It gets one more try, not one after
// every boot. Without boot ids the times alone tell.
func TestUnrelatedRebootKeepsTheDebtOnce(t *testing.T) {
	for _, ids := range [][]string{{"boot-1", "boot-2", "boot-3"}, {"", "", ""}} {
		loc := location(t)
		bootAt(&loc, ids[0], -10*time.Hour)
		s := open(t, loc)
		must(t, s.Mark(action, change))
		must(t, s.Start(action))
		lastSeen(t, s, 9*time.Hour)

		bootAt(&loc, ids[1], -4*time.Hour)
		if s = open(t, loc); !s.Owed(action, change) || len(s.Rebooted()) != 0 {
			t.Fatalf("boot ids %q: given up because of an unrelated reboot", ids)
		}
		must(t, s.Start(action))
		if s = open(t, loc); !s.Owed(action, change) { // killed again, no boot yet
			t.Fatalf("boot ids %q: given up without another boot", ids)
		}
		must(t, s.Start(action))
		lastSeen(t, s, 3*time.Hour)

		bootAt(&loc, ids[2], -time.Hour)
		if s = open(t, loc); s.Owed(action, change) || !slices.Equal(s.Rebooted(), []string{action}) {
			t.Fatalf("boot ids %q: a third try", ids)
		}
	}
}

// The moment a command was last seen running counts, not its start.
func TestInterruptMovesTheTime(t *testing.T) {
	loc := location(t)
	s := open(t, loc)
	must(t, s.Interrupt(action)) // nothing was started
	must(t, s.Mark(action, change))
	must(t, s.Start(action))
	lastSeen(t, s, 5*time.Hour)
	bootAt(&loc, "boot-2", time.Minute)
	if got := open(t, loc).Rebooted(); len(got) != 0 {
		t.Fatalf("Rebooted() = %v hours after the command was last seen", got)
	}
	must(t, s.Interrupt(action))
	if got := open(t, loc).Rebooted(); !slices.Equal(got, []string{action}) {
		t.Fatalf("Rebooted() = %v right after the interrupt, want the action", got)
	}
}

// A power loss while Start wrote its file can leave it empty. The action had
// not begun, so it is still owed.
func TestTornRunningFile(t *testing.T) {
	loc := location(t)
	s := open(t, loc)
	must(t, s.Mark(action, change))
	must(t, os.WriteFile(filepath.Join(s.Dir(), runningName(action)), nil, 0o600))
	bootAt(&loc, "boot-2", time.Minute)
	if s = open(t, loc); !s.Owed(action, change) || len(s.Rebooted()) != 0 {
		t.Fatal("an unreadable .running file must not cancel the debt")
	}
	must(t, s.Start(action))

	other := open(t, loc)
	if err := open(t, loc).remove(runningName(action)); err != nil {
		t.Fatal(err)
	}
	must(t, other.write(runningName(action), marker{Action: action})) // meanwhile
	fresh := &Store{loc: loc, names: map[string]struct{}{}}
	if err := fresh.Start(action); err == nil {
		t.Fatal("another apply runs the action already")
	}
	must(t, fresh.Mark(action, change)) // while a marker made meanwhile is as good
}

func TestOpenRefusesAnUntrustedDirectory(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, s *Store){
		"writable by others": func(t *testing.T, s *Store) { must(t, os.Chmod(s.Dir(), 0o707)) },
		"symlink": func(t *testing.T, s *Store) {
			moved := s.Dir() + ".moved"
			must(t, os.Rename(s.Dir(), moved))
			must(t, os.Symlink(moved, s.Dir()))
		},
		"parent writable by others": func(t *testing.T, s *Store) { must(t, os.Chmod(filepath.Dir(s.Dir()), 0o777)) },
		"marker is a symlink": func(t *testing.T, s *Store) {
			must(t, os.Symlink("/dev/null", filepath.Join(s.Dir(), runningName(action))))
		},
	} {
		t.Run(name, func(t *testing.T) {
			loc := location(t)
			s := open(t, loc)
			must(t, s.Mark(action, change))
			spoil(t, s)
			if _, err := Open(loc); err == nil {
				t.Fatal("Open accepted it")
			}
		})
	}
}

func TestMissingBase(t *testing.T) {
	loc := location(t)
	loc.Base = filepath.Join(loc.Base, "a", "b")
	if err := open(t, loc).Mark(action, change); err == nil {
		t.Fatal("a missing system directory must not be invented")
	}
	loc.CreateBase = true
	must(t, open(t, loc).Mark(action, change))
	if !open(t, loc).Owed(action, change) {
		t.Fatal("the marker was not found again")
	}
}

// Hosts that share a home keep their markers apart.
func TestHostsAreSeparate(t *testing.T) {
	here := location(t)
	there := here
	here.Host, there.Host = "here", "there"
	s := open(t, here)
	must(t, s.Mark(action, change))
	if filepath.Base(s.Dir()) != "here" {
		t.Errorf("Dir() = %s", s.Dir())
	}
	if open(t, there).Owed(action, change) || !open(t, here).Owed(action, change) {
		t.Fatal("a marker must count on its own host only")
	}
	here.Host = "../elsewhere"
	if err := open(t, location(t)).Mark(action, change); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(here); err == nil {
		t.Fatal("a host name must not lead out of the store")
	}
}

// Another apply may finish a command between the listing of the directory and
// the look at its .running file.
func TestOpenWhileAnotherApplyRuns(t *testing.T) {
	loc := location(t)
	other := open(t, loc)
	must(t, other.Mark(action, change))
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			if err := errors.Join(other.Start(action), other.Stop(action)); err != nil {
				done <- err
				return
			}
		}
	}()
	for range 2000 {
		if _, err := Open(loc); err != nil {
			t.Errorf("Open: %v", err)
			break
		}
	}
	close(stop)
	must(t, <-done)
}

func TestDefaultLocationIsOffInTests(t *testing.T) {
	if loc, ok, err := DefaultLocation(); ok || err != nil {
		t.Fatalf("DefaultLocation() = %+v, %v, %v in a test binary", loc, ok, err)
	}
	if got := rootBase("linux"); got != "/var/lib" {
		t.Errorf("rootBase(linux) = %s", got)
	}
	for _, goos := range []string{"freebsd", "openbsd", "netbsd", "darwin"} {
		if got := rootBase(goos); got != "/var/db" {
			t.Errorf("rootBase(%s) = %s", goos, got)
		}
	}
}

func TestLaterThan(t *testing.T) {
	seen := time.Now()
	for name, tc := range map[string]struct {
		boot        Boot
		id          string
		later, soon bool
	}{
		"same id":                {Boot{"x", seen.Add(time.Minute)}, "x", false, true},
		"same id, clock moved":   {Boot{"x", seen.Add(time.Hour)}, "x", false, false},
		"other id, soon after":   {Boot{"y", seen.Add(5 * time.Minute)}, "x", true, true},
		"other id, much later":   {Boot{"y", seen.Add(time.Hour)}, "x", true, false},
		"other id, wrong clock":  {Boot{"y", seen.Add(-time.Hour)}, "x", true, true},
		"other id, time unknown": {Boot{ID: "y"}, "x", true, true},
		"no ids, before":         {Boot{Began: seen.Add(-time.Hour)}, "", false, true},
		"no ids, soon after":     {Boot{Began: seen.Add(time.Minute)}, "", true, true},
		"no ids, much later":     {Boot{Began: seen.Add(time.Hour)}, "", true, false},
		"nothing known":          {Boot{}, "", false, true},
	} {
		if later := tc.boot.laterThan(tc.id, seen); later != tc.later {
			t.Errorf("%s: laterThan = %v, want %v", name, later, tc.later)
		}
		if soon := tc.boot.soonAfter(seen); soon != tc.soon {
			t.Errorf("%s: soonAfter = %v, want %v", name, soon, tc.soon)
		}
	}
}

func TestCurrentBoot(t *testing.T) {
	boot := currentBoot()
	if again := currentBoot(); boot != again {
		t.Errorf("one boot is %+v, then %+v", boot, again)
	}
	if boot.Began.IsZero() || boot.Began.After(time.Now()) {
		t.Errorf("the boot began at %v", boot.Began)
	}
	if hasID := boot.ID != ""; hasID != (runtime.GOOS == "linux") {
		t.Errorf("boot id %q on %s", boot.ID, runtime.GOOS)
	}
}

// The systems do not agree on the type of kern.boottime, and a wrong guess is
// only minutes off. Their sysctl(8) knows; the first number it prints is the
// time in seconds, "1798142360" or "{ sec = 1798142360, usec = 0 } ...".
func TestCurrentBootMatchesSysctl(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("Linux has no kern.boottime")
	}
	out, err := exec.Command("sh", "-c", "PATH=$PATH:/sbin:/usr/sbin; sysctl -n kern.boottime").Output()
	if err != nil {
		t.Fatal(err)
	}
	seconds, err := strconv.ParseInt(regexp.MustCompile(`\d+`).FindString(string(out)), 10, 64)
	if err != nil {
		t.Fatalf("sysctl says %q: %v", out, err)
	}
	want := time.Unix(seconds, 0)
	if got := currentBoot().Began; got.Sub(want).Abs() > 2*time.Second {
		t.Errorf("the boot began at %v, sysctl says %v", got, want)
	}
}

func TestSignals(t *testing.T) {
	var seen []string
	both := func(id string) { Announce(id); Retract(id) }
	both("nobody listens")
	stop := Observe(Observer{
		Changing: func(id string) { seen = append(seen, "changing "+id) },
		Undone:   func(id string) { seen = append(seen, "undone "+id) },
	})
	both(change)
	inner := Observe(Observer{}) // listens to neither
	both("ignored")
	inner()
	stop()
	both("nobody listens again")
	if !slices.Equal(seen, []string{"changing " + change, "undone " + change}) {
		t.Errorf("observed %v", seen)
	}

	if AnyOwed([]string{change}) {
		t.Error("owed before SetOwed")
	}
	clear := SetOwed([]string{change})
	if !AnyOwed([]string{"x", change}) || AnyOwed([]string{"x"}) || AnyOwed(nil) {
		t.Error("AnyOwed does not match SetOwed")
	}
	clear()
	if AnyOwed([]string{change}) {
		t.Error("still owed after clear")
	}
}
