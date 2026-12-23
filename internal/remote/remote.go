package remote

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"git.buetow.org/gonf/internal/applyproto"
	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/internal/privilege"
	"git.buetow.org/gonf/plan"
)

// sshConnectTimeout is the ConnectTimeout option appended to every generated
// ssh argv. It bounds only the TCP/SSH handshake: a half-open connection
// (dropped firewall state, wedged host) would otherwise hang the push
// forever. A long remote apply is deliberately NOT bounded by it — applies
// are long by nature; the fleet path adds a per-host timeout on top instead.
// A target needing a different value passes its own ConnectTimeout via
// ExtraSSH or -- ssh-args: ssh uses the first option on the command line, so
// an explicit one wins.
const sshConnectTimeout = "15"

// sshServerAliveInterval/sshServerAliveCountMax make ssh itself detect a
// NETWORK-level hang, not just a hung remote process: ConnectTimeout only
// bounds the initial handshake, and the controller-side per-host timeout
// (DefaultHostTimeout, hostTimeoutCtx in fleet.go) only kills the LOCAL ssh
// client process via its context — a network path that has gone silent
// without tearing down the TCP session (a dropped route, a wedged NAT/
// firewall state) can otherwise leave that local ssh process blocked in a
// read syscall past its own deadline, since exec.CommandContext's kill
// signal still has to be scheduled and delivered by the OS. With
// ServerAlive* set, ssh itself sends periodic keepalives over the already
// encrypted channel and disconnects on its own once sshServerAliveCountMax
// of them go unanswered — an independent, ssh-native detector for exactly
// the failure mode the controller-side timeout cannot always catch quickly.
// 15s * 4 gives a ~60s worst-case detection window, well under
// DefaultHostTimeout.
const (
	sshServerAliveInterval = "15"
	sshServerAliveCountMax = "4"
)

// SSHRunner runs ssh with argv (typically ssh [opts...] host remote-cmd)
// under ctx: canceling ctx (e.g. a fleet abort or per-host timeout) kills the
// in-flight ssh process. A nil ctx is treated as context.Background. A
// context kill is wrapped with the context error so callers can distinguish
// an aborted push (errors.Is(err, context.Canceled / DeadlineExceeded)) from
// the ssh command's own failure. Overridable in tests (including api and cli
// tests, which install fake runners here).
var SSHRunner = defaultSSHRunner

// defaultSSHRunner is SSHRunner's production implementation. Inside a test
// binary it refuses to exec a real ssh (see refuseNetworkExecInTests), so a
// test that forgot to fake SSHRunner fails loudly instead of touching the
// network.
func defaultSSHRunner(ctx context.Context, stdin io.Reader, argv []string) error {
	if len(argv) == 0 {
		return fmt.Errorf("ssh: empty argv")
	}
	refuseNetworkExecInTests(argv)
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = stdin
	// The remote gonf has no secret registry: its output reaches the
	// controller's terminal through the controller's redactor, line by line;
	// a descendant still holding the pipe delays the return by at most
	// logger.RelayWaitDelay and is then handed to a detached cat writing to
	// stderr (RunRelayed). If this controller process itself dies while ssh
	// is still relaying (SIGKILLed, OOM-killed, crashed), that hand-off
	// never runs and ssh's own next write here fails; regardless of what
	// that does to ssh, the remote `gonf apply -relayed -` on the far end
	// of it survives that same failure independently, by ignoring SIGPIPE
	// for its own run (internal/cli's cliApply, ignoreSIGPIPEForRelayedChild;
	// remoteApplyCmd's "-relayed" is what marks that this genuinely is a
	// relayed session rather than an ordinary local apply, task 7d2 — task
	// lb2 originally ignored SIGPIPE for every cliApply invocation
	// unconditionally, which also wrongly caught ordinary, non-relayed local
	// applies).
	err := logger.RunRelayed(cmd, os.Stderr)
	if err != nil && ctx.Err() != nil {
		// Killed by the push context (abort or deadline), not an ssh failure.
		// Both causes are wrapped: the context error lets the fan-out tell an
		// abort from a failure, and ssh's own exit error stays inspectable.
		return fmt.Errorf("%w (ssh killed by context: %w)", ctx.Err(), err)
	}
	return err
}

// PushTarget is one SSH destination (inventory optional).
type PushTarget struct {
	User      string
	Host      string // SSH hostname or user@host when User is empty (CLI form)
	Port      int
	Identity  string
	ExtraSSH  []string // optional raw ssh argv inserted after "ssh"
	Privilege privilege.Mode
	// GOOS / GOARCH select the cross-compile target when EnsureRemoteGonf
	// upgrades the remote binary. Empty → probe via uname on the host.
	GOOS   string
	GOARCH string
	// GonfPath is the remote install path for synced binaries (default
	// /usr/local/bin/gonf).
	GonfPath string

	// controlPath is the control socket of the master connection this
	// target's commands share ("" for one connection per command); set by
	// shareConnection for the length of one delivery.
	controlPath string
}

// Destination returns the user@host (or bare host) this target connects to.
// It is what the push summary reports per target.
func (t PushTarget) Destination() string {
	if t.User != "" {
		return t.User + "@" + t.Host
	}
	return t.Host
}

func (t PushTarget) privilegeMode() privilege.Mode {
	return t.Privilege
}

func (t PushTarget) sshArgv(remoteCmd string) []string {
	argv := append([]string{"ssh"}, t.sshOptions()...)
	argv = append(argv, t.controlOptions()...)
	return append(argv, t.Destination(), remoteCmd)
}

// controlOptions makes ssh or scp run on the shared connection, if any.
func (t PushTarget) controlOptions() []string {
	if t.controlPath == "" {
		return nil
	}
	return []string{"-o", "ControlMaster=no", "-o", "ControlPath=" + t.controlPath}
}

// sshOptions are the ssh options every connection to t is opened with.
func (t PushTarget) sshOptions() []string {
	var argv []string
	argv = append(argv, t.ExtraSSH...)
	argv = append(argv, "-o", "ConnectTimeout="+sshConnectTimeout)
	argv = append(argv, "-o", "ServerAliveInterval="+sshServerAliveInterval)
	argv = append(argv, "-o", "ServerAliveCountMax="+sshServerAliveCountMax)
	if t.Port > 0 {
		argv = append(argv, "-p", strconv.Itoa(t.Port))
	}
	if t.Identity != "" {
		argv = append(argv, "-i", t.Identity)
	}
	return argv
}

// PushPayload streams an already-encoded GONF-PUSH/1 blob to one SSH target.
// Equivalent to PushPayloadContext(context.Background(), ...); kept as its
// own entry point for existing (context.Background()-rooted) callers.
func PushPayload(t PushTarget, payload []byte, elevate bool, applyDir string) error {
	return PushPayloadContext(context.Background(), t, payload, elevate, applyDir)
}

// PushPayloadContext is PushPayload bounded/cancelable by ctx: canceling ctx
// kills the in-flight ssh process. When ctx has no deadline of its own,
// DefaultHostTimeout is applied so a wedged remote command cannot hang this
// one-shot push forever. Like a Delivery, it forwards a non-default
// controller -cmd-timeout only when the remote binary accepts the flag
// (payloadApplyCmd); it never installs or upgrades gonf. Because it cannot
// self-heal a stale remote, it follows -preview's precedent of refusing
// before any apply traffic rather than reaching the far end and failing
// there with a raw "flag provided but not defined: -relayed" (task ud2) —
// but payloadApplyCmd verifies only the ONE capability this entry point
// depends on (RequireRemoteRelayed: remote release >= 0.16.3, the release
// that added the unconditional "-relayed" apply flag, task 7d2), not
// -preview's full RequireRemoteGonf parity gate. Task ud2's first cut called
// RequireRemoteGonf wholesale, which also refused a fully -relayed-capable
// remote for merely trailing the controller's own exact release, and even
// for an unrelated capability (strict-preview) never used here — narrowed
// to RequireRemoteRelayed by task ne2.
func PushPayloadContext(ctx context.Context, t PushTarget, payload []byte, elevate bool, applyDir string) error {
	if t.Host == "" {
		return fmt.Errorf("push: empty host")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultHostTimeout)
		defer cancel()
	}
	// A privilege misconfiguration fails before any connection is opened.
	if _, err := remoteApplyCmd(elevate, t, applyDir, Push, cmdTimeoutForward{}); err != nil {
		return err
	}
	t, closeConn, err := shareConnection(ctx, t)
	if err != nil {
		return err
	}
	defer closeConn()
	remote, err := payloadApplyCmd(ctx, t, elevate, applyDir)
	if err != nil {
		return err
	}
	return SSHRunner(ctx, bytes.NewReader(payload), t.sshArgv(remote))
}

// payloadApplyCmd builds PushPayloadContext's remote apply command. The
// command is built once without the -cmd-timeout flag first, so a privilege
// misconfiguration fails before any remote probe opens an ssh session. Once
// that succeeds, RequireRemoteRelayed verifies the remote gonf accepts
// "-relayed" in the chunk's own privilege context (ProbeElevated when
// elevate, otherwise ProbeLogin — PushPayload applies exactly one privilege
// context per call, unlike the chunked Delivery path, so there is only ever
// one context to check) before any apply traffic: unlike -cmd-timeout below,
// the unconditional "-relayed" flag (remoteApplyCmd's doc comment) cannot be
// probed-and-omitted for an old remote, because omitting it would silently
// reintroduce the SIGPIPE bug task 7d2 fixed rather than degrade gracefully
// — so an old remote is refused outright here instead of being let through
// to fail unhelpfully at the far end (task ud2). RequireRemoteRelayed checks
// only that one capability (remote release >= 0.16.3), not -preview's fuller
// RequireRemoteGonf gate: task ud2's first cut called RequireRemoteGonf
// here, which over-refused a remote merely trailing the controller's exact
// release even though it was fully -relayed-capable (task ne2).
func payloadApplyCmd(ctx context.Context, t PushTarget, elevate bool, applyDir string) (string, error) {
	remote, err := remoteApplyCmd(elevate, t, applyDir, Push, cmdTimeoutForward{})
	if err != nil {
		return "", err
	}
	pc := ProbeLogin
	if elevate {
		pc = ProbeElevated
	}
	if err := RequireRemoteRelayed(ctx, t, pc); err != nil {
		return "", err
	}
	fwd := defaultPusher.resolveCmdTimeoutForward(ctx, t, !elevate, elevate)
	if !fwd.active() {
		return remote, nil
	}
	return remoteApplyCmd(elevate, t, applyDir, Push, fwd)
}

// requireRemoteGonfForChunks verifies every privilege context that will run a
// strict-preview apply. The same path can resolve to different binaries for
// the SSH user and sudo/doas, so mixed plans require both probes. The context
// is passed to RequireRemoteGonf explicitly (ProbeLogin / ProbeElevated); t
// itself stays the plain destination.
func requireRemoteGonfForChunks(ctx context.Context, t PushTarget, chunks []plan.Chunk) error {
	needUnprivileged, needElevated := chunkContexts(chunks)
	if needUnprivileged {
		if err := RequireRemoteGonf(ctx, t, ProbeLogin); err != nil {
			return err
		}
	}
	if needElevated {
		if err := RequireRemoteGonf(ctx, t, ProbeElevated); err != nil {
			return err
		}
	}
	return nil
}

// buildRemoteCmds builds the remote apply command for every chunk, in order,
// in the given delivery mode. Called once up front (pre-flight, before any
// SSH traffic) and again after EnsureRemoteGonf if it installed a fresh
// binary at a new path, so both passes share one implementation instead of
// drifting apart. sticky ("" for none) is every chunk's -apply-dir; fwd
// adds the controller's -cmd-timeout to the chunks whose privilege context
// accepts it (the zero value adds nothing, as in the pre-flight pass).
func buildRemoteCmds(chunks []plan.Chunk, t PushTarget, sticky string, mode Mode, fwd cmdTimeoutForward) ([]string, error) {
	remotes := make([]string, len(chunks))
	for i, ch := range chunks {
		remote, err := remoteApplyCmd(ch.Elevate, t, sticky, mode, fwd)
		if err != nil {
			return nil, fmt.Errorf("chunk %d: %w", i, err)
		}
		remotes[i] = remote
	}
	return remotes, nil
}

// uploadSticky uploads every blob to the sticky apply dir before any chunk
// applies (see pushBlobs). On failure it best-effort removes whatever
// partly landed in the sticky dir: nothing was applied yet, but leaving a
// part-filled dir under /tmp would linger until the next push to the same
// host (cliApplyStdin wipes it before extracting, so this is cleanup, not
// correctness).
func uploadSticky(ctx context.Context, t PushTarget, chunks []plan.Chunk, mem plan.BlobReader, sticky string) error {
	if chunks[0].Ops[0].Op != plan.KindPlan {
		return fmt.Errorf("push: chunk 0 missing plan header")
	}
	if err := pushBlobs(ctx, t, chunks[0].Ops[0], mem, sticky); err != nil {
		pushRemoveSticky(ctx, t, sticky)
		return err
	}
	return nil
}

// streamChunks encodes and streams every chunk to t over SSH, in order.
// When sticky is set, blobs were already uploaded by uploadSticky, so each
// chunk is encoded plan-only (chunkMem nil). A mid-stream failure removes
// the sticky dir (its blobs were consumed or are now unusable) and reports
// how many ops from earlier chunks already landed on the host, without
// masking the underlying error.
//
// sealing (nil when the push seals nothing) picks each chunk's frame: a
// chunk that reads a sealed sticky ref gets a GONF-PUSH/2 frame carrying
// the ephemeral key, every other chunk the unchanged GONF-PUSH/1 frame
// (stickySeal.encodeChunk). The frame buffer is private key material for
// such a chunk: it goes only to SSHRunner's stdin and never into a log
// line or an error (the errors below carry only the chunk index, its
// elevation and SSHRunner's own error, which never includes its stdin).
func streamChunks(ctx context.Context, t PushTarget, chunks []plan.Chunk, remotes []string, mem plan.BlobReader, sticky string, sealing *stickySeal) error {
	for i, ch := range chunks {
		chunkMem := mem
		if sticky != "" {
			chunkMem = nil // plan-only; blobs already in the sticky dir
		}
		var buf bytes.Buffer
		if err := sealing.encodeChunk(&buf, ch, chunkMem); err != nil {
			return fmt.Errorf("encode chunk %d: %w", i, err)
		}
		if err := SSHRunner(ctx, bytes.NewReader(buf.Bytes()), t.sshArgv(remotes[i])); err != nil {
			err = partialApplyError(fmt.Errorf("chunk %d (elevate=%v): %w", i, ch.Elevate, err), chunks, i)
			if sticky != "" {
				// The sticky dir is no longer needed: its blobs were consumed
				// or are now unusable. Best-effort removal, never masking the
				// chunk failure.
				pushRemoveSticky(ctx, t, sticky)
			}
			return err
		}
	}
	return nil
}

// partialApplyError adds to err, the failure of chunk i, how many ops the
// earlier chunks already applied: any chunk failure after the first leaves
// the host partially applied.
func partialApplyError(err error, chunks []plan.Chunk, i int) error {
	if len(chunks) <= 1 || i == 0 {
		return err
	}
	applied := 0
	for _, prev := range chunks[:i] {
		applied += len(prev.Ops) - 1 // minus the header
	}
	return fmt.Errorf("%w (host left partially applied: %d ops from %d earlier chunks)", err, applied, i)
}

// remoteApplyCmd builds the remote shell command for one apply session in
// the given delivery mode (Mode.applyStdinArg picks the stdin argument):
// "gonf [-verbose|-quiet] [-cmd-timeout=<d>] apply -relayed [-apply-dir <dir>] <stdin arg>",
// wrapped in sudo/doas for an elevated session. fwd decides whether the
// global -cmd-timeout flag precedes "apply" for this session's privilege
// context (see cmdtimeout.go); its zero value never adds it. The
// "apply -relayed ..." tail itself comes from applyproto.RelayedArgs, not a
// literal built here, so this producer and internal/cli's cliApply flag set
// (the consumer) cannot drift apart under a one-sided rename — see
// internal/applyproto's doc comment for the failure this closes, and
// task xd2 for the DRY fix: this used to build that "apply -relayed ..."
// string itself, in two near-identical branches (with/without -apply-dir).
//
// "-relayed" (internal/applyproto.RelayedFlag; an apply-subcommand flag, so
// it follows "apply" like "-apply-dir") tells the destination gonf
// (internal/cli's cliApply) that its own stdout/stderr are being relayed
// back to the controller over this ssh session, so it should ignore SIGPIPE
// for its whole run — otherwise the controller dying mid-relay (crash,
// OOM-kill) would SIGPIPE-kill this destination process too, on its very
// next log write, aborting an in-flight apply for no reason other than the
// controller no longer being there to watch it (task 7d2; mirrors
// "-cancel-pipe" wiring the local elevated re-exec's own SIGPIPE-immunity,
// see api.elevatedApplyArgv). It is added unconditionally, exactly like
// "-cancel-pipe" is for the LOCAL re-exec: unlike "-cmd-timeout"
// (cmdtimeout.go), which is gated behind a capability probe because it
// changes actual apply BEHAVIOUR (the command timeout) and an older remote
// binary would apply under the wrong one silently if the probe were
// skipped, "-relayed" only changes a resilience nicety (whether a
// controller crash aborts an otherwise-fine apply) and, like "-cancel-pipe",
// is a plain apply-subcommand flag an older remote gonf (one that predates
// task 7d2) would reject outright ("flag provided but not defined:
// -relayed") rather than silently misbehave — see docs/design/plan.md's
// "Fixed-argument sudoers/doas rules" section, which this unconditional
// flag is now also subject to, same as "-cancel-pipe": an ordinary `push`
// self-heals this via EnsureRemoteGonf's release-version upgrade (once the
// release carrying this fix bumps internal.Version), `-preview` already
// refuses outright against a stale remote (RequireRemoteGonf) rather than
// surfacing a raw "unknown flag" error, and PushPayloadContext's
// payloadApplyCmd refuses the same way for the same reason (task ud2):
// unlike push, it never installs or upgrades gonf, so it cannot self-heal a
// stale remote either — but it checks only the one capability it actually
// needs (RequireRemoteRelayed's fixed 0.16.3 floor), not -preview's fuller
// RequireRemoteGonf parity gate (task ne2 narrowed task ud2's first cut,
// which called RequireRemoteGonf here and over-refused a remote that merely
// trailed the controller's own exact release).
func remoteApplyCmd(elevate bool, t PushTarget, applyDir string, mode Mode, fwd cmdTimeoutForward) (string, error) {
	args := "apply " + applyproto.RelayedArgs(applyDir, mode.applyStdinArg())
	return privilege.WrapApplyBinCmd(t.privilegeMode(), elevate, remoteGonfBin(t), logLevelPrefix()+fwd.prefix(elevate)+args)
}

// logLevelPrefix returns the controller's -verbose or -quiet as a "<flag> "
// prefix for the remote gonf command line, or "" at the default level. The
// remote apply's log lines are relayed as they are, so without it
// "gonf -quiet push" still printed every remote change and "gonf -verbose
// push" none of the remote debug lines. Unlike -cmd-timeout it needs no
// capability probe: both flags belong to gonf's first command line
// (docs/design/tasks.md), so every remote gonf that passes the 0.16.3 floor
// an apply already requires (RequireRemoteRelayed) parses them. A
// fixed-argument sudoers/doas rule must allow them, like -cmd-timeout.
func logLevelPrefix() string {
	if flag := logger.LevelFlag(logger.GetLevel()); flag != "" {
		return flag + " "
	}
	return ""
}

// pushRemoveStickyTimeout bounds the best-effort sticky-dir removal below.
// It runs on a context that has deliberately been detached from the push's
// own cancellation (see pushRemoveSticky), so it needs its own short bound
// instead of being able to hang forever against an unreachable host.
const pushRemoveStickyTimeout = 15 * time.Second

// pushRemoveSticky best-effort removes the remote sticky apply dir after the
// last apply chunk (or on failure): leftover blob staging would accumulate
// forever under /tmp — nothing else sweeps it (unlike the non-sticky
// NewApplyRunDir staging root, which plan.SweepApplyStaging ages out).
// The dir is owned by the SSH login user, so the removal runs unprivileged;
// a failure (e.g. a stale root-owned dir from older gonf versions) is logged
// and never fails the push.
//
// It deliberately does NOT run on ctx (the push's own context) directly: by
// the time cleanup runs, ctx may already be canceled or expired — SIGINT,
// -host-timeout, or a sibling host's failure in Fanout triggering
// errgroup-wide cancellation all cancel it before this point. An already-
// canceled/expired context makes exec.CommandContext refuse to even start
// the process (see SSHRunner), so cleanup would silently never happen,
// leaking the sticky dir and setting up the NEXT push to this host for the
// staleness this fix closes (cliApplyStdin's wipe-before-extract in
// internal/cli is the other half: it tolerates a leaked dir, but cleanup
// here still runs whenever it can). context.WithoutCancel detaches from
// ctx's cancellation/deadline while keeping its values, and the fresh
// timeout keeps this best-effort call from hanging forever on an
// unreachable host.
func pushRemoveSticky(ctx context.Context, t PushTarget, sticky string) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pushRemoveStickyTimeout)
	defer cancel()
	remote := "rm -rf " + sticky
	if err := SSHRunner(cleanupCtx, bytes.NewReader(nil), t.sshArgv(remote)); err != nil {
		logger.Warn("push: failed to remove remote sticky dir %s: %v", sticky, err)
	}
}

// pushBlobs uploads all plan blobs to the sticky apply dir over SSH before any
// apply chunk runs. The frame is a regular GONF-PUSH/1 stream with the blobs
// tar attached and a header-only plan, so the remote extracts the blobs as the
// SSH login user and then applies an empty plan (no-op). Never privilege-
// wrapped: elevated apply chunks read the blobs as root later on.
func pushBlobs(ctx context.Context, t PushTarget, header plan.Op, mem plan.BlobReader, applyDir string) error {
	var buf bytes.Buffer
	if err := plan.EncodePush(&buf, []plan.Op{header}, mem); err != nil {
		return fmt.Errorf("encode blobs: %w", err)
	}
	// No -cmd-timeout: the header-only plan runs no backend command.
	remote, err := remoteApplyCmd(false, t, applyDir, Push, cmdTimeoutForward{})
	if err != nil {
		return err
	}
	if err := SSHRunner(ctx, bytes.NewReader(buf.Bytes()), t.sshArgv(remote)); err != nil {
		return fmt.Errorf("blob upload to %s: %w", applyDir, err)
	}
	return nil
}

// sanitizeID reduces a plan ID to ssh- and path-safe characters.
func sanitizeID(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "plan"
	}
	return b.String()
}
