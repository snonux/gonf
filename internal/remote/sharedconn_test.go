package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeSSH puts a shell script named ssh first on PATH. It appends its argv
// to the returned log file, answers "ssh -G" with config, and runs master
// for the command that opens the master connection.
func fakeSSH(t *testing.T, config, master string) (logPath string) {
	t.Helper()
	bin := t.TempDir()
	logPath = filepath.Join(bin, "argv.log")
	script := "#!/bin/sh\n" +
		"echo \"$*\" >> '" + logPath + "'\n" +
		"case \"$1\" in\n" +
		"-G) printf '" + config + "' ;;\n" +
		"-O) echo 'Exit request sent.' >&2 ;;\n" +
		"*) " + master + " ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// A short TMPDIR of its own, so that the socket path is usable and
	// leftovers are visible.
	tmp, err := os.MkdirTemp("/tmp", "gst-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	t.Setenv("TMPDIR", tmp)
	t.Setenv(shareEnv, "")
	return logPath
}

func loggedCalls(t *testing.T, logPath string) []string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func requireEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("%s holds %v, want nothing left behind", dir, entries)
	}
}

func TestOpenMasterSharesOneConnection(t *testing.T) {
	log := fakeSSH(t, "user root\\nport 22\\n", "exit 0")
	target := PushTarget{User: "u", Host: "h", Port: 2222, Identity: "/id"}

	shared, closeConn, err := openMaster(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	if shared.controlPath == "" {
		t.Fatal("the target does not share a connection")
	}
	want := []string{"-o", "ControlMaster=no", "-o", "ControlPath=" + shared.controlPath}
	argv := shared.sshArgv("true")
	if at := slices.Index(argv, "ControlMaster=no"); at < 1 || !slices.Equal(argv[at-1:at+3], want) {
		t.Errorf("ssh argv %q lacks %q", argv, want)
	}
	if got := argv[len(argv)-2:]; !slices.Equal(got, []string{"u@h", "true"}) {
		t.Errorf("ssh argv ends with %q, want the destination and the command", got)
	}
	scp, err := scpArgv(shared, "/local", "/remote")
	if err != nil {
		t.Fatal(err)
	}
	if at := slices.Index(scp, "ControlMaster=no"); at < 1 || !slices.Equal(scp[at-1:at+3], want) {
		t.Errorf("scp argv %q lacks %q", scp, want)
	}

	closeConn()
	calls := loggedCalls(t, log)
	if len(calls) != 3 {
		t.Fatalf("ssh calls = %q, want the configuration query, the master and its stop", calls)
	}
	for _, part := range []string{"-f -N", "-p 2222", "-i /id", "ControlMaster=yes", "ControlPersist=", " u@h"} {
		if !strings.Contains(calls[1], part) {
			t.Errorf("master call %q lacks %q", calls[1], part)
		}
	}
	if !strings.HasPrefix(calls[2], "-O exit -o ControlPath="+shared.controlPath) {
		t.Errorf("stop call = %q", calls[2])
	}
	requireEmptyDir(t, os.TempDir())
}

func TestOpenMasterStopsAfterCancel(t *testing.T) {
	log := fakeSSH(t, "", "exit 0")
	ctx, cancel := context.WithCancel(context.Background())
	_, closeConn, err := openMaster(ctx, PushTarget{Host: "h"})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	closeConn()
	if calls := loggedCalls(t, log); !strings.HasPrefix(calls[len(calls)-1], "-O exit") {
		t.Errorf("ssh calls = %q, want the master stopped although ctx is canceled", calls)
	}
	requireEmptyDir(t, os.TempDir())
}

func TestOpenMasterLeavesUserSetupAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		target PushTarget
		config string
		env    string
	}{
		"raw ssh args":       {target: PushTarget{Host: "h", ExtraSSH: []string{"-v"}}},
		"configured sharing": {target: PushTarget{Host: "h"}, config: "controlmaster auto\\ncontrolpath /run/cm\\n"},
		"switched off":       {target: PushTarget{Host: "h"}, env: "off"},
	} {
		t.Run(name, func(t *testing.T) {
			log := fakeSSH(t, tc.config, "exit 0")
			t.Setenv(shareEnv, tc.env)
			got, closeConn, err := openMaster(context.Background(), tc.target)
			if err != nil {
				t.Fatal(err)
			}
			closeConn()
			if got.controlPath != "" {
				t.Errorf("controlPath = %q, want none", got.controlPath)
			}
			for _, call := range loggedCalls(t, log) {
				if strings.Contains(call, "ControlMaster") {
					t.Errorf("a master was opened: %q", call)
				}
			}
			requireEmptyDir(t, os.TempDir())
		})
	}
}

func TestOpenMasterFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		master string
		final  bool
	}{
		"no multiplexing": {master: "echo 'ControlSocket bind: Operation not supported' >&2; exit 255"},
		"unreachable":     {master: "echo 'ssh: connect to host h port 22: Connection refused' >&2; exit 255", final: true},
		"login refused":   {master: "echo 'u@h: Permission denied (publickey).' >&2; exit 255", final: true},
	} {
		t.Run(name, func(t *testing.T) {
			fakeSSH(t, "", tc.master)
			got, closeConn, err := openMaster(context.Background(), PushTarget{Host: "h"})
			closeConn()
			if got.controlPath != "" {
				t.Errorf("controlPath = %q after a failed master", got.controlPath)
			}
			if (err != nil) != tc.final {
				t.Errorf("err = %v, want an error: %v", err, tc.final)
			}
			requireEmptyDir(t, os.TempDir())
		})
	}
}

func TestOpenMasterReportsCancellation(t *testing.T) {
	fakeSSH(t, "", "exec sleep 30")
	ctx, cancel := context.WithCancel(context.Background())
	cancelOnMaster := func() {
		// The configuration query must run first: wait for the master's
		// directory.
		for {
			if entries, _ := os.ReadDir(os.TempDir()); len(entries) != 0 {
				cancel()
				return
			}
		}
	}
	go cancelOnMaster()
	_, closeConn, err := openMaster(ctx, PushTarget{Host: "h"})
	closeConn()
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	requireEmptyDir(t, os.TempDir())
}

func TestControlDirAvoidsUnusableTMPDIR(t *testing.T) {
	for name, sub := range map[string]string{
		"space": "a b", "token": "a%h", "long": strings.Repeat("x", maxControlPathLen),
	} {
		t.Run(name, func(t *testing.T) {
			tmp := filepath.Join(t.TempDir(), sub)
			if err := os.Mkdir(tmp, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TMPDIR", tmp)
			dir, err := controlDir()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.Remove(dir) }()
			if filepath.Dir(dir) != "/tmp" {
				t.Errorf("controlDir() = %q, want one in /tmp", dir)
			}
			requireEmptyDir(t, tmp)
		})
	}
}
