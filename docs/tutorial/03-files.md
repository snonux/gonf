# 3. Files, directories and links

Most configuration is files. This chapter builds a small tree below
`~/gonf-tutorial`: inline content, copied files, a synced directory tree,
files picked by a wildcard pattern (a glob such as `bin/*`), links, files
created only once, and a file that must be gone. A second task tries the
shorthand helpers.

> 🦫 **Gonfy says:** I carry sticks from the riverbank to the lodge. The riverbank is the controller, where `Home` and `WithSource` read. The lodge is the destination, where `DestHome` points.

## The recipe

```go
// Command gonf manages files, directories and links (tutorial chapter 3).
package main

import (
	//lint:ignore ST1001 recipes use the unqualified gonf DSL.
	. "git.buetow.org/gonf/api"
	"git.buetow.org/gonf/cli"
)

func main() {
	Task("files", "Files, directories and links under ~/gonf-tutorial", files)
	Task("toolbox", "More file helpers under ~/gonf-tutorial/toolbox", toolbox)
	Task("git", "Gonfy's global git settings", git)
	Task("cleanup", "Remove what the files task created", cleanup)
	cli.Main()
}

func files() {
	base := DestHome("gonf-tutorial")

	// A directory, then a file with inline content inside it. gonf orders
	// the file after its parent directory on its own.
	Dir(base, WithMode(0o755))
	File(base+"/motd", WithContent("Welcome to Gonfy's lodge!\n"), WithMode(0o644))

	// Copy a file from the recipe's working directory (the controller).
	File(base+"/bashrc", WithSource("assets/dotfiles/bashrc"), WithMode(0o644))
	File(base+"/gonfy.txt", WithSource("assets/gonfy.txt"), WithMode(0o644))

	// Mirror a whole directory tree, removing anything not in the source.
	Dir(base+"/vim", WithSource("assets/dotfiles/vim"), WithPrune, WithFileMode(0o644))

	// Install every file matching a glob, by basename.
	SyncDir(base+"/bin", "assets/bin/*", WithMode(0o755), WithFileMode(0o755))

	// Links: a symlink, and one that only exists when its target does.
	Symlink(base+"/vimrc", base+"/vim/vimrc")
	LinkIfExists(base+"/gitconfig", DestHome(".gitconfig"))

	// Create once, never overwrite: good for files a program edits later.
	EnsureDir(base+"/state", WithMode(0o700))
	EnsureFile(base+"/state/notes.txt", WithMode(0o600))

	// Make sure something is gone.
	NoFile(base + "/old.conf")
}

func toolbox() {
	box := DestHome("gonf-tutorial/toolbox")
	Dir(box, WithMode(0o755))

	// InstallFile is File with WithSource, and the default mode 0640.
	InstallFile(box+"/gonfy.txt", "assets/gonfy.txt", WithMode(0o644))

	// Dirs, Files and Links declare several paths with the same options.
	Dirs(List(box+"/logs", box+"/cache"), WithMode(0o755))

	// SyncDir spelled as Dir: the same glob sync, with Dir's defaults.
	Dir(box+"/scripts", WithSourceGlob("assets/bin/*"), WithFileMode(0o755))

	// One LinkIfExists per name and target pair, below one directory.
	SymlinkMap(box, "portrait", box+"/gonfy.txt", "gitconfig", DestHome(".gitconfig"))
}

func git() {
	// One "git config --global" command per key and value pair, skipped
	// when git already has that value.
	GitGlobal("user.name", "Gonfy", "init.defaultBranch", "main")
}

func cleanup() {
	NoDir(DestHome("gonf-tutorial"), WithPrune)
}
```

The source paths (`assets/...`) are relative to the directory you run
`./gonf` from, here `docs/tutorial/examples`:

```text
assets/
├── bin/            disk, load
├── gonfy.txt       Gonfy's portrait
└── dotfiles/
    ├── bashrc
    └── vim/        vimrc, colors/tutorial.vim
```

## Sources live on the controller, targets on the destination

`WithSource("assets/dotfiles/bashrc")` is read **while recording**, on the
controller, and its bytes go into the plan. The target path is used **while
applying**, on the destination. That is why targets use `DestHome`:

| Helper | Expands to | Use it for |
|--------|------------|------------|
| `DestHome("x")` | `${HOME}/x`, expanded on the destination when the plan applies | targets |
| `Home("x")` | the controller's `$HOME/x`, right now | sources |

For a local run both are the same directory. They differ once you push to
another host (chapter 12), so get the habit now.

Reference: [Body-level guards and helpers](../reference.md#body-level-guards-and-helpers).

## Run it

> 🦫 **Gonfy says:** Always look before you gnaw: `-n` shows every change and makes none.

Build your gonf and preview it with `-n` on a fresh home first:

```text
$ go build -o gonf ./ch03-files
$ ./gonf -list
cleanup	Remove what the files task created
files	Files, directories and links under ~/gonf-tutorial
git	Gonfy's global git settings
toolbox	More file helpers under ~/gonf-tutorial/toolbox
$ ./gonf -n files
2026/09/26 09:23:54 dry-run: would create directory /home/paul/gonf-tutorial
2026/09/26 09:23:54 dry-run: would update /home/paul/gonf-tutorial/motd
2026/09/26 09:23:54 dry-run: would update /home/paul/gonf-tutorial/bashrc
2026/09/26 09:23:54 dry-run: would update /home/paul/gonf-tutorial/gonfy.txt
2026/09/26 09:23:54 dry-run: would create directory /home/paul/gonf-tutorial/vim
2026/09/26 09:23:54 dry-run: would create directory /home/paul/gonf-tutorial/vim/colors
2026/09/26 09:23:54 dry-run: would update /home/paul/gonf-tutorial/vim/colors/tutorial.vim
2026/09/26 09:23:54 dry-run: would update /home/paul/gonf-tutorial/vim/vimrc
2026/09/26 09:23:54 dry-run: would create directory /home/paul/gonf-tutorial/bin
2026/09/26 09:23:54 dry-run: would update /home/paul/gonf-tutorial/bin/disk
2026/09/26 09:23:54 dry-run: would update /home/paul/gonf-tutorial/bin/load
2026/09/26 09:23:54 dry-run: symlink /home/paul/gonf-tutorial/vimrc target "/home/paul/gonf-tutorial/vim/vimrc" does not exist yet; the apply refuses it unless an earlier resource creates it
2026/09/26 09:23:54 dry-run: would create symlink /home/paul/gonf-tutorial/vimrc -> /home/paul/gonf-tutorial/vim/vimrc
2026/09/26 09:23:54 dry-run: would create directory /home/paul/gonf-tutorial/state
2026/09/26 09:23:54 dry-run: would update /home/paul/gonf-tutorial/state/notes.txt
summary: 2 ok, 0 changed, 0 skipped, 14 would-change
```

The dry run changes nothing, so the `vimrc` link's target `vim/vimrc` does
not exist yet when the link is checked. gonf notes that an earlier resource
of the same run may create it and previews the link as `would-change`. The
real apply still refuses a symlink whose target is missing when it gets to
it, so a typo in a target fails the run instead of leaving a dangling link.
A trailing `/` tells the system to expect a directory. Gonfy can link to
`vim/` this way, but `vim/vimrc/` would fail because `vimrc` is a file.

Now apply it:

```text
$ ./gonf files
2026/09/26 09:23:54 created directory /home/paul/gonf-tutorial
2026/09/26 09:23:54 updated /home/paul/gonf-tutorial/motd
2026/09/26 09:23:54 updated /home/paul/gonf-tutorial/bashrc
2026/09/26 09:23:54 updated /home/paul/gonf-tutorial/gonfy.txt
2026/09/26 09:23:54 created directory /home/paul/gonf-tutorial/vim
2026/09/26 09:23:54 created directory /home/paul/gonf-tutorial/vim/colors
2026/09/26 09:23:54 updated /home/paul/gonf-tutorial/vim/colors/tutorial.vim
2026/09/26 09:23:54 updated /home/paul/gonf-tutorial/vim/vimrc
2026/09/26 09:23:54 created directory /home/paul/gonf-tutorial/bin
2026/09/26 09:23:54 updated /home/paul/gonf-tutorial/bin/disk
2026/09/26 09:23:54 updated /home/paul/gonf-tutorial/bin/load
2026/09/26 09:23:54 created symlink /home/paul/gonf-tutorial/vimrc -> /home/paul/gonf-tutorial/vim/vimrc
2026/09/26 09:23:54 created directory /home/paul/gonf-tutorial/state
2026/09/26 09:23:54 updated /home/paul/gonf-tutorial/state/notes.txt
summary: 2 ok, 14 changed, 0 skipped, 0 would-change
```

`Dir`, `SyncDir` and `EnsureDir` are parents of the files inside them, so
gonf creates them first without a `DependsOn`. Run it again and everything
is `ok`:

```text
$ ./gonf files
summary: 16 ok, 0 changed, 0 skipped, 0 would-change
$ find ~/gonf-tutorial | sort
/home/paul/gonf-tutorial
/home/paul/gonf-tutorial/bashrc
/home/paul/gonf-tutorial/bin
/home/paul/gonf-tutorial/bin/disk
/home/paul/gonf-tutorial/bin/load
/home/paul/gonf-tutorial/gonfy.txt
/home/paul/gonf-tutorial/motd
/home/paul/gonf-tutorial/state
/home/paul/gonf-tutorial/state/notes.txt
/home/paul/gonf-tutorial/vim
/home/paul/gonf-tutorial/vim/colors
/home/paul/gonf-tutorial/vim/colors/tutorial.vim
/home/paul/gonf-tutorial/vim/vimrc
/home/paul/gonf-tutorial/vimrc
$ readlink ~/gonf-tutorial/vimrc
/home/paul/gonf-tutorial/vim/vimrc
$ cat ~/gonf-tutorial/gonfy.txt
     __         __
    /  \.-"""-./  \
    \    -   -    /
     |   o   o   |      Hi, I'm Gonfy the beaver!
     \  .-'''-.  /      I keep this lodge converged.
      '-\__Y__/-'
          [||]
```

## Drift: pruning, removal and repair

> 🦫 **Gonfy says:** Twigs in the wrong room get swept out, and the stick that must not be there gets pulled.

Drop some twigs into the synced tree as a stray file, recreate the file that must be absent,
and loosen a mode:

```text
$ echo twigs > ~/gonf-tutorial/vim/stray.txt; echo old > ~/gonf-tutorial/old.conf; chmod 600 ~/gonf-tutorial/motd
$ ./gonf -n files
2026/09/26 09:23:54 dry-run: would prune /home/paul/gonf-tutorial/vim/stray.txt
2026/09/26 09:23:54 dry-run: would remove /home/paul/gonf-tutorial/old.conf
summary: 15 ok, 0 changed, 0 skipped, 2 would-change
$ stat -c '%a %n' /home/paul/gonf-tutorial/motd
600 /home/paul/gonf-tutorial/motd
$ ./gonf files
2026/09/26 09:23:54 pruned /home/paul/gonf-tutorial/vim/stray.txt
2026/09/26 09:23:54 removed /home/paul/gonf-tutorial/old.conf
summary: 15 ok, 2 changed, 0 skipped, 0 would-change
$ stat -c '%a %n' /home/paul/gonf-tutorial/motd
644 /home/paul/gonf-tutorial/motd
```

- `WithPrune` on the tree sync removes `stray.txt`: the destination mirrors
  the source.
- `NoFile` removes `old.conf`.
- The wrong mode on `motd` is repaired back to `0644`. A metadata-only
  repair counts as `ok`, not `changed`, so it does not fire change gates
  (chapter 6).

`cleanup` removes the whole tree:

```text
$ ./gonf cleanup
2026/09/26 09:23:54 removed /home/paul/gonf-tutorial
summary: 0 ok, 1 changed, 0 skipped, 0 would-change
```

## What the plan carries

Every run records the task into a plan before applying it (chapter 1).
`plan -redacted` prints that plan for reading, with secret values masked,
and changes nothing. From here on each chapter shows the plan of its
example, so you can see what reaches the destination:

```text
$ ./gonf plan -redacted files
{"op":"plan_preview","version":21,"id":"plan"}
{"op":"dir","id":"Directory[${HOME}/gonf-tutorial]","path":"${HOME}/gonf-tutorial","mode":"0755"}
{"op":"file","id":"File[${HOME}/gonf-tutorial/motd]","path":"${HOME}/gonf-tutorial/motd","mode":"0644","content_b64":"V2VsY29tZSB0byBHb25meSdzIGxvZGdlIQo=","has_content":true}
{"op":"file","id":"File[${HOME}/gonf-tutorial/bashrc]","path":"${HOME}/gonf-tutorial/bashrc","mode":"0644","content_b64":"IyB+Ly5iYXNocmMgbWFuYWdlZCBieSBnb25mCiMgR29uZnkgc2F5czogZG90ZmlsZXMgYXJlIGxvZGdlcywga2VlcCB0aGVtIGNvbnZlcmdlZApleHBvcnQgRURJVE9SPXZpbQphbGlhcyBsbD0nbHMgLWwnCg==","has_content":true}
{"op":"file","id":"File[${HOME}/gonf-tutorial/gonfy.txt]","path":"${HOME}/gonf-tutorial/gonfy.txt","mode":"0644","content_b64":"ICAgICBfXyAgICAgICAgIF9fCiAgICAvICBcLi0iIiItLi8gIFwKICAgIFwgICAgLSAgIC0gICAgLwogICAgIHwgICBvICAgbyAgIHwgICAgICBIaSwgSSdtIEdvbmZ5IHRoZSBiZWF2ZXIhCiAgICAgXCAgLi0nJyctLiAgLyAgICAgIEkga2VlcCB0aGlzIGxvZGdlIGNvbnZlcmdlZC4KICAgICAgJy1cX19ZX18vLScKICAgICAgICAgIFt8fF0K","has_content":true}
{"op":"sync_dir","id":"Directory[${HOME}/gonf-tutorial/vim]","path":"${HOME}/gonf-tutorial/vim","mode":"0750","file_mode":"0644","blob":"blobs/vim-e0196428","source_dir":"assets/dotfiles/vim","prune":true}
{"op":"sync_dir","id":"Directory[${HOME}/gonf-tutorial/bin]","path":"${HOME}/gonf-tutorial/bin","mode":"0755","file_mode":"0755","blob":"blobs/bin-6a4cd2c0","source_dir":"assets/bin","glob":true}
{"op":"link","id":"Symlink[${HOME}/gonf-tutorial/vimrc]","path":"${HOME}/gonf-tutorial/vimrc","symlink":"${HOME}/gonf-tutorial/vim/vimrc"}
{"op":"link_if_exists","id":"LinkIfExists[${HOME}/gonf-tutorial/gitconfig]","path":"${HOME}/gonf-tutorial/gitconfig","target":"${HOME}/.gitconfig"}
{"op":"ensure_dir","id":"EnsureDir[${HOME}/gonf-tutorial/state]","path":"${HOME}/gonf-tutorial/state","mode":"0700"}
{"op":"ensure_file","id":"EnsureFile[${HOME}/gonf-tutorial/state/notes.txt]","path":"${HOME}/gonf-tutorial/state/notes.txt","mode":"0600"}
{"op":"file","id":"File[${HOME}/gonf-tutorial/old.conf]","path":"${HOME}/gonf-tutorial/old.conf","mode":"0640","absent":true}
wrote redacted preview to stdout (12 ops, 0 secret-bearing; not a plan, cannot be applied)
```

Read it one line at a time: each line is an op (one operation for the
destination to carry out) with the resource `id` you saw in the summaries.
`${HOME}` is still a placeholder, because `DestHome` is expanded on the
destination. Content travels as `content_b64` (base64), while a synced tree
such as `vim` travels as a `blob` next to the plan. `LinkIfExists`,
`EnsureDir` and `EnsureFile` are ops of their own because the destination
decides what they do. Chapter 11 covers the format in full.

## Shorthand helpers: the toolbox task

> 🦫 **Gonfy says:** A good toolbox saves trips to the riverbank. Each helper here is a short way to write something you already know.

The `toolbox` task uses helpers that record the same resources as the long
forms above:

- `InstallFile(dst, src)` is `File(dst, WithSource(src))`, with mode `0640`
  unless you pass `WithMode`.
- `Dirs`, `Files` and `Links` take a list of paths and give every path the
  same options. `Dir(List(...))` does the same.
- `Dir(dst, WithSourceGlob(glob))` is the glob sync that `SyncDir` wraps.
  Only the default modes differ: `Dir` makes the directory `0750`,
  `SyncDir` makes it `0700`, and both copy files as `0640`.
- `SymlinkMap(parent, name, target, ...)` takes name and target pairs and
  declares one `LinkIfExists` per pair, below `parent`. For a relative
  target such as `gonfy.txt`, gonf looks in the link's own directory
  and keeps the relative name in the symlink. If Gonfy lacks permission
  to look up the target, gonf reports the error and leaves the destination
  alone. Only a missing target triggers removal. If `current` points to
  `lodge/room`, a link named `current/../portrait` goes in `lodge`.
  The filesystem follows `current` before stepping up one directory.

```text
$ ./gonf toolbox
2026/09/30 04:12:19 created directory /home/paul/gonf-tutorial/toolbox
2026/09/30 04:12:19 updated /home/paul/gonf-tutorial/toolbox/gonfy.txt
2026/09/30 04:12:19 created directory /home/paul/gonf-tutorial/toolbox/logs
2026/09/30 04:12:19 created directory /home/paul/gonf-tutorial/toolbox/cache
2026/09/30 04:12:19 created directory /home/paul/gonf-tutorial/toolbox/scripts
2026/09/30 04:12:19 updated /home/paul/gonf-tutorial/toolbox/scripts/disk
2026/09/30 04:12:19 updated /home/paul/gonf-tutorial/toolbox/scripts/load
2026/09/30 04:12:19 created symlink /home/paul/gonf-tutorial/toolbox/portrait -> /home/paul/gonf-tutorial/toolbox/gonfy.txt
summary: 1 ok, 8 changed, 0 skipped, 0 would-change
$ ./gonf toolbox
summary: 9 ok, 0 changed, 0 skipped, 0 would-change
$ ls -F ~/gonf-tutorial/toolbox
cache/
gonfy.txt
logs/
portrait@
scripts/
```

`portrait` became a link because `gonfy.txt` exists by the time the link is
checked. There is no `~/.gitconfig` on this machine, so there is no
`gitconfig` link: that is the `1 ok` in the first summary.

`GitGlobal(key, value, ...)` is another helper that takes pairs. It
declares one `git config --global` command per pair, named `git.<key>`,
with a guard that skips it when git already prints that value. The `git`
task changes your real `~/.gitconfig`, so here is only its dry run:

```text
$ ./gonf -n git
2026/09/30 04:12:19 dry-run: would run git config --global user.name Gonfy
2026/09/30 04:12:19 dry-run: would run git config --global init.defaultBranch main
summary: 0 ok, 0 changed, 0 skipped, 2 would-change
```

Your own helpers can take pairs the same way: `EachKV(list, fn)` calls
`fn(key, value)` for each pair and refuses a list of odd length.

Reference: [Body-level guards and helpers](../reference.md#body-level-guards-and-helpers).

## Installing a script

> 🦫 **Gonfy says:** I knock on every stick before I carry it home. A hollow one stays on the riverbank.

An executable needs the same things every time: mode `0755`, a directory to
live in, and no typo in it. `Script(path, src)` takes care of all three. It
has a recipe of its own, with a second task for a file that may not exist:

```go
// Command gonf installs scripts, and looks after files that may not be there
// (tutorial chapter 3).
package main

import (
	"os"

	//lint:ignore ST1001 recipes use the unqualified gonf DSL.
	. "git.buetow.org/gonf/api"
	"git.buetow.org/gonf/cli"
)

func scripts() {
	src := "assets/bin/disk"
	if other := os.Getenv("DISK_SCRIPT"); other != "" {
		src = other
	}
	// Mode 0755, the missing directories above it created, and the syntax
	// checked by the shell named in its first line.
	Script(DestHome("gonf-tutorial/scripts/disk"), src)
}

func diary() {
	// Nobody else reads Gonfy's diary. A lodge without one does not get one.
	EnsureFile(DestHome("gonf-tutorial/diary.txt"), WithMode(0o600), IfExists)
}

func main() {
	Task("scripts", "Install Gonfy's disk script", scripts)
	Task("diary", "Keep Gonfy's diary private, where there is one", diary)
	cli.Main()
}
```

Build it from `docs/tutorial/examples` with `go build -o gonf ./ch03-scripts`
and install the script. Then try a broken one:

```text
$ ./gonf scripts
2026/12/24 20:56:49 created directory /home/paul/gonf-tutorial
2026/12/24 20:56:49 created directory /home/paul/gonf-tutorial/scripts
2026/12/24 20:56:49 updated /home/paul/gonf-tutorial/scripts/disk
summary: 0 ok, 1 changed, 0 skipped, 0 would-change
$ ls -l ~/gonf-tutorial/scripts
total 4
-rwxr-xr-x 1 paul paul 18 Dec 24 20:56 disk
$ printf '#!/bin/sh\nif df -h /\n' > /tmp/disk; DISK_SCRIPT=/tmp/disk ./gonf -n scripts
summary: 0 ok, 0 changed, 0 skipped, 0 would-change
error: chunk 0: plan: apply line 2: file /home/paul/gonf-tutorial/scripts/disk: syntax check by /bin/sh failed: exit status 2: validator output: /bin/sh: line 3: syntax error: unexpected end of file from `if' command on line 2
[exit status 1]
```

`Script` is `File` with `WithSource`, `WithMode(0o755)` and two options that
work on every `File`:

- `WithParents` creates the missing directories above the file, with mode
  `0755`. Declare a `Dir` when a directory needs other permissions.
- `WithSyntaxCheck` has the interpreter named in the first line parse the
  script, without running it. One that does not parse is not installed, and
  the old one stays. The check also runs in a dry run, as above.

For a script that is not a file in your repository, combine them yourself:
`File(path, WithContent(s), WithMode(0o755), WithParents, WithSyntaxCheck)`.

The `diary` task uses `IfExists`. It manages the file only when it is
already there, which the destination finds out:

```text
$ ./gonf diary
summary: 0 ok, 0 changed, 1 skipped, 0 would-change
$ echo "Dear diary, the river rose." > ~/gonf-tutorial/diary.txt
$ ./gonf diary
2026/12/24 20:56:49 updated attributes of /home/paul/gonf-tutorial/diary.txt
summary: 0 ok, 1 changed, 0 skipped, 0 would-change
$ stat -c '%a %n' ~/gonf-tutorial/diary.txt
600 /home/paul/gonf-tutorial/diary.txt
```

`IfExists` works on `File`, `EnsureFile` and `Dir`. When several resources
depend on one path, use `WhenPathExists` ([chapter 9](09-guards.md)).

Reference: [File](../reference.md#file),
[Shared options](../reference.md#shared-options).

## The resources in this chapter

| Call | What it converges |
|------|-------------------|
| `File(path, WithContent(s))` | a file with exactly this content |
| `File(path, WithSource(p))` | a copy of a controller file |
| `Dir(path)` | a directory |
| `Dir(path, WithSource(dir), WithPrune)` | a mirrored tree, extra entries removed |
| `WithFileMode(m)` on a synced `Dir` or `SyncDir` | the mode of the copied files (`WithMode` is the directory's own) |
| `SyncDir(dst, glob)` | every file matching the glob, installed by basename |
| `Symlink(path, target)` | short for `Link(path, WithSymlink(target))`. A target ending in `/` must be a directory |
| `Link(path, WithHardlink(target))` | a hard link to `target` |
| `LinkIfExists(path, target)` | checks from the link's directory. Creates the symlink if the target exists and removes `path` only if the target is missing. Other lookup errors leave `path` untouched |
| `EnsureDir`, `EnsureFile` | created when missing, never overwritten |
| `Script(path, src)` | an executable with mode `0755`, its directories created and its syntax checked first |
| `WithParents`, `WithSyntaxCheck` on a `File` | the same two extras for any other file |
| `IfExists` on a `File`, `EnsureFile` or `Dir` | managed only when the path is already there |
| `NoFile`, `NoDir`, `NoLink` | the path is gone |
| `Files`, `Dirs`, `Links`, `InstallFile`, `SymlinkMap`, `GitGlobal` | the shorthand helpers of the `toolbox` and `git` tasks |
| `WithMode`, `WithOwner`, `WithGroup`, `Perm(mode, owner)` | permissions (default file mode `0640`, directory `0750`); `WithOwner("paul:staff")` sets the owner and the group |
| `RootOwned`, `RootExec`, `RootPrivate` | owned by root with mode `0644`, `0755` or `0600` (directories `0755`, `0755`, `0700`); changing an owner needs root (chapter 10) |
| `WithName(n)` on a `File` | the ID becomes `File[n]`, so two declarations can edit one file (chapter 4) |

Two defaults worth knowing: a `File` without `WithMode` still gets `0640`
(unless it only edits lines, chapter 4), and a `List(...)` path declares several files with the same options at once
(`File(List("/a", "/b"), ...)`). For source paths, `Expand("~/x")` turns a
leading `~` into the controller's home, like `Home("x")`.

Reference: [Resources](../reference.md#resources),
[Shared options](../reference.md#shared-options),
[File](../reference.md#file), [Dir](../reference.md#dir),
[Link](../reference.md#link).

## Optional and required controller sources

A source checkout belongs to the controller that builds the plan. It may be
absent on a fresh laptop. `OptionalControllerDir` lets the recipe skip its
postcards when that checkout is missing. An unreadable checkout or wrong file
type is an error, rather than being mistaken for an optional absence.
`RequireControllerFile` checks a required regular file and reports what needs
it, where it was expected and how to provide it. Check its empty result before
creating the dependent resource:

```go
// Command gonf checks controller sources (tutorial chapter 3).
package main

import (
	//lint:ignore ST1001 recipes use the unqualified gonf DSL.
	. "git.buetow.org/gonf/api"
	"git.buetow.org/gonf/cli"
)

func optional() {
	source := Home("gonf-tutorial/source")
	if !OptionalControllerDir(source, "Gonfy's optional postcards") {
		return
	}
	Dir(DestHome("gonf-tutorial/postcards"), WithSource(source), WithMode(0o755))
}

func required() {
	source := RequireControllerFile(Home("gonf-tutorial/source/banner.txt"),
		"Gonfy's lodge banner", "Restore banner.txt in the controller's source checkout")
	if source == "" {
		return
	}
	File(DestHome("gonf-tutorial/banner.txt"), WithSource(source), WithMode(0o644))
}

func main() {
	Task("optional", "Copy postcards only when the controller checkout exists", optional)
	Task("required", "Install Gonfy's required banner", required)
	cli.Main()
}
```

These checks run on the controller even when recording a remote plan, and
resolve `~` and `${HOME}` there. They emit no destination guard: the recorded
file or directory already carries its packaged content. `WhenPathExists`,
covered in [chapter 9](09-guards.md), instead records a check that
runs on the destination. Choose that for a condition such as whether the
lodge's target directory exists, rather than for a controller source checkout.

The capture below uses a temporary home. The optional missing directory does
nothing; the required missing file fails with the purpose, path and hint.
After restoring the source, the required task installs the banner.

```text
$ HOME=/tmp/gonf-d93-home.EWzs7r ./gonf optional
summary: 0 ok, 0 changed, 0 skipped, 0 would-change
$ HOME=/tmp/gonf-d93-home.EWzs7r ./gonf required
error: Gonfy's lodge banner needs controller file /tmp/gonf-d93-home.EWzs7r/gonf-tutorial/source/banner.txt: stat /tmp/gonf-d93-home.EWzs7r/gonf-tutorial/source/banner.txt: no such file or directory; Restore banner.txt in the controller's source checkout
error: declared at /home/paul/git/gonf/docs/tutorial/examples/ch03-controller-sources/main.go:19
[exit status 1]
$ mkdir -p /tmp/gonf-d93-home.EWzs7r/gonf-tutorial/source
$ printf "Hello from Gonfy's lodge\n" > /tmp/gonf-d93-home.EWzs7r/gonf-tutorial/source/banner.txt
$ HOME=/tmp/gonf-d93-home.EWzs7r ./gonf required
2026/10/11 21:47:09 updated /tmp/gonf-d93-home.EWzs7r/gonf-tutorial/banner.txt
summary: 0 ok, 1 changed, 0 skipped, 0 would-change
$ cat /tmp/gonf-d93-home.EWzs7r/gonf-tutorial/banner.txt
Hello from Gonfy's lodge
```

Reference: [Controller source checks](../reference.md#controller-source-checks).

## Keeping parts of a source tree out of a sync

Tree sync already copies directories recursively. `WithExclude` narrows the
same sync: Gonfy's private postcards and scratch notes stay out of both the
copy and the plan blobs. The ordinary tree declaration remains in the
comment beside the new form:

```go
// Command gonf syncs a tree with exclusions (tutorial chapter 3).
package main

import (
	//lint:ignore ST1001 recipes use the unqualified gonf DSL.
	. "git.buetow.org/gonf/api"
	"git.buetow.org/gonf/cli"
)

func postcards() {
	// The ordinary tree form remains valid:
	// Dir(DestHome("gonf-tutorial/postcards"), WithSource(Home("gonf-tutorial/source")), WithPrune)
	// Gonfy keeps scratch notes and private postcards out of this sync.
	Dir(DestHome("gonf-tutorial/postcards"),
		WithSource(Home("gonf-tutorial/source")), WithExclude("private", "*.tmp"),
		WithPrune, WithMode(0o755), WithFileMode(0o644))
}

func main() {
	Task("postcards", "Sync Gonfy's public postcards", postcards)
	cli.Main()
}
```

Slashless patterns such as `private` and `*.tmp` match names at any depth;
`drafts/unfinished` matches that relative path and its subtree. Patterns use
`*`, `?` and character classes, with `/` as the separator; no `**` or escapes.
A matching source directory is never traversed. For flat `SyncDir` glob
copies, exclusions match basenames. Patterns also recognize names before a
trailing `.tmpl`, and pruning protects the rendered output of an excluded
template.

With `WithPrune`, matching destination paths stay unmanaged. A stale parent
holding an excluded child is kept too, while its other stale children are
removed. Exclusion does not delete files already installed there: declare
`NoFile` or `NoDir` separately if their old copies should be removed.
Root directory attributes remain managed. An invalid pattern or exclusions
on a directory without a present source sync refuse the declaration.

Build this extra recipe from `docs/tutorial/examples` with
`go build -o gonf ./ch03-exclusions`. To reproduce the capture, prepare the
chosen temporary home's `gonf-tutorial/source` directory with a
`banner.txt` containing `Public postcard from Gonfy` and a newline, a
`private` subdirectory and a file ending in `.tmp`. Under that home's
`gonf-tutorial/postcards`, create `private/local.txt` containing
`Keep my local note` and a newline, plus `stale.txt`. The private source
and `.tmp` file will be omitted, and the private destination note preserved.

The following capture uses a temporary home. Gonfy owns the public banner
but keeps his local private note and removes an unrelated stale file.

```text
$ HOME=/tmp/gonf-e93-home.zo8NtF ./gonf postcards
2026/10/11 21:56:31 updated /tmp/gonf-e93-home.zo8NtF/gonf-tutorial/postcards/banner.txt
2026/10/11 21:56:31 pruned /tmp/gonf-e93-home.zo8NtF/gonf-tutorial/postcards/stale.txt
summary: 1 ok, 2 changed, 0 skipped, 0 would-change
$ cat /tmp/gonf-e93-home.zo8NtF/gonf-tutorial/postcards/banner.txt /tmp/gonf-e93-home.zo8NtF/gonf-tutorial/postcards/private/local.txt
Public postcard from Gonfy
Keep my local note
$ HOME=/tmp/gonf-e93-home.zo8NtF ./gonf postcards
summary: 2 ok, 0 changed, 0 skipped, 0 would-change
```

Reference: [Dir](../reference.md#dir), including pruning and symlink rules.

---

← [2. Your first recipe](02-first-recipe.md) · [Contents](README.md) · Next: [4. Editing and validating files](04-editing-files.md) →
