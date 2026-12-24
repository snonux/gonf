package api

import (
	"git.buetow.org/gonf/resource/options"
	"git.buetow.org/gonf/resource/require"
)

// Require stops the apply unless bin with args succeeds on the destination:
//
//	Require("rc.conf must name the uplink first",
//		"grep", List("-q", "^ifconfig_vm_public=", "/etc/rc.conf"))
//
// message tells the operator what is wrong. The guard options say what else
// counts as success, as for Unless: ExpectExit(1) for a grep that must find
// nothing, ExpectNoStdout for a check that lists what is wrong.
//
// The command must only look. It never counts as a change, and a dry run
// executes it for real, so a preview fails like the apply would. Only when
// something the requirement depends on or watches would change first, a dry
// run says that it cannot check yet.
//
// Resources declared later in the same task run after it, like after any
// other resource. A plan with a Require needs a destination gonf with plan
// schema 33.
func Require(message, bin string, args []string, opts ...options.RequireOption) Resource {
	return require.Present(message, bin, args, opts...)
}
