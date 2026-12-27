package file

// WithLiveValidation: checking the real configuration with the changed file
// in place, and undoing the change when it is refused. It covers what a
// candidate (validation.go) cannot: a fragment that only makes sense together
// with the file including it.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"git.buetow.org/gonf/internal/atomicfile"
	"git.buetow.org/gonf/internal/selinux"
	"git.buetow.org/gonf/resource"
	opt "git.buetow.org/gonf/resource/options"
)

// SetLiveValidation implements opt.LiveValidatable.
func (f *File) SetLiveValidation(bin string, args []string) {
	f.live = &resource.PlanArgv{Bin: bin, Args: slices.Clone(args)}
}

// checkLiveValidation refuses a WithLiveValidation that cannot work.
func (f *File) checkLiveValidation(path string) error {
	switch {
	case f.live == nil:
		return nil
	case f.live.Bin == "":
		return fmt.Errorf("file %s: WithLiveValidation requires a validator binary", path)
	case slices.Contains(f.live.Args, opt.CandidatePath):
		return fmt.Errorf("file %s: WithLiveValidation checks the live files; CandidatePath belongs to WithValidation", path)
	}
	return nil
}

// convergeLive converges f and then runs its live validation. It does so on
// every apply, whether or not the file changed: an apply that was killed in
// between left the file in place unchecked, and nothing else would tell. If
// either step fails, what this apply did to the file is undone.
func (f *File) convergeLive() error {
	before, err := rememberFile(f.targetPath())
	if err != nil {
		return fmt.Errorf("WithLiveValidation has to be able to undo a change: %w", err)
	}
	undone := resource.TrackChange(f.reportID(before.path))
	if err = f.converge(); err == nil {
		err = f.runValidator("live validation", nil, f.live.Bin, f.live.Args)
	}
	if err != nil {
		return before.undo(err, undone)
	}
	return nil
}

// previousFile is what a path held before an apply touched it: nothing (info
// is nil), a regular file, or a symlink (with its target).
type previousFile struct {
	path    string
	info    os.FileInfo
	content []byte
	target  string
}

// rememberFile reads what is at path. Anything but a regular file or a
// symlink could not be put back and is refused.
func rememberFile(path string) (previousFile, error) {
	p := previousFile{path: path}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return p, nil
	case err != nil:
		return p, err
	case info.Mode()&os.ModeSymlink != 0:
		p.info = info
		p.target, err = os.Readlink(path)
	case info.Mode().IsRegular():
		// The info of the file that was read, not of the entry seen above.
		p.content, p.info, err = readFollowNonBlocking(path)
	default:
		err = fmt.Errorf("%s is a %s", path, entryTypeName(info.Mode()))
	}
	if err == nil {
		err = p.checkOwner()
	}
	return p, err
}

// checkOwner refuses a file that this account could replace but not give back:
// only root gives files away, and others only to the groups they are in.
func (p previousFile) checkOwner() error {
	owner, ok := atomicfile.OwnerOf(p.info)
	if !ok || os.Geteuid() == 0 {
		return nil
	}
	groups, err := os.Getgroups()
	if err != nil {
		return err
	}
	if owner.UID == os.Geteuid() && (owner.GID == os.Getegid() || slices.Contains(groups, owner.GID)) {
		return nil
	}
	return fmt.Errorf("%s belongs to %d:%d, which this account could not restore; run the task privileged", p.path, owner.UID, owner.GID)
}

// undo puts the file p remembers back and returns cause, saying in which
// state the path is now. Only a successful undo retracts this operation's
// change from the report and the gates watching it.
func (p previousFile) undo(cause error, undone func()) error {
	done := "this operation had not changed " + p.path
	if !p.untouched() {
		if err := p.restore(); err != nil {
			return fmt.Errorf("%w; undoing the change of %s failed: %v", cause, p.path, err)
		}
		done = "the previous " + p.path + " is back in place"
		if p.info == nil {
			done = "the new " + p.path + " was removed again"
		}
	}
	undone()
	return fmt.Errorf("%w; %s", cause, done)
}

// untouched reports whether path still holds the very file that was there.
// Content is always replaced by renaming a new file over the old one, so only
// the attributes can change on the same inode.
func (p previousFile) untouched() bool {
	now, err := os.Lstat(p.path)
	if err != nil || p.info == nil {
		return p.info == nil && errors.Is(err, os.ErrNotExist)
	}
	was, _ := atomicfile.OwnerOf(p.info)
	is, _ := atomicfile.OwnerOf(now)
	return os.SameFile(p.info, now) && p.info.Mode() == now.Mode() && was == is
}

// restore writes the remembered file back with its mode and ownership, or
// removes the path when nothing had been there. Should the owner turn out not
// to be restorable after all (checkOwner), the content still comes back: the
// path must not keep what the validation refused.
func (p previousFile) restore() error {
	if p.info == nil {
		return os.Remove(p.path)
	}
	owner, _ := atomicfile.OwnerOf(p.info)
	if p.info.Mode()&os.ModeSymlink != 0 {
		return replaceBySymlink(p.path, p.target, owner)
	}
	err := atomicfile.Write(p.path, p.content, p.info.Mode(), atomicfile.WithOwner(owner))
	if errors.Is(err, fs.ErrPermission) && atomicfile.Write(p.path, p.content, p.info.Mode().Perm()) == nil {
		return fmt.Errorf("its content is back, but not its owner %d:%d: %w", owner.UID, owner.GID, err)
	}
	return err
}

// replaceBySymlink renames a new symlink with that owner over path, so that
// path is never missing. The link is made in a directory of its own, whose
// name nobody else uses.
func replaceBySymlink(path, target string, owner atomicfile.Owner) error {
	dir, err := os.MkdirTemp(filepath.Dir(path), filepath.Base(path)+".gonfundo*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		return err
	}
	if err := os.Lchown(link, owner.UID, owner.GID); err != nil {
		return err
	}
	if err := os.Rename(link, path); err != nil {
		return err
	}
	selinux.Created(path)
	return nil
}
