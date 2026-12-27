# 4. Editing and validating files

Some files are shared: other tools, packages or people write to them too.
gonf can own just a part of such a file. It can also refuse to install a
file that does not pass a check, and install several files as one checked
set.

> 🦫 **Gonfy says:** Some lodges are shared with the muskrats. I only fix my own sticks and leave theirs where they are: that is what owned lines, keyed lines and blocks are for.

## The recipe

```go
// Command gonf edits and validates files (tutorial chapter 4).
package main

import (
	"os"

	//lint:ignore ST1001 recipes use the unqualified gonf DSL.
	. "git.buetow.org/gonf/api"
	"git.buetow.org/gonf/cli"
)

func main() {
	Task("lines", "Own single lines and a block of ~/gonf-tutorial/app.conf", lines)
	Task("shellvars", "Own several settings in Gonfy’s lodge.conf", shellvars)
	Task("script", "Install a shell script only if it parses", script)
	Task("greeter", "Install two scripts that must work together", greeter)
	Task("shared", "Two declarations share ~/gonf-tutorial/lodge/hosts", shared)
	Task("jail", "A config set for a program in a chroot", jail)
	cli.Main()
}

func lines() {
	File(DestHome("gonf-tutorial/app.conf"),
		// Exact lines: added when missing, removed when present.
		WithLines("log_level=info", "color=yes", "mascot=gonfy"),
		WithoutLines("debug=true"),
		// Own "the line starting with port=", whatever its value is today.
		WithKeyedLine("port=", "port=8080"),
		// Own everything between # BEGIN GONF peers and # END GONF peers.
		WithBlock("peers", "peer=10.0.0.1", "peer=10.0.0.2"),
		// Own an rc.conf-style shell variable: greeting="hello from gonfy".
		WithShellVar("greeting", "hello from gonfy"),
		WithMode(0o644))
}

func shellvars() {
	// Equivalent to WithShellVar("lodge_name", "Gonfy's lodge") and
	// WithShellVar("lodge_open", "YES"), with less repeated option assembly.
	File(DestHome("gonf-tutorial/lodge.conf"),
		WithShellVars("lodge_name", "Gonfy's lodge", "lodge_open", "YES"),
		WithMode(0o644))
}

func script() {
	body := envOr("GREETING_SCRIPT", "#!/bin/sh\necho hello from gonfy\n")
	File(DestHome("gonf-tutorial/hello.sh"),
		WithContent(body), WithMode(0o755),
		// gonf writes a candidate file, runs "sh -n <candidate>" and only
		// replaces the live file when that exits 0.
		WithValidation("sh", List("-n", CandidatePath)))
}

func greeter() {
	lib := "greet() { echo \"hello, $1\"; }\n"
	main := "#!/bin/sh\n. " + MemberPath("lib.sh") + "\ngreet gonfy\n"
	Dir(DestHome("gonf-tutorial/greeter"), WithMode(0o755))
	set := ConfigSet("greeter",
		ConfigFile("lib.sh", DestHome("gonf-tutorial/greeter/lib.sh"), WithContent(lib), WithMode(0o644)),
		ConfigFile("main.sh", DestHome("gonf-tutorial/greeter/main.sh"), WithContent(main), WithMode(0o755)),
		// Both files are staged together, then the validator runs the
		// staged main.sh, which sources the staged lib.sh.
		WithSetValidation("sh", List(MemberPath("main.sh"))))
	Command("sh", List(DestHome("gonf-tutorial/greeter/main.sh")),
		WithName("run-greeter"), OnChange(set))
}

func shared() {
	path := DestHome("gonf-tutorial/lodge/hosts")
	Dir(DestHome("gonf-tutorial/lodge"), WithMode(0o755))
	// Two declarations edit one file. WithName gives each its own ID;
	// without it, both would be File[<path>] and clash.
	File(path, WithLine("10.0.0.1 lodge"), WithName("hosts-lodge"), WithMode(0o644))
	File(path, WithLine("10.0.0.2 dam"), WithoutLine("10.0.0.9 old-dam"),
		WithName("hosts-dam"), WithMode(0o644))
}

func jail() {
	// A program chrooted to ~/gonf-tutorial/jail sees that directory as /.
	root := DestHome("gonf-tutorial/jail")
	Dir(root+"/etc", WithMode(0o755))
	ConfigSet("jail",
		ConfigFile("zones", root+"/etc/zones.conf", WithContent("zone lodge\n"), WithMode(0o644)),
		// MemberChrootPath is the member's path as the chrooted program
		// sees it: /etc/zones.conf.
		ConfigFile("main", root+"/etc/main.conf",
			WithContent("include \""+MemberChrootPath("zones")+"\"\n"), WithMode(0o644)),
		WithChroot(root),
		// Stage the candidates in the chroot itself instead of in etc/.
		WithStagingDir(root),
		WithSetValidation("grep", List("-q", "zone", MemberPath("zones"))))
}

// envOr returns the environment variable key, or def when it is unset.
// The tutorial uses it to feed a broken script into the "script" task.
func envOr(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}
```

## Owning parts of a file

![Which line-edit option owns which part of app.conf](img/ch04-1.svg)

Start from a file someone else wrote, then apply `lines`:

```text
$ mkdir -p ~/gonf-tutorial && printf "# app.conf\nport=22\ndebug=true\nuser=paul\n" > ~/gonf-tutorial/app.conf
$ cat /home/paul/gonf-tutorial/app.conf
# app.conf
port=22
debug=true
user=paul
$ ./gonf lines
2026/09/26 08:23:12 file /home/paul/gonf-tutorial/app.conf: keyed line "port=" replaces 1 existing line(s)
2026/09/26 08:23:12 updated /home/paul/gonf-tutorial/app.conf
summary: 0 ok, 1 changed, 0 skipped, 0 would-change
$ cat /home/paul/gonf-tutorial/app.conf
# app.conf
port=8080
user=paul
# BEGIN GONF peers
peer=10.0.0.1
peer=10.0.0.2
# END GONF peers
greeting="hello from gonfy"
log_level=info
color=yes
mascot=gonfy
$ ./gonf lines
summary: 1 ok, 0 changed, 0 skipped, 0 would-change
```

- `WithKeyedLine("port=", "port=8080")` replaced `port=22` in place.
- `WithoutLines("debug=true")` removed that line.
- `WithBlock` appended the marked region, `WithLines` and `WithShellVar`
  appended their lines.
- Everything else (`# app.conf`, `user=paul`) stayed as it was.

The task names a mode, so gonf sets it. A line edit without `WithMode`,
`WithOwner` or `WithGroup` leaves the permissions of the file alone.

Lines outside gonf's ownership stay untouched on later runs too:

```text
$ echo "peer=10.0.0.9" >> ~/gonf-tutorial/app.conf; echo "note=mine" >> ~/gonf-tutorial/app.conf
$ ./gonf lines
summary: 1 ok, 0 changed, 0 skipped, 0 would-change
$ cat /home/paul/gonf-tutorial/app.conf
# app.conf
port=8080
user=paul
# BEGIN GONF peers
peer=10.0.0.1
peer=10.0.0.2
# END GONF peers
greeting="hello from gonfy"
log_level=info
color=yes
mascot=gonfy
peer=10.0.0.9
note=mine
```

`WithShellVar(key, value)` is `WithKeyedLine(key+"=", key+"=\"value\"")`
with the quoting done for you, for `rc.conf`, `rc.conf.local`,
`loader.conf` and similar files.

For several settings, `WithShellVars(k, v, ...)` groups the same edits into
one reusable option. The `shellvars` task above shows it beside the singular
form: pairs keep their order, and shell quoting and ownership checks stay the
same. An empty list does nothing. Odd lists, invalid names, line breaks in
values or different values for the same key refuse the declaration before
any file is written. Repeating the same key and value is harmless.

Running the bulk example twice creates the settings and then converges without
changes. This capture uses a temporary home to keep the example isolated:

```text
$ HOME=/tmp/gonf-a93-home.fugxLl ./gonf shellvars
2026/10/11 21:32:13 updated /tmp/gonf-a93-home.fugxLl/gonf-tutorial/lodge.conf
summary: 0 ok, 1 changed, 0 skipped, 0 would-change
$ cat /tmp/gonf-a93-home.fugxLl/gonf-tutorial/lodge.conf
lodge_name="Gonfy's lodge"
lodge_open="YES"
$ HOME=/tmp/gonf-a93-home.fugxLl ./gonf shellvars
summary: 1 ok, 0 changed, 0 skipped, 0 would-change
```

Reference: [File](../reference.md#file) (keyed lines and managed blocks).

## Owning a row of a table

Some files are tables: one row per thing, with the columns aligned by
spaces. `WithKeyedRow` owns the row that has your key in its first column.
This task and the one about [fragments](#check-a-fragment-where-it-lives)
are in a second recipe, `ch04-live`:

```go
func table() {
	// Own the row whose first column is "gonfy". The rest of the table,
	// and how its columns are aligned, belongs to others.
	File(DestHome("gonf-tutorial/lodgers"), WithKeyedRow("gonfy beaver 3"))
}
```

```text
$ mkdir -p ~/gonf-tutorial; printf 'name    kind    beds\ngonfy   beaver  2\ngonfyx  otter   1\n' > ~/gonf-tutorial/lodgers; chmod 664 ~/gonf-tutorial/lodgers
$ ./gonf table
2026/12/24 20:55:04 file /home/paul/gonf-tutorial/lodgers: keyed line "gonfy" replaces 1 existing line(s)
2026/12/24 20:55:04 updated /home/paul/gonf-tutorial/lodgers
summary: 0 ok, 1 changed, 0 skipped, 0 would-change
$ cat ~/gonf-tutorial/lodgers; stat -c %a ~/gonf-tutorial/lodgers
name    kind    beds
gonfy beaver 3
gonfyx  otter   1
664
$ sed -i 's/^gonfy beaver 3/gonfy   beaver  3/' ~/gonf-tutorial/lodgers
$ ./gonf table
summary: 1 ok, 0 changed, 0 skipped, 0 would-change
```

The row was replaced in place, and `gonfyx` is another key. gonf compares
columns, not spaces, so lining the row up by hand is no change. The task
names no mode, so the file kept its `0664`. `Newsyslog` (chapter 7) is this
option for `/etc/newsyslog.conf`.

Reference: [File](../reference.md#file) (keyed rows).

## Validate before installing

> 🦫 **Gonfy says:** I test every new stick before it goes into the dam. A broken one never replaces a working one.

`WithValidation` writes a candidate next to the target, runs your validator
on it, and replaces the live file only when the validator exits 0. The
recipe feeds the script body from `GREETING_SCRIPT`, so you can try a
broken one:

```text
$ ./gonf script
2026/12/24 20:55:19 updated /home/paul/gonf-tutorial/hello.sh
summary: 0 ok, 1 changed, 0 skipped, 0 would-change
$ GREETING_SCRIPT="$(printf "#!/bin/sh\nif then\n")" ./gonf script
summary: 0 ok, 0 changed, 0 skipped, 0 would-change
error: chunk 0: plan: apply line 2: file /home/paul/gonf-tutorial/hello.sh: validation by sh failed: exit status 2: validator output: /home/paul/gonf-tutorial/hello.sh.gonfvalidate3923835324: line 2: syntax error near unexpected token `then' | /home/paul/gonf-tutorial/hello.sh.gonfvalidate3923835324: line 2: `if then'
[exit status 1]
$ cat /home/paul/gonf-tutorial/hello.sh
#!/bin/sh
echo hello from gonfy
```

The broken script never reached `hello.sh`. The error names the file, the
validator and what it printed. The `chunk 0: plan: apply line 2` prefix
says where in the plan the apply stopped; you can ignore it for now
(chapter 15 reads such errors in detail). Use this for anything a typo can
take down: `sshd -t`, `nginx -t`, `httpd -n`, `visudo -c`. It also works with
line edits: the candidate is then the edited file.

For a script, `WithSyntaxCheck` ([chapter 3](03-files.md#installing-a-script))
finds the right interpreter by itself.

![WithValidation: the candidate replaces the live file only when the validator exits 0](img/ch04-2.svg)

Reference: [File](../reference.md#file) (validation).

## Check a fragment where it lives

> 🦫 **Gonfy says:** Some sticks can only be judged in the dam. I push them in, watch the water, and pull them out again if it leaks.

A file in a `conf.d` directory often means nothing on its own, only together
with the file that includes it, so there is no candidate to check.
`WithLiveValidation` installs the file, checks the real configuration, and
puts the old file back when the check fails. In this task of `ch04-live`,
`lodge.sh` says what a room is and reads every file in `rooms.d`:

```go
// lodgeSh knows what a room is; the fragments in rooms.d use it.
const lodgeSh = `#!/bin/sh
room() {
	[ "$2" -gt 0 ] || { echo "$1 has no beds" >&2; exit 1; }
}
for fragment in "$(dirname "$0")"/rooms.d/*; do . "$fragment"; done
`

func rooms() {
	lodge := DestHome("gonf-tutorial/rooms")
	main := File(lodge+"/lodge.sh", WithContent(lodgeSh), WithMode(0o755), WithParents)

	room := "room gonfy 3\n"
	if other := os.Getenv("ROOM"); other != "" {
		room = other + "\n"
	}
	// On its own the fragment means nothing, so a candidate cannot be
	// checked. This runs the real lodge.sh with the new fragment in place,
	// and takes it out again when that fails.
	fragment := File(lodge+"/rooms.d/gonfy", WithContent(room), WithMode(0o644), WithParents,
		DependsOn(main), WithLiveValidation("sh", List(lodge+"/lodge.sh")))
	Sh("echo 'the lodge opens'", OnChange(fragment))
}
```

```text
$ ./gonf rooms
2026/12/24 20:55:04 created directory /home/paul/gonf-tutorial/rooms
2026/12/24 20:55:04 updated /home/paul/gonf-tutorial/rooms/lodge.sh
2026/12/24 20:55:04 created directory /home/paul/gonf-tutorial/rooms/rooms.d
2026/12/24 20:55:04 updated /home/paul/gonf-tutorial/rooms/rooms.d/gonfy
2026/12/24 20:55:04 running Command[echo the lodge opens]: echo the lodge opens
summary: 0 ok, 3 changed, 0 skipped, 0 would-change
$ ROOM="room gonfy 0" ./gonf rooms
2026/12/24 20:55:04 updated /home/paul/gonf-tutorial/rooms/rooms.d/gonfy
summary: 1 ok, 0 changed, 0 skipped, 0 would-change
error: chunk 0: plan: apply line 3: file /home/paul/gonf-tutorial/rooms/rooms.d/gonfy: live validation by sh failed: exit status 1: validator output: gonfy has no beds; the previous /home/paul/gonf-tutorial/rooms/rooms.d/gonfy is back in place
[exit status 1]
$ cat ~/gonf-tutorial/rooms/rooms.d/gonfy
room gonfy 3
$ ROOM="room gonfy 4" ./gonf rooms
2026/12/24 20:55:04 updated /home/paul/gonf-tutorial/rooms/rooms.d/gonfy
2026/12/24 20:55:04 running Command[echo the lodge opens]: echo the lodge opens
summary: 1 ok, 2 changed, 0 skipped, 0 would-change
```

The room without beds was in place only while the check ran, and the gated
command did not run for it. Real checks of this kind are `sshd -t` for a
file in `sshd_config.d` or `unbound-checkconf` for a local zone.

Prefer `WithValidation` when the file can be checked alone: then a bad
version never becomes live at all. `WithLiveValidation` checks on every
apply, also when the file did not change, and never in a dry run.
If an earlier task already changed Gonfy's fragment, a later failed attempt
leaves that change in the summary. The next apply still runs any action
that the earlier change triggered but never reached.

Reference: [File](../reference.md#file) (live validation).

## Several files, one check: ConfigSet

> 🦫 **Gonfy says:** Two sticks that only hold together are checked together, before either touches the lodge.

`main.sh` sources `lib.sh`, so neither can be checked alone. A `ConfigSet`
stages all members in a private directory, runs the validators against the
staged copies (`MemberPath` points at the staged path during validation and
at the live path afterwards), and only then publishes them.

The `greeter` task from `main.go`:

```go
func greeter() {
	lib := "greet() { echo \"hello, $1\"; }\n"
	main := "#!/bin/sh\n. " + MemberPath("lib.sh") + "\ngreet gonfy\n"
	Dir(DestHome("gonf-tutorial/greeter"), WithMode(0o755))
	set := ConfigSet("greeter",
		ConfigFile("lib.sh", DestHome("gonf-tutorial/greeter/lib.sh"), WithContent(lib), WithMode(0o644)),
		ConfigFile("main.sh", DestHome("gonf-tutorial/greeter/main.sh"), WithContent(main), WithMode(0o755)),
		// Both files are staged together, then the validator runs the
		// staged main.sh, which sources the staged lib.sh.
		WithSetValidation("sh", List(MemberPath("main.sh"))))
	Command("sh", List(DestHome("gonf-tutorial/greeter/main.sh")),
		WithName("run-greeter"), OnChange(set))
}
```

- `ConfigFile(name, path, options...)` declares one member. The name is how
  the set refers to it; the path is where it is published. Its content
  comes from `WithContent` or `WithSource`, and `WithMode`, `WithOwner` and
  `WithGroup` work as for `File`.
- `MemberPath("lib.sh")` is the staged `lib.sh` while the validators run and
  the live path once published, so `main.sh` sources the right copy in both
  cases.
- `WithSetValidation(command, argv)` runs against the whole staged set,
  without a shell. If it exits non-zero, no member is published.
- `OnChange(set)` makes the command run only when some member changed.
  To react to one member only, watch `set.Member("main.sh")` instead, or
  `set.Members("lib.sh", "main.sh")...` for several.

Apply it:

```text
$ ./gonf greeter
2026/12/24 20:55:20 created directory /home/paul/gonf-tutorial/greeter
2026/12/24 20:55:20 config set greeter: published /home/paul/gonf-tutorial/greeter/lib.sh
2026/12/24 20:55:20 config set greeter: published /home/paul/gonf-tutorial/greeter/main.sh
2026/12/24 20:55:20 running Command[run-greeter]: sh /home/paul/gonf-tutorial/greeter/main.sh
summary: 0 ok, 5 changed, 0 skipped, 0 would-change
$ ./gonf greeter
2026/12/24 20:55:20 skipping Command[run-greeter]: no watched dependency changed
summary: 4 ok, 0 changed, 1 skipped, 0 would-change
```

The `run-greeter` command watches the set with `OnChange`, so it ran on the
first apply and was skipped on the second. Let a woodpecker take Gonfy's
place in `main.sh`, and the set repairs it and fires the command again:

```text
$ sed -i s/gonfy/woodpecker/ ~/gonf-tutorial/greeter/main.sh
$ ./gonf -verbose greeter
2026/12/24 20:55:20 Registered resource Directory[${HOME}/gonf-tutorial/greeter]
2026/12/24 20:55:20 Registered resource ConfigSet[greeter]
2026/12/24 20:55:20 Registered resource ConfigSetMember[greeter/lib.sh]
2026/12/24 20:55:20 Registered resource ConfigSetMember[greeter/main.sh]
2026/12/24 20:55:20 Registered resource Command[run-greeter]
2026/12/24 20:55:20 processing directory: /home/paul/gonf-tutorial/greeter
2026/12/24 20:55:20 directory /home/paul/gonf-tutorial/greeter already exists
2026/12/24 20:55:20 set owner paul:1001 for /home/paul/gonf-tutorial/greeter
2026/12/24 20:55:20 set mode -rwxr-xr-x for /home/paul/gonf-tutorial/greeter
2026/12/24 20:55:20 config set greeter: validator sh accepted the staged set
2026/12/24 20:55:20 set owner paul:1001 for /home/paul/gonf-tutorial/greeter/lib.sh
2026/12/24 20:55:20 set mode -rw-r--r-- for /home/paul/gonf-tutorial/greeter/lib.sh
2026/12/24 20:55:20 created temporary file /home/paul/gonf-tutorial/greeter/main.sh.gonftmp3921289996
2026/12/24 20:55:20 renaming /home/paul/gonf-tutorial/greeter/main.sh.gonftmp3921289996 to /home/paul/gonf-tutorial/greeter/main.sh
2026/12/24 20:55:20 synced directory /home/paul/gonf-tutorial/greeter to make the rename durable
2026/12/24 20:55:20 set owner paul:1001 for /home/paul/gonf-tutorial/greeter/main.sh
2026/12/24 20:55:20 set mode -rwxr-xr-x for /home/paul/gonf-tutorial/greeter/main.sh
2026/12/24 20:55:20 config set greeter: published /home/paul/gonf-tutorial/greeter/main.sh
2026/12/24 20:55:20 running Command[run-greeter]: sh /home/paul/gonf-tutorial/greeter/main.sh
2026/12/24 20:55:20 Command[run-greeter] stdout: hello, gonfy
summary: 2 ok, 3 changed, 0 skipped, 0 would-change
```

Reference: [ConfigSet](../reference.md#configset),
[Change gates](../reference.md#change-gates).

## Two declarations, one file

> 🦫 **Gonfy says:** The lodge's hosts list has room for my line and for the dam crew's line. We each sign our own.

A resource's ID is normally its kind and path, such as `File[/etc/hosts]`,
and two resources with one ID clash. When two parts of a recipe each own a
line of the same file, give each declaration its own name with
`WithName`. The `shared` task does that, and uses the singular forms
`WithLine` and `WithoutLine` (the same as `WithLines` and `WithoutLines`
with one line):

```go
func shared() {
	path := DestHome("gonf-tutorial/lodge/hosts")
	Dir(DestHome("gonf-tutorial/lodge"), WithMode(0o755))
	// Two declarations edit one file. WithName gives each its own ID;
	// without it, both would be File[<path>] and clash.
	File(path, WithLine("10.0.0.1 lodge"), WithName("hosts-lodge"), WithMode(0o644))
	File(path, WithLine("10.0.0.2 dam"), WithoutLine("10.0.0.9 old-dam"),
		WithName("hosts-dam"), WithMode(0o644))
}
```

```text
$ mkdir -p ~/gonf-tutorial/lodge && printf "127.0.0.1 localhost\n10.0.0.9 old-dam\n" > ~/gonf-tutorial/lodge/hosts
$ ./gonf shared
2026/09/30 04:13:29 updated /home/paul/gonf-tutorial/lodge/hosts
2026/09/30 04:13:29 updated /home/paul/gonf-tutorial/lodge/hosts
summary: 1 ok, 2 changed, 0 skipped, 0 would-change
$ cat ~/gonf-tutorial/lodge/hosts
127.0.0.1 localhost
10.0.0.1 lodge
10.0.0.2 dam
```

The log names the path twice, once per declaration; under `-quiet` the
summary lists the two names instead, `File[hosts-lodge]` and
`File[hosts-dam]`. Both still manage the same path, so give
them the same mode, or they will change it back and forth. Two
declarations that key the same setting with `WithKeyedLine` fight the same
way; keep one owner per line.

Reference: [File](../reference.md#file).

## A config set in a chroot

A chroot is a directory that a program is locked into: after `chroot(2)`,
the program sees that directory as `/`. Daemons such as nsd or OpenBSD's
httpd run this way, so their config must name files by their path inside
the chroot. `WithChroot(dir)` tells a config set about it:

```go
func jail() {
	// A program chrooted to ~/gonf-tutorial/jail sees that directory as /.
	root := DestHome("gonf-tutorial/jail")
	Dir(root+"/etc", WithMode(0o755))
	ConfigSet("jail",
		ConfigFile("zones", root+"/etc/zones.conf", WithContent("zone lodge\n"), WithMode(0o644)),
		// MemberChrootPath is the member's path as the chrooted program
		// sees it: /etc/zones.conf.
		ConfigFile("main", root+"/etc/main.conf",
			WithContent("include \""+MemberChrootPath("zones")+"\"\n"), WithMode(0o644)),
		WithChroot(root),
		// Stage the candidates in the chroot itself instead of in etc/.
		WithStagingDir(root),
		WithSetValidation("grep", List("-q", "zone", MemberPath("zones"))))
}
```

- `MemberChrootPath(key)` is like `MemberPath`, but relative to the
  chroot.
- Every member, and the staging directory, must be below the chroot.
  The validators themselves are not chrooted.
- `WithStagingDir(dir)` picks where the set stages its candidates. The
  default is the deepest directory all members share (here `etc/`). The
  directory must exist and contain every member.

```text
$ ./gonf jail
2026/09/30 04:13:29 created directory /home/paul/gonf-tutorial/jail/etc
2026/09/30 04:13:29 config set jail: published /home/paul/gonf-tutorial/jail/etc/zones.conf
2026/09/30 04:13:29 config set jail: published /home/paul/gonf-tutorial/jail/etc/main.conf
summary: 0 ok, 4 changed, 0 skipped, 0 would-change
$ cat ~/gonf-tutorial/jail/etc/main.conf
include "/etc/zones.conf"
```

Reference: [ConfigSet](../reference.md#configset).

## What the plan carries

```text
$ ./gonf plan -redacted lines greeter
{"op":"plan_preview","version":33,"id":"plan"}
{"op":"file","id":"File[${HOME}/gonf-tutorial/app.conf]","path":"${HOME}/gonf-tutorial/app.conf","mode":"0644","add_lines":["log_level=info","color=yes","mascot=gonfy"],"remove_lines":["debug=true"],"keyed_lines":[{"key":"port=","line":"port=8080"},{"key":"greeting=","line":"greeting=\"hello from gonfy\""}],"blocks":[{"name":"peers","lines":["peer=10.0.0.1","peer=10.0.0.2"]}]}
{"op":"dir","id":"Directory[${HOME}/gonf-tutorial/greeter]","path":"${HOME}/gonf-tutorial/greeter","mode":"0755"}
{"op":"config_set","id":"ConfigSet[greeter]","name":"greeter","members":[{"key":"lib.sh","path":"${HOME}/gonf-tutorial/greeter/lib.sh","content_b64":"Z3JlZXQoKSB7IGVjaG8gImhlbGxvLCAkMSI7IH0K","mode":"0644"},{"key":"main.sh","path":"${HOME}/gonf-tutorial/greeter/main.sh","content_b64":"IyEvYmluL3NoCi4gAGdvbmYtbWVtYmVyLXBhdGg6bGliLnNoAApncmVldCBnb25meQo=","mode":"0755"}],"validators":[{"bin":"sh","args":["\u0000gonf-member-path:main.sh\u0000"]}]}
{"op":"config_set_member","id":"ConfigSetMember[greeter/lib.sh]","path":"${HOME}/gonf-tutorial/greeter/lib.sh","name":"greeter","member":"lib.sh","deps":["ConfigSet[greeter]"]}
{"op":"config_set_member","id":"ConfigSetMember[greeter/main.sh]","path":"${HOME}/gonf-tutorial/greeter/main.sh","name":"greeter","member":"main.sh","deps":["ConfigSet[greeter]"]}
{"op":"command","id":"Command[run-greeter]","name":"run-greeter","bin":"sh","args":["${HOME}/gonf-tutorial/greeter/main.sh"],"if_changed":true,"watch":["ConfigSet[greeter]"],"deps":["ConfigSet[greeter]"]}
wrote redacted preview to stdout (7 ops, 0 secret-bearing; not a plan, cannot be applied)
```

The line edits travel as edits, not as a whole file: `add_lines`,
`remove_lines`, `keyed_lines` and `blocks` are applied to whatever
`app.conf` holds on the destination. The config set is one `config_set` op
with its members and validators; `MemberPath` is still a placeholder,
filled in on the destination when the set is staged and published. Each
member also gets its own `config_set_member` op, which is what
`ConfigSetMember[...]` in the summaries refers to.

---

← [3. Files, directories and links](03-files.md) · [Contents](README.md) · Next: [5. Templates](05-templates.md) →
