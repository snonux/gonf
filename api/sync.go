package api

import (
	"git.buetow.org/gonf/resource/options"
)

// SyncDir installs files matching srcGlob into dst as a Dir resource.
// Defaults: directory mode 0700, file mode 0640. Extra opts are appended
// after the defaults (later WithMode / WithFileMode / WithPrune win).
func SyncDir(dst, srcGlob string, opts ...options.DirOption) Resource {
	base := []options.DirOption{
		options.WithSourceGlob(Expand(srcGlob)),
		options.WithMode(0o700),
		options.WithFileMode(0o640),
	}
	return Dir(Expand(dst), append(base, opts...)...)
}

// Script installs the script src as path:
//
//	Script("/usr/local/sbin/backup", paths.Asset("backup"))
//
// It is a File with mode 0755 whose missing parent directories are created
// (WithParents) and whose syntax is checked by its own interpreter before it
// replaces the old one (WithSyntaxCheck). Extra opts are appended after these.
func Script(path, src string, opts ...options.FileOption) Resource {
	base := []options.FileOption{
		options.WithSource(Expand(src)),
		options.WithMode(0o755),
		options.WithParents,
		options.WithSyntaxCheck,
	}
	return File(Expand(path), append(base, opts...)...)
}

// InstallFile copies src onto dst as a File resource.
// Default mode is 0640; extra opts are appended after the defaults.
func InstallFile(dst, src string, opts ...options.FileOption) Resource {
	base := []options.FileOption{
		options.WithSource(Expand(src)),
		options.WithMode(0o640),
	}
	return File(Expand(dst), append(base, opts...)...)
}
