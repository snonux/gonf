// Package selinux gives what gonf creates the SELinux label its path should
// have.
//
// A new file inherits the type of its directory, and gonf writes every file
// anew (atomicfile renames it into place). So a rewritten /etc/hosts would
// carry etc_t instead of the net_conf_t the policy names for it, and a
// confined service that could read it before could not any more.
//
// The code that creates something calls Created; the plan engine collects
// those paths (Observe) and has restorecon label them after each op. That
// only sets the type, and leaves one the policy calls customizable alone
// (container_file_t, for example), so a directory labelled for a container
// keeps working.
package selinux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// restorecon is an absolute path because an account's PATH often lacks
	// the sbin directories.
	restorecon = "/usr/sbin/restorecon"
	// enforce exists while the kernel has SELinux enabled, enforcing or not.
	enforce = "/sys/fs/selinux/enforce"
	timeout = 2 * time.Minute
)

// ErrUnsupported means that the file system holds no labels (NFS, vfat).
var ErrUnsupported = errors.New("the file system does not support labels")

var observer atomic.Pointer[func(path string)]

// Observe has fn called with every path passed to Created, until the
// returned stop runs.
func Observe(fn func(path string)) (stop func()) {
	old := observer.Swap(&fn)
	return func() { observer.Store(old) }
}

// Created reports that path is a new file, directory or symlink, which has
// no label of its own yet. A new hard link is not: it shares the label of
// the file it names.
func Created(path string) {
	if fn := observer.Load(); fn != nil {
		(*fn)(path)
	}
}

// MkdirAll is os.MkdirAll that reports the directories it created.
func MkdirAll(path string, mode os.FileMode) error {
	var missing []string
	for dir := filepath.Clean(path); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); !os.IsNotExist(err) || dir == filepath.Dir(dir) {
			break
		}
		missing = append(missing, dir)
	}
	if err := os.MkdirAll(path, mode); err != nil {
		return err
	}
	for _, dir := range slices.Backward(missing) {
		Created(dir)
	}
	return nil
}

// Enabled reports whether files on this host carry labels.
func Enabled() bool {
	_, err := os.Stat(enforce)
	return err == nil
}

// Restore gives paths the labels the policy names for them and returns
// restorecon's report of what it changed. A path that is gone is skipped.
//
// It deliberately does not run under the context of the apply: the files are
// written, and an interrupted apply must not leave them mislabelled, because
// the next one finds them converged.
func Restore(paths []string) (report string, err error) {
	return restoreWith(restorecon, paths)
}

func restoreWith(tool string, paths []string) (report string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// NUL separated on stdin: any number of paths, with any character.
	cmd := exec.CommandContext(ctx, tool, "-v", "-i", "-0", "-f", "-")
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\x00"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), failure(err, stderr.String())
	}
	return stdout.String(), nil
}

// failure explains a failed restorecon by what it printed.
func failure(err error, stderr string) error {
	lines := strings.FieldsFunc(stderr, func(r rune) bool { return r == '\n' })
	if len(lines) == 0 {
		return fmt.Errorf("%s: %w", restorecon, err)
	}
	unsupported := func(line string) bool { return strings.Contains(line, "not supported") }
	if !slices.ContainsFunc(lines, func(line string) bool { return !unsupported(line) }) {
		err = ErrUnsupported
	}
	return fmt.Errorf("%s: %w: %s", restorecon, err, strings.Join(lines, "; "))
}
