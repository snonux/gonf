package api

import (
	"os"

	"git.buetow.org/gonf/internal/declerr"
	"git.buetow.org/gonf/resource"
	"git.buetow.org/gonf/resource/dir"
	"git.buetow.org/gonf/resource/file"
	"git.buetow.org/gonf/resource/options"
)

// EnsureFile registers a preserve-content file resource. It creates an empty
// regular file when path is absent; an existing regular file keeps its bytes
// while explicitly configured mode, owner, and group converge. Unlike a
// controller-side existence check, it records an ensure_file plan operation
// so remote application makes the decision on the destination host.
func EnsureFile(path string, opts ...options.FileOption) Resource {
	return file.PresentEnsure(Expand(path), opts...)
}

// EnsureDir registers a Dir resource only when path is missing or is not
// already a directory (symlink-to-directory counts as present). When skipped,
// returns an empty Multi so DependsOn remains safe.
//
// In plan-record mode, emits an ensure_dir recipe instead of probing the
// controller filesystem (destination apply interprets the recipe). Invalid
// options, IfExists among them, are reported as a declaration error
// (internal/declerr) in both modes, whether or not the directory is missing,
// and nothing is recorded or registered.
func EnsureDir(path string, opts ...options.DirOption) Resource {
	p := Expand(path)
	draft, err := dir.EnsurePlanDraft(p, opts...)
	if err != nil {
		declerr.Reportf("EnsureDir %s: %w", p, err)
		return resource.Multi(nil)
	}
	if resource.PlanDraftRecording() {
		resource.RecordPlanDraft(draft)
		return resource.Multi(nil)
	}
	// Direct mode: this host is the destination, so its home resolves a
	// ${HOME} token (DestHome) here.
	if info, err := os.Stat(localPath(p)); err == nil && info.IsDir() {
		return resource.Multi(nil)
	}
	return Dir(p, opts...)
}
