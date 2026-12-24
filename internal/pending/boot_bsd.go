//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package pending

import (
	"time"

	"golang.org/x/sys/unix"
)

// currentBoot is the running boot. These systems give it no id, only a time,
// which they correct together with the clock.
func currentBoot() Boot {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return Boot{}
	}
	return Boot{Began: time.Unix(tv.Unix())}
}
