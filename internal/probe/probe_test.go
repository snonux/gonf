package probe

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	gexec "git.buetow.org/gonf/internal/exec"
	"git.buetow.org/gonf/resource"
	opt "git.buetow.org/gonf/resource/options"
)

func guard(opts ...opt.GuardOption) *opt.Guard {
	g := &opt.Guard{Name: "probe", Args: []string{"a"}}
	for _, o := range opts {
		o(g)
	}
	return g
}

func TestRun(t *testing.T) {
	for name, tc := range map[string]struct {
		guard  *opt.Guard
		stdout string
		exit   int
		want   bool
	}{
		"exit 0":               {guard(), "whatever", 0, true},
		"exit 1":               {guard(), "", 1, false},
		"wanted exit":          {guard(opt.ExpectExit(1)), "", 1, true},
		"unwanted exit 0":      {guard(opt.ExpectExit(1)), "", 0, false},
		"exact":                {guard(opt.ExpectStdout("a b")), " a b\n", 0, true},
		"exact is not fields":  {guard(opt.ExpectStdout("a b")), "a\tb\n", 0, false},
		"right output, exit 1": {guard(opt.ExpectStdout("a")), "a", 1, false},
		"fields":               {guard(opt.ExpectStdoutFields("32768 60999")), " 32768\t60999\n", 0, true},
		"other fields":         {guard(opt.ExpectStdoutFields("32768 60999")), "3276860999", 0, false},
		"line":                 {guard(opt.ExpectStdoutLine("httpd_t")), "Title\n\n  httpd_t \ncron_t\n", 0, true},
		"line without newline": {guard(opt.ExpectStdoutLine("b")), "a\nb", 0, true},
		"line is no substring": {guard(opt.ExpectStdoutLine("httpd_t")), "my_httpd_t\nhttpd_t x\n", 0, false},
		"nothing":              {guard(opt.ExpectNoStdout()), " \n", 0, true},
		"something":            {guard(opt.ExpectNoStdout()), "x\n", 0, false},
		"nothing, but exit 1":  {guard(opt.ExpectNoStdout()), "", 1, false},
		"empty wants nothing":  {guard(opt.ExpectNoStdout(), opt.ExpectStdout("")), "x", 0, true},
	} {
		got, err := Run(func(bin string, args ...string) (string, string, int, error) {
			if bin != "probe" || len(args) != 1 || args[0] != "a" {
				t.Errorf("%s: ran %s %v", name, bin, args)
			}
			return tc.stdout, "", tc.exit, nil
		}, tc.guard)
		if err != nil || got.Holds != tc.want {
			t.Errorf("%s: Run = %+v, %v; want %v", name, got, err, tc.want)
		}
		if got.Holds != (got.Why == "") {
			t.Errorf("%s: Why = %q", name, got.Why)
		}
	}
}

func TestRunFailures(t *testing.T) {
	failing := func(err error) Runner {
		return func(string, ...string) (string, string, int, error) { return "", "", -1, err }
	}
	for _, missing := range []error{
		&exec.Error{Name: "probe", Err: exec.ErrNotFound},
		&fs.PathError{Op: "fork/exec", Path: "/probe", Err: fs.ErrNotExist},
		fmt.Errorf("wrapped: %w", exec.ErrNotFound),
	} {
		if got, err := Run(failing(missing), guard(opt.ExpectExit(1))); err != nil || got.Holds || !got.Missing {
			t.Errorf("%v: Run = %+v, %v; want a missing program", missing, got, err)
		}
	}
	// The kernel says "no such file" for a script without its interpreter too.
	script := filepath.Join(t.TempDir(), "script")
	if err := os.WriteFile(script, []byte("#!/no/such/interpreter\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(gexec.Run, &opt.Guard{Name: script}); err == nil || !strings.Contains(err.Error(), "not the interpreter") {
		t.Errorf("a script without its interpreter is an error, got %v", err)
	}
	denied := &fs.PathError{Op: "fork/exec", Path: "/probe", Err: fs.ErrPermission}
	if _, err := Run(failing(denied), guard()); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("a program that cannot be run is an error, got %v", err)
	}
}

func TestOutputPrefersStderr(t *testing.T) {
	for _, tc := range [][3]string{{"out\n", "err\n", "err"}, {"out\n", " \n", "out"}, {"", "", ""}} {
		got, _ := Run(func(string, ...string) (string, string, int, error) { return tc[0], tc[1], 1, nil }, guard())
		if got.Output != tc[2] {
			t.Errorf("Output = %q, want %q", got.Output, tc[2])
		}
	}
}

func TestDraft(t *testing.T) {
	if Draft(nil) != nil {
		t.Error("nil must stay nil")
	}
	g := guard(opt.ExpectExit(2), opt.ExpectStdoutLine("x"))
	d := Draft(g)
	exit := 2
	want := &resource.PlanGuardDraft{Bin: "probe", Args: []string{"a"}, ExpectStdout: "x", StdoutLine: true, ExpectExit: &exit}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("Draft = %+v, want %+v", d, want)
	}
	d.Args[0] = "changed"
	if g.Args[0] != "a" {
		t.Error("the draft shares its arguments with the guard")
	}
	if d := Draft(guard()); d.ExpectExit != nil {
		t.Error("exit code 0 is the default and stays unset")
	}
}
