package service

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestNetBSDFlagsProbeRefusesNonRegularFiles pins that the flags probe
// refuses an rc.conf.d/NAME that is a FIFO or a dangling symlink, naming
// it and leaving it in place, even when setFlags would not run.
func TestNetBSDFlagsProbeRefusesNonRegularFiles(t *testing.T) {
	t.Run("FIFO", func(t *testing.T) {
		b := netbsdRcdBackend(t)
		path := filepath.Join(b.rcConfD, "nsd")
		if err := os.MkdirAll(b.rcConfD, 0o755); err != nil {
			t.Fatal(err)
		}
		requireFIFORefusedPromptly(t, path, func() error {
			_, err := b.flagsMatch(unit{name: "nsd"}, "")
			return err
		})
	})
	t.Run("dangling symlink", func(t *testing.T) {
		b := netbsdRcdBackend(t)
		path := filepath.Join(b.rcConfD, "nsd")
		if err := os.MkdirAll(b.rcConfD, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), path); err != nil {
			t.Fatal(err)
		}
		s := withFlagsSvc(Service{name: "nsd"}, "-v")
		if err := s.applyWith(b); err == nil || !strings.Contains(err.Error(), path) {
			t.Fatalf("applyWith err = %v, want an error naming %s", err, path)
		}
		if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("dangling symlink replaced (%v, %v)", info, err)
		}
	})
}

// requireFIFORefusedPromptly makes path a FIFO and requires call to refuse
// it as not a regular file, naming path, without blocking: reading a FIFO
// waits for a writer, so without the regular-file check the call would
// hang. A call still running after a timeout fails the test instead, and a
// writer is opened to release it. The FIFO must be left in place.
func requireFIFORefusedPromptly(t *testing.T, path string, call func() error) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- call() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		if w, oerr := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); oerr == nil {
			_ = w.Close() // EOF releases the blocked reader
		}
		t.Fatalf("call on the FIFO %s did not return within 5s: it read the FIFO instead of refusing it", path)
	}
	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("err = %v, want a \"not a regular file\" error naming %s", err, path)
	}
	if info, lerr := os.Lstat(path); lerr != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("FIFO %s replaced (%v, %v)", path, info, lerr)
	}
}

func requireRcConf(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Errorf("%s = %q, want %q", path, got, content)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != mode {
		t.Errorf("%s mode = %v, want %v", path, info.Mode().Perm(), mode)
	}
}

// writeRcTestFile writes content to path with exactly mode: os.WriteFile
// applies the umask, so the file is chmodded after, or a test asserting
// that mode is kept would fail under a strict umask (077, 027).
func writeRcTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func requireRcSymlink(t *testing.T, path, target string) {
	t.Helper()
	got, err := os.Readlink(path)
	if err != nil {
		t.Fatalf("%s is no longer a symlink: %v", path, err)
	}
	if got != target {
		t.Errorf("%s -> %s, want -> %s", path, got, target)
	}
}

func requireNoRcTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".gonftmp") {
			t.Errorf("leftover temporary file %s in %s", e.Name(), dir)
		}
	}
}

// supplementaryGroup returns a group of the caller other than its primary.
func supplementaryGroup() (int, bool) {
	groups, err := os.Getgroups()
	if err != nil {
		return 0, false
	}
	for _, g := range groups {
		if g != os.Getgid() {
			return g, true
		}
	}
	return 0, false
}
