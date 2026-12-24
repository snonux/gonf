package plan

// Which ops need schema v33 (VersionNativePatterns). Like every arm of
// opVersion, each check looks at op.Op before it trusts the payload:
// RequiredVersion runs on freshly recorded ops, before the encoder refuses a
// payload of the wrong kind.

// requiresNativePatterns reports whether op uses a feature an older
// destination would misinterpret or silently ignore.
func requiresNativePatterns(op Op) bool {
	switch op.Op {
	case KindFile:
		return keepsAttributes(op)
	default:
		return false
	}
}

// keepsAttributes reports whether op edits lines of a file without naming
// all of its attributes, so that an existing file must keep the unnamed ones.
func keepsAttributes(op Op) bool {
	if op.Absent || op.Mode != "" && op.Owner != "" && op.Group != "" {
		return false
	}
	return PayloadOf[FilePayload](op).EditsLines()
}
