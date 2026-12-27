# Change gates across applies

`OnChange` makes an action run only when something it watches changed. This
note is about the case where the apply does not get as far as the action. The
option itself is in the [reference](../reference.md#change-gates), its shared
implementation `embed.ChangeGate` in `AGENTS.md`.

> 🦫 **Gonfy says:** A knot in my tail reminds me of the job I left. No knot, no job.

## The problem

Up to v0.27.0 a gate looked only at the report of the running apply. Suppose
an apply writes `httpd.conf` and then fails, before it restarts httpd. The
next apply finds the file converged, so nothing changed, the gate holds, and
httpd runs with its old configuration until somebody notices.

The consumer recipes worked around this with a checksum file per service, a
script that compared and updated it, or a guard that looked into the running
daemon. Every new gated service needed that again, and forgetting it could
not be seen in a recipe.

## Markers

`internal/pending` remembers on the destination which action a change still
owes. The plan engine (`plan/owed.go`) drives it, so no recipe and no kind
opts in:

1. Before a watched resource changes, the apply writes one marker for each
   gate that the change will fire. It is durable before the change starts.
2. The gated op runs. When it succeeds, its markers are removed.
3. When it fails, or the apply never gets there, they stay. The next apply
   treats the change as one of its own when it reaches that op.

A marker pairs an action with a change, both by resource ID. So an apply that
failed after the first of three gated actions catches up on the other two
only. The next apply does not need the same plan: a marker is used when a gate
with that action watches that change, and is ignored otherwise.

Everything errs on the side of acting once too often. For example, removing a
marker is not made durable, so a power loss right after a restart may repeat
it. Restarting a daemon twice is harmless, and never restarting it is not.

**Reboots** are the exception. A gated `reboot` never returns, so it would
stay owed and reboot the host on every apply. So before a command that is owed
starts, the apply records the current boot, and it notes the time when a
signal ends the command, as a shutdown does. A later apply that runs in another
boot then decides by the time between the two:

- Up to 15 minutes: the command probably caused the boot. It is given up with
  a warning.
- Longer: something else took the host down. The command gets one more try,
  and is given up if a boot follows that one, too.

When the apply cannot record that the command starts, for example on a full
disk, it does not catch up on it and says so. Otherwise the reboot would
repeat until there is room again.

## Where the markers are

One directory per account: `/var/lib/gonf/pending` for root on Linux,
`/var/db/gonf/pending` for root elsewhere, and
`~/.local/state/gonf/pending/<hostname>` for others, because several hosts may
share a home directory. The privileged and the unprivileged chunk of a plan
therefore have one each, which fits, because a gate cannot watch across
chunks. The directory must belong to the applying account and be writable by
nobody else, since who can plant a marker can trigger an action.

When the markers cannot be written, the apply warns once and carries on. What
it was asked to do matters more than what a later apply could catch up on. A
full disk rarely stops it: a marker says everything by its name, so an empty
one counts. A plan without gates never looks at the directory, and a dry run
only reads it.

## What a resource kind has to do

- **Announce.** `resource.Changing(id)` has to run before the first mutating
  call. `resource.Mutate` and `resource.Converge` do that. A kind that mutates
  in another way calls it itself, with the ID it notes later.
  `TestChangesAreAnnouncedFirst` checks every kind of file change.
- **Take back.** A kind that undoes a change it just noted calls
  `resource.Undone(id)`. A write can also fail after the announcement but
  before the note. For that reason `WithLiveValidation` saves the report
  position with `undone := resource.TrackChange(id)` before trying the write.
  Once the original file is back in place, `undone()` takes back only this
  operation's change. If a previous operation changed the same file, its
  note and any marker it still needs remain.
- **Name its own steps.** `SystemdTimer` reloads systemd only when it wrote a
  unit file, inside one op. Its handler implements `plan.PartWatcher` and
  returns the IDs of those files, so that reload is remembered, too.

A `ConfigSet` has [markers of its own](config-set.md#pending-markers) for the
time before it reports a member. It announces the change to the gates before
it removes them, so there is no moment at which neither remembers.

## Limits

- Only changes made by gonf count. When a daemon has to follow what others
  change, compare the live state with an `Unless` guard.
- Two applies on one host at the same time share the directory and may settle
  each other's markers, as they may overwrite each other's files.
- Renaming a resource gives it another ID. What the old one owed is forgotten.
- A command that is interrupted, by Ctrl-C for example, less than 15 minutes
  before the host happens to reboot counts as the cause of that reboot. The
  next apply warns that it gives the command up.

See also: [command.md](command.md), [service.md](service.md),
[config-set.md](config-set.md), [docs index](README.md).
