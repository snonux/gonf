# 6. Commands and change gates

When no resource fits, run a command. A command is a resource like any
other, so it should be idempotent too: gonf gives you guards that decide on
the destination whether to run it, and change gates that run it only when
something it depends on changed.

> 🦫 **Gonfy says:** A command is a stick without a shape of its own. Give it a guard, so it knows when the job is already done.

## The recipe

```go
// Command gonf runs commands and wires change gates (tutorial chapter 6).
package main

import (
	//lint:ignore ST1001 recipes use the unqualified gonf DSL.
	. "git.buetow.org/gonf/api"
	"git.buetow.org/gonf/cli"
)

func main() {
	Task("commands", "Idempotent commands and change gates", commands)
	cli.Main()
}

func commands() {
	// The run stops here, before it touches anything, unless the check succeeds.
	Require("Gonfy needs git", "git", List("--version"))

	dir := DestHome("gonf-tutorial/commands")
	Dir(dir, WithMode(0o755))

	// Runs once: skipped as soon as the file it creates exists.
	Command("git", List("init", "-q", "repo"), WithDir(dir), Creates(dir+"/repo/.git"),
		WithName("git-init"))

	// Guards run on the destination: Unless skips when the check succeeds,
	// OnlyIf runs only when it succeeds.
	repo := dir + "/repo"
	Command("git", List("-C", repo, "config", "user.name", "gonfy"), WithName("git-user"),
		OnlyIf("test", List("-d", repo)),
		Unless("git", List("-C", repo, "config", "user.name"), ExpectStdout("gonfy")))

	// Sh splits a command line like a shell would, but runs no shell.
	Sh("echo 'hello from Gonfy'", WithName("echo"))

	// A change gate: the command runs only when the file changed. Create a
	// file named broken next to app.conf to see the command fail.
	conf := File(dir+"/app.conf", WithContent("workers=4\n"), WithMode(0o644))
	Command("sh", List("-c", "echo reloading app; test ! -e broken"), WithDir(dir),
		WithName("reload-app"), OnChange(conf))

	// DependsOn orders resources without gating them.
	done := Noop("commands-done")
	Command("sh", List("-c", "echo Gonfy says all set"), WithName("report"), DependsOn(done))
}
```

## First run

```text
$ ./gonf commands
2026/12/24 20:55:04 created directory /home/paul/gonf-tutorial/commands
2026/12/24 20:55:04 running Command[git-init]: git init -q repo
2026/12/24 20:55:04 running Command[git-user]: git -C /home/paul/gonf-tutorial/commands/repo config user.name gonfy
2026/12/24 20:55:04 running Command[echo]: echo hello from Gonfy
2026/12/24 20:55:04 updated /home/paul/gonf-tutorial/commands/app.conf
2026/12/24 20:55:04 running Command[reload-app]: sh -c echo reloading app; test ! -e broken
2026/12/24 20:55:04 running Command[report]: sh -c echo Gonfy says all set
summary: 2 ok, 7 changed, 0 skipped, 0 would-change
```

`Require` is the first line of the task: `git --version` succeeded, so the
run went on. It counts as `ok` and never as a change. When the check fails,
the run stops there with your message, before anything is touched:
`requirement not met: Gonfy needs git (...)`. Put one in front of work that
must not start on a host that is not ready.

## Second run

> 🦫 **Gonfy says:** Skipped does not mean failed. It means the job was already done.

```text
$ ./gonf commands
2026/12/24 20:55:04 skipping Command[git-init]: /home/paul/gonf-tutorial/commands/repo/.git already exists
2026/12/24 20:55:04 skipping Command[git-user]: unless guard succeeded
2026/12/24 20:55:04 running Command[echo]: echo hello from Gonfy
2026/12/24 20:55:04 skipping Command[reload-app]: no watched dependency changed
2026/12/24 20:55:04 running Command[report]: sh -c echo Gonfy says all set
summary: 4 ok, 2 changed, 3 skipped, 0 would-change
```

Each command was held back for its own reason:

| Command | Option | Why it was skipped |
|---------|--------|--------------------|
| `git-init` | `Creates(path)` | the path it creates already exists |
| `git-user` | `Unless(bin, args, ExpectStdout("gonfy"))` | the check printed `gonfy`, so the work is done |
| `reload-app` | `OnChange(conf)` | `app.conf` did not change in this run |

`echo` and `report` have no guard, so they run every time. That is fine for
a harmless `echo`; for real work, add a guard.

## Change the config

> 🦫 **Gonfy says:** A new stick in `app.conf`, so the reload runs. No change, no reload.

```text
$ echo workers=8 > ~/gonf-tutorial/commands/app.conf
$ ./gonf commands
2026/12/24 20:55:04 skipping Command[git-init]: /home/paul/gonf-tutorial/commands/repo/.git already exists
2026/12/24 20:55:04 skipping Command[git-user]: unless guard succeeded
2026/12/24 20:55:04 running Command[echo]: echo hello from Gonfy
2026/12/24 20:55:04 updated /home/paul/gonf-tutorial/commands/app.conf
2026/12/24 20:55:04 running Command[reload-app]: sh -c echo reloading app; test ! -e broken
2026/12/24 20:55:04 running Command[report]: sh -c echo Gonfy says all set
summary: 3 ok, 4 changed, 2 skipped, 0 would-change
```

`app.conf` changed, so `reload-app` ran. This is the pattern for "restart
the daemon when its config changed":

![A change gate: reload-app runs only when app.conf changed](img/ch06-1.svg)

`OnChange` also orders: `reload-app` always applies after `app.conf`. Use
`DependsOn` when you want only the ordering, as `report` does. It depends
on `Noop("commands-done")`, a resource that does nothing and always
reports `ok`: a named point in the run that other resources can depend
on. The same `OnChange` works on `Service` (restart or reload),
`Timer` and `DaemonReload` (chapter 7).

`WatchChanges(ids...)` is the low-level form of the same gate. It takes
resource IDs as strings, such as
`WatchChanges("File[${HOME}/gonf-tutorial/commands/app.conf]")`, and adds
no ordering. In a recipe prefer `OnChange`: it takes the resource itself,
so a typo does not compile, and it orders the command after what it
watches.

## When the command fails

> 🦫 **Gonfy says:** I tie a knot in my tail for every job I could not finish, and untie it when the job is done.

What if the config changed but the reload failed, or the run stopped before
it? For the next run `app.conf` is converged, so nothing changed. gonf
remembers what is still to be done:

```text
$ echo workers=8 > ~/gonf-tutorial/commands/app.conf; touch ~/gonf-tutorial/commands/broken
$ ./gonf commands
2026/12/24 20:55:04 skipping Command[git-init]: /home/paul/gonf-tutorial/commands/repo/.git already exists
2026/12/24 20:55:04 skipping Command[git-user]: unless guard succeeded
2026/12/24 20:55:04 running Command[echo]: echo hello from Gonfy
2026/12/24 20:55:04 updated /home/paul/gonf-tutorial/commands/app.conf
2026/12/24 20:55:04 running Command[reload-app]: sh -c echo reloading app; test ! -e broken
2026/12/24 20:55:04 still to be done, by the next apply that gets there: Command[reload-app]
summary: 2 ok, 2 changed, 2 skipped, 0 would-change
error: chunk 0: plan: apply line 8: sh exited 1
stdout: reloading app

stderr: 
[exit status 1]
$ rm ~/gonf-tutorial/commands/broken
$ ./gonf commands
2026/12/24 20:55:04 skipping Command[git-init]: /home/paul/gonf-tutorial/commands/repo/.git already exists
2026/12/24 20:55:04 skipping Command[git-user]: unless guard succeeded
2026/12/24 20:55:04 running Command[echo]: echo hello from Gonfy
2026/12/24 20:55:04 Command[reload-app]: catching up on File[${HOME}/gonf-tutorial/commands/app.conf], changed by an earlier apply that stopped before acting on it
2026/12/24 20:55:04 running Command[reload-app]: sh -c echo reloading app; test ! -e broken
2026/12/24 20:55:04 running Command[report]: sh -c echo Gonfy says all set
summary: 4 ok, 3 changed, 2 skipped, 0 would-change
```

Before gonf changes something that a gate watches, it writes a small marker,
and it removes the marker once the gated command succeeded. The markers live
in `/var/lib/gonf/pending` for root (`/var/db/gonf/pending` on macOS and the
BSDs) and in `~/.local/state/gonf/pending` for everybody else. So a recipe
needs no checksum files to notice an unfinished restart.

One thing is not repeated: a command that was running shortly before the
machine went down. Otherwise a gated reboot would reboot the machine again and
again.

## What the plan carries

```text
$ ./gonf plan -redacted commands
{"op":"plan_preview","version":33,"id":"plan"}
{"op":"require","id":"Require[Gonfy needs git]","name":"Gonfy needs git","message":"Gonfy needs git","check":{"bin":"git","args":["--version"]}}
{"op":"dir","id":"Directory[${HOME}/gonf-tutorial/commands]","path":"${HOME}/gonf-tutorial/commands","mode":"0755"}
{"op":"command","id":"Command[git-init]","name":"git-init","bin":"git","args":["init","-q","repo"],"dir":"${HOME}/gonf-tutorial/commands","creates":"${HOME}/gonf-tutorial/commands/repo/.git"}
{"op":"command","id":"Command[git-user]","name":"git-user","bin":"git","args":["-C","${HOME}/gonf-tutorial/commands/repo","config","user.name","gonfy"],"unless":{"bin":"git","args":["-C","${HOME}/gonf-tutorial/commands/repo","config","user.name"],"expect_stdout":"gonfy"},"only_if":{"bin":"test","args":["-d","${HOME}/gonf-tutorial/commands/repo"]}}
{"op":"command","id":"Command[echo]","name":"echo","bin":"echo","args":["hello from Gonfy"]}
{"op":"file","id":"File[${HOME}/gonf-tutorial/commands/app.conf]","path":"${HOME}/gonf-tutorial/commands/app.conf","mode":"0644","content_b64":"d29ya2Vycz00Cg==","has_content":true}
{"op":"command","id":"Command[reload-app]","name":"reload-app","bin":"sh","args":["-c","echo reloading app; test ! -e broken"],"dir":"${HOME}/gonf-tutorial/commands","if_changed":true,"watch":["File[${HOME}/gonf-tutorial/commands/app.conf]"],"deps":["File[${HOME}/gonf-tutorial/commands/app.conf]"]}
{"op":"noop","id":"Noop[commands-done]","name":"commands-done"}
{"op":"command","id":"Command[report]","name":"report","bin":"sh","args":["-c","echo Gonfy says all set"],"deps":["Noop[commands-done]"]}
wrote redacted preview to stdout (10 ops, 0 secret-bearing; not a plan, cannot be applied)
```

Each guard travels with its command (`creates`, `unless`, `only_if`), so
the destination checks it just before running. `OnChange(conf)` becomes
`if_changed` plus `watch`, and `DependsOn` becomes `deps`. `Require` is an op
with a `check` of its own.

## Guards and arguments

- Guards (`Creates`, `Unless`, `OnlyIf`) run on the destination. The check of
  an `Unless` or `OnlyIf` succeeds when it exits with 0, and `Require` takes
  the same options to expect something else:

  | Option | The check succeeds when it |
  |--------|----------------------------|
  | `ExpectExit(n)` | exits with `n` |
  | `ExpectStdout(s)` | prints exactly `s`, not counting space around it |
  | `ExpectStdoutFields(s)` | prints the fields of `s`, however they are spaced |
  | `ExpectStdoutLine(s)` | prints `s` as one of its lines |
  | `ExpectNoStdout()` | prints nothing |

  A check whose program is not installed does not succeed. So
  `Unless("pkg_info", List("-e", "git"))` needs no shell around it.
- `WithEnv(map[string]string{...})` adds environment variables for the
  command.
- `WithElevate` runs this one command as root (through sudo or doas) while
  the rest of the task runs as you. Chapter 10 covers privilege.
- `DestHome` works in `WithDir` and `Creates`, and at the start of a
  program, an argument or a guard's argument, as in the git command. In the
  middle of an argument `${HOME}` stays as it is, so in a `sh -c` script the
  shell expands it.
- `Sh("echo 'hello from Gonfy'")` splits the line like a shell would, but
  runs no shell: pipes, `$VAR` and globs are refused. For real shell syntax
  write `Command("sh", List("-c", "..."))`.
- Without `WithName`, a command's ID is its whole argv. Name it when you
  want to watch it or when the argv holds a secret (chapter 13).

Reference: [Command](../reference.md#command),
[Change gates](../reference.md#change-gates),
[Shared options](../reference.md#shared-options).

---

← [5. Templates](05-templates.md) · [Contents](README.md) · Next: [7. Packages, services, timers, cron and users](07-system-resources.md) →
