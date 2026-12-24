// Command gonf edits a table, and checks a fragment together with the live
// configuration that includes it (tutorial chapter 4).
package main

import (
	"os"

	//lint:ignore ST1001 recipes use the unqualified gonf DSL.
	. "git.buetow.org/gonf/api"
	"git.buetow.org/gonf/cli"
)

func table() {
	// Own the row whose first column is "gonfy". The rest of the table,
	// and how its columns are aligned, belongs to others.
	File(DestHome("gonf-tutorial/lodgers"), WithKeyedRow("gonfy beaver 3"))
}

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

func main() {
	Task("table", "Own Gonfy's row in the list of lodgers", table)
	Task("rooms", "Add Gonfy's room, if the lodge accepts it", rooms)
	cli.Main()
}
