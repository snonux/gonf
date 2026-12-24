package plan

import (
	"slices"

	"git.buetow.org/gonf/internal/pathtoken"
)

// Which ops need schema v33 (VersionNativePatterns). Like every arm of
// opVersion, each check looks at op.Op before it trusts the payload:
// RequiredVersion runs on freshly recorded ops, before the encoder refuses a
// payload of the wrong kind.

// requiresNativePatterns reports whether op uses a feature an older
// destination would misinterpret or silently ignore.
func requiresNativePatterns(op Op) bool {
	if op.IfExists || op.Parents {
		return true
	}
	switch op.Op {
	case KindFile:
		p := PayloadOf[FilePayload](op)
		return keepsAttributes(op) || validationNeedsNative(p) ||
			slices.ContainsFunc(p.KeyedLines, func(edit KeyedLine) bool { return edit.Columns })
	case KindConfigSet:
		return slices.ContainsFunc(PayloadOf[ConfigSetPayload](op).Validators, func(v Argv) bool { return startsWithHome(v.Bin, v.Args) })
	case KindCommand:
		return commandNeedsNative(PayloadOf[CommandPayload](op))
	case KindRequire:
		return true
	case KindCron:
		return op.Absent && PayloadOf[CronPayload](op).LegacyCommand != ""
	default:
		return false
	}
}

// commandNeedsNative reports whether a command starts its binary or an
// argument with ${HOME}, or has a guard that does or that expects one of the
// new kinds of answer.
func commandNeedsNative(p CommandPayload) bool {
	native := func(g *Guard) bool {
		return g != nil && (g.StdoutLine || g.StdoutEmpty || startsWithHome(g.Bin, g.Args))
	}
	return startsWithHome(p.Bin, p.Args) || native(p.Unless) || native(p.OnlyIf)
}

// validationNeedsNative reports whether a file is validated in a way that
// older destinations do not know: live, by its interpreter, a candidate made
// by line edits, or by an argument starting with ${HOME}.
func validationNeedsNative(p FilePayload) bool {
	return p.LiveValidation != nil || p.SyntaxCheck || p.ValidationBin != "" && p.EditsLines() || startsWithHome(p.ValidationBin, p.ValidationArgs)
}

func startsWithHome(bin string, args []string) bool {
	return pathtoken.LeadsWithHome(bin) || slices.ContainsFunc(args, pathtoken.LeadsWithHome)
}

// keepsAttributes reports whether op edits lines of a file without naming
// all of its attributes, so that an existing file must keep the unnamed ones.
func keepsAttributes(op Op) bool {
	if op.Absent || op.Mode != "" && op.Owner != "" && op.Group != "" {
		return false
	}
	return PayloadOf[FilePayload](op).EditsLines()
}
