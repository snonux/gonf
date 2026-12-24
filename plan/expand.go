package plan

import (
	"fmt"

	"git.buetow.org/gonf/internal/pathtoken"
)

// ExpandPath expands ${TOKEN} placeholders in plan paths for the destination
// host. ${HOME} resolves to the applying process's $HOME (else its user
// database entry; empty or relative is refused); unknown or malformed tokens
// return an error. Token values are cleaned lexically before substitution,
// so a clean token path expands to a clean path even for HOME=/ or a HOME
// with a trailing slash (see pathtoken.Expand). The token rules live in
// internal/pathtoken, shared with the controller-side source-path refusal
// and api.DestHome.
//
// Every destination path field is expanded by its handler before use: the
// path of every filesystem kind, link symlink/hardlink targets,
// link_if_exists target, command dir/creates, the path_exists predicate,
// and (schema v26, VersionHomeToken) config_set member paths, chroot and
// staging_dir.
func ExpandPath(p string) (string, error) {
	out, err := pathtoken.Expand(p)
	if err != nil {
		return "", fmt.Errorf("plan: %w", err)
	}
	return out, nil
}

// ExpandCommand expands a leading ${HOME} of bin and of every argument (see
// pathtoken.ExpandArg), as api.DestHome builds it.
func ExpandCommand(bin string, args []string) (string, []string, error) {
	bin, err := pathtoken.ExpandArg(bin)
	if err != nil {
		return "", nil, fmt.Errorf("plan: %w", err)
	}
	expanded := make([]string, len(args))
	for i, arg := range args {
		if expanded[i], err = pathtoken.ExpandArg(arg); err != nil {
			return "", nil, fmt.Errorf("plan: %w", err)
		}
	}
	return bin, expanded, nil
}

// ExpandHome returns g with a leading ${HOME} of its binary and arguments
// expanded (nil stays nil).
func (g *Guard) ExpandHome() (*Guard, error) {
	if g == nil {
		return nil, nil
	}
	expanded := *g
	var err error
	expanded.Bin, expanded.Args, err = ExpandCommand(g.Bin, g.Args)
	return &expanded, err
}
