// Package pending remembers, on the destination, which gated actions a change
// still owes.
//
// A change gate (OnChange) fires on what changed during the running apply.
// Without a memory the signal is lost whenever that apply stops between
// writing the watched file and finishing the gated action: the next apply
// finds the file converged, holds the gate, and the service keeps running
// with its old configuration. So right before a watched resource changes, an
// apply writes one marker for every gate that change will fire, and removes
// it once the gated action succeeded. A marker found by a later apply means
// "this change still owes that action", and the gate fires for it.
//
// Markers are small files in a private directory of the applying account:
//
//	<base>/gonf/pending/<action>-<change>.json   the change owes the action
//	<base>/gonf/pending/<action>.running         the action was started
//
// with <base> as DefaultLocation says and <action> and <change> the first 24
// hex digits of the SHA-256 of the resource ids. The bodies repeat the ids
// for an operator; removing the directory forgets everything owed.
//
// The .running file exists for commands that take the host down. Without it a
// gated "reboot" would never be seen to finish, stay owed, and reboot the
// host again on every apply. It records the boot the command was started in:
// when a later apply runs in another boot, the command is not repeated.
//
// Everything else errs on the side of acting once too often. A marker is
// durable before the change it announces, but its removal is not made
// durable: a power loss right after an action may repeat it once. plan
// (owed.go) drives the store; signal.go is the process-wide side that
// package resource sees.
package pending

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"git.buetow.org/gonf/internal/dirperm"
	"git.buetow.org/gonf/internal/safepath"
)

const (
	markerSuffix  = ".json"
	runningSuffix = ".running"
)

// storeDirs are the store's own directories below its base, made 0700.
var storeDirs = []string{"gonf", "pending"}

// marker is the body of both kinds of file.
type marker struct {
	Action string `json:"action"`
	Change string `json:"change,omitempty"`
	Boot   string `json:"boot,omitempty"`
	Time   string `json:"time"`
}

// Store is one account's markers, as read by Open and changed by this
// process since. It is not safe for concurrent use. Two applies running at
// the same time share the files, and may settle each other's just as they may
// overwrite each other's resources.
type Store struct {
	loc   Location
	names map[string]struct{}
	// lost are the actions the host went down on (see Rebooted).
	lost []string
}

// Open reads the markers at loc. A directory that does not exist yet holds
// none; the first Mark creates it.
func Open(loc Location) (*Store, error) {
	s := &Store{loc: loc, names: map[string]struct{}{}}
	fd, err := s.openDir(false)
	if errors.Is(err, unix.ENOENT) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	dir := os.NewFile(uintptr(fd), s.Dir())
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", s.Dir(), err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, markerSuffix) || strings.HasSuffix(name, runningSuffix) {
			s.names[name] = struct{}{}
		}
	}
	return s, s.findRebooted(fd)
}

// Dir is the directory the markers live in.
func (s *Store) Dir() string {
	return filepath.Join(append([]string{s.loc.Base}, storeDirs...)...)
}

// Owed reports whether change still owes action.
func (s *Store) Owed(action, change string) bool {
	_, ok := s.names[markerName(action, change)]
	return ok && !slices.Contains(s.lost, action)
}

// Rebooted returns the actions that were running when the host went down.
// They are not owed any more; Forget removes their files.
func (s *Store) Rebooted() []string { return slices.Clone(s.lost) }

// Mark records durably that change owes action. The caller makes the change
// only afterwards, so a crash in between leaves at worst an action too many.
func (s *Store) Mark(action, change string) error {
	if s.Owed(action, change) {
		return nil
	}
	return s.write(markerName(action, change), marker{Action: action, Change: change})
}

// Start records that action is about to run, together with the boot it runs
// in (see the package comment).
func (s *Store) Start(action string) error {
	name := runningName(action)
	if err := s.remove(name); err != nil { // left by an apply that was killed
		return err
	}
	return s.write(name, marker{Action: action, Boot: s.loc.bootID()})
}

// Stop records that action failed: it is not running any more, and stays
// owed.
func (s *Store) Stop(action string) error { return s.remove(runningName(action)) }

// Settle records that action succeeded for changes: none of them owes it any
// longer.
func (s *Store) Settle(action string, changes ...string) error {
	names := make([]string, 0, len(changes)+1)
	for _, change := range changes {
		names = append(names, markerName(action, change))
	}
	// The markers first: once .running is gone, one that is left counts again.
	return s.remove(append(names, runningName(action))...)
}

// Forget removes every file of action.
func (s *Store) Forget(action string) error {
	var names []string
	for name := range s.names {
		if strings.HasPrefix(name, hash(action)+"-") {
			names = append(names, name)
		}
	}
	if err := s.remove(append(names, runningName(action))...); err != nil {
		return err
	}
	s.lost = slices.DeleteFunc(s.lost, func(lost string) bool { return lost == action })
	return nil
}

// findRebooted collects the actions whose .running file names another boot
// than the current one. A file without a readable body was cut off by a crash
// before Start returned, so its action never ran and stays owed.
func (s *Store) findRebooted(dirFD int) error {
	for name := range s.names {
		if !strings.HasSuffix(name, runningSuffix) {
			continue
		}
		data, err := readFile(dirFD, name, filepath.Join(s.Dir(), name))
		if err != nil {
			return err
		}
		var running marker
		if json.Unmarshal(data, &running) != nil || sameBoot(running.Boot, s.loc.bootID()) {
			continue
		}
		s.lost = append(s.lost, running.Action)
	}
	slices.Sort(s.lost)
	return nil
}

// write creates the file name with body and makes it durable, creating the
// store's directory when it is missing. A marker says everything by its name,
// which the directory fsync covers; only the boot in a .running file is read
// back, so only that file is synced as well.
func (s *Store) write(name string, body marker) (err error) {
	body.Time = time.Now().UTC().Format(time.RFC3339)
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	dir, err := s.openDir(true)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(dir) }()
	path := filepath.Join(s.Dir(), name)
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if errors.Is(err, unix.EEXIST) { // a concurrent apply was faster
		s.names[name] = struct{}{}
		return nil
	}
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	f := os.NewFile(uintptr(fd), path)
	_, err = f.Write(append(data, '\n'))
	if err == nil && body.Boot != "" {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	s.names[name] = struct{}{}
	return syncDir(dir, s.Dir())
}

// remove deletes the files among names that this store knows.
func (s *Store) remove(names ...string) error {
	var known []string
	for _, name := range names {
		if _, ok := s.names[name]; ok {
			known = append(known, name)
		}
	}
	if len(known) == 0 {
		return nil
	}
	dir, err := s.openDir(false)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(dir) }()
	for _, name := range known {
		if err := unix.Unlinkat(dir, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			return fmt.Errorf("remove %s: %w", filepath.Join(s.Dir(), name), err)
		}
		delete(s.names, name)
	}
	return nil
}

// openDir returns a readable descriptor of the store's directory. The base
// is the system's or the account's own and may be reached through symlinks;
// the store's directories below it must be real, private ones (checkPrivate).
func (s *Store) openDir(create bool) (int, error) {
	if create && s.loc.CreateBase {
		if err := os.MkdirAll(s.loc.Base, 0o700); err != nil {
			return -1, err
		}
	}
	base, err := safepath.OpenFollowingDir(s.loc.Base)
	if err != nil {
		return -1, fmt.Errorf("open %s: %w", s.loc.Base, err)
	}
	defer func() { _ = unix.Close(base) }()
	dir, err := safepath.Walk{Create: create, Check: checkPrivate}.OpenAt(base, s.loc.Base, storeDirs)
	if err != nil {
		return -1, err
	}
	defer func() { _ = unix.Close(dir) }()
	// The walk's descriptor may be search-only, which cannot list or fsync.
	fd, err := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("open %s: %w", s.Dir(), err)
	}
	return fd, nil
}

// checkPrivate refuses a store directory another account could write: it
// could plant markers there, and so make an apply run gated actions.
func checkPrivate(c safepath.Component) error {
	info, err := safepath.Fstat(c.FD)
	if err != nil {
		return err
	}
	ids := dirperm.Current()
	switch {
	case info.UID != ids.EUID:
		return fmt.Errorf("%s belongs to uid %d, not to the applying uid %d", c.Path, info.UID, ids.EUID)
	case info.Perm()&0o002 != 0, info.Perm()&0o020 != 0 && !ids.IsPrivateGroup(info.GID):
		return fmt.Errorf("%s is writable by other accounts (mode %04o)", c.Path, info.Perm())
	}
	return nil
}

func readFile(dirFD int, name, path string) ([]byte, error) {
	f, err := safepath.OpenRegularAt(dirFD, name, path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 1<<16))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return data, nil
}

func syncDir(fd int, path string) error {
	// Filesystems that cannot fsync a directory answer EINVAL.
	if err := unix.Fsync(fd); err != nil && !errors.Is(err, unix.EINVAL) {
		return fmt.Errorf("fsync %s: %w", path, err)
	}
	return nil
}

func markerName(action, change string) string {
	return hash(action) + "-" + hash(change) + markerSuffix
}

func runningName(action string) string { return hash(action) + runningSuffix }

// hash keeps ids, which hold slashes and may be long, out of file names.
func hash(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:12])
}
