package pending

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

// Location says where a Store keeps its markers.
type Location struct {
	// Base is the directory the store's gonf/pending is made in.
	Base string
	// CreateBase allows creating a missing Base (0700). It stays false for a
	// system directory, which gonf never invents.
	CreateBase bool
	// Host, when set, names a directory of its own for this host below
	// gonf/pending. Several hosts may share an account's home (NFS), and none
	// of them may act on, and then forget, what another one still has to do.
	Host string
	// Boot overrides the running boot (tests only).
	Boot func() Boot
}

// dirs are the store's own directories below Base, made 0700.
func (l Location) dirs() []string {
	dirs := []string{"gonf", "pending"}
	if l.Host != "" {
		dirs = append(dirs, l.Host)
	}
	return dirs
}

func (l Location) boot() Boot {
	if l.Boot != nil {
		return l.Boot()
	}
	return currentBoot()
}

// DefaultLocation is where the applying account keeps its markers:
//
//   - root: /var/lib on Linux, /var/db on the BSDs and macOS. Both survive a
//     reboot and only root can write them.
//   - any other account: ~/.local/state (the XDG state directory), with a
//     directory for each host. The home comes from the account database, not
//     from $HOME, so that every session of the account finds the same markers.
//
// ok is false in a test binary: tests apply plans by the hundred and must
// neither write to the home of whoever runs them nor depend on what an
// earlier run left there. A test that wants markers injects a Location
// (runners.Set.Pending).
func DefaultLocation() (loc Location, ok bool, err error) {
	if testing.Testing() {
		return Location{}, false, nil
	}
	uid := os.Geteuid()
	if uid == 0 {
		return Location{Base: rootBase(runtime.GOOS)}, true, nil
	}
	account, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return Location{}, false, fmt.Errorf("look up the home directory of uid %d: %w", uid, err)
	}
	if !filepath.IsAbs(account.HomeDir) {
		return Location{}, false, fmt.Errorf("uid %d has no absolute home directory (%q)", uid, account.HomeDir)
	}
	host, err := os.Hostname()
	if err != nil {
		return Location{}, false, fmt.Errorf("look up the host name: %w", err)
	}
	return Location{Base: filepath.Join(account.HomeDir, ".local", "state"), CreateBase: true, Host: host}, true, nil
}

// rootBase is root's state directory on goos.
func rootBase(goos string) string {
	if goos == "linux" {
		return "/var/lib"
	}
	return "/var/db"
}
