# The gonf tutorial

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../assets/logo-dark.svg">
  <img src="../../assets/logo-light.svg" alt="Gonfy, the gonf beaver" width="120" align="right">
</picture>

A step-by-step book about gonf, from a first recipe to sealed plans pushed to
a fleet, with Gonfy the beaver as your guide. Every chapter builds a small
recipe, runs it, and shows the real commands and their output. Each section ends with links into the
[reference](../reference.md), which has every option and every sharp edge.

![How gonf works: your gonf records a plan on the controller, and destinations apply it](img/overview.svg)

## Meet Gonfy

Gonfy is gonf's mascot, a small beaver in a yellow hard hat. Beavers build
their lodge to a plan and patch it whenever the river moves a stick, which
is exactly what gonf does with your machines: declare the lodge, then
converge it again and again. Gonfy shows up in every chapter with a tip
(look for 🦫), and the example recipes manage his things: his portrait, his
lodge's message of the day, his start page and even a `gonfy` user account.

## Chapters

| # | Chapter | You learn |
|---|---------|-----------|
| 1 | [How gonf works](01-how-gonf-works.md) | Why configuration management, recipes, tasks, resources, plans, controller and destination |
| 2 | [Your first recipe](02-first-recipe.md) | A Go module, `-list`, dry runs, applying, idempotence |
| 3 | [Files, directories and links](03-files.md) | `File`, `Dir`, tree and glob syncs, pruning, `Symlink`, `EnsureFile`, `Script`, `IfExists`, shorthand helpers such as `InstallFile` and `GitGlobal` |
| 4 | [Editing and validating files](04-editing-files.md) | Owned lines, keyed lines and rows, shell variables, blocks, validators, live checks, `ConfigSet`, sets in a chroot |
| 5 | [Templates](05-templates.md) | Destination templates, facts, `.Data`, `RenderTemplate`, `WithContentFrom` |
| 6 | [Commands and change gates](06-commands.md) | `Command`, `Sh`, guards, `Require`, `OnChange` and what a failed run leaves to do, `DependsOn`, `Noop` |
| 7 | [Packages, services, timers, cron and users](07-system-resources.md) | The system resources and how to preview them, your own systemd units, entries in shared BSD files |
| 8 | [Organizing tasks](08-organizing-tasks.md) | `RegisterMethods`, companions, `gonf-desc`, aggregates, aliases, `Needs`, `Run` in a body |
| 9 | [Guards and facts](09-guards.md) | `WhenLinux`, `WhenProfile`, hostname and path guards, opaque predicates |
| 10 | [Privilege](10-privilege.md) | `Privileged`, `RequiresRoot`, root permissions, sudo and doas |
| 11 | [Plans](11-plans.md) | `gonf plan`, the plan format, blobs, `gonf apply` |
| 12 | [Inventory and remote hosts](12-remote.md) | Hosts, clusters, fleets, per-host data, `push`, `cluster`, `fleet`, `OnCluster` and `WithCluster` |
| 13 | [Secrets](13-secrets.md) | Secret providers, `MustSecret`, `SecretFile`, sensitive plans |
| 14 | [Sealed and signed plans](14-sealed-signed.md) | age encryption, signer keys, verified apply, one sealed plan per host |
| 15 | [When things go wrong](15-troubleshooting.md) | Error classes, push refusals, exit codes, Ctrl-C, timeouts, `-verbose` |
| 16 | [A web fleet](16-web-fleet.md) | Everything together: httpd on three Linux front ends |
| 17 | [gonf from Go](17-go-api.md) | `RunContext`, `RecordPlanTo`, `PushTo` and the rest of the Go API, every subcommand |

## Shortcuts beside the original recipes

These additions keep the earlier recipes available and show the shorter form
or the extra policy beside them:

| Goal | Start here | Example package |
|------|------------|-----------------|
| Own several shell settings | [Bulk shell variables](04-editing-files.md#owning-parts-of-a-file) | `ch04-editing` (`shellvars`) |
| Share options across task structs | [Registration groups](08-organizing-tasks.md#sharing-registration-options) | `ch08-group` |
| Manage persistent and live kernel settings | [Sysctls](07-system-resources.md#persistent-and-live-kernel-settings) | `ch07-sysctls` |
| Check controller checkouts before packaging | [Optional and required sources](03-files.md#optional-and-required-controller-sources) | `ch03-controller-sources` |
| Keep private files out of a sync | [Sync exclusions](03-files.md#keeping-parts-of-a-source-tree-out-of-a-sync) | `ch03-exclusions` |
| Enable services while another tool owns runtime state | [Boot policy](07-system-resources.md#leaving-runtime-state-to-gonfy) | `ch07-system` (`boot-policy`) |
| Converge an existing account's shell | [Managed login shells](07-system-resources.md#managing-gonfys-existing-login-shell) | `ch07-system` (`shell-account`) |
| Exclude destination operating systems | [Negated OS guards](09-guards.md#excluding-an-os) | `ch09-not-os` |
| Install a script and its directory, syntax checked | [Installing a script](03-files.md#installing-a-script) | `ch03-scripts` (`scripts`) |
| Manage a file only where it exists | [`IfExists`](03-files.md#installing-a-script) | `ch03-scripts` (`diary`) |
| Own a row of a table | [Keyed rows](04-editing-files.md#owning-a-row-of-a-table) | `ch04-live` (`table`) |
| Check a fragment with the file that includes it | [Live validation](04-editing-files.md#check-a-fragment-where-it-lives) | `ch04-live` (`rooms`) |
| Stop a run on a host that is not ready | [`Require`](06-commands.md#first-run) | `ch06-commands` |
| Install systemd units and activate them | [`SystemdUnits`](07-system-resources.md#more-options-previewed) | `ch07-system` (`extras`) |
| Own settings in `rc.conf`, `loader.conf`, `newsyslog.conf` | [Shared BSD files](07-system-resources.md#entries-in-shared-bsd-files) | `ch07-system` (`bsd-files`) |

From `docs/tutorial/examples`, build a named package with
`go build -o gonf ./ch08-group`, for example, then follow its chapter.
Choose one alternative task where two examples manage the same resource.
For plans and remote hosts, check the
[compatibility table](11-plans.md#write-a-plan) before applying the new options.

## How to follow along

You need Go and a Linux, macOS or BSD machine. Chapter 2 starts a recipe
module of your own. From chapter 3 on, every chapter's recipe is in
[examples/](examples/), so you can also run them from a gonf checkout:

```text
$ git clone https://github.com/snonux/gonf
$ cd gonf/docs/tutorial/examples
$ go build -o gonf ./ch03-files
$ ./gonf -list
```

The examples write below `~/gonf-tutorial`, except where a chapter says it
needs root. Most outputs in this book were captured on a Linux machine named
`vm`, with `HOME=/home/paul`; the added examples state when they use a
temporary home instead. Your timestamps, host name and paths will
differ. A line `[exit status 1]` in an output marks a command that exited
with that status; it is not printed by the command itself.

The examples are compiled by gonf's CI together with the rest of the
module, so they keep up with the DSL.

Your tasks are compiled into your gonf. After you change a recipe, run
`go build` again before the next `./gonf`, or the old binary runs the old
tasks. Only the controller needs the rebuild: remote hosts receive plans,
not your recipe.
