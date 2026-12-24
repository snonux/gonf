package file

import (
	"bytes"
	"fmt"
	"os"

	"git.buetow.org/gonf/internal/atomicfile"
	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/resource"
)

// holdsContent reports whether the file at path, info being its Lstat, holds
// exactly content; an unreadable one does not. A size
// that differs answers without reading the file, except for size 0, which
// some virtual filesystems report for files that do have content. Neither
// the content nor a digest of it is logged: a file may hold a low-entropy
// secret, which an unsalted digest would let a log reader guess offline.
//
// It must only be called on regular files: its
// read-open carries no O_NONBLOCK, so it would block indefinitely on a
// non-regular entry such as a planted FIFO — ensureFile classifies the
// target with os.Lstat first and never routes a non-regular entry here.
func holdsContent(path string, info os.FileInfo, content []byte) bool {
	if info.Size() != 0 && info.Size() != int64(len(content)) {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		logger.Debug("reading %s: %v (file does not exist or cannot be read)", path, err)
		return false
	}
	return bytes.Equal(data, content)
}

func (f *File) ensureFile(path string, content []byte) error {
	id := f.reportID(path)
	// Classify the target via Lstat BEFORE any open: os.ReadFile opens
	// without O_NONBLOCK, so a content read through a planted FIFO would
	// block the apply indefinitely (until a writer appears). Anything that
	// is not a regular file is counted as changed below and replaced by the
	// managed regular file via the atomic write path's rename, which swaps
	// the directory entry without opening the planted entry.
	info, err := os.Lstat(path)
	if err != nil {
		info = nil // missing (or unstatable): nothing to compare or replace
	}
	if info != nil && !info.Mode().IsRegular() {
		logger.Debug("%s holds a non-regular entry (%v), not a managed file", path, info.Mode().Type())
	}
	// Security rule: a file resource never follows, reads, or chmods
	// through a non-regular entry at its target path. Any such entry —
	// symlink, FIFO, socket, or device node — counts as changed even when a
	// content comparison might match, so it is replaced by the managed
	// regular file via the atomic write path's rename instead of being left
	// in place for the content read or attribute application to touch.
	regular := info != nil && info.Mode().IsRegular()
	if regular && holdsContent(path, info, content) {
		resource.Note(id, resource.StatusOK)
		if resource.DryRun() {
			return nil
		}
		return f.repairAttributes(path, info)
	}

	return resource.Mutate(id, fmt.Sprintf("update %s", path), func() error {
		if err := f.writeAtomic(path, content); err != nil {
			return err
		}
		logger.Info("updated %s", path)
		return f.applyAttributesTo(path)
	})
}

// writeAtomic replaces path with content through atomicfile.Write, giving
// the temporary file f's configured owner and group before its mode and the
// rename: a set-id file therefore never appears at path, even briefly,
// owned by the writer (e.g. root) instead of the configured owner. An unset
// owner or group stays the writer's, as before. applyAttributesTo still
// runs afterwards on the final path (it also repairs unchanged content).
func (f *File) writeAtomic(path string, content []byte) error {
	owner, ok, err := f.tempOwner()
	if err != nil {
		return err
	}
	var opts []atomicfile.Option
	if ok {
		opts = append(opts, atomicfile.WithOwner(owner))
	}
	if f.batch != nil {
		opts = append(opts, atomicfile.DeferDirSync(&f.batch.dirs))
	}
	return atomicfile.Write(path, content, f.mode, opts...)
}

// tempOwner is the ownership writeAtomic gives the temporary file: f's
// resolved ids, -1 for an unset one (the writer's); ok is false when
// neither is configured.
func (f *File) tempOwner() (owner atomicfile.Owner, ok bool, err error) {
	uid, gid, err := f.ownerIDs()
	if err != nil {
		return atomicfile.Owner{}, false, err
	}
	if uid == -1 && gid == -1 {
		return atomicfile.Owner{}, false, nil
	}
	return atomicfile.Owner{UID: uid, GID: gid}, true, nil
}
