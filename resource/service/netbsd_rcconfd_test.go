package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/gonf/resource"
)

// posixShell returns the command line of the strictest POSIX shell
// installed, closest to NetBSD's sh: dash, busybox sh, else bash --posix.
// It returns nil when none is.
func posixShell() []string {
	for _, candidate := range [][]string{{"dash"}, {"busybox", "sh"}, {"bash", "--posix"}} {
		if path, err := exec.LookPath(candidate[0]); err == nil {
			return append([]string{path}, candidate[1:]...)
		}
	}
	return nil
}

// netbsdRcdBackend is a NetBSD backend over a temporary rc.conf.d, with a
// running, enabled nsd.
func netbsdRcdBackend(t *testing.T) netbsdBackend {
	t.Helper()
	return netbsdBackend{
		run: recordingRunner(map[string]string{
			netbsdService + " nsd onestatus": "", netbsdService + " -e nsd": "",
		}, new([][]string)),
		rcConfD: filepath.Join(t.TempDir(), "rc.conf.d"),
	}
}

// loadRcConfig sources rcConf and then rcConfD/name with the POSIX shell,
// the order rc.subr's load_rc_config uses, and returns the value of
// variable, "<unset>" when unset. It skips t without a POSIX shell.
func loadRcConfig(t *testing.T, rcConf, rcConfD, name, variable string) string {
	t.Helper()
	shell := posixShell()
	if shell == nil {
		t.Skip("no POSIX shell installed; cannot source rc.conf")
	}
	script := `. "$1"; if [ -f "$2" ]; then . "$2"; fi; eval "printf '%s' \"\${` + variable + `-<unset>}\""`
	args := append(shell[1:], "-c", script, "sh", rcConf, filepath.Join(rcConfD, name))
	cmd := exec.Command(shell[0], args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("sourcing %s and %s: %v", rcConf, rcConfD, err)
	}
	return string(out)
}

// TestNetBSDFlagsOverrideRcConf is the sh oracle of task 4x4: WithFlags
// writes NAME_flags into rc.conf.d/NAME, which load_rc_config sources
// after rc.conf, so it wins over whatever rc.conf (or the stock defaults)
// assign, however that is written, and rc.conf itself is never touched. A
// second apply finds the flags in place and reports ok.
func TestNetBSDFlagsOverrideRcConf(t *testing.T) {
	stockDefaults := filepath.Join("testdata", "netbsd", "defaults.rc.conf")
	for name, rcConf := range map[string]string{
		"assignment inside if": "nsd=YES\nif [ -r /nonexistent ]; then :; else nsd_flags=-a; fi\n",
		"after a function":     "f() { :; }\nnsd=YES nsd_flags=-a\n",
		"in an && list":        "true && nsd_flags=-a\n",
		"stock defaults":       "", // sources the stock defaults instead
	} {
		t.Run(name, func(t *testing.T) {
			rcPath := filepath.Join(t.TempDir(), "rc.conf")
			if rcConf == "" {
				rcPath = stockDefaults
			} else {
				writeRcTestFile(t, rcPath, rcConf, 0o644)
			}
			b := netbsdRcdBackend(t)
			for i, want := range []resource.Status{resource.StatusChanged, resource.StatusOK} {
				resource.ResetReport()
				s := withFlagsSvc(Service{name: "nsd"}, "-b 'x'")
				if err := s.applyWith(b); err != nil {
					t.Fatalf("apply %d: %v", i+1, err)
				}
				assertStatus(t, "Service[nsd]", want)
			}
			if rcPath != stockDefaults {
				requireRcConf(t, rcPath, rcConf, 0o644)
			}
			requireRcConf(t, filepath.Join(b.rcConfD, "nsd"), "nsd_flags='-b '\\''x'\\'''\n", 0o644)
			if got := loadRcConfig(t, rcPath, b.rcConfD, "nsd", "nsd_flags"); got != "-b 'x'" {
				t.Fatalf("load_rc_config sets nsd_flags=%q, want %q", got, "-b 'x'")
			}
		})
	}
}

// TestNetBSDRcConfDKeyedEdit pins the keyed-line editor of rc.conf.d/NAME:
// WithFlags and enable/disable edit only their own NAME_flags and NAME
// lines (in place, keeping a trailing comment; later duplicates dropped;
// appended when missing), every other line survives, an equal value
// however quoted changes nothing, and a file holding a line that is not a
// blank, a comment or one VAR=literal assignment is refused unchanged.
func TestNetBSDRcConfDKeyedEdit(t *testing.T) {
	for _, tt := range []struct {
		name, before, flags, want string
	}{
		{"missing file", "", "-v", "nsd_flags='-v'\n"},
		{"appended after other variables", "nsd=YES\nnsd_user=gonfy", "-v", "nsd=YES\nnsd_user=gonfy\nnsd_flags='-v'\n"},
		{"replaced in place, comment kept, duplicate dropped",
			"# Gonfy's lodge\n  nsd_flags=-a  # old\nnsd=YES\nnsd_flags=\"-c\"\n", "-v",
			"# Gonfy's lodge\nnsd_flags='-v'  # old\nnsd=YES\n"},
		{"equal value however quoted", "nsd_flags=\"-v\" # keep\n", "-v", "nsd_flags=\"-v\" # keep\n"},
		{"empty flags", "nsd_flags=-v\n", "", "nsd_flags=''\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resource.ResetReport()
			b := netbsdRcdBackend(t)
			path := filepath.Join(b.rcConfD, "nsd")
			if tt.before != "" {
				writeGonfydOverrideAt(t, path, tt.before)
			}
			s := withFlagsSvc(Service{name: "nsd"}, tt.flags)
			if err := s.applyWith(b); err != nil {
				t.Fatalf("applyWith: %v", err)
			}
			requireRcConf(t, path, tt.want, 0o644)
		})
	}
	for name, before := range map[string]string{
		"sourced file":       "nsd_user=gonfy\n. /etc/nsd.conf\n",
		"two statements":     "nsd_user=gonfy; nsd_flags=-a\n",
		"expansion":          "nsd_chdir=\"$HOME\"\n",
		"multi-line value":   "nsd_flags=\"-a\n-b\"\n",
		"continuation":       "nsd_user=gonfy \\\nnsd_flags=-a\n",
		"export":             "export nsd_flags=-a\n",
		"conditional":        "if true; then nsd_flags=-a; fi\n",
		"prefix assignments": "nsd_user=gonfy nsd_flags=-a\n",
	} {
		t.Run("refused: "+name, func(t *testing.T) {
			b := netbsdRcdBackend(t)
			path := filepath.Join(b.rcConfD, "nsd")
			writeGonfydOverrideAt(t, path, before)
			s := withFlagsSvc(Service{name: "nsd"}, "-v")
			err := s.applyWith(b)
			if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "line ") {
				t.Fatalf("applyWith err = %v, want an error naming %s and the line", err, path)
			}
			requireRcConf(t, path, before, 0o644)
			requireNoRcTempFiles(t, b.rcConfD)
		})
	}
}

// writeGonfydOverrideAt creates path's directory and writes content (0644).
func writeGonfydOverrideAt(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeRcTestFile(t, path, content, 0o644)
}

// TestScanShellWord pins the literal-word scanner behind the rc.conf.d
// editor: every word it evaluates, sh(1) assigns the same value, and it
// refuses expansions, operators, open quotes, a trailing backslash, an
// expanding tilde and a second word.
func TestScanShellWord(t *testing.T) {
	shell := posixShell()
	for raw, want := range map[string]string{
		``: ``, `-v`: `-v`, `'-a -b'`: `-a -b`, `"-a \"b\" \$c"`: `-a "b" $c`, `a\ b`: `a b`,
		`"x"'y'z`: `xyz`, `-v # comment`: `-v`, `"a\nb"`: `a\nb`, `a#b`: `a#b`,
		`'~'`: `~`, `\~`: `~`, `a~`: `a~`, `"a:~"`: `a:~`, `a\:~`: `a:~`,
	} {
		got, _, ok := scanShellWord(raw)
		if !ok || got != want {
			t.Errorf("scanShellWord(%q) = %q, %v; want %q", raw, got, ok, want)
		}
		if shell == nil {
			continue
		}
		out, err := exec.Command(shell[0], append(shell[1:], "-c", "x="+raw+"\nprintf '%s' \"$x\"")...).Output()
		if err != nil || string(out) != want {
			t.Errorf("sh assigns x=%s as %q (%v), scanner says %q", raw, out, err, want)
		}
	}
	for _, raw := range []string{`$X`, `"$X"`, "`id`", `-v; rm -rf /`, `'open`, `"open`, `a b`, `x\`,
		`~`, `~/x`, `a:~`, `a:~/x`, `-a:b:~`, `'a':~`, `a&&b`, `$(id)`} {
		if _, _, ok := scanShellWord(raw); ok {
			t.Errorf("scanShellWord(%q) must refuse", raw)
		}
	}
}
