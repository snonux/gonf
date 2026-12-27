# gonf quick reference

<img src="../assets/logo-light.svg" alt="Gonfy, the gonf beaver" width="96" align="right">

Gonfy's cheat sheet: every user-facing feature in one place, current as of
gonf v0.28.2 (plan schema 33). Background, rationale and history live in
[design/](design/README.md).
New to gonf? Start with the [tutorial](tutorial/README.md). Its
[DSL shortcuts](tutorial/README.md#shortcuts-beside-the-original-recipes)
index links runnable examples of the newer helpers and policy options.

## Concepts

| Term | Meaning |
|------|---------|
| recipe | Your task code: a Go module that registers tasks. `go build` turns it into your own `gonf` program, whose `main` ends with `cli.Main()`. |
| task | A named function whose body declares resources. Options on the task say where and as whom it applies. |
| controller | The host running your `gonf`. Task bodies, secrets and opaque predicates run here. |
| destination | The host that applies the plan. Serializable guards, templates and `${HOME}` resolve here. |
| plan | Versioned JSONL of resource ops, plus a blob store for large files and synced trees. |
| apply | Interpreting a plan. There is one engine: local runs, `gonf apply`, push, cluster and fleet all go through it. |

```text
gonf <task>...                 record -> apply locally (temp plan dir, removed afterwards)
gonf plan -o dir <task>...     record -> dir/plan.jsonl + dir/blobs/ (or dir/plan.age)
gonf apply dir/plan.jsonl      decode -> apply, on any host with gonf
gonf push user@host <task>...  record in memory -> ssh -> gonf apply -
```

Recording runs task bodies once and emits ops. Go control flow in a body
(`if hostname == ...`) runs on the controller and never reaches the plan; use
the `When*` helpers for anything the destination must decide.

> 🦫 **Gonfy's rule of thumb:** the controller is the riverbank where the
> sticks are gathered (task bodies, sources, secrets); the destination is
> the lodge where they are put in place (guards, templates, `${HOME}`).

## Minimal recipe

```go
package main

import (
    . "git.buetow.org/gonf/api"
    "git.buetow.org/gonf/cli"
)

func main() {
    Task("hello", "Write ~/.hello", func() {
        File(Home(".hello"), WithContent("Hi from Gonfy!\n"), WithMode(0o644))
    })
    Task("motd", "Install /etc/motd", func() {
        File("/etc/motd", WithContent("welcome\n"), WithMode(0o644))
    }, Privileged()) // gonf -privilege=sudo motd
    cli.Main()
}
```

`api` re-exports every resource option (`resource/options`), the inventory
(package `inventory`), `Refuse` and `Dependency`, so one dot import is the
intended style. The older `api/options` package still re-exports the options
for qualified use; do not dot-import it next to `api` (Go rejects the
duplicate names).

## Tasks

> 🦫 **Gonfy says:** A task is one chore on my list. The options on it say where the chore applies and whether I need the ladder.

### Registering

| API | Effect |
|-----|--------|
| `Task(name, desc, fn, opts...)` | Register a task. A `nil` option is a declaration error and the task is not registered. |
| `RegisterMethods(v, opts...)` | Register every exported method of struct `v` as a task. |
| `RegisterGroup(items []any, opts ...RegisterOption)` | Call `RegisterMethods` for each item in order with shared options. |
| `Aggregate(name, desc, regex)` | Task that records every activated task matching `regex`, sorted by name. |
| `AggregateTasks(name, desc, members...)` | Task that records the listed tasks in the listed order. |
| `Alias(name, desc, target)` | Second public name for `target`. Empty `desc` lists as `alias of <target>`. |
| `Run(names...)` / `RunContext(ctx, names...)` | Record and apply, same as `gonf <task>`. Inside a body, appends the other task's ops to the current plan. |
| `Tasks()`, `Matching(regex)` | List activated tasks sorted by name (`TaskInfo`: `Name`, `Description`, `AliasOf`, `DestinationGuard`), or names matching a regex. |

### Task options

| Option | Meaning |
|--------|---------|
| `WhenLinux()`, `WhenDarwin()`, `WhenFreeBSD()`, `WhenOpenBSD()`, `WhenNetBSD()` | Destination guard: `goos` is that OS. |
| `WhenBSD()` | Destination guard: `goos` is `freebsd`, `openbsd` or `netbsd`. |
| `WhenOS(goos...)` | Destination guard: `goos` is one of the names, e.g. `WhenOS("linux", "darwin")`. Names other than `linux`, `darwin`, `freebsd`, `openbsd`, `netbsd`, or none at all, are a declaration error. |
| `WhenNotOS(goos...)` | Destination guard: `goos` is none of the names, e.g. `WhenNotOS("darwin")`. Uses the same supported names and declaration-error checks as `WhenOS`; adds to other guards with AND. Travels as a negated GOOS predicate (schema 31), stays listed on every controller OS. |
| `WhenProfile(p...)` | Destination guard: `Facts.Profile` is one of `p`. `WhenProfile()` with no profile never matches, and naming such a task fails the record. |
| `WhenHostnameContains(s)` | Destination guard: hostname contains `s` (case insensitive). An empty or whitespace-only `s` is a declaration error, never a match-all guard. |
| `WhenHostnameIn(hosts...)` | Destination guard: hostname contains any of `hosts` (case insensitive; `Eq` for one, `In` for several). No hosts, or an empty or whitespace-only entry (such as an unset config value), is a declaration error, never a match-all guard. |
| `When(func(Facts) bool)` | Opaque predicate, evaluated on the controller only. Cannot travel in a plan. |
| `Privileged()` | Ops from this task apply as root (see [Privilege](#privilege)). |
| `Unprivileged()` | Clears `Privileged()`: the opt-out for one method of a `RequiresRoot` struct. |
| `Operational()` | Explicit action (cert request, one-shot, diagnostic). Never joins a pattern `Aggregate`. |
| `WithTaskCluster(name)` | Bind the task to a cluster for `ClusterHosts` / `ForHosts` / `EachHost`. |
| `Needs(tasks...)` | Record these tasks right before this one (see [Needs](#needs)). |

`WhenOS` and `WhenNotOS` snapshot their names when the option is built, so
reusing or changing the caller's slice cannot alter the guard.

An `OptsX` companion adds to the struct defaults (`RequiresRoot`, `Opts()`)
for that method, so `TaskOptions{Needs("script")}` on a `RequiresRoot`
struct stays privileged. Use `Unprivileged()` to opt one method out:
`TaskOptions{Unprivileged()}`. (Before v0.22.0 an `OptsX` replaced the
defaults and an empty list opted out.)

`TaskOptions` is an alias for `[]TaskOption`.

### Where guards are evaluated

Since v0.19.0 serializable guards are always evaluated on the destination.

| Guards on the task | Controller (`-list`, aggregates) | Destination |
|---|---|---|
| none | active | always applies |
| serializable only | active; `-list` adds `[destination-guarded: <guard>]` when it does not hold here | `when_begin` decides |
| opaque only | active only if the predicate holds here | nothing travels; push, cluster and fleet refuse the plan |
| mixed | active only if the opaque part holds here | the serializable part decides |

A local run (`gonf <task>`, `Run`) resolves an aggregate member's serializable
guard against this host at record time and skips members that do not match.
`gonf plan` and every push record those members inside their `when_begin`.

To replace an opaque predicate on a pushed task, use a serializable guard or
move the check into the body as `OnlyIf`/`Unless` on a `Command`.

> 🦫 **Gonfy asks:** who decides? A serializable guard travels in the plan
> and the lodge decides; an opaque `When(func...)` is decided on the
> riverbank and never leaves it.

### RegisterMethods

```go
package home

type HomeTasks struct{}

func (HomeTasks) DescHelix() string      { return "Install helix" }
func (HomeTasks) Helix()                 { Package("helix") }
func (HomeTasks) OptsHelix() TaskOptions { return TaskOptions{Privileged()} }
func (HomeTasks) WhenHelix() TaskOption  { return WhenLinux() } // serializable

RegisterMethods(home.HomeTasks{}) // registers home_helix
```

| Companion / option | Meaning |
|--------------------|---------|
| `DescFoo() string` | Description for `-list`. Or let `gonf-desc` write it from the doc comment (below). |
| `OptsFoo() TaskOptions` | Per-method options, added after the struct default. `Unprivileged()` opts out of its `Privileged()`. |
| `WhenFoo() TaskOption` | Per-method guard such as `WhenLinux()`. A serializable guard travels in the plan, so the task still pushes. |
| `WhenFoo(Facts) bool` | Per-method opaque filter, controller only: push, cluster and fleet refuse the task. |
| `Opts() TaskOptions` | Struct-level default options. A method named `Opts` is never a task. |
| embedded `StructOption` | Same as `Opts()`, declared by embedding. `RequiresRoot` ships with gonf (`type T struct{ RequiresRoot }`). A custom marker may implement `StructTaskOptions` with a value or a pointer receiver; every embedded marker counts. A struct that declares its own `StructTaskOptions` overrides its markers, as in Go method resolution: only that method's options apply (call a marker from it to keep its options). Order: markers in field order, then `Opts()`, then a struct's own `StructTaskOptions` (or one promoted from an unexported embed); a later option wins, so `Unprivileged()` in `Opts()` overrides a marker's `Privileged()`. |
| `WithPrefix(p)` | Prefix for every task name, replacing the default below. `WithPrefix("")` registers bare method names. |
| `WithGroupWhen(opts...)` | Options applied to every method, before the struct default. |
| any `TaskOption` | Same as `WithGroupWhen(opt)`: `RegisterMethods(pkg.Pkg{}, WhenProfile("fedora"))`. |
| `WithCluster(name)` | Bind every method to a cluster. |
| `OnCluster(name)` | `WithCluster(name)` plus a destination guard: hostname contains one of the cluster's host names. |

Without `WithPrefix`, the prefix is `DefaultPrefix(v)`: the struct's package
and type name in snake_case, a trailing `Tasks` dropped, a type named like
its package and package `main` omitted. So `freebsd.Unattended` registers
`freebsd_unattended_*`, `home.HomeTasks` registers `home_*` and `main.Backup`
registers `backup_*`. `WireGuard` counts as one word (`rnodes.WireGuard`
registers `rnodes_wireguard_*`). (Under the dot import a type cannot be named `Tasks`
or `Home`: those are api functions.) Pass
`WithPrefix` when several structs share one namespace, such as
`WithPrefix("frontends_")` on `frontends.Web` and `openbsd.Unattended`.

`RegisterGroup(items []any, opts ...RegisterOption)` groups repeated
`RegisterMethods` calls. It accepts the same options from the table above.
Without `WithPrefix`, each item keeps its derived default prefix; with it,
all items share that namespace. Cluster guards, task options, companion
methods and `Needs` resolution work as in separate calls. An empty slice
registers nothing. A nil or invalid item is refused while later items are
still checked; a declaration error prevents recording or applying the tasks.
Name collisions follow the same refusal rules as separate registrations.

`RegisterOnCluster(name, structs...)` is `RegisterMethods(v, OnCluster(name))`
for each struct, each under its own default prefix. A `RegisterOption` or
`TaskOption` in the list applies to all of them; `WithPrefix` is refused
(use `RegisterGroup` or `RegisterMethods` for a shared prefix), and so is a
`nil` item (also a nil struct pointer such as `(*Carp)(nil)`) or a `nil` TaskOption: either
is a declaration error and registers none of the structs:

```go
RegisterOnCluster(cluster.NameFreeBSD,
    freebsd.Carp{}, freebsd.NFS{}, freebsd.Relayd{}, freebsd.Zrepl{})
```

A task that applies to only part of its cluster narrows in its `WhenX`
companion with `WhenHostnameIn(hosts...)` (hostname contains any of them,
`Eq` for one, `In` for several), which adds to the `OnCluster` guard. No
hosts, or an empty or whitespace-only entry (such as an unset config
value), is a declaration error: the task is refused instead of matching
every host.

```go
func (Carp) WhenFailbackCron() TaskOption { return WhenHostnameIn("f0") }
```

Descriptions from doc comments: add one line per recipe package and run
`go generate ./...`:

```go
//go:generate go run git.buetow.org/gonf/cmd/gonf-desc

// StampDir ensures the /var/lib/unattended-upgrade stamp directory.
func (Unattended) StampDir() { EnsureDir("/var/lib/unattended-upgrade", RootPrivate) }
```

`gonf-desc` writes `desc_gen.go` with a `DescX` for every task method that
has a doc comment and no hand-written `DescX`: the first sentence, method
name and final period dropped, first letter upper case ("Ensures the
/var/lib/unattended-upgrade stamp directory"). A hand-written `DescX` wins.
`-o` names the output file relative to the recipe directory. Both
`-o desc_gen.go` and `-o ./desc_gen.go` exclude that file from the input
on each run, so generated companions never count as hand-written ones.
When no method needs a generated description, `gonf-desc` removes the
output file. `gonf-desc -check` leaves files untouched and exits 1 for
stale output, including an empty file that generation would remove.

The generated file has no build constraint line, so it builds wherever its
name lets it: `desc_gen.go` on every platform, `-o desc_linux.go` on linux
(and android). `gonf-desc` refuses a documented task method whose receiver
type is missing on one of those platforms, with or without cgo, because it
is declared only in files that do not build there: a GOOS/GOARCH name
suffix (`s_linux.go`, `s_arm64.go`), a `//go:build` or `// +build` line, or
`import "C"`. It lists every refused method and where its type is missing;
write that `DescX` by hand next to the type. Accepted: a type declared in
complementary files (`s_linux.go` plus a `//go:build !linux` file, or a
`cgo`/`!cgo` pair), and a linux-only package generated with
`-o desc_linux.go`. Each platform's default architecture levels
(`amd64.v1`, `arm64.v8.0`, ...) and experiments (`goexperiment.regabiargs`
only where the register ABI is on, `goexperiment.dwarf5` not on darwin,
`GOEXPERIMENT` applied) count as set; higher levels count as custom tags. A file that needs custom `-tags` (`integration`, `ignore`)
gets no generated `DescX`, but a hand-written one there still wins.
`_x.go` and `.x.go` are not read.

A companion with the wrong signature is a declaration error and that method
is not registered. So is a `nil` TaskOption returned by an `OptsX`
companion. A `nil` returned by `Opts()`, a `StructOption` marker or a
struct's own `StructTaskOptions`, or a nil marker (`struct{ *RequiresRoot }`,
`struct{ StructOption }` left unset, or a nil pointer deeper in the
embedded chain the marker's method is promoted through, as in
`struct{ Base }` with `type Base struct{ *RequiresRoot }`), registers
nothing of the struct; so does a `nil` option passed to `RegisterMethods`
(a `RegisterOption`, a `TaskOption` or one inside `WithGroupWhen`), since
it may stand for a guard such as `OnCluster`. A nil option error gives
its position (`RegisterMethods: option 2 is a nil TaskOption`); a nil
companion result or nil marker error names the struct type
(`RegisterMethods(pkg.Type): OptsPing returned a nil TaskOption (option
2)`, `RegisterMethods(pkg.Type): marker RequiresRoot is nil`). A nil
pointer to a marker whose `StructTaskOptions` has a pointer receiver is
called, not refused (a nil receiver is legal Go); if that call panics
with a nil pointer dereference (probably of its nil receiver), it is a
nil-marker error, and any other panic propagates unchanged. Likewise a
companion called during registration (`Opts`, `OptsX`, `WhenX()`,
`DescX`) promoted through a nil embedded pointer or interface is a
declaration error (`RegisterMethods(pkg.Type): Opts is promoted through
the nil embedded field Base`): `Opts` registers nothing of the struct,
the others skip that task. A task method or `WhenX(Facts)` predicate runs
later, so it is refused this way only when the struct is passed by value
and the nil embed is held in the copy itself (directly, in a by-value
embedded struct, or in an embedded interface's value), except a nil
pointer whose type declares that method on a pointer receiver, which is
called like a nil-safe companion. Only a non-nil pointer, embedded
directly or held in an interface, makes what is behind it shared: a nil
embed there, or any embed of a struct passed by pointer
(`RegisterMethods(&l)`), may still be set after registering. Name methods
for the action (`Unattended.Script`, not
`Unattended.UnattendedScript`).

`OnCluster` replaces the `WhenHostname(ClusterHosts(), func() { ... })`
wrapper in every body:

```go
RegisterMethods(Unattended{}, WithPrefix("freebsd_"), OnCluster("freebsd"))
```

- Same match as the wrapper: case-insensitive substring, any member.
- Recorded as one task-level `when_begin` (`hostname_contains`, `In` over
  the members, `Eq` for one host), not one fragment per host. The body runs
  once; `ForHosts`/`EachHost` fragments nest inside it.
- Off-cluster, `-list` shows `[destination-guarded: hostname_contains=f0|f1]`
  and a local run's pattern aggregate skips the task.
- The cluster must be registered before `RegisterMethods`. An unknown
  cluster, or a `WithCluster` naming another one, is a declaration error
  and registers nothing.

### Aggregates and aliases

`AggregatePrefix("freebsd")` is `Aggregate("freebsd", "Run all freebsd_*
tasks", "^freebsd_")`; a second argument replaces the description.

- Within one aggregate tree (the aggregate, nested aggregates and aliases
  they list) a task is recorded once, at its first position. A plain task
  body calling `Run("inner")` starts a new tree.
- A member still being recorded is a cycle and fails the record.
- `Aggregate` never picks up itself, an `Operational()` task, an alias of
  one, or an `AggregateTasks` containing one at any depth. `-verbose` names
  what it dropped. Bodies are not inspected: a plain task that calls
  `Run("op")` records `op` wherever it is recorded.
- `AggregateTasks` fails the record on an unknown member. An empty list, an
  empty or duplicate member, or the aggregate listing itself is a
  declaration error. Prefer it over a regex when membership is a safety
  decision.
- An alias records exactly the target's ops, guards, privilege and cluster,
  and has no options of its own. The target may be registered later; an
  unknown target or an alias of an alias fails the record.
- Errors carry the chain: `aggregate outer: aggregate inner: ...`.
- A nested `Run` failure fails the enclosing record even if the body handles
  the returned error. Decide optional work before calling `Run`.

### Needs

```go
Task("web", "", web, Needs("pf", "base"))
Run("web")         // pf, base, web
Run("base", "web") // base, pf, web
```

| Rule | Behaviour |
|------|-----------|
| Resolution | Under `RegisterMethods(..., WithPrefix("fe_"))`, `"pf"` tries `fe_pf`, then `pf`. Elsewhere a full name. Aliases resolve to their target. Resolved at record time. |
| Method expressions | `Needs(Unattended.Script, (*T).Method)` names the task `RegisterMethods` gave that method, whatever its prefix: jump-to-definition and rename work, a typo does not compile. A struct registered twice resolves within the dependent's prefix, else the need is ambiguous and fails the record. A method value (`u.Script`) works too, but for a method promoted from an embedded struct it names the embedded type's method: write `Outer.Base` there. |
| Generic structs | `Needs(G[int].Script)` works. Instantiations share one method name, so two registered instantiations resolve like a struct registered twice. Inside a generic method, `G[X].Script` or `g.Script` over the type parameter is a closure: name a concrete instantiation or the task. |
| Order | Needs record before the task, in declaration order, their own needs first. |
| Guards | A need records with its own guards and privilege, outside the task's `when_begin`. |
| Dedupe | Once per `Run(...)` list or aggregate tree; a later explicit name a need already recorded is skipped. A body's own `Run` starts a new scope. |
| Operational | A task that needs `Operational()` work never joins a pattern `Aggregate`. |
| No `Needs` | Plan unchanged. |

An unknown need fails the record. An empty name, a self need or a cycle
(`a -> b -> a`, aliases followed) is a declaration error and the task is not
registered.
A func that does not name an exported method of a struct (a package
function, an unexported method, a function literal or such a closure) is a
declaration error too.

### Facts

```go
type Facts struct {
    Profile  string // fedora | rocky | darwin | os-release ID | "unknown"
    GOOS     string // linux | darwin | freebsd | openbsd | netbsd
    Hostname string
}
```

`DetectFacts()` fills them, the same way on the controller and on the
destination at apply. Profile: `darwin` on macOS; else `rocky` when the
hostname contains "rocky"; else from `/etc/os-release` `ID` (`fedora`;
`rocky`, `centos`, `rhel`, `almalinux` map to `rocky`; any other ID
verbatim); `unknown` without one (the BSDs). Override with
`-profile` or `SetProfileOverride`. `-profile` is not forwarded to pushed
destinations.

Predicate helpers for `When`: `ProfileIs(p...)`, `And(...)`, `Or(...)`.

## Body-level guards and helpers

> 🦫 **Gonfy says:** Inside a chore I can still pick which sticks go where: these guards wrap just part of a body.

| API | Plan form | Direct (non-recording) form |
|-----|-----------|-----------------------------|
| `WhenPathExists(path, fn)` | `when_begin{path_exists}` around `fn` | probes the local filesystem now |
| `WhenHostname(s \| List(...), fn)` | `when_begin{hostname_contains}` around `fn`; a list gives one block per entry. An empty or whitespace-only entry is a declaration error, never a match-all guard: the whole call then records and runs nothing | runs `fn` when the local hostname contains `s` (case insensitive) |
| `EnsureDir(path, opts...)` | `ensure_dir`: destination creates it only if missing | `Dir` only when the path is not already a directory |
| `EnsureFile(path, opts...)` | `ensure_file`: creates an empty regular file if missing; keeps existing bytes, converges explicit mode/owner/group | same |
| `LinkIfExists(path, target)` | `link_if_exists` checks from the link's directory on the destination, preserving `..` in both paths | same check at declaration, `Link` if present, `NoLink` if missing, declaration error on other failures |
| `SymlinkMap(parent, name, target, ...)` | one `link_if_exists` per pair, preserving `..` in parent and name | one `LinkIfExists` per pair, relative to each link's directory |
| `InstallFile(dst, src, opts...)` | `File(dst, WithSource(src))`, default mode `0640` | same |
| `Script(path, src, opts...)` | `File(path, WithSource(src), WithMode(0o755), WithParents, WithSyntaxCheck)`: an executable whose syntax is checked first (see [File](#file)) | same |
| `SyncDir(dst, glob, opts...)` | `Dir(dst, WithSourceGlob(glob))`, dir `0700`, files `0640` | same |
| `GitGlobal(k, v, ...)` | one `git config --global` `Command` per pair | same |

Later options override the helper defaults. `SyncDir` installs each match by
basename only; no subdirectory tree.

Recorded `WhenHostname` and `WhenPathExists` fragments can declare the same
resource ID. Each declaration keeps its own file or directory snapshot,
including any filtering by `WithExclude`. A skipped fragment cannot replace
the bytes another fragment installs.

Direct apply (no recording) needs resource IDs to be unique across every
`WhenHostname`/`WhenPathExists` fragment that matches the host; a collision
is a declaration error naming both conditions.

Other helpers:

| API | Meaning |
|-----|---------|
| `Home(elem...)` | `$HOME/elem...` of the controller, where gonf runs. For sources. |
| `DestHome(elem...)` | `${HOME}/elem...`, expanded on the destination at apply. For targets. An element escaping the home (`..`) is a declaration error. |
| `Expand(p)` | Expand a leading `~` (controller home, like `Home`). |
| `List(a, b, ...)` | `[]string` for multi-path resources, `Command` args and key/value lists. |
| `${HOME}` in a path | Expanded on the destination at apply. Any other `${...}` is an apply error. |
| `EachKV(list, fn)` | Call `fn(k, v)` per pair. Odd length is a declaration error and calls nothing. |
| `ParseKV(list)` | Same, returning `[][2]string, error`. |
| `RenderTemplate(path, data)` | Render a template on the controller (see [Templates](#templates)). |
| `Refuse(kind, id, err)` | Report `err` as the declaration error of a resource `kind[id]` you could not build (a failed render, bad input) and get back an unregistered `Resource`, so the record fails instead of declaring empty content. |

The rule: `Home` = where gonf runs (sources), `DestHome` = where the
plan applies (targets). `Home` records the controller's home literally, so a
push from `/home/paul` to a Mac would write into `/home/paul` there.

`${HOME}` expands in every destination path: the path of every file, dir,
link, sync and ensure op, `WithSymlink`/`WithHardlink` targets,
`LinkIfExists`/`SymlinkMap` targets, `WithDir` and `Creates` of a `Command`,
`WhenPathExists`, and `ConfigSet` member paths, `WithChroot` and
`WithStagingDir` (schema 26, declared only by such a set; older binaries
refuse it). Expansion cleans the home value and avoids a double slash when
the home is `/` or ends in `/`. A program or argument that starts with
`${HOME}` is expanded too, in a `Command`, its guards, a `Require` and every
validator (schema 33): `Command("git", List("-C", DestHome("notes"), "pull"))`.
Anywhere else in an argument (`--out=${HOME}/x`, a script after `sh -c`) and
in file content it stays as written. It is the applying process's `$HOME`, else its
user database entry; an empty or relative home fails the apply. In an elevated
chunk (sudo/doas) that is whatever home the elevation tool leaves, usually
root's, so keep `DestHome` targets in unprivileged tasks. Controller-side
sources (`WithSource`, `WithSourceGlob`, `WithSourceBase`,
`InstallFile`/`SyncDir` sources) and `WithHome` refuse the token as a
declaration error.

### Controller source checks

These checks run immediately on the controller, even during plan recording.
They expand `~` and `${HOME}` using the controller's home, accept symlinks to
the required type and emit no destination guards or resources. Use the inert
result to skip declarations depending on a refused source; later declarations
can still be checked, but the declaration error refuses recording or apply.

| Helper | Contract |
|--------|----------|
| `OptionalControllerDir(path, purpose string) bool` | True for a readable directory. A missing directory returns false without error; unreadable directories, wrong types and other I/O errors report a declaration error naming purpose and path and return false. |
| `RequireControllerFile(path, purpose, hint string) string` | Returns the expanded path of a readable regular file. Missing, unreadable or wrong-type sources report a declaration error naming purpose, path and hint and return an empty string. Reads the file to check readability; an empty file is valid. |
| Arguments | Path and purpose must be non-empty; a required file also needs a non-empty hint. |
| Lifetime | Checks observe the source now. Source packaging reads it again; a later change or disappearance can still fail packaging. |

```go
if OptionalControllerDir(Home("git", "gonfy-postcards"), "Gonfy's postcards") {
    Dir(DestHome("postcards"), WithSource(Home("git", "gonfy-postcards")))
}
source := RequireControllerFile(Home("git", "lodge", "banner.txt"),
    "Gonfy's banner", "Restore the lodge checkout")
if source != "" {
    File(DestHome("banner.txt"), WithSource(source))
}
```

`WhenPathExists` checks the destination during recorded apply instead. Use
it for a destination condition, and these helpers for assets needed on the
controller to build a plan. Underlying I/O causes remain available through
`errors.Is`/`errors.As` on the recording or apply error.

## Resources

> 🦫 **Gonfy says:** Every resource is one stick in the lodge, described as it should end up, not as a step to take.

Constructors return a `Resource` (pass it to `DependsOn`/`OnChange`).
Constructors with a `Path` type parameter accept a `string` or `List(...)`;
`Files`, `Dirs`, `Links`, `Services`, `Timers` take a `[]string`,
`Packages` takes names (`Packages("git", "tmux")`). Options are typed per
resource family, so an unsupported option is a compile error. An invalid combination is a declaration error and the
resource is not registered.

### Shared options

| Option | Applies to | Meaning |
|--------|------------|---------|
| `DependsOn(res...)` | all | Apply after these. A `Multi` expands to its members. |
| `IsAbsent`, `No*` constructors | File, Dir, Link, Package, Service, Timer, SystemdTimer, Cron, LoginClass | Ensure it is gone. |
| `IfExists` | File, Dir and every wrapper taking their options except `EnsureDir` | Manage the path only when it is there: report it skipped instead of creating it. The destination decides when the op applies, so a path created earlier in the same apply counts. Schema 33. |
| `WithSensitive` | File, Dir/SyncDir, ConfigSet and `ConfigFile`, Command (needs `WithName`), Require, Package, Cron, SystemdTimer | Mark the op as secret-bearing (see [Secrets](#secrets)). Other kinds refuse it at compile time. |
| `OnChange(res...)` | Command, Require, Service, Timer, DaemonReload | Change gate plus ordering (see [Change gates](#change-gates)). |
| `WatchChanges(ids...)` | same | Gate on resource IDs, no ordering. |
| `Perm(mode, owner)` | File, Dir and every wrapper taking their options (`EnsureFile`, `InstallFile`, `SecretFile`, `EnsureDir`, `SyncDir`, `ConfigFile`) | `WithMode` + `WithOwner` + `WithGroup` in one: `owner` is `"user:group"`, `"user"` or `":group"`. Records the exact same plan. A malformed owner is a declaration error. |
| `Root` | owner spec for `Perm` and `WithOwner` | root and the destination's root group (root on Linux, wheel on the BSDs and macOS). Recorded as group `0`, so the destination picks the name, never the controller. |
| `RootOwned`, `RootExec`, `RootPrivate` | same as `Perm` | `Perm(0o644, Root)` / `Perm(0o755, Root)` / `Perm(0o600, Root)` on a file; on a directory `RootOwned` and `RootExec` are `0o755`, `RootPrivate` is `0o700`. Record exactly the `Perm` plan. |

Parent directories are ordered for you. A resource creating something
inside a directory the same plan creates (`Dir`, `SyncDir`, `EnsureDir`)
applies after it, as if it had `DependsOn` on it:

```go
EnsureDir("/usr/local/sbin", WithMode(0o755))
InstallFile("/usr/local/sbin/x", src, WithMode(0o755)) // no DependsOn needed
```

- Only the nearest declared ancestor counts; nested dirs chain.
- Paths compare as written (cleaned, symlinks not resolved). A `Link` is
  never a parent.
- Absent resources get no edge. A present resource inside an absent
  directory is a conflict gonf neither orders nor refuses.
- Nothing moves across a `when_*` block or a recorded privilege chunk;
  `api.Apply` orders across its own chunks.
- An inferred edge that would close a cycle with your `DependsOn` is
  dropped. An explicit `DependsOn` next to it is harmless.
- Done at apply time, so plan files do not change. An older destination
  gonf applies in declared order.

SELinux labels are kept in order for you. On a host with SELinux, gonf gives
every file, directory and symlink it creates or replaces the label the policy
names for that path, with `restorecon`, right after the op and so before the
next one uses it. A type the policy calls customizable (`container_file_t`) is
left alone, and so are paths gonf did not write and drift on unchanged files.
A path without a rule of its own needs one first (`semanage fcontext`). When
`restorecon` fails, the apply warns once and goes on.

Option families: each constructor takes its own option type, `FileOption`,
`DirOption`, `LinkOption`, `PackageOption`, `ServiceOption`, `TimerOption`,
`SystemdTimerOption`, `DaemonReloadOption`, `CronOption`, `CommandOption`,
`RequireOption`, `LocalUserOption` (`User`) or `ConfigSetOption`. One option value can belong
to several families (`WithMode` is a `FileOption` and a `DirOption`), which
is what the "Applies to" columns list. Store options in a slice of the
family type (`[]FileOption{WithMode(0o600)}`). The small `*able` interfaces
(`Moded`, `UserService`, ...) are the setters a resource implements; a
recipe does not need them.

`options.Option` (`func(any)`) is the untyped legacy form. Convert a stored
`[]options.Option` with `ToFileOptions`, `ToDirOptions`, `ToLinkOptions`,
`ToPackageOptions`, `ToServiceOptions`, `ToTimerOptions`,
`ToSystemdTimerOptions`, `ToDaemonReloadOptions`, `ToCronOptions`,
`ToCommandOptions` or `ToLocalUserOptions`; the adapter cannot check the
family, so a misfit option is a declaration error when it is applied.

### File

```go
File("/etc/motd", WithContent("hello\n"), WithMode(0o644))
File("/etc/app.conf", WithSource("assets/app.conf.tmpl"), WithTemplateData(cfg))
File("/etc/lines.conf", WithLines("a=1", "b=2"), WithoutLines("stale"))
File("/root/.profile", WithKeyedLine("export PKG_PATH=", `export PKG_PATH="https://repo/"`),
    Perm(0o644, Root))
File("/etc/hosts", WithBlock("fleet", "10.0.0.1 a", "10.0.0.2 b"), Perm(0o644, Root))
File("/etc/httpd.conf", WithContent(conf), WithValidation("httpd", List("-n", "-f", CandidatePath)))
NoFile("/tmp/old.txt")
```

| Option | Meaning |
|--------|---------|
| `WithContent(s)` | Inline content. |
| `WithContentFrom(s, err)` | `WithContent` for a render that can fail: `WithContentFrom(render(data))`. A non-nil `err` refuses the file (declaration error). |
| `WithSource(path)` | Copy a controller file. A `.tmpl` suffix renders it on the destination. |
| `WithTemplate` | Force template rendering without a `.tmpl` suffix. |
| `WithTemplateData(v)` | JSON-compatible data for the destination template; implies rendering. |
| `WithLines(l...)` / `WithoutLines(l...)` | Ensure / remove exact lines. `WithLine`/`WithoutLine` are singular forms. |
| `WithKeyedLine(key, line)` | Own the line starting with `key` (below). |
| `WithShellVar(key, value)` | `WithKeyedLine(key+"=", key+"=\"value\"")` for rc.conf-style files, with `\ " $` and backquote escaped in the value. `key` must be a shell name (dots allowed, for loader.conf). An existing value that goes on in the next line is refused at apply; write it as one line first. |
| `WithShellVars(k, v, ...)` | Ordered alternating keys and values, each handled by `WithShellVar`. Snapshots input for reuse. Empty input does nothing; odd input, invalid keys and conflicting assignments refuse the declaration. |
| `WithKeyedRow(row)` | Own the row of a table that has the same first column (below). |
| `WithBlock(name, lines...)` | Own the lines between `# BEGIN GONF <name>` and `# END GONF <name>` (below). |
| `WithValidation(bin, args)` | Validate a candidate before publishing (below). |
| `WithLiveValidation(bin, args)` | Check the real configuration with the file in place, and undo only this operation's change when it fails (below). |
| `WithSyntaxCheck` | Let the interpreter of the script's `#!` line parse it before it is installed (below). Part of `Script`. |
| `WithParents` | Create missing directories above the file, `0755` and owned by the applying account. Existing ones stay as they are; use `EnsureDir` for another mode or owner. Part of `Script` and `UnitFile`. |
| `WithMode(m)` | Mode. Setuid/setgid/sticky accepted as raw octal or `os.Mode*` flags. Bits above `0o7777` are refused. |
| `WithOwner(u)` / `WithGroup(g)` | Owner name; group name or numeric gid. Only explicitly set ownership is recorded. `WithOwner("u:g")` and `WithOwner(Root)` set both, like `Perm`. |
| `WithName(n)` | ID becomes `File[n]` while still managing the path. Needed for several declarations on one file. |
| `WithParam(v)` | Override `{{.Param}}`. |

Sharp edges:

- Mode defaults to `0640`, applied even when `WithMode` is not given. Line
  edits are the exception: an existing file keeps the mode, owner and group
  that the recipe does not name (schema 33), and only a new one gets `0640`.
- With `WithOwner`/`WithGroup`, a changed file gets its owner and group on
  the temporary file before the rename, so a set-id file never appears
  owned by the applying user. An owner or group that does not resolve
  fails before the content is replaced.
- Line edits cannot combine with `WithContent`, `WithSource`, `EnsureFile`
  or `SecretFile`.
- Edit order: blocks, then `WithoutLines`, then keyed lines and rows, then
  `WithLines`.
- A line passed to a line edit must not contain a line break; pass each line
  on its own.
- Any line edit rewrites the file with its dominant line ending (CRLF only
  if CRLF lines outnumber LF lines). A new file gets `\n`.
- Content up to 512 KiB travels inline (`content_b64`); larger content goes
  to a blob.

Keyed lines:

- The first line starting with `key` (after stripping that line's leading
  spaces and tabs) is replaced in place, unindented. Further matches are
  removed. No match appends `line`.
- `key` is a literal prefix, case-sensitive, no internal whitespace folding.
- Rules checked at declaration: `line` starts with `key` and has no line
  break; `key` does not start with whitespace; no key is a prefix of
  another key on the same File; no `WithLine`/`WithoutLine` starts with a
  key.
- A too-broad key (`"export "`) deletes unrelated lines. Drops log at Warn,
  replacements at Info. Include the delimiter: `"export PKG_PATH="`.
- Two File declarations keying one setting differently fight; keep one owner.

Keyed rows (`WithKeyedRow`, schema 33) are keyed lines for a file that is a
table of whitespace-separated columns, like `/etc/crypttab`:

```go
File("/etc/crypttab", WithKeyedRow("data UUID=4c2f /etc/keys/data luks"))
```

- The key is the whole first column, so a row for `/var/log/auth` never
  touches the one for `/var/log/authlog`. It cannot start with `#`, the first
  column of every comment.
- A row that already has the same columns stays as it is, however they are
  aligned. Otherwise it is replaced in place, repeated rows are removed, and a
  missing one is appended.
- [`Newsyslog`](#rcconf-loaderconf-and-newsyslog) is the shorthand for
  `/etc/newsyslog.conf`.

Managed blocks (`WithBlock`, plan schema 27, declared only by such a plan):

- gonf owns the lines between `# BEGIN GONF <name>` and `# END GONF <name>`
  and replaces them with `lines`. Lines outside the markers are never
  touched, so another tool can keep writing its own entries into the file.
- No markers: the block is appended with its markers (a missing file is
  created holding the block). No `lines`: the markers stay, the region is
  emptied.
- Markers match after trimming surrounding whitespace. A marker twice, only
  one of them, END before BEGIN, or a marker of another declared block
  inside this block's region (nested blocks) fails the apply without
  writing.
- Refused at declaration: an empty name, a name with surrounding whitespace
  or a line break, one name with two line sets, a block line with a line
  break or equal to a marker, a `WithLine`/`WithoutLine` equal to a block or
  marker line, and a keyed-line key that prefixes one.
- The markers are `#` comments; use it only on files that treat them so.
  Removing a block is not modelled: declare it empty, or edit the file.

Validation (`WithValidation`):

- Needs an absolute path (or `DestHome`) and new content: `WithContent`,
  `WithSource` or a line edit (schema 33), whose candidate is the edited file.
  Put `CandidatePath` exactly once in `args`.
- gonf writes a `0600` candidate next to the target, runs the validator
  (argv, no shell, stdin `/dev/null`), and publishes by atomic rename only
  on exit 0. Failure leaves the live file untouched and reports no change,
  so `OnChange` gates do not fire.
- Runs on every non-dry-run reconciliation, including drift repair.
- Bounded by `-cmd-timeout` (default 5m). On timeout the validator and its
  descendants are killed. If gonf cannot signal it (EPERM under sudo/doas),
  it waits.
- Error output: combined stdout/stderr, lines joined by ` | `, first 4 KiB.
  For a sensitive op only the size is reported. Do not use a validator that
  echoes secrets.
- The parent directory must be owned by the applying uid, not
  world-writable, and group-writable only by your private group. Ancestors
  must be owned by root or you; writable ancestors need the sticky bit. No
  symlinks or `..`. On macOS and the BSDs every ancestor must also be
  readable by the applying user.
- Single file only. Use [ConfigSet](#configset) for files that must be
  validated together, and `WithLiveValidation` for one that only makes sense
  with the configuration already on the host.

Live validation (`WithLiveValidation`, schema 33):

```go
dropIn := File("/etc/ssh/sshd_config.d/10-gonf.conf", WithSource(conf), RootOwned,
    WithLiveValidation("sshd", List("-t")))
Service("sshd", WithReload, OnChange(dropIn))
```

- gonf puts the file in place, then runs the check. When it exits non-zero,
  the previous file comes back with its mode and owner (a new one is removed)
  and the apply stops before the reload.
- If an earlier task in this apply changed the same file, that change still
  counts in the summary, even when the later task fails before writing.
  The next apply catches up on any reload the earlier change still needs.
- The live check runs on every apply, even when the file did not change.
  An earlier apply may have been killed before the check. The check must
  only read. A dry run skips it.
- Works with every way to manage a file, `NoFile(path, WithLiveValidation(...))`
  included, but not with `EnsureFile`. `args` cannot hold `CandidatePath`.
- Between the write and the undo the daemon could read the refused file if
  something else reloads it. Use `WithValidation` where a candidate is enough.
- Without root, gonf refuses to change a file of another account this way,
  because it could not give the old one back to its owner.

Syntax check (`WithSyntaxCheck`, schema 33):

- Shells `sh`, `ash`, `bash`, `dash`, `ksh`, `mksh`, `zsh` and `fish` read the
  script with `-n`, Python 3 parses it with `ast`, Ruby with `-c`. A script for
  any other interpreter goes in unchecked, and so does one whose interpreter
  is not installed, with a warning. A file without a `#!` line is refused.
  `#!/usr/bin/env` is looked through.
- The script is piped to the interpreter and only parsed, never run. So the
  check also works in a dry run, and in a directory where `WithValidation`
  refuses to stage a candidate.
- A template is checked as rendered.

### Dir

```go
Dir("/var/lib/app", WithMode(0o755))
Dir("/opt/tree", WithSource("assets/tree"), WithPrune, WithFileMode(0o644))
Dir(Home(".config/app"), WithSourceGlob("assets/app/*"))
NoDir("/tmp/stale", WithPrune)
```

| Option | Meaning |
|--------|---------|
| `WithMode` | Directory mode, default `0750`. |
| `WithFileMode` | Mode for files copied from a source, default `0640`. |
| `WithOwner` / `WithGroup` | Ownership. |
| `WithSource(dir)` | Tree sync: mirror the tree, symlinks and empty dirs included. |
| `WithSourceGlob(pattern)` | Glob sync: install matching regular files by basename. Cannot combine with `WithSource`. |
| `WithExclude(patterns...)` | Append snapshotted source exclusions; matching destination paths stay unmanaged, including with `WithPrune`. Requires a present source sync. |
| `WithPrune` | Remove unexpected entries (below); with `NoDir`, remove a non-empty directory. |
| `WithSourceBase(dir)` | Override the declared source directory used for `{{.Param}}`. |

Prune semantics:

- Tree sync removes every destination entry without a source counterpart,
  recursively. A source file `x.tmpl` is installed as `x`, so `x` is expected
  and `x.tmpl` is not. With exclusions,
  matching paths and the ancestors needed to retain them are preserved.
- Glob sync removes only non-matching regular files directly under the
  destination. Subdirectories and symlinks stay.
- Do not prune a directory that holds ConfigSet members or staging dirs:
  pruning deletes their pending markers and backups.

`.tmpl` entries in a synced tree render on the destination. FIFOs, sockets
and devices in an included source tree fail the record. Excluded entries are
not read or traversed.

Exclusions use slash-separated relative `path.Match` patterns (`*`, `?`,
character classes). A pattern without `/` matches a component at any depth;
a pattern with `/` matches paths relative to the sync root. Matching a
directory excludes its entire subtree. Glob syncs are flat: patterns match
the installed basenames. Patterns also match a name before its trailing
`.tmpl`, and pruning protects the corresponding rendered filename when a
pattern names the template. There is no `**` globstar or backslash escaping.
Empty or absolute patterns, empty/`.`/`..` components and malformed patterns
are declaration errors. Multiple calls append; an empty pattern list has no
effect. Non-empty exclusions without a source or with `IsAbsent` are refused.

Excluded paths are not copied, chmod'ed or pruned, and excluded source bytes
never enter the plan blobs. Destination root attributes are still managed.
Use an explicit `NoFile`/`NoDir` for intentional removal of old excluded
paths. Existing symlink rules stay in force for included entries; excluding
a link's target does not make a dangling included link valid.

```go
Dir(DestHome("postcards"), WithSource("assets/postcards"),
    WithExclude("private", "*.tmp", "drafts/unfinished"), WithPrune)
SyncDir(DestHome("bin"), "scripts/*", WithExclude("quicklog-drain-e2e"))
```

### Link

```go
Link("/usr/local/bin/tool", WithSymlink("/opt/tool/bin/tool"))
Symlink("/usr/local/bin/tool", "/opt/tool/bin/tool") // the same
Link("/var/lib/app/data", WithHardlink("/data/app"))
NoLink("/tmp/stale-link")
```

- Replacing a real file or directory moves it aside to `path.old`, creates
  the link, then removes the aside. If the link fails, the original is
  restored.
- An existing `path.old` (even a dangling symlink) refuses the conversion.
  Remove it by hand.
- A non-empty directory aside cannot be removed: the link stays, the apply
  errors naming the backup, the next apply succeeds.
- Repointing an existing symlink never uses the aside.
- `Symlink` and `Link` with `WithSymlink` check the exact target before
  changing the destination. A trailing `/` requires a directory. Pointing
  at a regular file with a trailing `/` fails and leaves the destination
  untouched.
- `LinkIfExists` and `SymlinkMap` remove the destination only when the target
  is missing. Other lookup errors, such as a symlink loop or permission
  denial, leave the destination untouched. Direct mode refuses the
  declaration. A recorded plan reports the error at apply time.
  The filesystem follows symlinks before evaluating `..` in the link path
  and target. A trailing `/` on the target requires a directory.
- A symlink whose target does not exist is refused, so a typo fails the
  apply instead of leaving a dangling link. A dry run previews it as
  `would-change` instead, because an earlier resource may create the target.
- No owner or mode options.

### Command

```go
Command("touch", List("/tmp/marker"), Creates("/tmp/marker"), WithName("touch-marker"))
Command("true", nil, Unless("test", List("-f", "/tmp/skip")), OnlyIf("test", List("-d", "/opt/app")))
Command("newaliases", List(), OnChange(aliases))
Sh("systemctl restart 'my unit'", OnChange(unit))  // Command("systemctl", List("restart", "my unit"))
Noop("ping")                                      // changes nothing, reports ok
```

| Option | Meaning |
|--------|---------|
| `Creates(path)` | Skip when `path` exists (a relative `path` is resolved against `WithDir`). |
| `Unless(bin, args, ExpectExit(n), ExpectStdout(s))` | Skip when the guard succeeds: exit 0 by default, or the given exit code and trimmed stdout. |
| `Unless(bin, args, ExpectStdoutFields(s))` | Like `ExpectStdout`, but compares whitespace-separated fields: `"32768 60999"` matches `"32768\t60999\n"`. Needs a schema 32 destination. |
| `Unless(bin, args, ExpectStdoutLine(s))` | One of the printed lines is `s`, ignoring blanks around it. Replaces `sh -c "... | grep -qxF s"`. Schema 33. |
| `Unless(bin, args, ExpectNoStdout())` | Nothing but blanks was printed. Replaces `[ -z "$(...)" ]`. Schema 33. |
| `OnlyIf(bin, args, ...)` | Run only when the guard succeeds. |
| `WithName(n)` | ID `Command[n]`. Without it the ID is the whole argv. |
| `WithDir(d)` | Working directory. |
| `WithEnv(map)` | Extra environment. |
| `WithElevate` | Run this one op as root inside an unprivileged task. |
| `OnChange(...)` | Run only after a watched change. |

Guards run on the destination. The last stdout expectation of a guard wins. A
guard whose program is not installed does not succeed: `Unless` lets the
command run and `OnlyIf` skips it, in a dry run too. That is what a first
apply needs when it installs the program itself, so no `sh -c` around the
guard is needed for it. Prefer a first-class resource when one fits.

`Sh(line, opts...)` splits `line` into argv like a shell (`'...'`, `"..."`,
`\`) but runs no shell and expands nothing. The plan is the same as the
`Command` it spells, and so is the default ID (the words joined by spaces).
An unquoted `` | & ; < > ( ) $ ` * ? [ ``, a leading `#` or `~`, or `$`/`` ` ``
in double quotes is a declaration error. For real shell syntax use
`Command("sh", List("-c", ...))`.

`Noop(name)` registers `Noop[name]`: it runs nothing, always reports ok, and
can be a `DependsOn`/`OnChange` target. Use it instead of
`Command("true", nil, Unless("true", nil), WithName(name))`. It needs a
schema 25 destination.

### Require

`Require(message, bin, args, opts...)` stops the apply unless a check holds:

```go
Require("ifconfig_vm_public has to be in /etc/rc.conf first",
    "grep", List("-q", "^ifconfig_vm_public=", "/etc/rc.conf"))
Require("the live sshd configuration must be valid", "/usr/sbin/sshd", List("-t"), OnChange(dropIn))
```

The check is a guard (below) and may take its options: `ExpectExit(n)`,
`ExpectStdout(s)` and so on. When it holds, the resource reports ok. When it
does not, everything after it stays undone:

```text
requirement not met: ifconfig_vm_public has to be in /etc/rc.conf first (grep -q ^ifconfig_vm_public= /etc/rc.conf exited 1, want 0)
```

- It is never a change, so it must only read.
- `DependsOn` a `Require` puts work behind it. `OnChange` checks only when a
  watched resource changed.
- A dry run checks for real, and fails like an apply would. It cannot know the
  answer when something the check depends on or watches would change first, or
  is applied with other privileges. Then a check that does not hold is reported
  as skipped (`does not hold yet, would check after what it depends on`).
- The ID is `Require[message]`, or `Require[name]` with `WithName`. The message
  is one line. Other options: `WithElevate`, `WithSensitive` (withholds the
  command and its output from the error). Needs a schema 33 destination.

### Sysctls

`Sysctls(path string, kv []string, opts ...FileOption) Resource` manages
persistent and live sysctl values from one ordered alternating key/value list:

```go
settings := Sysctls("/etc/sysctl.d/90-gonfy.conf",
    List("vm.swappiness", "10", "net.ipv4.ip_forward", "0"), RootOwned)
Service("gonfy", DependsOn(settings))
```

It registers one `File` with `WithKeyedLine(key+"=", key+"="+value)` edits,
then one `Command[sysctl.<key>]` per distinct key. Each command depends on
the file and runs `sysctl key=value` unless `sysctl -n key` exits zero with
stdout holding the same whitespace-separated fields as the desired value
(`ExpectStdoutFields`): Linux prints a multi-field value such as
`net.ipv4.ip_local_port_range` tab-separated, so a declared `"32768 60999"`
matches `32768<TAB>60999`. Probes run on every apply;
matching values are skipped, and live drift is corrected even when the file
is unchanged. A probe execution error fails the apply; a nonzero probe exit
allows the setter to run, like any `Unless` guard. Setter errors fail apply.
Dry-run probes live state and predicts file/command changes without writing
or setting values. The returned handle includes the file and all commands
for `DependsOn` and `OnChange`.

| Input / option | Contract |
|----------------|----------|
| `path` | Non-empty destination config path. The recipe chooses an OS-appropriate boot config file and manages its parent directory. |
| `kv` | Alternating keys and values in declaration order. Exact repeated pairs collapse; an empty list registers nothing. |
| Keys | Letters, digits, underscores and dots, starting with a letter or underscore. |
| Values | Non-empty, single-line, no `#` or NUL, no surrounding whitespace; persistent spelling is preserved verbatim. Inner blanks separate fields; the live comparison ignores how many blanks or tabs separate them. |
| File options | Ownership, mode, name, dependencies and sensitivity configure the file. Usual keyed-line ownership checks apply; content/source/validation conflicts are refused. `IsAbsent` is refused. `WithSensitive` also marks the commands sensitive. |
| Misuse | Odd lists, invalid keys/values, conflicting values or option misuse report a declaration error. Settings are checked before registration; a refused file creates no live commands. |
| IDs | Live command IDs use only the key, so declaring a key twice across helper calls collides, as do duplicate file IDs. Use distinct named files for declarations sharing a config path. |

This is composition of the existing file and command plan kinds, with no
new backend. Its field-wise guard needs a schema 32 destination. The destination must provide `sysctl` supporting
`-n` and `key=value`; host guards, privilege and desired settings remain recipe
choices.

### RcConf, LoaderConf and Newsyslog

The files every BSD recipe edits, by what goes into them:

```go
RcConf(List("pf_enable", "YES", "pf_rules", "/etc/pf.conf"))
LoaderConf(List("carp_load", "YES", "net.inet.carp.allow", "0"))
Newsyslog(List("/var/log/daily.log root:wheel 640 8 * 168 ZN"))
```

| Helper | File | One entry |
|--------|------|-----------|
| `RcConf(kv, opts...)` | `/etc/rc.conf` (FreeBSD, NetBSD) | `key="value"`, quoted like `WithShellVar`. Names are shell names without dots. |
| `LoaderConf(kv, opts...)` | `/boot/loader.conf` (FreeBSD) | `key="value"`. The loader knows no escapes, so a value with `"` or `\` is refused. |
| `Newsyslog(rows, opts...)` | `/etc/newsyslog.conf` | A row in the columns of that system, owned by its log (`WithKeyedRow`). The log itself is not created; use `EnsureFile`. |

- Each is one `File` that owns the entries it names and leaves the rest of the
  file alone. `kv` alternates names and values.
- The file is `RootOwned`. Its ID names the entries, so several tasks can share
  the file: `File[/etc/rc.conf:pf_enable,pf_rules]`.
- `opts` are `File` options and win: another mode or `WithName`, `DependsOn`, or
  more edits, such as `WithoutLine` for a retired line or `WithKeyedLine` for a
  line with a comment.
- An empty list registers nothing. An odd list, an invalid name, a value with a
  line break, two values for one name, or `IsAbsent`, which would remove the
  whole file, are declaration errors.
- `Newsyslog` needs a schema 33 destination.

For a daemon's own flags prefer `Service(name, WithFlags(...))`.

### Package

```go
Package("rsync")
Package(List("git", "tmux"), IsLatest)
Packages("git", "tmux")                            // Package(List("git", "tmux"))
Package("dtail", WithEnv(map[string]string{"PKG_PATH": "https://repo/openbsd/"}))
NoPackage("oldpkg")
```

| OS | Backend |
|----|---------|
| Linux (Fedora, RHEL, Rocky) | `dnf` |
| OpenBSD | `pkg_add` / `pkg_delete` / `pkg_info` |
| FreeBSD | `pkg` |
| NetBSD | `pkgin` (+ `pkg_info`) |

`IsLatest` runs the upgrade path (`dnf update`, `pkg upgrade`, `pkg_add -u`,
`pkgin install`); a package that is not installed yet is installed instead
(`dnf install`, `pkg install`, `pkg_add`). `WithEnv` applies to probes and mutations. Needs root.
`Packages(names...)` takes no options; pass them via `Package(List(...), ...)`.

### Service and DaemonReload

```go
Service("httpd")                                  // started + enabled
Service("httpd", WithRestart, OnChange(conf))     // restart only when conf changed
Service("httpd", WithReload)
Service("gonfy-tunnel", WithEnableOnly)              // boot enablement only
NoService("gonfy-old-tunnel", WithEnableOnly)         // boot disablement only
Service("foo", WithUser)                          // systemctl --user
Service("httpd", WithFlags(""), WithRestart)      // BSD rc flags
NoService("olddaemon")                            // stopped + disabled
```

| OS | Backend |
|----|---------|
| Linux | `systemctl` |
| OpenBSD | `rcctl` |
| FreeBSD | `service`(8) |
| NetBSD | `service`(8), enable and flags via `/etc/rc.conf.d/NAME` |

| Option | Meaning |
|--------|---------|
| `WithRestart` | Restart once when already running. |
| `WithReload` | Reload once when already running. No restart fallback. |
| `WithEnableOnly` | Enable/disable boot state without probing or changing runtime state; refuses `WithRestart`, `WithReload` and `OnChange` on Service. |
| `WithUser` | systemd user bus. Refused on BSD backends. |
| `WithFlags(f)` | BSD startup flags: `rcctl set NAME flags f`, `sysrc NAME_flags=f`, NetBSD `NAME_flags='f'` in `/etc/rc.conf.d/NAME`. Refused on systemd at apply. |

`WithEnableOnly` works on every Service backend, including the systemd user
bus. `Service` enables and `NoService` disables, preserving whether the
daemon is running. Use `DependsOn` for ordering; boot convergence is never
change-gated. BSD `WithFlags` can still set startup flags for the next start
without restarting; `WithFlags` remains refused on absent services and on
systemd. Plans using service `enable_only` require schema 29; ordinary
services and enable-only timers retain their older schema floors.

`WithFlags` sets the flags after enable and before start, only when they
differ. A flags change counts as a change of the service: it fires
`WithRestart` even when `OnChange` holds. OpenBSD `WithFlags("")` writes the
`NAME_flags=` line `rcctl enable` writes for a base daemon, so it replaces
`File("/etc/rc.conf.local", WithLine("httpd_flags="))` + `OnChange(flags)`
without touching the host. Not for daemons whose rc.d script sets default
flags (e.g. nsd): empty never converges there. `WithRestart` without
`OnChange` restarts on every apply, so keep an `OnChange` on the daemon's
config. Needs a schema 25 destination.

On NetBSD, gonf keeps `NAME=YES|NO` (enable/disable) and `NAME_flags`
(`WithFlags`) in `/etc/rc.conf.d/NAME`, which rc.subr sources after
`/etc/rc.conf`, so its values win. `/etc/rc.conf` is never read or
written: a `NAME_flags` set there is overridden, not edited (a behaviour
change from earlier releases, which rewrote rc.conf). `WithFlags` compares
the last `NAME_flags` in `/etc/rc.conf.d/NAME` (however quoted) and writes
`NAME_flags='f'` when it differs or is unset; `WithFlags("")` writes
`NAME_flags=''`. The file is edited by key: every line must be blank, a
comment, or one `VAR=value` assignment with a literal value (unquoted,
`'...'` or `"..."` without `$`, backquotes or an expanding `~`). Only the
`NAME` and `NAME_flags` lines change (first in place, keeping a trailing
comment; duplicates dropped; appended when missing); the daemon's other
variables, such as `NAME_user`, and comments are kept. A file with any
other line (`.`, `eval`, `if`, `export`, two statements on a line, an
expansion) is refused, naming the line, and left untouched. The file must
be a regular file if present (a FIFO or dangling symlink is refused); the
write uses a temporary file, fsync and rename, preserving mode, ownership
and symlinks.

`DaemonReload(opts...)` (Linux) runs `systemctl daemon-reload`:

```go
DaemonReload(WithUser, OnChange(units))            // preferred
DaemonReload(WithUser, DependsOn(units), IfChanged)  // legacy spelling, same op
DaemonReload(WithUser, DependsOn(units))           // always reload
```

- One reload per bus and recipe scope (`DaemonReload[system]`,
  `DaemonReload[user]`). A second declaration on the same bus in the same
  scope merges into the first; the merged reload is gated only if every
  declaration is gated.
- A merge is refused (declaration error `cannot merge`) across a when-block
  boundary, across a privilege change, or when it would make the reload
  depend on itself.
- A watched `Directory[p]` also fires on `File[p/...]` changes.
- `IfChanged` with neither `DependsOn` nor `WithWatch` ids can never fire;
  the plan pre-flight refuses it.
- `WithWatch(ids...)`: legacy watch ids for `IfChanged`; a later call
  replaces earlier ids.

### SystemdUnits

Composes unit files, one shared reload and the activations that need it:

```go
script := Script("/usr/local/sbin/backup", "assets/backup")
SystemdUnits(
    UnitFile("assets/backup.service"), UnitFile("assets/backup.timer"),
    FanIn(script), ActivateTimer("backup", WithRestart))
```

| Option | Meaning |
|--------|---------|
| `UnitFile(src, opts...)` | Install a unit file under its own name (without `.tmpl`). |
| `UnitFileAs(name, src, opts...)` | The same under another name, or a drop-in: `UnitFileAs("uptimed.service.d/time-sync.conf", src)`. |
| `UnitContent(name, content, opts...)` | A unit or drop-in the recipe generates or keeps as a secret. |
| `FanIn(res...)` | More inputs the reload watches: scripts, defaults, or units installed in another way. |
| `ActivateTimer(name, opts...)`, `ActivateTimers(names, ...)` | Timers to converge after the reload; restart gated on this composition's inputs. |
| `ActivateService(name, opts...)`, `ActivateServices(names, ...)` | Same for services. |
| `WithUserBus()` | User bus. |

Unit files go to `/etc/systemd/system`, with `WithUserBus()` to
`~/.config/systemd/user`, mode `0644`, with `WithParents`. Their `opts` are
`File` options (`WithTemplateData`, `DependsOn`). A name systemd would ignore is
a declaration error. Without an activation, the units are installed and
loaded, not enabled. At least one unit file or `FanIn` input is required.

Several compositions per scope share the bus's reload. A changed input
reloads once and restarts only units whose composition declared it. Keep
compositions in one block and privilege scope, and do not make one's inputs
depend on another.

### Timer

```go
Timer("fstrim")                          // enable + start fstrim.timer
Timer("backup", WithUser, WithEnableOnly)
NoTimer("oldjob")
```

`.timer` is appended when missing. Options: `WithUser`, `WithRestart`,
`WithEnableOnly` (enable/disable only), `OnChange`. `OnChange` never blocks
enable/start, it only holds the restart. Timer does not write unit files:
install them with `File`/`SyncDir`, reload with `DaemonReload`, or use
`SystemdUnits` or `SystemdTimer`.

### SystemdTimer

Writes a `.timer` and a oneshot `.service`, reloads when they change, then
enables and starts the timer. Linux only.

```go
SystemdTimer("backup",
    WithCommand("/usr/local/bin/backup.sh"),
    WithOnCalendar("*-*-* 03:00:00"),
    WithOnBootSec("10min"), WithPersistent,
    WithDescription("Nightly backup"), WithServiceDescription("Run backup once"),
    WithAfter("network-online.target"), WithWants("network-online.target"))
NoSystemdTimer("backup")   // stop, disable, remove both units
```

- `WithCommand` and `WithOnCalendar` are required.
- System units go to `/etc/systemd/system/`, `WithUser` units to
  `~/.config/systemd/user/`.
- `WithRestart`, `WithEnableOnly` pass through to activation.
- Declared after a same-bus `SystemdUnits`/`DaemonReload` in the same task,
  it shares that reload. It keeps its own reload when alone, on the other
  bus, declared earlier, in another block or privilege scope, or when its
  `WithAfter`/`WithWants` name a unit the composition may install. A later
  same-bus composition that could install such a unit is refused; declare
  the timer last.

### Cron

```go
Cron("backup",
    WithCommand("/usr/local/bin/backup.sh"),
    WithCronUser("root"), WithMinute("0"), WithHour("2"),
    WithCronEnv("PATH=/usr/bin:/bin"))
NoCron("backup", WithCronUser("root"))
CronAt("backup", "0 2 * * *", "/usr/local/bin/backup.sh", WithCronUser("root"))  // same op
```

| Option | Meaning |
|--------|---------|
| `WithCommand` | Job command, required unless absent. |
| `WithCronUser` | Crontab owner, default `root`. |
| `WithMinute`, `WithHour`, `WithMonthday`, `WithMonth`, `WithWeekday` | Schedule fields, default `*`. |
| `WithSchedule("0 2 * * *")` | All five fields. A bad schedule is a declaration error. |
| `WithCronEnv("K=V")` | Environment line above the job. |
| `WithLegacyCommand(cmd)` | Remove unmanaged entries with this exact command, any schedule, before adding the job. With `NoCron` it removes them together with the job (schema 33). |

- The job lives between `# BEGIN GONF Cron[name]` and `# END GONF Cron[name]`.
- Five-field syntax: numbers, `*`, lists, ranges, `/step`, three-letter
  month and weekday names. `@` directives are refused.
- An unmanaged entry identical to the job (same five fields and exact
  command, in that user's crontab) is adopted by default, so it does not run
  twice: the block takes the entry's place, so the job keeps its
  environment. Not when the job has `WithCronEnv`. `WithLegacyCommand` is
  only needed for a different command or schedule.
- A changed job keeps the position of its first complete managed block,
  preserving the environment inherited from earlier crontab lines. If its
  `WithCronEnv` lines change, or it has no complete block and no identical
  unmanaged entry to adopt, the block goes to the end instead. Comments
  among its environment lines do not force a changed block to move to the
  end.
- Own user: no `crontab -u`. Other users: `crontab -u USER`, needs root.
- An advisory lock covers read/merge/write per crontab, between gonf
  processes only.
- A failing `crontab` run reports exit code and output sizes, never the
  output. Run `crontab -l` by hand to see it.

### User

Additive only: never deletes accounts or groups, never removes memberships,
never changes an existing account's primary group, class or system
flag, never sets a password.

```go
User("_svc", WithPrimaryGroup("_svc"), WithSupplementaryGroups("audio", "video"),
    WithHome("/var/svc"), WithCreateHome, WithShell("/sbin/nologin"))
```

| Option | Meaning |
|--------|---------|
| `WithPrimaryGroup(g)` | Primary group at creation. Created if missing. `WithGroup` is the old spelling. |
| `WithUserGroup(g)` / `WithSupplementaryGroups(g...)` | Add memberships (also to existing accounts). |
| `WithHome(h)` | Home at creation. Does not create the directory. |
| `WithCreateHome` | Create the home at creation. |
| `WithShell(s)` | Shell at creation; also the managed value with `WithManageShell`. |
| `WithLoginClass(c)` | BSD login class at creation. `WithClass` is an alias. Refused on Linux. |
| `WithSystem` | Linux system account. Refused on the BSDs. |
| `WithManageShell` | Also rewrite an existing account's login shell to `WithShell`. |
| `WithManageHome` | Also rewrite an existing account's passwd home field to `WithHome`. |

- Backends: Linux shadow-utils (`useradd`/`usermod`/`groupadd` with GNU long
  options), OpenBSD and NetBSD `useradd`/`usermod`, FreeBSD `pw`.
- OpenBSD and NetBSD refuse more than 16 supplementary groups. FreeBSD
  refuses `WithCreateHome` with a relative or root `WithHome`.
- `WithManageHome` changes only the passwd field: no move, create or chown.
  `WithHome` must be absolute and clean, without `:`, newline or NUL. Pair
  it with a `Dir(home, WithOwner(...), DependsOn(account))`. Linux `usermod`
  may refuse while the account has processes.
- `WithManageShell` requires a nonempty absolute, clean, non-root shell path,
  without `:` or control characters. Invalid requests refuse registration and
  fail plan recording. Linux uses `usermod --shell`; OpenBSD/NetBSD use
  `usermod -s`; FreeBSD uses `pw usermod -s`. Passwords, lock state, home
  contents and other account fields stay as they are. Without the opt-in,
  `WithShell` remains creation-only. Missing users are created normally.
  The destination tools decide whether the shell is available and permitted;
  unsupported destinations refuse clearly. Plans using this option need schema 30.
- Requests no platform accepts (bad names, NUL bytes) fail `gonf plan`.
  Platform-specific refusals come from the destination, before any mutating
  command. One invalid `User` aborts a whole `api.Apply`.
- The created home's mode is platform-defined. Declare a `Dir` if it
  matters.

### LoginClass

OpenBSD only. Installs `/etc/login.conf.d/<class>`, removes a stale
`<class>.db`, and returns a handle for `OnChange`.

```go
class := LoginClass("inetd", "assets/etc/login.conf.d/inetd")
Service("inetd", WithRestart, OnChange(class))
NoLoginClass("inetd")
```

- Default `root:wheel 0644`. File options are appended; `WithContent` or
  `WithSource` replace `src`. Line edits are refused.
- Recorded inside an OpenBSD requirement block: any other GOOS refuses the
  whole plan, dry run included, before anything is written.
- Not allowed inside `WhenPathExists`. Allowed under host-fact guards.
- The class name must match `[A-Za-z0-9][A-Za-z0-9._-]*`, not end in `.db`,
  and appear as a record name in the content.
- No `cap_mkdb`, no `/etc/login.conf` edits, no accounts. Needs a
  destination gonf with plan schema 20 or later.
- The fragment replaces the whole same-named class, stock settings included.

### ConfigSet

Several files validated as one staged set before any live file changes. Each
member gets its own change handle.

```go
mail := ConfigSet("smtpd",
    ConfigFile("aliases", "/etc/mail/aliases", WithSource(aliases), WithMode(0o644)),
    ConfigFile("smtpd.conf", "/etc/mail/smtpd.conf", WithContent(conf), WithMode(0o644)),
    WithSetValidation("smtpd", List("-n", "-f", MemberPath("smtpd.conf"))))

Command("newaliases", List(), OnChange(mail.Member("aliases")))
Service("smtpd", WithRestart, OnChange(mail.Members("smtpd.conf")...))
```

| API | Meaning |
|-----|---------|
| `ConfigSet(name, opts...)` | Registers `ConfigSet[name]` plus `ConfigSetMember[name/key]` per member. |
| `ConfigFile(key, path, opts...)` | Member at an absolute, clean path. `WithContent` or `WithSource`, `WithMode` (default `0640`), `WithOwner`, `WithGroup`, `WithSensitive` only. |
| `WithSetValidation(bin, args)` | Validator, argv. At least one; all must exit 0. |
| `MemberPath(key)` | Member path placeholder: staged path while validating, live path when published. Use in content and validator args. |
| `MemberChrootPath(key)` | Same, relative to `WithChroot`. |
| `WithChroot(dir)` | Members and staging must be below `dir`. Validators are not chrooted. |
| `WithStagingDir(dir)` | Staging location, default the members' deepest common directory. |
| `set.Member(k)`, `set.Members(k...)` | Handles; `Members()` returns all. Unknown key fails the record. |

- Watch the set or its members. `OnChange(Dir(...))` never fires for a
  member.
- `.tmpl` sources are refused: render in the recipe and pass `WithContent`.
- Apply: lock member directories (`flock`, 5-minute wait), diff, stage the
  complete set as `0600` files in a private `.gonf-configset-<name>+XXXX`
  dir, validate, back up, publish member by member.
- Failed validation: nothing published, nothing reported, no gate fires.
- Failed publish: rolled back in reverse order. If a restore fails too, the
  error says `ROLLBACK INCOMPLETE` and the staging dir with `backups/` is
  kept.
- A crash between renames: the next apply revalidates, converges forward,
  and pending markers (`.gonf-pending.<hash>`) re-signal every member the
  interrupted apply published.
- Dry run skips staging and validation: it cannot prove the set is valid.
- Member directories on NFS are unsupported (no directory `flock`).
- Members are limited to 512 KiB each.

### SecretFile

```go
SecretFile("/etc/app.token", "app/token", WithMode(0o600), WithOwner("root"))
```

Writes exactly the resolved secret. Default mode `0600`. Content-changing
options, `.tmpl` paths, line edits and `IsAbsent` are refused.

### Change gates

| Resource | Effect of `OnChange` / `WatchChanges` |
|----------|---------------------------------------|
| Command | Runs only when a watched resource changed. |
| Require | Checks only when a watched resource changed. |
| Service, Timer | State still converges; `WithRestart`/`WithReload` fires only on a watched change. |
| DaemonReload | Reloads only on a watched change since the bus's last reload in this apply. |

A change counts until its action succeeded. When an apply stops in between,
because a later step failed, the validator refused something or the connection
broke, the next apply catches up, although it finds the file converged:

```text
Service[httpd]: catching up on File[/etc/httpd.conf], changed by an earlier apply that stopped before acting on it
```

So a recipe needs no checksum stamps or live comparisons to restart a daemon
reliably. How it works:

- Before a watched resource changes, gonf writes a marker for every action the
  change owes, and removes it when the action succeeded. The markers are in
  `/var/lib/gonf/pending` for root (`/var/db/gonf/pending` on the BSDs and
  macOS) and in `~/.local/state/gonf/pending/<hostname>` for everybody else.
  Deleting that directory forgets what is owed.
- An apply that stops names what is left:
  `still to be done, by the next apply that gets there: ...`.
- A gated command that takes the host down, such as `reboot`, is not repeated
  after the boot; the next apply warns that it was running. A command counts as
  the cause when the host booted within 15 minutes after it was last seen
  running. If the boot came later, it gets one more try.
- Changes made outside gonf are not seen. Compare the live state with a guard
  (`Unless`) if those matter.
- A dry run shows the action a real apply would catch up on and changes no
  marker. If the markers cannot be written, the apply warns once and goes on.

- `OnChange(res...)` also adds ordering dependencies; `WatchChanges(ids...)`
  does not.
- `OnChange()` with nothing to watch is a declaration error.
- Change reports are per privilege chunk. A watch across privilege classes
  is refused before anything applies.
- A metadata-only repair is not a change.

Resource implementations can call `resource.Undone(id)` after restoring a
change they just reported. If the operation can fail before reporting, call
`undone := resource.TrackChange(id)` before it starts and `undone()` only
after restoring the original state. See [change gates across applies](design/change-gates.md).

> 🦫 **Gonfy's tip:** a mode or owner that drifted is patched quietly, like a
> loose stick; only a real content change wakes up the services that watch it.

## Templates

> 🦫 **Gonfy says:** Carve the sign at the lodge with the lodge's own facts, or at home with only your data. Both refuse an unknown key.

| Where | How | Data available |
|-------|-----|----------------|
| destination | `.tmpl` source or path, `WithTemplate`, `WithTemplateData` | environment, `.Param`, `WithTemplateData` keys at the root and as `.Data`, `.Gonf.GOOS`, `.Gonf.Profile`, `.Gonf.Hostname` |
| controller | `RenderTemplate(path, data)`, result passed to `WithContent` | `data` keys at the root and as `.Data` only |

- Helpers: `join`, `lower`, `upper`, `trim`, `replace`.
- `missingkey=error`: an unknown key fails the render. A destination
  template that references `.Gonf`, env vars or `.Param` fails under
  `RenderTemplate`.
- `.Param` is the declared source path (for a synced tree: source dir +
  relative path), stable across runs.
- `.Gonf` facts are detected on the destination per apply chunk. Local
  applies honour `-profile`; pushed applies use the destination's own
  facts.
- `RenderTemplate` errors have resolved secret values redacted.

## Inventory

> 🦫 **Gonfy says:** My map of the river: every lodge, which clusters they belong to, and how to swim to each.

```go
web := Host("web", WithSSHUser("rex"), WithSSHHost("web.example"), WithSSHPort(2),
    WithPrivilege(PrivilegeDoas), WithValue("cron", [2]string{"6", "7"}))
edge := Cluster("edge", web, db).Parallel(2)
Fleet("homelab", edge, other)
```

| Host option | Meaning |
|-------------|---------|
| `WithSSHUser`, `WithSSHHost`, `WithSSHPort`, `WithSSHIdentity` | SSH connection. |
| `WithSSHDomain(d)` | SSH hostname defaults to `<name>.<d>`; an explicit `WithSSHHost` wins in any order, a later `WithSSHDomain` replaces an earlier one. |
| `WithHostnameMatch(f)` | The hostname fragment `OnCluster`, `EachHost` and `ForHosts` guard this host on. Default: the inventory name, so inventory names must be substrings of the hostnames unless this is set. |
| `WithPrivilege(PrivilegeNone \| PrivilegeSudo \| PrivilegeDoas)` | How elevated chunks are wrapped on this host. Default none. |
| `WithGOOS`, `WithGOARCH` | Cross-compile target for the remote binary. Default (or `""`, which resets an earlier value): `uname`. A GOOS must be one gonf manages, in lower case: `linux`, `darwin`, `freebsd`, `openbsd` or `netbsd`; a GOARCH must be lower case. Anything else (e.g. `"Linux"`, `"AMD64"`) is a declaration error. |
| `WithPlatform("goos/goarch")` | Both at once, e.g. `WithPlatform("freebsd/amd64")`. Same GOOS and GOARCH rules as `WithGOOS`/`WithGOARCH`; neither half may be empty. |
| `WithGonfPath(p)` | Remote install path, default `/usr/local/bin/gonf`. |
| `WithValue(key, v)` / `h.SetValue(key, v)` | Per-host data under a string key. |
| `WithData(v)` | Per-host data keyed by `v`'s concrete type. Use a struct type of your own. |
| `HostDefaults(opts...)` | Bundle options into one `HostOption` (see [Host defaults](#host-defaults)). |
| `WithPlanRecipient("age1pq...")` | Host's recipient for `plan -seal -for`. Validated at registration. |

- The inventory lives in package `inventory` (its own godoc page); `api`
  re-exports all of it.
- `Host`, `Cluster`, `Fleet` register themselves. Duplicates are declaration
  errors.
- Lookup: `LookupHost`/`MustHost`, `LookupCluster`/`MustCluster`,
  `LookupFleet`/`MustFleet` (`Must*` on an unknown name is a declaration
  error). Handles: `HostRef.Name()`, `ClusterRef.Name()`/`.HostNames()`,
  `FleetRef.Name()`/`.ClusterNames()`/`.HostNames()` (deduplicated).
- Listing: `Hosts()` returns `[]HostInfo` (`Name`, `User`, `SSHHost`,
  `Port`, `Identity`, `Privilege`), `Clusters()` `[]ClusterInfo` (`Name`,
  `Hosts`, `Parallelism`), `Fleets()` `[]FleetInfo` (`Name`, `Clusters`,
  `Hosts`). `gonf hosts`, `gonf clusters` and `gonf fleets` print them.
- `Cluster` takes `HostRef`s, each at most once. `.Parallel(n)` sets fan-out
  (default 5, `n < 1` means all at once).
- `Fleet` takes `ClusterRef`s. Hosts are deduplicated; each member cluster
  keeps its own `.Parallel(n)`.
- `MustHostValue[T](host, key)` reads a value; missing or wrong type is a
  declaration error.
- `HostData[T](host)` reads a `WithData` value; a missing value or an
  interface `T` is a declaration error.
- `ResetInventory()` clears the inventory.

### Host defaults

```go
freebsd := HostDefaults(WithSSHUser("paul"), WithPrivilege(PrivilegeDoas),
    WithPlatform("freebsd/amd64"), WithSSHDomain("lan"), WithData(Window{Hour: "3"}))
Host("f0", freebsd) // ssh f0.lan
Host("f1", freebsd, WithData(Window{Hour: "4"})) // replaces the default
```

- Options apply in order, bundles expanded in place: later wins. One
  exception: the last `WithSSHHost`, if non-empty, beats every
  `WithSSHDomain` regardless of order (`WithSSHHost("")` restores the
  default); otherwise the last `WithSSHDomain` applies.
- A `WithValue` key or `WithData` type a bundle set may be replaced by any
  later option. Set twice outside a bundle, or by a bundle after an explicit
  option, is still a declaration error: pass bundles first.
- Bundles nest.

### Per-host fragments

```go
RegisterMethods(Edge{}, WithPrefix("edge_"), WithCluster("edge"))

func (Edge) Cron() {
    ForHosts("cron", func(host string, w [2]string) {
        File("/etc/cron-window", WithContent(w[0]+" "+w[1]+"\n"))
        File("/etc/upload.token", WithContent(MustSecret("tokens/"+host)), WithMode(0o600))
    })
}
```

- `ForHosts[T](key, fn)` iterates the task's cluster in registration order
  and runs `fn` inside `WhenHostname(host, ...)`.
- `EachHost[T](func(v T))` does the same with each host's `WithData` value
  of type `T`; `EachHostNamed[T](func(host string, v T))` also passes the
  name. Everything below applies to both.
- `EachHostWith[T](func(v T))` is `EachHost` that skips a member without a
  `T` value instead of failing, for data only some hosts carry.
- Every member's value is type-checked before any fragment is recorded.
- Misuse (no cluster, empty key, nil `fn`, missing or mistyped value, an
  interface `T`) fails the record. A member without a value is an error,
  not a skip.
- `fn` runs only for hosts the entry point targets, so a single-host push
  reads only that host's secrets. Read per-host secrets inside `fn`.

| Entry point | Hosts `ForHosts` visits |
|-------------|-------------------------|
| `PushHost(h)`, `PreviewHost(h)` | `h` plus names that could match the same machine |
| `gonf push user@host` | exact inventory match on SSH host or name (user and port must not contradict); every member with raw ssh args or no exact match |
| `gonf cluster`, `gonf fleet` | the members, plus names that could match them |
| local `gonf <task>`, `Run` | names the local hostname contains |
| `gonf plan`, `RecordPlan` | every member |

"Could match the same machine" means aliases on the same SSH host and
compatible port (case-insensitive), plus any inventory name contained in
the machine's names (`pi1` for `pi10`), because the destination guard is a
substring test. Avoid host names that are substrings of each other when an
artifact must hold exactly one host's secrets. A machine registered under
two different SSH hosts (IP and DNS name) breaks the narrowing.

`ClusterHosts()` returns the task's cluster hosts for a manual loop; it
does not narrow.

## Privilege

> 🦫 **Gonfy says:** Even a beaver needs a ladder for the roof. gonf climbs it only for the ops that ask for it.

| Knob | API | Meaning |
|------|-----|---------|
| needs root | `Task(..., Privileged())`, `RequiresRoot` embed, `WithElevate` on a Command | ops marked `elevate` |
| how | `-privilege=none\|sudo\|doas`, `SetPrivilege`, host `WithPrivilege` | wrap elevated chunks as `sudo -n gonf apply` or `doas gonf apply` |

- Tasks are unprivileged by default. Nothing is inferred from resource kind.
- A mixed plan splits into ordered chunks, one `gonf apply` each. Chunks are
  never reordered; a dependency on a later chunk is refused at record time.
- Local run with `-privilege=none`: as root, elevated chunks run
  in-process; as non-root, the run is refused before anything applies.
- Remote with `-privilege=none` and an elevated op: refused. Use sudo/doas,
  or drop `Privileged()` when the SSH login is root.
- `gonf push user@host` uses `-privilege`, not the inventory's
  `WithPrivilege`. `cluster` and `fleet` use each host's `WithPrivilege`.
- A local elevated chunk has a 10-minute timeout (`DefaultChunkTimeout`)
  unless the context carries its own deadline.
- The elevated path requires the program to run through `cli.CLI()`.
- Fixed-argument sudoers/doas rules must allow `-cancel-pipe` (local
  re-exec) and `-relayed` (remote apply), plus `-cmd-timeout`,
  `-profile`, `-verbose` and `-quiet` when those are not at their
  defaults, `-n` for a dry run, `-n -strict-preview` for `-preview` and
  `-apply-dir <dir>` for a multi-chunk push with blobs. A loose
  `gonf apply *`-style match on the tail is simpler.

## CLI

> 🦫 **Gonfy says:** The whistles I answer to. Every flag and subcommand is here.

Exit codes: 0 success, 1 failure, 2 usage error. Every stderr line is
redacted against resolved secrets.

### Global flags

| Flag | Default | Meaning |
|------|---------|---------|
| `-list` | | Print activated tasks (`name<TAB>desc`), destination-guarded ones marked. |
| `-n`, `-dry-run` | off | Preview without changing anything. |
| `-verbose` | off | Debug logging. Passed on to the elevated re-exec and the remote apply. |
| `-quiet` | off | Warnings and errors only; the summary still prints and then also lists the ID of every changed or would-change resource (see "Apply output"). Passed on like `-verbose`. |
| `-profile p` | detected | Override `Facts.Profile`. Not forwarded to pushed destinations. |
| `-privilege m` | `none` | `none`, `sudo` or `doas` for local elevated chunks. |
| `-cmd-timeout d` | `5m` | Per backend command and validator. SIGTERM on expiry, SIGKILL 10s later. `0` or negative keeps the default. Non-default values are forwarded to the elevated re-exec and to remote gonf versions that accept the flag. |
| `-version` | | Release version. |
| `-plan-version` | | Plan schema this binary emits and applies (33). |
| `-strict-preview-version` | | Strict-preview capability (1). |
| `-sealed-version` | | Sealed-plan capability (1). |
| `-signed-version` | | Signed-envelope version (1). |

Settings changed by flags are scoped to one `cli.CLI()` call.

### Apply output

> 🦫 **Gonfy says:** I tell you about each log I move once, while I move it. No need to hear it again at the end of the day.

Every apply, local, elevated or remote, logs one line per change while it
makes it (`updated /etc/motd`, `created directory ...`, `ran useradd ...`,
`systemctl [restart httpd]`; with `-n`, `dry-run: would ...`) and ends with
one summary line:

```text
summary: 25 ok, 4 changed, 0 skipped, 0 would-change
```

The summary does not repeat the changes the log lines already named. Only
under `-quiet`, where those lines are hidden, it lists the ID of every
changed or would-change resource below the counts:

```text
summary: 25 ok, 4 changed, 0 skipped, 0 would-change
  changed File[/home/gonfy/lodge/motd]
```

### Subcommands

| Command | Meaning |
|---------|---------|
| `gonf <task>...` | Record and apply locally. |
| `gonf plan [flags] <task>...` | Write a plan (below). |
| `gonf apply [flags] <plan.jsonl \| plan.age \| ->` | Apply a plan file or stdin. |
| `gonf push [-n\|-preview] [-id name] [-privilege m] [-- ssh-args...] user@host <task>...` | Record in memory, stream over ssh. `-id` default `push`. |
| `gonf cluster [-n\|-preview] [-j N] [-id name] [-host-timeout d] <cluster> <task>...` | Record once, push to every host in parallel. `-id` default `cluster-<name>`. |
| `gonf fleet [same flags] <fleet> <task>...` | Same over a fleet's unique hosts. `-id` default `fleet-<name>`. |
| `gonf hosts`, `gonf clusters`, `gonf fleets` | List the inventory. |
| `gonf plan-signer-keygen <file>` | New Ed25519 signer file (`0600`, never overwrites). Prints its trusted-signers line on stdout. |
| `gonf plan-verify [-trusted-signers f]... [-max-signed-age d] <file \| ->` | Verify a signed plan and write the bare `plan.age` to stdout. |
| `gonf dns-zone-serial <origin> <zone>` | Print the serial of the zone's single apex SOA. |
| `gonf dns-zone-equivalent <origin> <candidate> <committed>` | Exit 0 when both zones hold the same records ignoring the SOA serial and record order, 1 when they differ, 2 on error. |

### plan flags

| Flag | Meaning |
|------|---------|
| `-o dir` | Output directory, default `.`. Writes `plan.jsonl` (`0600`) and `blobs/` (`0700`). |
| `-id name` | Plan id in the header, default `plan`. |
| `-stdout` | JSONL to stdout. Refused for a plan with sensitive ops or blobs (use `-o`). |
| `-with-secrets` | With `-stdout`: print a sensitive plan anyway. |
| `-redacted` | Human preview to stdout, header op `plan_preview`, secrets `[redacted]`. Not applicable. Not with `-stdout`, `-with-secrets`, `-o`, `-seal`. |
| `-seal` | Write `dir/plan.age` (or sealed bytes to stdout with `-stdout`). Not with `-with-secrets`. |
| `-recipient r` | Extra `age1pq` recipient, repeatable. |
| `-recipients-file f` | Use this file instead of the default. Missing is an error. |
| `-no-default-recipients` | Ignore the default recipients file. |
| `-plaintext` | With `-o`: write plaintext even when sealing by default would apply. Not with `-seal`, `-stdout`, `-redacted`. |
| `-for host\|cluster\|fleet` | With `-seal`: one `dir/plan-<host>.age` per host. |
| `-sign f` | With `-seal`: sign every sealed artifact with signer file `f`. No default path. |

Output directory rules:

| `dir` | Result |
|-------|--------|
| missing | created, every new component `0700` |
| yours, not group/world-writable, or group-writable only by your private group (gid == uid, not 0) | used as is, mode unchanged |
| yours but not writable by you | refused before any task runs |
| world-writable (sticky `/tmp` too), group-writable by another group, owned by someone else, not a directory, symlink in the path | refused |

- Root has no private group: a root run refuses every group-writable dir.
- After any record error `dir` is unchanged. Blobs are staged in `$TMPDIR`
  and committed only after the whole record succeeded.
- A sensitive plan written in plaintext prints a warning naming the ops.
  If `dir` is in a git worktree that does not ignore `plan.jsonl` or
  `blobs/`, a second warning names them.

### apply flags

| Flag | Meaning |
|------|---------|
| `-n`, `-dry-run` | Preview. |
| `-identity f` | age identity, repeatable. Non-root default `${XDG_CONFIG_HOME:-$HOME/.config}/gonf/identity`. Root must pass it. |
| `-trusted-signers f` | Trusted-signers file, repeatable. Non-root default `.../gonf/trusted-signers`. Root must pass it. |
| `-require-signed` | Refuse anything that is not a signed plan. |
| `-max-signed-age d` | Freshness window, default `24h`. |
| `-strict-preview` | Dry run that rejects blobs (used by `push -preview`). |
| `-apply-dir`, `-cancel-pipe`, `-relayed` | Internal, set by gonf itself. |

- Input is sniffed: `GONF-SIGNED-PLAN/` = signed, `age-encryption.org/v1`
  = sealed, else a GONF-PUSH frame or bare JSONL.
- A plan file must be a regular file and not a symlink. Use `-` for pipes.
- `gonf apply` of a file runs every op in this one process and privilege;
  `elevate` is ignored. Run it under sudo/doas for privileged plans.

## Plans and remote push

> 🦫 **Gonfy says:** A plan is my blueprint. I can hand it over as a file, or carry it across the river over ssh.

### Plan format

```jsonl
{"op":"plan","version":21,"id":"demo"}
{"op":"when_begin","all":[{"fact":"goos","eq":"linux"}]}
{"op":"file","id":"File[${HOME}/.taskrc]","path":"${HOME}/.taskrc","mode":"0640","content_b64":"Li4u","has_content":true}
{"op":"when_end"}
{"op":"command","id":"Command[reload]","name":"reload","bin":"systemctl","args":["--user","daemon-reload"],"deps":["File[/etc/foo]"]}
```

- The header version is the lowest schema that can carry the plan. A plan
  without sensitive ops, keyed lines, pruning glob syncs, service flags,
  noops, `${HOME}` in a ConfigSet path, managed blocks, sync exclusions, enable-only services
  or anything of schema 30 and later (table below) declares 21.
- A destination refuses a newer schema before any change.
- Ops apply in dependency order within each run between `when_*`
  boundaries, parent directories included (see [Shared options](#shared-options));
  ties keep recorded order. Nothing moves across a boundary.
- Failed `when_begin` predicates skip the block. A `require` block refuses
  the whole apply instead, before any change.
- Content up to 512 KiB is inline; larger files and synced trees are blobs
  under `blobs/`.

Schema versions (what an older destination refuses):

| v | Adds |
|---|------|
| 2 | `timer`, `daemon_reload` |
| 3 | `cron`, `service` |
| 4 | `owner`/`group` on filesystem ops |
| 5 | `deps` |
| 6 | `sync_dir.source_dir` |
| 7 | `systemd_timer` |
| 8 | `in` lists on `when_begin` predicates |
| 9 | `file.template`, `template_param` |
| 10 | `package.latest` |
| 11 | change gates on `command`, `service`, `timer` |
| 12 | `file.template_data`, `.Gonf` facts |
| 13 | `user` |
| 14 | `ensure_file`, `add_lines`/`remove_lines` |
| 15 | `package.env` |
| 16 | `file.name` identity |
| 17 | `cron.legacy_command` |
| 18 | `file` validators |
| 19 | `user.manage_home` |
| 20 | `when_begin.require` |
| 21 | `config_set`, `config_set_member` |
| 22 | `sensitive` (only declared when present) |
| 23 | `file.keyed_lines` (only when present) |
| 24 | `sync_dir.glob` (only for a pruning glob sync) |
| 25 | `service.flags`/`has_flags`, `noop` (only when present) |
| 26 | `${HOME}` in `config_set` member paths, `chroot`, `staging_dir` (only when present) |
| 27 | `file.blocks` (`WithBlock`, only when present) |
| 28 | `sync_dir.exclude` (`WithExclude`, only when present) |
| 29 | `service.enable_only` (`WithEnableOnly` on Service, only when present) |
| 30 | `user.manage_shell` (`WithManageShell`, only when present) |
| 31 | `not` on GOOS `when_begin` predicates (`WhenNotOS`) |
| 32 | `stdout_fields` on command guards (`ExpectStdoutFields`, `Sysctls`; only when present) |
| 33 | The additions of v0.28.0, each only when present: `require`; `if_exists`, `parents`; `file.live_validation`, `syntax_check`, rows in `keyed_lines` (`WithKeyedRow`, `Newsyslog`), a validator on line edits, line edits that keep an unnamed mode, owner or group; `stdout_line` and `stdout_empty` on guards; `${HOME}` at the start of a program or argument; `cron.legacy_command` with `absent` |

A `plan.Predicate` with `Not: true` (`"not":true`) negates the complete
GOOS `Eq` or `In` membership test, leaving the other `All` predicates as
AND conditions. `Not: false` or omitted preserves existing positive
matching; an empty `All` remains unconditional. Negation only accepts
`Fact: "goos"`, exactly one non-empty Eq or In form, and supported GOOS
values. Other facts, mixed path/fact forms, empty/unknown values, and a
missing or unsupported destination GOOS are refused. Whole-plan preflight
checks malformed negation even inside inactive blocks before mutation or
shipping; direct apply repeats the check. Only negated guards raise the
header to 31, protecting older destinations from ignoring the field.

`sync_dir.exclude` is an array of relative exclusion patterns with the rules
above. A plan carrying a non-empty list declares schema 28 so older
destinations refuse it before applying; the destination repeats filtering
and protects excluded paths when pruning, even for a supplied blob that
contains excluded entries.

`plan.FilteredBlobStore` is an optional extension of the recording store:
`Store` and `MemoryStore` implement `WriteTreeFiltered(name, src, patterns)`
and `WriteGlobFiltered(name, glob, patterns)`. The ordinary `WriteTree` and
`WriteGlob` methods retain their defaults. `plan.WriteSyncSource(store, name,
sourceDir, sourceGlob, patterns)` chooses glob or tree packaging and requires
the filtered extension for non-empty exclusions; a custom store lacking it
is refused rather than packaging excluded bytes.
`RecordPlan` and plaintext `gonf plan -o dir` apply the same exclusions while
staging tree and glob blobs, before reading excluded file bytes. A failure
while recording removes the staging directory without committing output blobs.

### Pre-flight

`plan.ValidateChunks` refuses, before anything applies or any SSH traffic:

- a `DependsOn` or watch naming no recorded resource;
- a dependency on a later privilege chunk;
- a change watch across chunks;
- a `require` block nested under a non-host-fact condition;
- a malformed negated GOOS predicate, even inside an inactive block;
- a service combining `enable_only` with restart, reload or a change gate.

It runs at record time, in `ApplyChunks`, before every push delivery, and in
`api.Apply`. Executing a single chunk (`gonf apply`, `ApplyPlan`,
`PushPayload`) does not re-run it in full; single-chunk apply still checks
change gates and incompatible enable-only service options before any
mutation. `plan.ValidateServiceEnableOnly(chunks [][]plan.Op)` exposes the
latter check, returning a `plan.Refusal` for any service combining
`EnableOnly` with `Restart`, `Reload` or `IfChanged`.

### Push wire

- `GONF-PUSH/1`: magic, optional gzip+tar of blobs, gzip of the plan JSONL,
  streamed over ssh stdin to `gonf apply -`. Nothing is written to the
  controller's disk.
- The destination stages under `$TMPDIR/gonf-apply/<uid>/`, applies, and
  removes the run dir. Leftovers older than 24h are swept.
- A multi-chunk push with blobs uploads them once into a sticky dir owned by
  the SSH login user. It is removed after a successful push; after a failed
  one the next push of the same plan wipes it.
- `GONF-PUSH/2` adds a `key` line: sensitive blobs read by an elevated
  chunk are sealed to a per-push ephemeral `age1pq` key, uploaded as
  `sealed/<ref>.age`, and the key goes only to that chunk's stdin. The chunk
  decrypts into a private `sealed-run-*` dir and removes it afterwards.
  Needs a remote gonf 0.17.0 or newer; older remotes are refused before
  upload.
- The decompressed plan section is capped at 64 MiB
  (`plan.MaxDecompressedPushPlan`, raisable by an embedder).

### Remote binary sync

Before the first apply chunk, every push probes the remote gonf:

- Missing binary, older `-plan-version` or older `-version` than the
  controller: gonf cross-compiles `git.buetow.org/gonf/cmd/gonf`
  (`go build`, `CGO_ENABLED=0`, so the controller needs Go and the module),
  copies it with `scp`, and installs it at `WithGonfPath` using the host's
  privilege. Later chunks use that path.
- GOOS/GOARCH come from `WithGOOS`/`WithGOARCH`, else `uname -s`/`uname -m`.
  When `uname -m` names a port instead of a CPU (NetBSD `evbarm` on a
  Raspberry Pi), `uname -p` decides.
- One build per platform per run, in a private `$TMPDIR/gonf-cross-*` dir,
  re-verified (inode, owner, mode, SHA-256) before reuse. `$TMPDIR` and its
  ancestors must be owned by you or root and not writable by others
  without the sticky bit. In a rootless container, point `TMPDIR` at a
  directory you own.
- `push -n`, `cluster -n`, `fleet -n` still bootstrap the binary.
- `-preview` never builds or installs: the remote must already report a
  schema, strict-preview capability and release at least as new as the
  controller. It also rejects plans with blobs.
- All `ssh` and `scp` commands of one push to a host share one connection
  (an OpenSSH master with a private control socket, stopped at the end), so
  the host sees one login. gonf keeps one connection per command when you
  pass raw ssh args, when your ssh configuration sets a `ControlPath` for the
  host (your own sharing is used then), when no master can be opened, or with
  `GONF_SSH_SHARE=off` in the environment.
- `api.PushPayload` never installs; it needs a remote gonf 0.16.3 or newer.
- `-cmd-timeout` is forwarded only after probing that the remote binary
  accepts it, per privilege context. If the probe fails the chunk runs with
  the remote default and a warning.

### Timeouts and cancellation

| Knob | Bounds | Default |
|------|--------|---------|
| `-host-timeout` (cluster, fleet) | one host's whole push, all chunks | `10m`, `0` or negative unlimited |
| `gonf push`, `PushTo`, `PreviewTo`, `PushPayload` | the whole push | `10m` when the context has no deadline; not a flag |
| `ConnectTimeout` in the ssh argv | TCP/SSH handshake only | 15s; an explicit `-o ConnectTimeout` in ssh args wins |
| `ServerAliveInterval`/`ServerAliveCountMax` in the ssh argv | a silent network path | 15s x 4, so ssh drops a dead link after about 60s |
| `-cmd-timeout` | one backend command or validator | `5m` |
| elevated local chunk | one sudo/doas re-exec | `10m` (`DefaultChunkTimeout`) |

- These timeouts kill only the local ssh; the remote `gonf apply` has no
  overall timeout of its own.
- A failing host cancels in-flight and not-yet-started hosts across the
  whole fleet; the error reports the abort once. A host killed by its own
  timeout says `(host timeout after ...)`.
- SIGINT, SIGTERM and SIGHUP (unless ignored, so `nohup` works) cancel a
  run: the running command gets SIGTERM, then SIGKILL after 10s, and no
  further op starts. A second signal force-exits the outer gonf, skipping
  cleanup. A `gonf apply` process ignores signals after the first.
- Validators are not stopped by a signal, only by `-cmd-timeout`; their
  result is discarded after an interrupt.
- Cancelling a push kills only the local ssh. The remote apply runs to
  completion.

## Secrets

> 🦫 **Gonfy says:** Secrets live in my cheek pouch on the controller and only come out where a task uses them.

### Resolving

| API | Behaviour |
|-----|-----------|
| `MustSecret(ref) string` | Required, non-empty. Any failure fails the record. |
| `OptionalSecret(ref) (string, bool)` | `("", false)` only for not-found. Every other failure fails the record. |
| `ResolveSecret(ctx, ref) ([]byte, error)` | Returns the typed error instead. Works outside recording. |
| `SecretFile(path, ref, opts...)` | File that is exactly one secret. |
| `SetSecretProvider(p)` | Install a provider. Once, in `main`, before any secret is resolved. |

Secrets resolve on the controller while a body is recorded. Values stay in
clear text in the plan; base64 is not encryption.

### Providers

| Provider | Meaning |
|----------|---------|
| `secret.FileProvider{}` (default) | Reads `secrets/<ref>` below the working directory. Bytes exact. A leading `/` stays inside `secrets/`. Symlinks, escapes and non-regular files are refused. `Dir: "vault"` picks another single directory. |
| `secret.NewSnapshot(p)` | Resolve each reference at most once per process; caches values and not-found. Wrap every non-file provider in it. |
| `secret.NewFallback(primary, secondary)` | Ask `secondary` only when `primary` says not-found. Any other `primary` failure is returned. For migrating one secret at a time. |
| `foostore.New(foostore.Config{Lookup: items})` | Runs the `foostore` binary against a KeePass store. `foostore.Items(map)` maps refs (compared canonically) to `foostore.Field(entry, field)` or `foostore.Attachment(path)`. Unmapped refs are not-found. Both `New` and `Items` return an error to check. |
| `secret.ProviderFunc` | Adapt a function. Implement `Resolve(ctx, secret.Ref) ([]byte, error)`. |

```go
api.SetSecretProvider(secret.NewSnapshot(secret.NewFallback(vault, secret.FileProvider{})))
```

Error kinds (`*secret.Error`, fields `Kind`, `Ref`, `Msg`, `Err`):
`ErrNotFound`, `ErrInvalid`, `ErrUnreadable`, `ErrUnavailable`. Decide with
`secret.IsNotFound(err)` on the returned error, not `errors.Is`;
`secret.KindOf(err)` returns the kind of a top-level `*secret.Error` only
(nil for a wrapped one). A missing `secrets/` directory is `ErrUnavailable`,
so `OptionalSecret` fails instead of silently dropping fragments.

Writing a provider: call it through `secret.Resolve(ctx, p, ref)`, which
turns any unclassified error, a wrapped typed error or one naming another
reference into `ErrUnavailable`, so a broken store never reads as
not-found. `secret.CanonicalRef(ref)` gives the form `FileProvider` reads
(`/a/b`, `\a/b` and `x/../a/b` are all `a/b`); look refs up by it.
`secret.Redacted` is the `[redacted]` replacement string.

foostore details: timeout 30s (`Config.Timeout`), value cap 16 MiB
(`Config.MaxBytes`), binary `foostore` from `PATH` (`Config.Binary`), its
configured store unless `Config.KDBXPath`, no terminal and only `HOME` in
the child environment, passphrase via `kdbx_pass_file` or
`Config.Passphrase` over fd 3. Without `Config.Passphrase`,
`~/.config/foostore.json` must set `kdbx_pass_file`; the pass file must be
`0600` or `0400`.

### Sensitive ops

Every resolved value is remembered. While recording, every string of every
op is scanned for it (verbatim, trimmed, or without a trailing newline):

| Field class | Examples | On a match |
|-------------|----------|-----------|
| payload | content, template data, lines, argv, env, cron command, validator args | op marked `sensitive` |
| identity | IDs, names, paths, link targets, binaries, deps | strong secret: record refused; weak: marked |
| metadata | kind, mode, owner, group, shell | strong: marked; weak: ignored |

- Strong: at least 8 bytes after trimming and not word-like. Secrets under
  4 bytes match only as a whole payload value.
- The usual refusal is an unnamed `Command` whose argv holds a secret: give
  it `WithName`.
- Not scanned: synced trees, transformed values (base64, hashes, splits),
  task names, descriptions, host values. Mark such payloads with
  `WithSensitive`; keep secrets out of names.

What a sensitive op changes:

- `plan -stdout` refuses; `-with-secrets` overrides.
- `plan -redacted` withholds every payload string of the op.
- `plan -o` seals by default when a recipients file exists, else warns.
- On the destination: validator output, template error details, command
  argv and output, package-manager output are withheld (sizes only).
- Debug logs never print content digests.

Controller-side redaction covers log lines, the apply summary, CLI errors,
push summaries, and the relayed output of the elevated child and the remote
gonf (line by line, multi-line secrets included). After the relayed process
exits, output from a lingering descendant is handed to a detached `cat`
after 2s and is not redacted.

Limits: argv is visible in the destination's process list; written files
and crontab lines hold the secret in clear text; Go memory is not zeroed.

## Sealed plans

> 🦫 **Gonfy says:** Seal the blueprint, and only the lodge that holds the key can read it.

Encrypt a plan at rest with [age](https://age-encryption.org), hybrid
post-quantum recipients only.

```text
age-keygen -pq -o ~/.config/gonf/identity
age-keygen -y ~/.config/gonf/identity >> ~/.config/gonf/recipients

gonf plan -o out -seal frontends_nsd                    # out/plan.age
gonf apply -identity ~/.config/gonf/identity out/plan.age
gonf plan -seal -stdout t | ssh host doas gonf apply -identity /etc/gonf/identity -
age -d -i key.txt out/plan.age | gonf apply -           # emergency path
```

| File | Default | Rules |
|------|---------|-------|
| identity | `${XDG_CONFIG_HOME:-$HOME/.config}/gonf/identity` (non-root) | regular file, yours, no group/other bits, no symlink |
| recipients | `${XDG_CONFIG_HOME:-$HOME/.config}/gonf/recipients` | one `age1pq...` per line, `#` comments; yours, not group/other-writable, no symlink |

- The artifact is age over the GONF-PUSH/1 frame. No plan schema change.
  No `plan.jsonl` or `blobs/` is written.
- Recipients: union of `-recipient` and the recipients file. Zero
  recipients is refused, never plaintext. Classic `age1...`, `ssh-...` and
  plugin recipients are refused.
- The report prints each recipient as a short form plus `sha256:`
  fingerprint (full keys with `-verbose`). Check it.
- Seal by default: `plan -o dir` with a sensitive plan and an existing
  recipients file writes `dir/plan.age`. An existing but unusable
  recipients file refuses the plan. `-plaintext` opts out. `-stdout`,
  `-for` and `-sign` still need an explicit `-seal`.
- Applying: the whole decrypted frame (capped at 512 MiB) is read before
  any op runs. Blobs extract into a private `sealed-run-*` dir that is
  removed afterwards; dead owners' leftovers are swept by the next sealed
  apply.
- Output says `decrypted and applied plan.age (N ops)`. Decryption proves
  nothing about who made the file: recipients are public.
- No forward secrecy. Delete artifacts once applied and rotate keys at
  least yearly, when a host is rebuilt, and on suspected compromise.
- Older gonf refuses a sealed file before any op. Check with
  `gonf -sealed-version`.

### Per-host artifacts (`-for`)

```text
ssh rex@blowfish sudo age-keygen -pq -o /etc/gonf/identity   # on the host
# Host("blowfish", ..., WithPlanRecipient("age1pq1..."))     # inventory
gonf plan -o out -seal -for blowfish frontends_nsd            # out/plan-blowfish.age
scp out/plan-blowfish.age rex@blowfish:
ssh rex@blowfish sudo gonf apply -identity /etc/gonf/identity plan-blowfish.age
```

- Records once per host with that host's `ForHosts` selection; seals to the
  host's recipient plus your own recipients.
- Refused before writing anything when a host has no recipient, your own
  recipient set is empty, or two host names sanitize (`[A-Za-z0-9._-]`) to
  the same file name. All artifacts are staged and published together.
- With `-stdout` it must resolve to exactly one host.
- The selection is substring-based: a host whose name is a substring of
  another's ends up in its artifact.
- Generate destination keys on the destination. Never copy a private key.

## Signed plans

> 🦫 **Gonfy says:** My paw print on the blueprint, so the lodge can tell it really came from me.

Ed25519 signature around a sealed artifact. Optional; unsigned `plan.age`
stays valid for interactive apply.

```text
gonf plan-signer-keygen ~/.config/gonf/signer >> trusted-signers-for-hosts
gonf plan -o out -seal -sign ~/.config/gonf/signer frontends_nsd
gonf apply -identity id -trusted-signers /etc/gonf/signers -require-signed out/plan.age
gonf plan-verify -trusted-signers f out/plan.age | age -d -i key | gonf apply -
```

| File | Format | Rules |
|------|--------|-------|
| signer | `GONF-SIGNER-SECRET-ED25519 <base64 seed>` line, created `0600` | yours, no group/other bits; no default path |
| trusted-signers | `gonf-signer-ed25519 <base64 key> [label]` per line, `#` comments | yours, not group/other-writable, no symlink; at least one entry |

- Envelope: `GONF-SIGNED-PLAN/1`, key, signature, `signed-at <RFC 3339 UTC>`,
  then the `plan.age` bytes. The signature covers the magic, the time and
  the ciphertext.
- `-sign` needs `-seal`. With `-for` every host's artifact is signed
  separately. The report adds `signed <time>` and the signer fingerprint.
- Verification order on apply: sniff, load trusted signers, verify the
  signature, check freshness, and only then decrypt. Any failure: exit 1,
  nothing decrypted.
- A signed plan is always verified, flags or not. Root must pass
  `-trusted-signers`.
- Freshness: refused when `signed-at` is older than `-max-signed-age`
  (default 24h) or more than 5 minutes in the future.
- `-require-signed` refuses unsigned `plan.age`, `plan.jsonl`, push frames
  and bare JSONL. With only `-trusted-signers`, unsigned input applies with
  a warning.
- Small-order and non-canonical keys are refused. Revoke a signer by
  removing its line on each destination. Re-sealing needs a new signature.
- Older gonf (before 0.18.0) refuses a signed file. Check with
  `gonf -signed-version`.
- Not provided: anti-replay counters, threshold signing, any unattended
  apply entry point. Sealed plans are applied only by an operator choosing
  the file.

## Error handling

| Class | When | What happens |
|-------|------|--------------|
| declaration error | DSL misuse: duplicate names or IDs, bad option values or combinations, unsupported option, bad companions, failed `Must*` lookups, `ForHosts` misuse, `SetSecretProvider` misuse | Reported, the constructor returns an inert value, the recipe keeps running so later errors are still checked. |
| record error | unknown task, cycle, packaging failure, dangling or cross-chunk deps, failing aggregate member or nested `Run`, secret failure | `RecordPlan`/`Run`/push fail; nothing is applied or pushed; temp dirs removed. |
| push refusal | opaque-only task in a pushed plan, `-privilege=none` with elevated ops | Returned before any SSH traffic. |
| apply error | a resource fails on the destination | Returned up to the CLI, exit 1, cleanup runs. |

- The first declaration error wins and carries the recipe line
  (`declared at <file:line>`).
- Inside a recording it fails that record. Outside, it is sticky for the
  process: `RecordPlan`, `Run`, `Apply` and every CLI invocation
  (`-list` and `-version` included) refuse with it, exit 1.
- `resource.ResetDeclarationError()` clears the sticky error and returns
  it. Safe to continue after a duplicate ID. After a failed secret lookup a
  resource already holds the empty value: also call
  `resource.ResetRepository()` and declare everything again.
- `api.Apply` refuses after any failed record until a later record
  succeeds.
- Library code never exits the process; only `cli.CLI()`'s caller does.

> 🦫 **Gonfy's tip:** find the class first. A declaration error names the
> recipe line; a record error or push refusal means nothing was changed
> yet; only an apply error happened at the lodge.

## Go API

> 🦫 **Gonfy says:** For beavers who like to build their own tools: the library behind the CLI.

| API | Meaning |
|-----|---------|
| `cli.Main()` | The full CLI, exiting with its code; the last line of `main`. |
| `cli.CLI() int` | The same, returning the exit code instead. |
| `Run`, `RunContext` | Record and apply. |
| `RecordPlan(id, dir, tasks...)` | Record into `dir` with the output-directory rules. |
| `RecordPlanTo(id, store, tasks...)` | Record into a caller-owned `plan.BlobStore`. |
| `RecordPlanForHost(host, id, store, tasks...)` | Record with one host's `ForHosts` selection. |
| `RecordPlanDeferred(id, dir, tasks...)` | Check `dir` like `RecordPlan`, record into memory and return a `*DeferredPlan` (`Ops`, `Blobs`); write nothing until you seal it or call `CommitBlobs()` (how `plan -o` decides on sealing after recording). |
| `ApplyPlan`, `ApplyPlanContext` | Apply one chunk (no pre-flight, no privilege split). |
| `ApplyChunks`, `ApplyChunksContext` | Apply a recorded plan with the privilege split. |
| `Apply()` | Apply resources registered outside tasks, through the plan engine, with the privilege split. |
| `PushTo`, `PushToContext`, `PushHost`, `PushCluster`, `PushClusterRun`, `PushFleet`, `PushFleetRun` | Push. `PushToContext` takes a context; `PushClusterRun`/`PushFleetRun` take a context, plan id (`""` for the default), parallelism override (`> 0`) and host timeout (`<= 0` unlimited). |
| `PreviewTo`, `PreviewToContext`, `PreviewHost`, `PreviewClusterRun`, `PreviewFleetRun` | Strict preview. |
| `PushTarget{User, Host, Port, Identity, ExtraSSH, Privilege, GOOS, GOARCH, GonfPath}` | One SSH destination for `PushTo`/`PreviewTo`/`PushPayload`; `Host` may be `user@host`. |
| `PushPayload`, `PushPayloadContext` | Ship an encoded payload as one chunk. |
| `RefuseOpaqueOnlyPush(action)` | After your own `RecordPlanTo`, refuse a plan with an opaque-only task before shipping it, as the push functions do. |
| `SetCommandTimeout`, `SetPrivilege`, `SetProfileOverride` | Programmatic forms of the flags; `CommandTimeout()`, `Privilege()`, `ProfileOverride()` read them back. |
| `Activate(facts)` | Re-evaluate opaque `When` predicates against `facts` (recording, `Tasks` and `Matching` activate with `DetectFacts()` when nothing has yet). |
| `HostPlanRecipient(name)`, `PlanRecipientTargetHosts(name)` | A host's `WithPlanRecipient`, and the hosts `plan -seal -for name` would seal for (host, cluster, then fleet). |
| `RedactSecrets(s)`, `SensitiveOpNames(ops)`, `EncodeRedactedPreview(ops)` | Redaction helpers; the last is the `plan -redacted` output. |
| `ModeToWire(m)`, `ModeToFlags(m)` | A mode as the plan writes it, and raw octal set-id/sticky bits as `os.FileMode` flags. |
| `ResetTasks`, `ResetInventory`, `ResetForTest` | Clear registries. |

Record one plan at a time: recording is single-goroutine.

## Build and test

> 🦫 **Gonfy says:** Before I trust a new tool, I test it on a practice dam.

```text
go build ./...
go install ./cmd/gonf            # or: mage install
go test ./...
mage test                        # go test -race -shuffle=on -v -count=1 ./...
mage lint                        # gofmt check, go vet, staticcheck
```

Live tests are opt-in: `GONF_RUN_TIMER_TESTS=1`, `GONF_RUN_CRON_TESTS=1`,
`GONF_RUN_BSD_SERVICE_TESTS=1` (see the resource docs in
[design/](design/README.md)).

BSD CI runs `.github/ci/bsd-test.sh` with the exact Go release from the
`go X.Y.Z` directive in `go.mod`, downloading it when needed. This also
selects that release when the VM's packaged Go is newer, keeping compiler
export data compatible with the pinned `golang.org/x/tools` used by tests.
The script refuses a missing or non-release Go directive.

## Release checklist

> 🦫 **Gonfy says:** Before a new lodge opens, I walk every item on this list.

- [ ] Bump `internal.Version`. In the same commit, update the version and
      schema lines in [design/conf-rex-gaps.md](design/conf-rex-gaps.md)
      and add the [CHANGELOG](../CHANGELOG.md) entry.
- [ ] If `plan.CurrentVersion` moved, add the schema paragraph to
      [design/plan.md](design/plan.md) and the row to the schema table
      above.
- [ ] Grep the docs for "unreleased" and dev branch names; re-wrap any
      paragraph edited with `sed`.
- [ ] Run `gofmt -l .`, `go build ./...`, `go vet ./...`,
      `go test -race -shuffle=on -count=1 ./...`, `go tool staticcheck ./...`.
- [ ] Tag only after the doc edits are on the tagged branch, with the
      CHANGELOG entry as the annotated tag message. A pushed tag cannot be
      fixed.

## Disposable end-to-end verification

[examples/dsl-e2e](../examples/dsl-e2e/README.md) exercises the new DSL helpers
through real recording, packaging and CLI application. The Python verifier
uses a private temporary lodge and checks source filtering, dry-run without
writes, dependency ordering, destination guards, repeated convergence,
included drift repair, excluded-path preservation and required-source refusal.
Its optional remote tasks use a separate receiver binary and disposable
account/service names; the fixture README documents setup and cleanup.
