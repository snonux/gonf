package plan

import "testing"

// TestRequiredVersionNativePatterns pins which ops declare schema v33: only
// those an older destination would misinterpret.
func TestRequiredVersionNativePatterns(t *testing.T) {
	t.Parallel()
	lines := FilePayload{AddLines: []string{"a"}}
	with := func(op Op, change func(*Op)) Op {
		change(&op)
		return op
	}
	for _, tc := range []struct {
		name string
		op   Op
		want int
	}{
		{"line edit naming every attribute", owned(lines), VersionConfigSet},
		{"line edit without mode", with(owned(lines), func(op *Op) { op.Mode = "" }), VersionNativePatterns},
		{"line edit without owner", with(owned(lines), func(op *Op) { op.Owner = "" }), VersionNativePatterns},
		{"line edit without group", with(owned(lines), func(op *Op) { op.Group = "" }), VersionNativePatterns},
		{"content without attributes", Op{Op: KindFile, Path: "/f", Payload: FilePayload{HasContent: true}}, VersionConfigSet},
		{"absent file with lines", Op{Op: KindFile, Path: "/f", Absent: true, Payload: lines}, VersionConfigSet},
		{"command", Op{Op: KindCommand, Payload: CommandPayload{Bin: "x", Args: []string{"a/${HOME}/b", "--f=${HOME}/x"}}}, VersionConfigSet},
		{"command below home", Op{Op: KindCommand, Payload: CommandPayload{Bin: "${HOME}/bin/x"}}, VersionNativePatterns},
		{"argument below home", Op{Op: KindCommand, Payload: CommandPayload{Bin: "x", Args: []string{"a", "${HOME}"}}}, VersionNativePatterns},
		{"guard below home", Op{Op: KindCommand, Payload: CommandPayload{Bin: "x", OnlyIf: &Guard{Bin: "test", Args: []string{"-e", "${HOME}/x"}}}}, VersionNativePatterns},
		{"guard wanting a line", Op{Op: KindCommand, Payload: CommandPayload{Bin: "x", Unless: &Guard{Bin: "y", ExpectStdout: "z", StdoutLine: true}}}, VersionNativePatterns},
		{"guard wanting nothing", Op{Op: KindCommand, Payload: CommandPayload{Bin: "x", Unless: &Guard{Bin: "y", StdoutEmpty: true}}}, VersionNativePatterns},
		{"command payload on another kind", Op{Op: KindDir, Payload: CommandPayload{Bin: "${HOME}/bin/x"}}, VersionConfigSet},
		{"require", Op{Op: KindRequire, Payload: RequirePayload{Message: "m", Check: &Guard{Bin: "x"}}}, VersionNativePatterns},
		{"cron with a legacy line", Op{Op: KindCron, Payload: CronPayload{LegacyCommand: "x"}}, VersionConfigSet},
		{"absent cron with a legacy line", Op{Op: KindCron, Absent: true, Payload: CronPayload{LegacyCommand: "x"}}, VersionNativePatterns},
		{"absent cron", Op{Op: KindCron, Absent: true, Payload: CronPayload{}}, VersionConfigSet},
		{"directory, if it exists", Op{Op: KindDir, Path: "/d", IfExists: true}, VersionNativePatterns},
		{"file, if it exists", Op{Op: KindEnsureFile, Path: "/f", IfExists: true}, VersionNativePatterns},
		{"live validation", owned(FilePayload{HasContent: true, LiveValidation: &Argv{Bin: "x"}}), VersionNativePatterns},
		{"validated content", owned(FilePayload{HasContent: true, ValidationBin: "x"}), VersionConfigSet},
		{"validated line edit", owned(FilePayload{AddLines: []string{"a"}, ValidationBin: "x"}), VersionNativePatterns},
		{"validator below home", owned(FilePayload{HasContent: true, ValidationBin: "x", ValidationArgs: []string{"${HOME}/x"}}), VersionNativePatterns},
		{"config set", Op{Op: KindConfigSet, Payload: ConfigSetPayload{Validators: []Argv{{Bin: "x"}}}}, VersionConfigSet},
		{"config set validator below home", Op{Op: KindConfigSet, Payload: ConfigSetPayload{Validators: []Argv{{Bin: "x", Args: []string{"${HOME}/x"}}}}}, VersionNativePatterns},
		{"syntax check", owned(FilePayload{HasContent: true, SyntaxCheck: true}), VersionNativePatterns},
		{"file with parents", Op{Op: KindEnsureFile, Path: "/f", Parents: true}, VersionNativePatterns},
		{"keyed line", owned(FilePayload{KeyedLines: []KeyedLine{{Key: "a", Line: "a b"}}}), VersionKeyedLines},
		{"keyed row", owned(FilePayload{KeyedLines: []KeyedLine{{Key: "a", Line: "a b", Columns: true}}}), VersionNativePatterns},
		{"line payload on another kind", Op{Op: KindDir, Path: "/d", Payload: lines}, VersionConfigSet},
	} {
		if got := RequiredVersion([]Op{tc.op}); got != tc.want {
			t.Errorf("%s: RequiredVersion = %d, want %d", tc.name, got, tc.want)
		}
	}
}
