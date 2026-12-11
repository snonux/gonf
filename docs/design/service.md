# Service resource

OS-agnostic service/daemon management. The backend is selected automatically:

> 🦫 **Gonfy says:** Keep the fire in the lodge burning: started, enabled, and restarted only when its config really changed.

| Detected OS | Backend |
|-------------|---------|
| Linux (systemd) | `systemctl` |
| OpenBSD | `rcctl` |
| FreeBSD | `service`(8) |
| NetBSD | `service`(8) + `/etc/rc.conf.d` for enable |

On NetBSD, enable and disable set `NAME=YES` or `NAME=NO` in
`/etc/rc.conf.d/NAME` (creating `/etc/rc.conf.d` when missing). That file
is where NetBSD keeps all of a daemon's rc variables (`NAME_flags`,
`NAME_user`, ...), and it stays operator-owned: only the `NAME=` assignment
is edited, with the same parser and fail-closed rules as the `WithFlags`
`NAME_flags` edit (first assignment set in place, later duplicates alone on
their line dropped, appended when missing; unparseable text, `.`/`source`
and `eval` are refused, the file untouched). It is written the way the
`WithFlags` rc.conf edit is written (see [Startup flags](#startup-flags)): durably and
atomically via `internal/atomicfile`, keeping an existing override's mode
and ownership (a new one is 0644), replacing the target of a symlinked
override, and refusing a dangling symlink or a non-regular file.

```go
Service("httpd")                    // started + enabled at boot
Service("httpd", WithRestart)       // converge, then restart once
Service("httpd", WithReload)        // converge, then reload once (no restart fallback)
Service("foo", WithUser)            // systemd --user only
NoService("olddaemon")              // stopped + disabled
```

For a restart or reload only when managed input changed, use `OnChange`; it
adds the required ordering edge too, while preserving normal enable/start
convergence:

```go
conf := InstallFile("/etc/httpd.conf", "httpd.conf")
Service("httpd", WithRestart, OnChange(conf))
```

For dedicated systemd timer units, prefer [`Timer` / `NoTimer`](timer.md).

`Run`, `push`, `apply`, and `fleet` all go through the one apply engine:
Service records a `service` plan op (name, absent, restart/reload, user,
flags, enable_only) that is applied like any other resource (see [plan.md](plan.md)).

## Boot enablement without runtime ownership

```go
Service("gonfy-tunnel", WithEnableOnly)
NoService("gonfy-old-tunnel", WithEnableOnly)
```

`WithEnableOnly` manages boot enablement while another actor, such as
Gonfy's failover manager, owns runtime state. Present enables, absent
disables, and neither probes runtime state nor starts, stops, restarts or
reloads the daemon. This is shared policy in `Service.actions`, so all four
backends keep their existing enablement mechanisms and runner injection.
Systemd's static and runtime-only enablement handling stays the same.

Combining it with `WithRestart`, `WithReload` or `OnChange` is a declaration
error, regardless of option order or absence. A service gate controls only
restart/reload; enabling remains unconditional, so the gate has no action
to hold in this mode. `DependsOn` still orders boot enablement. Timer's
existing gate behavior is unchanged. BSD startup flags can be converged
without a runtime action; absent flags and systemd flags remain refused.

The flat draft/op `EnableOnly` field records this intent. A service op with
it needs schema 29: older handlers ignore the field and start or stop the
service. Ordinary service ops and enable-only timers keep their existing
floors. The new destination still applies schemas 1–28.

## Startup flags

`WithFlags(flags)` manages a daemon's rc flags on the BSD backends:

```go
Service("httpd", WithFlags(""), WithRestart, OnChange(conf))
Service("nsd", WithFlags("-c /var/nsd/etc/nsd.conf"))
```

| Backend | Probe | Set |
|---------|-------|-----|
| OpenBSD | `rcctl get NAME flags` | `rcctl set NAME flags FLAGS` (stored in `/etc/rc.conf.local`) |
| FreeBSD | `sysrc -n -i NAME_flags` | `sysrc NAME_flags=FLAGS` |
| NetBSD | last `NAME_flags=` in `/etc/rc.conf.d/NAME`, `/etc/rc.conf`, `/etc/defaults/rc.conf` | `NAME_flags='FLAGS'` in `/etc/rc.conf`, replacing every assignment there |
| systemd | refused at apply, before any probe | |

- The flags are set after an enable and before start/restart/reload, and
  only when the probe differs. A service that was not enabled always gets
  them, since enabling can rewrite them.
- A flags change is a change of the service: it notes `Service[NAME]`
  changed and fires its `WithRestart`/`WithReload` even while its
  `OnChange` gate holds. Flags are daemon arguments, so pair them with
  `WithRestart` when gonf owns runtime state; a reload does not apply them.
  With `WithEnableOnly`, only future starts use changed flags.
- OpenBSD empty flags pass no argument: rcctl writes the plain `NAME_flags=`
  line for a base daemon that is off by default and has no default flags
  (httpd, relayd, inetd, ...), the line `rcctl enable` writes too, and drops
  the line otherwise. So
  `Service("httpd", WithFlags(""))` replaces
  `File("/etc/rc.conf.local", WithLine("httpd_flags="))` plus
  `OnChange(flags)` with no change on a host that already has the line.
  A daemon whose rc.d script sets default flags keeps them, base daemons
  included: `rcctl get nsd flags` reports `-c /var/nsd/etc/nsd.conf` even
  with a plain `nsd_flags=` line, so `WithFlags("")` never converges for nsd.
  Pass the flags you want (as in the nsd example above) or keep managing the
  `NAME_flags=` line yourself.
- A service whose only change input is its flags has no way to restart on a
  flags change alone: `WithRestart` without `OnChange` restarts on every
  apply. Keep an `OnChange` on the config the daemon reads; a flags change
  fires the restart too.
- FreeBSD and NetBSD treat an unset variable as empty flags. NetBSD refuses
  a differing `NAME_flags` in `/etc/rc.conf.d/NAME` (it would override
  `/etc/rc.conf`).
- NetBSD reads the files as sh(1) does (quotes, `$'...'`, nested `$(...)`,
  `${...}` and backquotes, backslash-newlines, also inside a name, a line
  ending in `&&`, `||` or `|` continuing on the next, comments,
  here-documents), and fails closed: anything it does not fully
  understand is an error naming the file and line, and rc.conf is left
  untouched. Each config path the flags probe reads is checked for a
  regular file, including through symlinks; a FIFO or dangling symlink is
  refused. It finds every assignment: after `;`, after other
  assignments (the defaults' one-line `NAME=YES NAME_flags="..."` style),
  and behind `export`/`readonly`. It refuses one whose effect it cannot
  tell: inside `if`/`while`/`for`/`{...}`, anywhere after the file's first
  function, `case`, subshell or `!` command, in an `&&`/`||` list (also one
  continued over lines), a pipeline or a background job, in front of a
  command, possibly assigned inside another word (`eval NAME_flags=...`,
  `${NAME_flags:=...}`, `$((NAME_flags=1))`, even quoted text naming
  `NAME_flags=`), or followed by a `.`, `source` or `eval` command (also
  quoted or behind `command`), or an `unset`/`read`/`getopts`/`for` naming
  the variable (sourcing before it, like rc.conf's own
  `. /etc/defaults/rc.conf` header, is fine).
- A file that does not assign the variable but sources other files (or
  uses `eval`), other than that header, or unsets, reads, `getopts` or
  `for`-loops the variable, may set it unseen: in rc.conf or the defaults
  it never matches, so the appended assignment settles the value; in
  `/etc/rc.conf.d/NAME` it is refused. The defaults count only when
  rc.conf sources them (the stock header); otherwise an unset variable is
  empty flags.
- A value with an unquoted `~` at its start or after an unquoted `:`
  (tilde expansion) is not evaluated, so it never matches.
- A rewrite replaces only the first assignment word with
  `NAME_flags='FLAGS'`, keeping `export`, other statements and comments on
  its line; a later duplicate alone on its line is dropped, any other is
  set the same in place; with none, the line is appended. It refuses an
  assignment spanning several lines with a value it cannot evaluate, a
  file ending inside a line continuation or after `&&`/`||`/`|`, CRLF line
  endings, a `case` or a here-document inside `$(...)`, a backslash-newline
  in an unquoted here-document body, a rewrite of several assignments when
  anything between them reads `$NAME_flags` (it would read the new
  value), and any result that does not read
  back with every assignment equal to FLAGS. The stock NetBSD
  `/etc/defaults/rc.conf` and `/etc/rc.conf` are regression fixtures.
- The edited rc.conf is written like a managed `File`: a temporary file
  beside it, fsync, rename, directory fsync (`internal/atomicfile`), so a
  crash leaves the old or the new rc.conf, never a truncated one. It keeps
  its mode and ownership; a symlinked rc.conf stays a symlink and the file
  it names is replaced; a dangling symlink or a non-regular rc.conf is an
  error.
- `WithFlags` on `NoService`, or with a line break, is a declaration error.
- A plan with `WithFlags` declares schema 25.

## DaemonReload

Linux systemd only. Reloads the unit manager after installing unit files:

```go
units := SyncDir(...)
DaemonReload(WithUser, DependsOn(units), IfChanged) // skip when units unchanged
DaemonReload(WithUser, DependsOn(units))            // always reload
DaemonReload(WithUser, OnChange(units))              // preferred change gate + ordering
```

`IfChanged` watches `DependsOn` targets (it records the same op as
`OnChange(units)`); a `Directory[path]` dependency also sees `File[path/…]`
notes from `SyncDir` / file installs. A reload left with `IfChanged` but
neither `DependsOn` nor `WithWatch` ids (and no same-bus declaration to
merge with) could never reload; the plan pre-flight refuses it.

There is one daemon-reload per bus and recipe scope (a task body or a
when-fragment): its ID is `DaemonReload[system]` or `DaemonReload[user]`. A
second declaration on the same bus in the same scope, whether a further
`DaemonReload` or a `SystemdUnits` composition, merges into the first one and
returns it. The merged reload applies after the inputs of every declaration
and watches all of them. A later declaration's watched ids count as inputs
here even when it only watches them (`WatchChanges`, or the legacy
`WithWatch` + `IfChanged`). So do the files under a directory such a later
declaration watches: a watched `Directory[p]` also fires on `File[p/…]`
changes, so the merged reload runs after every file under `p` that is
registered before that declaration. The first declaration's own watches get
no such extra ordering (a single declaration never had it either): declare
files under a watched directory before the composition that watches it. It stays change-gated
only when every declaration is gated, because an unconditional reload wins
over a gated one. The recorded op keeps its first position, and apply orders
it after the later inputs through its deps. Declarations on different buses
stay separate.

Requires sufficient privileges (root / `doas`), same as `Package`.

| Option | Meaning |
|--------|---------|
| `WithRestart` | Restart once when already running |
| `WithReload` | Reload once when already running (backend `reload`; Service only) |
| `WithUser` | `systemctl --user` (systemd only; rejected on BSD backends) |
| `IsAbsent` / `NoService` | Stop + disable |
| `DependsOn` | Ordering |

### Composing units with SystemdUnits

`SystemdUnits(FanIn(inputs…), ActivateTimer(…)/ActivateService(…), [WithUserBus()])`
declares that bus's reload for you, watching the `FanIn` inputs. Each
activation depends on the reload and watches only its own composition's
inputs. You can call `SystemdUnits` several times per scope and bus. The
reload is shared (see above), so one changed input reloads systemd once and
restarts only the units whose composition declared that input. Because the
activations depend on the shared reload, the activations of the first
composition also wait for the inputs of every later composition on that bus.
They converge in the same apply, just later in the order. A single
composition records exactly the same plan as before.

A merge is refused with a `DaemonReload[…]: cannot merge …` declaration error
that names both watch lists, in these cases:

- The earlier declaration sits on the other side of a when-block boundary
  (e.g. inside `WhenPathExists` / `WhenHostname`). The merged reload would be
  skipped wherever that block is inactive. A GOOS requirement block (the one
  `LoginClass` records, for example) counts as a when-block too, even though
  it keeps the recipe scope. Any `when_begin` / `when_end` recorded between
  the two declarations blocks the merge.
- The new declaration depends on the reload directly, for example
  `SystemdUnits(FanIn(unitsA), …)` or `DaemonReload(DependsOn(unitsA))`,
  where `unitsA` is an earlier composition on the same bus. The reload would
  depend on itself.
- The earlier declaration sits on the other side of a privilege change, for
  example when it came from a `Privileged` task run through a nested `Run`.
  The merged op would belong to neither privilege chunk and could not see the
  other chunk's change reports.
- A new input already depends on the reload, for example
  `b := InstallFile(…, DependsOn(unitsA))` followed by
  `SystemdUnits(FanIn(b), …)`. `unitsA` contains the reload, so the merge
  would create a dependency cycle that no host can apply. This includes
  files under a directory the new declaration watches: a
  `File[/etc/foo/x.conf]` that depends on `unitsA` makes
  `DaemonReload(OnChange(Dir("/etc/foo")))` a cycle, because the merged
  reload would have to run after that file.

Declare the compositions in the same block and privilege scope, without
making one's inputs depend on the other. You can also pass every input to one
`SystemdUnits` `FanIn`.

See also: [timer.md](timer.md) (systemd timers), [package.md](package.md), [docs index](README.md).

## Live BSD checks

Cross-compile tests on the laptop; do **not** install Go on the hosts:

| Host | GOOS/GOARCH | User | Service under test |
|------|-------------|------|--------------------|
| `f0.lan` | freebsd/amd64 | `paul` | `uptimed` |
| `fishfinger.buetow.org` | openbsd/amd64 | `rex` | `uptimed` |
| `pi0.lan` | netbsd/arm64 | `paul` | `bozohttpd` |

```bash
GOOS=netbsd GOARCH=arm64 go test -c -o /tmp/service_netbsd.test ./resource/service/
scp /tmp/service_netbsd.test paul@pi0.lan:
ssh paul@pi0.lan 'doas env PATH=/usr/sbin:/usr/pkg/bin:$PATH GONF_RUN_BSD_SERVICE_TESTS=1 ./service_netbsd.test -test.v -test.run LiveUptimed'
```
