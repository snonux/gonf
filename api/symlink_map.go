package api

import (
	"os"
	"strings"

	"git.buetow.org/gonf/internal/declerr"
	"git.buetow.org/gonf/internal/linktarget"
	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
	"git.buetow.org/gonf/resource/link"
	"git.buetow.org/gonf/resource/options"
)

// LinkIfExists creates a symlink at path → target when target exists and
// ensures path is absent (NoLink) only when target is missing. Other lookup
// errors leave path untouched. Relative targets are checked from the link's
// directory and kept relative in the symlink.
//
// In plan-record mode, emits a link_if_exists recipe instead of probing the
// controller filesystem (destination apply interprets the recipe).
func LinkIfExists(path, target string, opts ...options.LinkOption) Resource {
	p, t := expandLinkPath(path), expandLinkPath(target)
	if resource.PlanDraftRecording() {
		// No DependsOn state exists here: record mode ignores opts (the recipe
		// is evaluated on the destination), so the draft carries no deps.
		resource.RecordPlanDraft(resource.PlanDraft{
			Kind:    "link_if_exists",
			Path:    p,
			Payload: link.IfExistsPayload{Target: t},
			ID:      resource.FormatID("LinkIfExists", p),
		})
		return resource.Multi(nil)
	}
	// Direct mode probes both paths on this host. The Link keeps the
	// ${HOME} token for its own handler.
	exists, err := localTargetExists(p, t)
	if err != nil {
		declerr.Reportf("LinkIfExists(%q, %q): %w", p, t, err)
		return resource.Multi(nil)
	}
	if !exists {
		return NoLink(p, opts...)
	}
	return Link(p, append([]options.LinkOption{options.WithSymlink(t)}, opts...)...)
}

// Expand and filepath.Join clean away "alias/.." before the kernel can
// follow alias. That can select the wrong entry for removal or hide a
// lookup error. Expand only the home prefix on either side of the link.
func expandLinkPath(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return joinLinkPath(homeDir(), rest)
	}
	if path == "~" || path == "" {
		return Expand(path)
	}
	return path
}

func joinLinkPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return strings.TrimRight(parent, "/") + "/" + strings.TrimLeft(name, "/")
}

func localTargetExists(path, target string) (bool, error) {
	path, err := plan.ExpandPath(path)
	if err != nil {
		return false, err
	}
	target, err = plan.ExpandPath(target)
	if err != nil {
		return false, err
	}
	err = linktarget.Stat(path, target)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// SymlinkMap registers LinkIfExists for each name/target pair under parent.
// pairs must be an even-length list: name1, target1, name2, target2, ...
// An odd-length list is recipe misuse: it is reported as a declaration error
// (internal/declerr) and no link is declared.
func SymlinkMap(parent string, pairs ...string) {
	if len(pairs)%2 != 0 {
		declerr.Reportf("SymlinkMap: odd number of elements (%d)", len(pairs))
		return
	}
	base := expandLinkPath(parent)
	for i := 0; i < len(pairs); i += 2 {
		name, target := pairs[i], pairs[i+1]
		LinkIfExists(joinLinkPath(base, name), target)
	}
}
