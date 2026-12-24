# 9. Guards and facts

One recipe usually serves several kinds of machines. Guards decide where a
task, or a part of it, applies. The important question for every guard is
**who decides**: the destination while applying, or the controller while
recording.

> 🦫 **Gonfy says:** Always ask who decides: the lodge, when the guard travels in the plan, or the beaver at home, when it is plain Go that runs while recording.

## Facts

gonf detects three facts on every machine, the same way on the controller
and on the destination:

| Fact | Values |
|------|--------|
| `GOOS` | `linux`, `darwin`, `freebsd`, `openbsd`, `netbsd` |
| `Profile` | `fedora`, `rocky`, `darwin`, the `/etc/os-release` ID (`ubuntu`, `debian`, ...), or `unknown` |
| `Hostname` | the host name |

The BSDs have no `/etc/os-release`, so their profile is `unknown`.
`-profile` overrides the profile for a local run; it is not passed on to
hosts you push to (chapter 12). A recipe can set the same override itself
with `SetProfileOverride("fedora")` in `main`, before `cli.Main()`, and
clear it again with `SetProfileOverride("")`.

## The recipe

```go
// Command gonf decides where tasks and resources apply (tutorial
// chapter 9).
package main

import (
	"os"

	//lint:ignore ST1001 recipes use the unqualified gonf DSL.
	. "git.buetow.org/gonf/api"
	"git.buetow.org/gonf/cli"
)

func main() {
	dir := DestHome("gonf-tutorial/guards")
	note := func(name string) func() {
		return func() { File(dir+"/"+name, WithContent("Gonfy was here: "+name+"\n"), WithMode(0o644)) }
	}

	// Every task below Needs this one, so the directory exists first.
	Task("dir", "Create ~/gonf-tutorial/guards", func() { Dir(dir, WithMode(0o755)) })
	need := Needs("dir")

	// Task-level guards that travel in the plan: the destination decides.
	Task("linux", "Only on Linux", note("linux"), WhenLinux(), need)
	Task("bsd", "Only on the BSDs", note("bsd"), WhenBSD(), need)
	Task("fedora", "Only on Fedora", note("fedora"), WhenProfile("fedora"), need)
	Task("laptop", "Only on hosts named *laptop*", note("laptop"), WhenHostnameContains("laptop"), need)

	// An opaque predicate is Go code: it runs on the controller only.
	Task("big", "Only when the controller has 4+ CPUs", note("big"),
		When(func(Facts) bool { return cpus() >= 4 }), need)

	// Guards inside a body wrap only some resources.
	Task("mixed", "Body-level guards", func() {
		WhenHostname(List("vm", "laptop"), func() {
			File(dir+"/hostname-match", WithContent("vm or laptop\n"), WithMode(0o644))
		})
		WhenPathExists("/etc/debian_version", func() {
			File(dir+"/debian-family", WithContent("yes\n"), WithMode(0o644))
		})
	}, need)

	Aggregate("everything", "Every guarded task", "^(linux|bsd|fedora|laptop|big|mixed)$")
	cli.Main()
}

// cpus counts the controller's CPUs.
func cpus() int {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return 1
	}
	n := 0
	for _, line := range splitLines(string(b)) {
		if len(line) >= 9 && line[:9] == "processor" {
			n++
		}
	}
	return n
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}
```

(The `cpus` helper at the end of the file counts the `processor` lines in
`/proc/cpuinfo`.)

## Excluding an OS

The additional recipe at `examples/ch09-not-os/main.go` shows the positive list for every managed OS except macOS.
Beside `unix`, `not-mac` expresses the same policy with `WhenNotOS("darwin")`.
Multiple names exclude the whole list: `WhenNotOS("darwin", "linux")`
matches the BSDs. Other task guards still add with AND, so combining this
with `WhenProfile("lodge")` also requires that destination profile.

Both forms stay listed and recordable on a macOS controller. The destination
checks its own GOOS, rather than inheriting the controller's answer. Empty
lists, empty names and unknown names are declaration errors. A negated
predicate also refuses an absent or unsupported destination GOOS fact.
Only the negated form needs schema 31; positive guards keep their existing
floor.

```go
// Command gonf leaves Gonfy's macOS Git settings alone (chapter 9).
package main

import (
	//lint:ignore ST1001 recipes use the unqualified gonf DSL.
	. "git.buetow.org/gonf/api"
	"git.buetow.org/gonf/cli"
)

func main() {
	note := func(name string) func() {
		return func() {
			File(DestHome("gonfy-"+name), WithContent("Gonfy's portable settings\n"), WithMode(0o644))
		}
	}
	// The positive spelling remains valid.
	Task("unix", "All managed OSes except macOS", note("unix"),
		WhenOS("linux", "freebsd", "openbsd", "netbsd"))
	// The exclusion spelling records the destination's decision too.
	Task("not-mac", "Gonfy's portable settings except macOS", note("not-mac"),
		WhenNotOS("darwin"))
	cli.Main()
}
```

```text
$ go build -p 1 -o /tmp/gonf-ch09-not-os ./docs/tutorial/examples/ch09-not-os
$ /tmp/gonf-ch09-not-os -list
not-mac	Gonfy's portable settings except macOS
unix	All managed OSes except macOS
$ /tmp/gonf-ch09-not-os plan -redacted not-mac
{"op":"plan_preview","version":31,"id":"plan"}
{"op":"when_begin","id":"when.not-mac","all":[{"fact":"goos","eq":"darwin","not":true}]}
{"op":"file","id":"File[${HOME}/gonfy-not-mac]","path":"${HOME}/gonfy-not-mac","mode":"0644","content_b64":"R29uZnkncyBwb3J0YWJsZSBzZXR0aW5ncwo=","has_content":true}
{"op":"when_end"}
wrote redacted preview to stdout (4 ops, 0 secret-bearing; not a plan, cannot be applied)
```

## -list knows the guards

> 🦫 **Gonfy says:** `-list` tells you which chores would be skipped on this lodge, and why.

```text
$ hostname
vm
$ ./gonf -list
big	Only when the controller has 4+ CPUs
bsd	Only on the BSDs [destination-guarded: goos=freebsd|openbsd|netbsd]
dir	Create ~/gonf-tutorial/guards
everything	Every guarded task
fedora	Only on Fedora [destination-guarded: profile=fedora]
laptop	Only on hosts named *laptop* [destination-guarded: hostname_contains=laptop]
linux	Only on Linux
mixed	Body-level guards
```

Tasks whose guard does not hold on this machine are marked
`[destination-guarded: ...]`. They are still listed, because another
destination may match.

## Run everything

```text
$ ./gonf everything
2026/09/26 08:23:15 created directory /home/paul/gonf-tutorial/guards
2026/09/26 08:23:15 updated /home/paul/gonf-tutorial/guards/big
2026/09/26 08:23:15 updated /home/paul/gonf-tutorial/guards/linux
2026/09/26 08:23:15 updated /home/paul/gonf-tutorial/guards/hostname-match
2026/09/26 08:23:15 updated /home/paul/gonf-tutorial/guards/debian-family
summary: 0 ok, 5 changed, 0 skipped, 0 would-change
$ ls /home/paul/gonf-tutorial/guards
big
debian-family
hostname-match
linux
```

`bsd`, `fedora` and `laptop` were skipped: this is a Linux host named `vm`
with profile `ubuntu`. `big` ran because the controller has at least four
CPUs. Both body-level guards matched (`vm` is in the host list, and
`/etc/debian_version` exists).

Override the profile, or name a guarded task directly. A task you name is
recorded with its guard, and this host still checks it: `bsd` writes
nothing here, and only the `dir` task it needs is reported (`1 ok`).

```text
$ ./gonf -profile fedora fedora
2026/09/26 08:23:15 updated /home/paul/gonf-tutorial/guards/fedora
summary: 1 ok, 1 changed, 0 skipped, 0 would-change
$ ./gonf bsd
summary: 1 ok, 0 changed, 0 skipped, 0 would-change
```

## What the plan carries

> 🦫 **Gonfy says:** The guards that travel ride inside the plan, so every lodge can decide for itself.

A guard such as `WhenBSD()` is plain data (a fact name and the values it
may have), so gonf can write it into the plan. The reference calls these
*serializable* guards. Each travels as a `when_begin` / `when_end` block
around the ops it guards, and the destination evaluates it while applying.
An opaque `When(func)` is Go code, which cannot be written into a plan: it
ran on the controller, and `big` appears in the plan with no guard at all.

```text
$ ./gonf plan -redacted bsd big mixed
{"op":"plan_preview","version":21,"id":"plan"}
{"op":"dir","id":"Directory[${HOME}/gonf-tutorial/guards]","path":"${HOME}/gonf-tutorial/guards","mode":"0755"}
{"op":"when_begin","id":"when.bsd","all":[{"fact":"goos","in":["freebsd","openbsd","netbsd"]}]}
{"op":"file","id":"File[${HOME}/gonf-tutorial/guards/bsd]","path":"${HOME}/gonf-tutorial/guards/bsd","mode":"0644","content_b64":"R29uZnkgd2FzIGhlcmU6IGJzZAo=","has_content":true}
{"op":"when_end"}
{"op":"file","id":"File[${HOME}/gonf-tutorial/guards/big]","path":"${HOME}/gonf-tutorial/guards/big","mode":"0644","content_b64":"R29uZnkgd2FzIGhlcmU6IGJpZwo=","has_content":true}
{"op":"when_begin","id":"when.hostname:vm","all":[{"fact":"hostname_contains","eq":"vm"}]}
{"op":"file","id":"File[${HOME}/gonf-tutorial/guards/hostname-match]","path":"${HOME}/gonf-tutorial/guards/hostname-match","mode":"0644","content_b64":"dm0gb3IgbGFwdG9wCg==","has_content":true}
{"op":"when_end"}
{"op":"when_begin","id":"when.hostname:laptop","all":[{"fact":"hostname_contains","eq":"laptop"}]}
{"op":"file","id":"File[${HOME}/gonf-tutorial/guards/hostname-match]","path":"${HOME}/gonf-tutorial/guards/hostname-match","mode":"0644","content_b64":"dm0gb3IgbGFwdG9wCg==","has_content":true}
{"op":"when_end"}
{"op":"when_begin","id":"when.path_exists:/etc/debian_version","all":[{"path_exists":"/etc/debian_version"}]}
{"op":"file","id":"File[${HOME}/gonf-tutorial/guards/debian-family]","path":"${HOME}/gonf-tutorial/guards/debian-family","mode":"0644","content_b64":"eWVzCg==","has_content":true}
{"op":"when_end"}
wrote redacted preview to stdout (15 ops, 0 secret-bearing; not a plan, cannot be applied)
```

![Serializable guards decided on the destination versus opaque guards decided on the controller](img/ch09-1.svg)

This matters as soon as you push (chapter 12): gonf refuses to push a task
whose only guard is opaque, because the remote machine could not evaluate
it. Prefer the serializable guards, and keep `When(func)` for checks that
really are about the controller.

| Guard | Where you write it | Scope |
|-------|--------------------|-------|
| `WhenLinux()`, `WhenDarwin()`, `WhenFreeBSD()`, `WhenOpenBSD()`, `WhenNetBSD()`, `WhenBSD()`, `WhenOS(...)`, `WhenNotOS(...)` | task option | whole task |
| `WhenProfile("fedora", "rocky")` | task option | whole task |
| `WhenHostnameContains("web")`, `WhenHostnameIn("f0", "f1")` | task option | whole task |
| `WhenHostname(List(...), func() {...})` | task body | the resources inside |
| `WhenPathExists(path, func() {...})` | task body | the resources inside |
| `When(func(Facts) bool)` | task option | whole task, controller only |

For a single file or directory, the option `IfExists` is shorter than
`WhenPathExists` ([chapter 3](03-files.md#installing-a-script)).

Every task-level guard can also come from a `WhenX` companion method
(chapter 8). The helpers `ProfileIs(...)`, `And(...)` and `Or(...)` build
predicates for `When`, so they are controller-only too.

The hostname guards match when the host name *contains* the fragment,
ignoring case. They refuse an empty fragment: `WhenHostnameIn("f0", "")`,
or `WhenHostname(host, ...)` with a variable that was never set, is a
declaration error (chapter 15) instead of a guard that matches every host.

Reference: [Task options](../reference.md#task-options),
[Where guards are evaluated](../reference.md#where-guards-are-evaluated),
[Facts](../reference.md#facts),
[Body-level guards and helpers](../reference.md#body-level-guards-and-helpers).

---

← [8. Organizing tasks](08-organizing-tasks.md) · [Contents](README.md) · Next: [10. Privilege](10-privilege.md) →
