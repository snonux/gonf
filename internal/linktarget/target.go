// Package linktarget checks symlink targets for both declaration and apply.
package linktarget

import (
	"os"
	"path/filepath"
)

// Stat checks target relative to the directory containing path. Keep both
// parts uncleaned so the kernel follows symlinks before evaluating "..".
// For alias -> real/sub, alias/link -> ../note resolves to real/note.
func Stat(path, target string) error {
	if !filepath.IsAbs(target) {
		dir, _ := filepath.Split(path)
		target = dir + target
	}
	_, err := os.Stat(target)
	return err
}
