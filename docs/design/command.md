# Command resource

Runs an external command during `Apply`. Prefer first-class resources
(`Package`, `Service`, `File`, …) when they fit; use `Command` for one-offs.

> 🦫 **Gonfy says:** A command is a stick with no shape of its own. Reach for a real resource first; when you do need a command, give it a guard so it knows when the job is done.

```go
Command("touch", List("/tmp/marker"),
    Creates("/tmp/marker"),
    WithName("touch-marker"),
)

Command("systemctl", List("daemon-reload"),
    WithName("daemon-reload"),
    OnChange(unitFile),
)

Command("true", nil,
    Unless("test", List("-f", "/tmp/skip")),
    OnlyIf("test", List("-d", "/opt/app")),
)
```

## Options

| Option | Meaning |
|--------|---------|
| `Creates` | Skip if path exists |
| `Unless` | Skip if the guard succeeds: it exits 0 (or `ExpectExit`) and prints what an `ExpectStdout…` option wants |
| `OnlyIf` | Run only if the guard succeeds |
| `OnChange` | Run only when a watched resource changed (see [change-gates.md](change-gates.md)) |
| `WithName` | Resource id / log label (also assigns an explicit identity to File resources) |
| `WithDir` | Working directory |
| `WithEnv` | Extra environment (`map[string]string`) |
| `DependsOn` | Ordering |

`List(...)` builds the args slice (and multi-path resource lists elsewhere).

## Guards

`internal/probe` runs the guards and the check of a `Require`, so both follow
the same rules.

- The stdout expectations (`ExpectStdout`, `ExpectStdoutFields`,
  `ExpectStdoutLine`, `ExpectNoStdout`) exclude each other; the last one wins.
  They exist so that a recipe need not wrap a guard in
  `sh -c "… | grep -qxF …"`. The shell hides the exit status of the probe and
  needs another level of quoting.
- A program that does not exist is an answer, not an error: what it was to
  confirm is not the case. A guard often asks a tool that the same apply
  installs first. The shell gives the same answer, with status 127 inside
  `sh -c`, which is why recipes wrapped such guards. A program that exists but
  cannot be started is still an error, also when only its interpreter is
  missing.
- `ExpectStdout("")` is no constraint, as it always was. A probe that must
  print nothing takes `ExpectNoStdout`, and `ExpectStdoutLine("")` is a
  declaration error, because every output has an empty line.

## `${HOME}` in arguments

A program or argument that *starts* with `${HOME}` is expanded on the
destination, as `DestHome` records it. Nothing else in it is. `${HOME}` in the
middle of an argument mostly belongs to somebody else, for example to the
script of `sh -c`. This applies to guards, `Require` and validators as well.
Earlier versions passed such an argument on literally, so plans that use it
require schema 33. A plan that declares an earlier schema was recorded by one
of them, and its arguments stay literal.

## Require

`Require(message, bin, args)` is for a precondition: when it does not hold, the
apply stops with the message. Recipes used a `Command` with `test` or `grep`
for this. That reported a change on every apply, ran nothing in a dry run, and
failed with an exit status instead of a reason.

It is a kind of its own (`require`) and never counts as a change, so nothing
can be gated on it. It runs in a dry run too, because the operator wants to
know before the apply. The exception is a check of something that the same
plan would change first: a dry run did not change it, so the answer would be
about the wrong state. The check is then reported as skipped.

See also: [change-gates.md](change-gates.md), [docs index](README.md).

