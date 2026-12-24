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
