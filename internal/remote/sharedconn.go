package remote

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"git.buetow.org/gonf/internal/logger"
)

// One delivery to a host runs several ssh commands: the version probes, the
// optional binary sync, the blob upload, every privilege chunk and the
// cleanup. Each would open a TCP connection and authenticate on its own,
// which dominates a small push over a slow link. shareConnection therefore
// opens one OpenSSH master connection first, and sshArgv and scpArgv let
// every later command of the same delivery run as a session on it.
//
// Sharing is only an optimization. When no master can be opened, the
// delivery goes on with one connection per command, and ssh itself falls
// back the same way when a master dies in between. The one exception is a
// failure that every further attempt would only repeat (finalSSHFailures).

// shareEnv set to "off" keeps one connection per ssh command.
const shareEnv = "GONF_SSH_SHARE"

// masterPersist is how long an idle master outlives its last session. The
// delivery stops its master itself; this only bounds a master left behind
// by a killed controller. It is long enough to cross-compile gonf between
// two sessions.
const masterPersist = "5m"

// masterStopTimeout bounds the "ssh -O exit" that stops a master. It only
// talks to a local socket.
const masterStopTimeout = 5 * time.Second

// maxControlPathLen is the longest control socket path that works on every
// supported system: sun_path holds 104 bytes with its NUL on the BSDs and
// darwin, and ssh binds a temporary name 17 bytes longer first.
const maxControlPathLen = 104 - 1 - 17

// plainPath matches the paths ssh takes literally in "-o ControlPath=...":
// no space, quote, "%" token, "~" or "${...}" expansion.
var plainPath = regexp.MustCompile(`^[A-Za-z0-9/._+-]+$`)

// finalSSHFailures are the ssh messages of a host that cannot be reached or
// logged in to. Trying again without a master would only double the connect
// timeout or the failed logins the host counts.
var finalSSHFailures = []string{
	"ssh: connect to host ",
	"ssh: Could not resolve hostname ",
	"Host key verification failed.",
	": Permission denied (",
	"Too many authentication failures",
}

// shareConnection opens a master connection to t and returns t set up to use
// it, plus the function that closes it again (never nil). The target comes
// back unchanged when it must not share (see masterAllowed) or no master
// could be opened. The error is a final connection failure or ctx's own.
//
// Inside gonf's own test binaries it does nothing: the tests fake the ssh
// commands themselves (see refuseNetworkExecInTests).
func shareConnection(ctx context.Context, t PushTarget) (shared PushTarget, closeConn func(), err error) {
	if inGonfTestBinary() {
		return t, func() {}, nil
	}
	return openMaster(ctx, t)
}

// openMaster is shareConnection without its test guard.
func openMaster(ctx context.Context, t PushTarget) (shared PushTarget, closeConn func(), err error) {
	unshared := func() {}
	if !masterAllowed(ctx, t) {
		return t, unshared, nil
	}
	dir, err := controlDir()
	if err != nil {
		logger.Debug("ssh to %s: not sharing one connection: %v", t.Destination(), err)
		return t, unshared, nil
	}
	shared = t
	shared.controlPath = controlPathIn(dir)
	stderr, err := startMaster(ctx, t, shared.controlPath, filepath.Join(dir, "log"))
	if err == nil {
		return shared, func() { stopMaster(ctx, shared, dir) }, nil
	}
	_ = os.RemoveAll(dir)
	if ctx.Err() != nil {
		return t, unshared, fmt.Errorf("%w (ssh killed by context: %w)", ctx.Err(), err)
	}
	for _, final := range finalSSHFailures {
		if strings.Contains(stderr, final) {
			return t, unshared, fmt.Errorf("ssh to %s: %w (%s)", t.Destination(), err, stderr)
		}
	}
	logger.Debug("ssh to %s: not sharing one connection: %v (%s)", t.Destination(), err, stderr)
	return t, unshared, nil
}

// masterAllowed reports whether gonf may open its own master to t. Raw ssh
// arguments (ExtraSSH) are left alone, since they may set up the connection
// in a way that must not outlive or be shared between commands. So is a host
// whose ssh configuration has a ControlPath: the user already shares its
// connections, usually across pushes too.
func masterAllowed(ctx context.Context, t PushTarget) bool {
	if len(t.ExtraSSH) != 0 || os.Getenv(shareEnv) == "off" {
		return false
	}
	argv := append(append([]string{"ssh", "-G"}, t.sshOptions()...), t.Destination())
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).Output()
	if err != nil {
		logger.Debug("ssh to %s: cannot read the ssh configuration: %v", t.Destination(), err)
		return false
	}
	for line := range bytes.Lines(out) {
		if bytes.HasPrefix(line, []byte("controlpath ")) {
			return false
		}
	}
	return true
}

// controlDir makes the private directory of one master's socket and log. It
// falls back to /tmp when $TMPDIR is unusable in a ControlPath.
func controlDir() (string, error) {
	for _, base := range []string{os.TempDir(), "/tmp"} {
		dir, err := os.MkdirTemp(base, "gonf-ssh-")
		if err != nil {
			continue
		}
		if path := controlPathIn(dir); len(path) <= maxControlPathLen && plainPath.MatchString(path) {
			return dir, nil
		}
		_ = os.Remove(dir)
	}
	return "", fmt.Errorf("no temporary directory with a short, plain path for the control socket")
}

// controlPathIn is the control socket's path in dir.
func controlPathIn(dir string) string { return filepath.Join(dir, "s") }

// startMaster connects and authenticates, and returns once the master runs
// in the background and accepts sessions on controlPath. ssh's messages go to
// the file logPath, not to a pipe, because the background process keeps its
// stderr open; they are returned trimmed.
func startMaster(ctx context.Context, t PushTarget, controlPath, logPath string) (stderr string, err error) {
	log, err := os.OpenFile(logPath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer func() { _ = log.Close() }()
	argv := append([]string{"ssh", "-f", "-N", "-T"}, t.sshOptions()...)
	argv = append(argv, "-o", "ControlMaster=yes", "-o", "ControlPath="+controlPath,
		"-o", "ControlPersist="+masterPersist, t.Destination())
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stderr = log
	runErr := cmd.Run()
	text, err := os.ReadFile(logPath)
	if err != nil && runErr == nil {
		logger.Debug("ssh to %s: %v", t.Destination(), err)
	}
	return strings.TrimSpace(string(text)), runErr
}

// stopMaster ends t's master and removes its directory. It also has to run
// after ctx was canceled, so it only takes ctx's values.
func stopMaster(ctx context.Context, t PushTarget, dir string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), masterStopTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-O", "exit", "-o", "ControlPath="+t.controlPath, t.Destination())
	if out, err := cmd.CombinedOutput(); err != nil {
		logger.Debug("ssh to %s: stopping the shared connection: %v (%s)", t.Destination(), err, bytes.TrimSpace(out))
	}
	_ = os.RemoveAll(dir)
}
