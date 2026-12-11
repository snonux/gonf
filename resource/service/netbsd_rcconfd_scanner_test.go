package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestRcVarNameCharacterClasses pins every character-class boundary of the
// shell identifier rcVarName accepts (task 5x4): the edges of _ 0-9 a-z A-Z
// and their neighbours / : @ [ ` {, as a leading and as a later character.
// flagsVar and the rc.conf.d line classifier agree with it, so a service
// such as zfs or ntpd9 keeps its NAME_flags editable.
func TestRcVarNameCharacterClasses(t *testing.T) {
	for _, tt := range []struct {
		name string
		ok   bool
	}{
		{"_", true}, {"a", true}, {"z", true}, {"A", true}, {"Z", true},
		{"zfs", true}, {"ZFS", true}, {"ntpd9", true}, {"a0", true}, {"a9", true},
		{"a_", true}, {"_9", true}, {"az", true}, {"aZ", true}, {"x_y_z", true},
		{"", false}, {"0", false}, {"9", false}, {"0a", false}, {"9a", false},
		{"@", false}, {"[", false}, {"`", false}, {"{", false}, {"/", false}, {":", false},
		{"a@", false}, {"a[", false}, {"a`", false}, {"a{", false}, {"a/", false}, {"a:", false},
		{"my-daemon", false}, {"a.b", false}, {"a b", false}, {"é", false}, {"a\n", false},
	} {
		if got := rcVarName.MatchString(tt.name); got != tt.ok {
			t.Errorf("rcVarName.MatchString(%q) = %v, want %v", tt.name, got, tt.ok)
		}
		v, err := flagsVar(tt.name)
		if tt.ok && (err != nil || v != tt.name+"_flags") {
			t.Errorf("flagsVar(%q) = %q, %v; want %q", tt.name, v, err, tt.name+"_flags")
		}
		if !tt.ok && (err == nil || !strings.Contains(err.Error(), "shell identifier")) {
			t.Errorf("flagsVar(%q) = %q, %v; want a shell identifier refusal", tt.name, v, err)
		}
		if strings.Contains(tt.name, "\n") {
			continue
		}
		l, ok := classifyRcdLine(tt.name + "=1\n")
		if ok != tt.ok || (ok && (l.name != tt.name || l.value != "1")) {
			t.Errorf("classifyRcdLine(%q) = %+v, %v; want ok %v", tt.name+"=1", l, ok, tt.ok)
		}
	}
}

// TestScanShellWordEdges adds the scanner edges TestScanShellWord leaves
// out (task 5x4): the offset where the word ends, tab separators, escapes
// at the start of a double-quoted part and a backslash ending one.
func TestScanShellWordEdges(t *testing.T) {
	shell := posixShell()
	for _, tt := range []struct {
		raw, want string
		end       int
	}{
		{`-v`, `-v`, 2},
		{"-v\t# c", `-v`, 2},
		{"-v \t ", `-v`, 2},
		{`-v #`, `-v`, 2},
		{`"\$"`, `$`, 4},
		{`"\\"`, `\`, 4},
		{`"\""`, `"`, 4},
		{"\"\\`\"", "`", 4},
		{`"\a"`, `\a`, 4},
		{`"a\$b"`, `a$b`, 6},
		{`''`, ``, 2},
		{`""`, ``, 2},
		{`'a'"b"c`, `abc`, 7},
		{`\$x`, `$x`, 3},
		{`a\#b`, `a#b`, 4},
	} {
		got, end, ok := scanShellWord(tt.raw)
		if !ok || got != tt.want || end != tt.end {
			t.Errorf("scanShellWord(%q) = %q, %d, %v; want %q, %d, true", tt.raw, got, end, ok, tt.want, tt.end)
		}
		if shell == nil {
			continue
		}
		out, err := exec.Command(shell[0], append(shell[1:], "-c", "x="+tt.raw+"\nprintf '%s' \"$x\"")...).Output()
		if err != nil || string(out) != tt.want {
			t.Errorf("sh assigns x=%s as %q (%v), scanner says %q", tt.raw, out, err, tt.want)
		}
	}
	for _, raw := range []string{`"x\`, `"\`, `"\"`, `"a\\`, "-v\tx", "-v\t\tx", `-v x#`, `"a"b c`,
		"\"`id`\"", `"${X}"`, `a(b`, `a)b`, `a<b`, `a>b`, `a|b`, `~gonfy`} {
		if _, _, ok := scanShellWord(raw); ok {
			t.Errorf("scanShellWord(%q) must refuse", raw)
		}
	}
}

// TestRcdLinesNamesTheRefusedLine pins the 1-based line number of the
// refusal (task 5x4), counting blank and comment lines.
func TestRcdLinesNamesTheRefusedLine(t *testing.T) {
	for content, want := range map[string]string{
		"export a=1\n":                   `line 1: "export a=1"`,
		"a=1\n\n# c\nb=$X\n":             `line 4: "b=$X"`,
		"a=1\nif true; then :; fi":       `line 2: "if true; then :; fi"`,
		"# Gonfy's lodge\n. /etc/x\nb=2": `line 2: ". /etc/x"`,
	} {
		_, err := rcdLines(content)
		if err == nil || !strings.HasPrefix(err.Error(), want+" is not") {
			t.Errorf("rcdLines(%q) err = %v, want it to start with %s", content, err, want)
		}
	}
}

// TestSetRcdVarNonIdentifier pins setRcdVar for a name that is no shell
// identifier (a service named my-daemon, task 5x4): written only into a
// blank file, refused over any other content, which stays unparsed.
func TestSetRcdVarNonIdentifier(t *testing.T) {
	for _, content := range []string{"", "\n", " \t\n\n"} {
		got, err := setRcdVar(content, "my-daemon", "YES")
		if err != nil || got != "my-daemon=YES\n" {
			t.Errorf("setRcdVar(%q, my-daemon, YES) = %q, %v; want %q", content, got, err, "my-daemon=YES\n")
		}
	}
	for _, content := range []string{"my-daemon=NO\n", "# c\n", "x"} {
		got, err := setRcdVar(content, "my-daemon", "YES")
		if err == nil || got != "" || !strings.Contains(err.Error(), "my-daemon is not a shell identifier") {
			t.Errorf("setRcdVar(%q, my-daemon, YES) = %q, %v; want a shell identifier refusal", content, got, err)
		}
	}
}

// TestNetBSDRcConfDSymlinkLoopRefused pins that an rc.conf.d/NAME that
// cannot be resolved for another reason than a missing file (a symlink
// loop) is an error naming the path, never treated as a missing file to
// create (task 5x4).
func TestNetBSDRcConfDSymlinkLoopRefused(t *testing.T) {
	b := netbsdRcdBackend(t)
	if err := os.MkdirAll(b.rcConfD, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(b.rcConfD, "nsd")
	if err := os.Symlink("nsd", path); err != nil {
		t.Fatal(err)
	}
	if _, err := b.flagsMatch(unit{name: "nsd"}, "-v"); err == nil || !strings.Contains(err.Error(), "resolve "+path) {
		t.Fatalf("flagsMatch err = %v, want a resolve error naming %s", err, path)
	}
	if err := b.setFlags(unit{name: "nsd"}, "-v"); err == nil || !strings.Contains(err.Error(), "resolve "+path) {
		t.Fatalf("setFlags err = %v, want a resolve error naming %s", err, path)
	}
	if target, err := os.Readlink(path); err != nil || target != "nsd" {
		t.Fatalf("symlink loop changed: %q, %v", target, err)
	}
}
