//go:build !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package pending

// currentBoot cannot tell boots apart on this system.
func currentBoot() Boot { return Boot{} }
