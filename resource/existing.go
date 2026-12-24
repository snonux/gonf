package resource

import (
	"fmt"
	"os"

	"git.buetow.org/gonf/internal/logger"
)

// SkipMissing is the apply side of the IfExists option: when this host has
// nothing at path, it notes id as skipped and returns true. A symlink counts
// for what it points at, as in api.WhenPathExists. Any other failure to look
// is an error, so an unreadable parent directory is not taken for a missing
// path.
func SkipMissing(id, path string) (bool, error) {
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return false, nil
	case !os.IsNotExist(err):
		return false, fmt.Errorf("%s: %w", id, err)
	}
	logger.Debug("%s: %s does not exist, nothing to do", id, path)
	Note(id, StatusSkipped)
	return true, nil
}
