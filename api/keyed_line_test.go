package api

import (
	"testing"

	"git.buetow.org/gonf/api/options"
	"git.buetow.org/gonf/plan"
)

// TestHeaderVersionFollowsKeyedLines pins the on-demand v23 header: a plan
// with a WithKeyedLine edit needs a destination that honours keyed_lines,
// while an ordinary line edit keeps the v21 header a v0.15.0 destination
// applies. Both name every attribute: leaving one out needs v33 (see
// TestHeaderVersionFollowsKeptAttributes).
func TestHeaderVersionFollowsKeyedLines(t *testing.T) {
	record := func(body func()) []plan.Op {
		t.Helper()
		ResetForTest()
		t.Cleanup(ResetForTest)
		Task("t", "", body)
		ops, err := RecordPlanTo("keyed", plan.NewMemoryStore(), "t")
		if err != nil {
			t.Fatal(err)
		}
		return ops
	}
	ops := record(func() { File("/etc/plain", options.WithLine("x=1"), options.RootOwned) })
	if ops[0].Version != plan.VersionSensitive-1 {
		t.Fatalf("line-edit plan header v%d, want v%d", ops[0].Version, plan.VersionSensitive-1)
	}
	ops = record(func() { File("/etc/keyed", options.WithKeyedLine("x=", "x=1"), options.RootOwned) })
	if ops[0].Version != plan.VersionKeyedLines {
		t.Fatalf("keyed plan header v%d, want v%d", ops[0].Version, plan.VersionKeyedLines)
	}
	op := opByPath(t, ops, "/etc/keyed")
	fp, _ := op.Payload.(plan.FilePayload)
	if len(fp.KeyedLines) != 1 || fp.KeyedLines[0] != (plan.KeyedLine{Key: "x=", Line: "x=1"}) {
		t.Fatalf("keyed op = %+v", op)
	}
}

// TestHeaderVersionFollowsBlocks pins the on-demand v27 header: a plan with
// a WithBlock managed block needs a destination that honours blocks, and the
// block travels on the file op.
func TestHeaderVersionFollowsBlocks(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	Task("t", "", func() { File("/etc/hosts", options.WithBlock("fleet", "10.0.0.1 a"), options.RootOwned) })
	ops, err := RecordPlanTo("blocks", plan.NewMemoryStore(), "t")
	if err != nil {
		t.Fatal(err)
	}
	if ops[0].Version != plan.VersionBlocks {
		t.Fatalf("block plan header v%d, want v%d", ops[0].Version, plan.VersionBlocks)
	}
	fp, _ := opByPath(t, ops, "/etc/hosts").Payload.(plan.FilePayload)
	if len(fp.Blocks) != 1 || fp.Blocks[0].Name != "fleet" || len(fp.Blocks[0].Lines) != 1 || fp.Blocks[0].Lines[0] != "10.0.0.1 a" {
		t.Fatalf("block payload = %+v", fp)
	}
}

// TestHeaderVersionFollowsKeptAttributes pins the on-demand v33 header of a
// line edit that leaves an attribute to the edited file: an older destination
// would reset it to 0640 and the applying account, so it must refuse the
// plan. The recorded mode is empty then, never the 0640 of a new file.
func TestHeaderVersionFollowsKeptAttributes(t *testing.T) {
	for name, tc := range map[string]struct {
		opts    []options.FileOption
		mode    string
		version int
	}{
		"nothing named":    {nil, "", plan.VersionNativePatterns},
		"mode only":        {[]options.FileOption{options.WithMode(0o600)}, "0600", plan.VersionNativePatterns},
		"owner only":       {[]options.FileOption{options.WithOwner("root"), options.WithGroup("0")}, "", plan.VersionNativePatterns},
		"everything named": {[]options.FileOption{options.RootOwned}, "0644", plan.VersionConfigSet},
	} {
		t.Run(name, func(t *testing.T) {
			ResetForTest()
			t.Cleanup(ResetForTest)
			Task("t", "", func() {
				File("/etc/rc.conf", append(tc.opts, options.WithLine("x=1"))...)
			})
			ops, err := RecordPlanTo("kept", plan.NewMemoryStore(), "t")
			if err != nil {
				t.Fatal(err)
			}
			if ops[0].Version != tc.version {
				t.Errorf("header v%d, want v%d", ops[0].Version, tc.version)
			}
			if got := opByPath(t, ops, "/etc/rc.conf").Mode; got != tc.mode {
				t.Errorf("recorded mode %q, want %q", got, tc.mode)
			}
		})
	}
}
